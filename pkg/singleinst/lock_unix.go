//go:build !windows

package singleinst

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

type Lock struct {
	mu          sync.Mutex
	runtimeDir  string
	file        *os.File
	controlSock string
}

// TryAcquire acquires a non-blocking per-user exclusive flock on <runtimeDir>/studio.lock.
func TryAcquire(runtimeDir string) (*Lock, bool, error) {
	lockPath := filepath.Join(runtimeDir, "studio.lock")
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304: lockPath is scoped inside the per-user runtimeDir
	if err != nil {
		return nil, false, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return &Lock{runtimeDir: runtimeDir, file: f}, true, nil
}

// Release removes studio.json and control socket BEFORE releasing the flock.
func (l *Lock) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return
	}
	_ = os.Remove(descriptorPath(l.runtimeDir))
	if l.controlSock != "" {
		_ = os.Remove(l.controlSock)
	}
	_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
	_ = l.file.Close()
	l.file = nil
}
