package runtimehub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

type cachedService struct {
	rec        InstanceRecord
	extensions []ExtensionDecl
	client     *http.Client
	lastProbe  time.Time
}

// RuntimeIndex maintains an in-memory hot index of live mpv windows and L3 extensions with:
//   - Directory mtime tracking + short TTL (2s) so hot RPC paths (e.g. 80ms /tune slider ticks) hit O(1) memory
//     with ZERO disk directory scan and ZERO fan-out ping storms!
//   - Single-fetch caching of extensions[] from GET /ext/v1/health per (instanceId, startedAt);
//     subsequent background probes verify liveness without re-writing registration files.
//   - Per-instance Keep-Alive HTTP client pool with instant eviction on transport failure.
type RuntimeIndex struct {
	runtimeDir string
	ttl        time.Duration

	mu          sync.Mutex
	services    map[string]*cachedService // keyed by instanceId
	windows     []WindowGroup
	lastScan    time.Time
	lastDirMod  time.Time
	hasSnapshot bool
}

// NewRuntimeIndex creates a hot in-memory runtime index for runtimeDir.
func NewRuntimeIndex(runtimeDir string) *RuntimeIndex {
	return &RuntimeIndex{
		runtimeDir: runtimeDir,
		ttl:        2 * time.Second,
		services:   make(map[string]*cachedService),
	}
}

// Close closes idle HTTP connections across all cached extension clients.
func (idx *RuntimeIndex) Close() {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	for _, cs := range idx.services {
		if cs.client != nil {
			cs.client.CloseIdleConnections()
		}
	}
	idx.services = make(map[string]*cachedService)
	idx.windows = nil
	idx.hasSnapshot = false
}

// ClientFor returns a pooled Keep-Alive HTTP client for rec, reusing an existing pool when cached.
func (idx *RuntimeIndex) ClientFor(rec InstanceRecord) *http.Client {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if cs, ok := idx.services[rec.InstanceID]; ok && cs.rec.StartedAt == rec.StartedAt && cs.rec.RPCAddr == rec.RPCAddr && cs.client != nil {
		return cs.client
	}
	cl := NewRPCClient(rec, 12*time.Second)
	if cs, ok := idx.services[rec.InstanceID]; ok {
		if cs.client != nil {
			cs.client.CloseIdleConnections()
		}
		cs.client = cl
	}
	return cl
}

// EvictInstance removes a failed instance immediately from memory so the next call re-probes cleanly.
func (idx *RuntimeIndex) EvictInstance(instanceID string) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	if cs, ok := idx.services[instanceID]; ok {
		if cs.client != nil {
			cs.client.CloseIdleConnections()
		}
		delete(idx.services, instanceID)
	}
	idx.hasSnapshot = false
}

func (idx *RuntimeIndex) dirModTime() time.Time {
	st, err := os.Stat(filepath.Join(idx.runtimeDir, "instances"))
	if err != nil {
		return time.Time{}
	}
	return st.ModTime()
}

// ListWindows returns the cached WindowGroups if fresh (within TTL and instances dir mtime unchanged),
// otherwise performs a fast refresh reusing cached extensions[] and Keep-Alive clients.
func (idx *RuntimeIndex) ListWindows(ctx context.Context) ([]WindowGroup, error) {
	return idx.listWindows(ctx, false)
}

// Refresh forces an immediate scan and liveness check (used by background watcher or cache miss).
func (idx *RuntimeIndex) Refresh(ctx context.Context) ([]WindowGroup, error) {
	return idx.listWindows(ctx, true)
}

