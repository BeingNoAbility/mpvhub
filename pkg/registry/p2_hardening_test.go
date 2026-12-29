package registry_test

import (
	"archive/tar"
	"archive/zip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func writeRawZip(t *testing.T, dst string, fn func(*zip.Writer)) string {
	t.Helper()
	f, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	fn(zw)
	if err = zw.Close(); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	sha, err := registry.HashFileSHA256(dst)
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

func TestArchiveZipRootDotAndWindowsPathSanitization(t *testing.T) {
	// 1. Standard `zip -r out.zip .` containing "./" and "." directory entries MUST extract cleanly!
	goodZip := filepath.Join(t.TempDir(), "dotroot.zip")
	goodSHA := writeRawZip(t, goodZip, func(zw *zip.Writer) {
		for _, dirName := range []string{"./", "./scripts/", "scripts/"} {
			hdr := &zip.FileHeader{Name: dirName, Method: zip.Store}
			hdr.SetMode(os.ModeDir | 0o755)
			if _, err := zw.CreateHeader(hdr); err != nil {
				t.Fatal(err)
			}
		}
		w, err := zw.Create("./scripts/console.lua")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte("-- console is NOT reserved CON\n"))
		w2, err := zw.Create("scripts/aux_helper.lua")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w2.Write([]byte("-- aux_helper is NOT reserved AUX\n"))
	})
	dest := t.TempDir()
	extracted, err := registry.VerifyAndExtract(goodZip, goodSHA, "zip", dest, nil)
	if err != nil {
		t.Fatalf("zip with ./ root dir entry should extract cleanly, got err=%v", err)
	}
	if len(extracted) != 2 {
		t.Fatalf("expected 2 extracted files, got %+v", extracted)
	}
	if _, err := os.Stat(filepath.Join(dest, "scripts", "console.lua")); err != nil {
		t.Fatalf("expected scripts/console.lua extracted: %v", err)
	}

	// 2. Reject Windows reserved device names, NTFS ADS, control chars, and trailing dot/space segments in BOTH zip & tar.gz!
	badPaths := []string{
		"scripts/CON",
		"scripts/con.lua",
		"scripts/Prn.txt",
		"scripts/AUX.tar.gz",
		"scripts/nul",
		"scripts/COM1.lua",
		"scripts/com9",
		"scripts/LPT1.conf",
		"scripts/lpt9.lua",
		"scripts/con .lua",
		"scripts/foo.lua:Zone.Identifier",
		"C:/scripts/evil.lua",
		"scripts/trailing_dot.",
		"scripts/trailing_space ",
		"scripts/dir./ok.lua",
		"scripts/dir /ok.lua",
		"scripts/ctrl\x07bell.lua",
		"scripts/ctrl\x00nul.lua",
		"scripts/ctrl\nline.lua",
		"scripts/del\x7fchar.lua",
	}
	for _, bad := range badPaths {
		zPath := filepath.Join(t.TempDir(), "bad.zip")
		zSHA := writeRawZip(t, zPath, func(zw *zip.Writer) {
			w, err := zw.Create(bad)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = w.Write([]byte("evil"))
		})
		if _, err := registry.VerifyAndExtract(zPath, zSHA, "zip", t.TempDir(), nil); err == nil {
			t.Fatalf("extractZip MUST reject unsafe entry %q", bad)
		}

		tPath := filepath.Join(t.TempDir(), "bad.tar.gz")
		tarCreated := true
		writeRawTarGz(t, tPath, func(tw *tar.Writer) {
			body := []byte("evil")
			err := tw.WriteHeader(&tar.Header{
				Name:     bad,
				Mode:     0o644,
				Size:     int64(len(body)),
				Typeflag: tar.TypeReg,
				Format:   tar.FormatPAX,
			})
			if err != nil {
				// Go's archive/tar encoder rejects NUL bytes in headers; zip already covers NUL through sanitizeArchiveRelPath.
				tarCreated = false
				return
			}
			if _, werr := tw.Write(body); werr != nil {
				t.Fatal(werr)
			}
		})
		if tarCreated {
			tSHA, _ := registry.HashFileSHA256(tPath)
			if _, err := registry.VerifyAndExtract(tPath, tSHA, "tar.gz", t.TempDir(), nil); err == nil {
				t.Fatalf("extractTarGz MUST reject unsafe entry %q", bad)
			}
		}
	}
}

