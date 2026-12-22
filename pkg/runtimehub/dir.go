package runtimehub

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
)

// MaxUnixSocketPathLen stays strictly below macOS sockaddr_un.sun_path (104 bytes including NUL).
const MaxUnixSocketPathLen = 100

// SocketPath returns a validated socket path inside runtimeDir, enforcing the 100-byte Unix limit.
func SocketPath(runtimeDir, fileName string) (string, error) {
	if strings.TrimSpace(runtimeDir) == "" || strings.TrimSpace(fileName) == "" {
		return "", fmt.Errorf("runtimehub: empty socket path components")
	}
	if strings.ContainsAny(fileName, `/\`) || fileName == "." || fileName == ".." {
		return "", fmt.Errorf("runtimehub: invalid socket filename %q", fileName)
	}
	full := filepath.Join(runtimeDir, fileName)
	if runtime.GOOS != "windows" && len(full) > MaxUnixSocketPathLen {
		return "", fmt.Errorf("runtimehub: unix socket path length %d exceeds limit %d: %s", len(full), MaxUnixSocketPathLen, full)
	}
	return full, nil
}
