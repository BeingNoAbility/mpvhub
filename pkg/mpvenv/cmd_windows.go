//go:build windows

package mpvenv

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

// applyHiddenWindow suppresses console window flashing (CREATE_NO_WINDOW)
// for headless Windows subprocesses without hiding GUI windows.
func applyHiddenWindow(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
