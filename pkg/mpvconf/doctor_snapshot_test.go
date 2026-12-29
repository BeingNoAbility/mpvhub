package mpvconf_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestSnapshotAndRollbackByteIdenticalAndSymlinkSafe(t *testing.T) {
	td := t.TempDir()
	realDir := filepath.Join(td, "stow")
	cfgDir := filepath.Join(td, "mpv")
	_ = os.MkdirAll(realDir, 0o755)
	_ = os.MkdirAll(cfgDir, 0o755)

	realConf := filepath.Join(realDir, "mpv.conf")
	origBytes := []byte("# original\nvo=gpu\n")

	linkConf := filepath.Join(cfgDir, "mpv.conf")
	if runtime.GOOS != "windows" {
		_ = os.WriteFile(realConf, origBytes, 0o644)
		if err := os.Symlink(realConf, linkConf); err != nil {
			t.Fatal(err)
		}
	} else {
		_ = os.WriteFile(linkConf, origBytes, 0o644)
		realConf = linkConf
	}

	snap, err := mpvconf.CreateSnapshot(cfgDir, "", "test-commit", []string{"mpv.conf", mpvconf.ManagedRelPath})
	if err != nil {
		t.Fatal(err)
	}

	if _, werr := mpvconf.AtomicWriteFile(linkConf, mpvconf.MountManagedAnchor(origBytes)); werr != nil {
		t.Fatal(werr)
	}
	managedPath := filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	rendered, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, werr := mpvconf.AtomicWriteFile(managedPath, rendered); werr != nil {
		t.Fatal(werr)
	}

	if _, rerr := mpvconf.RollbackSnapshot(cfgDir, snap.ID); rerr != nil {
		t.Fatal(rerr)
	}
	restored, _ := os.ReadFile(realConf)
	if !bytes.Equal(restored, origBytes) {
		t.Fatalf("rollback mismatch:\ngot:  %q\nwant: %q", restored, origBytes)
	}
	if _, serr := os.Stat(managedPath); !os.IsNotExist(serr) {
		t.Fatalf("expected newly-created managed.mpv.conf to be removed on rollback")
	}
	if runtime.GOOS != "windows" {
		st, lerr := os.Lstat(linkConf)
		if lerr != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatal("rollback destroyed dotfiles symlink")
		}
	}
}

func TestConfigDoctorDetectsPitfallsAndPersistsIgnores(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts", "uosc"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte("profile=gpu-hq\nsub-ass-override=force\n"), 0o644)

	env := mpvenv.EnvInfo{MpvFound: false, ConfigDir: cfgDir}
	rep := mpvconf.RunDoctor(context.Background(), env, nil)
	ids := make(map[string]bool)
	for _, f := range rep.Findings {
		ids[f.ID] = true
	}
	for _, want := range []string{"deprecated-gpu-hq", "dual-osc-conflict", "sub-ass-override-destructive"} {
		if !ids[want] {
			t.Fatalf("expected Config Doctor finding %q, got %+v", want, rep.Findings)
		}
	}

	if err := mpvconf.SaveDoctorIgnores(cfgDir, []string{"deprecated-gpu-hq"}); err != nil {
		t.Fatal(err)
	}
	rep2 := mpvconf.RunDoctor(context.Background(), env, nil)
	if rep2.WarningCount >= rep.WarningCount {
		t.Fatalf("expected warning count to drop after ignoring finding: before=%d after=%d", rep.WarningCount, rep2.WarningCount)
	}

	managedWithUosc, err := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: map[string]string{"deband": "yes"},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "tomasklaen/uosc",
				Options:  map[string]string{"osc": "no", "osd-bar": "no"},
				Shaders: []mpvconf.ShaderEntry{
					{Path: "~~/shaders/stage1.glsl", Stage: "pre-scale", Order: 10},
					{Path: "~~/shaders/stage2.glsl", Stage: "post-scale", Order: 20},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedWithUosc, 0o644)

	parsed := mpvconf.ParseManagedMpvConf(managedWithUosc)
	if len(parsed.PluginPatches) != 1 || len(parsed.PluginPatches[0].Shaders) != 2 || parsed.PluginPatches[0].Shaders[1].Path != "~~/shaders/stage2.glsl" {
		t.Fatalf("ordered Shaders did not round-trip cleanly: %+v", parsed.PluginPatches)
	}
	if _, leaked := parsed.GlobalOptions["osc"]; leaked {
		t.Fatalf("PluginPatch option leaked into GlobalOptions: %+v", parsed.GlobalOptions)
	}

	rep3 := mpvconf.RunDoctor(context.Background(), env, nil)
	for _, f := range rep3.Findings {
		if f.ID == "dual-osc-conflict" {
			t.Fatalf("Doctor falsely reported dual-osc-conflict even though uosc PluginPatch sets osc=no!")
		}
	}
}

