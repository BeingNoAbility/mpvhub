package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/settings"
)

func writeJSONResp(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeRawJSONProxy(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	//nolint:gosec // G705: proxied ext-v1 JSON payload served strictly as application/json with nosniff
	_, _ = w.Write(raw)
}

func (s *Server) effectiveLocale() string {
	loc := strings.TrimSpace(s.getSettings().Locale)
	if loc == "" {
		return "en"
	}
	return loc
}

func (s *Server) requestLocale(r *http.Request) string {
	if r != nil {
		if hdr := strings.TrimSpace(r.Header.Get("X-Mpvhub-Locale")); hdr != "" {
			if norm, err := settings.ValidateLocale(hdr); err == nil && norm != "" {
				return norm
			}
		}
	}
	return s.effectiveLocale()
}

// doExtRPC performs a pooled Keep-Alive ext-v1 RPC request for a live RuntimeIndex service, enforcing
// transport security, mandatory headers, and immediate RuntimeIndex eviction on transport failure.
func (s *Server) doExtRPC(ctx context.Context, svc runtimehub.InstanceRecord, pluginID, locale, method, pathWithQuery string, body []byte) (int, []byte, error) {
	return s.doExtRPCWithClient(ctx, s.rtIndex.ClientFor(svc), svc, pluginID, locale, method, pathWithQuery, body, true)
}

func (s *Server) doExtRPCWithClient(ctx context.Context, client *http.Client, svc runtimehub.InstanceRecord, pluginID, locale, method, pathWithQuery string, body []byte, evictOnErr bool) (int, []byte, error) {
	if err := runtimehub.ValidateRPCTransport(s.runtimeDir, svc.RPCNetwork, svc.RPCAddr, svc.RPCSecret); err != nil {
		return 0, nil, err
	}
	if client == nil {
		client = s.rtIndex.ClientFor(svc)
	}
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	//nolint:gosec // G704: RPC target validated by ValidateRPCTransport to private local Unix socket or loopback
	req, err := http.NewRequestWithContext(ctx, method, runtimehub.RPCBaseURL(svc)+pathWithQuery, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if svc.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+svc.RPCSecret)
	}
	if strings.TrimSpace(pluginID) != "" {
		req.Header.Set("X-Mpvhub-Plugin-Id", strings.TrimSpace(pluginID))
	}
	if strings.TrimSpace(locale) == "" {
		locale = s.effectiveLocale()
	}
	req.Header.Set("X-Mpvhub-Locale", strings.TrimSpace(locale))

	//nolint:gosec // G704: local ext-v1 RPC client restricted by ValidateRPCTransport
	resp, err := client.Do(req)
	if err != nil {
		if evictOnErr {
			s.rtIndex.EvictInstance(svc.InstanceID)
		}
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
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

func schemaObjHasSecretField(schemaObj map[string]any) bool {
	rawFields, ok := schemaObj["fields"].([]any)
	if !ok {
		return false
	}
	for _, item := range rawFields {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if t, _ := m["type"].(string); t == "secret" {
			return true
		}
	}
	return false
}

func (s *Server) setExtSchemaHasSecrets(serviceID, pluginID string, has bool) {
	key := serviceID + "|" + pluginID
	s.extSecretMu.Lock()
	if s.extSecrets == nil {
		s.extSecrets = make(map[string]bool)
	}
	s.extSecrets[key] = has
	s.extSecretMu.Unlock()
}

func (s *Server) clearExtSchemaSecrets(serviceID, pluginID string) {
	key := serviceID + "|" + pluginID
	s.extSecretMu.Lock()
	delete(s.extSecrets, key)
	s.extSecretMu.Unlock()
}

func (s *Server) extSchemaHasSecrets(ctx context.Context, rpcClient *http.Client, evictOnErr bool, svc runtimehub.InstanceRecord, decl runtimehub.ExtensionDecl, locale string) bool {
	key := svc.InstanceID + "|" + decl.PluginID
	s.extSecretMu.RLock()
	has, known := s.extSecrets[key]
	s.extSecretMu.RUnlock()
	if known {
		return has
	}
	if !decl.Capabilities.AdminSchema {
		return false
	}
	st, raw, err := s.doExtRPCWithClient(ctx, rpcClient, svc, decl.PluginID, locale, http.MethodGet, "/ext/v1/admin/schema", nil, evictOnErr)
	if err != nil || st != http.StatusOK {
		return false
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil {
		return false
	}
	has = schemaObjHasSecretField(obj)
	s.setExtSchemaHasSecrets(svc.InstanceID, decl.PluginID, has)
	return has
}

func existingFileIs0600(targetPath string) bool {
	if runtime.GOOS == "windows" {
		return false
	}
	st, err := os.Stat(targetPath)
	if err != nil {
		return false
	}
	return st.Mode().Perm() == 0o600
}

func rawJSONHasSensitiveKey(raw json.RawMessage) bool {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	for k := range m {
		if registry.IsSensitiveScriptOptKeyName(k) {
			return true
		}
	}
	return false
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
	if windowID == "offline" {
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			s.handleAdminExtOffline(w, r, pluginID, action)
		}, isWrite)(w, r)
		return
	}

	s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		win, bound, err := s.rtIndex.FindWindowExtension(r.Context(), windowID, pluginID)
		if err != nil {
			if win == nil {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_not_found"})
			} else {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "extension_not_found"})
			}
			return
		}
		locale := s.requestLocale(r)
		switch action {
		case "schema":
			s.handleAdminExtSchema(w, r, win, bound, pluginID, locale)
		case "tune":
			s.handleAdminExtPostProxy(w, r, bound, pluginID, locale, bound.Decl.Capabilities.AdminTune, "tune_unsupported", "/ext/v1/admin/tune")
		case "action":
			s.handleAdminExtPostProxy(w, r, bound, pluginID, locale, bound.Decl.Capabilities.AdminAction, "action_unsupported", "/ext/v1/admin/action")
		case "save":
			if r.Method != http.MethodPost {
				writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
				return
			}
			s.handleAdminExtSave(w, r, win, bound, nil, locale)
		default:
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "unknown_ext_action"})
		}
	}, isWrite)(w, r)
}

