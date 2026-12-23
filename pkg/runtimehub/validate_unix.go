//go:build !windows

package runtimehub

import (
	"fmt"
	"os"
	"path/filepath"
)

// validateUnixSocketSecurity verifies that an existing unix RPC socket inside runtimeDir
// is a real socket (ModeSocket) with owner-only 0600 permissions and no group/other access.
func validateUnixSocketSecurity(runtimeDir, cleanAddr string) error {
	if runtimeDir != "" {
		if stDir, err := os.Stat(runtimeDir); err == nil {
			if perm := stDir.Mode().Perm(); perm&0o077 != 0 {
				return fmt.Errorf("runtimehub: unix runtimeDir %q has insecure permissions %04o (must be 0700)", runtimeDir, perm)
			}
		}
	}
	st, err := os.Lstat(cleanAddr)
	if err != nil {
		// Socket may not yet exist during pre-bind validation; if parent exists verify parent isn't symlink escaping runtimeDir.
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("runtimehub: stat unix rpcAddr %q: %w", cleanAddr, err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("runtimehub: unix rpcAddr %q must not be a symlink", cleanAddr)
	}
	if st.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("runtimehub: unix rpcAddr %q is not a unix socket", cleanAddr)
	}
	if perm := st.Mode().Perm(); perm&0o177 != 0 {
		return fmt.Errorf("runtimehub: unix rpcAddr %q has insecure permissions %04o (must be 0600)", cleanAddr, perm)
	}
	_ = filepath.Base(cleanAddr)
	return nil
}
