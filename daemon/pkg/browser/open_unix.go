//go:build !windows

package browser

import (
	"errors"
	"os/exec"
	"runtime"
)

func openPlatform(safeURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", safeURL)
	case "linux", "freebsd", "openbsd", "netbsd":
		cmd = exec.Command("xdg-open", safeURL)
	default:
		return errors.New("unsupported OS for opening external browser")
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
