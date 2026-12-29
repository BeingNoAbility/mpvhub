package studio

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	luabridge "github.com/BeingNoAbility/mpvhub/lua"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
)

func (s *Server) registerSettingsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/settings", s.adminGuard.RequireAuth(s.handleAdminSettings, false))
	mux.HandleFunc("/api/admin/locale", s.adminGuard.RequireAuth(s.handleAdminLocale, true))
	mux.HandleFunc("/api/admin/ui-prefs", s.adminGuard.RequireAuth(s.handleAdminUIPrefs, true))
	mux.HandleFunc("/api/admin/settings/pick-path", s.adminGuard.RequireAuth(s.handleAdminPickPath, true))
	mux.HandleFunc("/api/admin/settings/test-network", s.adminGuard.RequireAuth(s.handleAdminTestNetwork, true))
	mux.HandleFunc("/api/admin/settings/clear-cache", s.adminGuard.RequireAuth(s.handleAdminClearCache, true))
	mux.HandleFunc("/api/admin/env/install-mpv", s.adminGuard.RequireAuth(s.handleAdminInstallMpv, true))
	mux.HandleFunc("/api/admin/shutdown", s.adminGuard.RequireAuth(s.handleAdminShutdown, true))
}

func (s *Server) getSettings() settings.Settings {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.appSettings
}

func (s *Server) applySettings(st settings.Settings) {
	s.settingsMu.Lock()
	s.appSettings = st
	s.settingsMu.Unlock()

	registry.SetNetworkConfig(registry.NetworkConfig{
		ProxyMode:    st.ProxyMode,
		ProxyURL:     st.ProxyURL,
		GithubMirror: st.GithubMirror,
	})
	if s.idleCtrl != nil && !s.noIdleExit {
		dur, disabled := st.EffectiveIdleTimeout()
		s.idleCtrl.UpdateConfig(dur, disabled)
	}
}

