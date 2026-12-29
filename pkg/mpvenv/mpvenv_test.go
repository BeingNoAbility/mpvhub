package mpvenv_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestParseListOptionsHandlesModifiersAndCompoundChoices(t *testing.T) {
	sample := `Options:

 --ad-lavc-o                      Key/value list (default: )
    --ad-lavc-o-add
    --ad-lavc-o-append
    --ad-lavc-o-set
    --ad-lavc-o-remove
 --cache                          Choices: no auto yes (default: auto)
 --cache-dir                      alias [deprecated] for demuxer-cache-dir
 --deband                         Flag (default: no)
 --loop-file                      Choices: no inf yes (or an integer) (0 to 10000) (default: no)
 --vo                             Object settings list (default: )
`
	opts := mpvenv.ParseListOptions(sample)

	ad, ok := opts["ad-lavc-o"]
	if !ok || len(ad.Modifiers) != 4 || ad.Modifiers[0] != "ad-lavc-o-add" {
		t.Fatalf("expected 4 indented modifiers on ad-lavc-o, got %+v", ad)
	}
	cache, ok := opts["cache"]
	if !ok || cache.Type != "choices" || len(cache.Choices) != 3 || cache.Default != "auto" {
		t.Fatalf("unexpected cache spec: %+v", cache)
	}
	cd, ok := opts["cache-dir"]
	if !ok || !cd.Deprecated || cd.AliasFor != "demuxer-cache-dir" {
		t.Fatalf("unexpected deprecated alias spec: %+v", cd)
	}
	lf, ok := opts["loop-file"]
	if !ok || lf.Type != "choices" || len(lf.Choices) != 3 || lf.Choices[1] != "inf" || lf.Default != "no" {
		t.Fatalf("compound Choices parsing failed: %+v", lf)
	}
}

func TestParseListOptionsStripsBracketTagsAndPreservesBracketDefaults(t *testing.T) {
	sample := `Options:

 --sub-ass-vsfilter-aspect-compat removed [deprecated]
 --gamma-auto                     Flag (default: no) [deprecated]
 --ao-pcm-file                    String (default: ) [file]
 --config-dir                     String (default: ) [not in config files] [file]
 --vo-tct-buffering               Choices: pixel line frame (default: line) [deprecated]
 --term-osd-bar-chars             String (default: [-+-])
 --sub-border-size                alias for sub-outline-size
 --sub-outline-size               Float (default: 1.65)
`
	opts := mpvenv.ParseListOptions(sample)

	rem, ok := opts["sub-ass-vsfilter-aspect-compat"]
	if !ok || rem.Type != "removed" || !rem.Deprecated {
		t.Fatalf("expected removed [deprecated] -> Type=removed Deprecated=true, got %+v", rem)
	}
	ga, ok := opts["gamma-auto"]
	if !ok || ga.Type != "flag" || ga.Default != "no" || !ga.Deprecated {
		t.Fatalf("expected gamma-auto Flag (default: no) [deprecated], got %+v", ga)
	}
	pcm, ok := opts["ao-pcm-file"]
	if !ok || pcm.Type != "string" || pcm.Default != "" || pcm.Deprecated {
		t.Fatalf("expected ao-pcm-file String [file], got %+v", pcm)
	}
	cd, ok := opts["config-dir"]
	if !ok || cd.Type != "string" || cd.Default != "" {
		t.Fatalf("expected config-dir String [not in config files] [file], got %+v", cd)
	}
	tct, ok := opts["vo-tct-buffering"]
	if !ok || tct.Type != "choices" || len(tct.Choices) != 3 || tct.Default != "line" || !tct.Deprecated {
		t.Fatalf("expected vo-tct-buffering Choices with default line and Deprecated=true, got %+v", tct)
	}
	bar, ok := opts["term-osd-bar-chars"]
	if !ok || bar.Type != "string" || bar.Default != "[-+-]" {
		t.Fatalf("expected bracket default [-+-] preserved, got %+v", bar)
	}
	sbs, ok := opts["sub-border-size"]
	if !ok || sbs.Type != "alias" || sbs.AliasFor != "sub-outline-size" || sbs.Deprecated {
		t.Fatalf("expected sub-border-size alias for sub-outline-size, got %+v", sbs)
	}
}

