package studio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func isCompanionRouteAllowed(method, endpoint string, decl runtimehub.ExtensionDecl) bool {
	if !isSafeRPCEndpoint(endpoint) {
		return false
	}
	low := strings.ToLower(endpoint)
	// Hard deny config/admin paths on Companion regardless of any extension whitelist.
	if strings.Contains(low, "/config/") || strings.Contains(low, "/admin/") || strings.HasSuffix(low, "/config") || strings.HasSuffix(low, "/admin") {
		return false
	}
	// Built-in canonical ext-v1 Companion endpoints (auto-allowed by capabilities, no manual whitelist needed)
	switch {
	case method == http.MethodGet && endpoint == "/ext/v1/companion/manifest" && decl.Capabilities.CompanionManifest:
		return true
	case method == http.MethodGet && endpoint == "/ext/v1/companion/state" && decl.Capabilities.CompanionState:
		return true
	case method == http.MethodPost && endpoint == "/ext/v1/companion/tune" && decl.Capabilities.CompanionTune:
		return true
	case method == http.MethodPost && endpoint == "/ext/v1/companion/action" && decl.Capabilities.CompanionAction:
		return true
	}
	// Custom extension Companion data endpoints MUST live under /ext/v1/companion/ and match EXACTLY (no /* wildcard).
	if !strings.HasPrefix(endpoint, "/ext/v1/companion/") {
		return false
	}
	for _, rule := range decl.AllowedCompanionRoutes {
		parts := strings.SplitN(strings.TrimSpace(rule), " ", 2)
		if len(parts) != 2 {
			continue
		}
		if strings.EqualFold(parts[0], method) && endpoint == strings.TrimSpace(parts[1]) {
			return true
		}
	}
	return false
}

// buildCompanionMux constructs a physically isolated ServeMux with ZERO admin, config-write,
// store, install, or arbitrary mpv command routes.
func (s *Server) buildCompanionMux() http.Handler {
	mux := http.NewServeMux()

	// Auth & pairing
	mux.HandleFunc("/api/companion/pair", s.companionGuard.HandlePair)
	mux.HandleFunc("/api/companion/session", s.companionGuard.HandleSession)
	mux.HandleFunc("/api/companion/logout", s.companionGuard.HandleLogout)

	// Read-only SSE stream (auth-gated)
	mux.HandleFunc("/api/companion/events", s.companionGuard.RequireAuth(s.companionSSE.ServeHTTP, false))

	// Neutral multi-window discovery (strictly stripped of Admin private fields!)
	mux.HandleFunc("/api/companion/instances", s.companionGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		wins, err := s.rtIndex.ListWindows(r.Context())
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		s.pruneSessionShaders(wins)
		pub := make([]runtimehub.CompanionPublicInstance, 0, len(wins))
		for _, win := range wins {
			pub = append(pub, win.ToCompanionPublic())
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"instances": pub})
	}, false))

	// Per-window direct mpv IPC playback/state/shaders & per-extension isolated Companion routes
	mux.HandleFunc("/api/companion/instances/", s.handleCompanionInstance)

	// Static SPA routes for mobile Companion UI
	mux.HandleFunc("/", s.serveCompanionStatic)

	return s.companionGuard.Middleware(mux)
}

