package mpvguard_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvguard"
)

type fakePropClient struct {
	mu          sync.Mutex
	props       map[string]any
	sets        []string
	failSetProp map[string]error
	getDelay    time.Duration
	setDelay    time.Duration
}

func (f *fakePropClient) GetPropertyRaw(_ context.Context, name string) (json.RawMessage, error) {
	if f.getDelay > 0 {
		time.Sleep(f.getDelay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.props[name]
	if !ok {
		return json.RawMessage("null"), nil
	}
	b, _ := json.Marshal(v)
	return b, nil
}

func (f *fakePropClient) SetProperty(_ context.Context, name string, val any) error {
	if f.setDelay > 0 {
		time.Sleep(f.setDelay)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failSetProp != nil {
		if err := f.failSetProp[name]; err != nil {
			return err
		}
	}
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

func TestPropertyGuardConcurrentCapturePreservesOriginalValue(t *testing.T) {
	ctx := context.Background()
	fc := &fakePropClient{
		props:    map[string]any{"brightness": 0.0},
		getDelay: 10 * time.Millisecond,
		setDelay: 10 * time.Millisecond,
	}
	g := mpvguard.NewPropertyGuard()

	var wg sync.WaitGroup
	for i := 1; i <= 6; i++ {
		wg.Add(1)
		go func(v float64) {
			defer wg.Done()
			_ = g.CaptureAndSet(ctx, fc, "brightness", v, -1.0)
		}(float64(i * 5))
	}
	wg.Wait()

	if err := g.Rollback(ctx, fc); err != nil {
		t.Fatalf("Rollback failed: %v", err)
	}
	if fc.props["brightness"] != 0.0 {
		t.Fatalf("concurrent CaptureAndSet lost original value! restored=%v want=0.0", fc.props["brightness"])
	}
}

func TestPropertyGuardRestoreAndRollbackRetainFailedPropsForRetry(t *testing.T) {
	ctx := context.Background()
	ipcErr := errors.New("transient ipc error")
	fc := &fakePropClient{
		props: map[string]any{
			"a": "orig-a",
			"b": "orig-b",
			"c": "orig-c",
		},
		failSetProp: make(map[string]error),
	}
	g := mpvguard.NewPropertyGuard()

	if err := g.CaptureAndSet(ctx, fc, "a", "new-a", nil); err != nil {
		t.Fatal(err)
	}
	if err := g.CaptureAndSet(ctx, fc, "b", "new-b", nil); err != nil {
		t.Fatal(err)
	}
	if err := g.CaptureAndSet(ctx, fc, "c", "new-c", nil); err != nil {
		t.Fatal(err)
	}

	// 1. Failing Restore("a") MUST NOT delete "a" from g.saved!
	fc.failSetProp["a"] = ipcErr
	if err := g.Restore(ctx, fc, "a"); !errors.Is(err, ipcErr) {
		t.Fatalf("expected Restore error, got %v", err)
	}
	if !g.IsModified("a") {
		t.Fatal("failed Restore deleted property from guard!")
	}
	delete(fc.failSetProp, "a")
	if err := g.Restore(ctx, fc, "a"); err != nil {
		t.Fatalf("retry Restore failed: %v", err)
	}
	if g.IsModified("a") || fc.props["a"] != "orig-a" {
		t.Fatalf("retry Restore did not restore/clear a: modified=%v val=%v", g.IsModified("a"), fc.props["a"])
	}

	// 2. Partial Rollback failure: "b" fails while "c" succeeds -> "c" cleared, "b" retained for retry!
	fc.failSetProp["b"] = ipcErr
	if err := g.Rollback(ctx, fc); !errors.Is(err, ipcErr) {
		t.Fatalf("expected Rollback error for b, got %v", err)
	}
	if g.IsModified("c") || fc.props["c"] != "orig-c" {
		t.Fatalf("c should have been restored and cleared: modified=%v val=%v", g.IsModified("c"), fc.props["c"])
	}
	if !g.IsModified("b") || fc.props["b"] != "new-b" {
		t.Fatalf("failed b MUST remain guarded for retry: modified=%v val=%v", g.IsModified("b"), fc.props["b"])
	}

	delete(fc.failSetProp, "b")
	if err := g.Rollback(ctx, fc); err != nil {
		t.Fatalf("retry Rollback failed: %v", err)
	}
	if len(g.ModifiedProps()) != 0 || fc.props["b"] != "orig-b" {
		t.Fatalf("retry Rollback did not finish cleanly: props=%v b=%v", g.ModifiedProps(), fc.props["b"])
	}
}

func TestPropertyGuardCaptureChoiceAndSetAccurateChangedAndErr(t *testing.T) {
	ctx := context.Background()
	ipcErr := errors.New("set failed")
	fc := &fakePropClient{
		props:       map[string]any{"sub-ass-override": "no"},
		failSetProp: make(map[string]error),
	}
	g := mpvguard.NewPropertyGuard()

	// skipIfCurrent match -> (false, nil), not guarded.
	changed, err := g.CaptureChoiceAndSet(ctx, fc, "sub-ass-override", "no", "no", "yes")
	if err != nil || changed || g.IsModified("sub-ass-override") {
		t.Fatalf("expected skipIfCurrent -> (false, nil), got changed=%v err=%v mod=%v", changed, err, g.IsModified("sub-ass-override"))
	}

	// Capture when different -> (true, nil)
	fc.props["sub-ass-override"] = "force"
	changed, err = g.CaptureChoiceAndSet(ctx, fc, "sub-ass-override", "no", "no", "yes")
	if err != nil || !changed || !g.IsModified("sub-ass-override") {
		t.Fatalf("expected first capture -> (true, nil), got changed=%v err=%v", changed, err)
	}

	// Subsequent call when ALREADY guarded and SetProperty fails MUST return (false, err)!
	fc.failSetProp["sub-ass-override"] = ipcErr
	changed, err = g.CaptureChoiceAndSet(ctx, fc, "sub-ass-override", "strip", "no", "yes")
	if !errors.Is(err, ipcErr) || changed {
		t.Fatalf("already-guarded SetProperty failure must return (false, err), got changed=%v err=%v", changed, err)
	}
}
