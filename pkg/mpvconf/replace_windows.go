//go:build windows

package mpvconf

import "github.com/BeingNoAbility/mpvhub/pkg/runtimehub"

func atomicReplace(tmpPath, dstPath string) error {
	return runtimehub.AtomicReplaceFile(tmpPath, dstPath)
}
