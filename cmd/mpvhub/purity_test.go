package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestMPVHubPurityGate enforces mpvhub's strict compile-time and source neutrality boundaries:
//  1. Root go.mod must contain ZERO external require or replace directives;
//  2. cmd/mpvhub, cmd/mpvhub-regtool, internal/studio, and pkg/... must NEVER transitively import any package under plugins/;
//  3. Neutral mpvhub core sources (cmd/mpvhub, cmd/mpvhub-regtool, internal/studio, lua, webui/src, pkg except registry catalog)
//     must NEVER hardcode plugin-specific brand identifiers.
func TestMPVHubPurityGate(t *testing.T) {
	rootDir := filepath.Join("..", "..")
	goModPath := filepath.Join(rootDir, "go.mod")
	rawMod, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("failed to read %s: %v", goModPath, err)
	}
	for _, line := range strings.Split(string(rawMod), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "require ") || strings.HasPrefix(trim, "require(") ||
			strings.HasPrefix(trim, "replace ") || strings.HasPrefix(trim, "replace(") {
			t.Fatalf("go.mod violates zero-external-dep gate: %q", trim)
		}
	}

	cmd := exec.Command("go", "list", "-deps", "./cmd/mpvhub", "./cmd/mpvhub-regtool", "./internal/studio", "./pkg/...")
	cmd.Dir = rootDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, string(out))
	}
	for _, pkg := range strings.Split(string(out), "\n") {
		pkg = strings.TrimSpace(pkg)
		if pkg == "" {
			continue
		}
		if strings.Contains(pkg, "/plugins/") {
			t.Fatalf("mpvhub purity violation: neutral core transitively imports plugin package %q", pkg)
		}
	}

	// Verify neutral source trees have ZERO hardcoded plugin-specific brand identifiers.
	neutralDirs := []string{
		filepath.Join(rootDir, "cmd", "mpvhub"),
		filepath.Join(rootDir, "cmd", "mpvhub-regtool"),
		filepath.Join(rootDir, "internal", "studio"),
		filepath.Join(rootDir, "lua"),
		filepath.Join(rootDir, "webui", "src"),
		filepath.Join(rootDir, "pkg"),
	}
	forbiddenTokens := []string{"uvu", "bangumi", "dandanplay"}
	for _, dir := range neutralDirs {
		if walkErr := filepath.WalkDir(dir, func(path string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(rootDir, path)
			relSlash := filepath.ToSlash(rel)
			// Skip this test file itself and the marketplace's community catalog listing.
			if relSlash == "cmd/mpvhub/purity_test.go" || relSlash == "pkg/registry/builtin.go" {
				return nil
			}
			if !strings.HasSuffix(relSlash, ".go") && !strings.HasSuffix(relSlash, ".ts") &&
				!strings.HasSuffix(relSlash, ".tsx") && !strings.HasSuffix(relSlash, ".lua") {
				return nil
			}
			//nolint:gosec // G122: purity test walks trusted repository source tree
			raw, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			low := strings.ToLower(string(raw))
			for _, tok := range forbiddenTokens {
				if strings.Contains(low, tok) {
					t.Errorf("neutrality violation: %s contains hardcoded plugin token %q", relSlash, tok)
				}
			}
			if strings.HasPrefix(relSlash, "webui/src/companion/") {
				for _, domTok := range []string{"animeid", "episodeid", "episodesort", "blogid", "subjectid"} {
					if strings.Contains(low, domTok) {
						t.Errorf("companion neutrality violation: %s contains domain field %q", relSlash, domTok)
					}
				}
			}
			return nil
		}); walkErr != nil {
			t.Fatalf("walk %s failed: %v", dir, walkErr)
		}
	}
}
