package mpvenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// EnvInfo describes the resolved mpv executable, active config directory, and platform hints.
type EnvInfo struct {
	OS             string   `json:"os"`
	Arch           string   `json:"arch"`
	MpvBin         string   `json:"mpvBin"`
	MpvFound       bool     `json:"mpvFound"`
	ConfigDir      string   `json:"configDir"`
	ConfigSource   string   `json:"configSource"` // online | env | portable | standard | flatpak | fallback
	IsPortable     bool     `json:"isPortable"`
	IINADetected   bool     `json:"iinaDetected,omitempty"`
	IINAWarning    string   `json:"iinaWarning,omitempty"`
	CandidateDirs  []string `json:"candidateDirs,omitempty"`
}

// DiscoverBinary locates the mpv executable across platforms.
func DiscoverBinary(explicit string) (string, bool) {
	if s := strings.TrimSpace(explicit); s != "" {
		if st, err := os.Stat(s); err == nil && !st.IsDir() {
			return s, true
		}
	}
	if envBin := strings.TrimSpace(os.Getenv("MPV_BIN")); envBin != "" {
		if st, err := os.Stat(envBin); err == nil && !st.IsDir() {
			return envBin, true
		}
	}
	name := "mpv"
	if runtime.GOOS == "windows" {
		name = "mpv.exe"
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p, true
	}

	var common []string
	switch runtime.GOOS {
	case "darwin":
		common = []string{
			"/opt/homebrew/bin/mpv",
			"/usr/local/bin/mpv",
			"/Applications/mpv.app/Contents/MacOS/mpv",
		}
	case "windows":
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			common = append(common,
				filepath.Join(home, "scoop", "shims", "mpv.exe"),
				filepath.Join(home, "scoop", "apps", "mpv", "current", "mpv.exe"),
			)
		}
		common = append(common,
			`C:\Program Files\mpv\mpv.exe`,
			`C:\mpv\mpv.exe`,
		)
	default:
		common = []string{"/usr/bin/mpv", "/usr/local/bin/mpv"}
	}
	for _, cand := range common {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, true
		}
	}
	return "", false
}

// Discover resolves both mpv executable and mpv configuration directory using online-first
// (explicitConfigDir from Lua expand-path ~~/) with cross-platform offline fallback matrix.
func Discover(explicitConfigDir, explicitMpvBin string) EnvInfo {
	bin, found := DiscoverBinary(explicitMpvBin)
	info := EnvInfo{
		OS:       runtime.GOOS,
		Arch:     runtime.GOARCH,
		MpvBin:   bin,
		MpvFound: found,
	}

	// macOS IINA read-only warning hint
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			iinaDir := filepath.Join(home, "Library", "Application Support", "com.colliderli.iina")
			if st, serr := os.Stat(iinaDir); serr == nil && st.IsDir() {
				info.IINADetected = true
				info.IINAWarning = "检测到 macOS IINA 配置目录；mpvhub 仅管理原生 mpv 配置目录（~/.config/mpv），不会改动 IINA 内部配置。"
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
		if bin != "" {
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

	for _, c := range cands {
		info.CandidateDirs = append(info.CandidateDirs, c.dir)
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
