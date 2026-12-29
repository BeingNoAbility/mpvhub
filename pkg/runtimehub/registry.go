package runtimehub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

const (
	ProtocolVersionV1      = "ext-v1"
	maxHealthResponseBytes = 64 * 1024
)

var (
	reValidPluginID       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidCompanionRoute = regexp.MustCompile(`^(GET|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidConfigFile     = regexp.MustCompile(`^script-opts/[A-Za-z0-9._/-]+$`)
	reValidLocaleKey      = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)
)

// ExtensionCapabilities declares which canonical /ext/v1/* endpoints an L3 extension serves.
type ExtensionCapabilities struct {
	AdminSchema       bool `json:"adminSchema,omitempty"`
	AdminTune         bool `json:"adminTune,omitempty"`
	AdminSave         bool `json:"adminSave,omitempty"`
	AdminAction       bool `json:"adminAction,omitempty"`
	CompanionManifest bool `json:"companionManifest,omitempty"`
	CompanionState    bool `json:"companionState,omitempty"`
	CompanionTune     bool `json:"companionTune,omitempty"`
	CompanionAction   bool `json:"companionAction,omitempty"`
	Events            bool `json:"events,omitempty"`
}

// ExtensionDecl describes an ext-v1 studio/companion extension exposed by GET /ext/v1/health.
type ExtensionDecl struct {
	ProtocolVersion        string                `json:"protocolVersion"` // must be "ext-v1"
	PluginID               string                `json:"pluginId"`        // "<ns>/<slug>"
	DisplayName            string                `json:"displayName"`
	DisplayNameL10n        map[string]string     `json:"displayNameL10n,omitempty"`
	ConfigFile             string                `json:"configFile,omitempty"` // relative under script-opts/
	ConfigMode             string                `json:"configMode,omitempty"` // "0600" | "0644"
	Capabilities           ExtensionCapabilities `json:"capabilities"`
	AllowedCompanionRoutes []string              `json:"allowedCompanionRoutes,omitempty"` // exact "METHOD /ext/v1/companion/<name>"
}

// CompanionExtensionDecl strips all Admin-only fields (configFile, configMode, admin capabilities)
// before exposing extension metadata over the physically isolated LAN Companion plane.
type CompanionExtensionDecl struct {
	ProtocolVersion        string            `json:"protocolVersion"`
	PluginID               string            `json:"pluginId"`
	DisplayName            string            `json:"displayName"`
	DisplayNameL10n        map[string]string `json:"displayNameL10n,omitempty"`
	CompanionManifest      bool              `json:"companionManifest,omitempty"`
	CompanionState         bool              `json:"companionState,omitempty"`
	CompanionTune          bool              `json:"companionTune,omitempty"`
	CompanionAction        bool              `json:"companionAction,omitempty"`
	Events                 bool              `json:"events,omitempty"`
	AllowedCompanionRoutes []string          `json:"allowedCompanionRoutes,omitempty"`
}

func (e ExtensionDecl) ToCompanion() CompanionExtensionDecl {
	var l10n map[string]string
	if len(e.DisplayNameL10n) > 0 {
		l10n = make(map[string]string, len(e.DisplayNameL10n))
		for k, v := range e.DisplayNameL10n {
			l10n[k] = v
		}
	}
	return CompanionExtensionDecl{
		ProtocolVersion:        e.ProtocolVersion,
		PluginID:               e.PluginID,
		DisplayName:            e.DisplayName,
		DisplayNameL10n:        l10n,
		CompanionManifest:      e.Capabilities.CompanionManifest,
		CompanionState:         e.Capabilities.CompanionState,
		CompanionTune:          e.Capabilities.CompanionTune,
		CompanionAction:        e.Capabilities.CompanionAction,
		Events:                 e.Capabilities.Events,
		AllowedCompanionRoutes: e.AllowedCompanionRoutes,
	}
}

// InstanceRecord stores transport-only registration metadata inside <runtimeDir>/instances/<id>.json (0600):
//   - Role == "mpv":       lightweight mpv window registration (MpvPID + MpvSocket, no RPC server)
//   - Role == "extension": L3 extension service process bound to MpvPID (extensions[] fetched exclusively from GET /ext/v1/health)
type InstanceRecord struct {
	InstanceID    string `json:"instanceId"`
	Role          string `json:"role"` // "mpv" | "extension"
	PID           int    `json:"pid"`
	MpvPID        int    `json:"mpvPid"`
	MpvSocket     string `json:"mpvSocket,omitempty"`
	MpvConfigDir  string `json:"mpvConfigDir,omitempty"`
	RPCNetwork    string `json:"rpcNetwork,omitempty"` // "unix" | "tcp"
	RPCAddr       string `json:"rpcAddr,omitempty"`
	RPCSecret     string `json:"rpcSecret,omitempty"`
	MediaTitle    string `json:"mediaTitle,omitempty"`
	SanitizedPath string `json:"sanitizedPath,omitempty"`
	StartedAt     int64  `json:"startedAt"`
}

// HealthResponse is returned by GET /ext/v1/health and serves as both liveness probe and single source of truth for extensions[].
type HealthResponse struct {
	OK              bool            `json:"ok"`
	ProtocolVersion string          `json:"protocolVersion"`
	InstanceID      string          `json:"instanceId"`
	StartedAt       int64           `json:"startedAt"`
	Extensions      []ExtensionDecl `json:"extensions"`
}

// BoundExtension binds one ExtensionDecl to the specific live extension service process hosting it.
type BoundExtension struct {
	ServiceID string
	Decl      ExtensionDecl
	Service   InstanceRecord
}

// WindowGroup aggregates ONE mpv window together with ALL concurrently attached L3 extension services
// sharing the same MpvPID.
type WindowGroup struct {
	WindowID      string
	MpvPID        int
	MpvSocket     string
	MpvConfigDir  string
	MediaTitle    string
	SanitizedPath string
	StartedAt     int64
	Extensions    []BoundExtension
}

// PublicInstance is the Admin-plane representation of an aggregated mpv window.
type PublicInstance struct {
	InstanceID  string          `json:"instanceId"` // canonical WindowID (e.g. "mpv-12345")
	Role        string          `json:"role"`       // "mpv" | "window"
	MpvPID      int             `json:"mpvPid"`
	MediaTitle  string          `json:"mediaTitle"`
	DisplayName string          `json:"displayName"`
	Extensions  []ExtensionDecl `json:"extensions,omitempty"`
	StartedAt   int64           `json:"startedAt"`
}

// CompanionPublicInstance is the LAN Companion representation of an aggregated mpv window,
// strictly stripped of local IPC paths, secrets, configFile, configMode, and Admin capabilities.
type CompanionPublicInstance struct {
	InstanceID  string                   `json:"instanceId"`
	MpvPID      int                      `json:"mpvPid"`
	MediaTitle  string                   `json:"mediaTitle"`
	DisplayName string                   `json:"displayName"`
	Extensions  []CompanionExtensionDecl `json:"extensions,omitempty"`
	StartedAt   int64                    `json:"startedAt"`
}

func (w WindowGroup) DisplayTitle() string {
	display := strings.TrimSpace(w.MediaTitle)
	if display == "" {
		display = SafeDisplayBase(w.SanitizedPath)
	}
	if display == "" && w.MpvPID > 0 {
		display = fmt.Sprintf("mpv #%d", w.MpvPID)
	}
	if display == "" {
		display = w.WindowID
	}
	return display
}

func (w WindowGroup) ToAdminPublic() PublicInstance {
	exts := make([]ExtensionDecl, 0, len(w.Extensions))
	for _, b := range w.Extensions {
		exts = append(exts, b.Decl)
	}
	role := "mpv"
	if len(exts) > 0 {
		role = "window"
	}
	return PublicInstance{
		InstanceID:  w.WindowID,
		Role:        role,
		MpvPID:      w.MpvPID,
		MediaTitle:  w.MediaTitle,
		DisplayName: w.DisplayTitle(),
		Extensions:  exts,
		StartedAt:   w.StartedAt,
	}
}

func (w WindowGroup) ToCompanionPublic() CompanionPublicInstance {
	exts := make([]CompanionExtensionDecl, 0, len(w.Extensions))
	for _, b := range w.Extensions {
		if b.Decl.Capabilities.CompanionManifest || b.Decl.Capabilities.CompanionState || b.Decl.Capabilities.CompanionTune || b.Decl.Capabilities.CompanionAction {
			exts = append(exts, b.Decl.ToCompanion())
		}
	}
	return CompanionPublicInstance{
		InstanceID:  w.WindowID,
		MpvPID:      w.MpvPID,
		MediaTitle:  w.MediaTitle,
		DisplayName: w.DisplayTitle(),
		Extensions:  exts,
		StartedAt:   w.StartedAt,
	}
}

// ValidatePluginID enforces the system-wide <ns>/<slug> regex (no dots, zero traversal risk).
func ValidatePluginID(id string) bool {
	return reValidPluginID.MatchString(strings.TrimSpace(id))
}

// ValidateExtensionDecl verifies ext-v1 extension metadata invariants.
func ValidateExtensionDecl(ext ExtensionDecl) error {
	if ext.ProtocolVersion != ProtocolVersionV1 {
		return fmt.Errorf("runtimehub: unsupported extension protocolVersion %q (expected %q)", ext.ProtocolVersion, ProtocolVersionV1)
	}
	if !ValidatePluginID(ext.PluginID) {
		return fmt.Errorf("runtimehub: invalid pluginId %q", ext.PluginID)
	}
	if strings.TrimSpace(ext.DisplayName) == "" {
		return fmt.Errorf("runtimehub: extension %s missing displayName", ext.PluginID)
	}
	for loc, label := range ext.DisplayNameL10n {
		if !reValidLocaleKey.MatchString(loc) || strings.TrimSpace(label) == "" {
			return fmt.Errorf("runtimehub: extension %s has invalid displayNameL10n entry %q=%q", ext.PluginID, loc, label)
		}
	}
	if ext.ConfigFile != "" {
		cf := strings.TrimSpace(ext.ConfigFile)
		if !reValidConfigFile.MatchString(cf) || strings.Contains(cf, "..") {
			return fmt.Errorf("runtimehub: extension %s has invalid configFile %q (must live inside script-opts/ without '..')", ext.PluginID, ext.ConfigFile)
		}
	}
	if ext.ConfigMode != "" && ext.ConfigMode != "0600" && ext.ConfigMode != "0644" {
		return fmt.Errorf("runtimehub: invalid configMode %q (must be 0600 or 0644)", ext.ConfigMode)
	}
	for _, r := range ext.AllowedCompanionRoutes {
		if !reValidCompanionRoute.MatchString(strings.TrimSpace(r)) {
			return fmt.Errorf("runtimehub: invalid allowedCompanionRoutes entry %q (must match exact 'GET|POST /ext/v1/companion/<name>', no wildcards)", r)
		}
	}
	return nil
}

// isStrictlyInsideDir verifies target is strictly inside baseDir using clean path-separator boundaries
// and resolving symlinks on the parent directory to prevent symlink escape.
func isStrictlyInsideDir(baseDir, target string) bool {
	if strings.TrimSpace(baseDir) == "" || strings.TrimSpace(target) == "" {
		return false
	}
	cleanBase := filepath.Clean(baseDir)
	if resolvedBase, err := filepath.EvalSymlinks(cleanBase); err == nil {
		cleanBase = filepath.Clean(resolvedBase)
	}
	cleanTarget := filepath.Clean(target)
	if !filepath.IsAbs(cleanTarget) {
		return false
	}
	parent := filepath.Dir(cleanTarget)
	if resolvedParent, err := filepath.EvalSymlinks(parent); err == nil {
		cleanTarget = filepath.Join(filepath.Clean(resolvedParent), filepath.Base(cleanTarget))
	}
	prefix := cleanBase + string(filepath.Separator)
	return strings.HasPrefix(cleanTarget, prefix)
}

// ValidateRPCTransport enforces strict cross-platform local-only RPC security:
//   - unix: <= 100 bytes, strictly inside 0700 runtimeDir (no '..' or symlink escape), ModeSocket + 0600, optional 64-hex rpcSecret
//   - tcp:  MUST bind loopback IP literal (127.0.0.1 or ::1) with valid port AND >= 32-byte hex rpcSecret
func ValidateRPCTransport(runtimeDir, rpcNetwork, rpcAddr, rpcSecret string) error {
	switch rpcNetwork {
	case "unix":
		addr := strings.TrimSpace(rpcAddr)
		if addr == "" {
			return fmt.Errorf("runtimehub: empty unix rpcAddr")
		}
		if len(addr) > 100 {
			return fmt.Errorf("runtimehub: unix rpcAddr exceeds 100-byte limit (%d bytes)", len(addr))
		}
		for _, seg := range strings.Split(filepath.ToSlash(addr), "/") {
			if seg == ".." {
				return fmt.Errorf("runtimehub: unix rpcAddr %q contains path traversal", addr)
			}
		}
		cleanAddr := filepath.Clean(addr)
		if runtimeDir != "" && !isStrictlyInsideDir(runtimeDir, cleanAddr) {
			return fmt.Errorf("runtimehub: unix rpcAddr %q must reside strictly inside runtimeDir %q", addr, runtimeDir)
		}
		if err := validateUnixSocketSecurity(runtimeDir, cleanAddr); err != nil {
			return err
		}
		sec := strings.TrimSpace(rpcSecret)
		if sec != "" {
			if len(sec) < 64 {
				return fmt.Errorf("runtimehub: unix rpcSecret must be empty or >= 64 hex chars")
			}
			if _, err := hex.DecodeString(sec); err != nil {
				return fmt.Errorf("runtimehub: unix rpcSecret must be valid hex")
			}
		}
		return nil
	case "tcp":
		host, portStr, err := net.SplitHostPort(strings.TrimSpace(rpcAddr))
		if err != nil {
			return fmt.Errorf("runtimehub: invalid tcp rpcAddr %q: %w", rpcAddr, err)
		}
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Unmap().IsLoopback() {
			return fmt.Errorf("runtimehub: tcp rpcAddr %q MUST use loopback IP literal (127.0.0.1 or ::1)", rpcAddr)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return fmt.Errorf("runtimehub: invalid tcp port in rpcAddr %q", rpcAddr)
		}
		sec := strings.TrimSpace(rpcSecret)
		if len(sec) < 64 {
			return fmt.Errorf("runtimehub: tcp rpcSecret must be at least 64 hex chars (32 bytes)")
		}
		if _, err := hex.DecodeString(sec); err != nil {
			return fmt.Errorf("runtimehub: tcp rpcSecret must be valid hex")
		}
		return nil
	default:
		return fmt.Errorf("runtimehub: unsupported rpcNetwork %q", rpcNetwork)
	}
}

// SafeDisplayBase returns only a filename or sanitized leaf title so local absolute paths never leak to LAN clients.
func SafeDisplayBase(p string) string {
	s := strings.TrimSpace(p)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 && idx+1 < len(s) {
		return s[idx+1:]
	}
	return s
}

func NewID(nBytes int) string {
	if nBytes <= 0 {
		nBytes = 8
	}
	buf := make([]byte, nBytes)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func instanceFilePath(runtimeDir, instanceID string) string {
	return filepath.Join(runtimeDir, "instances", instanceID+".json")
}

func isMatchingInstanceFilename(entryName, instanceID string) bool {
	if instanceID == "" || strings.ContainsAny(instanceID, `/\.`) {
		return false
	}
	return entryName == instanceID+".json"
}

func normalizeSocketForOS(sock string) string {
	s := strings.TrimSpace(sock)
	if s == "" {
		return ""
	}
	if runtime.GOOS == "windows" {
		return mpvipc.NormalizeWindowsPipeName(s)
	}
	return s
}

// Register atomically writes the transport-only instance record with 0600 permissions inside runtimeDir/instances/.
func Register(runtimeDir string, rec InstanceRecord) (string, error) {
	if rec.InstanceID == "" || strings.ContainsAny(rec.InstanceID, `/\.`) {
		return "", fmt.Errorf("runtimehub: invalid instanceId %q", rec.InstanceID)
	}
	rec.MpvSocket = normalizeSocketForOS(rec.MpvSocket)
	switch rec.Role {
	case "mpv":
		if rec.MpvPID <= 0 || strings.TrimSpace(rec.MpvSocket) == "" {
			return "", fmt.Errorf("runtimehub: role=mpv requires mpvPid and mpvSocket")
		}
	case "extension":
		if err := ValidateRPCTransport(runtimeDir, rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("runtimehub: invalid role %q (expected mpv or extension)", rec.Role)
	}

	dir := filepath.Join(runtimeDir, "instances")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return "", err
	}
	dst := instanceFilePath(runtimeDir, rec.InstanceID)
	tmp := dst + ".tmp." + NewID(4)
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return "", err
	}
	if err := AtomicReplaceFile(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	return dst, nil
}

// Unregister removes the instance metadata file (and unix RPC socket if strictly inside runtimeDir).
func Unregister(runtimeDir, instanceID string, rpcNetwork, rpcAddr string) {
	if runtimeDir == "" || instanceID == "" || strings.ContainsAny(instanceID, `/\.`) {
		return
	}
	_ = os.Remove(instanceFilePath(runtimeDir, instanceID))
	if rpcNetwork == "unix" && rpcAddr != "" && isStrictlyInsideDir(runtimeDir, rpcAddr) {
		_ = os.Remove(filepath.Clean(rpcAddr))
	}
}

// NewRPCClient returns a pooled Keep-Alive HTTP client configured for the extension's validated Unix or loopback TCP endpoint.
func NewRPCClient(rec InstanceRecord, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 12 * time.Second
	}
	tr := &http.Transport{
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     30 * time.Second,
	}
	if rec.RPCNetwork == "unix" {
		sockPath := rec.RPCAddr
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// RPCBaseURL returns the base URL for an extension service's local RPC server.
func RPCBaseURL(rec InstanceRecord) string {
	if rec.RPCNetwork == "unix" {
		return "http://unix"
	}
	return "http://" + rec.RPCAddr
}

// ProbeHealth queries GET /ext/v1/health to verify liveness, identity (anti-PID-reuse), and fetch validated extensions[].
func ProbeHealth(ctx context.Context, client *http.Client, runtimeDir string, rec InstanceRecord) (HealthResponse, error) {
	if err := ValidateRPCTransport(runtimeDir, rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		return HealthResponse{}, err
	}
	if client == nil {
		client = NewRPCClient(rec, 1500*time.Millisecond)
		defer client.CloseIdleConnections()
	}
	pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, RPCBaseURL(rec)+"/ext/v1/health", nil)
	if err != nil {
		return HealthResponse{}, err
	}
	if rec.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+rec.RPCSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return HealthResponse{}, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxHealthResponseBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return HealthResponse{}, fmt.Errorf("health endpoint returned HTTP %d", resp.StatusCode)
	}
	var body HealthResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxHealthResponseBytes)).Decode(&body); err != nil {
		return HealthResponse{}, fmt.Errorf("decode /ext/v1/health: %w", err)
	}
	if !body.OK || body.ProtocolVersion != ProtocolVersionV1 || body.InstanceID != rec.InstanceID {
		return HealthResponse{}, fmt.Errorf("health identity mismatch (ok=%v proto=%q id=%q want=%q)", body.OK, body.ProtocolVersion, body.InstanceID, rec.InstanceID)
	}
	if body.StartedAt <= 0 || (rec.StartedAt > 0 && body.StartedAt != rec.StartedAt) {
		return HealthResponse{}, fmt.Errorf("health startedAt mismatch (%d != %d)", body.StartedAt, rec.StartedAt)
	}
	if len(body.Extensions) == 0 {
		return HealthResponse{}, fmt.Errorf("health response returned empty extensions[]")
	}
	for _, ext := range body.Extensions {
		if err := ValidateExtensionDecl(ext); err != nil {
			return HealthResponse{}, err
		}
	}
	return body, nil
}

// ListRawRecords performs a strictly read-only scan of <runtimeDir>/instances/*.json
// without ever modifying or deleting registration files (used by `mpvhub ext-check`).
func ListRawRecords(runtimeDir string) ([]InstanceRecord, error) {
	dir := filepath.Join(runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var records []InstanceRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, entry.Name())) //nolint:gosec // G304: entry.Name() is a regular file from os.ReadDir(instances)
		if rerr != nil {
			continue
		}
		var rec InstanceRecord
		if jerr := json.Unmarshal(raw, &rec); jerr != nil {
			continue
		}
		if !isMatchingInstanceFilename(entry.Name(), rec.InstanceID) {
			continue
		}
		records = append(records, rec)
	}
	sort.Slice(records, func(i, j int) bool {
		if records[i].StartedAt != records[j].StartedAt {
			return records[i].StartedAt > records[j].StartedAt
		}
		return records[i].InstanceID < records[j].InstanceID
	})
	return records, nil
}

func isProcessConfirmedDead(rec InstanceRecord) bool {
	switch rec.Role {
	case "mpv":
		return rec.MpvPID <= 0 || !watchdog.IsParentAlive(rec.MpvPID)
	case "extension":
		return rec.PID <= 0 || !watchdog.IsParentAlive(rec.PID)
	default:
		return false
	}
}

type liveEntry struct {
	rec        InstanceRecord
	extensions []ExtensionDecl
}

func mergeWindowMetadata(wg *WindowGroup, rec InstanceRecord) {
	if wg.MpvSocket == "" && normalizeSocketForOS(rec.MpvSocket) != "" {
		wg.MpvSocket = normalizeSocketForOS(rec.MpvSocket)
	}
	if wg.MpvConfigDir == "" && strings.TrimSpace(rec.MpvConfigDir) != "" {
		wg.MpvConfigDir = strings.TrimSpace(rec.MpvConfigDir)
	}
	if wg.MediaTitle == "" && strings.TrimSpace(rec.MediaTitle) != "" {
		wg.MediaTitle = strings.TrimSpace(rec.MediaTitle)
	}
	if wg.SanitizedPath == "" && strings.TrimSpace(rec.SanitizedPath) != "" {
		wg.SanitizedPath = strings.TrimSpace(rec.SanitizedPath)
	}
	if rec.StartedAt > 0 && (wg.StartedAt == 0 || rec.StartedAt < wg.StartedAt) {
		wg.StartedAt = rec.StartedAt
	}
}

func mergeWindowExtensions(wg *WindowGroup, rec InstanceRecord, exts []ExtensionDecl) {
	for _, ext := range exts {
		replaced := false
		for i := range wg.Extensions {
			if wg.Extensions[i].Decl.PluginID != ext.PluginID {
				continue
			}
			if rec.StartedAt > wg.Extensions[i].Service.StartedAt {
				wg.Extensions[i] = BoundExtension{ServiceID: rec.InstanceID, Decl: ext, Service: rec}
			}
			replaced = true
			break
		}
		if !replaced {
			wg.Extensions = append(wg.Extensions, BoundExtension{
				ServiceID: rec.InstanceID,
				Decl:      ext,
				Service:   rec,
			})
		}
	}
}

// aggregateWindows groups validated live records into sorted WindowGroups.
func aggregateWindows(items []liveEntry) []WindowGroup {
	byKey := make(map[string]*WindowGroup)
	var order []string
	for _, item := range items {
		rec := item.rec
		winID := rec.InstanceID
		if rec.MpvPID > 0 {
			winID = fmt.Sprintf("mpv-%d", rec.MpvPID)
		}
		wg, exists := byKey[winID]
		if !exists {
			wg = &WindowGroup{
				WindowID:      winID,
				MpvPID:        rec.MpvPID,
				MpvSocket:     normalizeSocketForOS(rec.MpvSocket),
				MpvConfigDir:  strings.TrimSpace(rec.MpvConfigDir),
				MediaTitle:    strings.TrimSpace(rec.MediaTitle),
				SanitizedPath: strings.TrimSpace(rec.SanitizedPath),
				StartedAt:     rec.StartedAt,
			}
			byKey[winID] = wg
			order = append(order, winID)
		} else {
			mergeWindowMetadata(wg, rec)
		}
		if rec.Role == "extension" {
			mergeWindowExtensions(wg, rec, item.extensions)
		}
	}

	out := make([]WindowGroup, 0, len(order))
	for _, id := range order {
		wg := byKey[id]
		sort.Slice(wg.Extensions, func(i, j int) bool {
			return wg.Extensions[i].Decl.PluginID < wg.Extensions[j].Decl.PluginID
		})
		out = append(out, *wg)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].StartedAt != out[j].StartedAt {
			return out[i].StartedAt > out[j].StartedAt
		}
		return out[i].WindowID < out[j].WindowID
	})
	return out
}

func loadInstanceCandidates(runtimeDir string) ([]InstanceRecord, bool, error) {
	dir := filepath.Join(runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, true, nil
		}
		return nil, false, err
	}
	var candidates []InstanceRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, rerr := os.ReadFile(full) //nolint:gosec // G304: full is a regular file from os.ReadDir(instances)
		if rerr != nil {
			continue
		}
		var rec InstanceRecord
		if jerr := json.Unmarshal(raw, &rec); jerr != nil || rec.InstanceID == "" {
			_ = os.Remove(full)
			continue
		}
		if !isMatchingInstanceFilename(entry.Name(), rec.InstanceID) {
			continue
		}
		if isProcessConfirmedDead(rec) {
			Unregister(runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
			continue
		}
		candidates = append(candidates, rec)
	}
	return candidates, false, nil
}

func probeCandidateOneShot(ctx context.Context, runtimeDir string, r InstanceRecord) *liveEntry {
	if ctx.Err() != nil {
		return nil
	}
	if r.Role == "mpv" {
		if r.MpvPID > 0 && strings.TrimSpace(r.MpvSocket) != "" && watchdog.IsParentAlive(r.MpvPID) && ProbeMpvSocket(r.MpvSocket) {
			return &liveEntry{rec: r}
		}
		return nil
	}
	if r.Role != "extension" || r.PID <= 0 || !watchdog.IsParentAlive(r.PID) {
		return nil
	}
	health, herr := ProbeHealth(ctx, nil, runtimeDir, r)
	if herr != nil {
		return nil
	}
	return &liveEntry{rec: r, extensions: health.Extensions}
}

// ListWindows performs a fresh one-shot scan + concurrent /ext/v1/health probe (for CLI / tests).
// Long-lived Studio servers should use RuntimeIndex for O(1) memory hits and pooled Keep-Alive connections!
func ListWindows(ctx context.Context, runtimeDir string) ([]WindowGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	candidates, notExist, err := loadInstanceCandidates(runtimeDir)
	if err != nil {
		return nil, err
	}
	if notExist || len(candidates) == 0 {
		return nil, nil
	}

	results := make([]*liveEntry, len(candidates))
	var wg sync.WaitGroup
	for i, rec := range candidates {
		wg.Add(1)
		go func(idx int, r InstanceRecord) {
			defer wg.Done()
			results[idx] = probeCandidateOneShot(ctx, runtimeDir, r)
		}(i, rec)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var live []liveEntry
	for _, res := range results {
		if res != nil {
			live = append(live, *res)
		}
	}
	return aggregateWindows(live), nil
}

// FindWindow locates one aggregated live WindowGroup by WindowID (or fallback ServiceID).
func FindWindow(ctx context.Context, runtimeDir, windowID string) (*WindowGroup, error) {
	if windowID == "" || strings.ContainsAny(windowID, `/\.`) {
		return nil, os.ErrNotExist
	}
	wins, err := ListWindows(ctx, runtimeDir)
	if err != nil {
		return nil, err
	}
	return matchWindow(wins, windowID)
}

func matchWindow(wins []WindowGroup, windowID string) (*WindowGroup, error) {
	for i := range wins {
		if wins[i].WindowID == windowID {
			cp := wins[i]
			return &cp, nil
		}
		for _, ext := range wins[i].Extensions {
			if ext.ServiceID == windowID {
				cp := wins[i]
				return &cp, nil
			}
		}
	}
	return nil, os.ErrNotExist
}

// FindWindowExtension resolves (windowID, pluginID) to the exact live WindowGroup and hosting BoundExtension.
func FindWindowExtension(ctx context.Context, runtimeDir, windowID, pluginID string) (*WindowGroup, *BoundExtension, error) {
	wg, err := FindWindow(ctx, runtimeDir, windowID)
	if err != nil {
		return nil, nil, err
	}
	for i := range wg.Extensions {
		if wg.Extensions[i].Decl.PluginID == pluginID {
			b := wg.Extensions[i]
			return wg, &b, nil
		}
	}
	return wg, nil, os.ErrNotExist
}
