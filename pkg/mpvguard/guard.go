package mpvguard

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
)

// PropertyClient abstracts the minimal mpv IPC property operations needed by PropertyGuard.
type PropertyClient interface {
	GetPropertyRaw(ctx context.Context, name string) (json.RawMessage, error)
	SetProperty(ctx context.Context, name string, val any) error
}

type savedProp struct {
	name     string
	raw      json.RawMessage
	decoded  any
	fallback any
}

// PropertyGuard records original mpv property values before temporary mutations
// and supports LIFO atomic rollback on cancel, mode switch, or shutdown.
// Mutating IPC operations are serialized via opMu (always acquired before mu) so
// concurrent callers cannot interleave capture/set/restore/rollback and snapshot
// already-mutated values, while read-only queries (IsModified/ModifiedProps) remain non-blocking.
type PropertyGuard struct {
	opMu  sync.Mutex
	mu    sync.Mutex
	order []string
	saved map[string]savedProp
}

func NewPropertyGuard() *PropertyGuard {
	return &PropertyGuard{
		saved: make(map[string]savedProp),
	}
}

func (g *PropertyGuard) deleteLocked(prop string) {
	if _, ok := g.saved[prop]; !ok {
		return
	}
	delete(g.saved, prop)
	for i, name := range g.order {
		if name == prop {
			g.order = append(g.order[:i], g.order[i+1:]...)
			break
		}
	}
}

// CaptureAndSet saves the current value of prop (only on first touch) and applies val.
// If fallback is non-nil and GetPropertyRaw fails, fallback is used on rollback.
func (g *PropertyGuard) CaptureAndSet(ctx context.Context, client PropertyClient, prop string, val any, fallback any) error {
	if client == nil {
		return fmt.Errorf("mpvguard: nil client")
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()

	g.mu.Lock()
	_, already := g.saved[prop]
	g.mu.Unlock()

	if !already {
		var sp savedProp
		sp.name = prop
		sp.fallback = fallback
		if raw, err := client.GetPropertyRaw(ctx, prop); err == nil && len(raw) > 0 && string(raw) != "null" {
			sp.raw = append(json.RawMessage(nil), raw...)
			var decoded any
			if json.Unmarshal(raw, &decoded) == nil {
				sp.decoded = decoded
			}
		}
		if err := client.SetProperty(ctx, prop, val); err != nil {
			return err
		}
		g.mu.Lock()
		if _, exists := g.saved[prop]; !exists {
			g.saved[prop] = sp
			g.order = append(g.order, prop)
		}
		g.mu.Unlock()
		return nil
	}
	return client.SetProperty(ctx, prop, val)
}

// CaptureChoiceAndSet captures a choice string property (handling mpv boolean yes/no representation)
// and sets val unless the current value already matches skipIfCurrent.
func (g *PropertyGuard) CaptureChoiceAndSet(ctx context.Context, client PropertyClient, prop, val, skipIfCurrent, fallback string) (bool, error) {
	if client == nil {
		return false, fmt.Errorf("mpvguard: nil client")
	}
	g.opMu.Lock()
	defer g.opMu.Unlock()

	g.mu.Lock()
	_, already := g.saved[prop]
	g.mu.Unlock()
	if already {
		if err := client.SetProperty(ctx, prop, val); err != nil {
			return false, err
		}
		return true, nil
	}

	cur := ""
	if raw, err := client.GetPropertyRaw(ctx, prop); err == nil {
		cur, _ = ParseChoiceString(raw)
	}
	if skipIfCurrent != "" && cur == skipIfCurrent {
		return false, nil
	}
	if err := client.SetProperty(ctx, prop, val); err != nil {
		return false, err
	}
	restoreVal := cur
	if restoreVal == "" {
		restoreVal = fallback
	}
	g.mu.Lock()
	if _, exists := g.saved[prop]; !exists {
		g.saved[prop] = savedProp{
			name:     prop,
			decoded:  restoreVal,
			fallback: fallback,
		}
		g.order = append(g.order, prop)
	}
	g.mu.Unlock()
	return true, nil
}

// IsModified reports whether prop is currently guarded.
func (g *PropertyGuard) IsModified(prop string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	_, ok := g.saved[prop]
	return ok
}

// ModifiedProps returns guarded property names in capture order.
func (g *PropertyGuard) ModifiedProps() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]string, len(g.order))
	copy(out, g.order)
	return out
}

