package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

const (
	pluginID      = "mpvhub/bookmarks"
	displayNameEN = "Bookmarks & A-B Loop"
	displayNameZH = "时间书签与片段循环"
	configRel     = "script-opts/mpvhub_bookmarks.json"
	envSyncTok    = "MPVHUB_BOOKMARKS_SYNC_TOKEN"
)

type Config struct {
	LeadInSec    float64 `json:"leadInSec"`
	AutoResume   bool    `json:"autoResume"`
	SortOrder    string  `json:"sortOrder"` // time | recent
	SyncEndpoint string  `json:"syncEndpoint,omitempty"`
	SyncToken    string  `json:"syncToken,omitempty"` // write-only secret (0600)
}

func defaultConfig() Config {
	return Config{LeadInSec: 0.5, AutoResume: true, SortOrder: "time"}
}

func loadConfig(path string) Config {
	cfg := defaultConfig()
	if raw, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if env := strings.TrimSpace(os.Getenv(envSyncTok)); env != "" {
		cfg.SyncToken = env
	}
	if cfg.SortOrder != "recent" {
		cfg.SortOrder = "time"
	}
	cfg.LeadInSec = math.Max(-5, math.Min(5, cfg.LeadInSec))
	return cfg
}

func maskSecret(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 4 {
		return "••••"
	}
	return "••••" + string(r[len(r)-4:])
}

type Bookmark struct {
	ID        string  `json:"id"`
	TimeSec   float64 `json:"timeSec"`
	Label     string  `json:"label"`
	CreatedAt int64   `json:"createdAt"`
}

type ipcClient interface {
	Command(ctx context.Context, cmd any) (mpvipc.Response, error)
	GetPropertyFloat(ctx context.Context, name string) (float64, error)
	GetPropertyString(ctx context.Context, name string) (string, error)
	SetProperty(ctx context.Context, name string, val any) error
	ObserveProperty(ctx context.Context, id int64, name string) error
	Events() <-chan mpvipc.Event
	Done() <-chan struct{}
}

type App struct {
	mu           sync.Mutex
	ipc          ipcClient
	cfg          Config
	configPath   string
	storePath    string
	currentFile  string
	currentTitle string
	timePos      float64
	abState      string // off | a-set | active
	abA          float64
	abB          float64
	hasABA       bool
	hasABB       bool
	locale       string // synced from mpv user-data/mpvhub-locale
	byFile       map[string][]Bookmark
	revision     int64
	lastSeq      int64
}

func newApp(ipc ipcClient, cfgPath, cacheDir string, readOnlyCache bool) *App {
	if cacheDir == "" {
		base, _ := os.UserCacheDir()
		if base == "" {
			base = os.TempDir()
		}
		cacheDir = filepath.Join(base, "mpvhub-bookmarks")
	}
	if !readOnlyCache {
		_ = os.MkdirAll(cacheDir, 0o700)
	}
	sp := filepath.Join(cacheDir, "bookmarks.json")
	byFile := map[string][]Bookmark{}
	if raw, err := os.ReadFile(sp); err == nil {
		_ = json.Unmarshal(raw, &byFile)
	}
	return &App{
		ipc:        ipc,
		cfg:        loadConfig(cfgPath),
		configPath: cfgPath,
		storePath:  sp,
		abState:    "off",
		byFile:     byFile,
		revision:   1,
	}
}

func (a *App) savedBookmarkSummary() (total int, files int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, list := range a.byFile {
		if len(list) > 0 {
			files++
			total += len(list)
		}
	}
	return total, files
}

func isZhLang(loc string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(loc)), "zh")
}

func isZhLocale(r *http.Request) bool {
	return isZhLang(r.Header.Get("X-Mpvhub-Locale"))
}

func (a *App) isZhOSD() bool {
	a.mu.Lock()
	loc := strings.TrimSpace(a.locale)
	a.mu.Unlock()
	if loc != "" {
		return isZhLang(loc)
	}
	for _, k := range []string{"MPVHUB_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return isZhLang(v)
		}
	}
	return false
}

func (a *App) effectiveOSDZh(fallbackZh bool) bool {
	a.mu.Lock()
	loc := strings.TrimSpace(a.locale)
	a.mu.Unlock()
	if loc != "" {
		return isZhLang(loc)
	}
	return fallbackZh
}

func (a *App) persistLocked() {
	raw, err := json.MarshalIndent(a.byFile, "", "  ")
	if err != nil {
		return
	}
	tmp := a.storePath + "." + runtimehub.NewID(4) + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		if err := runtimehub.AtomicReplaceFile(tmp, a.storePath); err != nil {
			_ = os.Remove(tmp)
		}
	}
}

func (a *App) refreshABState(ctx context.Context) string {
	if a.ipc == nil {
		a.mu.Lock()
		st := a.abState
		a.mu.Unlock()
		return st
	}
	abA, errA := a.ipc.GetPropertyFloat(ctx, "ab-loop-a")
	abB, errB := a.ipc.GetPropertyFloat(ctx, "ab-loop-b")
	validA := errA == nil && !math.IsNaN(abA) && !math.IsInf(abA, 0)
	validB := errB == nil && !math.IsNaN(abB) && !math.IsInf(abB, 0)
	st := "off"
	if validA && validB {
		st = "active"
	} else if validA {
		st = "a-set"
	}
	a.mu.Lock()
	a.abState = st
	a.hasABA = validA
	a.hasABB = validB
	if validA {
		a.abA = abA
	} else {
		a.abA = 0
	}
	if validB {
		a.abB = abB
	} else {
		a.abB = 0
	}
	a.mu.Unlock()
	return st
}

