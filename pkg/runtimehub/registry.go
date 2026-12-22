package runtimehub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

const ProtocolVersionV1 = "ext-v1"

var (
	reValidPluginID       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}/[a-z0-9][a-z0-9_-]{0,63}$`)
	reValidCompanionRoute = regexp.MustCompile(`^(GET|POST) /ext/v1/companion/[a-z0-9][a-z0-9_-]{0,63}$`)
)

// ExtensionCapabilities declares which fixed canonical /ext/v1/* endpoints an L3 extension serves.
type ExtensionCapabilities struct {
	AdminSchema       bool `json:"adminSchema,omitempty"`
	AdminTune         bool `json:"adminTune,omitempty"`
	AdminSave         bool `json:"adminSave,omitempty"`
	AdminAction       bool `json:"adminAction,omitempty"`
	CompanionManifest bool `json:"companionManifest,omitempty"`
	CompanionState    bool `json:"companionState,omitempty"`
	CompanionTune     bool `json:"companionTune,omitempty"`
	CompanionAction   bool `json:"companionAction,omitempty"`
}

// ExtensionDecl describes a frozen ext-v1 studio/companion extension exposed by a registered L3 service.
type ExtensionDecl struct {
	ProtocolVersion        string                `json:"protocolVersion"` // must be "ext-v1"
	PluginID               string                `json:"pluginId"`        // "<ns>/<slug>"
	DisplayName            string                `json:"displayName"`
	ConfigFile             string                `json:"configFile,omitempty"` // relative under script-opts/
	ConfigMode             string                `json:"configMode,omitempty"` // "0600" | "0644"
	Capabilities           ExtensionCapabilities `json:"capabilities"`
	AllowedCompanionRoutes []string              `json:"allowedCompanionRoutes,omitempty"` // exact "METHOD /ext/v1/companion/<name>"
}

// CompanionExtensionDecl strips all Admin-only fields (configFile, configMode, admin capabilities)
// before exposing extension metadata over the physically isolated LAN Companion plane.
type CompanionExtensionDecl struct {
	ProtocolVersion        string   `json:"protocolVersion"`
	PluginID               string   `json:"pluginId"`
	DisplayName            string   `json:"displayName"`
	CompanionManifest      bool     `json:"companionManifest,omitempty"`
	CompanionState         bool     `json:"companionState,omitempty"`
	CompanionTune          bool     `json:"companionTune,omitempty"`
	CompanionAction        bool     `json:"companionAction,omitempty"`
	AllowedCompanionRoutes []string `json:"allowedCompanionRoutes,omitempty"`
}

func (e ExtensionDecl) ToCompanion() CompanionExtensionDecl {
	return CompanionExtensionDecl{
		ProtocolVersion:        e.ProtocolVersion,
		PluginID:               e.PluginID,
		DisplayName:            e.DisplayName,
		CompanionManifest:      e.Capabilities.CompanionManifest,
		CompanionState:         e.Capabilities.CompanionState,
		CompanionTune:          e.Capabilities.CompanionTune,
		CompanionAction:        e.Capabilities.CompanionAction,
		AllowedCompanionRoutes: e.AllowedCompanionRoutes,
	}
}

// InstanceRecord stores local metadata for ONE registered process inside runtimeDir/instances/<id>.json:
//   - Role == "mpv":       lightweight mpv window registration (MpvPID + MpvSocket, no RPC server)
//   - Role == "extension": L3 extension service process bound to MpvPID (independent RPC server + Extensions[])
type InstanceRecord struct {
	InstanceID    string          `json:"instanceId"`
	Role          string          `json:"role"` // "mpv" | "extension"
	PID           int             `json:"pid"`
	MpvPID        int             `json:"mpvPid"`
	MpvSocket     string          `json:"mpvSocket,omitempty"`
	MpvConfigDir  string          `json:"mpvConfigDir,omitempty"`
	RPCNetwork    string          `json:"rpcNetwork,omitempty"` // "unix" | "tcp"
	RPCAddr       string          `json:"rpcAddr,omitempty"`
	RPCSecret     string          `json:"rpcSecret,omitempty"`
	MediaTitle    string          `json:"mediaTitle,omitempty"`
	SanitizedPath string          `json:"sanitizedPath,omitempty"`
	Extensions    []ExtensionDecl `json:"extensions,omitempty"`
	StartedAt     int64           `json:"startedAt"`
}

// BoundExtension binds one ExtensionDecl to the specific live extension service process hosting it.
type BoundExtension struct {
	ServiceID string
	Decl      ExtensionDecl
	Service   InstanceRecord
}

// WindowGroup aggregates ONE mpv window together with ALL concurrently attached L3 extension services
// sharing the same MpvPID (zero single-plugin deadlock).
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

// ValidatePluginID enforces the frozen system-wide <ns>/<slug> regex (no dots, zero traversal risk).
func ValidatePluginID(id string) bool {
	return reValidPluginID.MatchString(strings.TrimSpace(id))
}

// ValidateExtensionDecl verifies frozen ext-v1 extension metadata invariants.
func ValidateExtensionDecl(ext ExtensionDecl) error {
	if ext.ProtocolVersion != ProtocolVersionV1 {
		return fmt.Errorf("runtimehub: unsupported extension protocolVersion %q (expected %q)", ext.ProtocolVersion, ProtocolVersionV1)
	}
	if !ValidatePluginID(ext.PluginID) {
		return fmt.Errorf("runtimehub: invalid pluginId %q", ext.PluginID)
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

// ValidateRPCTransport enforces strict cross-platform local-only RPC security:
// - unix: non-empty local socket path
// - tcp:  MUST bind loopback only (127.0.0.1 or ::1) with valid port AND >= 32-byte hex rpcSecret!
func ValidateRPCTransport(rpcNetwork, rpcAddr, rpcSecret string) error {
	switch rpcNetwork {
	case "unix":
		if strings.TrimSpace(rpcAddr) == "" {
			return fmt.Errorf("runtimehub: empty unix rpcAddr")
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

// Register atomically writes the instance record with 0600 permissions inside runtimeDir/instances/.
func Register(runtimeDir string, rec InstanceRecord) (string, error) {
	if rec.InstanceID == "" || strings.ContainsAny(rec.InstanceID, `/\.`) {
		return "", fmt.Errorf("runtimehub: invalid instanceId %q", rec.InstanceID)
	}
	switch rec.Role {
	case "mpv":
		if rec.MpvPID <= 0 || strings.TrimSpace(rec.MpvSocket) == "" {
			return "", fmt.Errorf("runtimehub: role=mpv requires mpvPid and mpvSocket")
		}
	case "extension":
		if err := ValidateRPCTransport(rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
			return "", err
		}
		for _, ext := range rec.Extensions {
			if err := ValidateExtensionDecl(ext); err != nil {
				return "", err
			}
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

// Unregister removes the instance metadata file (and unix RPC socket if owned inside runtimeDir).
func Unregister(runtimeDir, instanceID string, rpcNetwork, rpcAddr string) {
	if runtimeDir == "" || instanceID == "" || strings.ContainsAny(instanceID, `/\.`) {
		return
	}
	_ = os.Remove(instanceFilePath(runtimeDir, instanceID))
	if rpcNetwork == "unix" && rpcAddr != "" && strings.HasPrefix(rpcAddr, runtimeDir) {
		_ = os.Remove(rpcAddr)
	}
}

// NewRPCClient returns a stdlib HTTP client configured for the extension's validated Unix or loopback TCP endpoint.
func NewRPCClient(rec InstanceRecord, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	tr := &http.Transport{
		DisableKeepAlives: true,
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

// Ping verifies an extension service's /ext/v1/ping endpoint is alive, speaks ext-v1,
// and returns the exact matching instanceId and startedAt (guarding against PID reuse).
func Ping(ctx context.Context, rec InstanceRecord) bool {
	if err := ValidateRPCTransport(rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	client := NewRPCClient(rec, 350*time.Millisecond)
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, RPCBaseURL(rec)+"/ext/v1/ping", nil)
	if err != nil {
		return false
	}
	if rec.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+rec.RPCSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		ProtocolVersion string `json:"protocolVersion"`
		InstanceID      string `json:"instanceId"`
		StartedAt       int64  `json:"startedAt"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false
	}
	if body.ProtocolVersion != ProtocolVersionV1 || body.InstanceID != rec.InstanceID {
		return false
	}
	if rec.StartedAt > 0 && body.StartedAt > 0 && body.StartedAt != rec.StartedAt {
		return false
	}
	return true
}