func TestParseVersionOutputHandlesOptionalVPrefix(t *testing.T) {
	cases := []struct {
		name           string
		raw            string
		wantVersion    string
		wantLibplacebo string
		wantFFmpeg     string
	}{
		{
			name:           "classic_without_v",
			raw:            "mpv 0.38.0 Copyright © 2000-2024 mpv/MPlayer/mplayer2 projects\nlibplacebo version: v6.338.2\nFFmpeg version: 6.1.1\n",
			wantVersion:    "0.38.0",
			wantLibplacebo: "v6.338.2",
			wantFFmpeg:     "6.1.1",
		},
		{
			name:           "shinchiro_042_with_v_prefix",
			raw:            "mpv v0.42.0-3-g902818753 Copyright © 2000-2026 mpv/MPlayer/mplayer2 projects\r\nlibplacebo version: v7.360.0-11-g82e8e263\r\nFFmpeg version: N-124455-g3f894b8cc6\r\n",
			wantVersion:    "0.42.0-3-g902818753",
			wantLibplacebo: "v7.360.0-11-g82e8e263",
			wantFFmpeg:     "N-124455-g3f894b8cc6",
		},
		{
			name: "leading_flatpak_mesa_vulkan_warnings",
			raw: strings.Join([]string{
				"",
				"MESA-INTEL: warning: Haswell Vulkan support is incomplete",
				"(flatpak:1234): Gtk-WARNING **: 09:15:01.234: cannot open display",
				"mpv v0.42.0-3-g902818753 Copyright © 2000-2026 mpv/MPlayer/mplayer2 projects",
				"libplacebo version: v7.387.0",
				"FFmpeg version: N-124455-g3f894b8cc6",
			}, "\n"),
			wantVersion:    "0.42.0-3-g902818753",
			wantLibplacebo: "v7.387.0",
			wantFFmpeg:     "N-124455-g3f894b8cc6",
		},
		{
			name: "windows_037_git_hash_copyright",
			raw: strings.Join([]string{
				"mpv 1c9c2f5 Copyright © 2000-2023 mpv/MPlayer/mplayer2 projects",
				" built on Sun Nov 26 20:09:49 2023",
				"libplacebo version: v6.338.1",
				"FFmpeg version: N-112840-g8a1b2c3",
			}, "\r\n"),
			wantVersion:    "1c9c2f5",
			wantLibplacebo: "v6.338.1",
			wantFFmpeg:     "N-112840-g8a1b2c3",
		},
		{
			name: "leading_warning_then_git_hash_copyright",
			raw: strings.Join([]string{
				"MESA: warning: Vulkan ICD fallback",
				"mpv 1c9c2f5 Copyright © 2000-2023 mpv/MPlayer/mplayer2 projects",
			}, "\n"),
			wantVersion: "1c9c2f5",
		},
		{
			name:        "bare_git_hash_without_copyright",
			raw:         "mpv 1c9c2f5-dirty\n",
			wantVersion: "1c9c2f5-dirty",
		},
		{
			name:        "git_prefixed_token_without_copyright",
			raw:         "mpv git-2024-01-15-abcdef1\n",
			wantVersion: "git-2024-01-15-abcdef1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vl, ver, lp, ff := mpvenv.ParseVersionOutput(tc.raw)
			if vl == "" || ver != tc.wantVersion || lp != tc.wantLibplacebo || ff != tc.wantFFmpeg {
				t.Fatalf("ParseVersionOutput mismatch: line=%q ver=%q lp=%q ff=%q", vl, ver, lp, ff)
			}
			if !strings.HasPrefix(vl, "mpv ") {
				t.Fatalf("expected versionLine to be matched mpv version line, got %q", vl)
			}
		})
	}

	// Fallback when no semver or strict mpv git-hash line exists: versionLine uses first non-empty line, version stays empty.
	vl, ver, lp, ff := mpvenv.ParseVersionOutput("\n  custom-mpv-dev-build  \nlibplacebo version: v7.0.0\n")
	if vl != "custom-mpv-dev-build" || ver != "" || lp != "v7.0.0" || ff != "" {
		t.Fatalf("ParseVersionOutput fallback mismatch: line=%q ver=%q lp=%q ff=%q", vl, ver, lp, ff)
	}
	// Random stderr lines starting with "mpv" must never false-match as a version token.
	for _, bad := range []string{
		"mpv failed to initialize audio driver\n",
		"mpv: error while loading shared libraries\n",
		"mpv deadbeefsomething not a hash\n",
	} {
		if _, gotVer, _, _ := mpvenv.ParseVersionOutput(bad); gotVer != "" {
			t.Fatalf("random stderr line %q must not match version, got %q", bad, gotVer)
		}
	}
}