func (a *App) formatABStatusLabelLocked(zh bool) string {
	switch a.abState {
	case "a-set":
		if a.hasABA {
			stampA := formatStamp(a.abA)
			if zh {
				return "已设 A " + stampA
			}
			return "A " + stampA
		}
		if zh {
			return "已设 A 点"
		}
		return "A Set"
	case "active":
		if a.hasABA && a.hasABB {
			stampA := formatStamp(a.abA)
			stampB := formatStamp(a.abB)
			if zh {
				return "循环 " + stampA + " → " + stampB
			}
			return stampA + " → " + stampB
		}
		if zh {
			return "循环中"
		}
		return "Active"
	default:
		if zh {
			return "已关闭"
		}
		return "Off"
	}
}

func formatStamp(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	totalTenths := int64(math.Round(sec * 10))
	m := totalTenths / 600
	remTenths := totalTenths % 600
	return fmt.Sprintf("%02d:%02d.%d", m, remTenths/10, remTenths%10)
}

func (a *App) addCurrentBookmark(ctx context.Context, zh bool) (Bookmark, string) {
	var pos float64
	var path, title string
	if a.ipc != nil {
		var err error
		pos, err = a.ipc.GetPropertyFloat(ctx, "time-pos")
		if err != nil {
			a.mu.Lock()
			pos = a.timePos
			a.mu.Unlock()
		}
		path, _ = a.ipc.GetPropertyString(ctx, "path")
		title, _ = a.ipc.GetPropertyString(ctx, "media-title")
	} else {
		a.mu.Lock()
		pos = a.timePos
		a.mu.Unlock()
	}

	stamp := formatStamp(pos)
	label := fmt.Sprintf("Bookmark @ %s", stamp)
	if zh {
		label = fmt.Sprintf("书签 @ %s", stamp)
	}

	a.mu.Lock()
	if path != "" {
		a.currentFile = path
	}
	if title != "" {
		a.currentTitle = title
	}
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	bm := Bookmark{
		ID:        runtimehub.NewID(4),
		TimeSec:   math.Round(pos*10) / 10,
		Label:     label,
		CreatedAt: time.Now().UnixMilli(),
	}
	a.byFile[key] = append(a.byFile[key], bm)
	a.persistLocked()
	a.revision++
	a.mu.Unlock()

	bmStamp := formatStamp(bm.TimeSec)
	msg := fmt.Sprintf("Added bookmark %s", bmStamp)
	if zh {
		msg = fmt.Sprintf("已添加书签 %s", bmStamp)
	}
	if a.ipc != nil {
		osdMsg := msg
		if a.effectiveOSDZh(zh) != zh {
			if a.effectiveOSDZh(zh) {
				osdMsg = fmt.Sprintf("已添加书签 %s", bmStamp)
			} else {
				osdMsg = fmt.Sprintf("Added bookmark %s", bmStamp)
			}
		}
		_, _ = a.ipc.Command(ctx, []any{"show-text", osdMsg, 1800})
	}
	return bm, msg
}

func (a *App) jumpBookmark(ctx context.Context, id string, zh bool) (string, error) {
	a.mu.Lock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	var found *Bookmark
	for i := range a.byFile[key] {
		if a.byFile[key][i].ID == id {
			c := a.byFile[key][i]
			found = &c
			break
		}
	}
	leadIn := a.cfg.LeadInSec
	autoResume := a.cfg.AutoResume
	a.mu.Unlock()
	if found == nil {
		if zh {
			return "", fmt.Errorf("未找到书签 %q", id)
		}
		return "", fmt.Errorf("bookmark %q not found", id)
	}
	target := math.Max(0, found.TimeSec-leadIn)
	if a.ipc != nil {
		if _, err := a.ipc.Command(ctx, []any{"seek", target, "absolute"}); err != nil {
			return "", err
		}
		if autoResume {
			_ = a.ipc.SetProperty(ctx, "pause", false)
		}
	}
	stamp := formatStamp(found.TimeSec)
	msg := fmt.Sprintf("Jumped to %s (lead-in %.1fs)", stamp, leadIn)
	if zh {
		msg = fmt.Sprintf("已跳转至 %s（回退偏移 %.1fs）", stamp, leadIn)
	}
	if a.ipc != nil {
		osdMsg := msg
		if a.effectiveOSDZh(zh) != zh {
			if a.effectiveOSDZh(zh) {
				osdMsg = fmt.Sprintf("已跳转至 %s（回退偏移 %.1fs）", stamp, leadIn)
			} else {
				osdMsg = fmt.Sprintf("Jumped to %s (lead-in %.1fs)", stamp, leadIn)
			}
		}
		_, _ = a.ipc.Command(ctx, []any{"show-text", osdMsg, 1800})
	}
	return msg, nil
}

func selectPrevBookmark(list []Bookmark, pos, leadIn float64) (Bookmark, bool) {
	if len(list) == 0 {
		return Bookmark{}, false
	}
	sorted := append([]Bookmark(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TimeSec < sorted[j].TimeSec })
	// When leadIn < 0, jumping to bookmark B lands at B.TimeSec - leadIn (> B.TimeSec).
	// Expanding the backward threshold by -leadIn guarantees pressing Alt+Shift+b
	// steps cleanly to the previous bookmark instead of re-selecting B in an infinite loop.
	threshold := math.Max(0.5, -leadIn+0.5)
	chosen := sorted[len(sorted)-1]
	for i := len(sorted) - 1; i >= 0; i-- {
		if sorted[i].TimeSec < pos-threshold {
			chosen = sorted[i]
			break
		}
	}
	return chosen, true
}

