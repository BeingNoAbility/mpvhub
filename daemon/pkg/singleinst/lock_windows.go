//go:build windows

package singleinst

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/user"
	"sync"
	"syscall"
	"unsafe"
)

const errorAlreadyExists = syscall.Errno(183)

var (
	kernel32          = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW  = kernel32.NewProc("CreateMutexW")
	procReleaseMutex  = kernel32.NewProc("ReleaseMutex")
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
	sum := sha256.Sum256([]byte(who + "|" + runtimeDir))
	return "Local\\mpvhub-studio-" + hex.EncodeToString(sum[:8])
}

// TryAcquire acquires a Windows Named Mutex scoped to the current user and runtime directory.
func TryAcquire(runtimeDir string) (*Lock, bool, error) {
	namePtr, err := syscall.UTF16PtrFromString(mutexNameForDir(runtimeDir))
	if err != nil {
		return nil, false, err
	}
	r1, _, callErr := procCreateMutexW.Call(0, 1, uintptr(unsafe.Pointer(namePtr)))
	if r1 == 0 {
		return nil, false, callErr
	}
	h := syscall.Handle(r1)
	if callErr == errorAlreadyExists {
		_ = syscall.CloseHandle(h)
		return nil, false, nil
	}
	return &Lock{runtimeDir: runtimeDir, handle: h}, true, nil
}

// Release deletes studio.json before releasing and closing the Windows mutex.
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
	_, _, _ = procReleaseMutex.Call(uintptr(l.handle))
	_ = syscall.CloseHandle(l.handle)
	l.handle = 0
}