func TestDiscoverWindowsConfigDirFallbackAndShims(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows-specific Discover configDir fallback test")
	}
	tmp := t.TempDir()
	fakeAppData := filepath.Join(tmp, "AppData", "Roaming")
	wantStandard := filepath.Join(fakeAppData, "mpv")
	t.Setenv("MPV_HOME", "")
	t.Setenv("APPDATA", fakeAppData)

	mkFakeMpv := func(dir string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "mpv.exe")
		if err := os.WriteFile(p, []byte("MZ"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}

	// 1. Fresh Windows machine (Program Files install, neither portable_config nor %APPDATA%\mpv exists):
	//    MUST resolve to %APPDATA%\mpv with ConfigSource="standard", IsPortable=false.
	pfMpv := mkFakeMpv(filepath.Join(tmp, "Program Files", "MPV Player"))
	envPF := mpvenv.Discover("", pfMpv)
	if envPF.ConfigDir != wantStandard || envPF.ConfigSource != "standard" || envPF.IsPortable {
		t.Fatalf("fresh Windows Program Files fallback wrong: dir=%q src=%q portable=%v (want %q, standard, false)",
			envPF.ConfigDir, envPF.ConfigSource, envPF.IsPortable, wantStandard)
	}

	// 2. WinGet Links shim directory (even if a decoy portable_config folder exists there):
	//    MUST skip shim directory and select %APPDATA%\mpv.
	wingetDir := filepath.Join(tmp, "LocalAppData", "Microsoft", "WinGet", "Links")
	wingetMpv := mkFakeMpv(wingetDir)
	if err := os.MkdirAll(filepath.Join(wingetDir, "portable_config"), 0o755); err != nil {
		t.Fatal(err)
	}
	envWG := mpvenv.Discover("", wingetMpv)
	if envWG.ConfigDir != wantStandard || envWG.ConfigSource != "standard" || envWG.IsPortable {
		t.Fatalf("WinGet Links shim must be skipped for portable_config: dir=%q src=%q portable=%v",
			envWG.ConfigDir, envWG.ConfigSource, envWG.IsPortable)
	}
	if sug := mpvenv.SuggestPortableConfigDir(wingetMpv); sug != "" {
		t.Fatalf("SuggestPortableConfigDir must skip WinGet Links shim, got %q", sug)
	}

	// 3. Scoop Shims directory (mixed-case, even with a decoy portable_config folder):
	//    MUST skip shim directory and select %APPDATA%\mpv.
	scoopDir := filepath.Join(tmp, "Users", "me", "Scoop", "Shims")
	scoopMpv := mkFakeMpv(scoopDir)
	if err := os.MkdirAll(filepath.Join(scoopDir, "portable_config"), 0o755); err != nil {
		t.Fatal(err)
	}
	envScoop := mpvenv.Discover("", scoopMpv)
	if envScoop.ConfigDir != wantStandard || envScoop.ConfigSource != "standard" || envScoop.IsPortable {
		t.Fatalf("Scoop Shims must be skipped for portable_config: dir=%q src=%q portable=%v",
			envScoop.ConfigDir, envScoop.ConfigSource, envScoop.IsPortable)
	}
	if sug := mpvenv.SuggestPortableConfigDir(scoopMpv); sug != "" {
		t.Fatalf("SuggestPortableConfigDir must skip Scoop Shims, got %q", sug)
	}

	// 4. Genuine portable mpv installation where portable_config ALREADY exists on disk:
	//    MUST pick portable_config with ConfigSource="portable", IsPortable=true.
	portDir := filepath.Join(tmp, "PortableMpv")
	portMpv := mkFakeMpv(portDir)
	wantPortCfg := filepath.Join(portDir, "portable_config")
	if err := os.MkdirAll(wantPortCfg, 0o755); err != nil {
		t.Fatal(err)
	}
	envPort := mpvenv.Discover("", portMpv)
	if envPort.ConfigDir != wantPortCfg || envPort.ConfigSource != "portable" || !envPort.IsPortable {
		t.Fatalf("existing portable_config should be selected: dir=%q src=%q portable=%v",
			envPort.ConfigDir, envPort.ConfigSource, envPort.IsPortable)
	}
	if sug := mpvenv.SuggestPortableConfigDir(portMpv); sug != wantPortCfg {
		t.Fatalf("SuggestPortableConfigDir expected %q, got %q", wantPortCfg, sug)
	}
}

