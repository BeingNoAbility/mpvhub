//go:build !windows

package runtimehub

import (
	"os"
	"path/filepath"
)

// AtomicReplaceFile atomically renames tmp over dst and fsyncs the parent directory.
func AtomicReplaceFile(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(dst)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
