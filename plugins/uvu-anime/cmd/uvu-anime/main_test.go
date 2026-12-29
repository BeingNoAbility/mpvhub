package main

import (
	"path/filepath"
	"testing"
)

func TestResolveStartupConfigPath(t *testing.T) {
	portableDir := filepath.Join("C:", "portable", "mpv")
	if got := resolveStartupConfigPath("", portableDir); got != filepath.Join(portableDir, "script-opts", "uvu_plugin.json") {
		t.Fatalf("expected derived portable config path, got %q", got)
	}

	explicit := filepath.Join("C:", "custom", "my_uvu.json")
	if got := resolveStartupConfigPath(explicit, portableDir); got != explicit {
		t.Fatalf("expected explicit --config to win over --mpv-config-dir, got %q", got)
	}

	if got := resolveStartupConfigPath("  ", "  "); got != "" {
		t.Fatalf("expected empty path when neither flag is set, got %q", got)
	}
}