func TestAtomicWriteWithCASModeEnforces0600AndRedacts409Secrets(t *testing.T) {
	cfgDir := t.TempDir()
	optFile := filepath.Join(cfgDir, "script-opts", "secret_demo.json")
	_ = os.MkdirAll(filepath.Dir(optFile), 0o755)
	_ = os.WriteFile(optFile, []byte(`{"apiKey":"SUPER_SECRET_V1"}`), 0o644)

	_, rev1, err := mpvconf.ReadFileWithRevision(optFile)
	if err != nil {
		t.Fatal(err)
	}
	snapRoot := mpvconf.SnapshotsDir(cfgDir)
	_, conflict, err := mpvconf.AtomicWriteWithCASMode(cfgDir, optFile, snapRoot, "ext-save", []byte(`{"apiKey":"SUPER_SECRET_V2"}`), &rev1, 0o600, true)
	if err != nil || conflict != nil {
		t.Fatalf("AtomicWriteWithCASMode failed: conflict=%+v err=%v", conflict, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(optFile)
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 permissions on secret file, got %o", st.Mode().Perm())
		}
	}

	// Simulate stale CAS write with redactSecretsOnConflict=true -> 409 MUST NOT leak SUPER_SECRET_V2!
	_, conflict2, err := mpvconf.AtomicWriteWithCASMode(cfgDir, optFile, snapRoot, "ext-save", []byte(`{"apiKey":"NEW"}`), &rev1, 0o600, true)
	if err != nil || conflict2 == nil {
		t.Fatalf("expected CAS conflict, got conflict=%+v err=%v", conflict2, err)
	}
	if !conflict2.SecretsRedacted || strings.Contains(conflict2.CurrentDiskText, "SUPER_SECRET_V2") || strings.Contains(conflict2.DiskDiffFromExpected, "SUPER_SECRET_V2") {
		t.Fatalf("409 CAS conflict leaked secret plaintext: %+v", conflict2)
	}

	snaps, err := mpvconf.ListSnapshots(cfgDir)
	if err != nil || len(snaps) != 1 || snaps[0].Files[0].RelPath != "script-opts/secret_demo.json" {
		t.Fatalf("snapshot must preserve full script-opts/ relpath: %+v err=%v", snaps, err)
	}
	if _, err := mpvconf.RollbackSnapshot(cfgDir, snaps[0].ID); err != nil {
		t.Fatalf("RollbackSnapshot failed: %v", err)
	}
	got, _ := os.ReadFile(optFile)
	if string(got) != `{"apiKey":"SUPER_SECRET_V1"}` {
		t.Fatalf("expected rollback to V1, got %q", string(got))
	}
}

func TestRunDoctorMissingSystemDepsWarning(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	lockJSON := `{
		"version": 1,
		"packages": {
			"dev/enabled-pkg": {"id": "dev/enabled-pkg", "status": "enabled", "systemDeps": ["definitely_missing_doctor_cli_777"]},
			"dev/disabled-pkg": {"id": "dev/disabled-pkg", "status": "disabled", "systemDeps": ["definitely_missing_disabled_cli_888"]}
		}
	}`
	if err := os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "lockfile.json"), []byte(lockJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	rep := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, nil)
	foundEnabled := false
	for _, f := range rep.Findings {
		if f.Severity == "warning" && strings.Contains(f.ID, "definitely_missing_doctor_cli_777") {
			foundEnabled = true
		}
		if strings.Contains(f.ID, "definitely_missing_disabled_cli_888") {
			t.Fatalf("disabled package systemDeps must not warn in doctor: %+v", f)
		}
	}
	if !foundEnabled {
		t.Fatalf("expected doctor warning for enabled package missing systemDeps, got findings=%+v", rep.Findings)
	}
}

