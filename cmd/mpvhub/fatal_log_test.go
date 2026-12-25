package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRecordFatalError(t *testing.T) {
	rtDir := t.TempDir()
	path := recordFatalError(rtDir, "studio", errors.New("port bind refused"))
	expected := filepath.Join(rtDir, "studio-last-error.log")
	if path != expected {
		t.Fatalf("expected %q, got %q", expected, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fatal error log: %v", err)
	}
	text := string(raw)
	for _, want := range []string{"timestamp=", "version=", "subcmd=studio", "error=port bind refused"} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in fatal error log:\n%s", want, text)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat log: %v", err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 mode, got %o", info.Mode().Perm())
		}
	}
}