func isInstanceAlive(ctx context.Context, rec InstanceRecord) bool {
	if rec.Role == "mpv" {
		if rec.MpvPID <= 0 || strings.TrimSpace(rec.MpvSocket) == "" || !watchdog.IsParentAlive(rec.MpvPID) {
			return false
		}
		return ProbeMpvSocket(rec.MpvSocket)
	}
	if rec.Role != "extension" {
		return false
	}
	if err := ValidateRPCTransport(rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		return false
	}
	for _, ext := range rec.Extensions {
		if err := ValidateExtensionDecl(ext); err != nil {
			return false
		}
	}
	return rec.PID > 0 && watchdog.IsParentAlive(rec.PID) && Ping(ctx, rec)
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
		raw, rerr := os.ReadFile(filepath.Join(dir, entry.Name()))
		if rerr != nil {
			continue
		}
		var rec InstanceRecord
		if jerr := json.Unmarshal(raw, &rec); jerr != nil {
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

// ListLive reads ALL live process descriptors (both role="mpv" and every concurrent role="extension"),
// reaps ONLY corrupted files or confirmed-dead processes (NEVER deleting files/sockets of an alive process
// on transient Ping failures or caller context cancellation), and runs Ping/socket probes in parallel.
func ListLive(ctx context.Context, runtimeDir string) ([]InstanceRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := filepath.Join(runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var candidates []InstanceRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, rerr := os.ReadFile(full)
		if rerr != nil {
			continue
		}
		var rec InstanceRecord
		if jerr := json.Unmarshal(raw, &rec); jerr != nil || rec.InstanceID == "" {
			_ = os.Remove(full)
			continue
		}
		// ONLY reap when the owning OS process is confirmed dead!
		if isProcessConfirmedDead(rec) {
			Unregister(runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
			continue
		}
		candidates = append(candidates, rec)
	}

	if len(candidates) == 0 {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Probe all alive candidates concurrently so slow extensions never stall 600ms SSE polls.
	aliveFlags := make([]bool, len(candidates))
	var wg sync.WaitGroup
	for i, rec := range candidates {
		wg.Add(1)
		go func(idx int, r InstanceRecord) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			aliveFlags[idx] = isInstanceAlive(ctx, r)
		}(i, rec)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var live []InstanceRecord
	for i, ok := range aliveFlags {
		if ok {
			live = append(live, candidates[i])
		}
	}
	sort.Slice(live, func(i, j int) bool {
		if live[i].StartedAt != live[j].StartedAt {
			return live[i].StartedAt > live[j].StartedAt
		}
		return live[i].InstanceID < live[j].InstanceID
	})
	return live, nil
}

// ListWindows aggregates all live mpv registrations and concurrent L3 extension services by MpvPID,
// allowing 1 mpv window to cleanly host N independent L3 extensions with distinct RPC endpoints.
func ListWindows(ctx context.Context, runtimeDir string) ([]WindowGroup, error) {
	live, err := ListLive(ctx, runtimeDir)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]*WindowGroup)
	var order []string
	for _, rec := range live {
		winID := rec.InstanceID
		if rec.MpvPID > 0 {
			winID = fmt.Sprintf("mpv-%d", rec.MpvPID)
		}
		wg, exists := byKey[winID]
		if !exists {
			wg = &WindowGroup{
				WindowID:      winID,
				MpvPID:        rec.MpvPID,
				MpvSocket:     strings.TrimSpace(rec.MpvSocket),
				MpvConfigDir:  strings.TrimSpace(rec.MpvConfigDir),
				MediaTitle:    strings.TrimSpace(rec.MediaTitle),
				SanitizedPath: strings.TrimSpace(rec.SanitizedPath),
				StartedAt:     rec.StartedAt,
			}
			byKey[winID] = wg
			order = append(order, winID)
		} else {
			if wg.MpvSocket == "" && strings.TrimSpace(rec.MpvSocket) != "" {
				wg.MpvSocket = strings.TrimSpace(rec.MpvSocket)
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
		if rec.Role == "extension" {
			for _, ext := range rec.Extensions {
				// Keep newest service if the exact same pluginId registered twice for the same window
				replaced := false
				for i := range wg.Extensions {
					if wg.Extensions[i].Decl.PluginID == ext.PluginID {
						if rec.StartedAt > wg.Extensions[i].Service.StartedAt {
							wg.Extensions[i] = BoundExtension{ServiceID: rec.InstanceID, Decl: ext, Service: rec}
						}
						replaced = true
						break
					}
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
	return out, nil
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
	for i := range wins {
		if wins[i].WindowID == windowID {
			return &wins[i], nil
		}
		for _, ext := range wins[i].Extensions {
			if ext.ServiceID == windowID {
				return &wins[i], nil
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
			return wg, &wg.Extensions[i], nil
		}
	}
	return wg, nil, os.ErrNotExist
}
