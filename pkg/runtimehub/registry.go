package runtimehub

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

// ExtensionDecl describes a plugin-neutral studio/companion extension exposed by a 1:1 instance.
type ExtensionDecl struct {
	PluginID                  string   `json:"pluginId"`
	DisplayName               string   `json:"displayName"`
	ConfigFile                string   `json:"configFile,omitempty"`
	AdminSchemaEndpoint       string   `json:"adminSchemaEndpoint,omitempty"`
	AdminValidateEndpoint     string   `json:"adminValidateEndpoint,omitempty"`
	AdminReloadEndpoint       string   `json:"adminReloadEndpoint,omitempty"`
	CompanionManifestEndpoint string   `json:"companionManifestEndpoint,omitempty"`
	AllowedCompanionRoutes    []string `json:"allowedCompanionRoutes,omitempty"`
}

// InstanceRecord stores local metadata for one live 1:1 mpv companion process.
type InstanceRecord struct {
	InstanceID    string          `json:"instanceId"`
	Kind          string          `json:"kind"`
	PID           int             `json:"pid"`
	MpvPID        int             `json:"mpvPid"`
	MpvSocket     string          `json:"mpvSocket,omitempty"`
	MpvConfigDir  string          `json:"mpvConfigDir,omitempty"`
	RPCNetwork    string          `json:"rpcNetwork"`
	RPCAddr       string          `json:"rpcAddr"`
	RPCSecret     string          `json:"rpcSecret,omitempty"`
	MediaTitle    string          `json:"mediaTitle,omitempty"`
	SanitizedPath string          `json:"sanitizedPath,omitempty"`
	Extensions    []ExtensionDecl `json:"extensions,omitempty"`
	StartedAt     int64           `json:"startedAt"`
}

// PublicInstance strips local IPC secrets and raw filesystem paths before exposing over HTTP/LAN.
type PublicInstance struct {
	InstanceID  string          `json:"instanceId"`
	Kind        string          `json:"kind"`
	PID         int             `json:"pid"`
	MpvPID      int             `json:"mpvPid"`
	MediaTitle  string          `json:"mediaTitle"`
	DisplayName string          `json:"displayName"`
	Extensions  []ExtensionDecl `json:"extensions,omitempty"`
	StartedAt   int64           `json:"startedAt"`
}

func (r InstanceRecord) ToPublic() PublicInstance {
	display := strings.TrimSpace(r.MediaTitle)
	if display == "" {
		display = SafeDisplayBase(r.SanitizedPath)
	}
	if display == "" {
		display = fmt.Sprintf("mpv #%d", r.MpvPID)
	}
	return PublicInstance{
		InstanceID:  r.InstanceID,
		Kind:        r.Kind,
		PID:         r.PID,
		MpvPID:      r.MpvPID,
		MediaTitle:  r.MediaTitle,
		DisplayName: display,
		Extensions:  r.Extensions,
		StartedAt:   r.StartedAt,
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
	if rec.InstanceID == "" {
		return "", fmt.Errorf("runtimehub: empty instanceId")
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
	if runtimeDir == "" || instanceID == "" {
		return
	}
	_ = os.Remove(instanceFilePath(runtimeDir, instanceID))
	if rpcNetwork == "unix" && rpcAddr != "" && strings.HasPrefix(rpcAddr, runtimeDir) {
		_ = os.Remove(rpcAddr)
	}
}

// NewRPCClient returns a stdlib HTTP client configured for the instance's Unix or loopback TCP endpoint.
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

// RPCBaseURL returns the base URL for an instance's local RPC server.
func RPCBaseURL(rec InstanceRecord) string {
	if rec.RPCNetwork == "unix" {
		return "http://unix"
	}
	return "http://" + rec.RPCAddr
}

// Ping verifies an instance's RPC endpoint is alive and returns the exact matching instanceId
// (guarding against OS PID reuse on Windows and Unix).
func Ping(ctx context.Context, rec InstanceRecord) bool {
	if rec.RPCAddr == "" {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	client := NewRPCClient(rec, 350*time.Millisecond)
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, RPCBaseURL(rec)+"/v1/ping", nil)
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
		InstanceID string `json:"instanceId"`
		StartedAt  int64  `json:"startedAt"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return false
	}
	if body.InstanceID != rec.InstanceID {
		return false
	}
	if rec.StartedAt > 0 && body.StartedAt > 0 && body.StartedAt != rec.StartedAt {
		return false
	}
	return true
}

func isInstanceAlive(ctx context.Context, rec InstanceRecord) bool {
	if rec.Kind == "mpv" && rec.RPCAddr == "" {
		if rec.MpvPID <= 0 || strings.TrimSpace(rec.MpvSocket) == "" || !watchdog.IsParentAlive(rec.MpvPID) {
			return false
		}
		if runtime.GOOS != "windows" {
			if _, err := os.Stat(rec.MpvSocket); err != nil {
				return false
			}
		}
		return true
	}
	return rec.PID > 0 && watchdog.IsParentAlive(rec.PID) && Ping(ctx, rec)
}

// ListLive reads all instance descriptors, reaps stale/dead records (verifying both PID liveness and /v1/ping),
// and returns surviving instances ordered newest-first.
func ListLive(ctx context.Context, runtimeDir string) ([]InstanceRecord, error) {
	dir := filepath.Join(runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var live []InstanceRecord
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
		if !isInstanceAlive(ctx, rec) {
			Unregister(runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
			continue
		}
		live = append(live, rec)
	}
	// Deduplicate by MpvPID: when both mpvhub.lua (kind:"mpv") and an extension daemon (RPCAddr/Extensions)
	// attach to the same mpv window, keep the richer extension record so Admin/Companion never show duplicates.
	isRich := func(r InstanceRecord) bool {
		return strings.TrimSpace(r.RPCAddr) != "" || len(r.Extensions) > 0
	}
	bestByMpvPID := make(map[int]InstanceRecord)
	var deduped []InstanceRecord
	for _, rec := range live {
		if rec.MpvPID <= 0 {
			deduped = append(deduped, rec)
			continue
		}
		prev, exists := bestByMpvPID[rec.MpvPID]
		if !exists {
			bestByMpvPID[rec.MpvPID] = rec
			continue
		}
		curRich, prevRich := isRich(rec), isRich(prev)
		if (curRich && !prevRich) ||
			(curRich == prevRich && rec.StartedAt > prev.StartedAt) ||
			(curRich == prevRich && rec.StartedAt == prev.StartedAt && rec.InstanceID < prev.InstanceID) {
			bestByMpvPID[rec.MpvPID] = rec
		}
	}
	for _, rec := range bestByMpvPID {
		deduped = append(deduped, rec)
	}
	live = deduped
	sort.Slice(live, func(i, j int) bool {
		if live[i].StartedAt != live[j].StartedAt {
			return live[i].StartedAt > live[j].StartedAt
		}
		return live[i].InstanceID < live[j].InstanceID
	})
	return live, nil
}

// FindLive returns one verified live instance by ID.
func FindLive(ctx context.Context, runtimeDir, instanceID string) (*InstanceRecord, error) {
	if instanceID == "" || strings.ContainsAny(instanceID, `/\.`) {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(instanceFilePath(runtimeDir, instanceID))
	if err != nil {
		return nil, err
	}
	var rec InstanceRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, err
	}
	if !isInstanceAlive(ctx, rec) {
		Unregister(runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
		return nil, os.ErrNotExist
	}
	return &rec, nil
}