func TestDryRunConfigRealMPVCatchesInvalidOptionEvenOnExitZero(t *testing.T) {
	bin, ok := mpvenv.DiscoverBinary("")
	if !ok {
		t.Skip("mpv binary not installed in PATH")
	}
	ctx := context.Background()

	// 1. Valid anchored mpv.conf with trailing custom profile + [default] reset + managed include
	validUser := "[4k-hdr]\ndeband=no\n\n# >>> mpvhub-managed-begin (managed by mpvhub, do not edit inside) >>>\n[default]\ninclude=\"~~/.mpvhub/managed.mpv.conf\"\n# <<< mpvhub-managed-end <<<\n"
	validManaged := "deband=yes\nkeep-open=yes\n"
	res, err := mpvenv.DryRunConfig(ctx, bin, "", validUser, validManaged)
	if err != nil {
		t.Fatalf("DryRunConfig error: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected valid config DryRun OK, got issues=%+v raw=%q", res.Issues, res.RawLog)
	}

	// 2. Invalid option inside managed.mpv.conf MUST fail DryRun even when mpv 0.37 exits 0!
	badManaged := "not-a-real-mpvhub-option=123\ndeband=bogus-val\n"
	resBad, err := mpvenv.DryRunConfig(ctx, bin, "", validUser, badManaged)
	if err != nil {
		t.Fatalf("DryRunConfig bad error: %v", err)
	}
	if resBad.OK || len(resBad.Issues) == 0 {
		t.Fatalf("expected invalid options to be caught by DryRunConfig! got %+v", resBad)
	}

	// 3. Unparsable quote escape (e.g. title="a\"b c") MUST be caught by reLogError,
	// whereas native mpv %<len>%value fixed-length syntax MUST pass real mpv!
	badQuote, err := mpvenv.DryRunConfig(ctx, bin, "", validUser, "title=\"a\\\"b c\"\n")
	if err != nil {
		t.Fatalf("DryRunConfig badQuote error: %v", err)
	}
	if badQuote.OK {
		t.Fatalf("expected unparsable quote syntax to fail real mpv dry-run! log=%q", badQuote.RawLog)
	}
	goodFixedLen, err := mpvenv.DryRunConfig(ctx, bin, "", validUser, "title=%8%a\"b #tag\n")
	if err != nil {
		t.Fatalf("DryRunConfig goodFixedLen error: %v", err)
	}
	if !goodFixedLen.OK {
		t.Fatalf("expected mpv %%len%%value fixed-length quoting to pass real mpv! issues=%+v log=%q", goodFixedLen.Issues, goodFixedLen.RawLog)
	}

	// 4. Custom user subdirectory include="~~/myconf/extra.conf" MUST be mapped in StageIsolatedConfigDir
	cfgDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(cfgDir, "myconf"), 0o755)
	_ = os.WriteFile(filepath.Join(cfgDir, "myconf", "extra.conf"), []byte("keep-open=yes\n"), 0o644)
	subIncUser := "include=\"~~/myconf/extra.conf\"\n" + validUser
	resSub, err := mpvenv.DryRunConfig(ctx, bin, cfgDir, subIncUser, validManaged)
	if err != nil {
		t.Fatalf("DryRunConfig custom subdir error: %v", err)
	}
	if !resSub.OK {
		t.Fatalf("expected custom subdir include to pass DryRunConfig, got issues=%+v log=%q", resSub.Issues, resSub.RawLog)
	}

	// 5. DryRunConfigDiff ignores pre-existing user mpv.conf errors while still blocking newly introduced errors
	brokenUser := "preexisting-bogus-user-opt=1\n" + validUser
	resDiffOK, err := mpvenv.DryRunConfigDiff(ctx, bin, cfgDir, brokenUser, validManaged, brokenUser, "deband=no\n")
	if err != nil {
		t.Fatalf("DryRunConfigDiff error: %v", err)
	}
	if !resDiffOK.OK {
		t.Fatalf("expected DryRunConfigDiff to allow valid managed change despite pre-existing user error, got %+v", resDiffOK)
	}
	resDiffBad, err := mpvenv.DryRunConfigDiff(ctx, bin, cfgDir, brokenUser, validManaged, brokenUser, "newly-broken-managed-opt=1\n")
	if err != nil {
		t.Fatalf("DryRunConfigDiff bad error: %v", err)
	}
	if resDiffBad.OK {
		t.Fatalf("expected DryRunConfigDiff to block newly introduced error, got %+v", resDiffBad)
	}
}

