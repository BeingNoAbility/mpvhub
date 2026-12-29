//go:build !windows

package main_test

import (
	"io"
	"net"
	"os"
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

func mockMpvSocketAddr(t *testing.T, dir, name string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if len(p) > 90 {
		shortDir, err := os.MkdirTemp("", "uvu-s-*")
		if err != nil {
			t.Fatalf("MkdirTemp socket dir: %v", err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(shortDir) })
		return filepath.Join(shortDir, name)
	}
	return p
}

func listenMockMpvIPC(t *testing.T, addr string) mockIPCListener {
	t.Helper()
	ln, err := net.Listen("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	return &unixMockIPCListener{ln: ln}
}