func TestSemVerCaretAndTildePrereleaseUpperBounds(t *testing.T) {
	cases := []struct {
		constraint string
		version    string
		want       bool
	}{
		// ^1.2.3 -> >=1.2.3 <2.0.0-0
		{"dev/lib ^1.2.3", "1.2.3", true},
		{"dev/lib ^1.2.3", "1.9.9", true},
		{"dev/lib ^1.2.3", "2.0.0-0", false},
		{"dev/lib ^1.2.3", "2.0.0-alpha.1", false},
		{"dev/lib ^1.2.3", "2.0.0-rc.1", false},
		{"dev/lib ^1.2.3", "2.0.0", false},
		// ^0.2.3 -> >=0.2.3 <0.3.0-0
		{"dev/lib ^0.2.3", "0.2.9", true},
		{"dev/lib ^0.2.3", "0.3.0-0", false},
		{"dev/lib ^0.2.3", "0.3.0-alpha.1", false},
		{"dev/lib ^0.2.3", "0.3.0", false},
		// ^0.0.3 -> >=0.0.3 <0.0.4-0
		{"dev/lib ^0.0.3", "0.0.3", true},
		{"dev/lib ^0.0.3", "0.0.4-0", false},
		{"dev/lib ^0.0.3", "0.0.4-alpha.1", false},
		{"dev/lib ^0.0.3", "0.0.4", false},
		// ~1.2.3 -> >=1.2.3 <1.3.0-0
		{"dev/lib ~1.2.3", "1.2.3", true},
		{"dev/lib ~1.2.3", "1.2.9", true},
		{"dev/lib ~1.2.3", "1.3.0-0", false},
		{"dev/lib ~1.2.3", "1.3.0-alpha.1", false},
		{"dev/lib ~1.2.3", "1.3.0", false},
		// ~0.2.3 -> >=0.2.3 <0.3.0-0
		{"dev/lib ~0.2.3", "0.2.5", true},
		{"dev/lib ~0.2.3", "0.3.0-alpha.1", false},
	}
	for _, tc := range cases {
		dc, err := registry.ParseDepConstraint(tc.constraint, false)
		if err != nil {
			t.Fatalf("ParseDepConstraint(%q) error: %v", tc.constraint, err)
		}
		got, err := dc.MatchesVersion(tc.version)
		if err != nil {
			t.Fatalf("MatchesVersion(%q, %q) error: %v", tc.constraint, tc.version, err)
		}
		if got != tc.want {
			t.Fatalf("constraint %q vs %q: got %v, want %v", tc.constraint, tc.version, got, tc.want)
		}
	}
}

