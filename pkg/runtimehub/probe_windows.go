//go:build windows

package runtimehub

import (
	"errors"
	"syscall"
	"unsafe"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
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
// using Win32 WaitNamedPipeW(path, 1ms), normalizing mpv shorthand pipe names first and
// avoiding os.Stat false negatives when the pipe is busy.
func ProbeMpvSocket(sockPath string) bool {
	s := mpvipc.NormalizeWindowsPipeName(sockPath)
	if s == "" {
		return false
	}
	pathPtr, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		return false
	}
	r1, _, callErr := procWaitNamedPipeW.Call(uintptr(unsafe.Pointer(pathPtr)), 1) //nolint:gosec // G103: Win32 WaitNamedPipeW requires UTF-16 pipe name pointer
	if r1 != 0 {
		return true
	}
	var errno syscall.Errno
	if errors.As(callErr, &errno) {
		return errno == errorSemTimeout || errno == errorPipeBusy
	}
	return false
}
