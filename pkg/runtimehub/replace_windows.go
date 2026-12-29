//go:build windows

package runtimehub

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32Mod     = syscall.NewLazyDLL("kernel32.dll")
	moveFileExWProc = kernel32Mod.NewProc("MoveFileExW")
)

const (
	movefileReplaceExisting = 0x1
	movefileWriteThrough    = 0x8
	errorAccessDenied       = syscall.Errno(5)
	errorSharingViolation   = syscall.Errno(32)
	atomicReplaceMaxRetries = 8
)

func isRetryableReplaceErr(err error) bool {
	return errors.Is(err, errorSharingViolation) || errors.Is(err, errorAccessDenied)
}

// AtomicReplaceFile replaces dst with tmp using MoveFileExW(REPLACE_EXISTING|WRITE_THROUGH),
// retrying transient Win32 sharing/access conflicts (ERROR_SHARING_VIOLATION=32, ERROR_ACCESS_DENIED=5)
// caused by concurrent readers or AV scanners with bounded backoff (8 attempts, 10ms..40ms).
func AtomicReplaceFile(tmp, dst string) error {
	srcPtr, err := syscall.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	dstPtr, err := syscall.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	var lastErr error
	for attempt := 0; attempt < atomicReplaceMaxRetries; attempt++ {
		r1, _, callErr := moveFileExWProc.Call(
			uintptr(unsafe.Pointer(srcPtr)), //nolint:gosec // G103: Win32 MoveFileExW requires UTF-16 source path pointer
			uintptr(unsafe.Pointer(dstPtr)), //nolint:gosec // G103: Win32 MoveFileExW requires UTF-16 destination path pointer
			uintptr(movefileReplaceExisting|movefileWriteThrough),
		)
		if r1 != 0 {
			return nil
		}
		lastErr = callErr
		if !isRetryableReplaceErr(callErr) || attempt == atomicReplaceMaxRetries-1 {
			return callErr
		}
		backoff := time.Duration(10+attempt*5) * time.Millisecond
		if backoff > 40*time.Millisecond {
			backoff = 40 * time.Millisecond
		}
		time.Sleep(backoff)
	}
	return lastErr
}
