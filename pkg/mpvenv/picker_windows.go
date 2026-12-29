//go:build windows

package mpvenv

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

const (
	ofnFileMustExist = 0x00001000
	ofnPathMustExist = 0x00000800
	ofnNoChangeDir   = 0x00000008
	bifReturnOnlyFS  = 0x00000001
	bifNewDialog     = 0x00000040
	winPickerBufLen  = 4096
)

type openFileNameW struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        unsafe.Pointer
	dwReserved        uint32
	flagsEx           uint32
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

var (
	comdlg32                = syscall.NewLazyDLL("comdlg32.dll")
	procGetOpenFileNameW    = comdlg32.NewProc("GetOpenFileNameW")
	shell32Picker           = syscall.NewLazyDLL("shell32.dll")
	procSHBrowseForFolderW  = shell32Picker.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDList = shell32Picker.NewProc("SHGetPathFromIDListW")
	ole32Picker             = syscall.NewLazyDLL("ole32.dll")
	procCoInitPicker        = ole32Picker.NewProc("CoInitializeEx")
	procCoUninitPicker      = ole32Picker.NewProc("CoUninitialize")
	procCoTaskMemFree       = ole32Picker.NewProc("CoTaskMemFree")
)

// IsPickerSupported is always true on desktop Windows via built-in Win32 dialogs.
func IsPickerSupported() bool {
	return true
}

// PickPath opens a native Win32 OpenFileDialog or BrowseForFolderDialog with zero console flash.
func PickPath(ctx context.Context, kind string) (selected string, cancelled bool, err error) {
	type res struct {
		path      string
		cancelled bool
		err       error
	}
	ch := make(chan res, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := procCoInitPicker.Call(0, 0x2) // COINIT_APARTMENTTHREADED
		if hr == 0 || hr == 1 {
			defer func() { _, _, _ = procCoUninitPicker.Call() }()
		}

		if kind == "config-dir" {
			title, _ := syscall.UTF16PtrFromString("Select mpv configuration directory")
			disp := make([]uint16, winPickerBufLen)
			bi := browseInfoW{
				pszDisplayName: &disp[0],
				lpszTitle:      title,
				ulFlags:        bifReturnOnlyFS | bifNewDialog,
			}
			pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi))) //nolint:gosec // G103: Win32 SHBrowseForFolderW requires BROWSEINFOW struct pointer
			if pidl == 0 {
				ch <- res{cancelled: true}
				return
			}
			defer func() { _, _, _ = procCoTaskMemFree.Call(pidl) }()
			outBuf := make([]uint16, winPickerBufLen)
			ok, _, _ := procSHGetPathFromIDList.Call(pidl, uintptr(unsafe.Pointer(&outBuf[0]))) //nolint:gosec // G103: Win32 SHGetPathFromIDListW writes into UTF-16 buffer pointer
			if ok == 0 {
				ch <- res{err: errors.New("failed to resolve selected directory path")}
				return
			}
			p := strings.TrimSpace(syscall.UTF16ToString(outBuf))
			if p == "" {
				ch <- res{cancelled: true}
				return
			}
			ch <- res{path: filepath.Clean(p)}
			return
		}

		// File picker for mpv.exe
		filter := []uint16{}
		for _, part := range []string{"mpv executable (mpv.exe;mpv.com)", "mpv.exe;mpv.com", "All files (*.*)", "*.*"} {
			u, _ := syscall.UTF16FromString(part)
			filter = append(filter, u...)
		}
		filter = append(filter, 0)

		buf := make([]uint16, winPickerBufLen)
		title, _ := syscall.UTF16PtrFromString("Select mpv.exe")
		ofn := openFileNameW{
			lStructSize: uint32(unsafe.Sizeof(openFileNameW{})),
			lpstrFilter: &filter[0],
			lpstrFile:   &buf[0],
			nMaxFile:    winPickerBufLen,
			lpstrTitle:  title,
			flags:       ofnFileMustExist | ofnPathMustExist | ofnNoChangeDir,
		}
		ok, _, _ := procGetOpenFileNameW.Call(uintptr(unsafe.Pointer(&ofn))) //nolint:gosec // G103: Win32 GetOpenFileNameW requires OPENFILENAMEW struct pointer
		if ok == 0 {
			ch <- res{cancelled: true}
			return
		}
		p := strings.TrimSpace(syscall.UTF16ToString(buf))
		if p == "" {
			ch <- res{cancelled: true}
			return
		}
		ch <- res{path: filepath.Clean(p)}
	}()

	select {
	case r := <-ch:
		return r.path, r.cancelled, r.err
	case <-ctx.Done():
		return "", false, ctx.Err()
	}
}
