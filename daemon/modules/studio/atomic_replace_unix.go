//go:build !windows

package studio

import "os"

func atomicReplaceFile(tmpPath, dstPath string) error {
	return os.Rename(tmpPath, dstPath)
}
