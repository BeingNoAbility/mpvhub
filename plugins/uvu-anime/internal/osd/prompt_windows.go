//go:build windows

package osd

import (
	"os/exec"
	"syscall"
)

const createNoWindow = 0x08000000

func configurePromptCmd(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}
