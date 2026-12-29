package mpvenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// InstallHint provides platform-tailored guidance for installing upstream mpv cleanly.
type InstallHint struct {
	Platform    string `json:"platform"`
	HasWinget   bool   `json:"hasWinget,omitempty"`
	HasScoop    bool   `json:"hasScoop,omitempty"`
	HasBrew     bool   `json:"hasBrew,omitempty"`
	LinuxPkgMgr string `json:"linuxPkgMgr,omitempty"`
	Command     string `json:"command,omitempty"`
	DownloadURL string `json:"downloadUrl,omitempty"`
}

// EnvInfo describes the resolved mpv executable, active config directory, and platform hints.
type EnvInfo struct {
	OS              string      `json:"os"`
	Arch            string      `json:"arch"`
	MpvBin          string      `json:"mpvBin"`
	MpvFound        bool        `json:"mpvFound"`
	MpvKind         string      `json:"mpvKind,omitempty"` // native | flatpak
	ConfigDir       string      `json:"configDir"`
	ConfigSource    string      `json:"configSource"` // online | settings | env | portable | standard | flatpak | fallback
	IsPortable      bool        `json:"isPortable"`
	IINADetected    bool        `json:"iinaDetected,omitempty"`
	IINAWarning     string      `json:"iinaWarning,omitempty"`
	IINAWarningEN   string      `json:"iinaWarningEn,omitempty"`
	PickerSupported bool        `json:"pickerSupported"`
	InstallHint     InstallHint `json:"installHint"`
	CandidateDirs   []string    `json:"candidateDirs,omitempty"`
}

// DiscoverBinaryForConfig locates the mpv executable across platforms, also checking
// sibling executables next to explicitConfigDir (e.g. Windows portable_config -> ../mpv.exe).
func DiscoverBinaryForConfig(explicitMpvBin, explicitConfigDir string) (string, string, bool) {
	checkExplicit := func(raw string) (string, string, bool) {
		s := strings.TrimSpace(raw)
		if s == "" {
			return "", "", false
		}
		if IsFlatpakBinary(s) {
			if runtime.GOOS == "linux" && IsAllowedFlatpakBinary(s) {
				if _, err := exec.LookPath("flatpak"); err == nil {
					return FlatpakMpvSpec, "flatpak", true
				}
			}
			return "", "", false
		}
		if !IsAllowedMpvBinaryName(s) {
			return "", "", false
		}
		if st, err := os.Stat(s); err == nil && !st.IsDir() { //nolint:gosec // G703: s is validated by IsAllowedMpvBinaryName before stat check
			return filepath.Clean(s), "native", true
		}
		return "", "", false
	}

	if b, k, ok := checkExplicit(explicitMpvBin); ok {
		return b, k, true
	}
	if b, k, ok := checkExplicit(os.Getenv("MPV_BIN")); ok {
		return b, k, true
	}

	// Check sibling of explicitConfigDir before PATH so Windows portable_config matches its own mpv.exe!
	if dir := strings.TrimSpace(explicitConfigDir); dir != "" {
		name := "mpv"
		if runtime.GOOS == "windows" {
			name = "mpv.exe"
		}
		clean := filepath.Clean(dir)
		for _, cand := range []string{
			filepath.Join(filepath.Dir(clean), name),
			filepath.Join(clean, name),
		} {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, "native", true
			}
		}
	}

	name := "mpv"
	if runtime.GOOS == "windows" {
		name = "mpv.exe"
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p, "native", true
	}

	return discoverPlatformBinary(explicitConfigDir)
}

// DiscoverBinary locates the mpv executable across platforms.
func DiscoverBinary(explicit string) (string, bool) {
	bin, _, found := DiscoverBinaryForConfig(explicit, "")
	return bin, found
}

func isWindowsShimDir(dir string) bool {
	norm := strings.ToLower(filepath.ToSlash(filepath.Clean(dir)))
	for _, shim := range []string{"/winget/links", "/scoop/shims"} {
		if strings.HasSuffix(norm, shim) || strings.Contains(norm, shim+"/") {
			return true
		}
	}
	return false
}

// SuggestPortableConfigDir returns the sibling portable_config directory if mpvBin is a
// Windows portable mpv.exe with an existing portable_config folder beside it.
func SuggestPortableConfigDir(mpvBin string) string {
	b := strings.TrimSpace(mpvBin)
	if b == "" || IsFlatpakBinary(b) {
		return ""
	}
	binDir := filepath.Dir(filepath.Clean(b))
	if runtime.GOOS == "windows" && isWindowsShimDir(binDir) {
		return ""
	}
	cand := filepath.Join(binDir, "portable_config")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand
	}
	return ""
}

type configDirCandidate struct {
	dir      string
	source   string
	portable bool
}