func (idx *RuntimeIndex) listWindows(ctx context.Context, force bool) ([]WindowGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	dirMod := idx.dirModTime()

	idx.mu.Lock()
	if !force && idx.hasSnapshot && now.Sub(idx.lastScan) < idx.ttl && dirMod.Equal(idx.lastDirMod) {
		out := append([]WindowGroup(nil), idx.windows...)
		idx.mu.Unlock()
		return out, nil
	}
	// Snapshot existing cache so we can probe outside the lock!
	prev := make(map[string]*cachedService, len(idx.services))
	for k, v := range idx.services {
		prev[k] = v
	}
	idx.mu.Unlock()

	dir := filepath.Join(idx.runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			idx.mu.Lock()
			for _, cs := range idx.services {
				if cs.client != nil {
					cs.client.CloseIdleConnections()
				}
			}
			idx.services = make(map[string]*cachedService)
			idx.windows = nil
			idx.lastScan = now
			idx.lastDirMod = dirMod
			idx.hasSnapshot = true
			idx.mu.Unlock()
			return nil, nil
		}
		return nil, err
	}

	var candidates []InstanceRecord
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, rerr := os.ReadFile(full)
		if rerr != nil {
			continue
		}
		var rec InstanceRecord
		if jerr := json.Unmarshal(raw, &rec); jerr != nil || rec.InstanceID == "" {
			_ = os.Remove(full)
			continue
		}
		if isProcessConfirmedDead(rec) {
			Unregister(idx.runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
			continue
		}
		candidates = append(candidates, rec)
	}

	type probeResult struct {
		entry  *liveEntry
		cached *cachedService
	}
	results := make([]probeResult, len(candidates))
	var wg sync.WaitGroup
	for i, rec := range candidates {
		wg.Add(1)
		go func(pos int, r InstanceRecord) {
			defer wg.Done()
			if ctx.Err() != nil {
				return
			}
			if r.Role == "mpv" {
				if r.MpvPID > 0 && strings.TrimSpace(r.MpvSocket) != "" && watchdog.IsParentAlive(r.MpvPID) && ProbeMpvSocket(r.MpvSocket) {
					results[pos] = probeResult{entry: &liveEntry{rec: r}}
				}
				return
			}
			if r.Role != "extension" || r.PID <= 0 || !watchdog.IsParentAlive(r.PID) {
				return
			}
			existing, hasExisting := prev[r.InstanceID]
			sameInstance := hasExisting && existing.rec.StartedAt == r.StartedAt && existing.rec.RPCAddr == r.RPCAddr && existing.rec.RPCNetwork == r.RPCNetwork && existing.rec.RPCSecret == r.RPCSecret

			var client *http.Client
			if sameInstance && existing.client != nil {
				client = existing.client
			} else {
				client = NewRPCClient(r, 12*time.Second)
			}

			// If we already fetched & cached extensions[] for this exact (instanceId, startedAt),
			// run lightweight HTTP 200 status-only liveness probe when due; otherwise fetch full /ext/v1/health once!
			if sameInstance && len(existing.extensions) > 0 {
				if !force && now.Sub(existing.lastProbe) < idx.ttl {
					results[pos] = probeResult{
						entry:  &liveEntry{rec: r, extensions: existing.extensions},
						cached: existing,
					}
					return
				}
				if lightLivenessOK(ctx, client, idx.runtimeDir, r) {
					cs := &cachedService{
						rec:        r,
						extensions: existing.extensions,
						client:     client,
						lastProbe:  now,
					}
					results[pos] = probeResult{
						entry:  &liveEntry{rec: r, extensions: existing.extensions},
						cached: cs,
					}
					return
				}
				return
			}

			health, herr := ProbeHealth(ctx, client, idx.runtimeDir, r)
			if herr != nil {
				client.CloseIdleConnections()
				return
			}
			cs := &cachedService{
				rec:        r,
				extensions: health.Extensions,
				client:     client,
				lastProbe:  now,
			}
			results[pos] = probeResult{
				entry:  &liveEntry{rec: r, extensions: health.Extensions},
				cached: cs,
			}
		}(i, rec)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	nextServices := make(map[string]*cachedService)
	var live []liveEntry
	for _, res := range results {
		if res.entry != nil {
			live = append(live, *res.entry)
		}
		if res.cached != nil {
			nextServices[res.cached.rec.InstanceID] = res.cached
		}
	}
	wins := aggregateWindows(live)

	idx.mu.Lock()
	for id, old := range idx.services {
		if cur, keep := nextServices[id]; !keep || cur.client != old.client {
			if old.client != nil {
				old.client.CloseIdleConnections()
			}
		}
	}
	idx.services = nextServices
	idx.windows = wins
	idx.lastScan = now
	idx.lastDirMod = dirMod
	idx.hasSnapshot = true
	out := append([]WindowGroup(nil), wins...)
	idx.mu.Unlock()
	return out, nil
}

func lightLivenessOK(ctx context.Context, client *http.Client, runtimeDir string, rec InstanceRecord) bool {
	if err := ValidateRPCTransport(runtimeDir, rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		return false
	}
	pctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, RPCBaseURL(rec)+"/ext/v1/health", nil)
	if err != nil {
		return false
	}
	if rec.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+rec.RPCSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	var body struct {
		OK         bool   `json:"ok"`
		InstanceID string `json:"instanceId"`
		StartedAt  int64  `json:"startedAt"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&body); err != nil {
		return false
	}
	if !body.OK || body.InstanceID != rec.InstanceID || body.StartedAt <= 0 {
		return false
	}
	if rec.StartedAt > 0 && body.StartedAt != rec.StartedAt {
		return false
	}
	return true
}

// FindWindow resolves windowID from the hot in-memory index (falling back to one Refresh on miss).
func (idx *RuntimeIndex) FindWindow(ctx context.Context, windowID string) (*WindowGroup, error) {
	if windowID == "" || strings.ContainsAny(windowID, `/\.`) {
		return nil, os.ErrNotExist
	}
	wins, err := idx.ListWindows(ctx)
	if err != nil {
		return nil, err
	}
	if wg, err := matchWindow(wins, windowID); err == nil {
		return wg, nil
	}
	wins, err = idx.Refresh(ctx)
	if err != nil {
		return nil, err
	}
	return matchWindow(wins, windowID)
}

// FindWindowExtension resolves (windowID, pluginID) in O(1) from the hot in-memory index (falling back to Refresh on miss).
func (idx *RuntimeIndex) FindWindowExtension(ctx context.Context, windowID, pluginID string) (*WindowGroup, *BoundExtension, error) {
	if windowID == "" || strings.ContainsAny(windowID, `/\.`) {
		return nil, nil, os.ErrNotExist
	}
	wins, err := idx.ListWindows(ctx)
	if err != nil {
		return nil, nil, err
	}
	if wg, err := matchWindow(wins, windowID); err == nil {
		for i := range wg.Extensions {
			if wg.Extensions[i].Decl.PluginID == pluginID {
				b := wg.Extensions[i]
				return wg, &b, nil
			}
		}
	}
	wins, err = idx.Refresh(ctx)
	if err != nil {
		return nil, nil, err
	}
	wg, err := matchWindow(wins, windowID)
	if err != nil {
		return nil, nil, err
	}
	for i := range wg.Extensions {
		if wg.Extensions[i].Decl.PluginID == pluginID {
			b := wg.Extensions[i]
			return wg, &b, nil
		}
	}
	return wg, nil, os.ErrNotExist
}
