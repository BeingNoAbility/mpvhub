package registry_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/daemon/pkg/registry"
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

	// Dual-sign with k1 + k2 for smooth key rotation
	env, err := registry.SignIndex(rawJSON, 10, now, now.Add(14*24*time.Hour), []registry.SignerKey{
		{KeyID: "k1", PrivateKey: priv1},
		{KeyID: "k2", PrivateKey: priv2},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Valid verification with k1 active
	keys := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1)},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2)},
	}
	res, err := registry.VerifyIndexBytes(gz, env, keys, 9, now, false)
	if err != nil || res.Expired || res.VerifiedKeyID != "k1" {
		t.Fatalf("valid verify failed: res=%+v err=%v", res, err)
	}

	// 2. Revoking k1 seamlessly falls over to k2 (dual-sign zero-downtime rotation!)
	keysRotated := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1), Revoked: true},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2)},
	}
	resRot, err := registry.VerifyIndexBytes(gz, env, keysRotated, 10, now, false)
	if err != nil || resRot.VerifiedKeyID != "k2" {
		t.Fatalf("dual-sign rotation failed: res=%+v err=%v", resRot, err)
	}

	// 3. Expired key notAfter rejected
	keysExpired := []registry.TrustedKey{
		{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub1), NotAfter: now.Add(-time.Hour).Unix()},
		{KeyID: "k2", PublicKeyHex: hex.EncodeToString(pub2), NotAfter: now.Add(-time.Hour).Unix()},
	}
	if _, err := registry.VerifyIndexBytes(gz, env, keysExpired, 0, now, false); !errors.Is(err, registry.ErrIndexSignature) {
		t.Fatalf("expected ErrIndexSignature for expired keys, got %v", err)
	}

	// 4. Tampered index bytes rejected
	tampered := gzipBytes(t, append(rawJSON, ' '))
	if _, err := registry.VerifyIndexBytes(tampered, env, keys, 0, now, false); !errors.Is(err, registry.ErrIndexDigestInvalid) {
		t.Fatalf("expected ErrIndexDigestInvalid on tampered index, got %v", err)
	}

	// 5. Anti-rollback: serial 10 < lastMaxSerial 11 MUST be hard rejected
	if _, err := registry.VerifyIndexBytes(gz, env, keys, 11, now, false); !errors.Is(err, registry.ErrIndexRollback) {
		t.Fatalf("expected ErrIndexRollback, got %v", err)
	}

	// 6. Anti-freeze: now > expiresAt flags Expired=true with warning
	resFreeze, err := registry.VerifyIndexBytes(gz, env, keys, 10, now.Add(15*24*time.Hour), false)
	if err != nil || !resFreeze.Expired || resFreeze.FreezeWarning == "" {
		t.Fatalf("expected freeze warning on expired index, got %+v err=%v", resFreeze, err)
	}

	// 7. Gzip bomb > 16 MiB rejected
	bombRaw := bytes.Repeat([]byte("A"), registry.MaxIndexUncompressedBytes+1024)
	bombEnv, _ := registry.SignIndex(bombRaw, 12, now, now.Add(time.Hour), []registry.SignerKey{{KeyID: "k1", PrivateKey: priv1}})
	bombGz := gzipBytes(t, bombRaw)
	if _, err := registry.VerifyIndexBytes(bombGz, bombEnv, keys, 0, now, false); !errors.Is(err, registry.ErrIndexGzipBomb) {
		t.Fatalf("expected ErrIndexGzipBomb, got %v", err)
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

	// Craft malicious Zip-Slip archive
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

	// Craft malicious Symlink archive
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
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	fn(tw)
	_ = tw.Close()
	_ = gz.Close()
}