func (s *Server) handleAdminExtSchema(w http.ResponseWriter, r *http.Request, win *runtimehub.WindowGroup, bound *runtimehub.BoundExtension, pluginID, locale string) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	ext := &bound.Decl
	svc := bound.Service
	if !ext.Capabilities.AdminSchema {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "schema_unsupported"})
		return
	}
	status, raw, rerr := s.doExtRPC(r.Context(), svc, pluginID, locale, http.MethodGet, "/ext/v1/admin/schema", nil)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
		return
	}
	var schemaObj map[string]any
	if status == http.StatusOK && json.Unmarshal(raw, &schemaObj) == nil {
		s.setExtSchemaHasSecrets(svc.InstanceID, pluginID, schemaObjHasSecretField(schemaObj))
		if ext.ConfigFile != "" {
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
	}
	writeRawJSONProxy(w, status, raw)
}

func (s *Server) handleAdminExtPostProxy(w http.ResponseWriter, r *http.Request, bound *runtimehub.BoundExtension, pluginID, locale string, supported bool, unsupportedCode, rpcEndpoint string) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !supported {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": unsupportedCode})
		return
	}
	body, rerr := io.ReadAll(io.LimitReader(r.Body, 128*1024))
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
		return
	}
	status, raw, rerr := s.doExtRPC(r.Context(), bound.Service, pluginID, locale, http.MethodPost, rpcEndpoint, body)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": rerr.Error()})
		return
	}
	writeRawJSONProxy(w, status, raw)
}

