//go:build linux

package procguard

import (
	"os/exec"
	"syscall"
	"time"
)

// Prepare configures the child process group and Linux Pdeathsig so the kernel immediately
// delivers SIGTERM to the child if the supervisor dies unexpectedly.
func Prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:   true,
		Pdeathsig: syscall.SIGTERM,
	}
}

// Guard tracks a started child process tree for clean cross-platform termination.
type Guard struct {
	pgid int
}

// Attach binds a Guard to an already-started child process.
func Attach(cmd *exec.Cmd) (*Guard, error) {
	if cmd == nil || cmd.Process == nil {
		return &Guard{}, nil
	}
	return &Guard{pgid: cmd.Process.Pid}, nil
}

// KillTree sends SIGTERM to the child's entire process group, waits up to 2s, then SIGKILLs stragglers.
func (g *Guard) KillTree(waitDone <-chan struct{}) {
	if g == nil || g.pgid <= 0 {
		return
	}
	if waitDone != nil {
		select {
		case <-waitDone:
			return
		default:
		}
	}
	_ = syscall.Kill(-g.pgid, syscall.SIGTERM)
	if waitDone != nil {
		select {
		case <-waitDone:
			return
		case <-time.After(2 * time.Second):
		}
		select {
		case <-waitDone:
			return
		default:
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

// Close releases any OS handles held by the guard.
func (g *Guard) Close() {}