func TestFileRevisionCASJavaScriptSafeIntegerAndForceOverwrite(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "mpv.conf")
	if err := os.WriteFile(cfgPath, []byte("vo=gpu-next\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Simulate Windows NTFS 100ns timestamp that loses precision if serialized as 19-digit UnixNano in JS float64.
	ntfsTime := time.Unix(1766484320, 123456700)
	_ = os.Chtimes(cfgPath, ntfsTime, ntfsTime)

	_, rev, err := mpvconf.ReadFileWithRevision(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	const jsMaxSafeInt = int64(9007199254740991)
	if rev.MtimeUnixMilli <= 0 || rev.MtimeUnixMilli > jsMaxSafeInt {
		t.Fatalf("MtimeUnixMilli=%d must be strictly within JS Number.MAX_SAFE_INTEGER", rev.MtimeUnixMilli)
	}

	// Simulate exact browser JSON.parse -> float64 -> JSON.stringify round-trip.
	wire, _ := json.Marshal(rev)
	var jsObj map[string]any
	if uerr := json.Unmarshal(wire, &jsObj); uerr != nil {
		t.Fatal(uerr)
	}
	roundTripBytes, _ := json.Marshal(jsObj)
	var fromJS mpvconf.FileRevision
	if uerr := json.Unmarshal(roundTripBytes, &fromJS); uerr != nil {
		t.Fatal(uerr)
	}

	// Touch mtime without changing content bytes: CAS MUST succeed (no spurious Windows 409 loop).
	touched := ntfsTime.Add(3 * time.Second)
	_ = os.Chtimes(cfgPath, touched, touched)
	newRev, conflict, err := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "js-roundtrip", []byte("vo=gpu-next\r\nhwdec=auto-safe\r\n"), &fromJS)
	if err != nil || conflict != nil {
		t.Fatalf("expected CAS write to succeed after JS float64 roundtrip & mtime touch, conflict=%+v err=%v", conflict, err)
	}

	// External byte modification MUST trigger 409 conflict, and retrying with conflict.ActualRevision MUST succeed!
	if werr := os.WriteFile(cfgPath, []byte("vo=gpu\r\n"), 0o644); werr != nil {
		t.Fatal(werr)
	}
	_, conflict2, err := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "stale-write", []byte("vo=gpu-next\r\n"), &newRev)
	if err != nil || conflict2 == nil {
		t.Fatalf("expected CASConflictError after external byte edit, got conflict=%+v err=%v", conflict2, err)
	}
	actual := conflict2.ActualRevision
	if _, conflict3, werr := mpvconf.AtomicWriteWithCAS(dir, cfgPath, mpvconf.SnapshotsDir(dir), "force-overwrite", []byte("vo=gpu-next\r\n"), &actual); werr != nil || conflict3 != nil {
		t.Fatalf("expected force overwrite with conflict.ActualRevision to succeed, conflict=%+v err=%v", conflict3, werr)
	}
}