func (s *Server) handleAdminExtSave(w http.ResponseWriter, r *http.Request, win *runtimehub.WindowGroup, bound *runtimehub.BoundExtension, offlineEnt *offlineExtEntry, locale string) {
	ext := &bound.Decl
	svc := bound.Service
	var rpcClient *http.Client
	evictOnErr := true
	if offlineEnt != nil {
		rpcClient = offlineEnt.client
		evictOnErr = false
	}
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
	valStatus, valRaw, verr := s.doExtRPCWithClient(r.Context(), rpcClient, svc, ext.PluginID, locale, http.MethodPost, "/ext/v1/admin/validate", valPayload, evictOnErr)
	if verr != nil {
		if offlineEnt != nil {
			s.offlineExt.StopEntry(ext.PluginID, offlineEnt)
		}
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

	// 0600 non-downgrade safeguard (ext-v1 §6.3): enforce 0600 + secret redaction if ANY signal triggers!
	hasSecrets := ext.ConfigMode == "0600" ||
		valResp.HasSecrets ||
		len(req.ClearSecrets) > 0 ||
		existingFileIs0600(targetPath) ||
		rawJSONHasSensitiveKey(req.Values) ||
		s.extSchemaHasSecrets(r.Context(), rpcClient, evictOnErr, svc, *ext, locale)

	var forceMode os.FileMode
	if hasSecrets {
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

	// Broadcast reload to ALL live extension services sharing the exact canonical EvalSymlinks config path
	// (empty onlyPluginID so sibling extensions sharing a config file reload together!).
	reloadedCount, reloadErrors := s.broadcastReloadForConfigPath(r.Context(), targetPath, "")

	// When saved via an offline admin-only helper (win == nil), also reload the offline helper itself
	// so subsequent schema reads or actions (e.g. test_connection) immediately see the saved config!
	if win == nil && offlineEnt != nil {
		reloadPayload, _ := json.Marshal(map[string]string{"configPath": targetPath})
		if st, _, rerr := s.doExtRPCWithClient(r.Context(), offlineEnt.client, svc, ext.PluginID, locale, http.MethodPost, "/ext/v1/admin/reload", reloadPayload, false); rerr != nil || st >= 400 {
			s.offlineExt.StopEntry(ext.PluginID, offlineEnt)
		}
	}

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
// When onlyPluginID is empty, any matching extension sharing that canonical config file reloads.
func (s *Server) broadcastReloadForConfigPath(ctx context.Context, targetPath, onlyPluginID string) (int, []string) {
	reloadedCount := 0
	var reloadErrors []string
	reloadPayload, _ := json.Marshal(map[string]string{"configPath": targetPath})
	locale := s.effectiveLocale()
	if wins, lerr := s.rtIndex.ListWindows(ctx); lerr == nil {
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
				if !samePath(instPath, targetPath) {
					continue
				}
				st, _, rerr := s.doExtRPC(ctx, b.Service, decl.PluginID, locale, http.MethodPost, "/ext/v1/admin/reload", reloadPayload)
				if rerr != nil || st >= 400 {
					msg := fmt.Sprintf("%s(%s): status=%d err=%v", b.Service.InstanceID, decl.PluginID, st, rerr)
					reloadErrors = append(reloadErrors, msg)
				} else {
					reloadedCount++
				}
			}
		}
	}
	return reloadedCount, reloadErrors
}

func writeOfflineAcquireError(w http.ResponseWriter, err error) {
	var oerr *offlineExtError
	if errors.As(err, &oerr) {
		payload := map[string]any{
			"code":  oerr.Code,
			"error": oerr.Message,
		}
		if oerr.Runtime != "" {
			payload["runtime"] = oerr.Runtime
		}
		if oerr.Detail != "" {
			payload["detail"] = oerr.Detail
		}
		writeJSONResp(w, oerr.Status, payload)
		return
	}
	writeJSONResp(w, http.StatusBadGateway, map[string]string{"code": "offline_failed", "error": err.Error()})
}

func (s *Server) handleAdminExtOfflineSchema(w http.ResponseWriter, r *http.Request, ent *offlineExtEntry, pluginID, locale string) {
	status, raw, rerr := s.doExtRPCWithClient(r.Context(), ent.client, ent.service, pluginID, locale, http.MethodGet, "/ext/v1/admin/schema", nil, false)
	if rerr != nil {
		s.offlineExt.StopEntry(pluginID, ent)
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"code": "rpc_failed", "error": rerr.Error()})
		return
	}
	var schemaObj map[string]any
	if status == http.StatusOK && json.Unmarshal(raw, &schemaObj) == nil {
		s.setExtSchemaHasSecrets(ent.service.InstanceID, pluginID, schemaObjHasSecretField(schemaObj))
		schemaObj["offlineMode"] = true
		schemaObj["capabilities"] = ent.decl.Capabilities
		if ent.decl.ConfigFile != "" {
			if cfgPath, perr := ResolveSafeScriptOptsPath(ent.cfgDir, ent.decl.ConfigFile); perr == nil {
				if _, rev, revErr := ReadFileWithRevision(cfgPath); revErr == nil {
					schemaObj["fileRevision"] = rev
					schemaObj["resolvedConfigPath"] = cfgPath
				}
			}
		}
		writeJSONResp(w, status, schemaObj)
		return
	}
	writeRawJSONProxy(w, status, raw)
}

func (s *Server) handleAdminExtOfflineAction(w http.ResponseWriter, r *http.Request, ent *offlineExtEntry, pluginID, locale string) {
	if !ent.decl.Capabilities.AdminAction {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "action_unsupported"})
		return
	}
	body, rerr := io.ReadAll(io.LimitReader(r.Body, 128*1024))
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "read_body_failed"})
		return
	}
	status, raw, rerr := s.doExtRPCWithClient(r.Context(), ent.client, ent.service, pluginID, locale, http.MethodPost, "/ext/v1/admin/action", body, false)
	if rerr != nil {
		s.offlineExt.StopEntry(pluginID, ent)
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"code": "rpc_failed", "error": rerr.Error()})
		return
	}
	writeRawJSONProxy(w, status, raw)
}

func (s *Server) handleAdminExtOffline(w http.ResponseWriter, r *http.Request, pluginID, action string) {
	if action == "tune" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{
			"code":  "offline_tune_unsupported",
			"error": "live tune is unavailable in offline settings mode",
		})
		return
	}
	if action != "schema" && action != "action" && action != "save" {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "unknown_ext_action"})
		return
	}
	if (action == "schema" && r.Method != http.MethodGet) || ((action == "action" || action == "save") && r.Method != http.MethodPost) {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}

	env, _ := s.resolveEnvAndCaps(r.Context())
	ent, release, err := s.offlineExt.Acquire(r.Context(), pluginID, env.ConfigDir)
	if err != nil {
		writeOfflineAcquireError(w, err)
		return
	}
	defer release()

	locale := s.requestLocale(r)
	switch action {
	case "schema":
		s.handleAdminExtOfflineSchema(w, r, ent, pluginID, locale)
	case "action":
		s.handleAdminExtOfflineAction(w, r, ent, pluginID, locale)
	case "save":
		bound := &runtimehub.BoundExtension{Decl: ent.decl, Service: ent.service}
		s.handleAdminExtSave(w, r, nil, bound, ent, locale)
	}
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
	if cfgDir := strings.TrimSpace(s.getSettings().MpvConfigDir); cfgDir != "" {
		return cfgDir
	}
	return mpvenv.Discover("", "").ConfigDir
}