func readMpvWindowState(ctx context.Context, win runtimehub.WindowGroup) (map[string]any, error) {
	if strings.TrimSpace(win.MpvSocket) == "" {
		return nil, errors.New("mpv window has no IPC socket")
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, err := mpvipc.Connect(cctx, win.MpvSocket)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	paused, _ := client.GetPropertyBool(cctx, "pause")
	timePos, _ := client.GetPropertyFloat(cctx, "time-pos")
	duration, _ := client.GetPropertyFloat(cctx, "duration")
	vol, _ := client.GetPropertyFloat(cctx, "volume")
	speed, _ := client.GetPropertyFloat(cctx, "speed")
	title, _ := client.GetPropertyString(cctx, "media-title")
	if strings.TrimSpace(title) == "" {
		title = win.DisplayTitle()
	}
	return map[string]any{
		"windowId":    win.WindowID,
		"displayName": title,
		"mediaTitle":  title,
		"paused":      paused,
		"timePos":     timePos,
		"duration":    duration,
		"volume":      vol,
		"speed":       speed,
	}, nil
}

func execMpvWindowPlayback(ctx context.Context, win runtimehub.WindowGroup, body []byte) (map[string]any, int, error) {
	if strings.TrimSpace(win.MpvSocket) == "" {
		return nil, http.StatusBadGateway, errors.New("mpv window has no IPC socket")
	}
	var act struct {
		Action string  `json:"action"`
		Value  float64 `json:"value"`
		Paused *bool   `json:"paused,omitempty"`
	}
	if err := json.Unmarshal(body, &act); err != nil {
		return nil, http.StatusBadRequest, err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, err := mpvipc.Connect(cctx, win.MpvSocket)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	defer client.Close()

	switch act.Action {
	case "toggle_pause":
		_, _ = client.Command(cctx, []any{"cycle", "pause"})
	case "set_pause":
		if act.Paused != nil {
			_ = client.SetProperty(cctx, "pause", *act.Paused)
		} else {
			_ = client.SetProperty(cctx, "pause", act.Value != 0)
		}
	case "seek_rel":
		if act.Value >= -600 && act.Value <= 600 {
			_, _ = client.Command(cctx, []any{"seek", act.Value, "relative"})
		}
	case "seek_abs":
		if act.Value >= 0 && act.Value <= 86400 {
			_, _ = client.Command(cctx, []any{"seek", act.Value, "absolute"})
		}
	case "volume_delta":
		if act.Value >= -50 && act.Value <= 50 {
			_, _ = client.Command(cctx, []any{"add", "volume", act.Value})
		}
	case "set_volume":
		if act.Value >= 0 && act.Value <= 150 {
			_ = client.SetProperty(cctx, "volume", act.Value)
		}
	case "set_speed":
		if act.Value >= 0.25 && act.Value <= 4.0 {
			_ = client.SetProperty(cctx, "speed", act.Value)
		}
	default:
		return nil, http.StatusBadRequest, nil
	}

	paused, _ := client.GetPropertyBool(cctx, "pause")
	timePos, _ := client.GetPropertyFloat(cctx, "time-pos")
	duration, _ := client.GetPropertyFloat(cctx, "duration")
	vol, _ := client.GetPropertyFloat(cctx, "volume")
	speed, _ := client.GetPropertyFloat(cctx, "speed")
	title, _ := client.GetPropertyString(cctx, "media-title")
	if strings.TrimSpace(title) == "" {
		title = win.DisplayTitle()
	}
	return map[string]any{
		"windowId":    win.WindowID,
		"displayName": title,
		"mediaTitle":  title,
		"paused":      paused,
		"timePos":     timePos,
		"duration":    duration,
		"volume":      vol,
		"speed":       speed,
	}, http.StatusOK, nil
}

type shaderPackageSummary struct {
	PackageID    string                          `json:"packageId"`
	Name         string                          `json:"name,omitempty"`
	L10n         map[string]registry.PackageL10n `json:"l10n,omitempty"`
	ActivePreset string                          `json:"activePreset"`
	HasPresets   bool                            `json:"hasPresets"`
	HasWhen      bool                            `json:"hasWhen,omitempty"`
	Presets      []mpvconf.ShaderPreset          `json:"presets,omitempty"`
}

type builtinPkgMeta struct {
	name string
	l10n map[string]registry.PackageL10n
}

var (
	builtinMetaOnce sync.Once
	builtinMetaByID map[string]builtinPkgMeta
)

func lookupBuiltinPackageMeta(pkgID string) (builtinPkgMeta, bool) {
	builtinMetaOnce.Do(func() {
		idx := registry.BuiltinPreviewIndex()
		m := make(map[string]builtinPkgMeta, len(idx.Packages))
		for _, p := range idx.Packages {
			m[p.ID] = builtinPkgMeta{
				name: strings.TrimSpace(p.Name),
				l10n: p.L10n,
			}
		}
		builtinMetaByID = m
	})
	meta, ok := builtinMetaByID[pkgID]
	return meta, ok
}

func clonePackageL10nMap(src map[string]registry.PackageL10n) map[string]registry.PackageL10n {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]registry.PackageL10n, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func shaderPackageHasWhen(lp registry.LockedPackage) bool {
	for _, s := range lp.Shaders {
		if s.When != nil {
			return true
		}
	}
	for _, p := range lp.ShaderPresets {
		if p.When != nil {
			return true
		}
		for _, s := range p.Shaders {
			if s.When != nil {
				return true
			}
		}
	}
	return false
}

func resolveShaderPackageMeta(id string, lp registry.LockedPackage) (string, map[string]registry.PackageL10n) {
	name := strings.TrimSpace(lp.Name)
	l10n := clonePackageL10nMap(lp.L10n)
	if name != "" && len(l10n) > 0 {
		return name, l10n
	}
	meta, ok := lookupBuiltinPackageMeta(id)
	if !ok {
		return name, l10n
	}
	if name == "" {
		name = meta.name
	}
	if len(l10n) == 0 && len(meta.l10n) > 0 {
		l10n = clonePackageL10nMap(meta.l10n)
	}
	return name, l10n
}

func buildShaderPackagesSummary(lf registry.Lockfile, sp registry.ShaderPresetsStore) []shaderPackageSummary {
	var ids []string
	for id, lp := range lf.Packages {
		if lp.Status == "enabled" && (len(lp.Shaders) > 0 || len(lp.ShaderPresets) > 0) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]shaderPackageSummary, 0, len(ids))
	for _, id := range ids {
		lp := lf.Packages[id]
		_, activeID := registry.EffectiveShadersForPackage(lp, sp)
		name, l10n := resolveShaderPackageMeta(id, lp)
		out = append(out, shaderPackageSummary{
			PackageID:    id,
			Name:         name,
			L10n:         l10n,
			ActivePreset: activeID,
			HasPresets:   len(lp.ShaderPresets) > 0,
			HasWhen:      shaderPackageHasWhen(lp),
			Presets:      lp.ShaderPresets,
		})
	}
	return out
}

func computeLiveShaderPathsForHeight(lf registry.Lockfile, sp registry.ShaderPresetsStore, videoHeight int) []string {
	type taggedShader struct {
		pkgID string
		entry mpvconf.ShaderEntry
	}
	var ids []string
	for id, lp := range lf.Packages {
		if lp.Status == "enabled" {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	var active []taggedShader
	for _, id := range ids {
		lp := lf.Packages[id]
		entries, _ := registry.EffectiveShadersForPackage(lp, sp)
		for _, e := range entries {
			if e.When != nil {
				if videoHeight <= 0 {
					continue
				}
				if e.When.MinHeight > 0 && videoHeight < e.When.MinHeight {
					continue
				}
				if e.When.MaxHeight > 0 && videoHeight > e.When.MaxHeight {
					continue
				}
			}
			active = append(active, taggedShader{pkgID: id, entry: e})
		}
	}
	sort.SliceStable(active, func(i, j int) bool {
		ri := mpvconf.ShaderStageRank(active[i].entry.Stage)
		rj := mpvconf.ShaderStageRank(active[j].entry.Stage)
		if ri != rj {
			return ri < rj
		}
		if active[i].entry.Order != active[j].entry.Order {
			return active[i].entry.Order < active[j].entry.Order
		}
		if active[i].pkgID != active[j].pkgID {
			return active[i].pkgID < active[j].pkgID
		}
		return active[i].entry.Path < active[j].entry.Path
	})
	paths := make([]string, 0, len(active))
	seen := make(map[string]bool, len(active))
	for _, item := range active {
		if !seen[item.entry.Path] {
			seen[item.entry.Path] = true
			paths = append(paths, item.entry.Path)
		}
	}
	return paths
}

func pushShadersToMpvWindow(ctx context.Context, mpvSocket string, lf registry.Lockfile, sp registry.ShaderPresetsStore) (int, []string, error) {
	if strings.TrimSpace(mpvSocket) == "" {
		return 0, nil, errors.New("mpv window has no IPC socket")
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	client, err := mpvipc.Connect(cctx, mpvSocket)
	if err != nil {
		return 0, nil, err
	}
	defer client.Close()

	hFloat, _ := client.GetPropertyFloat(cctx, "height")
	videoHeight := int(hFloat)
	paths := computeLiveShaderPathsForHeight(lf, sp, videoHeight)
	if err := client.SetProperty(cctx, "glsl-shaders", paths); err != nil {
		return videoHeight, nil, err
	}
	return videoHeight, paths, nil
}

func (s *Server) effectiveCompanionShaderStore(windowID, configDir string) registry.ShaderPresetsStore {
	base := registry.LoadShaderPresets(configDir)
	s.sessionShadersMu.Lock()
	defer s.sessionShadersMu.Unlock()
	if ov, ok := s.sessionShaders[windowID]; ok {
		for k, v := range ov {
			base.Active[k] = v
		}
	}
	return base
}

func (s *Server) pruneSessionShaders(liveWins []runtimehub.WindowGroup) {
	s.sessionShadersMu.Lock()
	defer s.sessionShadersMu.Unlock()
	if len(s.sessionShaders) == 0 {
		return
	}
	live := make(map[string]bool, len(liveWins))
	for _, w := range liveWins {
		live[w.WindowID] = true
	}
	for winID := range s.sessionShaders {
		if !live[winID] {
			delete(s.sessionShaders, winID)
		}
	}
}

func (s *Server) deleteSessionShadersForWindow(windowID string) {
	s.sessionShadersMu.Lock()
	delete(s.sessionShaders, windowID)
	s.sessionShadersMu.Unlock()
}

func (s *Server) handleCompanionInstance(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/companion/instances/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	windowID := parts[0]
	sub := parts[1]
	isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead

	s.companionGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		switch {
		// Window-level /state & /playback ALWAYS go directly to mpvSocket (never delegated to a single plugin!)
		case sub == "state" && r.Method == http.MethodGet:
			s.handleCompanionWindowState(w, r, windowID)
		case sub == "playback" && r.Method == http.MethodPost:
			s.handleCompanionWindowPlayback(w, r, windowID)
		// Native Picture Shader Preset hot-switch (session-only mpv IPC, ZERO disk writes on Companion plane!)
		case sub == "shaders" && r.Method == http.MethodGet:
			s.handleCompanionShadersGet(w, r, windowID)
		case sub == "shaders" && r.Method == http.MethodPost:
			s.handleCompanionShadersPost(w, r, windowID)
		// Per-extension isolated Companion proxy: /api/companion/instances/{winId}/ext/{ns}/{slug}/ext/v1/companion/...
		case strings.HasPrefix(sub, "ext/"):
			s.handleCompanionExtProxy(w, r, windowID, sub, isWrite)
		default:
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		}
	}, isWrite)(w, r)
}

func (s *Server) handleCompanionWindowState(w http.ResponseWriter, r *http.Request, windowID string) {
	win, err := s.rtIndex.FindWindow(r.Context(), windowID)
	if err != nil {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		return
	}
	st, serr := readMpvWindowState(r.Context(), *win)
	if serr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": serr.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, st)
}

func (s *Server) handleCompanionWindowPlayback(w http.ResponseWriter, r *http.Request, windowID string) {
	win, err := s.rtIndex.FindWindow(r.Context(), windowID)
	if err != nil {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		return
	}
	body, rerr := io.ReadAll(io.LimitReader(r.Body, 8192))
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
		return
	}
	st, code, perr := execMpvWindowPlayback(r.Context(), *win, body)
	if perr != nil {
		writeJSONResp(w, code, map[string]string{"error": perr.Error()})
		return
	}
	if code != http.StatusOK {
		writeJSONResp(w, code, map[string]string{"error": "unsupported_playback_action"})
		return
	}
	writeJSONResp(w, http.StatusOK, st)
}

func (s *Server) handleCompanionShadersGet(w http.ResponseWriter, r *http.Request, windowID string) {
	win, err := s.rtIndex.FindWindow(r.Context(), windowID)
	if err != nil {
		s.deleteSessionShadersForWindow(windowID)
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		return
	}
	cfgDir := s.resolveConfigDirForWindow(win, nil)
	lf := registry.LoadLockfile(cfgDir)
	sp := s.effectiveCompanionShaderStore(win.WindowID, cfgDir)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"windowId": win.WindowID,
		"packages": buildShaderPackagesSummary(lf, sp),
	})
}

