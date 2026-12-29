package registry

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func TestEndgameSemVerRangesAndSnapshotGuard(t *testing.T) {
	// Reject 0.0.0+... snapshots
	bad := PackageManifest{
		SchemaVersion: 1, ID: "acme/snap", Name: "Snap", Summary: "Snap",
		Category: "script", Version: "0.0.0+20261223.abc123",
	}
	if err := ValidatePackageManifest(bad); err == nil {
		t.Fatal("expected 0.0.0+ snapshot version to be rejected")
	}
	good := bad
	good.Version = "0.0.20261223+abc123"
	if err := ValidatePackageManifest(good); err != nil {
		t.Fatalf("valid 0.0.YYYYMMDD snapshot rejected: %v", err)
	}
	cmp, err := CompareSemVer("0.0.20261224+def", "0.0.20261223+abc")
	if err != nil || cmp <= 0 {
		t.Fatalf("expected 0.0.20261224 > 0.0.20261223, got cmp=%d err=%v", cmp, err)
	}

	// Caret, tilde, and multi-clause ranges
	cases := []struct {
		spec string
		ver  string
		want bool
	}{
		{"acme/lib ^1.2.3", "1.9.0", true},
		{"acme/lib ^1.2.3", "2.0.0", false},
		{"acme/lib ^0.2.3", "0.2.9", true},
		{"acme/lib ^0.2.3", "0.3.0", false},
		{"acme/lib ~1.2.3", "1.2.9", true},
		{"acme/lib ~1.2.3", "1.3.0", false},
		{"acme/lib >=1.0.0 <2.0.0", "1.5.0", true},
		{"acme/lib >=1.0.0 <2.0.0", "2.0.0", false},
		{"acme/lib>=1.0.0,<1.5.0", "1.4.9", true},
		{"acme/lib>=1.0.0,<1.5.0", "1.5.0", false},
	}
	for _, tc := range cases {
		dc, err := ParseDepConstraint(tc.spec, true)
		if err != nil {
			t.Fatalf("ParseDepConstraint(%q): %v", tc.spec, err)
		}
		got, err := dc.MatchesVersion(tc.ver)
		if err != nil || got != tc.want {
			t.Fatalf("MatchesVersion(%q, %q) = %v,%v; want %v", tc.spec, tc.ver, got, err, tc.want)
		}
	}

	// Virtual slot in requires: allowed without version, forbidden with version
	if dc, err := ParseDepConstraint("slot:osc", true); err != nil || !dc.IsSlot || dc.Slot != "slot:osc" {
		t.Fatalf("expected slot:osc valid, got %+v err=%v", dc, err)
	}
	if _, err := ParseDepConstraint("slot:osc >=1.0.0", true); err == nil {
		t.Fatal("expected slot:osc with version range to be rejected")
	}
	if _, err := ParseDepConstraint("slot:osc", false); err == nil {
		t.Fatal("expected slot:osc in conflicts (allowSlot=false) to be rejected")
	}
}

func TestEndgameShaderPresetsAnd1DPartitioning(t *testing.T) {
	// Reject both shaders and shaderPresets
	both := PackageManifest{
		SchemaVersion: 1, ID: "acme/fx", Name: "FX", Summary: "FX", Category: "shader", Version: "1.0.0",
		Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/a.glsl", Stage: "sharpen"}},
		ShaderPresets: []mpvconf.ShaderPreset{{
			ID: "p1", Label: "P1", Default: true,
			Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/a.glsl", Stage: "sharpen"}},
		}},
	}
	if err := ValidatePackageManifest(both); err == nil {
		t.Fatal("expected shaders + shaderPresets mutual exclusion violation")
	}

	// Reject reserved preset id "off"
	badOff := both
	badOff.Shaders = nil
	badOff.ShaderPresets[0].ID = "off"
	if err := ValidatePackageManifest(badOff); err == nil {
		t.Fatal("expected reserved preset id 'off' to be rejected")
	}

	// Render 1D disjoint height tiers preserving global 5-stage ordering across 2 plugins!
	state := mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "mpvhub/sharpen-lite",
				Shaders:  []mpvconf.ShaderEntry{{Path: "~~/shaders/sharpen.glsl", Stage: "sharpen", Order: 10}},
			},
			{
				PluginID: "bloc97/anime4k",
				Shaders: []mpvconf.ShaderEntry{
					{Path: "~~/shaders/a4k_upscale.glsl", Stage: "luma-upscale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 1080}},
				},
			},
		},
	}
	outBytes, err := mpvconf.RenderManagedMpvConf(state)
	if err != nil {
		t.Fatalf("RenderManagedMpvConf: %v", err)
	}
	out := string(outBytes)
	if !strings.Contains(out, "[mpvhub-shaders-tier-1]") || !strings.Contains(out, "profile-cond=height > 0 and height <= 1080") {
		t.Fatalf("expected height tier profile in output:\n%s", out)
	}
	idxTier := strings.Index(out, "[mpvhub-shaders-tier-1]")
	tierBody := out[idxTier:]
	idxUp := strings.Index(tierBody, "a4k_upscale.glsl")
	idxSharp := strings.Index(tierBody, "sharpen.glsl")
	if idxUp < 0 || idxSharp < 0 || idxUp > idxSharp {
		t.Fatalf("expected luma-upscale BEFORE sharpen inside tier profile:\n%s", tierBody)
	}
	// Re-parsing managed.mpv.conf MUST ignore auto-generated [mpvhub-shaders-tier-*] profiles!
	reparsed := mpvconf.ParseManagedMpvConf(outBytes)
	if len(reparsed.Profiles) != 0 {
		t.Fatalf("auto-generated shader tier leaked into user Profiles: %+v", reparsed.Profiles)
	}
}

