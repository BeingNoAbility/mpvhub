//go:build !windows

package osd

import "os/exec"

func configurePromptCmd(_ *exec.Cmd) {}
