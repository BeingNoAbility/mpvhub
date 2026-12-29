//go:build windows

package singleinst

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const errorAlreadyExists = syscall.Errno(183)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
)

type Lock struct {
	mu          sync.Mutex
	runtimeDir  string
	handle      syscall.Handle
	controlSock string
}

func mutexNameForDir(runtimeDir string) string {
	who := os.Getenv("USERNAME")
	if u, err := user.Current(); err == nil && u.Username != "" {
		who = u.Username
	}
	normDir := strings.ToLower(filepath.Clean(runtimeDir))
	sum := sha256.Sum256([]byte(who + "|" + normDir))
	return "Local\\mpvhub-studio-" + hex.EncodeToString(sum[:8])
}

// TryAcquire acquires a Windows Named Mutex scoped to the current user and normalized runtime directory.
// Passing bInitialOwner=0 uses kernel object existence (ERROR_ALREADY_EXISTS) rather than thread ownership,
// avoiding cross-thread ReleaseMutex ERROR_NOT_OWNER failures in Go's M:N scheduler.
func TryAcquire(runtimeDir string) (*Lock, bool, error) {
	namePtr, err := syscall.UTF16PtrFromString(mutexNameForDir(runtimeDir))
	if err != nil {
		return nil, false, err
	}
	r1, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr))) //nolint:gosec // G103: Win32 CreateMutexW requires UTF-16 mutex name pointer
	if r1 == 0 {
		return nil, false, callErr
	}
	h := syscall.Handle(r1)
	if errors.Is(callErr, errorAlreadyExists) {
		_ = syscall.CloseHandle(h)
		return nil, false, nil
	}
	return &Lock{runtimeDir: runtimeDir, handle: h}, true, nil
}

// Release deletes studio.json before closing the Windows mutex handle.
func (l *Lock) Release() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.handle == 0 {
		return
	}
	_ = os.Remove(descriptorPath(l.runtimeDir))
	_ = syscall.CloseHandle(l.handle)
	l.handle = 0
}
