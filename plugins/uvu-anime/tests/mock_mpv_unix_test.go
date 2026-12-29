//go:build !windows

package main_test

import (
	"io"
	"net"
	"path/filepath"
	"testing"
)

type mockIPCListener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
}

type unixMockIPCListener struct {
	ln net.Listener
}

func (u *unixMockIPCListener) Accept() (io.ReadWriteCloser, error) {
	return u.ln.Accept()
}

func (u *unixMockIPCListener) Close() error {
	return u.ln.Close()
}

func mockMpvSocketAddr(_ *testing.T, dir, name string) string {
	return filepath.Join(dir, name)
}

func listenMockMpvIPC(t *testing.T, addr string) mockIPCListener {
	t.Helper()
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	return &unixMockIPCListener{ln: ln}
}