func TestInstallerConfigMode0600RollbackUntouchedSymlinkAndSlotRequiredBy(t *testing.T) {
	t.Setenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK", "1")
	blobDir := t.TempDir()
	blobSrv := httptest.NewServer(http.FileServer(http.Dir(blobDir)))
	defer blobSrv.Close()

	makeTar := func(name string, files map[string]string) (string, string) {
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
		return blobSrv.URL + "/" + name + ".tar.gz", sha
	}

	// 1. Honor extension.configMode == "0600" even when OptionsSchema has no secret fields!
	extURL, extSHA := makeTar("ext0600", map[string]string{
		"scripts/ext0600.lua":      "local mp = require 'mp'\n",
		"script-opts/ext0600.conf": "endpoint=https://example.com\n",
	})
	cfgDir := t.TempDir()
	extIdx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []registry.PackageManifest{{
			SchemaVersion: 1, ID: "dev/ext0600", Name: "Ext0600", Summary: "S", Category: "extension", Version: "1.0.0",
			Extension: &registry.ExtensionSpec{
				Protocol:   "ext-v1",
				ConfigFile: "script-opts/ext0600.conf",
				ConfigMode: "0600",
			},
			Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: extURL, SHA256: extSHA, Format: "tar.gz"}},
		}},
	}
	planExt, err := registry.PlanInstall(extIdx, registry.LoadLockfile(cfgDir), []string{"dev/ext0600"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	lf, err := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: cfgDir}, extIdx, registry.TapConfig{ID: "official"}, planExt)
	if err != nil {
		t.Fatalf("install ext0600 failed: %v", err)
	}
	optPath := filepath.Join(cfgDir, "script-opts", "ext0600.conf")
	st, err := os.Stat(optPath)
	if err != nil {
		t.Fatalf("expected installed script-opts/ext0600.conf: %v", err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 mode from extension.configMode, got %o", st.Mode().Perm())
	}

	// 2. Rollback MUST return untouched pre-plan Lockfile when a multi-step plan fails mid-way!
	goodURL, goodSHA := makeTar("good-dep", map[string]string{
		"scripts/good_dep.lua": "-- good\n",
	})
	conflictURL, conflictSHA := makeTar("conflict-pkg", map[string]string{
		"scripts/ext0600.lua": "-- collides with dev/ext0600!\n",
	})
	failIdx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 2,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1, ID: "dev/good-dep", Name: "GoodDep", Summary: "G", Category: "script", Version: "1.0.0",
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: goodURL, SHA256: goodSHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/conflict-pkg", Name: "Conflict", Summary: "C", Category: "script", Version: "1.0.0",
				Requires:  []string{"dev/good-dep >=1.0.0"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: conflictURL, SHA256: conflictSHA, Format: "tar.gz"}},
			},
		},
	}
	failPlan, err := registry.PlanInstall(failIdx, lf, []string{"dev/conflict-pkg"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	// dev/good-dep installs first, then dev/conflict-pkg fails on single-owner conflict -> rollback!
	rolledLF, err := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: cfgDir}, failIdx, registry.TapConfig{ID: "official"}, failPlan)
	if err == nil {
		t.Fatal("expected single-owner conflict error")
	}
	if _, leaked := rolledLF.Packages["dev/good-dep"]; leaked {
		t.Fatalf("rollback returned mutated Lockfile containing dev/good-dep: %+v", rolledLF.Packages)
	}
	if _, stillHas := rolledLF.Packages["dev/ext0600"]; !stillHas || len(rolledLF.Packages) != 1 {
		t.Fatalf("rollback did not return untouched pre-plan Lockfile: %+v", rolledLF.Packages)
	}

	// 3. Case-insensitive single-owner collision on Windows/macOS
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		caseURL, caseSHA := makeTar("case-collide", map[string]string{
			"scripts/EXT0600.LUA": "-- uppercase collision!\n",
		})
		caseIdx := registry.RegistryIndex{
			FormatVersion: 1, Serial: 3,
			Packages: []registry.PackageManifest{{
				SchemaVersion: 1, ID: "dev/case-collide", Name: "Case", Summary: "C", Category: "script", Version: "1.0.0",
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: caseURL, SHA256: caseSHA, Format: "tar.gz"}},
			}},
		}
		casePlan, cerr := registry.PlanInstall(caseIdx, lf, []string{"dev/case-collide"}, nil, runtime.GOOS, runtime.GOARCH)
		if cerr != nil {
			t.Fatal(cerr)
		}
		if _, aerr := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: cfgDir}, caseIdx, registry.TapConfig{ID: "official"}, casePlan); aerr == nil {
			t.Fatal("expected case-insensitive single-owner collision error on Windows/macOS")
		}
	}

	// 4. Dangling symlink rejection (refuse writing through symlink outside mpvConfigDir!)
	symCfg := t.TempDir()
	_ = os.MkdirAll(filepath.Join(symCfg, "scripts"), 0o755)
	outsideTarget := filepath.Join(t.TempDir(), "should_not_be_created.txt")
	danglingLink := filepath.Join(symCfg, "scripts", "good_dep.lua")
	if serr := os.Symlink(outsideTarget, danglingLink); serr == nil {
		symPlan, perr := registry.PlanInstall(failIdx, registry.LoadLockfile(symCfg), []string{"dev/good-dep"}, nil, runtime.GOOS, runtime.GOARCH)
		if perr != nil {
			t.Fatal(perr)
		}
		if _, aerr := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: symCfg}, failIdx, registry.TapConfig{ID: "official"}, symPlan); aerr == nil {
			t.Fatal("ApplyChangePlan MUST refuse writing through dangling symlink!")
		}
		if _, stErr := os.Stat(outsideTarget); !os.IsNotExist(stErr) {
			t.Fatal("dangling symlink target outside mpvConfigDir MUST NOT be created!")
		}
	} else {
		t.Logf("skipping os.Symlink check (unprivileged Windows host): %v", serr)
	}

	// 5. slot:* RequiredBy tracking + slot swap + LockedPackage.Requires persistence + upgrade/re-enable validation!
	slotCfg := t.TempDir()
	oscAURL, oscASHA := makeTar("slot-osc-a", map[string]string{"scripts/slot_osc_a.lua": "-- a\n"})
	oscBURL, oscBSHA := makeTar("slot-osc-b", map[string]string{"scripts/slot_osc_b.lua": "-- b\n"})
	libURL, libSHA := makeTar("slot-lib", map[string]string{"script-modules/slot_lib.lua": "return {}\n"})
	appURL, appSHA := makeTar("slot-app", map[string]string{"scripts/slot_app.lua": "-- app\n"})

	slotIdx := registry.RegistryIndex{
		FormatVersion: 1, Serial: 1,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1, ID: "dev/osc-a", Name: "OscA", Summary: "A", Category: "ui", Version: "1.0.0",
				Provides:  []string{"slot:osc"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscAURL, SHA256: oscASHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/osc-b", Name: "OscB", Summary: "B", Category: "ui", Version: "1.0.0",
				Provides:  []string{"slot:osc"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: oscBURL, SHA256: oscBSHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/lib", Name: "Lib", Summary: "L", Category: "script", Version: "1.2.0",
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: libURL, SHA256: libSHA, Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1, ID: "dev/app", Name: "App", Summary: "App", Category: "script", Version: "1.0.0",
				Requires:  []string{"slot:osc", "dev/lib ^1.0.0"},
				Artifacts: []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: appURL, SHA256: appSHA, Format: "tar.gz"}},
			},
		},
	}

	// Install osc-a + app (pulls dev/lib too)
	p1, err := registry.PlanInstall(slotIdx, registry.LoadLockfile(slotCfg), []string{"dev/osc-a", "dev/app"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("PlanInstall slot batch failed: %v", err)
	}
	slf, err := registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: slotCfg}, slotIdx, registry.TapConfig{ID: "official"}, p1)
	if err != nil {
		t.Fatalf("ApplyChangePlan slot batch failed: %v", err)
	}
	// Verify Requires persisted AND slot:osc provider RequiredBy tracks dev/app!
	if len(slf.Packages["dev/app"].Requires) != 2 {
		t.Fatalf("expected LockedPackage.Requires persisted on dev/app, got %+v", slf.Packages["dev/app"].Requires)
	}
	if !sliceContains(slf.Packages["dev/osc-a"].RequiredBy, "dev/app") {
		t.Fatalf("expected slot:osc provider dev/osc-a.RequiredBy to include dev/app, got %+v", slf.Packages["dev/osc-a"].RequiredBy)
	}
	if !sliceContains(slf.Packages["dev/lib"].RequiredBy, "dev/app") {
		t.Fatalf("expected direct dep dev/lib.RequiredBy to include dev/app, got %+v", slf.Packages["dev/lib"].RequiredBy)
	}
	// Removing or disabling dev/osc-a MUST be blocked while dev/app is enabled!
	if _, rerr := registry.PlanRemove(slf, "dev/osc-a"); rerr == nil {
		t.Fatal("PlanRemove MUST block removing slot:osc provider dev/osc-a while dev/app requires slot:osc")
	}
	if _, terr := registry.PlanToggle(slf, "dev/osc-a", false); terr == nil {
		t.Fatal("PlanToggle MUST block disabling slot:osc provider dev/osc-a while dev/app requires slot:osc")
	}

	// Upgrading dev/lib to 2.0.0 OR 2.0.0-alpha.1 MUST be blocked because dev/app requires ^1.0.0!
	for _, breakingVer := range []string{"2.0.0", "2.0.0-alpha.1"} {
		breakIdx := slotIdx
		breakIdx.Packages = append([]registry.PackageManifest(nil), slotIdx.Packages...)
		breakIdx.Packages[2].Version = breakingVer
		if _, perr := registry.PlanInstall(breakIdx, slf, []string{"dev/lib"}, nil, runtime.GOOS, runtime.GOARCH); perr == nil {
			t.Fatalf("PlanInstall MUST block upgrading dev/lib to %s breaking dev/app (^1.0.0)", breakingVer)
		}
	}
	// Upgrading dev/lib to compatible 1.5.0 succeeds!
	compatIdx := slotIdx
	compatIdx.Packages = append([]registry.PackageManifest(nil), slotIdx.Packages...)
	compatIdx.Packages[2].Version = "1.5.0"
	if _, perr := registry.PlanInstall(compatIdx, slf, []string{"dev/lib"}, nil, runtime.GOOS, runtime.GOARCH); perr != nil {
		t.Fatalf("compatible upgrade dev/lib 1.5.0 should succeed, got %v", perr)
	}

	// Upgrading dev/osc-a to drop Provides:["slot:osc"] MUST be blocked!
	dropSlotIdx := slotIdx
	dropSlotIdx.Packages = append([]registry.PackageManifest(nil), slotIdx.Packages...)
	dropSlotIdx.Packages[0].Version = "1.1.0"
	dropSlotIdx.Packages[0].Provides = nil
	if _, perr := registry.PlanInstall(dropSlotIdx, slf, []string{"dev/osc-a"}, nil, runtime.GOOS, runtime.GOARCH); perr == nil {
		t.Fatal("PlanInstall MUST block upgrading dev/osc-a if it drops required slot:osc")
	}

	// Installing dev/osc-b (replacement provider for slot:osc) succeeds & transfers RequiredBy!
	swapPlan, err := registry.PlanInstall(slotIdx, slf, []string{"dev/osc-b"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("slot swap to dev/osc-b failed: %v", err)
	}
	slf, err = registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: slotCfg}, slotIdx, registry.TapConfig{ID: "official"}, swapPlan)
	if err != nil {
		t.Fatalf("apply slot swap failed: %v", err)
	}
	if sliceContains(slf.Packages["dev/osc-a"].RequiredBy, "dev/app") {
		t.Fatalf("old disabled slot provider dev/osc-a should no longer hold dev/app in RequiredBy: %+v", slf.Packages["dev/osc-a"].RequiredBy)
	}
	if !sliceContains(slf.Packages["dev/osc-b"].RequiredBy, "dev/app") {
		t.Fatalf("new slot provider dev/osc-b MUST hold dev/app in RequiredBy: %+v", slf.Packages["dev/osc-b"].RequiredBy)
	}

	// Disable dev/app -> RequiredBy cleaned on dev/osc-b & dev/lib; then disable dev/lib -> re-enabling dev/app re-enables dev/lib!
	disApp, err := registry.PlanToggle(slf, "dev/app", false)
	if err != nil {
		t.Fatal(err)
	}
	slf, err = registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: slotCfg}, slotIdx, registry.TapConfig{ID: "official"}, disApp)
	if err != nil {
		t.Fatal(err)
	}
	if sliceContains(slf.Packages["dev/osc-b"].RequiredBy, "dev/app") {
		t.Fatalf("disabling dev/app should remove dev/app from dev/osc-b.RequiredBy: %+v", slf.Packages["dev/osc-b"].RequiredBy)
	}

	// Disable dev/lib while dev/app is disabled, then test PlanToggle(dev/app, true) re-enables dev/lib!
	disLib, err := registry.PlanToggle(slf, "dev/lib", false)
	if err != nil {
		t.Fatal(err)
	}
	slf, err = registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: slotCfg}, slotIdx, registry.TapConfig{ID: "official"}, disLib)
	if err != nil {
		t.Fatal(err)
	}
	reEnablePlan, err := registry.PlanToggle(slf, "dev/app", true)
	if err != nil {
		t.Fatalf("PlanToggle re-enabling dev/app with disabled dev/lib should auto-enable dev/lib: %v", err)
	}
	if len(reEnablePlan.Actions) != 2 || reEnablePlan.Actions[0].PackageID != "dev/lib" || reEnablePlan.Actions[1].PackageID != "dev/app" {
		t.Fatalf("expected [enable dev/lib, enable dev/app], got %+v", reEnablePlan.Actions)
	}

	// Remove dev/lib while dev/app is disabled -> PlanToggle(dev/app, true) MUST refuse because dev/lib is missing!
	rmLib, err := registry.PlanRemove(slf, "dev/lib")
	if err != nil {
		t.Fatal(err)
	}
	slf, err = registry.ApplyChangePlan(context.Background(), registry.ApplyOptions{MpvConfigDir: slotCfg}, slotIdx, registry.TapConfig{ID: "official"}, rmLib)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.PlanToggle(slf, "dev/app", true); err == nil {
		t.Fatal("PlanToggle MUST refuse re-enabling dev/app when required dependency dev/lib was removed")
	}

	// Incompatible installed version on re-enable MUST also be refused!
	incompatLF := slf
	incompatLF.Packages["dev/lib"] = registry.LockedPackage{ID: "dev/lib", Version: "2.0.0", Status: "enabled"}
	if _, err := registry.PlanToggle(incompatLF, "dev/app", true); err == nil {
		t.Fatal("PlanToggle MUST refuse re-enabling dev/app when dev/lib@2.0.0 violates ^1.0.0")
	}
}

