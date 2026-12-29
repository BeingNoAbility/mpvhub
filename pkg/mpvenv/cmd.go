package mpvenv

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	FlatpakPrefix   = "flatpak:"
	FlatpakMpvAppID = "io.mpv.Mpv"
	FlatpakMpvSpec  = FlatpakPrefix + FlatpakMpvAppID
)

// IsFlatpakBinary reports whether mpvBin uses the flatpak: prefix.
func IsFlatpakBinary(mpvBin string) bool {
	return strings.HasPrefix(strings.TrimSpace(mpvBin), FlatpakPrefix)
}

// IsAllowedFlatpakBinary strictly allowlists ONLY "flatpak:io.mpv.Mpv" to prevent
// Flatpak CLI flag injection (e.g. "flatpak:--command=/bin/sh").
func IsAllowedFlatpakBinary(mpvBin string) bool {
	return strings.TrimSpace(mpvBin) == FlatpakMpvSpec
}

// IsAllowedMpvBinaryName checks whether the executable basename matches an official mpv binary name
// (mpv, mpv.exe, mpv.com, mpv-*, mpv_*) to prevent executing arbitrary host binaries as mpv.
func IsAllowedMpvBinaryName(binPath string) bool {
	s := strings.TrimSpace(binPath)
	if s == "" {
		return false
	}
	if IsFlatpakBinary(s) {
		return IsAllowedFlatpakBinary(s) && runtime.GOOS == "linux"
	}
	base := strings.ToLower(filepath.Base(filepath.Clean(s)))
	if base == "mpv" || base == "mpv.exe" || base == "mpv.com" {
		return true
	}
	if strings.HasPrefix(base, "mpv-") || strings.HasPrefix(base, "mpv_") {
		return true
	}
	return false
}

// VerifyMpvExecutable validates that mpvBin is an allowlisted mpv binary (or Linux flatpak:io.mpv.Mpv)
// and probes `<mpvBin> --version` with a strict 3-second timeout, asserting the output begins with mpv.
func VerifyMpvExecutable(ctx context.Context, mpvBin string) (string, error) {
	clean := strings.TrimSpace(mpvBin)
	if clean == "" {
		return "", errors.New("empty mpv executable path")
	}
	if !IsAllowedMpvBinaryName(clean) {
		return "", fmt.Errorf("invalid_mpv_binary: %q is not an allowed mpv executable name", clean)
	}
	if IsFlatpakBinary(clean) {
		if _, err := exec.LookPath("flatpak"); err != nil {
			return "", errors.New("invalid_mpv_binary: flatpak command not found")
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := BuildMpvCommand(cctx, clean, nil, "--version").CombinedOutput()
	firstLine := ""
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		if t := strings.TrimSpace(line); t != "" {
			firstLine = t
			break
		}
	}
	if err != nil && !strings.HasPrefix(strings.ToLower(firstLine), "mpv ") {
		return "", fmt.Errorf("invalid_mpv_binary: failed to probe --version (%w)", err)
	}
	if !strings.HasPrefix(strings.ToLower(firstLine), "mpv ") {
		return "", fmt.Errorf("invalid_mpv_binary: executable did not report an mpv version header (got %q)", firstLine)
	}
	return firstLine, nil
}

// FlatpakAppID returns the strictly allowlisted Flatpak application ID (always io.mpv.Mpv).
func FlatpakAppID(mpvBin string) string {
	return FlatpakMpvAppID
}

// FlatpakCommit returns a deterministic cache key string for a Flatpak app installation.
func FlatpakCommit(ctx context.Context, appID string) string {
	if appID != FlatpakMpvAppID {
		return FlatpakMpvAppID
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "flatpak", "info", "--show-commit", appID) //nolint:gosec // G204: appID is strictly allowlisted to io.mpv.Mpv
	applyHiddenWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return appID
	}
	return strings.TrimSpace(string(out))
}

// BuildMpvCommand creates an *exec.Cmd invoking either a native mpv binary OR
// `flatpak run --command=mpv [--filesystem=<dir>...] io.mpv.Mpv` transparently.
// extraFSRoots grants read/write access to isolated temporary directories (dry-run, sandbox, IPC socket dir)
// strictly when running inside Flatpak.
func BuildMpvCommand(ctx context.Context, mpvBin string, extraFSRoots []string, mpvArgs ...string) *exec.Cmd {
	if IsFlatpakBinary(mpvBin) {
		args := []string{"run", "--command=mpv"}
		seen := make(map[string]bool, len(extraFSRoots))
		for _, dir := range extraFSRoots {
			d := strings.TrimSpace(dir)
			if d == "" || strings.HasPrefix(d, "-") || seen[d] {
				continue
			}
			seen[d] = true
			args = append(args, "--filesystem="+d)
		}
		args = append(args, FlatpakMpvAppID)
		args = append(args, mpvArgs...)
		var cmd *exec.Cmd
		if ctx != nil {
			cmd = exec.CommandContext(ctx, "flatpak", args...)
		} else {
			cmd = exec.Command("flatpak", args...)
		}
		applyHiddenWindow(cmd)
		return cmd
	}
	var cmd *exec.Cmd
	if ctx != nil {
		cmd = exec.CommandContext(ctx, mpvBin, mpvArgs...) //nolint:gosec // G204: invokes validated mpv executable
	} else {
		cmd = exec.Command(mpvBin, mpvArgs...) //nolint:gosec // G204: invokes validated mpv executable
	}
	applyHiddenWindow(cmd)
	return cmd
}
