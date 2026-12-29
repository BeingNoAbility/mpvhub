//go:build !windows

package mpvenv

import "os/exec"

func applyHiddenWindow(cmd *exec.Cmd) {}
