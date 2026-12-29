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

// cachedService is treated as strictly immutable once stored in RuntimeIndex.services
// so concurrent scans and ClientFor callers never race on its fields.
type cachedService struct {
	rec        InstanceRecord
	extensions []ExtensionDecl
	client     *http.Client
	lastProbe  time.Time
}

type indexRefreshCall struct {
	gen     uint64
	force   bool
	done    chan struct{}
	windows []WindowGroup
	err     error
}

// RuntimeIndex maintains an in-memory hot index of live mpv windows and L3 extensions with:
//   - Directory mtime tracking + short TTL (2s) so hot RPC paths (e.g. 80ms /tune slider ticks) hit O(1) memory
//     with ZERO disk directory scan and ZERO fan-out ping storms!
//   - Single-fetch caching of extensions[] from GET /ext/v1/health per (instanceId, startedAt);
//     subsequent background probes verify liveness without re-writing registration files.
//   - Per-instance Keep-Alive HTTP client pool with instant eviction on transport failure.
//   - Singleflight coalescing + monotonic scan-generation guard so slow earlier scans never overwrite fresher snapshots.
type RuntimeIndex struct {
	runtimeDir string
	ttl        time.Duration

	mu          sync.Mutex
	services    map[string]*cachedService // keyed by instanceId; entries are immutable
	windows     []WindowGroup
	lastScan    time.Time
	lastDirMod  time.Time
	hasSnapshot bool
	scanGen     uint64
	appliedGen  uint64
	invalGen    uint64
	inflight    *indexRefreshCall
}

// NewRuntimeIndex creates a hot in-memory runtime index for runtimeDir.
func NewRuntimeIndex(runtimeDir string) *RuntimeIndex {
	return &RuntimeIndex{
		runtimeDir: runtimeDir,
		ttl:        2 * time.Second,
		services:   make(map[string]*cachedService),
	}
}

func cloneWindowGroups(wins []WindowGroup) []WindowGroup {
	if len(wins) == 0 {
		return nil
	}
	out := make([]WindowGroup, len(wins))
	for i, w := range wins {
		if len(w.Extensions) > 0 {
			exts := make([]BoundExtension, len(w.Extensions))
			copy(exts, w.Extensions)
			w.Extensions = exts
		}
		out[i] = w
	}
	return out
}

// Close closes idle HTTP connections across all cached extension clients and invalidates in-flight scans.
func (idx *RuntimeIndex) Close() {
	idx.mu.Lock()
	idx.scanGen++
	idx.invalGen = idx.scanGen
	idx.inflight = nil
	var toClose []*http.Client
	for _, cs := range idx.services {
		if cs != nil && cs.client != nil {
			toClose = append(toClose, cs.client)
		}
	}
	idx.services = make(map[string]*cachedService)
	idx.windows = nil
	idx.hasSnapshot = false
	idx.mu.Unlock()

	for _, cl := range toClose {
		cl.CloseIdleConnections()
	}
}

// ClientFor returns a pooled Keep-Alive HTTP client for rec, reusing an existing pool when cached.
func (idx *RuntimeIndex) ClientFor(rec InstanceRecord) *http.Client {
	idx.mu.Lock()
	if cs, ok := idx.services[rec.InstanceID]; ok && cs != nil && cs.rec.StartedAt == rec.StartedAt && cs.rec.RPCAddr == rec.RPCAddr && cs.client != nil {
		cl := cs.client
		idx.mu.Unlock()
		return cl
	}
	cl := NewRPCClient(rec, 12*time.Second)
	var oldClient *http.Client
	if cs, ok := idx.services[rec.InstanceID]; ok && cs != nil {
		oldClient = cs.client
		// Replace map entry with a new immutable *cachedService (never mutate cs.client in place).
		cp := *cs
		cp.client = cl
		idx.services[rec.InstanceID] = &cp
	}
	idx.mu.Unlock()

	if oldClient != nil {
		oldClient.CloseIdleConnections()
	}
	return cl
}

