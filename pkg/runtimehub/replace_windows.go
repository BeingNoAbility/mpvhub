//go:build windows

package runtimehub

import (
	"syscall"
	"unsafe"
)

var (
	kernel32Mod      = syscall.NewLazyDLL("kernel32.dll")
	moveFileExWProc  = kernel32Mod.NewProc("MoveFileExW")
)

const (
	movefileReplaceExisting = 0x1
	movefileWriteThrough    = 0x8
)

// AtomicReplaceFile replaces dst with tmp using MoveFileExW(REPLACE_EXISTING|WRITE_THROUGH).
func AtomicReplaceFile(tmp, dst string) error {
	srcPtr, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	r1, _, callErr := moveFileExWProc.Call(
		uintptr(unsafe.Pointer(srcPtr)),
		uintptr(unsafe.Pointer(dstPtr)),
		uintptr(movefileReplaceExisting|movefileWriteThrough),
	)
	if r1 == 0 {
		return callErr
	}
	return nil
}
