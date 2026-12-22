package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func writeJSONResp(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func findExtension(rec *runtimehub.InstanceRecord, pluginID string) (*runtimehub.ExtensionDecl, bool) {
	for i := range rec.Extensions {
		if rec.Extensions[i].PluginID == pluginID {
			return &rec.Extensions[i], true
		}
	}
	return nil, false
}

func doInstanceRPC(ctx context.Context, rec runtimehub.InstanceRecord, method, pathWithQuery string, body []byte) (int, []byte, error) {
	client := runtimehub.NewRPCClient(rec, 12*time.Second)
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, runtimehub.RPCBaseURL(rec)+pathWithQuery, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if rec.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+rec.RPCSecret)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	return resp.StatusCode, raw, err
}

func isSafeRPCEndpoint(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\r\n#?\\%") || strings.Contains(p, "..") {
		return false
	}
	return path.Clean(p) == p
}

// parseExtPath parses "/api/admin/ext/<instanceId>/<ns>/<slug>/<action>" cleanly.
func parseExtPath(fullPath, prefix string) (instanceID, pluginID, rest string, ok bool) {
	trimmed := strings.TrimPrefix(fullPath, prefix)
	parts := strings.SplitN(trimmed, "/", 4)
	if len(parts) < 4 || parts[0] == "" || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1] + "/" + parts[2], parts[3], true
}

// handleAdminExt is a 100% plugin-neutral extension proxy:
// - GET  /api/admin/ext/{instanceId}/{ns}/{slug}/schema -> proxies extension schema + attaches CAS revision
// - POST /api/admin/ext/{instanceId}/{ns}/{slug}/tune   -> proxies live in-memory tuning (zero disk writes)
// - POST /api/admin/ext/{instanceId}/{ns}/{slug}/save   -> delegates validation to /v1/config/validate,
//                                                          runs CAS + snapshot + atomic write, broadcasts reload
func (s *Server) handleAdminExt(w http.ResponseWriter, r *http.Request) {
	instanceID, pluginID, action, ok := parseExtPath(r.URL.Path, "/api/admin/ext/")
	if !ok {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}

	isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead
	s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		rec, err := runtimehub.FindLive(r.Context(), s.runtimeDir, instanceID)
		if err != nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_not_found"})
			return
		}
		ext, found := findExtension(rec, pluginID)
		if !found {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "extension_not_found"})
			return
		}

		switch action {
		case "schema":
			if r.Method != http.MethodGet {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			if ext.AdminSchemaEndpoint == "" || !isSafeRPCEndpoint(ext.AdminSchemaEndpoint) {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "schema_unsupported"})
				return
			}
			status, raw, rerr := doInstanceRPC(r.Context(), *rec, http.MethodGet, ext.AdminSchemaEndpoint, nil)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			var schemaObj map[string]any
			if json.Unmarshal(raw, &schemaObj) == nil && ext.ConfigFile != "" {
				cfgDir := s.resolveConfigDirForInstance(rec)
				if cfgPath, perr := ResolveSafeScriptOptsPath(cfgDir, ext.ConfigFile); perr == nil {
					if _, rev, revErr := ReadFileWithRevision(cfgPath); revErr == nil {
						schemaObj["fileRevision"] = rev
						schemaObj["resolvedConfigPath"] = cfgPath
						writeJSONResp(w, status, schemaObj)
						return
					}
				}
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		case "tune":
			if r.Method != http.MethodPost {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			if ext.AdminSchemaEndpoint == "" || !isSafeRPCEndpoint(ext.AdminSchemaEndpoint) {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tune_unsupported"})
				return
			}
			body, rerr := io.ReadAll(io.LimitReader(r.Body, 128*1024))
			if rerr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
				return
			}
			// NEVER trust a client-supplied endpoint; always resolve tuneEndpoint from the plugin's own schema!
			targetEndpoint := ""
			if st, sraw, serr := doInstanceRPC(r.Context(), *rec, http.MethodGet, ext.AdminSchemaEndpoint, nil); serr == nil && st == http.StatusOK {
				var m struct {
					TuneEndpoint string `json:"tuneEndpoint"`
				}
				if json.Unmarshal(sraw, &m) == nil && strings.HasPrefix(m.TuneEndpoint, "/v1/ext/") && isSafeRPCEndpoint(m.TuneEndpoint) {
					targetEndpoint = m.TuneEndpoint
				}
			}
			if targetEndpoint == "" {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_tune_endpoint"})
				return
			}
			payload := body
			var wrapped struct {
				Patch json.RawMessage `json:"patch"`
			}
			if json.Unmarshal(body, &wrapped) == nil && len(wrapped.Patch) > 0 {
				payload = wrapped.Patch
			}
			status, raw, rerr := doInstanceRPC(r.Context(), *rec, http.MethodPost, targetEndpoint, payload)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		case "save":
			if r.Method != http.MethodPost {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			s.handleAdminExtSave(w, r, rec, ext)

		default:
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "unknown_ext_action"})
		}
	}, isWrite)(w, r)
}