// EvictInstance removes a failed instance immediately from memory so the next call re-probes cleanly.
func (idx *RuntimeIndex) EvictInstance(instanceID string) {
	idx.mu.Lock()
	idx.scanGen++
	idx.invalGen = idx.scanGen
	idx.inflight = nil
	var oldClient *http.Client
	if cs, ok := idx.services[instanceID]; ok && cs != nil {
		oldClient = cs.client
		delete(idx.services, instanceID)
	}
	idx.hasSnapshot = false
	idx.mu.Unlock()

	if oldClient != nil {
		oldClient.CloseIdleConnections()
	}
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
		out := cloneWindowGroups(idx.windows)
		idx.mu.Unlock()
		return out, nil
	}

	// Singleflight: coalesce concurrent scans unless a fresher invalidation happened or caller requires force=true.
	if idx.inflight != nil && idx.inflight.gen >= idx.invalGen && (!force || idx.inflight.force) {
		call := idx.inflight
		idx.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return cloneWindowGroups(call.windows), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	idx.scanGen++
	myGen := idx.scanGen
	// Snapshot immutable values by value so probing outside idx.mu never races any shared struct pointer.
	prev := make(map[string]cachedService, len(idx.services))
	for k, v := range idx.services {
		if v != nil {
			prev[k] = *v
		}
	}
	call := &indexRefreshCall{
		gen:   myGen,
		force: force,
		done:  make(chan struct{}),
	}
	idx.inflight = call
	idx.mu.Unlock()

	go idx.runScan(call, myGen, force, prev)

	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return cloneWindowGroups(call.windows), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (idx *RuntimeIndex) runScan(call *indexRefreshCall, myGen uint64, force bool, prev map[string]cachedService) {
	defer close(call.done)

	scanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	now := time.Now()
	dirMod := idx.dirModTime()
	dir := filepath.Join(idx.runtimeDir, "instances")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			var toClose []*http.Client
			idx.mu.Lock()
			if idx.inflight == call {
				idx.inflight = nil
			}
			if myGen >= idx.invalGen && myGen >= idx.appliedGen {
				for _, cs := range idx.services {
					if cs != nil && cs.client != nil {
						toClose = append(toClose, cs.client)
					}
				}
				idx.services = make(map[string]*cachedService)
				idx.windows = nil
				idx.lastScan = now
				idx.lastDirMod = dirMod
				idx.hasSnapshot = true
				idx.appliedGen = myGen
				call.windows = nil
			} else if idx.hasSnapshot {
				call.windows = cloneWindowGroups(idx.windows)
			}
			idx.mu.Unlock()
			for _, cl := range toClose {
				cl.CloseIdleConnections()
			}
			return
		}
		idx.mu.Lock()
		if idx.inflight == call {
			idx.inflight = nil
		}
		idx.mu.Unlock()
		call.err = err
		return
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
		if !isMatchingInstanceFilename(entry.Name(), rec.InstanceID) {
			continue
		}
		if isProcessConfirmedDead(rec) {
			Unregister(idx.runtimeDir, rec.InstanceID, rec.RPCNetwork, rec.RPCAddr)
			continue
		}
		candidates = append(candidates, rec)
	}

	type probeResult struct {
		entry      *liveEntry
		cached     *cachedService
		newClient  *http.Client
	}
	results := make([]probeResult, len(candidates))
	var wg sync.WaitGroup
	for i, rec := range candidates {
		wg.Add(1)
		go func(pos int, r InstanceRecord) {
			defer wg.Done()
			if scanCtx.Err() != nil {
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
			var newlyCreated *http.Client
			if sameInstance && existing.client != nil {
				client = existing.client
			} else {
				client = NewRPCClient(r, 12*time.Second)
				newlyCreated = client
			}

			// If we already fetched & cached extensions[] for this exact (instanceId, startedAt),
			// run lightweight HTTP 200 status-only liveness probe when due; otherwise fetch full /ext/v1/health once!
			if sameInstance && len(existing.extensions) > 0 {
				if !force && now.Sub(existing.lastProbe) < idx.ttl {
					cs := &cachedService{
						rec:        r,
						extensions: existing.extensions,
						client:     client,
						lastProbe:  existing.lastProbe,
					}
					results[pos] = probeResult{
						entry:     &liveEntry{rec: r, extensions: existing.extensions},
						cached:    cs,
						newClient: newlyCreated,
					}
					return
				}
				if lightLivenessOK(scanCtx, client, idx.runtimeDir, r) {
					cs := &cachedService{
						rec:        r,
						extensions: existing.extensions,
						client:     client,
						lastProbe:  now,
					}
					results[pos] = probeResult{
						entry:     &liveEntry{rec: r, extensions: existing.extensions},
						cached:    cs,
						newClient: newlyCreated,
					}
					return
				}
				if newlyCreated != nil {
					newlyCreated.CloseIdleConnections()
				}
				return
			}

			health, herr := ProbeHealth(scanCtx, client, idx.runtimeDir, r)
			if herr != nil {
				if newlyCreated != nil {
					newlyCreated.CloseIdleConnections()
				}
				return
			}
			cs := &cachedService{
				rec:        r,
				extensions: health.Extensions,
				client:     client,
				lastProbe:  now,
			}
			results[pos] = probeResult{
				entry:     &liveEntry{rec: r, extensions: health.Extensions},
				cached:    cs,
				newClient: newlyCreated,
			}
		}(i, rec)
	}
	wg.Wait()

	if err := scanCtx.Err(); err != nil {
		idx.mu.Lock()
		if idx.inflight == call {
			idx.inflight = nil
		}
		idx.mu.Unlock()
		for _, res := range results {
			if res.newClient != nil {
				res.newClient.CloseIdleConnections()
			}
		}
		call.err = err
		return
	}

	nextServices := make(map[string]*cachedService)
	var live []liveEntry
	var newlyCreatedClients []*http.Client
	for _, res := range results {
		if res.entry != nil {
			live = append(live, *res.entry)
		}
		if res.cached != nil {
			nextServices[res.cached.rec.InstanceID] = res.cached
		}
		if res.newClient != nil {
			newlyCreatedClients = append(newlyCreatedClients, res.newClient)
		}
	}
	wins := aggregateWindows(live)

	var toClose []*http.Client
	idx.mu.Lock()
	if idx.inflight == call {
		idx.inflight = nil
	}
	if myGen < idx.invalGen || myGen < idx.appliedGen {
		// Stale scan superseded by a newer scan or EvictInstance/Close: NEVER overwrite fresher snapshot.
		toClose = newlyCreatedClients
		if idx.hasSnapshot {
			call.windows = cloneWindowGroups(idx.windows)
		} else {
			call.windows = cloneWindowGroups(wins)
		}
	} else {
		for id, old := range idx.services {
			if old == nil || old.client == nil {
				continue
			}
			if cur, keep := nextServices[id]; !keep || cur.client != old.client {
				toClose = append(toClose, old.client)
			}
		}
		idx.services = nextServices
		idx.windows = wins
		idx.lastScan = now
		idx.lastDirMod = dirMod
		idx.hasSnapshot = true
		idx.appliedGen = myGen
		call.windows = cloneWindowGroups(wins)
	}
	idx.mu.Unlock()

	for _, cl := range toClose {
		cl.CloseIdleConnections()
	}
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
