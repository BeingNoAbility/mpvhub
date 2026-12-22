package studio

import (
	"io"
	"net/http"
	"strings"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/runtimehub"
)

func isCompanionRouteAllowed(method, endpoint string, allowed []string) bool {
	for _, rule := range allowed {
		parts := strings.SplitN(strings.TrimSpace(rule), " ", 2)
		if len(parts) != 2 {
			continue
		}
		if !strings.EqualFold(parts[0], method) {
			continue
		}
		pat := parts[1]
		if strings.HasSuffix(pat, "/*") {
			prefix := strings.TrimSuffix(pat, "*")
			if strings.HasPrefix(endpoint, prefix) && len(endpoint) > len(prefix) && !strings.Contains(endpoint[len(prefix):], "/") {
				return true
			}
		} else if endpoint == pat {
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

	// Neutral multi-window instance discovery
	mux.HandleFunc("/api/companion/instances", s.companionGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
			return
		}
		live, err := runtimehub.ListLive(r.Context(), s.runtimeDir)
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		pub := make([]runtimehub.PublicInstance, 0, len(live))
		for _, inst := range live {
			pub = append(pub, inst.ToPublic())
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"instances": pub})
	}, false))

	// Per-instance neutral state/playback & whitelisted data-driven extension routes
	mux.HandleFunc("/api/companion/instances/", s.handleCompanionInstance)

	// Static SPA routes for mobile Companion UI
	mux.HandleFunc("/", s.serveCompanionStatic)

	return s.companionGuard.Middleware(mux)
}

func (s *Server) handleCompanionInstance(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/api/companion/instances/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}
	instanceID := parts[0]
	sub := parts[1]
	isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead

	s.companionGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		rec, err := runtimehub.FindLive(r.Context(), s.runtimeDir, instanceID)
		if err != nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
			return
		}

		switch {
		case sub == "state" && r.Method == http.MethodGet:
			status, raw, rerr := doInstanceRPC(r.Context(), *rec, http.MethodGet, "/v1/state?scope=companion", nil)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		case sub == "playback" && r.Method == http.MethodPost:
			body, rerr := io.ReadAll(io.LimitReader(r.Body, 8192))
			if rerr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
				return
			}
			status, raw, rerr := doInstanceRPC(r.Context(), *rec, http.MethodPost, "/v1/playback", body)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		case strings.HasPrefix(sub, "ext/"):
			extParts := strings.SplitN(strings.TrimPrefix(sub, "ext/"), "/", 3)
			if len(extParts) < 3 || extParts[0] == "" || extParts[1] == "" || extParts[2] == "" {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
				return
			}
			pluginID := extParts[0] + "/" + extParts[1]
			targetPath := "/" + extParts[2]
			ext, found := findExtension(rec, pluginID)
			if !found {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "extension_not_found"})
				return
			}
			// Strictly enforce extension's Companion whitelist; physically never permits config save/reload.
			if !isCompanionRouteAllowed(r.Method, targetPath, ext.AllowedCompanionRoutes) {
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
			status, raw, rerr := doInstanceRPC(r.Context(), *rec, r.Method, rpcPath, body)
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
