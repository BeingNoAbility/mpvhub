package mpvconf

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ErrInvalidBridgeOption indicates user-supplied mpvhub init parameters failed validation (HTTP 400).
var ErrInvalidBridgeOption = errors.New("invalid bridge option")

var reValidOpenKey = regexp.MustCompile(`^[A-Za-z0-9_+.,<>/-]{1,32}$`)

// BridgeStatus describes whether mpvhub's neutral mpv Lua bridge (scripts/mpvhub.lua)
// is installed and configured inside the user's mpv config directory.
type BridgeStatus struct {
	Installed  bool   `json:"installed"`
	UpToDate   bool   `json:"upToDate"`
	ScriptPath string `json:"scriptPath"`
	ConfPath   string `json:"confPath"`
	MpvhubBin  string `json:"mpvhubBin,omitempty"`
	OpenKey    string `json:"openKey,omitempty"`
	Locale     string `json:"locale,omitempty"`
}

// InspectBridge performs a zero-write check of scripts/mpvhub.lua and script-opts/mpvhub.conf.
func InspectBridge(configDir string, expectedLua []byte) BridgeStatus {
	if strings.TrimSpace(configDir) == "" {
		return BridgeStatus{}
	}
	scriptPath := filepath.Join(configDir, "scripts", "mpvhub.lua")
	confPath := filepath.Join(configDir, "script-opts", "mpvhub.conf")
	st := BridgeStatus{
		ScriptPath: scriptPath,
		ConfPath:   confPath,
	}
	if raw, err := os.ReadFile(scriptPath); err == nil { //nolint:gosec // G304: scriptPath is scoped to scripts/mpvhub.lua inside configDir
		st.Installed = true
		if len(expectedLua) > 0 && bytes.Equal(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")), bytes.ReplaceAll(expectedLua, []byte("\r\n"), []byte("\n"))) {
			st.UpToDate = true
		}
	}
	if rawConf, err := os.ReadFile(confPath); err == nil { //nolint:gosec // G304: confPath is scoped to script-opts/mpvhub.conf inside configDir
		kv, _ := ParseScriptOpts(rawConf)
		st.MpvhubBin = strings.TrimSpace(kv["mpvhub_bin"])
		st.OpenKey = strings.TrimSpace(kv["open_key"])
		st.Locale = strings.TrimSpace(kv["locale"])
	}
	return st
}

// InitBridge atomically installs (or updates) scripts/mpvhub.lua and writes the current
// mpvhub executable absolute path + optional open_key into script-opts/mpvhub.conf.
// Automatically takes reversible snapshots before overwriting any existing files and never
// modifies user-managed input.conf or mpv.conf.
func InitBridge(configDir, mpvhubBin, openKey string, luaSource []byte) (BridgeStatus, error) {
	if strings.TrimSpace(configDir) == "" {
		return BridgeStatus{}, fmt.Errorf("mpv config directory is empty")
	}
	if len(luaSource) == 0 {
		return BridgeStatus{}, fmt.Errorf("embedded mpvhub.lua source is empty")
	}
	if hasControlChar(mpvhubBin) {
		return BridgeStatus{}, fmt.Errorf("%w: mpvhub_bin must not contain control characters", ErrInvalidBridgeOption)
	}
	cleanKey := strings.TrimSpace(openKey)
	if hasControlChar(openKey) || (cleanKey != "" && !reValidOpenKey.MatchString(cleanKey)) {
		return BridgeStatus{}, fmt.Errorf("%w: invalid open_key %q (expected a single mpv key token like Ctrl+, or empty)", ErrInvalidBridgeOption, openKey)
	}

	absBin := strings.TrimSpace(mpvhubBin)
	if absBin != "" {
		if resolved, err := filepath.Abs(absBin); err == nil {
			absBin = resolved
		}
	}

	snapRoot := SnapshotsDir(configDir)
	scriptPath := filepath.Join(configDir, "scripts", "mpvhub.lua")
	_, scriptRev, err := ReadFileWithRevision(scriptPath)
	if err != nil {
		return BridgeStatus{}, fmt.Errorf("read scripts/mpvhub.lua: %w", err)
	}
	if _, conflict, werr := AtomicWriteWithCAS(configDir, scriptPath, snapRoot, "bridge-lua", luaSource, &scriptRev); werr != nil || conflict != nil {
		if werr != nil {
			return BridgeStatus{}, fmt.Errorf("write scripts/mpvhub.lua: %w", werr)
		}
		return BridgeStatus{}, fmt.Errorf("concurrent modification while writing scripts/mpvhub.lua")
	}

	confPath := filepath.Join(configDir, "script-opts", "mpvhub.conf")
	curConf, curRev, err := ReadFileWithRevision(confPath)
	if err != nil {
		return BridgeStatus{}, fmt.Errorf("read script-opts/mpvhub.conf: %w", err)
	}
	if len(curConf) == 0 {
		curConf = []byte("# mpvhub bridge configuration (managed by mpvhub init)\n")
	}
	updates := map[string]string{
		"open_key": strings.TrimSpace(openKey),
	}
	if absBin != "" {
		updates["mpvhub_bin"] = absBin
	}
	nextConf := UpdateScriptOpts(curConf, updates)
	if _, conflict, err := AtomicWriteWithCAS(configDir, confPath, snapRoot, "bridge-conf", nextConf, &curRev); err != nil || conflict != nil {
		if err != nil {
			return BridgeStatus{}, fmt.Errorf("write script-opts/mpvhub.conf: %w", err)
		}
		return BridgeStatus{}, fmt.Errorf("concurrent modification while writing script-opts/mpvhub.conf")
	}
	if absBin != "" {
		_ = WriteHostInfo(configDir, absBin)
	}
	return InspectBridge(configDir, luaSource), nil
}

