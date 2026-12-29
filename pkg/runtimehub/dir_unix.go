//go:build !windows

package runtimehub

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

// EnsureRuntimeDir creates or verifies a per-user 0700 runtime directory short enough
// to accommodate Unix sockets under macOS's 104-byte sockaddr_un.sun_path limit.
func EnsureRuntimeDir() (string, error) {
	uid := os.Getuid()
	if uid < 0 {
		return "", fmt.Errorf("runtimehub: invalid uid %d", uid)
	}
	uid64 := uint64(uid)
	if uid64 > math.MaxUint32 {
		return "", fmt.Errorf("runtimehub: uid %d exceeds uint32", uid)
	}
	uid32 := uint32(uid64)
	var candidates []string
	if env := strings.TrimSpace(os.Getenv("MPVHUB_RUNTIME_DIR")); env != "" && filepath.IsAbs(env) {
		candidates = append(candidates, filepath.Clean(env))
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); xdg != "" && filepath.IsAbs(xdg) {
		candidates = append(candidates, filepath.Join(xdg, "mh"))
	}
	if runtime.GOOS == "darwin" {
		if tmp := strings.TrimSpace(os.Getenv("TMPDIR")); tmp != "" && filepath.IsAbs(tmp) {
			candidates = append(candidates, filepath.Join(tmp, "mh"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates, filepath.Join(home, ".cache", "mpvhub", "r"))
	}
	candidates = append(candidates, fmt.Sprintf("/tmp/mh-%d", uid))

	var lastErr error
	for _, dir := range candidates {
		// Reserve 20 bytes for "/r-12345678.sock" or "/m-9999999.sock"
		if len(dir)+20 > MaxUnixSocketPathLen {
			lastErr = fmt.Errorf("runtimehub: candidate %s too long for unix sockets", dir)
			continue
		}
		if err := ensureSecureUnixDir(dir, uid32); err != nil {
			lastErr = err
			continue
		}
		if err := ensureSecureUnixDir(filepath.Join(dir, "instances"), uid32); err != nil {
			lastErr = err
			continue
		}
		return dir, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("runtimehub: no usable runtime directory found")
	}
	return "", lastErr
}

func ensureSecureUnixDir(dir string, uid uint32) error {
	if err := os.MkdirAll(dir, 0o700); err != nil { //nolint:gosec // G703: dir is validated as an absolute per-user runtime directory
		return err
	}
	var st syscall.Stat_t
	if err := syscall.Lstat(dir, &st); err != nil {
		return err
	}
	if (st.Mode & syscall.S_IFMT) == syscall.S_IFLNK {
		return fmt.Errorf("runtimehub: refusing symlink runtime dir %s", dir)
	}
	if (st.Mode & syscall.S_IFMT) != syscall.S_IFDIR {
		return fmt.Errorf("runtimehub: path is not a directory: %s", dir)
	}
	if st.Uid != uid {
		return fmt.Errorf("runtimehub: runtime dir %s owned by uid %d (want %d)", dir, st.Uid, uid)
	}
	if st.Mode&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: runtime directory requires 0o700 owner-only traverse permissions
			return fmt.Errorf("runtimehub: insecure permissions on %s: %w", dir, err)
		}
		if err := syscall.Lstat(dir, &st); err != nil {
			return err
		}
		if st.Mode&0o077 != 0 {
			return fmt.Errorf("runtimehub: directory %s remains group/world accessible (%o)", dir, st.Mode&0o777)
		}
	}
	return nil
}
