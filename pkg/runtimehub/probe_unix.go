//go:build !windows

package runtimehub

import (
	"net"
	"time"
)

// ProbeMpvSocket verifies a Unix mpv IPC socket is actually accepting connections
// (reaping stale socket files left behind if mpv exited abnormally).
func ProbeMpvSocket(socketPath string) bool {
	if socketPath == "" {
		return false
	}
	conn, err := net.DialTimeout("unix", socketPath, 150*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
