//go:build !(windows && cui_shim)

package main

import "os"

func maybeDelegateStudioToGUI(args []string) (bool, error) {
	return false, nil
}

func resolveBridgeBinaryPath() string {
	exe, _ := os.Executable()
	return exe
}
