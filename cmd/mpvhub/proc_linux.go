//go:build linux

package main

import (
	"os/exec"
	"syscall"
	"time"
)

func prepareChildProcess(cmd *exec.Cmd) {
	// Pdeathsig guarantees the Linux kernel immediately delivers SIGTERM to the child
	// even if mpvhub ext-serve itself is terminated with SIGKILL (e.g. mpv aborting a non-detached subprocess).
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGTERM,
	}
}

type childProcGuard struct {
	pgid int
}

func attachChildProcGuard(cmd *exec.Cmd) (*childProcGuard, error) {
	if cmd == nil || cmd.Process == nil {
		return &childProcGuard{}, nil
	}
	return &childProcGuard{pgid: cmd.Process.Pid}, nil
}

// KillTree sends SIGTERM to the child's entire process group, waits up to 2s, then SIGKILLs stragglers.
func (g *childProcGuard) KillTree(waitDone <-chan struct{}) {
	if g == nil || g.pgid <= 0 {
		return
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGTERM)
	if waitDone != nil {
		select {
		case <-waitDone:
			return
		case <-time.After(2 * time.Second):
		}
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGKILL)
	if waitDone != nil {
		select {
		case <-waitDone:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (g *childProcGuard) Close() {}
