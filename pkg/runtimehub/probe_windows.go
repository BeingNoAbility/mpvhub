//go:build windows

package runtimehub

import (
	"strings"
	"syscall"
	"unsafe"
)

const (
	errorSemTimeout = syscall.Errno(121)
	errorPipeBusy   = syscall.Errno(231)
)

var (
	rtKernel32         = syscall.NewLazyDLL("kernel32.dll")
	procWaitNamedPipeW = rtKernel32.NewProc("WaitNamedPipeW")
)

// ProbeMpvSocket checks whether a Windows Named Pipe (\\.\pipe\mpvhub-<pid>) exists
// using Win32 WaitNamedPipeW(path, 1ms), avoiding os.Stat false negatives when the pipe is busy.
func ProbeMpvSocket(sockPath string) bool {
	s := strings.TrimSpace(sockPath)
	if s == "" {
		return false
	}
	pathPtr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return false
	}
	r1, _, callErr := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(pathPtr)), 1)
	if r1 != 0 {
		return true
	}
	if errno, ok := callErr.(syscall.Errno); ok {
		return errno == errorSemTimeout || errno == errorPipeBusy
	}
	return false
}
