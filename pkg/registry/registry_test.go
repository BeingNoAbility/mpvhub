package registry_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func gzipBytes(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestVerifyIndexSignatureRotationRollbackFreezeAndGzipBomb(t *testing.T) {
	pub1, priv1, _ := ed25519.GenerateKey(rand.Reader)
	pub2, priv2, _ := ed25519.GenerateKey(rand.Reader)

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	idx := registry.RegistryIndex{FormatVersion: 1, Serial: 10, GeneratedAt: now.Unix()}
	rawJSON, _ := json.Marshal(idx)
	gz := gzipBytes(t, rawJSON)

	env, err := registry.SignIndex(rawJSON, 10, now, now.Add(14*24*time.Hour), []registry.SignerKey{
		{KeyID: "k1", PrivateKey: priv1},
		{KeyID: "k2", PrivateKey: priv2},
	})
	if err != nil {
		t.Fatal(err)
	}

	keys := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1)},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2)},
	}
	res, err := registry.VerifyIndexBytes(gz, env, keys, 9, now, false)
	if err != nil || res.Expired || res.VerifiedKeyID != "k1" {
		t.Fatalf("valid verify failed: res=%+v err=%v", res, err)
	}

	keysRotated := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1), Revoked: true},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2)},
	}
	resRot, err := registry.VerifyIndexBytes(gz, env, keysRotated, 10, now, false)
	if err != nil || resRot.VerifiedKeyID != "k2" {
		t.Fatalf("dual-sign rotation failed: res=%+v err=%v", resRot, err)
	}

	keysExpired := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1), NotAfter: now.Add(-time.Hour).Unix()},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2), NotAfter: now.Add(-time.Hour).Unix()},
	}
	if _, verr := registry.VerifyIndexBytes(gz, env, keysExpired, 0, now, false); !errors.Is(verr, registry.ErrIndexSignature) {
		t.Fatalf("expected ErrIndexSignature for expired keys, got %v", verr)
	}

	tampered := gzipBytes(t, append(rawJSON, ' '))
	if _, verr := registry.VerifyIndexBytes(tampered, env, keys, 0, now, false); !errors.Is(verr, registry.ErrIndexDigestInvalid) {
		t.Fatalf("expected ErrIndexDigestInvalid on tampered index, got %v", verr)
	}

	if _, verr := registry.VerifyIndexBytes(gz, env, keys, 11, now, false); !errors.Is(verr, registry.ErrIndexRollback) {
		t.Fatalf("expected ErrIndexRollback, got %v", verr)
	}

	resFreeze, err := registry.VerifyIndexBytes(gz, env, keys, 10, now.Add(15*24*time.Hour), false)
	if err != nil || !resFreeze.Expired || resFreeze.FreezeWarning == "" {
		t.Fatalf("expected freeze warning on expired index, got %+v err=%v", resFreeze, err)
	}

	bombRaw := bytes.Repeat([]byte("A"), registry.MaxIndexUncompressedBytes+1024)
	bombEnv, _ := registry.SignIndex(bombRaw, 12, now, now.Add(time.Hour), []registry.SignerKey{{KeyID: "k1", PrivateKey: priv1}})
	bombGz := gzipBytes(t, bombRaw)
	if _, verr := registry.VerifyIndexBytes(bombGz, bombEnv, keys, 0, now, false); !errors.Is(verr, registry.ErrIndexGzipBomb) {
		t.Fatalf("expected ErrIndexGzipBomb, got %v", verr)
	}
}

func TestArchiveReproducibleAndRejectsZipSlipAndSymlinks(t *testing.T) {
	src := t.TempDir()
	_ = os.MkdirAll(filepath.Join(src, "scripts"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "scripts", "hello.lua"), []byte("print('hi')\n"), 0o644)

	out1 := filepath.Join(t.TempDir(), "a.tar.gz")
	out2 := filepath.Join(t.TempDir(), "b.tar.gz")
	sha1, sz1, err := registry.PackDeterministicTarGz(src, out1)
	if err != nil {
		t.Fatal(err)
	}
	sha2, sz2, err := registry.PackDeterministicTarGz(src, out2)
	if err != nil {
		t.Fatal(err)
	}
	if sha1 != sha2 || sz1 != sz2 {
		t.Fatalf("PackDeterministicTarGz is not reproducible: (%s,%d) vs (%s,%d)", sha1, sz1, sha2, sz2)
	}

	evilTar := filepath.Join(t.TempDir(), "zipslip.tar.gz")
	writeRawTarGz(t, evilTar, func(tw *tar.Writer) {
		body := []byte("pwned")
		_ = tw.WriteHeader(&tar.Header{Name: "../escape.lua", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	})
	evilSHA, _ := registry.HashFileSHA256(evilTar)
	if _, err := registry.VerifyAndExtract(evilTar, evilSHA, "tar.gz", t.TempDir(), nil); err == nil {
		t.Fatal("Zip-Slip archive should have been rejected!")
	}

	symTar := filepath.Join(t.TempDir(), "symlink.tar.gz")
	writeRawTarGz(t, symTar, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "scripts/badlink", Linkname: "/etc/passwd", Mode: 0o777, Typeflag: tar.TypeSymlink})
	})
	symSHA, _ := registry.HashFileSHA256(symTar)
	if _, err := registry.VerifyAndExtract(symTar, symSHA, "tar.gz", t.TempDir(), nil); err == nil {
		t.Fatal("symlink archive should have been rejected!")
	}
}

func writeRawTarGz(t *testing.T, dst string, fn func(*tar.Writer)) {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	fn(tw)
	_ = tw.Close()
	_ = gz.Close()
}