func (s *Server) handleCompanionShadersPost(w http.ResponseWriter, r *http.Request, windowID string) {
	win, err := s.rtIndex.FindWindow(r.Context(), windowID)
	if err != nil {
		s.deleteSessionShadersForWindow(windowID)
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		return
	}
	var req struct {
		PackageID string `json:"packageId"`
		PresetID  string `json:"presetId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	pkgID := strings.TrimSpace(req.PackageID)
	presetID := strings.TrimSpace(req.PresetID)
	cfgDir := s.resolveConfigDirForWindow(win, nil)
	lf := registry.LoadLockfile(cfgDir)
	lp, exists := lf.Packages[pkgID]
	if !exists || lp.Status != "enabled" || (len(lp.Shaders) == 0 && len(lp.ShaderPresets) == 0) {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "shader_package_not_found"})
		return
	}
	if !isValidPresetForLockedPackage(lp, presetID) {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_shader_preset"})
		return
	}

	sp := s.effectiveCompanionShaderStore(win.WindowID, cfgDir)
	if sp.Active == nil {
		sp.Active = make(map[string]string)
	}
	sp.Active[pkgID] = presetID
	videoH, appliedPaths, perr := pushShadersToMpvWindow(r.Context(), win.MpvSocket, lf, sp)
	if perr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": perr.Error()})
		return
	}

	s.sessionShadersMu.Lock()
	if s.sessionShaders == nil {
		s.sessionShaders = make(map[string]map[string]string)
	}
	if s.sessionShaders[win.WindowID] == nil {
		s.sessionShaders[win.WindowID] = make(map[string]string)
	}
	s.sessionShaders[win.WindowID][pkgID] = presetID
	s.sessionShadersMu.Unlock()

	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":          true,
		"windowId":    win.WindowID,
		"videoHeight": videoH,
		"applied":     len(appliedPaths),
		"packages":    buildShaderPackagesSummary(lf, sp),
	})
}

func (s *Server) handleCompanionExtProxy(w http.ResponseWriter, r *http.Request, windowID, sub string, isWrite bool) {
	extParts := strings.SplitN(strings.TrimPrefix(sub, "ext/"), "/", 3)
	if len(extParts) < 3 || extParts[0] == "" || extParts[1] == "" || extParts[2] == "" {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	pluginID := extParts[0] + "/" + extParts[1]
	targetPath := "/" + extParts[2]
	win, bound, err := s.rtIndex.FindWindowExtension(r.Context(), windowID, pluginID)
	if err != nil {
		if win == nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		} else {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "extension_not_found"})
		}
		return
	}
	if !isCompanionRouteAllowed(r.Method, targetPath, bound.Decl) {
		writeJSONResp(w, http.StatusForbidden, map[string]string{"error": "route_not_allowed_in_companion"})
		return
	}
	var body []byte
	if isWrite {
		var rerr error
		body, rerr = io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if rerr != nil {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
			return
		}
	}
	rpcPath := targetPath
	if r.URL.RawQuery != "" {
		rpcPath += "?" + r.URL.RawQuery
	}
	status, raw, rerr := s.doExtRPC(r.Context(), bound.Service, pluginID, s.requestLocale(r), r.Method, rpcPath, body)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
		return
	}
	writeRawJSONProxy(w, status, raw)
}

func isValidPresetForLockedPackage(lp registry.LockedPackage, presetID string) bool {
	if presetID == "off" {
		return true
	}
	if len(lp.ShaderPresets) > 0 {
		for _, p := range lp.ShaderPresets {
			if p.ID == presetID {
				return true
			}
		}
		return false
	}
	return presetID == "default"
}
