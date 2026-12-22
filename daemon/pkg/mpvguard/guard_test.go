package mpvguard_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/mpvguard"
)

type fakePropClient struct {
	props map[string]any
	sets  []string
}

func (f *fakePropClient) GetPropertyRaw(_ context.Context, name string) (json.RawMessage, error) {
	v, ok := f.props[name]
	if !ok {
		return json.RawMessage("null"), nil
	}
	b, _ := json.Marshal(v)
	return b, nil
}

func (f *fakePropClient) SetProperty(_ context.Context, name string, val any) error {
	f.props[name] = val
	f.sets = append(f.sets, name)
	return nil
}

func TestPropertyGuardLIFORollbackAndChoiceSkip(t *testing.T) {
	ctx := context.Background()
	fc := &fakePropClient{props: map[string]any{
		"sub-ass-override": "force",
		"deband":           false,
		"brightness":       0.0,
	}}
	g := mpvguard.NewPropertyGuard()

	changed, err := g.CaptureChoiceAndSet(ctx, fc, "sub-ass-override", "no", "no", "yes")
	if err != nil || !changed || fc.props["sub-ass-override"] != "no" {
		t.Fatalf("CaptureChoiceAndSet failed: changed=%v err=%v val=%v", changed, err, fc.props["sub-ass-override"])
	}
	if err := g.CaptureAndSet(ctx, fc, "deband", true, false); err != nil {
		t.Fatal(err)
	}
	if err := g.CaptureAndSet(ctx, fc, "brightness", 10.0, 0.0); err != nil {
		t.Fatal(err)
	}

	if err := g.Rollback(ctx, fc); err != nil {
		t.Fatal(err)
	}
	if fc.props["sub-ass-override"] != "force" || fc.props["deband"] != false || fc.props["brightness"] != 0.0 {
		t.Fatalf("rollback mismatch: %+v", fc.props)
	}
	// Last 3 sets should be reverse capture order: brightness, deband, sub-ass-override
	n := len(fc.sets)
	if n < 3 || fc.sets[n-3] != "brightness" || fc.sets[n-2] != "deband" || fc.sets[n-1] != "sub-ass-override" {
		t.Fatalf("expected LIFO rollback order, got %v", fc.sets)
	}
}