func TestPostAnchorUserLinesOverrideManagedInCatalogAndDoctor(t *testing.T) {
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, ".mpvhub"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts", "uosc"), 0o755)

	// mpv.conf has:
	//   L1: vo=gpu (BEFORE anchor -> overridden by managed vo=gpu-next)
	//   L2: keep-open=no (BEFORE anchor -> overridden by managed keep-open=yes)
	//   L4-L7: managed anchor block
	//   L9: hwdec=no (AFTER anchor -> overrides managed hwdec=auto-safe!)
	//   L10: osc=yes (AFTER anchor -> overrides uosc plugin patch osc=no!)
	//   L11-L12: [custom-hdr] deband=no (profile block after anchor -> does NOT override top-level)
	userConf := strings.Join([]string{
		"vo=gpu",
		"keep-open=no",
		"",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"",
		"hwdec=no",
		"osc=yes",
		"[custom-hdr]",
		"deband=no",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), []byte(userConf), 0o644); err != nil {
		t.Fatal(err)
	}

	managedState := mpvconf.ManagedState{
		GlobalOptions: map[string]string{
			"vo":        "gpu-next",
			"keep-open": "yes",
			"hwdec":     "auto-safe",
			"deband":    "yes",
		},
		PluginPatches: []mpvconf.PluginPatch{
			{
				PluginID: "tomasklaen/uosc",
				Options:  map[string]string{"osc": "no", "osd-bar": "no"},
			},
		},
	}
	managedBytes, err := mpvconf.RenderManagedMpvConf(managedState)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, ".mpvhub", "managed.mpv.conf"), managedBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	entries, _ := mpvconf.ParseMpvConf([]byte(userConf))
	byKey := map[string]mpvconf.ParsedEntry{}
	for _, e := range entries {
		if e.Profile == "" && !e.InsideAnchor {
			byKey[e.Key] = e
		}
	}
	if byKey["vo"].AfterAnchor || byKey["keep-open"].AfterAnchor {
		t.Fatalf("pre-anchor entries must have AfterAnchor=false: %+v", byKey)
	}
	if !byKey["hwdec"].AfterAnchor || byKey["hwdec"].Line != 9 {
		t.Fatalf("expected hwdec at L9 to have AfterAnchor=true, got %+v", byKey["hwdec"])
	}
	if !byKey["osc"].AfterAnchor || byKey["osc"].Line != 10 {
		t.Fatalf("expected osc at L10 to have AfterAnchor=true, got %+v", byKey["osc"])
	}

	cat := mpvconf.BuildEnrichedCatalog(nil, entries, managedState)
	catByKey := map[string]mpvconf.EnrichedOption{}
	for _, opt := range cat {
		catByKey[opt.Key] = opt
	}
	if opt := catByKey["vo"]; opt.Source != "managed" || opt.EffectiveValue != "gpu-next" || opt.UserAfterAnchor || opt.SourceLocation != mpvconf.ManagedRelPath || opt.UserLocation != "mpv.conf:L1" {
		t.Fatalf("pre-anchor vo should be overridden by managed while preserving UserLocation: %+v", opt)
	}
	if opt := catByKey["hwdec"]; opt.Source != "user" || opt.EffectiveValue != "no" || opt.ManagedValue != "auto-safe" || !opt.UserAfterAnchor || opt.SourceLocation != "mpv.conf:L9" || opt.UserLocation != "mpv.conf:L9" {
		t.Fatalf("post-anchor hwdec must override managed and preserve UserLocation: %+v", opt)
	}
	if opt := catByKey["deband"]; opt.Source != "managed" || opt.EffectiveValue != "yes" || opt.UserAfterAnchor || opt.UserLocation != "" {
		t.Fatalf("profile-scoped deband after anchor must NOT override top-level managed option or set UserLocation: %+v", opt)
	}

	rep := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, nil)
	found := map[string]mpvconf.DoctorFinding{}
	for _, f := range rep.Findings {
		found[f.ID] = f
	}
	if f, ok := found["user-after-anchor-override-hwdec"]; !ok || f.Severity != "warning" || f.Source != "mpv.conf:L9" {
		t.Fatalf("expected user-after-anchor-override-hwdec warning at L9, got %+v", rep.Findings)
	}
	if f, ok := found["user-after-anchor-override-osc"]; !ok || f.Severity != "warning" || f.Source != "mpv.conf:L10" {
		t.Fatalf("expected user-after-anchor-override-osc warning at L10, got %+v", rep.Findings)
	}
	// Because post-anchor osc=yes overrides uosc's osc=no, Doctor MUST detect dual-osc-conflict AND omit futile FixOptions with FixShadowedBy!
	if f, ok := found["dual-osc-conflict"]; !ok || len(f.FixOptions) != 0 || f.FixShadowedBy != "mpv.conf:L10" {
		t.Fatalf("expected dual-osc-conflict with empty FixOptions and FixShadowedBy=mpv.conf:L10, got %+v", f)
	}
	// Similarly hwdec-disabled fires because post-anchor hwdec=no wins, and omits futile FixOptions with FixShadowedBy!
	if f, ok := found["hwdec-disabled"]; !ok || len(f.FixOptions) != 0 || f.FixShadowedBy != "mpv.conf:L9" {
		t.Fatalf("expected hwdec-disabled with empty FixOptions and FixShadowedBy=mpv.conf:L9, got %+v", f)
	}

	// Also test manual Nix/Home Manager style include without anchor comments!
	manualConf := "vo=gpu\ninclude=\"~~/.mpvhub/managed.mpv.conf\"\nvo=sdl\n"
	mEntries, _ := mpvconf.ParseMpvConf([]byte(manualConf))
	var preVO, postVO *mpvconf.ParsedEntry
	for i := range mEntries {
		if mEntries[i].Key == "vo" {
			if mEntries[i].AfterAnchor {
				postVO = &mEntries[i]
			} else {
				preVO = &mEntries[i]
			}
		}
	}
	if preVO == nil || preVO.Value != "gpu" || postVO == nil || postVO.Value != "sdl" || postVO.Line != 3 {
		t.Fatalf("manual include without anchor comments failed AfterAnchor split: %+v", mEntries)
	}
}

func TestParseMpvConfAfterAnchorUsesLastTopLevelManagedInclude(t *testing.T) {
	// Manual managed include at L1, user vo=gpu at L2, anchor block with include at L6, user hwdec=no at L8,
	// plus a profile-scoped include at L10 (NOT top-level) that must NOT shift the top-level boundary.
	raw := strings.Join([]string{
		`include="~~/.mpvhub/managed.mpv.conf"`,
		"vo=gpu",
		"",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"hwdec=no",
		"[other-profile]",
		`include="~~/.mpvhub/managed.mpv.conf"`,
		"deband=no",
		"",
	}, "\n")
	entries, _ := mpvconf.ParseMpvConf([]byte(raw))
	byKey := map[string]mpvconf.ParsedEntry{}
	for _, e := range entries {
		if !e.InsideAnchor && e.Key != "include" {
			byKey[e.Key] = e
		}
	}
	if byKey["vo"].AfterAnchor {
		t.Fatalf("vo=gpu between first and last top-level managed include MUST have AfterAnchor=false, got %+v", byKey["vo"])
	}
	if !byKey["hwdec"].AfterAnchor || byKey["hwdec"].Line != 8 {
		t.Fatalf("hwdec=no after last top-level managed include MUST have AfterAnchor=true, got %+v", byKey["hwdec"])
	}

	// Reverse order: anchor block first, then user vo=gpu, then manual top-level include, then hwdec=no.
	raw2 := strings.Join([]string{
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"vo=gpu",
		`include="~~/.mpvhub/managed.mpv.conf"`,
		"hwdec=no",
		"",
	}, "\n")
	entries2, _ := mpvconf.ParseMpvConf([]byte(raw2))
	byKey2 := map[string]mpvconf.ParsedEntry{}
	for _, e := range entries2 {
		if !e.InsideAnchor && e.Key != "include" {
			byKey2[e.Key] = e
		}
	}
	if byKey2["vo"].AfterAnchor {
		t.Fatalf("vo=gpu before final manual managed include MUST have AfterAnchor=false, got %+v", byKey2["vo"])
	}
	if !byKey2["hwdec"].AfterAnchor {
		t.Fatalf("hwdec=no after final manual managed include MUST have AfterAnchor=true, got %+v", byKey2["hwdec"])
	}
}

