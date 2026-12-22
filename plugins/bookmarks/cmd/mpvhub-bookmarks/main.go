package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

const (
	pluginID    = "mpvhub/bookmarks"
	displayName = "时间书签与 A-B 循环 (Bookmarks)"
	configRel   = "script-opts/mpvhub_bookmarks.json"
	envSyncTok  = "MPVHUB_BOOKMARKS_SYNC_TOKEN"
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

type App struct {
	mu           sync.Mutex
	ipc          *mpvipc.Client
	cfg          Config
	configPath   string
	storePath    string
	currentFile  string
	currentTitle string
	timePos      float64
	abState      string // off | a-set | active
	byFile       map[string][]Bookmark
}

func newApp(ipc *mpvipc.Client, cfgPath, cacheDir string) *App {
	if cacheDir == "" {
		base, _ := os.UserCacheDir()
		if base == "" {
			base = os.TempDir()
		}
		cacheDir = filepath.Join(base, "mpvhub-bookmarks")
	}
	_ = os.MkdirAll(cacheDir, 0o700)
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
	}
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
	abA, errA := a.ipc.GetPropertyFloat(ctx, "ab-loop-a")
	abB, errB := a.ipc.GetPropertyFloat(ctx, "ab-loop-b")
	st := "off"
	if errA == nil && !math.IsNaN(abA) && errB == nil && !math.IsNaN(abB) {
		st = "active"
	} else if errA == nil && !math.IsNaN(abA) {
		st = "a-set"
	}
	a.mu.Lock()
	a.abState = st
	a.mu.Unlock()
	return st
}

func formatStamp(sec float64) string {
	if sec < 0 || math.IsNaN(sec) {
		sec = 0
	}
	m := int(sec) / 60
	rem := sec - float64(m*60)
	return fmt.Sprintf("%02d:%04.1f", m, rem)
}

func (a *App) addCurrentBookmark(ctx context.Context) (Bookmark, string) {
	pos, err := a.ipc.GetPropertyFloat(ctx, "time-pos")
	if err != nil {
		a.mu.Lock()
		pos = a.timePos
		a.mu.Unlock()
	}
	path, _ := a.ipc.GetPropertyString(ctx, "path")
	title, _ := a.ipc.GetPropertyString(ctx, "media-title")
	a.mu.Lock()
	defer a.mu.Unlock()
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
		Label:     fmt.Sprintf("书签 @ %s", formatStamp(pos)),
		CreatedAt: time.Now().UnixMilli(),
	}
	a.byFile[key] = append(a.byFile[key], bm)
	a.persistLocked()
	msg := fmt.Sprintf("已添加书签 %s", formatStamp(bm.TimeSec))
	_, _ = a.ipc.Command(ctx, []any{"show-text", msg, 1800})
	return bm, msg
}

func (a *App) jumpBookmark(ctx context.Context, id string) (string, error) {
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
		return "", fmt.Errorf("bookmark %q not found", id)
	}
	target := math.Max(0, found.TimeSec-leadIn)
	if _, err := a.ipc.Command(ctx, []any{"seek", target, "absolute"}); err != nil {
		return "", err
	}
	if autoResume {
		_ = a.ipc.SetProperty(ctx, "pause", false)
	}
	msg := fmt.Sprintf("已跳转至 %s（回退偏移 %.1fs）", formatStamp(found.TimeSec), leadIn)
	_, _ = a.ipc.Command(ctx, []any{"show-text", msg, 1800})
	return msg, nil
}

func (a *App) jumpPrevBookmark(ctx context.Context) (string, error) {
	pos, err := a.ipc.GetPropertyFloat(ctx, "time-pos")
	if err != nil {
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
	a.mu.Unlock()
	if len(list) == 0 {
		return "", fmt.Errorf("no bookmarks for current file")
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].TimeSec < list[j].TimeSec })
	chosen := list[len(list)-1]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].TimeSec < pos-0.5 {
			chosen = list[i]
			break
		}
	}
	return a.jumpBookmark(ctx, chosen.ID)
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
	return true
}

func (a *App) listNodes() []map[string]any {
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
	nodes := make([]map[string]any, 0, len(list))
	for _, bm := range list {
		nodes = append(nodes, map[string]any{
			"id":         bm.ID,
			"title":      bm.Label,
			"subtitle":   a.currentTitle,
			"badge":      formatStamp(bm.TimeSec),
			"expandable": false,
			"actions": []map[string]any{{
				"actionId":    "delete_bookmark",
				"label":       "删除",
				"variant":     "danger",
				"confirmText": fmt.Sprintf("确认删除「%s」？", bm.Label),
			}},
		})
	}
	return nodes
}