func (s *Server) handleAdminExtSave(w http.ResponseWriter, r *http.Request, rec *runtimehub.InstanceRecord, ext *runtimehub.ExtensionDecl) {
	if ext.ConfigFile == "" || ext.AdminValidateEndpoint == "" || !isSafeRPCEndpoint(ext.AdminValidateEndpoint) {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "extension_save_unsupported"})
		return
	}
	var req struct {
		Values           json.RawMessage `json:"values"`
		ExpectedRevision *FileRevision   `json:"expectedRevision,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if len(req.Values) == 0 {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_values"})
		return
	}

	cfgDir := s.resolveConfigDirForInstance(rec)
	targetPath, err := ResolveSafeScriptOptsPath(cfgDir, ext.ConfigFile)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	// Delegate domain validation to plugin local RPC (zero hardcoded plugin schema in Studio).
	valStatus, valRaw, verr := doInstanceRPC(r.Context(), *rec, http.MethodPost, ext.AdminValidateEndpoint, req.Values)
	if verr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("plugin validation failed: %v", verr)})
		return
	}
	var valResp struct {
		Valid      bool            `json:"valid"`
		Error      string          `json:"error,omitempty"`
		Errors     []string        `json:"errors,omitempty"`
		Normalized json.RawMessage `json:"normalized"`
	}
	if err := json.Unmarshal(valRaw, &valResp); err != nil || valStatus != http.StatusOK || !valResp.Valid {
		writeJSONResp(w, http.StatusBadRequest, map[string]any{
			"error":  valResp.Error,
			"errors": valResp.Errors,
		})
		return
	}
	finalBytes := append([]byte(nil), valResp.Normalized...)
	if len(finalBytes) == 0 {
		finalBytes = req.Values
	}
	if finalBytes[len(finalBytes)-1] != '\n' {
		finalBytes = append(finalBytes, '\n')
	}

	s.writeMu.Lock()
	snapRoot := filepath.Join(cfgDir, ".mpvhub", "snapshots")
	nextRev, conflict, werr := AtomicWriteWithCAS(cfgDir, targetPath, snapRoot, finalBytes, req.ExpectedRevision)
	s.writeMu.Unlock()
	if conflict != nil {
		writeJSONResp(w, http.StatusConflict, conflict)
		return
	}
	if werr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
		return
	}

	// Broadcast reload to all live instances declaring this pluginId.
	if ext.AdminReloadEndpoint != "" && isSafeRPCEndpoint(ext.AdminReloadEndpoint) {
		reloadPayload, _ := json.Marshal(map[string]string{"configPath": targetPath})
		if live, lerr := runtimehub.ListLive(r.Context(), s.runtimeDir); lerr == nil {
			for _, inst := range live {
				if _, has := findExtension(&inst, ext.PluginID); has {
					_, _, _ = doInstanceRPC(r.Context(), inst, http.MethodPost, ext.AdminReloadEndpoint, reloadPayload)
				}
			}
		}
	}

	s.adminSSE.Publish("config.saved", map[string]any{
		"pluginId": ext.PluginID,
		"path":     targetPath,
		"revision": nextRev,
	})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":           true,
		"path":         targetPath,
		"fileRevision": nextRev,
	})
}

func (s *Server) resolveConfigDirForInstance(rec *runtimehub.InstanceRecord) string {
	if rec != nil && strings.TrimSpace(rec.MpvConfigDir) != "" {
		return strings.TrimSpace(rec.MpvConfigDir)
	}
	if strings.TrimSpace(s.mpvConfigDir) != "" {
		return strings.TrimSpace(s.mpvConfigDir)
	}
	return mpvenv.Discover("", "").ConfigDir
}
