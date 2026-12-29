//go:build windows

package settings

import (
	"syscall"
	"unsafe"
)

var (
	kernel32Locale               = syscall.NewLazyDLL("kernel32.dll")
	procGetUserDefaultLocaleName = kernel32Locale.NewProc("GetUserDefaultLocaleName")
)

func detectPlatformLocale() string {
	if err := procGetUserDefaultLocaleName.Find(); err != nil {
		return ""
	}
	// LOCALE_NAME_MAX_LENGTH is 85 WCHARs on Windows.
	buf := make([]uint16, 85)
	r0, _, _ := procGetUserDefaultLocaleName.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
	)
	if r0 == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf)
}
