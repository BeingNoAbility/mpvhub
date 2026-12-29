//go:build windows

package osd

import (
	"os/exec"
	"testing"
)

func TestConfigurePromptCmdSetsCreateNoWindow(t *testing.T) {
	cmd := exec.Command("powershell", "-NoProfile", "-Command", "Write-Output ok")
	configurePromptCmd(cmd)
	if cmd.SysProcAttr == nil {
		t.Fatal("expected SysProcAttr to be populated on Windows")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Fatal("expected SysProcAttr.HideWindow == true")
	}
	if cmd.SysProcAttr.CreationFlags != 0x08000000 {
		t.Fatalf("expected SysProcAttr.CreationFlags == 0x08000000 (CREATE_NO_WINDOW), got 0x%x", cmd.SysProcAttr.CreationFlags)
	}
}
