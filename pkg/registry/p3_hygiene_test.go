package registry_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func TestLockedPackageNameAndL10nDeepCloneAndTogglePreservation(t *testing.T) {
	makeLocalArchive := func(shaderBody string) string {
		src := t.TempDir()
		_ = os.MkdirAll(filepath.Join(src, "shaders"), 0o755)
		_ = os.WriteFile(filepath.Join(src, "shaders", "demo_l10n.glsl"), []byte(shaderBody), 0o644)
		out := filepath.Join(t.TempDir(), "demo_l10n.tar.gz")
		if _, _, err := registry.PackDeterministicTarGz(src, out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	cfgDir := t.TempDir()
	l10nMap := map[string]registry.PackageL10n{
		"zh-CN": {Name: "测试着色器", Summary: "测试中文简介"},
	}
	pkgV1 := registry.PackageManifest{
		SchemaVersion: 1,
		ID:            "dev/demo-l10n",
		Name:          "Demo Shader",
		Summary:       "Demo summary",
		L10n:          l10nMap,
		Category:      "shader",
		Version:       "1.0.0",
		Shaders:       []mpvconf.ShaderEntry{{Path: "~~/shaders/demo_l10n.glsl", Stage: "sharpen", Order: 10}},
	}

	lf1, err := registry.InstallLocalPackage(context.Background(), registry.ApplyOptions{
		MpvConfigDir: cfgDir,
	}, pkgV1, makeLocalArchive("//!HOOK MAIN\n// v1\n"))
	if err != nil {
		t.Fatalf("InstallLocalPackage v1 failed: %v", err)
	}

	// Mutate caller's L10n map to prove installer deep-cloned it cleanly.
	l10nMap["zh-CN"] = registry.PackageL10n{Name: "MUTATED", Summary: "MUTATED"}
	lp1 := lf1.Packages["dev/demo-l10n"]
	if lp1.Name != "Demo Shader" || lp1.L10n["zh-CN"].Name != "测试着色器" || lp1.L10n["zh-CN"].Summary != "测试中文简介" {
		t.Fatalf("LockedPackage Name/L10n not populated or aliased caller map: %+v", lp1)
	}

	// Verify disable and re-enable preserve Name & L10n on disk.
	if _, derr := registry.SetPackageEnabled(context.Background(), cfgDir, "", "dev/demo-l10n", false); derr != nil {
		t.Fatalf("disable failed: %v", derr)
	}
	lfDis := registry.LoadLockfile(cfgDir)
	if lp := lfDis.Packages["dev/demo-l10n"]; lp.Status != "disabled" || lp.Name != "Demo Shader" || lp.L10n["zh-CN"].Name != "测试着色器" {
		t.Fatalf("disable lost Name/L10n: %+v", lp)
	}
	if _, eerr := registry.SetPackageEnabled(context.Background(), cfgDir, "", "dev/demo-l10n", true); eerr != nil {
		t.Fatalf("re-enable failed: %v", eerr)
	}
	lfEn := registry.LoadLockfile(cfgDir)
	if lp := lfEn.Packages["dev/demo-l10n"]; lp.Status != "enabled" || lp.Name != "Demo Shader" || lp.L10n["zh-CN"].Name != "测试着色器" {
		t.Fatalf("re-enable lost Name/L10n: %+v", lp)
	}

	// Verify upgrade updates Name & L10n cleanly.
	pkgV2 := pkgV1
	pkgV2.Version = "1.1.0"
	pkgV2.Name = "Demo Shader Pro"
	pkgV2.L10n = map[string]registry.PackageL10n{
		"zh-CN": {Name: "测试着色器增强版", Summary: "新版简介"},
	}
	lf2, err := registry.InstallLocalPackage(context.Background(), registry.ApplyOptions{
		MpvConfigDir: cfgDir,
	}, pkgV2, makeLocalArchive("//!HOOK MAIN\n// v2\n"))
	if err != nil {
		t.Fatalf("InstallLocalPackage v2 upgrade failed: %v", err)
	}
	lp2 := lf2.Packages["dev/demo-l10n"]
	if lp2.Version != "1.1.0" || lp2.Name != "Demo Shader Pro" || lp2.L10n["zh-CN"].Name != "测试着色器增强版" {
		t.Fatalf("upgrade did not update Name/L10n: %+v", lp2)
	}
}

func TestBuiltinPreviewIndexPhase3ParitySync(t *testing.T) {
	idx := registry.BuiltinPreviewIndex()
	if err := registry.ValidateIndex(idx); err != nil {
		t.Fatalf("BuiltinPreviewIndex failed ValidateIndex: %v", err)
	}

	pkgByID := make(map[string]registry.PackageManifest, len(idx.Packages))
	for _, p := range idx.Packages {
		pkgByID[p.ID] = p
	}

	// 1. mpvhub/file-remote includes native-binary capability (matching ctypes.WinDLL scanner finding).
	fr, ok := pkgByID["mpvhub/file-remote"]
	if !ok {
		t.Fatal("missing mpvhub/file-remote in BuiltinPreviewIndex")
	}
	for _, wantCap := range []string{"fs-write", "native-binary", "subprocess"} {
		if !slices.Contains(fr.Capabilities, wantCap) {
			t.Fatalf("mpvhub/file-remote missing capability %q: got %v", wantCap, fr.Capabilities)
		}
	}

	// 2. mpvhub/sleep-timer includes Alt+x cancel binding synced with Phase 2.
	st, ok := pkgByID["mpvhub/sleep-timer"]
	if !ok {
		t.Fatal("missing mpvhub/sleep-timer in BuiltinPreviewIndex")
	}
	hasAltX := false
	for _, b := range st.InputBindings {
		if b.Key == "Alt+x" && b.Command == "script-message mpvhub-sleep-timer-cancel" {
			hasAltX = true
		}
	}
	if !hasAltX {
		t.Fatalf("mpvhub/sleep-timer missing Alt+x cancel binding in BuiltinPreviewIndex: %+v", st.InputBindings)
	}

	// 3. All 6 recipes with OSOptions["darwin"]["gpu-api"] use "auto" (never "vulkan").
	darwinAutoCount := 0
	for _, rec := range idx.Recipes {
		if darwinOpts, ok := rec.OSOptions["darwin"]; ok {
			if api, hasAPI := darwinOpts["gpu-api"]; hasAPI {
				if api != "auto" {
					t.Fatalf("recipe %s OSOptions[darwin][gpu-api] = %q, want \"auto\"", rec.ID, api)
				}
				darwinAutoCount++
			}
		}
	}
	if darwinAutoCount != 6 {
		t.Fatalf("expected 6 recipes with OSOptions[darwin][gpu-api]=auto, got %d", darwinAutoCount)
	}

	// 4. Verify every package in registry/packages/*/*/manifest.yaml matches BuiltinPreviewIndex version/name/l10n!
	manifests, err := filepath.Glob(filepath.Join("..", "..", "registry", "packages", "*", "*", "manifest.yaml"))
	if err != nil || len(manifests) == 0 {
		t.Fatalf("failed to glob registry package manifests (runtime=%s): %v", runtime.GOOS, err)
	}
	for _, mp := range manifests {
		m, merr := registry.LoadPackageManifestFile(mp)
		if merr != nil {
			t.Fatalf("LoadPackageManifestFile(%s): %v", mp, merr)
		}
		bp, exists := pkgByID[m.ID]
		if !exists {
			t.Fatalf("package %s exists in registry/packages but missing in BuiltinPreviewIndex", m.ID)
		}
		if bp.Version != m.Version || bp.Name != m.Name || bp.Summary != m.Summary {
			t.Fatalf("package %s metadata drift vs manifest.yaml:\n  builtin:  ver=%q name=%q summary=%q\n  manifest: ver=%q name=%q summary=%q",
				m.ID, bp.Version, bp.Name, bp.Summary, m.Version, m.Name, m.Summary)
		}
		if bp.L10n["zh-CN"] != m.L10n["zh-CN"] {
			t.Fatalf("package %s zh-CN l10n drift:\n  builtin:  %+v\n  manifest: %+v", m.ID, bp.L10n["zh-CN"], m.L10n["zh-CN"])
		}
	}
}