func (a *App) jumpPrevBookmark(ctx context.Context) (string, error) {
	var pos float64
	if a.ipc != nil {
		var err error
		pos, err = a.ipc.GetPropertyFloat(ctx, "time-pos")
		if err != nil {
			a.mu.Lock()
			pos = a.timePos
			a.mu.Unlock()
		}
	} else {
		a.mu.Lock()
		pos = a.timePos
		a.mu.Unlock()
	}
	a.mu.Lock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	list := append([]Bookmark(nil), a.byFile[key]...)
	leadIn := a.cfg.LeadInSec
	a.mu.Unlock()
	zh := a.isZhOSD()
	chosen, ok := selectPrevBookmark(list, pos, leadIn)
	if !ok {
		msg := "No bookmarks for current video"
		if zh {
			msg = "当前视频暂无书签"
		}
		if a.ipc != nil {
			_, _ = a.ipc.Command(ctx, []any{"show-text", msg, 1800})
		}
		return "", fmt.Errorf("no bookmarks for current file")
	}
	return a.jumpBookmark(ctx, chosen.ID, zh)
}

func (a *App) deleteBookmark(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	list := a.byFile[key]
	out := make([]Bookmark, 0, len(list))
	removed := false
	for _, bm := range list {
		if bm.ID == id {
			removed = true
			continue
		}
		out = append(out, bm)
	}
	if !removed {
		return false
	}
	a.byFile[key] = out
	a.persistLocked()
	a.revision++
	return true
}

func (a *App) listNodes(zh bool) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	list := append([]Bookmark(nil), a.byFile[key]...)
	if a.cfg.SortOrder == "recent" {
		sort.SliceStable(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	} else {
		sort.SliceStable(list, func(i, j int) bool { return list[i].TimeSec < list[j].TimeSec })
	}
	delLabel := "Delete"
	if zh {
		delLabel = "删除"
	}
	nodes := make([]map[string]any, 0, len(list))
	for _, bm := range list {
		confirm := fmt.Sprintf("Delete %q?", bm.Label)
		if zh {
			confirm = fmt.Sprintf("确认删除「%s」？", bm.Label)
		}
		nodes = append(nodes, map[string]any{
			"id":         bm.ID,
			"title":      bm.Label,
			"subtitle":   a.currentTitle,
			"badge":      formatStamp(bm.TimeSec),
			"expandable": false,
			"actions": []map[string]any{{
				"actionId":    "delete_bookmark",
				"label":       delLabel,
				"variant":     "danger",
				"confirmText": confirm,
			}},
		})
	}
	return nodes
}

func (a *App) extStateEnvelope() (int64, map[string]any) {
	return a.extStateEnvelopeForLocale(false)
}

func (a *App) extStateEnvelopeForLocale(zh bool) (int64, map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	return a.revision, map[string]any{
		"bookmarkCount": len(a.byFile[key]),
		"abStatus":      a.abState,
		"abStatusLabel": a.formatABStatusLabelLocked(zh),
		"leadInSec":     a.cfg.LeadInSec,
		"autoResume":    a.cfg.AutoResume,
		"sortOrder":     a.cfg.SortOrder,
	}
}

func (a *App) secretState() map[string]any {
	a.mu.Lock()
	tok := a.cfg.SyncToken
	a.mu.Unlock()
	if env := strings.TrimSpace(os.Getenv(envSyncTok)); env != "" {
		return map[string]any{"syncToken": map[string]any{"configured": true, "source": "env", "maskedHint": maskSecret(env)}}
	}
	if strings.TrimSpace(tok) != "" {
		return map[string]any{"syncToken": map[string]any{"configured": true, "source": "file", "maskedHint": maskSecret(tok)}}
	}
	return map[string]any{"syncToken": map[string]any{"configured": false}}
}