func writeFakeScript(t *testing.T, dir, baseName, winBody, unixBody string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		p := filepath.Join(dir, baseName+".cmd")
		if err := os.WriteFile(p, []byte("@echo off\r\n"+winBody+"\r\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := filepath.Join(dir, baseName)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+unixBody+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscoverPython3AndCheckSystemDep(t *testing.T) {
	tmp := t.TempDir()
	stubDir := filepath.Join(tmp, "Microsoft", "WindowsApps")
	py2Dir := filepath.Join(tmp, "py2")
	realDir := filepath.Join(tmp, "real")
	customDir := filepath.Join(tmp, "custom")

	// WindowsApps Store stub (exits non-zero / prints Store message) + WindowsApps-only tool
	writeFakeScript(t, stubDir, "python", "echo Python was not found\r\nexit /b 9009", "echo 'Python was not found'; exit 1")
	writeFakeScript(t, stubDir, "python3", "echo Python was not found\r\nexit /b 9009", "echo 'Python was not found'; exit 1")
	writeFakeScript(t, stubDir, "storeonlytool", "exit /b 0", "exit 0")

	// Python 2.7 binary (must be rejected by --version probe)
	py2Bin := writeFakeScript(t, py2Dir, "python", "echo Python 2.7.18", "echo 'Python 2.7.18'")
	writeFakeScript(t, py2Dir, "python3", "echo Python 2.7.18", "echo 'Python 2.7.18'")

	// Genuine Python 3 binary + non-Python system tool
	realPyName := "python3"
	if runtime.GOOS == "windows" {
		realPyName = "python"
	}
	realPyBin := writeFakeScript(t, realDir, realPyName, "echo Python 3.12.9", "echo 'Python 3.12.9'")
	writeFakeScript(t, realDir, "demotool", "exit /b 0", "exit 0")

	// Custom override binary via MPVHUB_PYTHON_BIN
	customPyBin := writeFakeScript(t, customDir, "custompy", "echo Python 3.13.1", "echo 'Python 3.13.1'")

	sep := string(os.PathListSeparator)
	t.Setenv("MPVHUB_PYTHON_BIN", "")
	t.Setenv("PATH", strings.Join([]string{stubDir, py2Dir, realDir}, sep))

	// 1. Auto-discovery skips WindowsApps stub & Python 2, returning genuine Python 3.
	gotBin, gotPrefix, ok := mpvenv.DiscoverPython3()
	if !ok {
		t.Fatal("DiscoverPython3 failed to find genuine Python 3 after stub & py2")
	}
	if !strings.EqualFold(filepath.Clean(gotBin), filepath.Clean(realPyBin)) || len(gotPrefix) != 0 {
		t.Fatalf("DiscoverPython3 returned unexpected candidate: bin=%q prefix=%v want=%q", gotBin, gotPrefix, realPyBin)
	}
	if !mpvenv.CheckSystemDep("python3") || !mpvenv.CheckSystemDep("python") {
		t.Fatal("CheckSystemDep(python3/python) should succeed when DiscoverPython3 succeeds")
	}
	if !mpvenv.CheckSystemDep("demotool") {
		t.Fatal("CheckSystemDep(demotool) should succeed for real tool in PATH")
	}
	if mpvenv.CheckSystemDep("definitely_nonexistent_mpvhub_tool_xyz") {
		t.Fatal("CheckSystemDep should return false for missing tool")
	}
	if runtime.GOOS == "windows" && mpvenv.CheckSystemDep("storeonlytool") {
		t.Fatal("CheckSystemDep on Windows must skip Microsoft\\WindowsApps stubs")
	}

	// 2. MPVHUB_PYTHON_BIN override takes precedence when valid.
	t.Setenv("MPVHUB_PYTHON_BIN", customPyBin)
	gotCustom, gotCustomPrefix, ok := mpvenv.DiscoverPython3()
	if !ok || !strings.EqualFold(filepath.Clean(gotCustom), filepath.Clean(customPyBin)) || len(gotCustomPrefix) != 0 {
		t.Fatalf("MPVHUB_PYTHON_BIN override mismatch: bin=%q prefix=%v ok=%v want=%q", gotCustom, gotCustomPrefix, ok, customPyBin)
	}

	// 3. When only WindowsApps stub & Python 2 exist, DiscoverPython3 and CheckSystemDep return false.
	t.Setenv("MPVHUB_PYTHON_BIN", py2Bin)
	t.Setenv("PATH", strings.Join([]string{stubDir, py2Dir}, sep))
	if b, p, ok := mpvenv.DiscoverPython3(); ok {
		t.Fatalf("DiscoverPython3 must fail when only stubs/py2 exist, got bin=%q prefix=%v", b, p)
	}
	if mpvenv.CheckSystemDep("python3") || mpvenv.CheckSystemDep("python") {
		t.Fatal("CheckSystemDep(python3/python) must return false when no working Python 3 exists")
	}
}

func TestParseDryRunLogWindowsBackslashFileLineRef(t *testing.T) {
	raw := strings.Join([]string{
		`[   0.001][e][cplayer] Error parsing option bogus-opt (option not found)`,
		`[   0.002][e][cplayer] C:\Users\Alice\AppData\Roaming\mpv\mpv.conf:12: setting option bogus-opt='1' failed.`,
		`[   0.003][w][cplayer] Warning: option --old-opt in /home/alice/.config/mpv/sub.conf:7 is deprecated`,
	}, "\n")
	res := mpvenv.ParseDryRunLog(raw, 0)
	if res.OK {
		t.Fatal("expected DryRunResult.OK == false on parse errors")
	}
	foundWin, foundUnix := false, false
	for _, iss := range res.Issues {
		if strings.Contains(iss.File, `\`) || strings.Contains(iss.File, "/") || strings.Contains(strings.ToLower(iss.File), "alice") {
			t.Fatalf("DryRunIssue.File leaked directory/username: %+v", iss)
		}
		if iss.File == "mpv.conf" && iss.Line == 12 {
			foundWin = true
		}
		if iss.File == "sub.conf" && iss.Line == 7 {
			foundUnix = true
		}
	}
	if !foundWin || !foundUnix {
		t.Fatalf("expected clean basenames mpv.conf:12 and sub.conf:7, got issues=%+v", res.Issues)
	}
}

func TestIntrospectDoesNotCacheCanceledOrFailedProbes(t *testing.T) {
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "healthy.marker")

	winBody := strings.Join([]string{
		`if not exist "` + marker + `" exit /b 1`,
		`if "%1"=="--version" (echo mpv v0.42.0 Copyright & exit /b 0)`,
		`if "%1"=="--list-options" (echo  --deband Flag ^(default: no^) & exit /b 0)`,
		`if "%1"=="--vo" (echo   gpu-next & exit /b 0)`,
		`if "%1"=="--hwdec" (echo   auto-safe & exit /b 0)`,
		`exit /b 0`,
	}, "\r\n")
	unixBody := strings.Join([]string{
		`if [ ! -f "` + marker + `" ]; then exit 1; fi`,
		`case "$1" in`,
		`  --version) echo "mpv v0.42.0 Copyright" ;;`,
		`  --list-options) echo " --deband Flag (default: no)" ;;`,
		`  --vo=help) echo "  gpu-next" ;;`,
		`  --hwdec=help) echo "  auto-safe" ;;`,
		`esac`,
	}, "\n")
	fakeMpv := writeFakeScript(t, tmp, "mpv-fake", winBody, unixBody)

	// 1. Canceled context must fail and MUST NOT cache empty Capabilities.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := mpvenv.Introspect(canceledCtx, fakeMpv); err == nil {
		t.Fatal("expected Introspect with canceled context to return error")
	}

	// 2. All commands failing (marker absent) must fail and MUST NOT cache empty Capabilities.
	if _, err := mpvenv.Introspect(context.Background(), fakeMpv); err == nil {
		t.Fatal("expected Introspect when all commands fail to return error")
	}

	// 3. Once the exact same binary (unchanged mtime/size) becomes healthy, Introspect succeeds!
	if err := os.WriteFile(marker, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	caps, err := mpvenv.Introspect(context.Background(), fakeMpv)
	if err != nil {
		t.Fatalf("expected Introspect to succeed after earlier cancel/failure (must not be poisoned in cache): %v", err)
	}
	if caps.Version != "0.42.0" || caps.OptionCount != 1 || len(caps.VOs) != 1 || len(caps.Hwdecs) != 1 {
		t.Fatalf("unexpected introspected caps: %+v", caps)
	}
}

func TestStageIsolatedConfigDirWritablePermissionsAndCleanRemoval(t *testing.T) {
	realCfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(realCfg, "extra.conf"), []byte("keep-open=yes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realCfg, "custom.glsl"), []byte("//!HOOK MAIN\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(realCfg, "shaders"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realCfg, "shaders", "sample.glsl"), []byte("//!HOOK MAIN\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	parent := t.TempDir()
	dstDir := filepath.Join(parent, "staged-cfg")
	if err := mpvenv.StageIsolatedConfigDir(realCfg, dstDir, "vo=gpu\n", "deband=yes\n"); err != nil {
		t.Fatalf("StageIsolatedConfigDir failed: %v", err)
	}

	// Staged top-level .conf/.glsl and managed files MUST be owner-writable (0600, never read-only 0400)
	// so Windows & Unix cleanup via os.RemoveAll never fails with Access Denied.
	for _, rel := range []string{"extra.conf", "custom.glsl", "mpv.conf", filepath.Join(".mpvhub", "managed.mpv.conf")} {
		p := filepath.Join(dstDir, rel)
		st, err := os.Stat(p)
		if err != nil {
			t.Fatalf("expected staged file %s: %v", rel, err)
		}
		if st.Mode().Perm()&0o200 == 0 {
			t.Fatalf("staged file %s is read-only (%04o); expected owner-writable 0600", rel, st.Mode().Perm())
		}
		if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Fatalf("staged file %s mode=%04o, want 0600", rel, st.Mode().Perm())
		}
	}

	// If shaders/ was copied via fallback (not symlinked), verify copied files are also writable 0600.
	stagedShadersDir := filepath.Join(dstDir, "shaders")
	if lst, err := os.Lstat(stagedShadersDir); err == nil && lst.Mode()&os.ModeSymlink == 0 {
		st, serr := os.Stat(filepath.Join(stagedShadersDir, "sample.glsl"))
		if serr != nil {
			t.Fatalf("expected copied shaders/sample.glsl: %v", serr)
		}
		if st.Mode().Perm()&0o200 == 0 {
			t.Fatalf("copied shaders/sample.glsl is read-only (%04o); expected owner-writable 0600", st.Mode().Perm())
		}
		if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Fatalf("copied shaders/sample.glsl mode=%04o, want 0600", st.Mode().Perm())
		}
	}

	if err := os.RemoveAll(dstDir); err != nil {
		t.Fatalf("os.RemoveAll on staged isolated config dir failed: %v", err)
	}
	if _, err := os.Stat(dstDir); !os.IsNotExist(err) {
		t.Fatalf("expected staged dir %s to be completely removed, stat err=%v", dstDir, err)
	}
}