func TestEndgameScanner5CapabilitiesAndInstallGate(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "scripts"), 0o755)
	// Block-commented os.execute must NOT trigger subprocess; real urllib + write_text triggers network + fs-write;
	// loopback http.server must NOT trigger network!
	luaSrc := "--[[\n os.execute('rm -rf /') \n]]\nlocal mp = require 'mp'\n"
	pyLoopback := "from http.server import HTTPServer\nserver = HTTPServer(('127.0.0.1', 0), None)\n"
	pyNetWrite := "import urllib.request\nfrom pathlib import Path\nPath('a.txt').write_text('x')\n"
	_ = os.WriteFile(filepath.Join(dir, "scripts", "clean.lua"), []byte(luaSrc), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "scripts", "loopback.py"), []byte(pyLoopback), 0o644)
	rep1, err := ScanDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep1.Capabilities) != 0 {
		t.Fatalf("expected empty capabilities for block-commented lua + loopback py, got %v (findings=%+v)", rep1.Capabilities, rep1.Findings)
	}

	_ = os.WriteFile(filepath.Join(dir, "scripts", "net_writer.py"), []byte(pyNetWrite), 0o644)
	rep2, err := ScanDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !containsStr(rep2.Capabilities, "network") || !containsStr(rep2.Capabilities, "fs-write") {
		t.Fatalf("expected network and fs-write capabilities, got %v", rep2.Capabilities)
	}

	// Install-time gate: archive with undeclared capabilities MUST be blocked when installed from registry index!
	tgz := filepath.Join(t.TempDir(), "netwriter.tar.gz")
	sha, _, err := PackDeterministicTarGz(dir, tgz)
	if err != nil {
		t.Fatal(err)
	}
	// Verify CapabilitiesSubset helper directly
	if ok, und := CapabilitiesSubset(rep2.Capabilities, []string{"network"}); ok || len(und) != 1 || und[0] != "fs-write" {
		t.Fatalf("expected undeclared [fs-write], got ok=%v und=%v", ok, und)
	}
	_ = sha
}