func TestL1FormsSensitiveKeyRedactionWithoutL2Schema(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)

	luaSrc := `
local options = require 'mp.options'
local opts = {
    font_size = 22,
    api_token = "default_should_not_leak",
    user_password = "",
    session_cookie = "",
}
options.read_options(opts, "l1_demo")
`
	_ = os.WriteFile(filepath.Join(cfgDir, "scripts", "l1_demo.lua"), []byte(luaSrc), 0o644)
	_ = os.WriteFile(filepath.Join(cfgDir, "script-opts", "l1_demo.conf"), []byte("font_size=28\napi_token=LIVE_SECRET_9876\nuser_password=pw12\n"), 0o600)

	// Strictly L1: NO OptionsSchema anywhere!
	locked := &registry.LockedPackage{
		ID:     "community/l1-demo",
		Status: "enabled",
		Files: []registry.OwnedFile{
			{Path: "scripts/l1_demo.lua", Kind: "script"},
			{Path: "script-opts/l1_demo.conf", Kind: "script-opts"},
		},
	}

	form, err := registry.DiscoverScriptOptsForm(cfgDir, nil, locked)
	if err != nil {
		t.Fatalf("DiscoverScriptOptsForm failed: %v", err)
	}
	if !form.HasSecrets {
		t.Fatal("expected HasSecrets=true for L1 script with sensitive key names")
	}
	byKey := make(map[string]registry.ScriptOptField)
	for _, f := range form.Fields {
		byKey[f.Key] = f
	}
	if f := byKey["font_size"]; f.Type != "number" || f.Value != "28" {
		t.Fatalf("non-sensitive field font_size altered: %+v", f)
	}
	if f := byKey["api_token"]; f.Type != "secret" || f.Value != "" || f.Default != "" || f.SecretState == nil || !f.SecretState.Configured || f.SecretState.MaskedHint != "****9876" {
		t.Fatalf("L1 api_token MUST be write-only redacted secret: %+v", f)
	}
	if f := byKey["user_password"]; f.Type != "secret" || f.Value != "" || f.SecretState == nil || !f.SecretState.Configured || f.SecretState.MaskedHint != "****" {
		t.Fatalf("L1 user_password MUST be write-only redacted secret: %+v", f)
	}
	if f := byKey["session_cookie"]; f.Type != "secret" || f.Value != "" || f.SecretState == nil || f.SecretState.Configured {
		t.Fatalf("L1 unconfigured session_cookie MUST be type=secret configured=false: %+v", f)
	}
}

