package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func writeJSONResp(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func doInstanceRPC(ctx context.Context, rec runtimehub.InstanceRecord, method, pathWithQuery string, body []byte) (int, []byte, error) {
	if err := runtimehub.ValidateRPCTransport(rec.RPCNetwork, rec.RPCAddr, rec.RPCSecret); err != nil {
		return 0, nil, err
	}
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

// parseExtPath parses "/api/admin/ext/<windowId>/<ns>/<slug>/<action>" cleanly.
func parseExtPath(fullPath, prefix string) (windowID, pluginID, rest string, ok bool) {
	trimmed := strings.TrimPrefix(fullPath, prefix)
	parts := strings.SplitN(trimmed, "/", 4)
	if len(parts) < 4 || parts[0] == "" || parts[1] == "" || parts[2] == "" || parts[3] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1] + "/" + parts[2], parts[3], true
}

// handleAdminExt is a 100% plugin-neutral ext-v1 Admin extension proxy routing by (windowId, pluginId)
// to the exact hosting extension process using fixed canonical /ext/v1/admin/* endpoints:
//   - GET  /api/admin/ext/{winId}/{ns}/{slug}/schema -> GET  /ext/v1/admin/schema
//   - POST /api/admin/ext/{winId}/{ns}/{slug}/tune   -> POST /ext/v1/admin/tune   (single RPC, flat JSON)
//   - POST /api/admin/ext/{winId}/{ns}/{slug}/action -> POST /ext/v1/admin/action ({actionId, draftValues?})
//   - POST /api/admin/ext/{winId}/{ns}/{slug}/save   -> POST /ext/v1/admin/validate -> CAS+snapshot+atomic write -> reload
func (s *Server) handleAdminExt(w http.ResponseWriter, r *http.Request) {
	windowID, pluginID, action, ok := parseExtPath(r.URL.Path, "/api/admin/ext/")
	if !ok {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "not_found"})
		return
	}

	isWrite := r.Method != http.MethodGet && r.Method != http.MethodHead
	s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		win, bound, err := runtimehub.FindWindowExtension(r.Context(), s.runtimeDir, windowID, pluginID)
		if err != nil {
			if win == nil {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_not_found"})
			} else {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "extension_not_found"})
			}
			return
		}
		ext := &bound.Decl
		svc := bound.Service

		switch action {
		case "schema":
			if r.Method != http.MethodGet {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			if !ext.Capabilities.AdminSchema {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "schema_unsupported"})
				return
			}
			status, raw, rerr := doInstanceRPC(r.Context(), svc, http.MethodGet, "/ext/v1/admin/schema", nil)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			var schemaObj map[string]any
			if json.Unmarshal(raw, &schemaObj) == nil && ext.ConfigFile != "" {
				cfgDir := s.resolveConfigDirForWindow(win, &svc)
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
			if !ext.Capabilities.AdminTune {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tune_unsupported"})
				return
			}
			body, rerr := io.ReadAll(io.LimitReader(r.Body, 128*1024))
			if rerr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
				return
			}
			status, raw, rerr := doInstanceRPC(r.Context(), svc, http.MethodPost, "/ext/v1/admin/tune", body)
			if rerr != nil {
				writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(status)
			_, _ = w.Write(raw)

		case "action":
			if r.Method != http.MethodPost {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			if !ext.Capabilities.AdminAction {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "action_unsupported"})
				return
			}
			body, rerr := io.ReadAll(io.LimitReader(r.Body, 128*1024))
			if rerr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
				return
			}
			status, raw, rerr := doInstanceRPC(r.Context(), svc, http.MethodPost, "/ext/v1/admin/action", body)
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
			s.handleAdminExtSave(w, r, win, bound)

		default:
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "unknown_ext_action"})
		}
	}, isWrite)(w, r)
}

