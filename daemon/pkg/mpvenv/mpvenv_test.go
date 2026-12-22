package mpvenv_test

import (
	"context"
	"testing"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvenv"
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
	res, err := mpvenv.DryRunConfig(ctx, bin, validUser, validManaged)
	if err != nil {
		t.Fatalf("DryRunConfig error: %v", err)
	}
	if !res.OK {
		t.Fatalf("expected valid config DryRun OK, got issues=%+v raw=%q", res.Issues, res.RawLog)
	}

	// 2. Invalid option inside managed.mpv.conf MUST fail DryRun even when mpv 0.37 exits 0!
	badManaged := "not-a-real-mpvhub-option=123\ndeband=bogus-val\n"
	resBad, err := mpvenv.DryRunConfig(ctx, bin, validUser, badManaged)
	if err != nil {
		t.Fatalf("DryRunConfig bad error: %v", err)
	}
	if resBad.OK || len(resBad.Issues) == 0 {
		t.Fatalf("expected invalid options to be caught by DryRunConfig! got %+v", resBad)
	}
}