func (a *App) runIPCWatcher(ctx context.Context) {
	_ = a.ipc.ObserveProperty(ctx, 1, "path")
	_ = a.ipc.ObserveProperty(ctx, 2, "media-title")
	_ = a.ipc.ObserveProperty(ctx, 3, "time-pos")
	_ = a.ipc.ObserveProperty(ctx, 4, "user-data/mpvhub-bookmarks-cmd")
	_ = a.ipc.ObserveProperty(ctx, 5, "user-data/mpvhub-locale")
	if p, err := a.ipc.GetPropertyString(ctx, "path"); err == nil && p != "" {
		a.mu.Lock()
		a.currentFile = p
		a.mu.Unlock()
	}
	if t, err := a.ipc.GetPropertyString(ctx, "media-title"); err == nil && t != "" {
		a.mu.Lock()
		a.currentTitle = t
		a.mu.Unlock()
	}
	if loc, err := a.ipc.GetPropertyString(ctx, "user-data/mpvhub-locale"); err == nil && loc != "" {
		a.mu.Lock()
		a.locale = loc
		a.mu.Unlock()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.ipc.Done():
			return
		case ev, ok := <-a.ipc.Events():
			if !ok {
				return
			}
			if ev.Event != "property-change" {
				continue
			}
			switch ev.Name {
			case "path":
				var s string
				if json.Unmarshal(ev.Data, &s) == nil && s != "" {
					a.mu.Lock()
					if a.currentFile != s {
						a.currentFile = s
						a.revision++
					}
					a.mu.Unlock()
				}
			case "media-title":
				var s string
				if json.Unmarshal(ev.Data, &s) == nil {
					a.mu.Lock()
					a.currentTitle = s
					a.mu.Unlock()
				}
			case "time-pos":
				var f float64
				if json.Unmarshal(ev.Data, &f) == nil {
					a.mu.Lock()
					a.timePos = f
					a.mu.Unlock()
				}
			case "user-data/mpvhub-locale":
				var s string
				if json.Unmarshal(ev.Data, &s) == nil {
					a.mu.Lock()
					a.locale = s
					a.mu.Unlock()
				}
			case "user-data/mpvhub-bookmarks-cmd":
				var raw string
				if json.Unmarshal(ev.Data, &raw) == nil && raw != "" {
					var cmd struct {
						Cmd string `json:"cmd"`
					}
					if json.Unmarshal([]byte(raw), &cmd) == nil {
						switch cmd.Cmd {
						case "add":
							_, _ = a.addCurrentBookmark(ctx, a.isZhOSD())
						case "jump_prev":
							_, _ = a.jumpPrevBookmark(ctx)
						}
					}
				}
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

type readyFilePayload struct {
	RPCNetwork string `json:"rpcNetwork"`
	RPCAddr    string `json:"rpcAddr"`
	StartedAt  int64  `json:"startedAt"`
}

func writeReadyFileAtomic(readyPath string, payload readyFilePayload) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	tmp := readyPath + "." + runtimehub.NewID(4) + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	if err := runtimehub.AtomicReplaceFile(tmp, readyPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func buildHTTPHandler(app *App, instID string, startedAt int64, rpcSecret string, adminOnly bool) http.Handler {
	authMethod := func(method string, next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if rpcSecret == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+rpcSecret)) != 1 {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "unauthorized", "error": "unauthorized"})
				return
			}
			if r.Method != method {
				writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"code": "method_not_allowed", "error": "method_not_allowed"})
				return
			}
			if method == http.MethodPost {
				r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			}
			next(w, r)
		}
	}

	extDecl := runtimehub.ExtensionDecl{
		ProtocolVersion: runtimehub.ProtocolVersionV1,
		PluginID:        pluginID,
		DisplayName:     displayNameEN,
		DisplayNameL10n: map[string]string{
			"en":    displayNameEN,
			"zh-CN": displayNameZH,
		},
		ConfigFile: configRel,
		ConfigMode: "0600",
		Capabilities: runtimehub.ExtensionCapabilities{
			AdminSchema:       true,
			AdminTune:         !adminOnly,
			AdminSave:         true,
			AdminAction:       true,
			CompanionManifest: !adminOnly,
			CompanionState:    !adminOnly,
			CompanionTune:     !adminOnly,
			CompanionAction:   !adminOnly,
		},
	}
	if !adminOnly {
		extDecl.AllowedCompanionRoutes = []string{
			"GET /ext/v1/companion/browse",
			"POST /ext/v1/companion/select",
		}
	}

	applyTune := func(w http.ResponseWriter, r *http.Request) {
		if adminOnly {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"code":  "offline_tune_unsupported",
				"error": "live tuning is disabled in offline admin-only mode",
			})
			return
		}
		var patch struct {
			ClientSeq  int64    `json:"clientSeq"`
			LeadInSec  *float64 `json:"leadInSec"`
			AutoResume *bool    `json:"autoResume"`
			SortOrder  *string  `json:"sortOrder"`
		}
		if json.NewDecoder(r.Body).Decode(&patch) != nil {
			writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
			return
		}
		app.mu.Lock()
		if patch.ClientSeq > 0 && patch.ClientSeq <= app.lastSeq {
			last := app.lastSeq
			app.mu.Unlock()
			rev, st := app.extStateEnvelopeForLocale(isZhLocale(r))
			writeJSON(w, 200, map[string]any{"ok": true, "stale": true, "clientSeq": last, "revision": rev, "state": st})
			return
		}
		if patch.ClientSeq > app.lastSeq {
			app.lastSeq = patch.ClientSeq
		}
		if patch.LeadInSec != nil {
			app.cfg.LeadInSec = math.Max(-5, math.Min(5, *patch.LeadInSec))
		}
		if patch.AutoResume != nil {
			app.cfg.AutoResume = *patch.AutoResume
		}
		if patch.SortOrder != nil && (*patch.SortOrder == "time" || *patch.SortOrder == "recent") {
			app.cfg.SortOrder = *patch.SortOrder
		}
		app.revision++
		last := app.lastSeq
		app.mu.Unlock()
		rev, st := app.extStateEnvelopeForLocale(isZhLocale(r))
		writeJSON(w, 200, map[string]any{"ok": true, "stale": false, "clientSeq": last, "revision": rev, "state": st})
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/ext/v1/health", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, runtimehub.HealthResponse{
			OK:              true,
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			InstanceID:      instID,
			StartedAt:       startedAt,
			Extensions:      []runtimehub.ExtensionDecl{extDecl},
		})
	}))
	mux.HandleFunc("/ext/v1/admin/schema", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		zh := isZhLocale(r)
		pick := func(z, e string) string {
			if zh {
				return z
			}
			return e
		}
		if !adminOnly && app.ipc != nil {
			_ = app.refreshABState(r.Context())
		}
		app.mu.Lock()
		vals := map[string]any{
			"leadInSec":    app.cfg.LeadInSec,
			"autoResume":   app.cfg.AutoResume,
			"sortOrder":    app.cfg.SortOrder,
			"syncEndpoint": app.cfg.SyncEndpoint,
			"syncToken":    "", // NEVER leak plaintext secret!
		}
		key := app.currentFile
		if key == "" {
			key = "__default__"
		}
		cnt := len(app.byFile[key])
		abLabel := app.formatABStatusLabelLocked(zh)
		cfgPath := app.configPath
		app.mu.Unlock()

		var statusItems []map[string]any
		var actions []map[string]any
		if adminOnly {
			totalBM, fileCnt := app.savedBookmarkSummary()
			savedVal := "0"
			if totalBM > 0 {
				if zh {
					savedVal = fmt.Sprintf("%d 条（%d 个视频）", totalBM, fileCnt)
				} else {
					unit := "videos"
					if fileCnt == 1 {
						unit = "video"
					}
					savedVal = fmt.Sprintf("%d (%d %s)", totalBM, fileCnt, unit)
				}
			}
			cfgDisplay := cfgPath
			if cfgDisplay == "" {
				cfgDisplay = configRel
			}
			statusItems = []map[string]any{
				{"label": pick("已保存书签", "Saved Bookmarks"), "value": savedVal},
				{"label": pick("配置文件", "Config File"), "value": cfgDisplay},
			}
			actions = []map[string]any{
				{"id": "validate_sync", "label": pick("校验同步地址格式", "Validate Sync URL"), "passDraftValues": true},
			}
		} else {
			statusItems = []map[string]any{
				{"label": pick("当前文件书签数", "Bookmarks"), "value": fmt.Sprintf("%d", cnt)},
				{"label": pick("A-B 循环状态", "A-B Loop"), "value": abLabel},
			}
			actions = []map[string]any{
				{"id": "validate_sync", "label": pick("校验同步地址格式", "Validate Sync URL"), "passDraftValues": true},
				{"id": "clear_bookmarks", "label": pick("清空当前文件书签", "Clear Current File Bookmarks"), "variant": "danger"},
			}
		}

		liveFlag := !adminOnly
		writeJSON(w, 200, map[string]any{
			"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID,
			"displayName": pick(displayNameZH, displayNameEN),
			"configFile":  configRel, "configMode": "0600",
			"statusItems": statusItems,
			"actions":     actions,
			"values":      vals,
			"secretState": app.secretState(),
			"groups": []map[string]any{
				{"id": "bm-main", "label": pick("书签跳转与同步凭证（0600 只写保护）", "Bookmarks & Sync Credentials (0600)")},
			},
			"fields": []map[string]any{
				{"key": "leadInSec", "group": "bm-main", "label": pick("跳转提前回退", "Jump Lead-In"), "type": "range", "min": -5, "max": 5, "step": 0.5, "unit": "s", "live": liveFlag},
				{"key": "autoResume", "group": "bm-main", "label": pick("跳转后自动续播", "Auto-Resume on Jump"), "type": "bool", "live": liveFlag},
				{"key": "sortOrder", "group": "bm-main", "label": pick("书签排序", "Sort Order"), "type": "select", "live": liveFlag, "options": []map[string]any{
					{"value": "time", "label": pick("按时间轴升序", "By Timestamp")},
					{"value": "recent", "label": pick("按最近添加倒序", "Newest First")},
				}},
				{"key": "syncEndpoint", "group": "bm-main", "label": pick("可选 WebDAV 同步地址", "Optional WebDAV Sync URL"), "type": "string", "placeholder": "https://dav.example.com/bookmarks"},
				{"key": "syncToken", "group": "bm-main", "label": pick("同步密钥 (Token)", "Sync Token"), "type": "secret", "description": pick("0600 落盘保护；留空保留磁盘原值，环境变量注入绝不落盘", "Protected with 0600; leave blank to keep existing")},
			},
		})
	}))
	mux.HandleFunc("/ext/v1/admin/tune", authMethod(http.MethodPost, applyTune))
	mux.HandleFunc("/ext/v1/admin/validate", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		zh := isZhLocale(r)
		pick := func(z, e string) string {
			if zh {
				return z
			}
			return e
		}
		var req struct {
			Values          map[string]any `json:"values"`
			CurrentDiskText string         `json:"currentDiskText"`
			ClearSecrets    []string       `json:"clearSecrets"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeJSON(w, 400, map[string]any{"valid": false, "code": "invalid_json", "error": "invalid_json"})
			return
		}
		rawDisk := map[string]any{}
		base := defaultConfig()
		if strings.TrimSpace(req.CurrentDiskText) != "" {
			if err := json.Unmarshal([]byte(req.CurrentDiskText), &rawDisk); err != nil {
				writeJSON(w, 400, map[string]any{
					"valid": false,
					"code":  "invalid_disk_json",
					"error": "invalid existing disk JSON: " + err.Error(),
				})
				return
			}
			if err := json.Unmarshal([]byte(req.CurrentDiskText), &base); err != nil {
				writeJSON(w, 400, map[string]any{
					"valid": false,
					"code":  "invalid_disk_json",
					"error": "invalid existing disk JSON: " + err.Error(),
				})
				return
			}
		}
		diskToken := base.SyncToken // strictly from currentDiskText, NEVER from env!
		if v, ok := req.Values["leadInSec"].(float64); ok {
			base.LeadInSec = v
		}
		if v, ok := req.Values["autoResume"].(bool); ok {
			base.AutoResume = v
		}
		if v, ok := req.Values["sortOrder"].(string); ok {
			base.SortOrder = v
		}
		if v, ok := req.Values["syncEndpoint"].(string); ok {
			base.SyncEndpoint = strings.TrimSpace(v)
		}
		clearTok := false
		for _, k := range req.ClearSecrets {
			if k == "syncToken" {
				clearTok = true
			}
		}
		if clearTok {
			base.SyncToken = ""
		} else if v, ok := req.Values["syncToken"].(string); ok && strings.TrimSpace(v) != "" {
			base.SyncToken = strings.TrimSpace(v)
		} else {
			base.SyncToken = diskToken
		}

		fieldErrs := map[string]string{}
		if base.LeadInSec < -5 || base.LeadInSec > 5 {
			fieldErrs["leadInSec"] = pick("跳转提前回退必须在 -5 到 5 秒之间", "leadInSec must be between -5 and 5")
		}
		if base.SortOrder != "time" && base.SortOrder != "recent" {
			fieldErrs["sortOrder"] = pick("排序方式仅支持 time 或 recent", "sortOrder must be time or recent")
		}
		if base.SyncEndpoint != "" && !strings.HasPrefix(base.SyncEndpoint, "https://") {
			fieldErrs["syncEndpoint"] = pick("同步地址必须以 https:// 开头", "syncEndpoint must use https://")
		}
		if len(fieldErrs) > 0 {
			writeJSON(w, 400, map[string]any{"valid": false, "code": "validation_failed", "error": "validation_failed", "fieldErrors": fieldErrs})
			return
		}
		// Preserve unknown keys from currentDiskText while writing normalized known fields
		merged := make(map[string]any, len(rawDisk)+6)
		for k, v := range rawDisk {
			merged[k] = v
		}
		normBytes, _ := json.Marshal(base)
		var normMap map[string]any
		_ = json.Unmarshal(normBytes, &normMap)
		for k, v := range normMap {
			merged[k] = v
		}
		if base.SyncToken == "" {
			delete(merged, "syncToken")
		}
		if base.SyncEndpoint == "" {
			delete(merged, "syncEndpoint")
		}
		out, _ := json.MarshalIndent(merged, "", "  ")
		writeJSON(w, 200, map[string]any{"valid": true, "renderedText": string(append(out, '\n')), "hasSecrets": true})
	}))
	mux.HandleFunc("/ext/v1/admin/reload", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ConfigPath string `json:"configPath"` }
		_ = json.NewDecoder(r.Body).Decode(&req)
		p := strings.TrimSpace(req.ConfigPath)
		app.mu.Lock()
		if p == "" {
			p = app.configPath
		} else if app.configPath == "" {
			app.configPath = p
		}
		app.cfg = loadConfig(p)
		app.revision++
		app.mu.Unlock()
		rev, st := app.extStateEnvelopeForLocale(isZhLocale(r))
		writeJSON(w, 200, map[string]any{"ok": true, "revision": rev, "state": st})
	}))
	mux.HandleFunc("/ext/v1/admin/action", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		zh := isZhLocale(r)
		pick := func(z, e string) string {
			if zh {
				return z
			}
			return e
		}
		var req struct {
			ActionID    string         `json:"actionId"`
			DraftValues map[string]any `json:"draftValues"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
			return
		}
		switch req.ActionID {
		case "validate_sync":
			ep, _ := req.DraftValues["syncEndpoint"].(string)
			ep = strings.TrimSpace(ep)
			if ep != "" && !strings.HasPrefix(ep, "https://") {
				writeJSON(w, 200, map[string]any{
					"ok":          false,
					"message":     pick("同步地址格式无效", "Invalid sync URL"),
					"fieldErrors": map[string]string{"syncEndpoint": pick("必须以 https:// 开头", "Must start with https://")},
				})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "message": pick("同步地址格式有效", "Sync endpoint format valid")})
		case "clear_bookmarks":
			if adminOnly {
				writeJSON(w, 200, map[string]any{
					"ok":      false,
					"message": pick("当前为离线设置模式，未连接正在播放的 mpv 窗口；请启动 mpv 后再清空当前视频书签。", "Offline settings mode is not connected to a running mpv window; launch mpv to clear bookmarks for the active video."),
				})
				return
			}
			app.mu.Lock()
			key := app.currentFile
			if key == "" {
				key = "__default__"
			}
			delete(app.byFile, key)
			app.persistLocked()
			app.revision++
			app.mu.Unlock()
			writeJSON(w, 200, map[string]any{"ok": true, "message": pick("已清空当前文件书签", "Cleared bookmarks for current file"), "refreshSchema": true})
		default:
			writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
		}
	}))

	if !adminOnly {
		mux.HandleFunc("/ext/v1/companion/manifest", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
			zh := isZhLocale(r)
			pick := func(z, e string) string {
				if zh {
					return z
				}
				return e
			}
			writeJSON(w, 200, map[string]any{
				"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID,
				"displayName":  pick(displayNameZH, displayNameEN),
				"statusMetric": map[string]any{"key": "bookmarkCount", "label": pick("书签", "Bookmarks")},
				"quickActions": []map[string]any{{"actionId": "add_bookmark", "onLabel": pick("+书签", "+Mark")}},
				"tabs": []map[string]any{
					{
						"id": "list", "label": pick("书签列表", "Bookmarks"), "primitive": "browser",
						"searchable": false, "initialLoad": true,
						"browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
					},
					{
						"id": "ctrl", "label": pick("A-B 与微调", "A-B & Controls"), "primitive": "controls",
						"title": pick("书签跳转与 A-B 循环控制", "Bookmark Jump & A-B Loop"),
						"metrics": []map[string]any{
							{"key": "bookmarkCount", "label": pick("当前书签", "Bookmarks")},
							{"key": "abStatusLabel", "label": pick("A-B 状态", "A-B Loop")},
						},
						"toggles": []map[string]any{{"key": "autoResume", "onLabel": pick("跳转后续播：开", "Auto-Resume: On"), "offLabel": pick("跳转后续播：关", "Auto-Resume: Off")}},
						"sliders": []map[string]any{{"key": "leadInSec", "label": pick("提前回退", "Lead-In"), "min": -5, "max": 5, "step": 0.5, "unit": "s"}},
						"selects": []map[string]any{{"key": "sortOrder", "label": pick("排序方式", "Sort"), "options": []map[string]any{
							{"value": "time", "label": pick("按时间轴", "Timestamp")}, {"value": "recent", "label": pick("按最近添加", "Recent")},
						}}},
						"steppers": []map[string]any{{"key": "leadInSec", "label": pick("回退步进", "Lead-In Step"), "actionId": "lead_in_delta", "step": 0.5, "unit": "s"}},
						"actions": []map[string]any{
							{"actionId": "add_bookmark", "label": pick("标记当前时间点", "Add Bookmark Here"), "variant": "primary"},
							{"actionId": "toggle_ab_loop", "label": pick("设置/切换 A-B 点", "Cycle A-B Loop")},
						},
					},
				},
			})
		}))
		mux.HandleFunc("/ext/v1/companion/state", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
			_ = app.refreshABState(r.Context())
			rev, st := app.extStateEnvelopeForLocale(isZhLocale(r))
			writeJSON(w, 200, map[string]any{"revision": rev, "state": st})
		}))
		mux.HandleFunc("/ext/v1/companion/tune", authMethod(http.MethodPost, applyTune))
		mux.HandleFunc("/ext/v1/companion/action", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
			zh := isZhLocale(r)
			pick := func(z, e string) string {
				if zh {
					return z
				}
				return e
			}
			var req struct {
				ActionID string  `json:"actionId"`
				Value    float64 `json:"value"`
				ItemID   string  `json:"itemId"`
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
				return
			}
			switch req.ActionID {
			case "add_bookmark":
				_, msg := app.addCurrentBookmark(r.Context(), zh)
				rev, st := app.extStateEnvelopeForLocale(zh)
				writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "refreshView": true, "revision": rev, "state": st})
			case "delete_bookmark":
				if strings.TrimSpace(req.ItemID) == "" || !app.deleteBookmark(strings.TrimSpace(req.ItemID)) {
					writeJSON(w, 400, map[string]string{"code": "bookmark_not_found", "error": pick("未找到该书签", "bookmark not found")})
					return
				}
				rev, st := app.extStateEnvelopeForLocale(zh)
				writeJSON(w, 200, map[string]any{"ok": true, "message": pick("已删除书签", "Bookmark deleted"), "refreshView": true, "revision": rev, "state": st})
			case "lead_in_delta":
				app.mu.Lock()
				app.cfg.LeadInSec = math.Max(-5, math.Min(5, math.Round((app.cfg.LeadInSec+req.Value)*10)/10))
				cur := app.cfg.LeadInSec
				app.revision++
				app.mu.Unlock()
				rev, st := app.extStateEnvelopeForLocale(zh)
				msg := fmt.Sprintf("Lead-in %.1fs", cur)
				if zh {
					msg = fmt.Sprintf("提前回退 %.1fs", cur)
				}
				writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
			case "toggle_ab_loop":
				if app.ipc != nil {
					_, _ = app.ipc.Command(r.Context(), []any{"ab-loop"})
				}
				_ = app.refreshABState(r.Context())
				app.mu.Lock()
				app.revision++
				lbl := app.formatABStatusLabelLocked(zh)
				app.mu.Unlock()
				rev, st := app.extStateEnvelopeForLocale(zh)
				msg := "A-B loop: " + lbl
				if zh {
					msg = "A-B 循环：" + lbl
				}
				writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
			default:
				writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
			}
		}))
		mux.HandleFunc("/ext/v1/companion/browse", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
			zh := isZhLocale(r)
			nodes := app.listNodes(zh)
			if len(nodes) == 0 {
				msg := "No bookmarks yet for this video"
				actLabel := "Add Bookmark Here"
				if zh {
					msg = "当前视频暂无时间书签"
					actLabel = "标记当前时间点"
				}
				writeJSON(w, 200, map[string]any{
					"status": "empty",
					"items":  nodes,
					"emptyState": map[string]any{
						"kind":    "empty",
						"message": msg,
						"action":  map[string]any{"label": actLabel, "actionId": "add_bookmark"},
					},
				})
				return
			}
			writeJSON(w, 200, map[string]any{"status": "ready", "items": nodes})
		}))
		mux.HandleFunc("/ext/v1/companion/select", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
			var req struct{ ID string `json:"id"` }
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
				return
			}
			msg, jerr := app.jumpBookmark(r.Context(), req.ID, isZhLocale(r))
			if jerr != nil {
				writeJSON(w, 400, map[string]string{"code": "jump_failed", "error": jerr.Error()})
				return
			}
			rev, st := app.extStateEnvelopeForLocale(isZhLocale(r))
			writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "revision": rev, "state": st})
		}))
	}

	return mux
}

