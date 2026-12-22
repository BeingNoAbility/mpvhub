//go:build !windows

package mpvconf

import (
	"os"
	"path/filepath"
)

func atomicReplace(tmpPath, dstPath string) error {
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(dstPath)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}
