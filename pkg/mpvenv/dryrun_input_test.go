package mpvenv_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

func TestParseInputConfDryRunLogHandlesPairedErrorsWarningsAndPathRedaction(t *testing.T) {
	rawLog := strings.Join([]string{
		`[   0.002][v][input] Parsing input config file C:\Users\Alice\AppData\Local\Temp\mpvhub-inputdryrun-123\input.conf`,
		`[   0.003][e][input] Unknown key 'BAD_KEY_XYZ' at C:\Users\Alice\AppData\Local\Temp\mpvhub-inputdryrun-123\input.conf:2`,
		`[   0.003][e][input] Command 'bogus-cmd' not found.`,
		`[   0.003][e][input] Command was defined at C:\Users\Alice\AppData\Local\Temp\mpvhub-inputdryrun-123\input.conf:3.`,
		`[   0.003][e][input] Unterminated double quote: ...>"oops<.`,
		`[   0.003][e][input] Command show-text: error in argument 1.`,
		`[   0.003][e][input] Command was defined at /tmp/mpvhub-inputdryrun-123/input.conf:5.`,
		`[   0.003][w][input] Key name 'MOUSE_BTN0' is deprecated at /tmp/mpvhub-inputdryrun-123/input.conf:7`,
		`[   0.003][v][input] Input config file parsed`,
	}, "\n")

	res := mpvenv.ParseInputConfDryRunLog(rawLog, 0)
	if res.OK {
		t.Fatal("expected OK=false when [e][input] errors are present even on exit code 0")
	}
	if len(res.Issues) != 5 {
		t.Fatalf("expected 5 structured issues (paired 'Command was defined at' merged), got %d: %+v", len(res.Issues), res.Issues)
	}
	for _, iss := range res.Issues {
		if strings.Contains(strings.ToLower(iss.Message), "alice") || strings.Contains(iss.File, `\`) || strings.Contains(iss.File, "/") {
			t.Fatalf("temp directory or username leaked in DryRunIssue: %+v", iss)
		}
	}
	if res.Issues[0].Line != 2 || res.Issues[0].File != "input.conf" || res.Issues[0].Severity != "error" {
		t.Fatalf("unexpected issue[0]: %+v", res.Issues[0])
	}
	if res.Issues[1].Line != 3 || res.Issues[1].File != "input.conf" || !strings.Contains(res.Issues[1].Message, "bogus-cmd") {
		t.Fatalf("expected line 3 attached to bogus-cmd error, got %+v", res.Issues[1])
	}
	if res.Issues[2].Line != 5 || res.Issues[3].Line != 5 {
		t.Fatalf("expected line 5 attached to both quote errors, got [2]=%+v [3]=%+v", res.Issues[2], res.Issues[3])
	}
	if res.Issues[4].Severity != "warning" || res.Issues[4].Line != 7 {
		t.Fatalf("expected warning on line 7, got %+v", res.Issues[4])
	}

	// Non-zero exit without [e][input] still reports error.
	resFail := mpvenv.ParseInputConfDryRunLog("", 2)
	if resFail.OK || len(resFail.Issues) != 1 || resFail.Issues[0].Severity != "error" {
		t.Fatalf("expected error issue on non-zero exit with empty log, got %+v", resFail)
	}
}

func TestDryRunInputConfRealMPVCatchesErrorsAndDiffDowngradesPreExisting(t *testing.T) {
	bin, ok := mpvenv.DiscoverBinary("")
	if !ok {
		t.Skip("mpv binary not installed")
	}
	ctx := context.Background()

	// 1. Valid input.conf covering chords, {section}, ';', 'Ctrl+;', SHARP, quotes, ignore, and full ActionCatalog.
	var validLines []string
	validLines = append(validLines,
		`SPACE cycle pause #! Play/Pause`,
		`UP {discnav} discnav up`,
		`; show-text semi`,
		`Ctrl+; show-text ctrl-semi`,
		`g-T seek 5`,
		`a show-text "hello # world" # comment`,
		`m ignore`,
	)
	for _, act := range inputconf.ActionCatalog() {
		validLines = append(validLines, act.DefaultKey+" "+act.Command)
	}
	validConf := strings.Join(validLines, "\n") + "\n"

	resOK, err := mpvenv.DryRunInputConf(ctx, bin, validConf)
	if err != nil {
		t.Fatalf("DryRunInputConf valid error: %v", err)
	}
	if !resOK.OK || len(resOK.Issues) != 0 {
		t.Fatalf("expected valid input.conf + ActionCatalog to pass real mpv DryRunInputConf, got %+v", resOK)
	}
	if caps, cerr := mpvenv.Introspect(ctx, bin); cerr == nil {
		if _, hasLoadConsole := caps.Options["load-console"]; hasLoadConsole && strings.Contains(resOK.RawLog, "load-osd-console") {
			t.Fatalf("mpv with --load-console must not emit --load-osd-console deprecation warning:\n%s", resOK.RawLog)
		}
	}

	// 2. Invalid key, invalid command, and unfinished binding MUST fail even when mpv exits 0.
	badConf := strings.Join([]string{
		"SPACE cycle pause",
		"NOT_A_REAL_KEY_XYZ show-text hi",
		"k bogus-mpvhub-command-xyz 123",
		"unfinishedkey",
		"",
	}, "\n")
	resBad, err := mpvenv.DryRunInputConf(ctx, bin, badConf)
	if err != nil {
		t.Fatalf("DryRunInputConf bad error: %v", err)
	}
	if resBad.OK || len(resBad.Issues) < 3 {
		t.Fatalf("expected >= 3 errors caught by DryRunInputConf, got %+v", resBad)
	}
	foundL2, foundL3, foundL4 := false, false, false
	for _, iss := range resBad.Issues {
		if iss.Severity != "error" {
			continue
		}
		switch iss.Line {
		case 2:
			foundL2 = true
		case 3:
			foundL3 = true
		case 4:
			foundL4 = true
		}
	}
	if !foundL2 || !foundL3 || !foundL4 {
		t.Fatalf("expected errors at lines 2, 3, and 4, got issues=%+v", resBad.Issues)
	}

	// 3. DryRunInputConfDiff downgrades pre-existing errors (even across line-number shifts) to [pre-existing] warnings.
	curBroken := "SPACE cycle pause\nPREEXISTING_BOGUS_KEY show-text old\n"
	nextValidAdd := "PREEXISTING_BOGUS_KEY show-text old\nf cycle fullscreen\n"
	diffOK, err := mpvenv.DryRunInputConfDiff(ctx, bin, curBroken, nextValidAdd)
	if err != nil {
		t.Fatalf("DryRunInputConfDiff valid add error: %v", err)
	}
	if !diffOK.OK {
		t.Fatalf("expected pre-existing error to downgrade to warning, got %+v", diffOK)
	}
	if len(diffOK.Issues) == 0 || diffOK.Issues[0].Severity != "warning" || !strings.HasPrefix(diffOK.Issues[0].Message, "[pre-existing] ") {
		t.Fatalf("expected [pre-existing] warning issue, got %+v", diffOK.Issues)
	}

	// 4. DryRunInputConfDiff STILL blocks newly introduced errors (including a duplicate of a pre-existing bad key).
	nextNewErr := curBroken + "NEW_BOGUS_KEY show-text bad\n"
	diffBad, err := mpvenv.DryRunInputConfDiff(ctx, bin, curBroken, nextNewErr)
	if err != nil {
		t.Fatalf("DryRunInputConfDiff new err error: %v", err)
	}
	if diffBad.OK {
		t.Fatalf("expected newly introduced error to fail DryRunInputConfDiff, got %+v", diffBad)
	}
	nextDupErr := curBroken + "PREEXISTING_BOGUS_KEY show-text second\n"
	diffDup, err := mpvenv.DryRunInputConfDiff(ctx, bin, curBroken, nextDupErr)
	if err != nil {
		t.Fatalf("DryRunInputConfDiff dup err error: %v", err)
	}
	if diffDup.OK {
		t.Fatalf("expected duplicate newly introduced error to fail DryRunInputConfDiff, got %+v", diffDup)
	}
}

func TestDisableConsoleFlagAndDryRunConsoleFlagSelection(t *testing.T) {
	if got := mpvenv.DisableConsoleFlag(nil); got != "--load-osd-console=no" {
		t.Fatalf("nil caps DisableConsoleFlag = %q, want --load-osd-console=no", got)
	}
	caps037 := &mpvenv.Capabilities{Options: map[string]mpvenv.OptionSpec{
		"load-osd-console": {Name: "load-osd-console", Type: "flag"},
	}}
	if got := mpvenv.DisableConsoleFlag(caps037); got != "--load-osd-console=no" {
		t.Fatalf("0.37 caps DisableConsoleFlag = %q, want --load-osd-console=no", got)
	}
	caps042 := &mpvenv.Capabilities{Options: map[string]mpvenv.OptionSpec{
		"load-console":     {Name: "load-console", Type: "flag"},
		"load-osd-console": {Name: "load-osd-console", Type: "alias", Deprecated: true, AliasFor: "load-console"},
	}}
	if got := mpvenv.DisableConsoleFlag(caps042); got != "--load-console=no" {
		t.Fatalf("0.42 caps DisableConsoleFlag = %q, want --load-console=no", got)
	}
	capsRemoved := &mpvenv.Capabilities{Options: map[string]mpvenv.OptionSpec{
		"load-console": {Name: "load-console", Type: "removed", Deprecated: true},
	}}
	if got := mpvenv.DisableConsoleFlag(capsRemoved); got != "--load-osd-console=no" {
		t.Fatalf("removed load-console DisableConsoleFlag = %q, want --load-osd-console=no", got)
	}

	makeFakeMpv := func(name, ver, listOptLine string) (string, string) {
		tmp := t.TempDir()
		argsLog := filepath.Join(tmp, "args.log")
		winBody := strings.Join([]string{
			`if "%1"=="--version" (echo mpv ` + ver + ` Copyright & exit /b 0)`,
			`if "%1"=="--list-options" (echo  ` + listOptLine + ` & exit /b 0)`,
			`if "%1"=="--vo" (echo   gpu & exit /b 0)`,
			`if "%1"=="--hwdec" (echo   auto & exit /b 0)`,
			`echo %*>>"` + argsLog + `"`,
			`exit /b 0`,
		}, "\r\n")
		unixBody := strings.Join([]string{
			`case "$1" in`,
			`  --version) echo "mpv ` + ver + ` Copyright" ;;`,
			`  --list-options) echo " ` + listOptLine + `" ;;`,
			`  --vo=help) echo "  gpu" ;;`,
			`  --hwdec=help) echo "  auto" ;;`,
			`  *) echo "$@" >> "` + argsLog + `" ;;`,
			`esac`,
		}, "\n")
		return writeFakeScript(t, tmp, name, winBody, unixBody), argsLog
	}

	ctx := context.Background()
	bin037, log037 := makeFakeMpv("mpv-037", "0.37.0", "--load-osd-console Flag (default: yes)")
	if _, err := mpvenv.DryRunConfig(ctx, bin037, "", "vo=gpu\n", ""); err != nil {
		t.Fatalf("DryRunConfig 0.37 failed: %v", err)
	}
	if _, err := mpvenv.DryRunInputConf(ctx, bin037, "SPACE cycle pause\n"); err != nil {
		t.Fatalf("DryRunInputConf 0.37 failed: %v", err)
	}
	raw037, _ := os.ReadFile(log037)
	lines037 := strings.Split(strings.TrimSpace(string(raw037)), "\n")
	if len(lines037) != 2 {
		t.Fatalf("expected 2 dry-run calls on 0.37 fake mpv, got %d: %q", len(lines037), raw037)
	}
	for _, ln := range lines037 {
		if !strings.Contains(ln, "--load-osd-console=no") || strings.Contains(ln, "--load-console=no") {
			t.Fatalf("0.37 dry-run expected --load-osd-console=no (not --load-console=no), got %q", ln)
		}
	}

	bin042, log042 := makeFakeMpv("mpv-042", "v0.42.0", "--load-console Flag (default: yes)")
	if _, err := mpvenv.DryRunConfig(ctx, bin042, "", "vo=gpu\n", ""); err != nil {
		t.Fatalf("DryRunConfig 0.42 failed: %v", err)
	}
	if _, err := mpvenv.DryRunInputConf(ctx, bin042, "SPACE cycle pause\n"); err != nil {
		t.Fatalf("DryRunInputConf 0.42 failed: %v", err)
	}
	raw042, _ := os.ReadFile(log042)
	lines042 := strings.Split(strings.TrimSpace(string(raw042)), "\n")
	if len(lines042) != 2 {
		t.Fatalf("expected 2 dry-run calls on 0.42 fake mpv, got %d: %q", len(lines042), raw042)
	}
	for _, ln := range lines042 {
		if !strings.Contains(ln, "--load-console=no") || strings.Contains(ln, "--load-osd-console=no") {
			t.Fatalf("0.42 dry-run expected --load-console=no (not --load-osd-console=no), got %q", ln)
		}
	}
}