func sliceContains(ss []string, target string) bool {
	for _, s := range ss {
		if s == target {
			return true
		}
	}
	return false
}

func TestSolverCheckSystemDepSkipsWindowsAppsStubAndHonorsEnvOverride(t *testing.T) {
	td := t.TempDir()
	winAppsDir := filepath.Join(td, "Microsoft", "WindowsApps")
	if err := os.MkdirAll(winAppsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Place fake WindowsApps Store stubs (exit 9009 / print nothing) in PATH
	if runtime.GOOS == "windows" {
		_ = os.WriteFile(filepath.Join(winAppsDir, "python3.cmd"), []byte("@exit /b 9009\r\n"), 0o755)
		_ = os.WriteFile(filepath.Join(winAppsDir, "python.cmd"), []byte("@exit /b 9009\r\n"), 0o755)
		_ = os.WriteFile(filepath.Join(winAppsDir, "py.cmd"), []byte("@exit /b 9009\r\n"), 0o755)
		_ = os.WriteFile(filepath.Join(winAppsDir, "fakecli.cmd"), []byte("@echo stub\r\n"), 0o755)
	} else {
		_ = os.WriteFile(filepath.Join(winAppsDir, "python3"), []byte("#!/bin/sh\nexit 127\n"), 0o755)
		_ = os.WriteFile(filepath.Join(winAppsDir, "python"), []byte("#!/bin/sh\nexit 127\n"), 0o755)
	}

	t.Setenv("PATH", winAppsDir)
	t.Setenv("MPVHUB_PYTHON_BIN", "")

	idx := registry.RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages: []registry.PackageManifest{
			{
				SchemaVersion: 1,
				ID:            "dev/py-plugin",
				Name:          "PyPlugin",
				Summary:       "Needs Python 3",
				Category:      "extension",
				Version:       "1.0.0",
				SystemDeps:    []string{"python3"},
				Artifacts:     []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/p.tar.gz", SHA256: strings.Repeat("a", 64), Format: "tar.gz"}},
			},
			{
				SchemaVersion: 1,
				ID:            "dev/cli-plugin",
				Name:          "CLIPlugin",
				Summary:       "Needs fakecli",
				Category:      "script",
				Version:       "1.0.0",
				SystemDeps:    []string{"fakecli"},
				Artifacts:     []registry.ArtifactSpec{{OS: "any", Arch: "any", URL: "https://example.com/c.tar.gz", SHA256: strings.Repeat("b", 64), Format: "tar.gz"}},
			},
		},
	}

	// 1. Fake WindowsApps stub MUST NOT satisfy SystemDeps:["python3"] -> warning emitted!
	planStub, err := registry.PlanInstall(idx, registry.Lockfile{Version: 1}, []string{"dev/py-plugin"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("PlanInstall py-plugin error: %v", err)
	}
	hasPyWarn := false
	for _, w := range planStub.Warnings {
		if strings.Contains(w, `"python3"`) {
			hasPyWarn = true
		}
	}
	if !hasPyWarn {
		t.Fatalf("expected missing python3 warning when only WindowsApps stub exists, got warnings=%v", planStub.Warnings)
	}

	// On Windows, non-python WindowsApps stubs MUST also be skipped!
	if runtime.GOOS == "windows" {
		planCLI, cerr := registry.PlanInstall(idx, registry.Lockfile{Version: 1}, []string{"dev/cli-plugin"}, nil, runtime.GOOS, runtime.GOARCH)
		if cerr != nil {
			t.Fatalf("PlanInstall cli-plugin error: %v", cerr)
		}
		hasCLIWarn := false
		for _, w := range planCLI.Warnings {
			if strings.Contains(w, `"fakecli"`) {
				hasCLIWarn = true
			}
		}
		if !hasCLIWarn {
			t.Fatalf("expected missing fakecli warning when only WindowsApps stub exists, got warnings=%v", planCLI.Warnings)
		}
	}

	// 2. Setting MPVHUB_PYTHON_BIN to a valid Python 3 responder MUST clear the warning!
	realBinDir := filepath.Join(td, "realpy")
	if merr := os.MkdirAll(realBinDir, 0o755); merr != nil {
		t.Fatal(merr)
	}
	var fakePy3 string
	if runtime.GOOS == "windows" {
		fakePy3 = filepath.Join(realBinDir, "my_python3.cmd")
		_ = os.WriteFile(fakePy3, []byte("@echo Python 3.12.9\r\n"), 0o755)
	} else {
		fakePy3 = filepath.Join(realBinDir, "my_python3")
		_ = os.WriteFile(fakePy3, []byte("#!/bin/sh\necho \"Python 3.12.9\"\n"), 0o755)
	}
	t.Setenv("MPVHUB_PYTHON_BIN", fakePy3)

	planOK, err := registry.PlanInstall(idx, registry.Lockfile{Version: 1}, []string{"dev/py-plugin"}, nil, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Fatalf("PlanInstall py-plugin with MPVHUB_PYTHON_BIN error: %v", err)
	}
	for _, w := range planOK.Warnings {
		if strings.Contains(w, `"python3"`) {
			t.Fatalf("unexpected missing python3 warning when MPVHUB_PYTHON_BIN is valid: %v", planOK.Warnings)
		}
	}
}