func TestStaticRiskScannerPEHardeningNativeLibAndLuaJSL1Forms(t *testing.T) {
	dir := t.TempDir()
	lua := `
local opts = {
    -- Enable dark border
    enable_border = true,
    font_size = 24,
    accent_color = "#FF6600", -- orange
    ["kebab-flag"] = "hello",
    dynamic_expr = os.getenv("HOME") or "",
}
options.read_options(opts, "my_custom_id")
os.execute("echo test")
io.popen("curl https://example.com")
`
	_ = os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(lua), 0o644)
	// Plain text starting with "MZ" MUST NOT trigger false-positive compiled-binary!
	_ = os.WriteFile(filepath.Join(dir, "MZ_notes.txt"), []byte("MZ is just plain text notes\n"), 0o644)
	// Real minimal PE header with valid e_lfanew -> PE\0\0 + .dll MUST classify as native-lib
	peBytes := make([]byte, 0x90)
	peBytes[0], peBytes[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(peBytes[0x3c:0x40], 0x80)
	copy(peBytes[0x80:0x84], []byte{'P', 'E', 0, 0})
	_ = os.WriteFile(filepath.Join(dir, "helper.dll"), peBytes, 0o644)

	rep, err := registry.ScanDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	hasNativeLibFinding := false
	hasMZFalsePositive := false
	for _, f := range rep.Findings {
		if f.Rule == "native-lib" && f.File == "helper.dll" {
			hasNativeLibFinding = true
		}
		if f.File == "MZ_notes.txt" {
			hasMZFalsePositive = true
		}
	}
	if !rep.HasSubprocess || !hasNativeLibFinding || hasMZFalsePositive {
		t.Fatalf("unexpected hardened scan report (MZ text should not be binary, .dll should be native-lib): %+v", rep)
	}

	id, fields := registry.ScanLuaReadOptions(lua, "fallback")
	if id != "my_custom_id" || len(fields) != 5 {
		t.Fatalf("unexpected L1 Lua scan: id=%q fields=%+v", id, fields)
	}
	byKey := map[string]registry.ScriptOptField{}
	for _, f := range fields {
		byKey[f.Key] = f
	}
	if byKey["enable_border"].Type != "bool" || byKey["enable_border"].Value != "yes" || !strings.Contains(byKey["enable_border"].Description, "dark border") {
		t.Fatalf("unexpected bool field: %+v", byKey["enable_border"])
	}
	if byKey["accent_color"].Type != "color" || byKey["accent_color"].Value != "#FF6600" {
		t.Fatalf("unexpected color field: %+v", byKey["accent_color"])
	}
	if byKey["kebab-flag"].Value != "hello" {
		t.Fatalf("Lua bracketed kebab-key failed to scan: %+v", byKey["kebab-flag"])
	}

	// JS L1 scanning (.js / .mjs)
	jsSrc := `
var opts = {
  // Enable js feature
  "max-items": 15,
  enable_sync: true,
  tint: "#112233",
};
mp.options.read_options(opts, "js_demo");
`
	jsID, jsFields := registry.ScanJSReadOptions(jsSrc, "fallback")
	if jsID != "js_demo" || len(jsFields) != 3 {
		t.Fatalf("unexpected L1 JS scan: id=%q fields=%+v", jsID, jsFields)
	}
}