func detectMacIINAWarning(info *EnvInfo) {
	if runtime.GOOS != "darwin" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return
	}
	iinaDir := filepath.Join(home, "Library", "Application Support", "com.colliderli.iina")
	if st, serr := os.Stat(iinaDir); serr == nil && st.IsDir() {
		info.IINADetected = true
		info.IINAWarning = "检测到 macOS IINA 配置目录；mpvhub 仅管理原版 mpv 配置目录（~/.config/mpv），不会改动 IINA 内部配置。"
		info.IINAWarningEN = "Detected macOS IINA config directory; mpvhub manages upstream mpv (~/.config/mpv) and will not modify IINA's internal settings."
	}
}

func collectPlatformConfigCandidates(bin, kind string) []configDirCandidate {
	var cands []configDirCandidate
	switch runtime.GOOS {
	case "windows":
		if pDir := SuggestPortableConfigDir(bin); pDir != "" {
			cands = append(cands, configDirCandidate{dir: pDir, source: "portable", portable: true})
		}
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			cands = append(cands, configDirCandidate{dir: filepath.Join(appData, "mpv"), source: "standard"})
		} else if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
			cands = append(cands, configDirCandidate{dir: filepath.Join(cfg, "mpv"), source: "standard"})
		}
	case "darwin":
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cands = append(cands,
				configDirCandidate{dir: filepath.Join(home, ".config", "mpv"), source: "standard"},
				configDirCandidate{dir: filepath.Join(home, ".mpv"), source: "standard"},
			)
		}
	default:
		home, homeErr := os.UserHomeDir()
		if kind == "flatpak" && homeErr == nil && home != "" {
			cands = append(cands, configDirCandidate{dir: filepath.Join(home, ".var", "app", "io.mpv.Mpv", "config", "mpv"), source: "flatpak"})
		}
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			cands = append(cands, configDirCandidate{dir: filepath.Join(xdg, "mpv"), source: "standard"})
		}
		if homeErr == nil && home != "" {
			cands = append(cands,
				configDirCandidate{dir: filepath.Join(home, ".config", "mpv"), source: "standard"},
				configDirCandidate{dir: filepath.Join(home, ".mpv"), source: "standard"},
				configDirCandidate{dir: filepath.Join(home, ".var", "app", "io.mpv.Mpv", "config", "mpv"), source: "flatpak"},
			)
		}
	}
	return cands
}

func dedupeCandidateDirs(cands []configDirCandidate) []string {
	seen := make(map[string]bool, len(cands))
	out := make([]string, 0, len(cands))
	for _, c := range cands {
		if !seen[c.dir] {
			seen[c.dir] = true
			out = append(out, c.dir)
		}
	}
	return out
}

func selectConfigCandidate(cands []configDirCandidate) (dir, source string, portable bool) {
	for _, c := range cands {
		if st, err := os.Stat(c.dir); err == nil && st.IsDir() {
			return c.dir, c.source, c.portable
		}
	}
	if len(cands) == 0 {
		return "", "", false
	}
	fallback := cands[0]
	for _, c := range cands {
		if !c.portable {
			fallback = c
			break
		}
	}
	src := "fallback"
	if runtime.GOOS == "windows" && !fallback.portable && fallback.source != "" {
		src = fallback.source
	}
	return fallback.dir, src, fallback.portable
}

// Discover resolves both mpv executable and mpv configuration directory using online-first
// (explicitConfigDir from Lua expand-path ~~/) with cross-platform offline fallback matrix.
func Discover(explicitConfigDir, explicitMpvBin string) EnvInfo {
	bin, kind, found := DiscoverBinaryForConfig(explicitMpvBin, explicitConfigDir)
	info := EnvInfo{
		OS:              runtime.GOOS,
		Arch:            runtime.GOARCH,
		MpvBin:          bin,
		MpvFound:        found,
		MpvKind:         kind,
		PickerSupported: IsPickerSupported(),
		InstallHint:     detectPlatformInstallHint(),
	}

	detectMacIINAWarning(&info)

	if dir := strings.TrimSpace(explicitConfigDir); dir != "" {
		info.ConfigDir = filepath.Clean(dir)
		info.ConfigSource = "online"
		info.IsPortable = strings.EqualFold(filepath.Base(info.ConfigDir), "portable_config")
		return info
	}

	if envHome := strings.TrimSpace(os.Getenv("MPV_HOME")); envHome != "" {
		info.ConfigDir = filepath.Clean(envHome)
		info.ConfigSource = "env"
		return info
	}

	cands := collectPlatformConfigCandidates(bin, kind)
	info.CandidateDirs = dedupeCandidateDirs(cands)
	info.ConfigDir, info.ConfigSource, info.IsPortable = selectConfigCandidate(cands)
	return info
}