func TestDoctorFixShadowedByDeterminismValueEqualityRules7And8AndLocaleGating(t *testing.T) {
	findByID := func(rep mpvconf.DoctorReport, id string) (mpvconf.DoctorFinding, bool) {
		for _, f := range rep.Findings {
			if f.ID == id {
				return f, true
			}
		}
		return mpvconf.DoctorFinding{}, false
	}

	// 1. Value-equality non-shadowing: post-anchor osd-bar=NO already matches desired "no" (case-insensitive),
	//    so dual-osc-conflict MUST NOT be marked shadowed when osc is only set before the anchor!
	cfgEq := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgEq, "scripts", "uosc"), 0o755)
	confEq := strings.Join([]string{
		"osc=yes",
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"osd-bar=NO",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgEq, "mpv.conf"), []byte(confEq), 0o644); err != nil {
		t.Fatal(err)
	}
	repEq := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgEq, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: "en"})
	fEq, ok := findByID(repEq, "dual-osc-conflict")
	if !ok {
		t.Fatalf("expected dual-osc-conflict finding, got %+v", repEq.Findings)
	}
	if fEq.FixShadowedBy != "" || fEq.FixOptions["osc"] != "no" || fEq.FixOptions["osd-bar"] != "no" {
		t.Fatalf("matching post-anchor value osd-bar=NO must NOT shadow dual-osc-conflict fix: %+v", fEq)
	}

	// 2. Deterministic sorted-key shadowing: both osd-bar=yes (L6) and osc=yes (L7) sit after anchor;
	//    "osc" sorts before "osd-bar", so FixShadowedBy MUST ALWAYS be mpv.conf:L7 across repeated runs!
	cfgDet := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDet, "scripts", "uosc"), 0o755)
	confDet := strings.Join([]string{
		mpvconf.ManagedAnchorBegin,
		"[default]",
		mpvconf.ManagedIncludeLine,
		mpvconf.ManagedAnchorEnd,
		"",
		"osd-bar=yes",
		"osc=yes",
		"keep-open=",
		"sub-font=",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cfgDet, "mpv.conf"), []byte(confDet), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		repDet := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDet, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: "zh-CN"})
		fDual, ok := findByID(repDet, "dual-osc-conflict")
		if !ok || fDual.FixShadowedBy != "mpv.conf:L7" || len(fDual.FixOptions) != 0 {
			t.Fatalf("run %d: expected deterministic FixShadowedBy=mpv.conf:L7 for dual-osc-conflict, got %+v", i, fDual)
		}
		// Rule 8 (tip-keep-open) post-anchor shadowing via empty keep-open= at L8
		fKeep, ok := findByID(repDet, "tip-keep-open")
		if !ok || fKeep.FixShadowedBy != "mpv.conf:L8" || len(fKeep.FixOptions) != 0 || fKeep.FixSummary != "" {
			t.Fatalf("run %d: expected Rule 8 tip-keep-open shadowed by mpv.conf:L8, got %+v", i, fKeep)
		}
		// Rule 7 (windows-cjk-sub-font) post-anchor shadowing via empty sub-font= at L9 on Windows zh-CN
		fFont, hasFont := findByID(repDet, "windows-cjk-sub-font")
		if runtime.GOOS == "windows" {
			if !hasFont || fFont.FixShadowedBy != "mpv.conf:L9" || len(fFont.FixOptions) != 0 || fFont.FixSummary != "" {
				t.Fatalf("run %d: expected Rule 7 windows-cjk-sub-font shadowed by mpv.conf:L9, got %+v", i, fFont)
			}
		} else if hasFont {
			t.Fatalf("Rule 7 must not fire on non-Windows: %+v", fFont)
		}
	}

	// 3. Rule 7 locale gating: triggers strictly on Windows + zh* locales (NOT en, ja-JP, zha, or empty).
	cfgLoc := t.TempDir()
	for _, tc := range []struct {
		locale   string
		wantRule bool
	}{
		{"en", false},
		{"en-US", false},
		{"ja-JP", false},
		{"zha", false},
		{"", false},
		{"zh", runtime.GOOS == "windows"},
		{"zh-CN", runtime.GOOS == "windows"},
		{"zh-TW", runtime.GOOS == "windows"},
	} {
		rep := mpvconf.RunDoctorWithOptions(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgLoc, MpvFound: false}, nil, mpvconf.DoctorOptions{Locale: tc.locale})
		f, found := findByID(rep, "windows-cjk-sub-font")
		if found != tc.wantRule {
			t.Fatalf("locale=%q (goos=%s): windows-cjk-sub-font found=%v want=%v", tc.locale, runtime.GOOS, found, tc.wantRule)
		}
		if tc.wantRule && (f.FixOptions["sub-font"] != "Microsoft YaHei UI" || f.FixShadowedBy != "") {
			t.Fatalf("locale=%q: expected Microsoft YaHei UI fix without shadowing, got %+v", tc.locale, f)
		}
	}
}