// HostInfo records the current mpvhub executable absolute path inside ~~/.mpvhub/host.json
// so Lua plugin bridges (especially on Windows where mpvhub may not be on PATH) can reliably locate `mpvhub ext-serve`.
type HostInfo struct {
	MpvhubBin string `json:"mpvhubBin"`
}

// HostInfoRelPath is the canonical relative path under mpv's configDir for host binary discovery.
const HostInfoRelPath = ".mpvhub/host.json"

// WriteHostInfo atomically writes ~~/.mpvhub/host.json with the resolved mpvhub executable path.
func WriteHostInfo(configDir, mpvhubBin string) error {
	if strings.TrimSpace(configDir) == "" || strings.TrimSpace(mpvhubBin) == "" {
		return nil
	}
	if hasControlChar(mpvhubBin) {
		return fmt.Errorf("%w: mpvhubBin contains control characters", ErrInvalidBridgeOption)
	}
	absBin := strings.TrimSpace(mpvhubBin)
	if resolved, err := filepath.Abs(absBin); err == nil {
		absBin = resolved
	}
	raw, err := json.MarshalIndent(HostInfo{MpvhubBin: absBin}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	dst := filepath.Join(configDir, filepath.FromSlash(HostInfoRelPath))
	_, err = AtomicWriteFile(dst, raw)
	return err
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// SetBridgeLocale updates `locale=<val>` in script-opts/mpvhub.conf if the bridge script or conf
// already exists in configDir (never creates files in an uninitialized mpv config directory).
func SetBridgeLocale(configDir, locale string) error {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	loc := strings.TrimSpace(locale)
	if hasControlChar(loc) || strings.ContainsAny(loc, " \t\r\n=") {
		return fmt.Errorf("%w: invalid locale %q", ErrInvalidBridgeOption, locale)
	}
	scriptPath := filepath.Join(configDir, "scripts", "mpvhub.lua")
	confPath := filepath.Join(configDir, "script-opts", "mpvhub.conf")
	if !fileExists(scriptPath) && !fileExists(confPath) {
		return nil
	}
	curConf, curRev, err := ReadFileWithRevision(confPath)
	if err != nil {
		return err
	}
	if len(curConf) == 0 {
		curConf = []byte("# mpvhub bridge configuration (managed by mpvhub)\n")
	}
	nextConf := UpdateScriptOpts(curConf, map[string]string{"locale": loc})
	if string(nextConf) == string(curConf) {
		return nil
	}
	snapRoot := SnapshotsDir(configDir)
	_, conflict, werr := AtomicWriteWithCAS(configDir, confPath, snapRoot, "bridge-locale", nextConf, &curRev)
	if werr != nil {
		return werr
	}
	if conflict != nil {
		return fmt.Errorf("concurrent modification while updating script-opts/mpvhub.conf locale")
	}
	return nil
}