type adminOnlyOptions struct {
	ConfigPath   string
	MpvConfigDir string
	CacheDir     string
	RPCSecret    string
	ReadyFile    string
	InstanceID   string
	StartedAt    int64
}

func runAdminOnly(ctx context.Context, opts adminOnlyOptions, stdin io.Reader) error {
	if strings.TrimSpace(opts.RPCSecret) == "" {
		return fmt.Errorf("MPVHUB_EXT_SECRET is required in --admin-only mode")
	}
	if strings.TrimSpace(opts.ReadyFile) == "" {
		return fmt.Errorf("MPVHUB_EXT_READY_FILE is required in --admin-only mode")
	}
	cfgPath := strings.TrimSpace(opts.ConfigPath)
	if cfgPath == "" && strings.TrimSpace(opts.MpvConfigDir) != "" {
		cfgPath = filepath.Join(strings.TrimSpace(opts.MpvConfigDir), filepath.FromSlash(configRel))
	}
	instID := strings.TrimSpace(opts.InstanceID)
	if instID == "" {
		instID = "offline-" + runtimehub.NewID(6)
	}
	startedAt := opts.StartedAt
	if startedAt <= 0 {
		startedAt = time.Now().UnixMilli()
	}

	app := newApp(nil, cfgPath, opts.CacheDir, true)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("listen loopback tcp failed: %w", err)
	}
	rpcAddr := ln.Addr().String()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	mux := buildHTTPHandler(app, instID, startedAt, opts.RPCSecret, true)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() {
		if serr := srv.Serve(ln); serr != nil && serr != http.ErrServerClosed {
			serveErr <- serr
		}
		close(serveErr)
	}()

	if err := writeReadyFileAtomic(opts.ReadyFile, readyFilePayload{
		RPCNetwork: "tcp",
		RPCAddr:    rpcAddr,
		StartedAt:  startedAt,
	}); err != nil {
		_ = ln.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = srv.Shutdown(sctx)
		scancel()
		return fmt.Errorf("write ready file failed: %w", err)
	}

	if stdin != nil {
		go func() {
			_, _ = io.Copy(io.Discard, stdin)
			cancel()
		}()
	}

	var retErr error
	select {
	case <-runCtx.Done():
	case serr := <-serveErr:
		if serr != nil {
			retErr = serr
		}
	}

	sctx, scancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	_ = srv.Shutdown(sctx)
	scancel()
	_ = ln.Close()
	return retErr
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "print-runtime-dir" {
		dir, err := runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
		fmt.Println(dir)
		return
	}

	socketPath := flag.String("socket", "", "mpv IPC socket/pipe")
	parentPID := flag.Int("parent-pid", 0, "mpv parent PID")
	configPath := flag.String("config", "", "JSON config path")
	mpvConfigDir := flag.String("mpv-config-dir", "", "mpv config dir")
	cacheDir := flag.String("cache-dir", "", "cache dir")
	runtimeDir := flag.String("runtime-dir", "", "optional runtime dir")
	adminOnlyFlag := flag.Bool("admin-only", false, "run offline admin-only settings RPC server without connecting to mpv")
	flag.Parse()

	adminOnly := *adminOnlyFlag || strings.EqualFold(strings.TrimSpace(os.Getenv("MPVHUB_EXT_MODE")), "admin-only")

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if adminOnly {
		cfgDir := strings.TrimSpace(*mpvConfigDir)
		if cfgDir == "" {
			cfgDir = strings.TrimSpace(os.Getenv("MPVHUB_MPV_CONFIG_DIR"))
		}
		var startedAt int64
		if raw := strings.TrimSpace(os.Getenv("MPVHUB_STARTED_AT")); raw != "" {
			if parsed, perr := strconv.ParseInt(raw, 10, 64); perr == nil && parsed > 0 {
				startedAt = parsed
			}
		}
		if err := runAdminOnly(ctx, adminOnlyOptions{
			ConfigPath:   *configPath,
			MpvConfigDir: cfgDir,
			CacheDir:     *cacheDir,
			RPCSecret:    strings.TrimSpace(os.Getenv("MPVHUB_EXT_SECRET")),
			ReadyFile:    strings.TrimSpace(os.Getenv("MPVHUB_EXT_READY_FILE")),
			InstanceID:   strings.TrimSpace(os.Getenv("MPVHUB_INSTANCE_ID")),
			StartedAt:    startedAt,
		}, os.Stdin); err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
		return
	}

	sockPath := strings.TrimSpace(*socketPath)
	if sockPath == "" {
		fmt.Fprintln(os.Stderr, "mpvhub-bookmarks: --socket is required")
		os.Exit(2)
	}
	if runtime.GOOS == "windows" {
		sockPath = mpvipc.NormalizeWindowsPipeName(sockPath)
	}
	rtDir := *runtimeDir
	if rtDir == "" {
		var err error
		rtDir, err = runtimehub.EnsureRuntimeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: %v\n", err)
			os.Exit(1)
		}
	}

	// Cold-start mpv IPC retry (up to 5s exponential backoff) so startup races never abort cleanly.
	var ipc *mpvipc.Client
	var err error
	ipcDeadline := time.Now().Add(5 * time.Second)
	backoff := 100 * time.Millisecond
	for {
		cctx, ccancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		ipc, err = mpvipc.Connect(cctx, sockPath)
		ccancel()
		if err == nil || time.Now().After(ipcDeadline) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
		if backoff < 500*time.Millisecond {
			backoff *= 2
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: ipc connect failed after retry: %v\n", err)
		os.Exit(1)
	}
	defer ipc.Close()
	go watchdog.Monitor(ctx, cancel, ipc.Done(), *parentPID, 250*time.Millisecond)

	app := newApp(ipc, *configPath, *cacheDir, false)
	go app.runIPCWatcher(ctx)

	instID := runtimehub.NewID(4)
	startedAt := time.Now().UnixMilli()
	rpcSecret := runtimehub.NewID(32)
	var ln net.Listener
	var rpcNet, rpcAddr string
	if runtime.GOOS == "windows" {
		rpcNet = "tcp"
		ln, err = net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			os.Exit(1)
		}
		rpcAddr = ln.Addr().String()
	} else {
		rpcNet = "unix"
		rpcAddr, err = runtimehub.SocketPath(rtDir, "b-"+instID+".sock")
		if err != nil {
			os.Exit(1)
		}
		_ = os.Remove(rpcAddr)
		ln, err = net.Listen("unix", rpcAddr)
		if err != nil {
			os.Exit(1)
		}
		if err := os.Chmod(rpcAddr, 0o600); err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: chmod rpc socket failed: %v\n", err)
			_ = ln.Close()
			_ = os.Remove(rpcAddr)
			os.Exit(1)
		}
	}

	mux := buildHTTPHandler(app, instID, startedAt, rpcSecret, false)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	cleanupRPC := func() {
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		_ = srv.Shutdown(sctx)
		scancel()
		_ = ln.Close()
		if rpcNet == "unix" && rpcAddr != "" {
			_ = os.Remove(rpcAddr)
		}
	}

	// Write transport-only registration ONCE on startup; unregister ONCE on exit.
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   instID,
		Role:         "extension",
		PID:          os.Getpid(),
		MpvPID:       *parentPID,
		MpvSocket:    sockPath,
		MpvConfigDir: *mpvConfigDir,
		RPCNetwork:   rpcNet,
		RPCAddr:      rpcAddr,
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
	}); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: register failed: %v\n", err)
		cleanupRPC()
		os.Exit(1)
	}
	defer func() {
		runtimehub.Unregister(rtDir, instID, rpcNet, rpcAddr)
		cleanupRPC()
	}()

	<-ctx.Done()
}