func buildCachePayload() map[string]any {
	entries, totalBytes, newest := registry.CacheSummary()
	return map[string]any{
		"entries":         entries,
		"totalBytes":      totalBytes,
		"newestFetchedAt": newest,
	}
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		env, caps := s.resolveEnvAndCaps(r.Context())
		p, _ := settings.Path()
		sanitized, hasAuth := settings.SanitizeForClient(s.getSettings())
		writeJSONResp(w, http.StatusOK, map[string]any{
			"settings":            sanitized,
			"proxyHasAuth":        hasAuth,
			"settingsPath":        p,
			"env":                 env,
			"capabilities":        caps,
			"bridge":              mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua),
			"systemProxyDetected": registry.DetectSystemProxySummary(),
			"cache":               buildCachePayload(),
			"idleExitCliDisabled": s.noIdleExit,
		})

	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				SchemaVersion  int     `json:"schemaVersion"`
				Locale         string  `json:"locale,omitempty"`
				UIMode         *string `json:"uiMode,omitempty"`
				Theme          *string `json:"theme,omitempty"`
				OnboardingDone *bool   `json:"onboardingDone,omitempty"`
				MpvBin         string  `json:"mpvBin,omitempty"`
				MpvConfigDir   string  `json:"mpvConfigDir,omitempty"`
				ProxyMode      string  `json:"proxyMode"`
				ProxyURL       string  `json:"proxyUrl,omitempty"`
				GithubMirror   string  `json:"githubMirror,omitempty"`
				AutoExitOnIdle *bool   `json:"autoExitOnIdle,omitempty"`
				IdleExitSec    int     `json:"idleExitSec"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
				return
			}
			// Preserve stored proxy credentials, locale, and UI preferences when client omits them.
			curSettings := s.getSettings()
			incoming := settings.Settings{
				SchemaVersion:  req.SchemaVersion,
				Locale:         req.Locale,
				UIMode:         curSettings.UIMode,
				Theme:          curSettings.Theme,
				OnboardingDone: curSettings.OnboardingDone,
				MpvBin:         req.MpvBin,
				MpvConfigDir:   req.MpvConfigDir,
				ProxyMode:      req.ProxyMode,
				ProxyURL:       req.ProxyURL,
				GithubMirror:   req.GithubMirror,
				AutoExitOnIdle: req.AutoExitOnIdle,
				IdleExitSec:    req.IdleExitSec,
			}
			if strings.TrimSpace(incoming.Locale) == "" {
				incoming.Locale = curSettings.Locale
			}
			if req.UIMode != nil {
				incoming.UIMode = *req.UIMode
			}
			if req.Theme != nil {
				incoming.Theme = *req.Theme
			}
			if req.OnboardingDone != nil {
				incoming.OnboardingDone = *req.OnboardingDone
			}
			merged := settings.MergePreservingProxySecret(incoming, curSettings)
			mpvBinChanged := strings.TrimSpace(merged.MpvBin) != strings.TrimSpace(curSettings.MpvBin)
			valOpts := settings.ValidateOptions{CheckMpvBinExists: mpvBinChanged}
			validated, verr := settings.ValidateWithOptions(merged, valOpts)
			if verr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": verr.Error()})
				return
			}
			// Before persisting a newly specified mpvBin, verify it is genuinely an mpv executable (--version).
			if validated.MpvBin != "" && mpvBinChanged {
				if _, perr := mpvenv.VerifyMpvExecutable(r.Context(), validated.MpvBin); perr != nil {
					writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
					return
				}
			}

			s.writeMu.Lock()
			saved, err := settings.SaveWithOptions(validated, valOpts)
			s.writeMu.Unlock()
			if err != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			s.applySettings(saved)
			if s.offlineExt != nil && strings.TrimSpace(saved.MpvConfigDir) != strings.TrimSpace(curSettings.MpvConfigDir) {
				s.offlineExt.StopAll()
			}
			env, caps := s.resolveEnvAndCaps(r.Context())
			if saved.Locale != "" && saved.Locale != curSettings.Locale {
				s.writeMu.Lock()
				_ = mpvconf.SetBridgeLocale(env.ConfigDir, saved.Locale)
				s.writeMu.Unlock()
				_ = s.broadcastLocaleToMpv(r.Context(), env.ConfigDir, saved.Locale)
			}
			bridge := mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua)
			p, _ := settings.Path()
			sanitized, hasAuth := settings.SanitizeForClient(saved)
			payload := map[string]any{
				"ok":                  true,
				"settings":            sanitized,
				"proxyHasAuth":        hasAuth,
				"settingsPath":        p,
				"env":                 env,
				"capabilities":        caps,
				"bridge":              bridge,
				"systemProxyDetected": registry.DetectSystemProxySummary(),
				"cache":               buildCachePayload(),
				"idleExitCliDisabled": s.noIdleExit,
			}
			s.adminSSE.Publish("settings.changed", map[string]any{
				"env":          env,
				"capabilities": caps,
				"bridge":       bridge,
				"mpvConfigDir": env.ConfigDir,
				"locale":       saved.Locale,
				"uiPrefs":      saved.UIPrefs(),
			})
			writeJSONResp(w, http.StatusOK, payload)
		}, true)(w, r)

	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func (s *Server) handleAdminLocale(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Locale string `json:"locale"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	normLoc, err := settings.ValidateLocale(req.Locale)
	if err != nil || normLoc == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_locale"})
		return
	}

	s.writeMu.Lock()
	next := s.getSettings()
	next.Locale = normLoc
	saved, serr := settings.SaveWithOptions(next, settings.ValidateOptions{CheckMpvBinExists: false})
	s.writeMu.Unlock()
	if serr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
		return
	}
	s.applySettings(saved)

	env, _ := s.resolveEnvAndCaps(r.Context())
	s.writeMu.Lock()
	_ = mpvconf.SetBridgeLocale(env.ConfigDir, normLoc)
	s.writeMu.Unlock()

	liveUpdated := s.broadcastLocaleToMpv(r.Context(), env.ConfigDir, normLoc)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"locale":             normLoc,
		"liveUpdatedWindows": liveUpdated,
	})
}