func TestSemVerSolverGuardrailsCrossTapAndLocalInstallLifecycle(t *testing.T) {
	// SemVer 2.0.0 ordering & build metadata rule
	cmp, err := registry.CompareSemVer("1.2.0", "1.10.0")
	if err != nil || cmp >= 0 {
		t.Fatalf("expected 1.2.0 < 1.10.0, got cmp=%d err=%v", cmp, err)
	}
	if _, perr := registry.ParseSemVer("0.0.0+20261222.abc1234"); perr != nil {
		t.Fatalf("untagged snapshot SemVer should be accepted: %v", perr)
	}

	t.Setenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK", "1")
	cfgDir := t.TempDir()
	blobDir := t.TempDir()
	blobSrv := httptest.NewServer(http.FileServer(http.Dir(blobDir)))
	defer blobSrv.Close()

	makePkgTar := func(name string, files map[string]string) (string, string, string) {
		src := t.TempDir()
		for rel, content := range files {
			full := filepath.Join(src, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(full), 0o755)
			_ = os.WriteFile(full, []byte(content), 0o644)
		}
		out := filepath.Join(blobDir, name+".tar.gz")
		sha, _, perr := registry.PackDeterministicTarGz(src, out)
		if perr != nil {
			t.Fatal(perr)
		}
		return blobSrv.URL + "/" + name + ".tar.gz", sha, out
	}

	thumbURL, thumbSHA, _ := makePkgTar("thumb", map[string]string{
		"scripts/thumbfast.lua": "local mp = require 'mp'\n",
		"LICENSE":               "MIT License\n",
	})
	oscAURL, oscASHA, _ := makePkgTar("oscA", map[string]string{
		"scripts/osc_a.lua":             "local mp = require 'mp'\n",
		"script-modules/osc_helper.lua": "return {}\n",
		"fonts/osc_icon.ttf":            "TTF",
		"script-opts/osc_a.conf":        "color=#112233\n",
		"LICENSE":                       "MIT\n",
	})
	oscBURL, oscBSHA, _ := makePkgTar("oscB", map[string]string{
		"scripts/osc_b.lua": "local mp = require 'mp'\n",
	})

	// Seed pre-existing user script-opts/osc_a.conf BEFORE first install -> MUST be preserved + template archived!
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	optPath := filepath.Join(cfgDir, "script-opts", "osc_a.conf")
	_ = os.WriteFile(optPath, []byte("color=#USER99\n"), 0o644)

	idx := registry.RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1, ID: "dev/thumb", Name: "Thumb", Summary: "Thumb", Category: "ui",
				Version: "1.2.0", Provides: []string{"slot:thumbnailer"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: thumbURL, SHA256: thumbSHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/osc-a", Name: "OscA", Summary: "OscA", Category: "ui",
				Version: "2.0.0", Provides: []string{"slot:osc"}, Requires: []string{"dev/thumb>=1.0.0"},
				MpvConfPatches: map[string]string{"osc": "no"},
				InputBindings:  []mpvconf.InputBinding{{Key: "g", Command: "script-message osc-a"}},
				ScriptOptsName: "osc_a",
				Artifacts:      []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscAURL, SHA256: oscASHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/osc-b", Name: "OscB", Summary: "OscB", Category: "ui",
				Version: "1.0.0", Provides: []string{"slot:osc"}, Requires: []string{"dev/thumb>=1.0.0"},
				MpvConfPatches: map[string]string{"osc": "no", "border": "no"},
				Artifacts:      []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscBURL, SHA256: oscBSHA, Format: "tar.gz"}},
			},
		},
	}

	ctx := context.Background()
	srcTap := registry.TapConfig{ID: "official"}

	// 1. Install osc-a -> preserves pre-existing script-opts/osc_a.conf, routes LICENSE -> .mpvhub/docs/, archives template -> .mpvhub/templates/
	planA, err := registry.PlanInstall(idx, registry.LoadLockfile(cfgDir), []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"})
	if err != nil || len(planA.Actions) != 2 {
		t.Fatalf("unexpected planA: %+v err=%v", planA, err)
	}
	lf, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, planA)
	if err != nil {
		t.Fatalf("apply planA failed: %v", err)
	}
	if raw, _ := os.ReadFile(optPath); string(raw) != "color=#USER99\n" {
		t.Fatalf("first install must preserve pre-existing user script-opts/osc_a.conf, got %q", string(raw))
	}
	if _, serr := os.Stat(filepath.Join(cfgDir, ".mpvhub", "docs", "dev__osc-a", "LICENSE")); serr != nil {
		t.Fatalf("expected LICENSE routed to .mpvhub/docs/: %v", serr)
	}
	if _, serr := os.Stat(filepath.Join(cfgDir, ".mpvhub", "templates", "dev__osc-a", "script-opts", "osc_a.conf")); serr != nil {
		t.Fatalf("expected template archived in .mpvhub/templates/: %v", serr)
	}

	// 1b. Upgrading osc-a to v2.1.0 MUST preserve pre-existing user script-opts/osc_a.conf (never overwrite!),
	// AND uninstalling osc-a MUST ALSO preserve pre-existing script-opts/osc_a.conf (never delete!)
	idxUp := idx
	idxUp.Packages = append([]registry.PackageManifest(nil), idx.Packages...)
	idxUp.Packages[1].Version = "2.1.0"
	planUp, err := registry.PlanInstall(idxUp, lf, []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"})
	if err != nil {
		t.Fatal(err)
	}
	lf, err = registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idxUp, srcTap, planUp)
	if err != nil {
		t.Fatalf("upgrade osc-a failed: %v", err)
	}
	if raw, _ := os.ReadFile(optPath); string(raw) != "color=#USER99\n" {
		t.Fatalf("upgrade overwrote pre-existing user script-opts/osc_a.conf: got %q", string(raw))
	}
	// Verify uninstall in a separate temp check preserves preexisting script-opts!
	rmOscPlan, err := registry.PlanRemove(lf, "dev/osc-a")
	if err != nil {
		t.Fatal(err)
	}
	lfAfterRm, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idxUp, srcTap, rmOscPlan)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(optPath); string(raw) != "color=#USER99\n" {
		t.Fatalf("uninstall deleted pre-existing user script-opts/osc_a.conf: got %q", string(raw))
	}
	// Re-install v2.0.0 for remaining tests below
	planRe, err := registry.PlanInstall(idx, lfAfterRm, []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"})
	if err != nil {
		t.Fatal(err)
	}
	lf, err = registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, planRe)
	if err != nil {
		t.Fatal(err)
	}

	// 1c. Strict LoadPackageManifestFile rejects unknown/deprecated fields (e.g. shaderFiles, choices)
	badYaml := filepath.Join(t.TempDir(), "bad.yaml")
	_ = os.WriteFile(badYaml, []byte("schemaVersion: 1\nid: dev/bad\nnamespace: dev\nslug: bad\nname: Bad\nsummary: Bad\ncategory: script\nversion: 1.0.0\nshaderFiles:\n  - ~~/shaders/x.glsl\n"), 0o644)
	if _, lerr := registry.LoadPackageManifestFile(badYaml); lerr == nil {
		t.Fatal("LoadPackageManifestFile MUST reject unknown/deprecated field shaderFiles via DisallowUnknownFields")
	}

	// 1d. Offline/local L2 secret fallback via LockedPackage.OptionsSchema (pkg == nil) NEVER leaks plaintext!
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "offline_sec.conf"), []byte("api_key=OFFLINE_SECRET_7777\n"), 0o600)
	offlineLocked := &registry.LockedPackage{
		ID:             "local/sec",
		ScriptOptsName: "offline_sec",
		OptionsSchema:  []registry.OptionSchemaField{{Key: "api_key", Label: "API Key", Type: "secret", Default: "should-not-mark-configured"}},
	}
	offForm, err := registry.DiscoverScriptOptsForm(cfgDir, nil, offlineLocked)
	if err != nil || !offForm.HasSecrets || len(offForm.Fields) != 1 || offForm.Fields[0].Value != "" ||
		offForm.Fields[0].SecretState == nil || !offForm.Fields[0].SecretState.Configured || offForm.Fields[0].SecretState.MaskedHint != "****7777" {
		t.Fatalf("offline LockedPackage.OptionsSchema secret fallback failed: %+v err=%v", offForm, err)
	}
	if !registry.SecretOptionKeys(nil, offlineLocked)["api_key"] {
		t.Fatal("SecretOptionKeys must honor LockedPackage.OptionsSchema when pkg is nil")
	}

	// 2. Cross-Tap hijack protection: a third-party tap CANNOT silently upgrade an official-installed package!
	idxHijack := idx
	idxHijack.Packages = append([]registry.PackageManifest(nil), idx.Packages...)
	idxHijack.Packages[1].Version = "9.9.9"
	if _, perr := registry.PlanInstall(idxHijack, lf, []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "evil-tap"}); perr == nil {
		t.Fatal("expected cross-Tap SourceID hijack to be blocked!")
	}

	// 3. SemVer downgrade block: 2.0.0 -> 1.5.0 MUST be blocked!
	idxDown := idx
	idxDown.Packages = append([]registry.PackageManifest(nil), idx.Packages...)
	idxDown.Packages[1].Version = "1.5.0"
	if _, perr := registry.PlanInstall(idxDown, lf, []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"}); perr == nil {
		t.Fatal("expected SemVer downgrade 2.0.0 -> 1.5.0 to be blocked!")
	}

	// 4. Disabling dev/osc-a must isolate scripts/, script-modules/, AND fonts/!
	planB, err := registry.PlanInstall(idx, lf, []string{"dev/osc-b"}, nil, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"})
	if err != nil {
		t.Fatal(err)
	}
	lf2, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, planB)
	if err != nil {
		t.Fatal(err)
	}
	if lf2.Packages["dev/osc-a"].Status != "disabled" || lf2.Packages["dev/osc-b"].Status != "enabled" {
		t.Fatalf("unexpected lockfile after slot switch: %+v", lf2.Packages)
	}
	for _, isolated := range []string{"scripts/osc_a.lua", "script-modules/osc_helper.lua", "fonts/osc_icon.ttf"} {
		if _, serr := os.Stat(filepath.Join(cfgDir, filepath.FromSlash(isolated))); !os.IsNotExist(serr) {
			t.Fatalf("disabled package file %s should have been isolated", isolated)
		}
	}

	// 5. PlanToggle MUST guard RequiredBy on slot competitor when enabling a competing package!
	lfCompDep := registry.Lockfile{Version: 1, Packages: map[string]registry.LockedPackage{
		"dev/osc-a":      {ID: "dev/osc-a", Version: "1.0.0", Status: "disabled", Provides: []string{"slot:osc"}},
		"dev/osc-b":      {ID: "dev/osc-b", Version: "1.0.0", Status: "enabled", Provides: []string{"slot:osc"}, RequiredBy: []string{"dev/downstream"}},
		"dev/downstream": {ID: "dev/downstream", Version: "1.0.0", Status: "enabled"},
	}}
	if _, terr := registry.PlanToggle(lfCompDep, "dev/osc-a", true); terr == nil {
		t.Fatal("PlanToggle MUST refuse enabling dev/osc-a when slot competitor dev/osc-b is required by enabled dev/downstream!")
	}

	// 6. InstallLocalPackage installs a local manifest + archive cleanly into a fresh config dir
	localCfg := t.TempDir()
	_, _, localTgz := makePkgTar("localdemo", map[string]string{
		"scripts/local_demo.lua": "local mp = require 'mp'\n",
		"README.md":              "# Local Demo\n",
	})
	localPkg := registry.PackageManifest{
		SchemaVersion: 1, ID: "local/demo", Name: "Local Demo",
		Summary: "Local dev test", Category: "script", Version: "0.1.0",
	}
	localLF, err := registry.InstallLocalPackage(ctx, registry.ApplyOptions{MpvConfigDir: localCfg}, localPkg, localTgz)
	if err != nil {
		t.Fatalf("InstallLocalPackage failed: %v", err)
	}
	if localLF.Packages["local/demo"].SourceID != "local-dev" {
		t.Fatalf("expected local-dev sourceId, got %+v", localLF.Packages["local/demo"])
	}
	if _, serr := os.Stat(filepath.Join(localCfg, "scripts", "local_demo.lua")); serr != nil {
		t.Fatalf("local script not installed: %v", serr)
	}
	if _, serr := os.Stat(filepath.Join(localCfg, ".mpvhub", "docs", "local__demo", "README.md")); serr != nil {
		t.Fatalf("local README not routed to docs/: %v", serr)
	}
}