func TestRollbackSnapshotOldestOf30AndRejectsSnapFileTraversal(t *testing.T) {
	cfgDir := t.TempDir()
	mpvConf := filepath.Join(cfgDir, "mpv.conf")
	snapsRoot := mpvconf.SnapshotsDir(cfgDir)
	if err := os.MkdirAll(snapsRoot, 0o700); err != nil {
		t.Fatal(err)
	}

	// Populate exactly 30 retained snapshots with lexicographically ordered IDs so snap #01 is the oldest.
	oldestID := "20260101-000001-001"
	for i := 1; i <= 30; i++ {
		id := "20260101-0000" + strings.ReplaceAll(time.Date(2026, 1, 1, 0, 0, i, 0, time.UTC).Format("05"), " ", "0") + "-" + strings.Repeat("0", 2-len(string(rune('0'+i/10)))) + string(rune('0'+i/10)) + string(rune('0'+i%10))
		if i == 1 {
			id = oldestID
		}
		dir := filepath.Join(snapsRoot, id)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		content := []byte("vo=snap-" + id + "\n")
		if err := os.WriteFile(filepath.Join(dir, "f00_mpv.conf"), content, 0o600); err != nil {
			t.Fatal(err)
		}
		meta := mpvconf.SnapshotMeta{
			ID:        id,
			Reason:    "batch",
			CreatedAt: int64(1700000000000 + i*1000),
			Files: []mpvconf.SnapshotFileRef{{
				RelPath:  "mpv.conf",
				Existed:  true,
				SnapFile: "f00_mpv.conf",
			}},
		}
		rawMeta, _ := json.MarshalIndent(meta, "", "  ")
		if err := os.WriteFile(filepath.Join(dir, "meta.json"), rawMeta, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(mpvConf, []byte("vo=current-after-30\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Rolling back the oldest of 30 snapshots MUST NOT delete its own files during pre-rollback pruning.
	if _, err := mpvconf.RollbackSnapshot(cfgDir, oldestID); err != nil {
		t.Fatalf("RollbackSnapshot on oldest of 30 snapshots failed: %v", err)
	}
	got, err := os.ReadFile(mpvConf)
	if err != nil {
		t.Fatal(err)
	}
	want := "vo=snap-" + oldestID + "\n"
	if string(got) != want {
		t.Fatalf("restored content mismatch: got %q, want %q", string(got), want)
	}
	snaps, err := mpvconf.ListSnapshots(cfgDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) > 30 {
		t.Fatalf("expected snapshot retention <= 30, got %d", len(snaps))
	}

	// Path traversal in meta.json f.SnapFile MUST be rejected before creating pre-rollback or mutating mpv.conf.
	secretOutside := filepath.Join(snapsRoot, "outside.txt")
	if err := os.WriteFile(secretOutside, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	evilID := "20261231-235959-bad"
	evilDir := filepath.Join(snapsRoot, evilID)
	if err := os.MkdirAll(evilDir, 0o700); err != nil {
		t.Fatal(err)
	}
	evilMeta, _ := json.Marshal(mpvconf.SnapshotMeta{
		ID:        evilID,
		Reason:    "evil",
		CreatedAt: time.Now().UnixMilli(),
		Files: []mpvconf.SnapshotFileRef{{
			RelPath:  "mpv.conf",
			Existed:  true,
			SnapFile: "../outside.txt",
		}},
	})
	if err := os.WriteFile(filepath.Join(evilDir, "meta.json"), evilMeta, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := mpvconf.RollbackSnapshot(cfgDir, evilID); err == nil {
		t.Fatal("expected RollbackSnapshot to reject SnapFile path traversal")
	}
	afterEvil, _ := os.ReadFile(mpvConf)
	if string(afterEvil) != want {
		t.Fatalf("rejected traversal rollback must not mutate mpv.conf, got %q", string(afterEvil))
	}
}

func TestRollbackSnapshotPreserves0600ModeOnDeletedSecretFile(t *testing.T) {
	cfgDir := t.TempDir()
	secretRel := "script-opts/secret_creds.json"
	secretPath := filepath.Join(cfgDir, filepath.FromSlash(secretRel))
	if err := os.MkdirAll(filepath.Dir(secretPath), 0o700); err != nil {
		t.Fatal(err)
	}
	orig := []byte(`{"apiKey":"top-secret-token"}`)
	if err := os.WriteFile(secretPath, orig, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(secretPath, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	snap, err := mpvconf.CreateSnapshot(cfgDir, "", "secret-backup", []string{secretRel})
	if err != nil {
		t.Fatalf("CreateSnapshot failed: %v", err)
	}
	if len(snap.Files) != 1 || snap.Files[0].Mode == 0 {
		t.Fatalf("expected SnapshotFileRef.Mode to be recorded, got %+v", snap.Files)
	}
	if runtime.GOOS != "windows" && snap.Files[0].Mode != 0o600 {
		t.Fatalf("expected recorded mode 0600, got %04o", snap.Files[0].Mode)
	}

	// Delete the secret file entirely before rolling back!
	if rerr := os.Remove(secretPath); rerr != nil {
		t.Fatal(rerr)
	}
	if _, rbErr := mpvconf.RollbackSnapshot(cfgDir, snap.ID); rbErr != nil {
		t.Fatalf("RollbackSnapshot failed: %v", rbErr)
	}
	got, err := os.ReadFile(secretPath)
	if err != nil || !bytes.Equal(got, orig) {
		t.Fatalf("restored secret mismatch: got=%q err=%v", got, err)
	}
	if runtime.GOOS != "windows" {
		st, serr := os.Stat(secretPath)
		if serr != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("deleted 0600 secret file MUST roll back with 0600 permissions (never 0644), got %04o err=%v", st.Mode().Perm(), serr)
		}
	}
}

func TestCreateSnapshotErrorsPropagateInAtomicWriteWithCASMode(t *testing.T) {
	cfgDir := t.TempDir()
	target := filepath.Join(cfgDir, "mpv.conf")
	orig := []byte("vo=gpu-next\n")
	if err := os.WriteFile(target, orig, 0o644); err != nil {
		t.Fatal(err)
	}
	_, rev, err := mpvconf.ReadFileWithRevision(target)
	if err != nil {
		t.Fatal(err)
	}

	// Place a regular file at snapshotRoot so CreateSnapshot fails to MkdirAll inside it.
	blockedSnapRoot := filepath.Join(cfgDir, "blocked-snaps")
	if err := os.WriteFile(blockedSnapRoot, []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := mpvconf.AtomicWriteWithCASMode(cfgDir, target, blockedSnapRoot, "should-fail", []byte("vo=gpu\n"), &rev, 0, false); err == nil {
		t.Fatal("expected AtomicWriteWithCASMode to propagate CreateSnapshot error instead of swallowing it")
	}
	// Target file MUST remain untouched when snapshot backup failed.
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, orig) {
		t.Fatalf("target file was overwritten despite snapshot failure: got %q", got)
	}
}

func TestRedactDoctorReportRawLogAndWindowsCaseInsensitivity(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", `C:\Users\Alice`)
	} else {
		t.Setenv("HOME", `/Users/Alice`)
	}
	rep := mpvconf.DoctorReport{
		ConfigDir: `c:\users\ALICE\AppData\Roaming\mpv`,
		Findings: []mpvconf.DoctorFinding{
			{
				ID:       "f1",
				Severity: "warning",
				Title:    `Issue in C:\Users\Alice\AppData\Roaming\mpv\mpv.conf`,
				Detail:   `Also saw \Users\Alice\videos and D:\Users\alice\clip.mkv and c:/users/ALICE/sub.conf`,
				Source:   `\Users\ALICE\mpv.conf:L3`,
			},
		},
		DryRun: &mpvenv.DryRunResult{
			OK: false,
			RawLog: strings.Join([]string{
				`[0.001][e] C:\Users\Alice\AppData\Roaming\mpv\mpv.conf:3: unknown option`,
				`[0.002][e] c:\users\alice\AppData\Roaming\mpv\extra.conf:9: parse error`,
				`[0.003][w] \Users\ALICE\shaders\custom.glsl failed`,
				`[0.004][w] /Users/alice/.config/mpv/mpv.conf deprecated`,
			}, "\n"),
			Issues: []mpvenv.DryRunIssue{
				{
					Severity: "error",
					File:     `C:\Users\ALICE\mpv.conf`,
					Message:  `Failed at c:\users\alice\AppData\Roaming\mpv\mpv.conf:3`,
				},
			},
		},
	}

	redacted := mpvconf.RedactDoctorReport(rep)
	for name, val := range map[string]string{
		"ConfigDir":      redacted.ConfigDir,
		"Finding.Title":  redacted.Findings[0].Title,
		"Finding.Detail": redacted.Findings[0].Detail,
		"Finding.Source": redacted.Findings[0].Source,
		"DryRun.RawLog":  redacted.DryRun.RawLog,
		"DryRun.File":    redacted.DryRun.Issues[0].File,
		"DryRun.Message": redacted.DryRun.Issues[0].Message,
	} {
		if strings.Contains(strings.ToLower(val), "alice") {
			t.Fatalf("%s leaked username after RedactDoctorReport: %q", name, val)
		}
	}
	if !strings.Contains(redacted.DryRun.RawLog, `~\AppData\Roaming\mpv\mpv.conf:3`) ||
		!strings.Contains(redacted.DryRun.RawLog, `~\shaders\custom.glsl`) {
		t.Fatalf("expected tilde replacement in DryRun.RawLog, got:\n%s", redacted.DryRun.RawLog)
	}
	// Original report must not be mutated.
	if !strings.Contains(rep.DryRun.RawLog, "Alice") {
		t.Fatal("RedactDoctorReport mutated original DryRun.RawLog")
	}
}

func TestRunDoctorMpvOutdatedRule(t *testing.T) {
	cfgDir := t.TempDir()
	env := mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}
	hasOutdated := func(ver string) (mpvconf.DoctorFinding, bool) {
		var caps *mpvenv.Capabilities
		if ver != "<nil>" {
			caps = &mpvenv.Capabilities{Version: ver}
		}
		rep := mpvconf.RunDoctor(context.Background(), env, caps)
		for _, f := range rep.Findings {
			if f.ID == "mpv-outdated" {
				return f, true
			}
		}
		return mpvconf.DoctorFinding{}, false
	}
	for _, oldVer := range []string{"0.35.1", "0.36.0-dirty", "v0.36.9"} {
		f, ok := hasOutdated(oldVer)
		if !ok || f.RuleCode != "mpv-outdated" || f.Severity != "warning" || len(f.FixOptions) != 0 {
			t.Fatalf("version %q should emit read-only mpv-outdated warning, got ok=%v f=%+v", oldVer, ok, f)
		}
		if !strings.Contains(f.DetailEN, "flatpak install flathub io.mpv.Mpv") || !strings.Contains(f.Detail, "flatpak install flathub io.mpv.Mpv") {
			t.Fatalf("mpv-outdated finding must mention Flatpak install command: %+v", f)
		}
	}
	for _, okVer := range []string{"0.37.0", "0.42.0-3-g902818753", "1c9c2f5", "", "custom-git-build", "<nil>"} {
		if f, found := hasOutdated(okVer); found {
			t.Fatalf("version %q must NOT trigger mpv-outdated, got %+v", okVer, f)
		}
	}
}

func TestRunDoctorGitHashVersionAndMpvFound(t *testing.T) {
	cfgDir := t.TempDir()
	vl, ver, _, _ := mpvenv.ParseVersionOutput("mpv 1c9c2f5 Copyright © 2000-2023 mpv/MPlayer/mplayer2 projects\n")
	if ver != "1c9c2f5" {
		t.Fatalf("ParseVersionOutput git hash = %q, want 1c9c2f5", ver)
	}
	caps := &mpvenv.Capabilities{VersionLine: vl, Version: ver, OptionCount: 756}
	rep := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: true}, caps)
	if !rep.MpvFound || rep.MpvVersion != "1c9c2f5" {
		t.Fatalf("expected MpvFound=true and MpvVersion=1c9c2f5, got found=%v ver=%q", rep.MpvFound, rep.MpvVersion)
	}
	for _, f := range rep.Findings {
		if f.ID == "mpv-outdated" || f.ID == "mpv-not-found" {
			t.Fatalf("git-hash mpv 0.37 build must not emit %s: %+v", f.ID, f)
		}
	}

	// MpvFound is also true when caps has VersionLine/Options even if Version is empty, and false when absent.
	repLineOnly := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, &mpvenv.Capabilities{VersionLine: "custom-mpv"})
	if !repLineOnly.MpvFound || repLineOnly.MpvVersion != "" {
		t.Fatalf("expected MpvFound=true when caps.VersionLine is set, got found=%v ver=%q", repLineOnly.MpvFound, repLineOnly.MpvVersion)
	}
	repNone := mpvconf.RunDoctor(context.Background(), mpvenv.EnvInfo{ConfigDir: cfgDir, MpvFound: false}, nil)
	if repNone.MpvFound {
		t.Fatal("expected MpvFound=false when env.MpvFound=false and caps=nil")
	}
}
