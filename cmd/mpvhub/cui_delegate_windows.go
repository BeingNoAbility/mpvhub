//go:build windows && cui_shim

package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// maybeDelegateStudioToGUI launches the sibling GUI binary (mpvhub.exe) when the lightweight
// console entry (mpvhub.com) is asked to start Studio interactively, keeping the terminal free
// while ensuring the embedded WebUI runs with -H=windowsgui (zero console window flicker).
// When noBrowser is true (-no-browser / --no-browser), delegation is skipped so Studio runs
// directly in mpvhub.com, prints the loopback bootstrap URL to stdout, and honors Ctrl-C.
func maybeDelegateStudioToGUI(args []string, noBrowser bool) (bool, error) {
	if noBrowser {
		return false, nil
	}
	guiExe := resolveBridgeBinaryPath()
	if guiExe == "" || !strings.EqualFold(filepath.Ext(guiExe), ".exe") {
		return false, nil
	}
	cmdArgs := append([]string{"studio"}, args...)
	//nolint:gosec // G204: guiExe is validated sibling mpvhub.exe next to current executable
	cmd := exec.Command(guiExe, cmdArgs...)
	if err := cmd.Start(); err != nil {
		return true, fmt.Errorf("launch sibling %s: %w", filepath.Base(guiExe), err)
	}
	fmt.Printf("mpvhub Studio launched via %s (PID %d). Run `mpvhub stop` or click Quit in WebUI to stop.\n", filepath.Base(guiExe), cmd.Process.Pid)
	return true, nil
}

// resolveBridgeBinaryPath resolves sibling mpvhub.exe so `mpvhub init` invoked from mpvhub.com
// configures scripts/mpvhub.lua to launch the zero-console-flash GUI executable.
func resolveBridgeBinaryPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	cand := filepath.Join(filepath.Dir(exe), "mpvhub.exe")
	if st, serr := os.Stat(cand); serr == nil && !st.IsDir() {
		return cand
	}
	return exe
}
