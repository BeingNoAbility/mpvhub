//go:build !windows

package mpvenv

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func commonUnixMpvPaths(explicitConfigDir string) []string {
	var common []string
	if dir := strings.TrimSpace(explicitConfigDir); dir != "" {
		clean := filepath.Clean(dir)
		common = append(common,
			filepath.Join(filepath.Dir(clean), "mpv"),
			filepath.Join(clean, "mpv"),
		)
	}

	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		common = append(common,
			"/opt/homebrew/bin/mpv",
			"/usr/local/bin/mpv",
			"/opt/local/bin/mpv",
			"/Applications/mpv.app/Contents/MacOS/mpv",
		)
		if home != "" {
			common = append(common,
				filepath.Join(home, "Applications", "mpv.app", "Contents", "MacOS", "mpv"),
				filepath.Join(home, ".nix-profile", "bin", "mpv"),
			)
		}
		common = append(common, "/run/current-system/sw/bin/mpv")
	default:
		common = append(common,
			"/usr/bin/mpv",
			"/usr/local/bin/mpv",
			"/snap/bin/mpv",
			"/run/current-system/sw/bin/mpv",
		)
		if home != "" {
			common = append(common, filepath.Join(home, ".nix-profile", "bin", "mpv"))
		}
	}
	return common
}

func discoverDarwinSpotlightMpv() (string, bool) {
	if runtime.GOOS != "darwin" {
		return "", false
	}
	mdfind, err := exec.LookPath("mdfind")
	if err != nil || mdfind == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	out, oerr := exec.CommandContext(ctx, mdfind, "kMDItemCFBundleIdentifier == 'io.mpv'").Output() //nolint:gosec // G204: invokes macOS mdfind with fixed bundle ID query
	cancel()
	if oerr != nil {
		return "", false
	}
	for _, line := range strings.Split(string(out), "\n") {
		appPath := strings.TrimSpace(line)
		if appPath == "" {
			continue
		}
		cand := filepath.Join(appPath, "Contents", "MacOS", "mpv")
		if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
			return cand, true
		}
	}
	return "", false
}

func discoverLinuxFlatpakMpv() (string, bool) {
	if runtime.GOOS != "linux" {
		return "", false
	}
	fp, err := exec.LookPath("flatpak")
	if err != nil || fp == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	err = exec.CommandContext(ctx, fp, "info", "io.mpv.Mpv").Run() //nolint:gosec // G204: invokes flatpak info for allowlisted io.mpv.Mpv app ID
	cancel()
	if err != nil {
		return "", false
	}
	return FlatpakPrefix + "io.mpv.Mpv", true
}

func discoverPlatformBinary(explicitConfigDir string) (string, string, bool) {
	for _, cand := range commonUnixMpvPaths(explicitConfigDir) {
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, "native", true
		}
	}
	if cand, ok := discoverDarwinSpotlightMpv(); ok {
		return cand, "native", true
	}
	if cand, ok := discoverLinuxFlatpakMpv(); ok {
		return cand, "flatpak", true
	}
	return "", "", false
}

func detectPlatformInstallHint() InstallHint {
	hint := InstallHint{
		Platform:    runtime.GOOS,
		DownloadURL: "https://mpv.io/installation/",
	}
	if runtime.GOOS == "darwin" {
		if _, err := exec.LookPath("brew"); err == nil {
			hint.HasBrew = true
			hint.Command = "brew install mpv"
		} else {
			hint.Command = "brew install mpv"
		}
		return hint
	}

	// Linux package manager detection
	for _, item := range []struct {
		bin string
		id  string
		cmd string
	}{
		{"apt-get", "apt", "sudo apt install mpv"},
		{"pacman", "pacman", "sudo pacman -S mpv"},
		{"dnf", "dnf", "sudo dnf install mpv"},
		{"zypper", "zypper", "sudo zypper install mpv"},
		{"flatpak", "flatpak", "flatpak install flathub io.mpv.Mpv"},
	} {
		if _, err := exec.LookPath(item.bin); err == nil {
			hint.LinuxPkgMgr = item.id
			hint.Command = item.cmd
			return hint
		}
	}
	hint.Command = "flatpak install flathub io.mpv.Mpv"
	return hint
}

// RunGuidedMpvInstall is only supported for Windows winget one-click installation.
func RunGuidedMpvInstall(ctx context.Context) (string, error) {
	return "", errors.New("one-click installer is only available on Windows with winget; use the shown package manager command")
}
