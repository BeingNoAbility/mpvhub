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

func TestV11OptionChoiceAndInputBindingL10nAndHoldValidation(t *testing.T) {
	// OptionChoice supports string, plain object, and localized object forms.
	var choices []OptionChoice
	raw := `["plain", {"value": "med", "label": "Medium"}, {"value": "high", "label": "High", "l10n": {"zh-CN": {"label": "高"}}}]`
	if err := json.Unmarshal([]byte(raw), &choices); err != nil {
		t.Fatalf("unmarshal choices: %v", err)
	}
	if len(choices) != 3 || choices[0].Value != "plain" || choices[2].L10n["zh-CN"].Label != "高" {
		t.Fatalf("unexpected choices: %+v", choices)
	}

	basePkg := PackageManifest{
		SchemaVersion: 1,
		ID:            "mpvhub/hold-demo",
		Namespace:     "mpvhub",
		Slug:          "hold-demo",
		Name:          "Hold Demo",
		Summary:       "Demo",
		Category:      "script",
		Version:       "1.0.1",
		InputBindings: []mpvconf.InputBinding{
			{
				Key:     "Alt+RIGHT",
				Command: "no-osd script-binding hold_demo/hold",
				Comment: "Hold to speed up",
				Mode:    "hold",
				L10n:    map[string]mpvconf.InputBindingL10n{"zh-CN": {Comment: "长按临时倍速"}},
			},
		},
	}
	if err := ValidatePackageManifest(basePkg); err != nil {
		t.Fatalf("valid hold binding rejected: %v", err)
	}

	// Reject mode="hold" with script-message (no key-up event in mpv!)
	badHold := basePkg
	badHold.InputBindings = []mpvconf.InputBinding{
		{Key: "Alt+RIGHT", Command: "script-message hold-demo", Mode: "hold"},
	}
	if err := ValidatePackageManifest(badHold); err == nil {
		t.Fatal("expected mode=hold with script-message to be rejected")
	}

	// Reject mode="hold" with chained commands
	badChain := basePkg
	badChain.InputBindings = []mpvconf.InputBinding{
		{Key: "Alt+RIGHT", Command: "script-binding hold_demo/hold; show-text hi", Mode: "hold"},
	}
	if err := ValidatePackageManifest(badChain); err == nil {
		t.Fatal("expected mode=hold with chained commands to be rejected")
	}
}

