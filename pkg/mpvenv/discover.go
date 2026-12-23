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
		if st, err := os.Stat(s); err == nil && !st.IsDir() {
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

// SuggestPortableConfigDir returns the sibling portable_config directory if mpvBin is a
// Windows portable mpv.exe with an existing portable_config folder beside it.
func SuggestPortableConfigDir(mpvBin string) string {
	b := strings.TrimSpace(mpvBin)
	if b == "" || IsFlatpakBinary(b) {
		return ""
	}
	cand := filepath.Join(filepath.Dir(filepath.Clean(b)), "portable_config")
	if st, err := os.Stat(cand); err == nil && st.IsDir() {
		return cand
	}
	return ""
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

	// macOS IINA read-only bilingual warning hint
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			iinaDir := filepath.Join(home, "Library", "Application Support", "com.colliderli.iina")
			if st, serr := os.Stat(iinaDir); serr == nil && st.IsDir() {
				info.IINADetected = true
				info.IINAWarning = "检测到 macOS IINA 配置目录；mpvhub 仅管理原版 mpv 配置目录（~/.config/mpv），不会改动 IINA 内部配置。"
				info.IINAWarningEN = "Detected macOS IINA config directory; mpvhub manages upstream mpv (~/.config/mpv) and will not modify IINA's internal settings."
			}
		}
	}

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

	type cand struct {
		dir      string
		source   string
		portable bool
	}
	var cands []cand

	if runtime.GOOS == "windows" {
		if bin != "" && !IsFlatpakBinary(bin) {
			pDir := filepath.Join(filepath.Dir(bin), "portable_config")
			cands = append(cands, cand{dir: pDir, source: "portable", portable: true})
		}
		if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
			cands = append(cands, cand{dir: filepath.Join(appData, "mpv"), source: "standard"})
		} else if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
			cands = append(cands, cand{dir: filepath.Join(cfg, "mpv"), source: "standard"})
		}
	} else if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cands = append(cands,
				cand{dir: filepath.Join(home, ".config", "mpv"), source: "standard"},
				cand{dir: filepath.Join(home, ".mpv"), source: "standard"},
			)
		}
	} else {
		if kind == "flatpak" {
			if home, err := os.UserHomeDir(); err == nil && home != "" {
				cands = append(cands, cand{dir: filepath.Join(home, ".var", "app", "io.mpv.Mpv", "config", "mpv"), source: "flatpak"})
			}
		}
		if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
			cands = append(cands, cand{dir: filepath.Join(xdg, "mpv"), source: "standard"})
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			cands = append(cands,
				cand{dir: filepath.Join(home, ".config", "mpv"), source: "standard"},
				cand{dir: filepath.Join(home, ".mpv"), source: "standard"},
				cand{dir: filepath.Join(home, ".var", "app", "io.mpv.Mpv", "config", "mpv"), source: "flatpak"},
			)
		}
	}

	seenCand := make(map[string]bool, len(cands))
	for _, c := range cands {
		if !seenCand[c.dir] {
			seenCand[c.dir] = true
			info.CandidateDirs = append(info.CandidateDirs, c.dir)
		}
	}
	for _, c := range cands {
		if st, err := os.Stat(c.dir); err == nil && st.IsDir() {
			info.ConfigDir = c.dir
			info.ConfigSource = c.source
			info.IsPortable = c.portable
			return info
		}
	}
	if len(cands) > 0 {
		info.ConfigDir = cands[0].dir
		info.ConfigSource = "fallback"
		info.IsPortable = cands[0].portable
	}
	return info
}