func (a *App) extState() map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFile
	if key == "" {
		key = "__default__"
	}
	return map[string]any{
		"bookmarkCount": len(a.byFile[key]),
		"abStatus":      a.abState,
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
					a.currentFile = s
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
			case "user-data/mpvhub-bookmarks-cmd":
				var raw string
				if json.Unmarshal(ev.Data, &raw) == nil && raw != "" {
					var cmd struct {
						Cmd string `json:"cmd"`
					}
					if json.Unmarshal([]byte(raw), &cmd) == nil {
						switch cmd.Cmd {
						case "add":
							_, _ = a.addCurrentBookmark(ctx)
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
	flag.Parse()

	if *socketPath == "" {
		fmt.Fprintln(os.Stderr, "mpvhub-bookmarks: --socket is required")
		os.Exit(2)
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

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	ipc, err := mpvipc.Connect(ctx, *socketPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: ipc connect failed: %v\n", err)
		os.Exit(1)
	}
	defer ipc.Close()
	go watchdog.Monitor(ctx, cancel, ipc.Done(), *parentPID, 250*time.Millisecond)

	app := newApp(ipc, *configPath, *cacheDir)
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
			os.Exit(1)
		}
	}

	authMethod := func(method string, next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+rpcSecret)) != 1 {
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

	mux := http.NewServeMux()
	mux.HandleFunc("/ext/v1/ping", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"protocolVersion": "ext-v1", "instanceId": instID, "startedAt": startedAt, "pluginId": pluginID})
	}))
	mux.HandleFunc("/ext/v1/admin/schema", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		_ = app.refreshABState(r.Context())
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
		abSt := app.abState
		app.mu.Unlock()
		writeJSON(w, 200, map[string]any{
			"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID, "displayName": displayName,
			"configFile": configRel, "configMode": "0600",
			"statusItems": []map[string]any{
				{"label": "当前文件书签数", "value": fmt.Sprintf("%d 条", cnt)},
				{"label": "A-B 循环状态", "value": abSt},
			},
			"actions": []map[string]any{
				{"id": "validate_sync", "label": "校验同步地址格式", "passDraftValues": true},
				{"id": "clear_bookmarks", "label": "清空当前文件书签", "variant": "danger"},
			},
			"values":      vals,
			"secretState": app.secretState(),
			"groups": []map[string]any{{
				"id": "bm-main", "title": "书签跳转与同步凭证（0600 写只保护）",
				"fields": []map[string]any{
					{"key": "leadInSec", "label": "跳转提前回退", "type": "range", "min": -5, "max": 5, "step": 0.5, "unit": "s", "live": true},
					{"key": "autoResume", "label": "跳转后自动续播", "type": "bool", "live": true},
					{"key": "sortOrder", "label": "书签排序", "type": "select", "live": true, "options": []map[string]any{
						{"value": "time", "label": "按时间轴升序"},
						{"value": "recent", "label": "按最近添加倒序"},
					}},
					{"key": "syncEndpoint", "label": "可选 WebDAV 同步地址", "type": "string", "placeholder": "https://dav.example.com/bookmarks"},
					{"key": "syncToken", "label": "同步密钥 (Token)", "type": "secret", "description": "0600 落盘保护；留空保留磁盘原值，环境变量注入绝不落盘"},
				},
			}},
		})
	}))
	mux.HandleFunc("/ext/v1/admin/tune", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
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
		if patch.LeadInSec != nil {
			app.cfg.LeadInSec = math.Max(-5, math.Min(5, *patch.LeadInSec))
		}
		if patch.AutoResume != nil {
			app.cfg.AutoResume = *patch.AutoResume
		}
		if patch.SortOrder != nil && (*patch.SortOrder == "time" || *patch.SortOrder == "recent") {
			app.cfg.SortOrder = *patch.SortOrder
		}
		app.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "clientSeq": patch.ClientSeq, "state": app.extState()})
	}))
	mux.HandleFunc("/ext/v1/admin/validate", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Values          map[string]any `json:"values"`
			CurrentDiskText string         `json:"currentDiskText"`
			ClearSecrets    []string       `json:"clearSecrets"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeJSON(w, 400, map[string]any{"valid": false, "code": "invalid_json", "error": "invalid_json"})
			return
		}
		base := defaultConfig()
		if strings.TrimSpace(req.CurrentDiskText) != "" {
			if err := json.Unmarshal([]byte(req.CurrentDiskText), &base); err != nil {
				writeJSON(w, 400, map[string]any{
					"valid": false,
					"code":  "invalid_disk_json",
					"error": "现有配置文件 JSON 格式损坏，已拒绝覆盖以防丢失原密钥: " + err.Error(),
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
			fieldErrs["leadInSec"] = "提前回退秒数必须在 -5 到 5 之间"
		}
		if base.SyncEndpoint != "" && !strings.HasPrefix(base.SyncEndpoint, "https://") {
			fieldErrs["syncEndpoint"] = "同步地址必须使用 https:// 协议"
		}
		if len(fieldErrs) > 0 {
			writeJSON(w, 400, map[string]any{"valid": false, "code": "validation_failed", "error": "表单参数校验失败", "fieldErrors": fieldErrs})
			return
		}
		out, _ := json.MarshalIndent(base, "", "  ")
		writeJSON(w, 200, map[string]any{"valid": true, "renderedText": string(append(out, '\n')), "hasSecrets": true})
	}))
	mux.HandleFunc("/ext/v1/admin/reload", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ConfigPath string `json:"configPath"` }
		_ = json.NewDecoder(r.Body).Decode(&req)
		p := strings.TrimSpace(req.ConfigPath)
		if p == "" {
			p = app.configPath
		}
		app.mu.Lock()
		app.cfg = loadConfig(p)
		app.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "state": app.extState()})
	}))
	mux.HandleFunc("/ext/v1/admin/action", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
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
				writeJSON(w, 200, map[string]any{"ok": false, "message": "同步地址格式错误", "fieldErrors": map[string]string{"syncEndpoint": "必须以 https:// 开头"}})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "message": "同步配置格式校验通过"})
		case "clear_bookmarks":
			app.mu.Lock()
			key := app.currentFile
			if key == "" {
				key = "__default__"
			}
			delete(app.byFile, key)
			app.persistLocked()
			app.mu.Unlock()
			writeJSON(w, 200, map[string]any{"ok": true, "message": "已清空当前文件全部书签", "refreshSchema": true})
		default:
			writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
		}
	}))
	mux.HandleFunc("/ext/v1/companion/manifest", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"protocolVersion": "ext-v1", "schemaVersion": 1, "pluginId": pluginID, "displayName": displayName,
			"statusMetric": map[string]any{"label": "书签", "stateKey": "bookmarkCount", "unit": "条"},
			"quickActions": []map[string]any{{"actionId": "add_bookmark", "onLabel": "+书签"}},
			"tabs": []map[string]any{
				{
					"id": "list", "label": "书签列表", "primitive": "browser",
					"searchable": false, "initialLoad": true,
					"browseEndpoint": "/ext/v1/companion/browse", "selectEndpoint": "/ext/v1/companion/select",
				},
				{
					"id": "ctrl", "label": "A-B 与微调", "primitive": "controls",
					"title": "书签跳转与 A-B 循环控制",
					"metrics": []map[string]any{
						{"label": "当前书签", "stateKey": "bookmarkCount", "unit": "条"},
						{"label": "A-B 状态", "stateKey": "abStatus"},
					},
					"toggles": []map[string]any{{"key": "autoResume", "onLabel": "跳转后续播：开", "offLabel": "跳转后续播：关"}},
					"sliders": []map[string]any{{"key": "leadInSec", "label": "提前回退", "min": -5, "max": 5, "step": 0.5, "unit": "s"}},
					"selects": []map[string]any{{"key": "sortOrder", "label": "排序方式", "options": []map[string]any{
						{"value": "time", "label": "按时间轴"}, {"value": "recent", "label": "按最近添加"},
					}}},
					"steppers": []map[string]any{{"label": "回退步进", "stateKey": "leadInSec", "actionId": "lead_in_delta", "step": 0.5, "unit": "s"}},
					"actions": []map[string]any{
						{"actionId": "add_bookmark", "label": "标记当前时间点", "variant": "primary"},
						{"actionId": "toggle_ab_loop", "label": "设置/切换 A-B 点"},
					},
				},
			},
		})
	}))
	mux.HandleFunc("/ext/v1/companion/state", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		_ = app.refreshABState(r.Context())
		writeJSON(w, 200, app.extState())
	}))
	mux.HandleFunc("/ext/v1/companion/tune", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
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
		if patch.LeadInSec != nil {
			app.cfg.LeadInSec = math.Max(-5, math.Min(5, *patch.LeadInSec))
		}
		if patch.AutoResume != nil {
			app.cfg.AutoResume = *patch.AutoResume
		}
		if patch.SortOrder != nil && (*patch.SortOrder == "time" || *patch.SortOrder == "recent") {
			app.cfg.SortOrder = *patch.SortOrder
		}
		app.mu.Unlock()
		writeJSON(w, 200, map[string]any{"ok": true, "clientSeq": patch.ClientSeq, "state": app.extState()})
	}))
	mux.HandleFunc("/ext/v1/companion/action", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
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
			_, msg := app.addCurrentBookmark(r.Context())
			writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "refreshView": true, "state": app.extState()})
		case "delete_bookmark":
			if strings.TrimSpace(req.ItemID) == "" || !app.deleteBookmark(strings.TrimSpace(req.ItemID)) {
				writeJSON(w, 400, map[string]string{"code": "bookmark_not_found", "error": "bookmark not found"})
				return
			}
			writeJSON(w, 200, map[string]any{"ok": true, "message": "已删除书签", "refreshView": true, "state": app.extState()})
		case "lead_in_delta":
			app.mu.Lock()
			app.cfg.LeadInSec = math.Max(-5, math.Min(5, math.Round((app.cfg.LeadInSec+req.Value)*10)/10))
			cur := app.cfg.LeadInSec
			app.mu.Unlock()
			writeJSON(w, 200, map[string]any{"ok": true, "message": fmt.Sprintf("回退偏移 %.1fs", cur), "state": app.extState()})
		case "toggle_ab_loop":
			_, _ = app.ipc.Command(r.Context(), []any{"ab-loop"})
			stLabel := app.refreshABState(r.Context())
			writeJSON(w, 200, map[string]any{"ok": true, "message": "A-B 循环状态：" + stLabel, "state": app.extState()})
		default:
			writeJSON(w, 400, map[string]string{"code": "unknown_action", "error": "unknown_action"})
		}
	}))
	mux.HandleFunc("/ext/v1/companion/browse", authMethod(http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"items": app.listNodes()})
	}))
	mux.HandleFunc("/ext/v1/companion/select", authMethod(http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID string `json:"id"` }
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			writeJSON(w, 400, map[string]string{"code": "invalid_json", "error": "invalid_json"})
			return
		}
		msg, jerr := app.jumpBookmark(r.Context(), req.ID)
		if jerr != nil {
			writeJSON(w, 400, map[string]string{"code": "jump_failed", "error": jerr.Error()})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "message": msg, "state": app.extState()})
	}))

	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()

	// Write registration ONCE on startup; unregister ONCE on exit.
	if _, err := runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   instID,
		Role:         "extension",
		PID:          os.Getpid(),
		MpvPID:       *parentPID,
		MpvSocket:    *socketPath,
		MpvConfigDir: *mpvConfigDir,
		RPCNetwork:   rpcNet,
		RPCAddr:      rpcAddr,
		RPCSecret:    rpcSecret,
		StartedAt:    startedAt,
		Extensions: []runtimehub.ExtensionDecl{{
			ProtocolVersion: runtimehub.ProtocolVersionV1,
			PluginID:        pluginID,
			DisplayName:     displayName,
			ConfigFile:      configRel,
			ConfigMode:      "0600",
			Capabilities: runtimehub.ExtensionCapabilities{
				AdminSchema: true, AdminTune: true, AdminSave: true, AdminAction: true,
				CompanionManifest: true, CompanionState: true, CompanionTune: true, CompanionAction: true,
			},
			AllowedCompanionRoutes: []string{
				"GET /ext/v1/companion/browse",
				"POST /ext/v1/companion/select",
			},
		}},
	}); err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub-bookmarks: register failed: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		runtimehub.Unregister(rtDir, instID, rpcNet, rpcAddr)
		_ = ln.Close()
		sctx, scancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer scancel()
		_ = srv.Shutdown(sctx)
	}()

	<-ctx.Done()
}
