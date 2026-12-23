//go:build windows

package runtimehub

import "fmt"

func validateUnixSocketSecurity(runtimeDir, cleanAddr string) error {
	return fmt.Errorf("runtimehub: unix RPC sockets are not supported on Windows (use loopback tcp)")
}
