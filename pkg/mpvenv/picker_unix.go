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

// IsPickerSupported reports whether a native OS GUI file/directory dialog is available.
func IsPickerSupported() bool {
	if runtime.GOOS == "darwin" {
		_, err := exec.LookPath("osascript")
		return err == nil
	}
	if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		return false
	}
	if _, err := exec.LookPath("zenity"); err == nil {
		return true
	}
	if _, err := exec.LookPath("kdialog"); err == nil {
		return true
	}
	return false
}

// PickPath opens a native OS file or folder dialog.
// kind must be "mpv-bin" or "config-dir".
func PickPath(ctx context.Context, kind string) (selected string, cancelled bool, err error) {
	if !IsPickerSupported() {
		return "", false, errors.New("native file picker is unavailable in this environment")
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		if kind == "config-dir" {
			cmd = exec.CommandContext(cctx, "osascript", "-e", `POSIX path of (choose folder with prompt "Select mpv configuration directory")`)
		} else {
			cmd = exec.CommandContext(cctx, "osascript", "-e", `POSIX path of (choose file with prompt "Select mpv executable")`)
		}
	} else if _, zerr := exec.LookPath("zenity"); zerr == nil {
		if kind == "config-dir" {
			cmd = exec.CommandContext(cctx, "zenity", "--file-selection", "--directory", "--title=Select mpv config directory")
		} else {
			cmd = exec.CommandContext(cctx, "zenity", "--file-selection", "--title=Select mpv executable")
		}
	} else if _, kerr := exec.LookPath("kdialog"); kerr == nil {
		if kind == "config-dir" {
			cmd = exec.CommandContext(cctx, "kdialog", "--getexistingdirectory", os.Getenv("HOME"), "--title", "Select mpv config directory") //nolint:gosec // G204: invokes kdialog with HOME as initial directory
		} else {
			cmd = exec.CommandContext(cctx, "kdialog", "--getopenfilename", os.Getenv("HOME"), "--title", "Select mpv executable") //nolint:gosec // G204: invokes kdialog with HOME as initial directory
		}
	} else {
		return "", false, errors.New("neither zenity nor kdialog is installed")
	}

	out, runErr := cmd.Output()
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) && (ee.ExitCode() == 1 || ee.ExitCode() == 5) {
			return "", true, nil
		}
		return "", false, runErr
	}
	picked := strings.TrimSpace(string(out))
	if picked == "" {
		return "", true, nil
	}
	// If user selected mpv.app bundle on macOS, auto-resolve Contents/MacOS/mpv
	if runtime.GOOS == "darwin" && kind == "mpv-bin" && strings.HasSuffix(strings.TrimRight(picked, "/"), ".app") {
		inner := filepath.Join(picked, "Contents", "MacOS", "mpv")
		if st, serr := os.Stat(inner); serr == nil && !st.IsDir() { //nolint:gosec // G703: resolves Contents/MacOS/mpv inside user-picked .app bundle
			picked = inner
		}
	}
	return filepath.Clean(picked), false, nil
}
