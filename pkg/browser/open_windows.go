//go:build windows

package browser

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	coinitApartmentThreaded = 0x2
	coinitDisableOLE1DDE    = 0x4
	swShowNormal            = 1
)

var (
	ole32              = syscall.NewLazyDLL("ole32.dll")
	procCoInitializeEx = ole32.NewProc("CoInitializeEx")
	procCoUninitialize = ole32.NewProc("CoUninitialize")
	shell32            = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW  = shell32.NewProc("ShellExecuteW")
)

// openPlatform opens safeURL via Win32 ShellExecuteW on a dedicated STA COM thread
// so URL fragments (#token=...) are preserved verbatim and cmd.exe/rundll32 are never invoked.
func openPlatform(safeURL string) error {
	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitializeEx.Call(0, uintptr(coinitApartmentThreaded|coinitDisableOLE1DDE))
		// S_OK (0) or S_FALSE (1) require matching CoUninitialize; RPC_E_CHANGED_MODE does not.
		if hr == 0 || hr == 1 {
			defer func() { _, _, _ = procCoUninitialize.Call() }()
		}

		verbPtr, err := syscall.UTF16PtrFromString("open")
		if err != nil {
			errCh <- err
			return
		}
		urlPtr, err := syscall.UTF16PtrFromString(safeURL)
		if err != nil {
			errCh <- err
			return
		}
		r1, _, callErr := procShellExecuteW.Call(
			0,
			uintptr(unsafe.Pointer(verbPtr)), //nolint:gosec // G103: Win32 ShellExecuteW requires UTF-16 verb pointer
			uintptr(unsafe.Pointer(urlPtr)),  //nolint:gosec // G103: Win32 ShellExecuteW requires UTF-16 URL pointer
			0,
			0,
			uintptr(swShowNormal),
		)
		if r1 <= 32 {
			errCh <- fmt.Errorf("ShellExecuteW failed (code=%d): %w", r1, callErr)
			return
		}
		errCh <- nil
	}()
	return <-errCh
}