func TestV11ScannerDirectVfAfWarning(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := "local mp = require 'mp'\nmp.set_property('vf', 'crop=640:240:0:60')\n"
	if err := os.WriteFile(filepath.Join(dir, "scripts", "demo.lua"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	rep, err := ScanDirectory(dir)
	if err != nil {
		t.Fatalf("ScanDirectory: %v", err)
	}
	if len(rep.Badges) != 1 || rep.Badges[0] != "pure-script" {
		t.Fatalf("direct-vf-af-set warning must stay non-blocking pure-script, got badges=%v", rep.Badges)
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0].Rule != "direct-vf-af-set" {
		t.Fatalf("expected direct-vf-af-set warning, got %+v", rep.Warnings)
	}
}

func TestV11KeybindingsStoreAndRecompute(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte("RIGHT seek 5\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lf := Lockfile{
		Version: 1,
		Packages: map[string]LockedPackage{
			"mpvhub/hold-speed": {
				ID:      "mpvhub/hold-speed",
				Version: "1.0.0",
				Status:  "enabled",
				InputBindings: []mpvconf.InputBinding{
					{
						Key:     "Alt+RIGHT",
						Command: "script-binding hold_speed/hold",
						Comment: "Hold to speed up",
						Mode:    "hold",
						L10n:    map[string]mpvconf.InputBindingL10n{"zh-CN": {Comment: "长按倍速"}},
					},
					{
						Key:     "Alt+Shift+RIGHT",
						Command: "script-message mpvhub-hold-speed-cycle",
						Comment: "Cycle multiplier",
					},
				},
			},
			"mpvhub/other": {
				ID:      "mpvhub/other",
				Version: "1.0.0",
				Status:  "enabled",
				InputBindings: []mpvconf.InputBinding{
					{Key: "Alt+x", Command: "script-message other-act", Comment: "Other"},
				},
			},
		},
	}

	kb := KeybindingsStore{
		Version: 1,
		Overrides: map[string]map[string]KeybindingOverride{
			"mpvhub/hold-speed": {
				"script-binding hold_speed/hold":         {Key: "Shift+Alt+x"},
				"script-message mpvhub-hold-speed-cycle": {Disabled: true},
			},
		},
	}
	if err := SaveKeybindings(cfgDir, kb); err != nil {
		t.Fatalf("SaveKeybindings: %v", err)
	}

	_, _, inpBytes, err := RecomputeManagedConfigs(cfgDir, lf, nil)
	if err != nil {
		t.Fatalf("RecomputeManagedConfigs: %v", err)
	}
	inpStr := string(inpBytes)
	if !strings.Contains(inpStr, "Shift+Alt+x script-binding hold_speed/hold # Hold to speed up") {
		t.Fatalf("expected overridden key with canonical English comment in input.conf, got:\n%s", inpStr)
	}
	if strings.Contains(inpStr, "mpvhub-hold-speed-cycle") {
		t.Fatalf("disabled binding should be omitted from input.conf, got:\n%s", inpStr)
	}

	// Conflict detection normalizes modifier ordering ("Alt+x" vs "alt+x") and detects user input.conf ("RIGHT")
	kbConflict := KeybindingsStore{
		Version: 1,
		Overrides: map[string]map[string]KeybindingOverride{
			"mpvhub/hold-speed": {
				"script-binding hold_speed/hold": {Key: "RIGHT"},
			},
		},
	}
	userKeys := mpvconf.ParseUserInputKeys([]byte("RIGHT seek 5\n"))
	resolved, _ := ResolvePackageBindings("mpvhub/hold-speed", lf, kbConflict, userKeys)
	if len(resolved) != 2 || len(resolved[0].Conflicts) != 1 || resolved[0].Conflicts[0].Source != "user-input-conf" {
		t.Fatalf("expected user-input-conf conflict on RIGHT, got %+v", resolved)
	}
}

func TestV11RecipeScriptOptsDefaults(t *testing.T) {
	pkg := PackageManifest{
		SchemaVersion:  1,
		ID:             "mpvhub/demo-opt",
		Namespace:      "mpvhub",
		Slug:           "demo-opt",
		Name:           "Demo Opt",
		Summary:        "Demo",
		Category:       "script",
		Version:        "1.0.0",
		ScriptOptsName: "demo_opt",
		OptionsSchema: []OptionSchemaField{
			{Key: "mode", Label: "Mode", Type: "select", Default: "off"},
			{Key: "level", Label: "Level", Type: "string", Default: "medium"},
			{Key: "api_key", Label: "API Key", Type: "secret"},
		},
	}

	// 1) Secret field in scriptOptsDefaults MUST be rejected by ValidateIndex
	badSecretIdx := RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages:      []PackageManifest{pkg},
		Recipes: []RecipeSpec{{
			SchemaVersion: 1,
			ID:            "bad-rec",
			Name:          "Bad",
			Description:   "Bad",
			Packages:      []string{"mpvhub/demo-opt"},
			ScriptOptsDefaults: map[string]map[string]string{
				"mpvhub/demo-opt": {"api_key": "leak"},
			},
		}},
	}
	if err := ValidateIndex(badSecretIdx); err == nil {
		t.Fatal("expected ValidateIndex to reject secret key in scriptOptsDefaults")
	}

	// 2) Unknown option key MUST be rejected
	badUnknownIdx := badSecretIdx
	badUnknownIdx.Recipes = []RecipeSpec{{
		SchemaVersion: 1,
		ID:            "bad-rec2",
		Name:          "Bad2",
		Description:   "Bad2",
		Packages:      []string{"mpvhub/demo-opt"},
		ScriptOptsDefaults: map[string]map[string]string{
			"mpvhub/demo-opt": {"nonexistent_key": "yes"},
		},
	}}
	if err := ValidateIndex(badUnknownIdx); err == nil {
		t.Fatal("expected ValidateIndex to reject unknown optionsSchema key in scriptOptsDefaults")
	}

	// 3) User sovereignty: untouched default ("off") gets seeded to "night"; user-modified level ("gentle" != "medium") is preserved!
	cfgDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "script-opts", "demo_opt.conf"), []byte("mode=off\nlevel=gentle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pack a minimal valid archive so ApplyChangePlan runs end-to-end
	srcDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(srcDir, "scripts"), 0o755)
	_ = os.WriteFile(filepath.Join(srcDir, "scripts", "demo_opt.lua"), []byte("local mp = require 'mp'\n"), 0o644)
	tgz := filepath.Join(t.TempDir(), "demo.tar.gz")
	sha, _, err := PackDeterministicTarGz(srcDir, tgz)
	if err != nil {
		t.Fatalf("PackDeterministicTarGz: %v", err)
	}
	pkg.Artifacts = []ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/demo.tar.gz", SHA256: sha, Format: "tar.gz"}}
	rec := RecipeSpec{
		SchemaVersion: 1,
		ID:            "cozy-test",
		Name:          "Cozy",
		Description:   "Cozy",
		Packages:      []string{"mpvhub/demo-opt"},
		ScriptOptsDefaults: map[string]map[string]string{
			"mpvhub/demo-opt": {"mode": "night", "level": "strong"},
		},
	}
	idx := RegistryIndex{FormatVersion: 1, Serial: 1, Packages: []PackageManifest{pkg}, Recipes: []RecipeSpec{rec}}
	if err := ValidateIndex(idx); err != nil {
		t.Fatalf("ValidateIndex valid recipe failed: %v", err)
	}
	lf := LoadLockfile(cfgDir)
	plan, err := PlanInstall(idx, lf, nil, &rec, "linux", "amd64")
	if err != nil {
		t.Fatalf("PlanInstall: %v", err)
	}
	diffs, warns, err := ComputeScriptOptsDefaultsDiffs(cfgDir, lf, idx, plan)
	if err != nil {
		t.Fatalf("ComputeScriptOptsDefaultsDiffs: %v", err)
	}
	if len(diffs) != 1 || diffs[0].PreservedCount != 1 || len(warns) != 1 {
		t.Fatalf("expected 1 preserved user setting warning, got diffs=%+v warns=%+v", diffs, warns)
	}
	if !strings.Contains(diffs[0].Diff, "+mode=night") || strings.Contains(diffs[0].Diff, "+level=strong") {
		t.Fatalf("unexpected diff:\n%s", diffs[0].Diff)
	}

	_, err = ApplyChangePlan(context.Background(), ApplyOptions{
		MpvConfigDir:      cfgDir,
		LocalArchiveByPkg: map[string]string{"mpvhub/demo-opt": tgz},
	}, idx, TapConfig{ID: "local-dev"}, plan)
	if err != nil {
		t.Fatalf("ApplyChangePlan: %v", err)
	}
	finalConf, err := os.ReadFile(filepath.Join(cfgDir, "script-opts", "demo_opt.conf"))
	if err != nil {
		t.Fatal(err)
	}
	kv, _ := mpvconf.ParseScriptOpts(finalConf)
	if kv["mode"] != "night" || kv["level"] != "gentle" {
		t.Fatalf("expected mode=night and preserved level=gentle, got %+v", kv)
	}
}
