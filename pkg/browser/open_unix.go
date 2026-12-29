//go:build !windows

package browser

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// ErrHeadless is returned when no graphical display session (X11/Wayland) or browser launcher exists.
var ErrHeadless = errors.New("headless environment detected (no DISPLAY/WAYLAND_DISPLAY or xdg-open)")

func openPlatform(safeURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", safeURL) //nolint:gosec // G204: invokes macOS system open with validated browser URL
	case "linux", "freebsd", "openbsd", "netbsd":
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return ErrHeadless
		}
		if _, err := exec.LookPath("xdg-open"); err != nil {
			return ErrHeadless
		}
		cmd = exec.Command("xdg-open", safeURL) //nolint:gosec // G204: invokes xdg-open with validated browser URL
	default:
		return errors.New("unsupported OS for opening external browser")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
