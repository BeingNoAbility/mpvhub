//go:build windows

package registry

import (
	"net/url"
	"strings"
	"syscall"
	"unsafe"
)

const (
	winHKeyCurrentUser = uintptr(0x80000001)
	winKeyQueryValue   = 0x0001
	winRegSZ           = 1
	winRegExpandSZ     = 2
	winRegDWord        = 4
)

var (
	winAdvapi32      = syscall.NewLazyDLL("advapi32.dll")
	winRegOpenKeyEx  = winAdvapi32.NewProc("RegOpenKeyExW")
	winRegQueryValEx = winAdvapi32.NewProc("RegQueryValueExW")
	winRegCloseKey   = winAdvapi32.NewProc("RegCloseKey")
)

func readWinInternetSetting(name string) (strVal string, dwordVal uint32, isDWord bool, ok bool) {
	subkey, err := syscall.UTF16PtrFromString(`Software\Microsoft\Windows\CurrentVersion\Internet Settings`)
	if err != nil {
		return "", 0, false, false
	}
	var hKey uintptr
	r0, _, _ := winRegOpenKeyEx.Call(winHKeyCurrentUser, uintptr(unsafe.Pointer(subkey)), 0, winKeyQueryValue, uintptr(unsafe.Pointer(&hKey))) //nolint:gosec // G103: required unsafe.Pointer for Win32 RegOpenKeyExW syscall
	if r0 != 0 {
		return "", 0, false, false
	}
	defer func() { _, _, _ = winRegCloseKey.Call(hKey) }()

	valName, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", 0, false, false
	}
	var typ uint32
	var bufLen uint32
	r1, _, _ := winRegQueryValEx.Call(hKey, uintptr(unsafe.Pointer(valName)), 0, uintptr(unsafe.Pointer(&typ)), 0, uintptr(unsafe.Pointer(&bufLen))) //nolint:gosec // G103: required unsafe.Pointer for Win32 RegQueryValueExW syscall
	if r1 != 0 || bufLen == 0 || bufLen > 65536 {
		return "", 0, false, false
	}
	if typ == winRegDWord && bufLen == 4 {
		var dv uint32
		r2, _, _ := winRegQueryValEx.Call(hKey, uintptr(unsafe.Pointer(valName)), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&dv)), uintptr(unsafe.Pointer(&bufLen))) //nolint:gosec // G103: required unsafe.Pointer for Win32 RegQueryValueExW syscall
		if r2 != 0 {
			return "", 0, false, false
		}
		return "", dv, true, true
	}
	if typ == winRegSZ || typ == winRegExpandSZ {
		buf := make([]uint16, bufLen/2+1)
		r2, _, _ := winRegQueryValEx.Call(hKey, uintptr(unsafe.Pointer(valName)), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&bufLen))) //nolint:gosec // G103: required unsafe.Pointer for Win32 RegQueryValueExW syscall
		if r2 != 0 {
			return "", 0, false, false
		}
		return strings.TrimSpace(syscall.UTF16ToString(buf)), 0, false, true
	}
	return "", 0, false, false
}

func isWinProxyBypassed(target *url.URL) bool {
	if target == nil {
		return false
	}
	override, _, _, hasOv := readWinInternetSetting("ProxyOverride")
	if !hasOv {
		return false
	}
	host := strings.ToLower(target.Hostname())
	for _, rule := range strings.Split(override, ";") {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "" || rule == "<local>" {
			continue
		}
		if rule == host || (strings.HasPrefix(rule, "*") && strings.HasSuffix(host, strings.TrimPrefix(rule, "*"))) {
			return true
		}
	}
	return false
}

func selectWinProxyServer(raw string, target *url.URL) string {
	// Parse either "127.0.0.1:7890" or "http=127.0.0.1:7890;https=127.0.0.1:7890;socks=127.0.0.1:1080"
	if !strings.Contains(raw, "=") {
		return raw
	}
	wantScheme := "https"
	if target != nil && target.Scheme != "" {
		wantScheme = strings.ToLower(target.Scheme)
	}
	byProto := make(map[string]string)
	for _, part := range strings.Split(raw, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) == 2 && strings.TrimSpace(kv[1]) != "" {
			byProto[strings.ToLower(strings.TrimSpace(kv[0]))] = strings.TrimSpace(kv[1])
		}
	}
	for _, key := range []string{wantScheme, "https", "http"} {
		if v := byProto[key]; v != "" {
			return v
		}
	}
	if v := byProto["socks"]; v != "" {
		return "socks5://" + strings.TrimPrefix(v, "socks5://")
	}
	return ""
}

func detectOSSystemProxy(target *url.URL) (*url.URL, string) {
	_, enabled, isDW, ok := readWinInternetSetting("ProxyEnable")
	if !ok || !isDW || enabled == 0 {
		return nil, ""
	}
	raw, _, _, ok := readWinInternetSetting("ProxyServer")
	if !ok || raw == "" || isWinProxyBypassed(target) {
		return nil, ""
	}
	chosen := selectWinProxyServer(raw, target)
	if chosen == "" {
		return nil, ""
	}
	if !strings.Contains(chosen, "://") {
		chosen = "http://" + chosen
	}
	u, err := url.Parse(chosen)
	if err != nil || u.Hostname() == "" {
		return nil, ""
	}
	return u, "windows-registry"
}