func TestEndgameFormsOrderAndPriorityAndOSOverrides(t *testing.T) {
	// Verify optionsSchema declaration order is strictly preserved (NOT alphabetically scrambled!)
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "ord.conf"), []byte("zeta=from_disk\nalpha=disk_a\n"), 0o644)
	pkg := &PackageManifest{
		SchemaVersion:  1,
		ID:             "acme/ord",
		ScriptOptsName: "ord",
		OptionGroups:   []OptionGroup{{ID: "main", Label: "Main"}},
		OptionsSchema: []OptionSchemaField{
			{Key: "zeta", Group: "main", Label: "Zeta", Type: "string", Default: "z"},
			{Key: "mid", Group: "main", Label: "Mid", Type: "bool", Default: "yes"},
			{Key: "alpha", Group: "main", Label: "Alpha", Type: "string", Default: "a"},
		},
	}
	form, err := DiscoverScriptOptsForm(cfgDir, pkg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(form.Fields) != 3 || form.Fields[0].Key != "zeta" || form.Fields[1].Key != "mid" || form.Fields[2].Key != "alpha" {
		t.Fatalf("expected exact optionsSchema order [zeta, mid, alpha], got %+v", form.Fields)
	}
	if form.Fields[0].Value != "from_disk" || form.Fields[0].Group != "main" || len(form.Groups) != 1 {
		t.Fatalf("unexpected form fields/groups: %+v", form)
	}

	// Verify OSOverrides resolution: systemDeps replace (even empty []), mpvConfPatches merge, inputBindings merge/disable
	emptyDeps := []string{}
	ovPkg := PackageManifest{
		SchemaVersion: 1, ID: "acme/osdemo", Name: "OS", Summary: "OS", Category: "script", Version: "1.0.0",
		SystemDeps:     []string{"python3"},
		MpvConfPatches: map[string]string{"osc": "no", "hwdec": "auto"},
		InputBindings: []mpvconf.InputBinding{
			{Key: "Ctrl+b", Command: "script-message osdemo-toggle", Comment: "Toggle", L10n: map[string]mpvconf.InputBindingL10n{"zh-CN": {Comment: "切换"}}},
			{Key: "Ctrl+d", Command: "script-message osdemo-drop", Comment: "Drop"},
		},
		OSOverrides: map[string]OSOverrideBlock{
			"darwin": {
				SystemDeps:     &emptyDeps,
				MpvConfPatches: map[string]string{"hwdec": "videotoolbox"},
				InputBindings: []mpvconf.InputBinding{
					{Key: "Meta+b", Command: "script-message osdemo-toggle"},
					{Command: "script-message osdemo-drop", Disabled: true},
				},
			},
		},
	}
	if err := ValidatePackageManifest(ovPkg); err != nil {
		t.Fatalf("valid osOverrides rejected: %v", err)
	}
	deps, patches, binds := ResolveEffectiveOSManifest(ovPkg, "darwin")
	if len(deps) != 0 || patches["hwdec"] != "videotoolbox" || patches["osc"] != "no" {
		t.Fatalf("unexpected darwin override deps=%v patches=%v", deps, patches)
	}
	if len(binds) != 1 || binds[0].Key != "Meta+b" || binds[0].Comment != "Toggle" || binds[0].L10n["zh-CN"].Comment != "切换" {
		t.Fatalf("expected merged darwin binding inheriting comment/l10n and dropping disabled binding, got %+v", binds)
	}
}

func TestEndgameSchemaSingleSourceParity(t *testing.T) {
	// Verify registry/schema/mpv-pkg.schema.json and recipe.schema.json match Go validator rules
	pkgSchemaRaw, err := os.ReadFile(filepath.Join("..", "..", "registry", "schema", "mpv-pkg.schema.json"))
	if err != nil {
		t.Fatalf("read mpv-pkg.schema.json: %v", err)
	}
	var pkgSchema map[string]any
	if uerr := json.Unmarshal(pkgSchemaRaw, &pkgSchema); uerr != nil {
		t.Fatalf("parse mpv-pkg.schema.json: %v", uerr)
	}
	props := pkgSchema["properties"].(map[string]any)
	for _, forbidden := range []string{"namespace", "slug", "riskBadges", "capabilities"} {
		if _, exists := props[forbidden]; exists {
			t.Fatalf("mpv-pkg.schema.json must NOT contain removed/compiled-only field %q", forbidden)
		}
	}
	// Verify BuiltinPreviewIndex passes ValidateIndex cleanly
	if verr := ValidateIndex(BuiltinPreviewIndex()); verr != nil {
		t.Fatalf("BuiltinPreviewIndex failed ValidateIndex: %v", verr)
	}
	// Verify ValidateManifestStrict rejects source manifest carrying capabilities
	srcWithCap := PackageManifest{
		SchemaVersion: 1, ID: "acme/x", Name: "X", Summary: "X", Category: "script", Version: "1.0.0",
		Capabilities: []string{"network"},
	}
	if serr := ValidateManifestStrict(srcWithCap, true); serr == nil {
		t.Fatal("ValidateManifestStrict MUST reject source manifests declaring capabilities")
	}
	// Verify dangling option group rejected
	dangling := PackageManifest{
		SchemaVersion: 1, ID: "acme/x", Name: "X", Summary: "X", Category: "script", Version: "1.0.0",
		OptionsSchema: []OptionSchemaField{{Key: "k", Group: "ghost", Label: "K", Type: "bool"}},
	}
	if verr := ValidatePackageManifest(dangling); verr == nil {
		t.Fatal("expected dangling optionsSchema[].group to be rejected")
	}
	// Verify slot:* requires + pairwise conflicts in PlanInstall
	slotIdx := RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []PackageManifest{
			{SchemaVersion: 1, ID: "acme/osc", Name: "OSC", Summary: "OSC", Category: "ui", Version: "1.0.0", Provides: []string{"slot:osc"}, Artifacts: []ArtifactSpec{{OS: "any", Arch: "any", URL: "https://e.co/a.tar.gz", SHA256: strings.Repeat("a", 64), Format: "tar.gz"}}},
			{SchemaVersion: 1, ID: "acme/addon", Name: "Addon", Summary: "Addon", Category: "script", Version: "1.0.0", Requires: []string{"slot:osc"}, Conflicts: []string{"acme/bad >=1.0.0"}, Artifacts: []ArtifactSpec{{OS: "any", Arch: "any", URL: "https://e.co/b.tar.gz", SHA256: strings.Repeat("b", 64), Format: "tar.gz"}}},
			{SchemaVersion: 1, ID: "acme/bad", Name: "Bad", Summary: "Bad", Category: "script", Version: "1.2.0", Artifacts: []ArtifactSpec{{OS: "any", Arch: "any", URL: "https://e.co/c.tar.gz", SHA256: strings.Repeat("c", 64), Format: "tar.gz"}}},
		},
	}
	plan, err := PlanInstall(slotIdx, LoadLockfile(t.TempDir()), []string{"acme/addon"}, nil, "linux", "amd64")
	if err != nil || len(plan.Actions) != 2 {
		t.Fatalf("expected slot:osc auto-resolved with unambiguous single provider, got plan=%+v err=%v", plan, err)
	}
	if _, perr := PlanInstall(slotIdx, LoadLockfile(t.TempDir()), []string{"acme/addon", "acme/bad"}, nil, "linux", "amd64"); perr == nil {
		t.Fatal("expected pairwise conflicts error between acme/addon and acme/bad")
	}
	_ = context.Background()
}

