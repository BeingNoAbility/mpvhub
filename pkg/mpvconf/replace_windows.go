//go:build windows

package mpvconf

import (
	"syscall"
	"unsafe"
)

const (
	movefileReplaceExisting = 0x1
	movefileWriteThrough    = 0x8
)

var (
	kernel32Conf    = syscall.NewLazyDLL("kernel32.dll")
	procMoveFileExW = kernel32Conf.NewProc("MoveFileExW")
)

func atomicReplace(tmpPath, dstPath string) error {
	srcPtr, err := syscall.UTF16PtrFromString(tmpPath)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dstPath)
	if err != nil {
		return err
	}
	r1, _, callErr := procMoveFileExW.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(dstPtr)),
		uintptr(movefileReplaceExisting|movefileWriteThrough),
	)
	if r1 == 0 {
		return callErr
	}
	return nil
}
