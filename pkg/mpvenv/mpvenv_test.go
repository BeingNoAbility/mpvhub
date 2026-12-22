package mpvenv_test

import (
	"context"
	"os"
	"path/filepath"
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