func (s *Server) handleAdminUIPrefs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		UIMode         *string `json:"uiMode,omitempty"`
		Theme          *string `json:"theme,omitempty"`
		OnboardingDone *bool   `json:"onboardingDone,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	s.writeMu.Lock()
	next := s.getSettings()
	if req.UIMode != nil {
		v, err := settings.ValidateUIMode(*req.UIMode)
		if err != nil {
			s.writeMu.Unlock()
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		next.UIMode = v
	}
	if req.Theme != nil {
		v, err := settings.ValidateTheme(*req.Theme)
		if err != nil {
			s.writeMu.Unlock()
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		next.Theme = v
	}
	if req.OnboardingDone != nil {
		next.OnboardingDone = *req.OnboardingDone
	}
	saved, err := settings.SaveWithOptions(next, settings.ValidateOptions{CheckMpvBinExists: false})
	s.writeMu.Unlock()
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.applySettings(saved)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":      true,
		"uiPrefs": saved.UIPrefs(),
	})
}

func (s *Server) handleAdminPickPath(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Kind string `json:"kind"` // mpv-bin | config-dir
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	kind := strings.TrimSpace(req.Kind)
	if kind != "mpv-bin" && kind != "config-dir" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_kind"})
		return
	}
	if !mpvenv.IsPickerSupported() {
		writeJSONResp(w, http.StatusNotImplemented, map[string]string{"error": "picker_unsupported"})
		return
	}
	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	picked, cancelled, err := mpvenv.PickPath(r.Context(), kind)
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	resp := map[string]any{
		"path":      picked,
		"cancelled": cancelled,
	}
	if !cancelled && kind == "mpv-bin" && picked != "" {
		if suggested := mpvenv.SuggestPortableConfigDir(picked); suggested != "" {
			resp["suggestedConfigDir"] = suggested
		}
	}
	writeJSONResp(w, http.StatusOK, resp)
}

func (s *Server) handleAdminTestNetwork(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		ProxyMode    string `json:"proxyMode"`
		ProxyURL     string `json:"proxyUrl"`
		GithubMirror string `json:"githubMirror"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	// Validate draft network fields cleanly (preserving stored proxy credentials if masked placeholder unchanged).
	cur := s.getSettings()
	draft := settings.MergePreservingProxySecret(settings.Settings{
		MpvBin:         cur.MpvBin,
		MpvConfigDir:   cur.MpvConfigDir,
		ProxyMode:      req.ProxyMode,
		ProxyURL:       req.ProxyURL,
		GithubMirror:   req.GithubMirror,
		AutoExitOnIdle: cur.AutoExitOnIdle,
		IdleExitSec:    cur.IdleExitSec,
	}, cur)
	validated, err := settings.ValidateWithOptions(draft, settings.ValidateOptions{CheckMpvBinExists: false})
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	netCfg := registry.NetworkConfig{
		ProxyMode:    validated.ProxyMode,
		ProxyURL:     validated.ProxyURL,
		GithubMirror: validated.GithubMirror,
	}
	latency, proxyUsed, resolvedURL, err := registry.TestConnectivity(r.Context(), netCfg)
	if err != nil {
		writeJSONResp(w, http.StatusOK, map[string]any{
			"ok":          false,
			"latencyMs":   latency,
			"proxyUsed":   proxyUsed,
			"resolvedUrl": resolvedURL,
			"error":       err.Error(),
		})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":          true,
		"latencyMs":   latency,
		"proxyUsed":   proxyUsed,
		"resolvedUrl": resolvedURL,
	})
}

func (s *Server) handleAdminClearCache(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if err := registry.ClearIndexCache(); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":    true,
		"cache": buildCachePayload(),
	})
}

func (s *Server) handleAdminInstallMpv(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	out, err := mpvenv.RunGuidedMpvInstall(r.Context())
	env, caps := s.resolveEnvAndCaps(r.Context())
	bridge := mpvconf.InspectBridge(env.ConfigDir, luabridge.MpvhubLua)
	if err != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
			"ok":           false,
			"error":        err.Error(),
			"output":       out,
			"env":          env,
			"capabilities": caps,
			"bridge":       bridge,
		})
		return
	}
	s.adminSSE.Publish("settings.changed", map[string]any{
		"env":          env,
		"capabilities": caps,
		"bridge":       bridge,
		"mpvConfigDir": env.ConfigDir,
	})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":           true,
		"output":       out,
		"env":          env,
		"capabilities": caps,
		"bridge":       bridge,
	})
}

func (s *Server) handleAdminShutdown(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	s.triggerGracefulShutdown("user_requested")
	writeJSONResp(w, http.StatusOK, map[string]any{"ok": true, "shuttingDown": true})
}

func (s *Server) triggerGracefulShutdown(reason string) {
	if s.adminSSE != nil {
		s.adminSSE.Publish("server.shutdown", map[string]any{"reason": reason})
	}
	if s.companionSSE != nil {
		s.companionSSE.Publish("server.shutdown", map[string]any{"reason": reason})
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		if s.cancelRun != nil {
			s.cancelRun()
		}
	}()
}