func (s *Server) handleAdminExtSave(w http.ResponseWriter, r *http.Request, win *runtimehub.WindowGroup, bound *runtimehub.BoundExtension) {
	ext := &bound.Decl
	svc := bound.Service
	if ext.ConfigFile == "" || !ext.Capabilities.AdminSave {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "extension_save_unsupported"})
		return
	}
	var req struct {
		Values           json.RawMessage `json:"values"`
		ClearSecrets     []string        `json:"clearSecrets,omitempty"`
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

	cfgDir := s.resolveConfigDirForWindow(win, &svc)
	targetPath, err := ResolveSafeScriptOptsPath(cfgDir, ext.ConfigFile)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	// Read currentDiskText + revision BEFORE calling slow plugin /validate RPC so a slow plugin
	// never holds Studio's global writeMu lock; CAS revision still guarantees zero TOCTOU!
	curBytes, curRev, rerr := ReadFileWithRevision(targetPath)
	if rerr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": rerr.Error()})
		return
	}

	// Pass currentDiskText + values + clearSecrets to the plugin's /ext/v1/admin/validate endpoint.
	// Plugin never touches disk directly (zero CAS TOCTOU), supports any format (JSON/CONF/TOML/YAML),
	// and preserves write-only secrets & unexposed fields safely.
	valPayload, _ := json.Marshal(map[string]any{
		"values":          req.Values,
		"currentDiskText": string(curBytes),
		"clearSecrets":    req.ClearSecrets,
	})
	valStatus, valRaw, verr := doInstanceRPC(r.Context(), svc, http.MethodPost, "/ext/v1/admin/validate", valPayload)
	if verr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": fmt.Sprintf("plugin validation failed: %v", verr)})
		return
	}
	var valResp struct {
		Valid            bool              `json:"valid"`
		Code             string            `json:"code,omitempty"`
		Error            string            `json:"error,omitempty"`
		FieldErrors      map[string]string `json:"fieldErrors,omitempty"`
		Errors           []string          `json:"errors,omitempty"`
		RenderedText     string            `json:"renderedText,omitempty"`
		HasSecrets       bool              `json:"hasSecrets,omitempty"`
		NormalizedValues json.RawMessage   `json:"normalizedValues,omitempty"`
	}
	if err := json.Unmarshal(valRaw, &valResp); err != nil || valStatus != http.StatusOK || !valResp.Valid {
		errText := valResp.Error
		if errText == "" {
			errText = "validation_failed"
		}
		writeJSONResp(w, http.StatusBadRequest, map[string]any{
			"code":        valResp.Code,
			"error":       errText,
			"fieldErrors": valResp.FieldErrors,
			"errors":      valResp.Errors,
		})
		return
	}
	if valResp.RenderedText == "" {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": "extension_validate_empty_rendered_text"})
		return
	}
	finalBytes := []byte(valResp.RenderedText)
	if finalBytes[len(finalBytes)-1] != '\n' {
		finalBytes = append(finalBytes, '\n')
	}

	var forceMode os.FileMode
	hasSecrets := ext.ConfigMode == "0600" || valResp.HasSecrets || len(req.ClearSecrets) > 0
	if ext.ConfigMode == "0600" || hasSecrets {
		forceMode = 0o600
	} else if ext.ConfigMode == "0644" {
		forceMode = 0o644
	}

	expectedRev := req.ExpectedRevision
	if expectedRev == nil {
		expectedRev = &curRev
	}
	snapRoot := filepath.Join(cfgDir, ".mpvhub", "snapshots")
	s.writeMu.Lock()
	nextRev, conflict, werr := mpvconf.AtomicWriteWithCASMode(cfgDir, targetPath, snapRoot, "ext-config-save", finalBytes, expectedRev, forceMode, hasSecrets)
	s.writeMu.Unlock()
	if conflict != nil {
		writeJSONResp(w, http.StatusConflict, conflict)
		return
	}
	if werr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
		return
	}

	// Broadcast reload to ALL live extension services via ListWindows (inheriting WindowGroup.MpvConfigDir!)
	// whose canonical config path matches targetPath.
	reloadedCount, reloadErrors := s.broadcastReloadForConfigPath(r.Context(), targetPath, ext.PluginID)

	s.adminSSE.Publish("config.saved", map[string]any{
		"pluginId": ext.PluginID,
		"path":     targetPath,
		"revision": nextRev,
	})
	resp := map[string]any{
		"ok":            true,
		"path":          targetPath,
		"fileRevision":  nextRev,
		"reloadedCount": reloadedCount,
	}
	if len(reloadErrors) > 0 {
		resp["reloadErrors"] = reloadErrors
	}
	writeJSONResp(w, http.StatusOK, resp)
}

// broadcastReloadForConfigPath sends POST /ext/v1/admin/reload to all live extensions
// whose resolved canonical extension.configFile matches targetPath.
// When onlyPluginID is empty, any matching extension (e.g. sharing a script-opts/*.conf
// edited from the Store modal) receives the reload broadcast.
func (s *Server) broadcastReloadForConfigPath(ctx context.Context, targetPath, onlyPluginID string) (int, []string) {
	canonTarget, _ := filepath.EvalSymlinks(targetPath)
	if canonTarget == "" {
		canonTarget = filepath.Clean(targetPath)
	}
	reloadedCount := 0
	var reloadErrors []string
	reloadPayload, _ := json.Marshal(map[string]string{"configPath": targetPath})
	if wins, lerr := runtimehub.ListWindows(ctx, s.runtimeDir); lerr == nil {
		for _, wgrp := range wins {
			for _, b := range wgrp.Extensions {
				decl := b.Decl
				if onlyPluginID != "" && decl.PluginID != onlyPluginID {
					continue
				}
				if !decl.Capabilities.AdminSave || decl.ConfigFile == "" {
					continue
				}
				instCfgDir := s.resolveConfigDirForWindow(&wgrp, &b.Service)
				instPath, perr := ResolveSafeScriptOptsPath(instCfgDir, decl.ConfigFile)
				if perr != nil {
					continue
				}
				canonInst, _ := filepath.EvalSymlinks(instPath)
				if canonInst == "" {
					canonInst = filepath.Clean(instPath)
				}
				if canonInst != canonTarget {
					continue
				}
				st, _, rerr := doInstanceRPC(ctx, b.Service, http.MethodPost, "/ext/v1/admin/reload", reloadPayload)
				if rerr != nil || st >= 400 {
					msg := fmt.Sprintf("%s: status=%d err=%v", b.Service.InstanceID, st, rerr)
					reloadErrors = append(reloadErrors, msg)
				} else {
					reloadedCount++
				}
			}
		}
	}
	return reloadedCount, reloadErrors
}

func (s *Server) resolveConfigDirForWindow(win *runtimehub.WindowGroup, svc *runtimehub.InstanceRecord) string {
	if svc != nil && strings.TrimSpace(svc.MpvConfigDir) != "" {
		return strings.TrimSpace(svc.MpvConfigDir)
	}
	if win != nil && strings.TrimSpace(win.MpvConfigDir) != "" {
		return strings.TrimSpace(win.MpvConfigDir)
	}
	if strings.TrimSpace(s.mpvConfigDir) != "" {
		return strings.TrimSpace(s.mpvConfigDir)
	}
	return mpvenv.Discover("", "").ConfigDir
}