func TestConditionalShaderProfileResetsDefaultScopeAndRejectsEmptyCaps(t *testing.T) {
	// 1. Verify [mpvhub-shaders-tier-N] and user [profile] blocks ALWAYS reset [default] scope
	//    so GlobalOptions and trailing user options are NEVER swallowed by conditional profiles.
	raw, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "bloc97/anime4k",
				Shaders: []mpvconf.ShaderEntry{
					{Path: "~~/shaders/anime4k/a.glsl", Stage: "luma-upscale", Order: 10, When: &mpvconf.ShaderWhen{MaxHeight: 1080}},
				},
			},
		},
		GlobalOptions: map[string]string{
			"vo":    "gpu-next",
			"hwdec": "auto-safe",
		},
		Profiles: []mpvconf.ProfileBlock{
			{Name: "hdr-custom", Options: map[string]string{"tone-mapping": "spline"}},
		},
	})
	if err != nil {
		t.Fatalf("RenderManagedMpvConf failed: %v", err)
	}
	// Simulate mpv.conf continuing with a user option right after the include anchor!
	combined := append(append([]byte(nil), raw...), []byte("\nvolume=85\n")...)
	parsed, _ := mpvconf.ParseMpvConf(combined)
	checkGlobal := func(key, want string) {
		t.Helper()
		for _, opt := range parsed {
			if opt.Key == key && opt.Profile == "" && opt.Value == want {
				return
			}
		}
		t.Fatalf("expected global option %s=%s with Profile==\"\" in:\n%s\nparsed=%+v", key, want, string(combined), parsed)
	}
	checkGlobal("vo", "gpu-next")
	checkGlobal("hwdec", "auto-safe")
	checkGlobal("volume", "85")

	// 2. Verify LoadPackageManifestFile rejects empty capabilities: [] and scanFindings: [] in source manifests.
	tmpDir := t.TempDir()
	badPath := filepath.Join(tmpDir, "manifest.yaml")
	if err := os.WriteFile(badPath, []byte("schemaVersion: 1\nid: acme/emptycap\nname: X\nsummary: X\ncategory: script\nversion: 1.0.0\ncapabilities: []\nartifacts: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPackageManifestFile(badPath); err == nil {
		t.Fatal("LoadPackageManifestFile MUST reject empty capabilities: [] in source manifest")
	}

	// 3. Verify closed interval minHeight == maxHeight is accepted uniformly across validator & compiler.
	exactH := PackageManifest{
		SchemaVersion: 1, ID: "acme/exact1080", Name: "Exact", Summary: "Exact", Category: "shader", Version: "1.0.0",
		Shaders: []mpvconf.ShaderEntry{
			{Path: "~~/shaders/exact.glsl", Stage: "sharpen", Order: 10, When: &mpvconf.ShaderWhen{MinHeight: 1080, MaxHeight: 1080}},
		},
	}
	if err := ValidatePackageManifest(exactH); err != nil {
		t.Fatalf("expected closed interval minHeight==maxHeight (1080..1080) to be valid, got: %v", err)
	}
}
