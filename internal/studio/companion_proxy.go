package studio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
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
		wins, err := runtimehub.ListWindows(r.Context(), s.runtimeDir)
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pub := make([]runtimehub.CompanionPublicInstance, 0, len(wins))
		for _, win := range wins {
			pub = append(pub, win.ToCompanionPublic())
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"instances": pub})
	}, false))

	// Per-window direct mpv IPC playback/state & per-extension isolated Companion routes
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
			win, err := runtimehub.FindWindow(r.Context(), s.runtimeDir, windowID)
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

		case sub == "playback" && r.Method == http.MethodPost:
			win, err := runtimehub.FindWindow(r.Context(), s.runtimeDir, windowID)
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

		// Per-extension isolated Companion proxy: /api/companion/instances/{winId}/ext/{ns}/{slug}/ext/v1/companion/...
		case strings.HasPrefix(sub, "ext/"):
			extParts := strings.SplitN(strings.TrimPrefix(sub, "ext/"), "/", 3)
			if len(extParts) < 3 || extParts[0] == "" || extParts[1] == "" || extParts[2] == "" {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
				return
			}
			pluginID := extParts[0] + "/" + extParts[1]
			targetPath := "/" + extParts[2]
			win, bound, err := runtimehub.FindWindowExtension(r.Context(), s.runtimeDir, windowID, pluginID)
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
			status, raw, rerr := doInstanceRPC(r.Context(), bound.Service, r.Method, rpcPath, body)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		default:
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		}
	}, isWrite)(w, r)
}