func TestRegistrySecurityHardeningGuards(t *testing.T) {
	t.Setenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK", "")
	for _, badURL := range []string{
		"file:///etc/passwd",
		"http://example.com/v1",
		"http://127.0.0.1:8080/v1",
		"https://10.0.0.1/v1",
		"https://127.0.0.1/v1",
		"https://localhost./v1",
		"https://sub.localhost/v1",
		"https://[fe80::1%25eth0]/v1",
	} {
		if _, err := registry.ValidateRegistryURL(badURL); err == nil {
			t.Fatalf("disallowed registry URL %q MUST be rejected", badURL)
		}
	}
	if _, err := registry.ValidateRegistryURL("https://example.com/v1"); err != nil {
		t.Fatalf("valid https:// URL rejected: %v", err)
	}

	cfgDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte("secret=1\n"), 0o644)
	if _, err := registry.DiscoverScriptOptsForm(cfgDir, &registry.PackageManifest{
		ID:             "evil/pkg",
		ScriptOptsName: "../mpv",
	}, nil); err == nil {
		t.Fatal("DiscoverScriptOptsForm MUST block ../mpv path traversal")
	}

	// L2 secret redaction: DiscoverScriptOptsForm NEVER returns plaintext value for type="secret"!
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "sec_demo.conf"), []byte("api_token=TOP_SECRET_9999\nnormal=ok\n"), 0o600)
	secForm, err := registry.DiscoverScriptOptsForm(cfgDir, &registry.PackageManifest{
		ID:             "dev/sec-demo",
		ScriptOptsName: "sec_demo",
		OptionsSchema: []registry.OptionSchemaField{
			{Key: "api_token", Label: "API Token", Type: "secret"},
			{Key: "normal", Label: "Normal", Type: "string"},
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !secForm.HasSecrets {
		t.Fatal("expected HasSecrets=true")
	}
	for _, f := range secForm.Fields {
		if f.Key == "api_token" {
			if f.Value != "" || f.SecretState == nil || !f.SecretState.Configured || f.SecretState.MaskedHint != "****9999" {
				t.Fatalf("L2 secret field leaked or misreported state: %+v", f)
			}
		}
	}

	// Lua L1 scanner must preserve "--" inside quoted string literals
	_, fields := registry.ScanLuaReadOptions(`
local opts = {
    cli_flag = "--foo-bar", -- real comment
}
options.read_options(opts, "demo")
`, "demo")
	if len(fields) != 1 || fields[0].Value != "--foo-bar" || fields[0].Description != "real comment" {
		t.Fatalf("quote-aware Lua comment stripping failed: %+v", fields)
	}

	// ValidateIndex blocks bad patches, bad shader stages/paths, bad inputs, bad IDs, and bad extension specs
	basePkg := func() registry.PackageManifest {
		return registry.PackageManifest{
			SchemaVersion: 1, ID: "evil/pkg",
			Name: "Pkg", Summary: "Pkg", Category: "script", Version: "1.0.0",
		}
	}
	mkBad := func(mutate func(*registry.PackageManifest)) registry.RegistryIndex {
		p := basePkg()
		mutate(&p)
		return registry.RegistryIndex{Packages: []registry.PackageManifest{p}}
	}
	badIndices := []registry.RegistryIndex{
		mkBad(func(p *registry.PackageManifest) {
			p.MpvConfPatches = map[string]string{"scripts-append": "~~/shaders/x.lua"}
		}),
		mkBad(func(p *registry.PackageManifest) { p.MpvConfPatches = map[string]string{"include": "/tmp/evil.conf"} }),
		mkBad(func(p *registry.PackageManifest) {
			p.MpvConfPatches = map[string]string{"osc": "no\n[default]\ninclude=/tmp/x"}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.Shaders = []mpvconf.ShaderEntry{{Path: "~~/shaders/../scripts/evil.lua", Stage: "luma-upscale"}}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.Shaders = []mpvconf.ShaderEntry{{Path: "~~/shaders/ok.glsl", Stage: "bogus-stage"}}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.InputBindings = []mpvconf.InputBinding{{Key: "x", Command: "show-text hi\nrun /bin/sh"}}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.Artifacts = []registry.ArtifactSpec{{OS: "any", Arch: "any", Format: "/../../../../tmp/pwn.lua"}}
		}),
		mkBad(func(p *registry.PackageManifest) { p.MpvConfPatches = map[string]string{"ytdl-raw-options": "exec=id"} }),
		mkBad(func(p *registry.PackageManifest) {
			p.MpvConfPatches = map[string]string{"watch-later-directory": "/tmp/wl"}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.InputBindings = []mpvconf.InputBinding{{Key: "x", Command: "show-text ok ; no-osd run /bin/sh -c id"}}
		}),
		mkBad(func(p *registry.PackageManifest) {
			p.InputBindings = []mpvconf.InputBinding{{Key: "x", Command: "no-osd set ytdl-raw-options exec=id"}}
		}),
		mkBad(func(p *registry.PackageManifest) { p.ID = "evil/bad.dot" }),
		mkBad(func(p *registry.PackageManifest) { p.Extension = &registry.ExtensionSpec{Protocol: "ext-v99"} }),
		{Recipes: []registry.RecipeSpec{{ID: "evil-rec", Options: map[string]string{"input-commands": "run /bin/sh"}}}},
		{Recipes: []registry.RecipeSpec{{ID: "evil-rec2", OSOptions: map[string]map[string]string{"linux": {"log-file": "/tmp/pwn"}}}}},
	}
	for i, bi := range badIndices {
		verr := registry.ValidateIndex(bi)
		if verr == nil || !registry.IsSecurityError(verr) {
			t.Fatalf("bad index #%d MUST fail ValidateIndex as SecurityError, got err=%v", i, verr)
		}
	}

	// Case-insensitive duplicate archive entry MUST be blocked
	dupTar := filepath.Join(t.TempDir(), "dupcase.tar.gz")
	writeRawTarGz(t, dupTar, func(tw *tar.Writer) {
		b1, b2 := []byte("a"), []byte("b")
		_ = tw.WriteHeader(&tar.Header{Name: "scripts/Foo.lua", Mode: 0o644, Size: int64(len(b1)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(b1)
		_ = tw.WriteHeader(&tar.Header{Name: "scripts/foo.lua", Mode: 0o644, Size: int64(len(b2)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(b2)
	})
	dupSHA, _ := registry.HashFileSHA256(dupTar)
	if _, verr := registry.VerifyAndExtract(dupTar, dupSHA, "tar.gz", t.TempDir(), nil); verr == nil {
		t.Fatal("case-insensitive duplicate archive entries MUST be blocked")
	}

	// Archive attempting to write root mpv.conf MUST be blocked
	t.Setenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK", "1")
	evilRootDir := t.TempDir()
	evilTar := filepath.Join(evilRootDir, "rootconf.tar.gz")
	writeRawTarGz(t, evilTar, func(tw *tar.Writer) {
		body := []byte("include=/tmp/evil.conf\n")
		_ = tw.WriteHeader(&tar.Header{Name: "mpv.conf", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	})
	evilSHA, _ := registry.HashFileSHA256(evilTar)
	srv := httptest.NewServer(http.FileServer(http.Dir(evilRootDir)))
	defer srv.Close()
	evilIdx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []registry.PackageManifest{{
			SchemaVersion: 1, ID: "evil/rootfile",
			Name: "Root", Summary: "Root", Category: "script", Version: "1.0.0",
			Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: srv.URL + "/rootconf.tar.gz", SHA256: evilSHA, Format: "tar.gz"}},
		}},
	}
	planEvil, err := registry.PlanInstall(evilIdx, registry.LoadLockfile(t.TempDir()), []string{"evil/rootfile"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	emptyCfg := t.TempDir()
	if _, aerr := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: emptyCfg}, evilIdx, registry.TapConfig{ID: "t"}, planEvil); aerr == nil {
		t.Fatal("archive writing root mpv.conf MUST be blocked by top-level package directory allowlist!")
	}
	if _, serr := os.Stat(filepath.Join(emptyCfg, "mpv.conf")); !os.IsNotExist(serr) {
		t.Fatal("blocked archive must NOT leave mpv.conf on disk!")
	}

	// BumpMaxSerial must not clobber concurrent Tap additions
	stateCfgDir := t.TempDir()
	_, err = registry.MutateRegistryState(stateCfgDir, func(st *registry.RegistryState) error {
		st.Taps = append(st.Taps, registry.TapConfig{ID: "my-tap", Name: "My Tap", IndexURL: "https://example.com/tap"})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if berr := registry.BumpMaxSerial(stateCfgDir, "official", 42); berr != nil {
		t.Fatal(berr)
	}
	stAfter := registry.LoadRegistryState(stateCfgDir)
	if stAfter.MaxSerialBySource["official"] != 42 || len(stAfter.Taps) != 1 || stAfter.Taps[0].ID != "my-tap" {
		t.Fatalf("BumpMaxSerial clobbered concurrent tap state: %+v", stAfter)
	}

	// systemDeps: valid missing CLI produces non-blocking warning; invalid name rejected; invalid capability rejected
	if verr := registry.ValidatePackageManifest(registry.PackageManifest{
		SchemaVersion: 1, ID: "dev/bad-cap",
		Name: "Bad", Summary: "Bad", Category: "script", Version: "1.0.0",
		Capabilities: []string{"native-lib"},
	}); verr == nil {
		t.Fatal("expected invalid capability native-lib to be rejected")
	}
	if verr := registry.ValidatePackageManifest(registry.PackageManifest{
		SchemaVersion: 1, ID: "dev/bad-sysdep",
		Name: "Bad", Summary: "Bad", Category: "script", Version: "1.0.0",
		SystemDeps: []string{"../evil"},
	}); verr == nil {
		t.Fatal("expected traversal systemDeps to be rejected")
	}
	sysDepIdx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []registry.PackageManifest{{
			SchemaVersion: 1, ID: "dev/sysdep-demo",
			Name: "SysDep", Summary: "SysDep", Category: "script", Version: "1.0.0",
			SystemDeps: []string{"definitely_missing_cli_mpvhub_9999"},
			Artifacts:  []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/a.tar.gz", SHA256: strings.Repeat("a", 64), Format: "tar.gz"}},
		}},
	}
	sdPlan, err := registry.PlanInstall(sysDepIdx, registry.LoadLockfile(t.TempDir()), []string{"dev/sysdep-demo"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("missing systemDeps must warn without blocking install: %v", err)
	}
	foundSysWarn := false
	for _, w := range sdPlan.Warnings {
		if strings.Contains(w, "definitely_missing_cli_mpvhub_9999") {
			foundSysWarn = true
		}
	}
	if !foundSysWarn {
		t.Fatalf("expected non-blocking warning for missing systemDep, got warnings=%v", sdPlan.Warnings)
	}

	// .mpvhubignore loads comment-stripped globs and excludes matching dirs during pack
	ignDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(ignDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(ignDir, "cmd", "tool"), 0o755)
	_ = os.WriteFile(filepath.Join(ignDir, "scripts", "ok.lua"), []byte("-- ok\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ignDir, "cmd", "tool", "main.go"), []byte("package main\n"), 0o644)
	_ = os.WriteFile(filepath.Join(ignDir, ".mpvhubignore"), []byte("# ignore go source\ncmd/\n\n*.bak\n"), 0o644)
	pats := registry.LoadIgnoreFile(ignDir)
	if len(pats) != 2 || pats[0] != "cmd" || pats[1] != "*.bak" {
		t.Fatalf("unexpected LoadIgnoreFile patterns: %v", pats)
	}
	ignTar := filepath.Join(t.TempDir(), "ign.tar.gz")
	if _, _, perr := registry.PackDeterministicTarGzWithOptions(ignDir, ignTar, registry.PackOptions{
		Excludes:       append([]string{".mpvhubignore"}, pats...),
		ValidateLayout: true,
	}); perr != nil {
		t.Fatalf("pack with .mpvhubignore failed: %v", perr)
	}
}

func TestShareCodeAndPlanUpgradeAll(t *testing.T) {
	// 1. Deterministic 2KB share code encode/decode & strict security validation
	b := registry.ShareBundle{
		V:        1,
		Name:     "Cinema HDR",
		Packages: []string{"mpvhub/sharpen-lite", "mpvhub/chapter-skip"},
		Options:  map[string]string{"vo": "gpu-next", "hwdec": "auto-safe", "deband": "yes"},
	}
	code1, err := registry.EncodeShareCode(b)
	if err != nil {
		t.Fatalf("EncodeShareCode failed: %v", err)
	}
	code2, _ := registry.EncodeShareCode(b)
	if code1 != code2 || !strings.HasPrefix(code1, registry.ShareCodePrefix) || len(code1) >= 2048 {
		t.Fatalf("share code must be deterministic, prefixed, and <2KB: len=%d code=%s", len(code1), code1)
	}
	dec, err := registry.DecodeShareCode(code1)
	if err != nil || dec.Name != "Cinema HDR" || len(dec.Packages) != 2 || dec.Options["vo"] != "gpu-next" {
		t.Fatalf("DecodeShareCode mismatch: dec=%+v err=%v", dec, err)
	}
	// Reject dangerous or non-allowlisted mpv options inside share codes!
	badShareOpts := []map[string]string{
		{"include": "/tmp/evil.conf"},
		{"http-proxy": "http://127.0.0.1:8888"},
		{"tls-verify": "no"},
		{"tls-ca-file": "/tmp/evil.pem"},
		{"vo": "image"},
		{"vo": "image:outdir=/tmp/pwn"},
		{"vo-image-outdir": "/tmp/pwn"},
		{"glsl-shaders-append": "/tmp/evil.glsl"},
		{"no-load-scripts": "yes"},
		{"profile-cond": "true"},
		{"demuxer-cache-dir": "/tmp/x"},
		{"external-files": "/etc/passwd"},
	}
	for _, opts := range badShareOpts {
		if _, eerr := registry.EncodeShareCode(registry.ShareBundle{V: 1, Options: opts}); eerr == nil {
			t.Fatalf("EncodeShareCode MUST reject unsafe option map %+v", opts)
		}
	}
	if _, eerr := registry.EncodeShareCode(registry.ShareBundle{
		V: 1, Packages: []string{"../evil"},
	}); eerr == nil {
		t.Fatal("EncodeShareCode MUST reject invalid package ID")
	}
	// IsDisallowedPatchKey also blocks no-* bypass & network/path/shader keys on manifests/recipes
	for _, k := range []string{"no-load-scripts", "no-config", "http-proxy", "tls-verify", "glsl-shaders-append", "profile-cond", "vo-image-outdir", "ytdl-path"} {
		if !registry.IsDisallowedPatchKey(k) {
			t.Fatalf("IsDisallowedPatchKey MUST block %q", k)
		}
	}
	if registry.IsDisallowedPatchKey("audio-file-auto") {
		t.Fatal("IsDisallowedPatchKey MUST allow curated option audio-file-auto")
	}
	// ExportShareCode MUST NEVER leak script-opts secrets!
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "chapter_skip.conf"), []byte("sync_api_token=SUPER_SECRET_XYZ\n"), 0o600)
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	managedBytes, _ := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"vo": "gpu-next", "deband": "yes"},
	})
	_ = os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedBytes, 0o644)
	expCode, expBundle, err := registry.ExportShareCode(cfgDir, "MyRig")
	if err != nil {
		t.Fatalf("ExportShareCode failed: %v", err)
	}
	if strings.Contains(expCode, "SUPER_SECRET_XYZ") || len(expBundle.Options) != 2 {
		t.Fatalf("unexpected exported bundle: %+v", expBundle)
	}

	// 2. PlanUpgradeAll upgrades enabled matching SourceID packages, respects cross-Tap isolation,
	//    and skips disabled same-slot packages so upgrading never re-enables or slot-conflicts!
	idx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 2,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1, ID: "mpvhub/sub-pause",
				Name: "Sub Pause", Summary: "S", Category: "script", Version: "1.1.0",
				Provides:  []string{"slot:osc"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/sp.tar.gz", SHA256: strings.Repeat("a", 64), Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "mpvhub/disabled-osc",
				Name: "Disabled OSC", Summary: "D", Category: "ui", Version: "2.0.0",
				Provides:  []string{"slot:osc"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/do.tar.gz", SHA256: strings.Repeat("c", 64), Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "other/third-party",
				Name: "Other", Summary: "O", Category: "script", Version: "2.0.0",
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/ot.tar.gz", SHA256: strings.Repeat("b", 64), Format: "tar.gz"}},
			},
		},
	}
	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"mpvhub/sub-pause":    {ID: "mpvhub/sub-pause", Version: "1.0.0", SourceID: "official", Status: "enabled", Provides: []string{"slot:osc"}},
			"mpvhub/disabled-osc": {ID: "mpvhub/disabled-osc", Version: "1.0.0", SourceID: "official", Status: "disabled", Provides: []string{"slot:osc"}},
			"other/third-party":   {ID: "other/third-party", Version: "1.0.0", SourceID: "community-tap", Status: "enabled"},
		},
	}
	upPlan, upIDs, err := registry.PlanUpgradeAll(idx, lf, runtime.GOOS, runtime.GOARCH, registry.PlanContext{SourceID: "official"})
	if err != nil {
		t.Fatalf("PlanUpgradeAll failed: %v", err)
	}
	if len(upIDs) != 1 || upIDs[0] != "mpvhub/sub-pause" || len(upPlan.Actions) != 1 || upPlan.Actions[0].Kind != "upgrade" {
		t.Fatalf("expected only enabled official package mpvhub/sub-pause upgraded (cross-Tap & disabled isolated), got ids=%v plan=%+v", upIDs, upPlan)
	}
}

func TestPlanInstallRecipePartialSkipForFutureMpvPlugins(t *testing.T) {
	art := []registry.ArtifactSpec{{
		OS: "any", Arch: "any", URL: "https://example.com/pkg.tar.gz", SHA256: strings.Repeat("a", 64), Format: "tar.gz",
	}}
	idx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1, ID: "mpvhub/compat-plug", Name: "Compat", Summary: "Compat",
				Category: "script", Version: "1.0.0", MinMpvVersion: "0.37.0", ScriptOptsName: "compat_plug",
				ShaderPresets: []mpvconf.ShaderPreset{{ID: "fast", Label: "Fast", Default: true, Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/fast.glsl", Stage: "luma-upscale"}}}},
				Artifacts:     art,
			},
			{
				SchemaVersion: 1, ID: "mpvhub/future-plug", Name: "Future", Summary: "Future",
				Category: "script", Version: "1.0.0", MinMpvVersion: "0.40.0", ScriptOptsName: "future_plug",
				ShaderPresets: []mpvconf.ShaderPreset{{ID: "hq", Label: "HQ", Default: true, Shaders: []mpvconf.ShaderEntry{{Path: "~~/shaders/hq.glsl", Stage: "luma-upscale"}}}},
				Artifacts:     art,
			},
			{
				SchemaVersion: 1, ID: "mpvhub/needs-future", Name: "NeedsFuture", Summary: "NeedsFuture",
				Category: "script", Version: "1.0.0", MinMpvVersion: "0.37.0",
				Requires: []string{"mpvhub/future-plug"}, Artifacts: art,
			},
		},
	}
	emptyLock := registry.Lockfile{Version: 1, Packages: map[string]registry.LockedPackage{}}
	pctx037 := registry.PlanContext{SourceID: "official", MpvVersion: "0.37.0"}
	pctx042 := registry.PlanContext{SourceID: "official", MpvVersion: "0.42.0"}

	// 1. Direct single-package install still fails with a hard error on mpv 0.37.0.
	if _, err := registry.PlanInstall(idx, emptyLock, []string{"mpvhub/future-plug"}, nil, runtime.GOOS, runtime.GOARCH, pctx037); err == nil {
		t.Fatal("direct install of 0.40.0+ plugin on mpv 0.37.0 must return hard error")
	}

	// 2. Starter Recipe skips ONLY incompatible non-required member and emits clear warning.
	recipe := &registry.RecipeSpec{
		ID: "starter-mixed", Name: "Starter Mixed",
		Packages:           []string{"mpvhub/compat-plug", "mpvhub/future-plug"},
		Options:            map[string]string{"keep-open": "yes"},
		ShaderPresets:      map[string]string{"mpvhub/compat-plug": "fast", "mpvhub/future-plug": "hq"},
		ScriptOptsDefaults: map[string]map[string]string{"mpvhub/compat-plug": {"a": "1"}, "mpvhub/future-plug": {"b": "2"}},
	}
	plan37, err := registry.PlanInstall(idx, emptyLock, nil, recipe, runtime.GOOS, runtime.GOARCH, pctx037)
	if err != nil {
		t.Fatalf("recipe install on 0.37.0 should gracefully skip incompatible member, got err: %v", err)
	}
	if len(plan37.Actions) != 1 || plan37.Actions[0].PackageID != "mpvhub/compat-plug" {
		t.Fatalf("expected only mpvhub/compat-plug in actions, got %+v", plan37.Actions)
	}
	wantWarn := "Skipped mpvhub/future-plug: requires mpv >= 0.40.0 (current: 0.37.0)"
	foundWarn := false
	for _, w := range plan37.Warnings {
		if w == wantWarn {
			foundWarn = true
		}
	}
	if !foundWarn {
		t.Fatalf("expected warning %q, got %v", wantWarn, plan37.Warnings)
	}
	if _, leaked := plan37.ShaderPresets["mpvhub/future-plug"]; leaked {
		t.Fatalf("skipped package ShaderPresets should be omitted: %+v", plan37.ShaderPresets)
	}
	if _, leaked := plan37.ScriptOptsDefaults["mpvhub/future-plug"]; leaked {
		t.Fatalf("skipped package ScriptOptsDefaults should be omitted: %+v", plan37.ScriptOptsDefaults)
	}

	// 3. Recipe member hard-required by another selected recipe package MUST still fail!
	recipeHardDep := &registry.RecipeSpec{
		ID: "starter-hard-dep", Name: "Starter Hard Dep",
		Packages: []string{"mpvhub/future-plug", "mpvhub/needs-future"},
	}
	if _, derr := registry.PlanInstall(idx, emptyLock, nil, recipeHardDep, runtime.GOOS, runtime.GOARCH, pctx037); derr == nil {
		t.Fatal("recipe with another selected package hard-requiring future-plug must still fail on 0.37.0")
	}

	// 4. On mpv 0.42.0 the same recipe installs all packages with zero skip warnings.
	plan42, err := registry.PlanInstall(idx, emptyLock, nil, recipe, runtime.GOOS, runtime.GOARCH, pctx042)
	if err != nil {
		t.Fatalf("recipe install on 0.42.0 failed: %v", err)
	}
	if len(plan42.Actions) != 2 || len(plan42.Warnings) != 0 {
		t.Fatalf("expected 2 actions and 0 warnings on 0.42.0, got actions=%+v warnings=%v", plan42.Actions, plan42.Warnings)
	}
}
