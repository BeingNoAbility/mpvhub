//go:build windows

package mpvenv

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

const (
	hkeyCurrentUser  = uintptr(0x80000001)
	hkeyLocalMachine = uintptr(0x80000002)
	keyQueryValue    = 0x0001
	regSZ            = 1
	regExpandSZ      = 2
)

var (
	advapi32         = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyEx = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryVal  = advapi32.NewProc("RegQueryValueExW")
	procRegCloseKey  = advapi32.NewProc("RegCloseKey")
)

func readRegistryString(root uintptr, subkey, valueName string) string {
	sk, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return ""
	}
	var hKey uintptr
	r0, _, _ := procRegOpenKeyEx.Call(root, uintptr(unsafe.Pointer(sk)), 0, keyQueryValue, uintptr(unsafe.Pointer(&hKey))) //nolint:gosec // G103: Win32 RegOpenKeyExW requires UTF-16 subkey and HKEY pointers
	if r0 != 0 {
		return ""
	}
	defer func() { _, _, _ = procRegCloseKey.Call(hKey) }()

	var valPtr *uint16
	if valueName != "" {
		valPtr, err = syscall.UTF16PtrFromString(valueName)
		if err != nil {
			return ""
		}
	}
	var typ uint32
	var bufLen uint32
	r1, _, _ := procRegQueryVal.Call(hKey, uintptr(unsafe.Pointer(valPtr)), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&bufLen))) //nolint:gosec // G103: Win32 RegQueryValueExW requires value/type/length pointers
	if r1 != 0 || bufLen == 0 || bufLen > 65536 {
		return ""
	}
	if typ != regSZ && typ != regExpandSZ {
		return ""
	}
	buf := make([]uint16, bufLen/2+1)
	r2, _, _ := procRegQueryVal.Call(hKey, uintptr(unsafe.Pointer(valPtr)), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bufLen))) //nolint:gosec // G103: Win32 RegQueryValueExW writes into UTF-16 buffer pointer
	if r2 != 0 {
		return ""
	}
	val := strings.TrimSpace(syscall.UTF16ToString(buf))
	if typ == regExpandSZ && strings.Contains(val, "%") {
		val = expandWinEnvVars(val)
	}
	return val
}

func expandWinEnvVars(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '%' {
			end := strings.IndexByte(s[i+1:], '%')
			if end > 0 {
				name := s[i+1 : i+1+end]
				if v := os.Getenv(name); v != "" {
					b.WriteString(v)
				} else {
					b.WriteString(s[i : i+end+2])
				}
				i += end + 2
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func discoverPlatformBinary(explicitConfigDir string) (string, string, bool) {
	var common []string

	// 1. Sibling of explicit portable_config (fixes specifying --mpv-config-dir=...\portable_config without --mpv-bin!)
	if dir := strings.TrimSpace(explicitConfigDir); dir != "" {
		clean := filepath.Clean(dir)
		common = append(common,
			filepath.Join(filepath.Dir(clean), "mpv.exe"),
			filepath.Join(clean, "mpv.exe"),
		)
	}

	// 2. Sibling of mpvhub.exe itself (portable co-located layout)
	if exe, err := os.Executable(); err == nil && exe != "" {
		common = append(common, filepath.Join(filepath.Dir(exe), "mpv.exe"))
	}

	// 3. WinGet Links & Scoop & standard install locations (including shinchiro.mpv "MPV Player")
	if localApp := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localApp != "" {
		common = append(common,
			filepath.Join(localApp, "Microsoft", "WinGet", "Links", "mpv.exe"),
			filepath.Join(localApp, "Programs", "MPV Player", "mpv.exe"),
			filepath.Join(localApp, "Programs", "mpv", "mpv.exe"),
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		common = append(common,
			filepath.Join(home, "scoop", "shims", "mpv.exe"),
			filepath.Join(home, "scoop", "apps", "mpv", "current", "mpv.exe"),
		)
	}
	if pf := strings.TrimSpace(os.Getenv("ProgramFiles")); pf != "" {
		common = append(common,
			filepath.Join(pf, "MPV Player", "mpv.exe"),
			filepath.Join(pf, "mpv", "mpv.exe"),
		)
	}
	if pf86 := strings.TrimSpace(os.Getenv("ProgramFiles(x86)")); pf86 != "" {
		common = append(common,
			filepath.Join(pf86, "MPV Player", "mpv.exe"),
			filepath.Join(pf86, "mpv", "mpv.exe"),
		)
	}
	common = append(common,
		`C:\Program Files\MPV Player\mpv.exe`,
		`C:\Program Files\mpv\mpv.exe`,
		`C:\mpv\mpv.exe`,
	)

	// 4. Windows Registry App Paths (HKCU / HKLM)
	for _, root := range []uintptr{hkeyCurrentUser, hkeyLocalMachine} {
		if p := readRegistryString(root, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\mpv.exe`, ""); p != "" {
			common = append(common, strings.Trim(p, `"`))
		}
	}

	for _, cand := range common {
		if cand == "" {
			continue
		}
		if st, err := os.Stat(cand); err == nil && !st.IsDir() { //nolint:gosec // G703: cand is constructed from standard Windows install paths and App Paths registry
			return cand, "native", true
		}
	}
	return "", "", false
}

func detectPlatformInstallHint() InstallHint {
	hint := InstallHint{
		Platform:    "windows",
		DownloadURL: "https://mpv.io/installation/",
	}
	if _, err := exec.LookPath("winget.exe"); err == nil {
		hint.HasWinget = true
		hint.Command = "winget install --id shinchiro.mpv -e"
	}
	if _, err := exec.LookPath("scoop"); err == nil {
		hint.HasScoop = true
		if hint.Command == "" {
			hint.Command = "scoop install mpv"
		}
	}
	if hint.Command == "" {
		hint.Command = "winget install --id shinchiro.mpv -e"
	}
	return hint
}

// RunGuidedMpvInstall executes ONLY the pinned upstream official shinchiro.mpv winget package.
func RunGuidedMpvInstall(ctx context.Context) (string, error) {
	winget, err := exec.LookPath("winget.exe")
	if err != nil {
		return "", errors.New("winget.exe not found on this Windows system")
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext( //nolint:gosec // G204: invokes winget.exe with pinned upstream shinchiro.mpv package ID
		cctx,
		winget,
		"install",
		"--id", "shinchiro.mpv",
		"-e",
		"--accept-package-agreements",
		"--accept-source-agreements",
	)
	applyHiddenWindow(cmd)
	out, runErr := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if runErr != nil {
		if text != "" {
			return text, errors.New(text)
		}
		return "", runErr
	}
	return text, nil
}
