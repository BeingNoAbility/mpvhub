package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMPVHubPurityGate enforces Route C's compile-time boundary:
// 1) daemon/go.mod must contain ZERO external require directives;
// 2) cmd/mpvhub must NEVER transitively import any anime, config, bangumi, dandan, danmaku,
//    extract, match, osd, app, or obfuscated security package.
func TestMPVHubPurityGate(t *testing.T) {
	goModPath := filepath.Join("..", "..", "go.mod")
	rawMod, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", goModPath, err)
	}
	for _, line := range strings.Split(string(rawMod), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "require ") || strings.HasPrefix(trim, "require(") {
			t.Fatalf("daemon/go.mod violates zero-external-dep gate: %q", trim)
		}
	}

	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, string(out))
	}
	forbidden := []string{
		"/daemon/modules/anime",
		"/daemon/app",
		"/daemon/config",
		"/daemon/bangumi",
		"/daemon/dandan",
		"/daemon/danmaku",
		"/daemon/extract",
		"/daemon/match",
		"/daemon/osd",
		"/daemon/security",
	}
	for _, pkg := range strings.Split(string(out), "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "" {
			continue
		}
		for _, bad := range forbidden {
			if strings.Contains(pkg, bad) {
				t.Fatalf("Route C purity violation: cmd/mpvhub transitively imports forbidden package %q", pkg)
			}
		}
	}
}
