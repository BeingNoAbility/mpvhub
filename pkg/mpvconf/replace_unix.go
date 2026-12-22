//go:build !windows

package mpvconf

import "os"

func atomicReplace(tmpPath, dstPath string) error {
	return os.Rename(tmpPath, dstPath)
}