// Restore restores a single guarded property and removes it from the guard ONLY after SetProperty succeeds.
func (g *PropertyGuard) Restore(ctx context.Context, client PropertyClient, prop string) error {
	g.opMu.Lock()
	defer g.opMu.Unlock()

	g.mu.Lock()
	sp, ok := g.saved[prop]
	g.mu.Unlock()
	if !ok || client == nil {
		return nil
	}
	target := sp.decoded
	if target == nil {
		target = sp.fallback
	}
	if target != nil {
		if err := client.SetProperty(ctx, prop, target); err != nil {
			return err
		}
	}
	g.mu.Lock()
	g.deleteLocked(prop)
	g.mu.Unlock()
	return nil
}

// Rollback restores all guarded properties in reverse (LIFO) order, retaining any property whose
// SetProperty call failed so a subsequent retry can complete rollback safely.
func (g *PropertyGuard) Rollback(ctx context.Context, client PropertyClient) error {
	g.opMu.Lock()
	defer g.opMu.Unlock()

	if client == nil {
		return nil
	}
	g.mu.Lock()
	items := make([]savedProp, 0, len(g.order))
	for i := len(g.order) - 1; i >= 0; i-- {
		if sp, ok := g.saved[g.order[i]]; ok {
			items = append(items, sp)
		}
	}
	g.mu.Unlock()

	var firstErr error
	var restored []string
	for _, sp := range items {
		target := sp.decoded
		if target == nil {
			target = sp.fallback
		}
		if target != nil {
			if err := client.SetProperty(ctx, sp.name, target); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}
		restored = append(restored, sp.name)
	}
	if len(restored) > 0 {
		g.mu.Lock()
		for _, name := range restored {
			g.deleteLocked(name)
		}
		g.mu.Unlock()
	}
	return firstErr
}

// Commit discards saved snapshots so applied values remain active.
func (g *PropertyGuard) Commit() {
	g.opMu.Lock()
	defer g.opMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.order = nil
	g.saved = make(map[string]savedProp)
}

// ParseChoiceString normalizes mpv choice properties that may come back as JSON bool or string.
func ParseChoiceString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && s != "" {
		return s, true
	}
	var b bool
	if json.Unmarshal(raw, &b) == nil {
		if b {
			return "yes", true
		}
		return "no", true
	}
	return "", false
}

// OverlayAllocator tracks reserved mpv osd-overlay IDs so modules never collide.
type OverlayAllocator struct {
	mu     sync.Mutex
	owners map[int]string
	nextID int
}

func NewOverlayAllocator(startID int) *OverlayAllocator {
	if startID <= 0 {
		startID = 100
	}
	return &OverlayAllocator{
		owners: make(map[int]string),
		nextID: startID,
	}
}

func (a *OverlayAllocator) Reserve(id int, owner string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if id <= 0 {
		return fmt.Errorf("mpvguard: invalid overlay id %d", id)
	}
	if prev, ok := a.owners[id]; ok && prev != owner {
		return fmt.Errorf("mpvguard: overlay id %d already reserved by %s", id, prev)
	}
	a.owners[id] = owner
	return nil
}

func (a *OverlayAllocator) Allocate(owner string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	for {
		id := a.nextID
		a.nextID++
		if _, exists := a.owners[id]; !exists {
			a.owners[id] = owner
			return id
		}
	}
}

func (a *OverlayAllocator) Release(id int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.owners, id)
}
