//go:build windows

package runtimehub

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// EnsureRuntimeDir returns a user-private directory under %LOCALAPPDATA%\mpvhub\run
// (inheriting Windows per-user Profile ACLs; never uses shared Temp directories).
func EnsureRuntimeDir() (string, error) {
	base := strings.TrimSpace(os.Getenv("MPVHUB_RUNTIME_DIR"))
	if base == "" {
		localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA"))
		if localAppData == "" {
			var err error
			localAppData, err = os.UserCacheDir()
			if err != nil || strings.TrimSpace(localAppData) == "" {
				return "", fmt.Errorf("runtimehub: cannot locate LOCALAPPDATA: %w", err)
			}
		}
		base = filepath.Join(localAppData, "mpvhub", "run")
	}
	if err := os.MkdirAll(filepath.Join(base, "instances"), 0o700); err != nil { //nolint:gosec // G703: base is resolved from MPVHUB_RUNTIME_DIR or per-user LOCALAPPDATA
		return "", err
	}
	return base, nil
}