func TestStaticRiskScannerAndLuaL1Forms(t *testing.T) {
	dir := t.TempDir()
	lua := `
local opts = {
    -- Enable dark border
    enable_border = true,
    font_size = 24,
    accent_color = "#FF6600", -- orange
    dynamic_expr = os.getenv("HOME") or "",
}
options.read_options(opts, "my_custom_id")
os.execute("echo test")
io.popen("curl https://example.com")
`
	_ = os.WriteFile(filepath.Join(dir, "plugin.lua"), []byte(lua), 0o644)
	rep, err := registry.ScanDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !rep.HasSubprocess || len(rep.Findings) < 2 {
		t.Fatalf("expected subprocess/network findings, got %+v", rep)
	}

	id, fields := registry.ScanLuaReadOptions(lua, "fallback")
	if id != "my_custom_id" || len(fields) != 4 {
		t.Fatalf("unexpected L1 scan: id=%q fields=%+v", id, fields)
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
	if byKey["dynamic_expr"].Type != "string" {
		t.Fatalf("expression should degrade cleanly to raw string: %+v", byKey["dynamic_expr"])
	}
}

func TestSlotConflictSolverInstallerLifecycleAndModifiedProtection(t *testing.T) {
	cfgDir := t.TempDir()
	blobDir := t.TempDir()

	// Build two competing slot:osc packages (oscA + oscB) and a shared dep (thumb)
	makePkgTar := func(name string, files map[string]string) (string, string) {
		src := t.TempDir()
		for rel, content := range files {
			full := filepath.Join(src, filepath.FromSlash(rel))
			_ = os.MkdirAll(filepath.Dir(full), 0o755)
			_ = os.WriteFile(full, []byte(content), 0o644)
		}
		out := filepath.Join(blobDir, name+".tar.gz")
		sha, _, err := registry.PackDeterministicTarGz(src, out)
		if err != nil {
			t.Fatal(err)
		}
		return "file://" + out, sha
	}

	thumbURL, thumbSHA := makePkgTar("thumb", map[string]string{
		"scripts/thumbfast.lua": "local mp = require 'mp'\n",
	})
	oscAURL, oscASHA := makePkgTar("oscA", map[string]string{
		"scripts/osc_a.lua":     "local mp = require 'mp'\n",
		"script-opts/osc_a.conf": "color=#112233\n",
	})
	oscBURL, oscBSHA := makePkgTar("oscB", map[string]string{
		"scripts/osc_b.lua": "local mp = require 'mp'\n",
	})

	idx := registry.RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []registry.PackageManifest{
			{
				ID: "dev/thumb", Version: "1.0.0", Provides: []string{"slot:thumbnailer"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: thumbURL, SHA256: thumbSHA, Format: "tar.gz"}},
			},
			{
				ID: "dev/osc-a", Version: "1.0.0", Provides: []string{"slot:osc"}, Requires: []string{"dev/thumb"},
				MpvConfPatches: map[string]string{"osc": "no"},
				InputBindings:  []mpvconf.InputBinding{{Key: "g", Command: "script-message osc-a"}},
				Artifacts:      []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscAURL, SHA256: oscASHA, Format: "tar.gz"}},
			},
			{
				ID: "dev/osc-b", Version: "1.0.0", Provides: []string{"slot:osc"}, Requires: []string{"dev/thumb"},
				MpvConfPatches: map[string]string{"osc": "no", "border": "no"},
				Artifacts:      []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscBURL, SHA256: oscBSHA, Format: "tar.gz"}},
			},
		},
	}

	ctx := context.Background()
	srcTap := registry.TapConfig{ID: "local"}

	// 1. Install osc-a -> automatically installs dependency dev/thumb
	planA, err := registry.PlanInstall(idx, registry.LoadLockfile(cfgDir), []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil || len(planA.Actions) != 2 {
		t.Fatalf("unexpected planA: %+v err=%v", planA, err)
	}
	lf, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, planA)
	if err != nil {
		t.Fatalf("apply planA failed: %v", err)
	}
	if lf.Packages["dev/osc-a"].Status != "enabled" || lf.Packages["dev/thumb"].InstallReason != "dependency" {
		t.Fatalf("unexpected lockfile after planA: %+v", lf.Packages)
	}

	// Cannot remove dev/thumb while enabled dev/osc-a requires it!
	if _, err := registry.PlanRemove(lf, "dev/thumb"); err == nil {
		t.Fatal("expected PlanRemove to block removing required dependency dev/thumb")
	}

	// User customizes script-opts/osc_a.conf
	optPath := filepath.Join(cfgDir, "script-opts", "osc_a.conf")
	_ = os.WriteFile(optPath, []byte("color=#AABBCC\n"), 0o644)

	// 2. Install competing slot:osc package dev/osc-b -> safely disables dev/osc-a (moves scripts/ only, preserves script-opts!)
	planB, err := registry.PlanInstall(idx, lf, []string{"dev/osc-b"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("planB failed: %v", err)
	}
	hasDisableA := false
	for _, a := range planB.Actions {
		if a.Kind == "disable" && a.PackageID == "dev/osc-a" && a.Slot == "slot:osc" {
			hasDisableA = true
		}
	}
	if !hasDisableA {
		t.Fatalf("expected slot:osc conflict disable action for dev/osc-a, got %+v", planB.Actions)
	}
	lf2, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, planB)
	if err != nil {
		t.Fatalf("apply planB failed: %v", err)
	}
	if lf2.Packages["dev/osc-a"].Status != "disabled" || lf2.Packages["dev/osc-b"].Status != "enabled" {
		t.Fatalf("unexpected lockfile states: %+v", lf2.Packages)
	}
	if _, err := os.Stat(filepath.Join(cfgDir, "scripts", "osc_a.lua")); !os.IsNotExist(err) {
		t.Fatal("disabled osc_a.lua should have been moved out of scripts/")
	}
	if raw, _ := os.ReadFile(optPath); string(raw) != "color=#AABBCC\n" {
		t.Fatal("disabling osc-a must preserve user script-opts/osc_a.conf!")
	}

	// 3. Uninstall dev/osc-a preserves user-modified script-opts/osc_a.conf
	rmPlan, err := registry.PlanRemove(lf2, "dev/osc-a")
	if err != nil {
		t.Fatal(err)
	}
	lf3, err := registry.ApplyChangePlan(ctx, registry.ApplyOptions{MpvConfigDir: cfgDir}, idx, srcTap, rmPlan)
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := lf3.Packages["dev/osc-a"]; exists {
		t.Fatal("dev/osc-a should be removed from lockfile")
	}
	if raw, _ := os.ReadFile(optPath); string(raw) != "color=#AABBCC\n" {
		t.Fatal("uninstalling dev/osc-a must preserve user-modified script-opts/osc_a.conf!")
	}

	// 4. Missing shader check catches nonexistent ~~/shaders/foo.glsl
	missing := registry.ValidateShaderPaths(cfgDir, `glsl-shaders="~~/shaders/nonexistent.glsl"`+"\n")
	if len(missing) != 1 {
		t.Fatalf("expected 1 missing shader, got %v", missing)
	}
}
