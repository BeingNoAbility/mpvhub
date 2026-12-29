package studio

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func (s *Server) resolveEnvInfo(ctx context.Context) mpvenv.EnvInfo {
	st := s.getSettings()
	cfgDir, fromSettings := strings.TrimSpace(s.mpvConfigDir), false
	if cfgDir == "" && s.rtIndex != nil {
		if wins, err := s.rtIndex.ListWindows(ctx); err == nil {
			for _, win := range wins {
				if d := strings.TrimSpace(win.MpvConfigDir); d != "" {
					cfgDir = d
					break
				}
			}
		}
	}
	if cfgDir == "" && strings.TrimSpace(st.MpvConfigDir) != "" {
		cfgDir, fromSettings = strings.TrimSpace(st.MpvConfigDir), true
	}
	mpvBin := strings.TrimSpace(s.mpvBin)
	if mpvBin == "" {
		mpvBin = strings.TrimSpace(st.MpvBin)
	}
	env := mpvenv.Discover(cfgDir, mpvBin)
	if fromSettings && env.ConfigSource == "online" {
		env.ConfigSource = "settings"
	}
	return env
}

func (s *Server) resolveEnvAndCaps(ctx context.Context) (mpvenv.EnvInfo, *mpvenv.Capabilities) {
	env := s.resolveEnvInfo(ctx)
	if env.MpvFound {
		if c, err := mpvenv.Introspect(ctx, env.MpvBin); err == nil {
			return env, c
		}
	}
	return env, nil
}

func (s *Server) registerConfigRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/env", s.adminGuard.RequireAuth(s.handleAdminEnv, false))
	mux.HandleFunc("/api/admin/doctor", s.adminGuard.RequireAuth(s.handleAdminDoctor, false))
	mux.HandleFunc("/api/admin/doctor/ignore", s.adminGuard.RequireAuth(s.handleAdminDoctorIgnore, true))
	mux.HandleFunc("/api/admin/mpvconf", s.adminGuard.RequireAuth(s.handleAdminMpvConfGet, false))
	mux.HandleFunc("/api/admin/mpvconf/stage", s.adminGuard.RequireAuth(s.handleAdminMpvConfStage, true))
	mux.HandleFunc("/api/admin/mpvconf/commit", s.adminGuard.RequireAuth(s.handleAdminMpvConfCommit, true))
	mux.HandleFunc("/api/admin/mpvconf/rollback", s.adminGuard.RequireAuth(s.handleAdminMpvConfRollback, true))
	s.registerInputConfRoutes(mux)

	mux.HandleFunc("/api/admin/preview/status", s.adminGuard.RequireAuth(s.handlePreviewStatus, false))
	mux.HandleFunc("/api/admin/preview/attach", s.adminGuard.RequireAuth(s.handlePreviewAttach, true))
	mux.HandleFunc("/api/admin/preview/sandbox", s.adminGuard.RequireAuth(s.handlePreviewSandbox, true))
	mux.HandleFunc("/api/admin/preview/apply", s.adminGuard.RequireAuth(s.handlePreviewApply, true))
	mux.HandleFunc("/api/admin/preview/stop", s.adminGuard.RequireAuth(s.handlePreviewStop, true))
}

func (s *Server) handleAdminEnv(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}

	env, caps := s.resolveEnvAndCaps(r.Context())
	q := r.URL.Query().Get("q")
	limit := 40
	if rawLim := r.URL.Query().Get("limit"); rawLim != "" {
		if v, err := strconv.Atoi(rawLim); err == nil && v > 0 && v <= 200 {
			limit = v
		}
	}
	var searched []mpvenv.OptionSpec
	if caps != nil && (q != "" || r.URL.Query().Get("all") == "1") {
		searched = caps.SearchOptions(q, limit)
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"env":          env,
		"capabilities": caps,
		"options":      searched,
	})
}

func (s *Server) handleAdminDoctor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}

	env, caps := s.resolveEnvAndCaps(r.Context())
	rep := mpvconf.RunDoctorWithOptions(r.Context(), env, caps, mpvconf.DoctorOptions{
		Locale: s.requestLocale(r),
	})
	if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("redact"))); q == "1" || q == "true" {
		rep = mpvconf.RedactDoctorReport(rep)
	}
	writeJSONResp(w, http.StatusOK, rep)
}

func (s *Server) handleAdminDoctorIgnore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		ID      string `json:"id"`
		Ignored bool   `json:"ignored"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env, caps := s.resolveEnvAndCaps(r.Context())
	cur := mpvconf.LoadDoctorIgnores(env.ConfigDir)
	if req.Ignored {
		cur[req.ID] = true
	} else {
		delete(cur, req.ID)
	}
	var list []string
	for k := range cur {
		list = append(list, k)
	}
	if err := mpvconf.SaveDoctorIgnores(env.ConfigDir, list); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rep := mpvconf.RunDoctorWithOptions(r.Context(), env, caps, mpvconf.DoctorOptions{
		Locale: s.requestLocale(r),
	})
	s.adminSSE.Publish("doctor.updated", rep)
	writeJSONResp(w, http.StatusOK, rep)
}

func (s *Server) buildMpvConfState(ctx context.Context) (map[string]any, error) {
	env, caps := s.resolveEnvAndCaps(ctx)
	mpvConfPath := filepath.Join(env.ConfigDir, "mpv.conf")
	managedPath := filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath))

	userRaw, mpvRev, err := mpvconf.ReadFileWithRevision(mpvConfPath)
	if err != nil {
		return nil, err
	}
	managedRaw, managedRev, err := mpvconf.ReadFileWithRevision(managedPath)
	if err != nil {
		return nil, err
	}

	userEntries, _ := mpvconf.ParseMpvConf(userRaw)
	managedState := mpvconf.ParseManagedMpvConf(managedRaw)
	catalog := mpvconf.BuildEnrichedCatalog(caps, userEntries, managedState)
	snaps, _ := mpvconf.ListSnapshots(env.ConfigDir)

	return map[string]any{
		"env":             env,
		"capabilities":    caps,
		"catalog":         catalog,
		"languagePresets": mpvconf.LanguagePresets(),
		"managedState":    managedState,
		"mpvConfRevision": mpvRev,
		"managedRevision": managedRev,
		"snapshots":       snaps,
		"preview":         s.previewMgr.Status(),
	}, nil
}

func (s *Server) handleAdminMpvConfGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	payload, err := s.buildMpvConfState(r.Context())
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, payload)
}

func cleanOptionsMap(in map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(in))
	for k, rawV := range in {
		k = strings.TrimSpace(k)
		if k == "" || strings.ContainsAny(k, "\r\n= ") {
			continue
		}
		if strings.EqualFold(k, "slang") || strings.EqualFold(k, "alang") {
			norm, err := mpvconf.ValidateLangList(rawV)
			if err != nil {
				return nil, err
			}
			if norm != "" {
				out[k] = norm
			}
			continue
		}
		v := strings.TrimSpace(rawV)
		if v != "" && !strings.ContainsAny(v, "\r\n") {
			out[k] = v
		}
	}
	return out, nil
}

func resolveManagedPluginPatches(configDir string, existing []mpvconf.PluginPatch) []mpvconf.PluginPatch {
	lf := registry.LoadLockfile(configDir)
	if len(lf.Packages) > 0 {
		sp := registry.LoadShaderPresets(configDir)
		return registry.BuildPluginPatches(lf, sp)
	}
	return existing
}

func (s *Server) handleAdminMpvConfStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		GlobalOptions map[string]string `json:"globalOptions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	env, _ := s.resolveEnvAndCaps(r.Context())
	mpvConfPath := filepath.Join(env.ConfigDir, "mpv.conf")
	managedPath := filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath))

	userRaw, _, _ := mpvconf.ReadFileWithRevision(mpvConfPath)
	managedRaw, _, _ := mpvconf.ReadFileWithRevision(managedPath)
	existingManaged := mpvconf.ParseManagedMpvConf(managedRaw)

	cleanOpts, cerr := cleanOptionsMap(req.GlobalOptions)
	if cerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": cerr.Error()})
		return
	}
	nextManagedState := mpvconf.ManagedState{
		GlobalOptions: cleanOpts,
		PluginPatches: resolveManagedPluginPatches(env.ConfigDir, existingManaged.PluginPatches),
		Profiles:      existingManaged.Profiles,
	}
	nextMpvConf := mpvconf.MountManagedAnchor(userRaw)
	nextManaged, rerr := mpvconf.RenderManagedMpvConf(nextManagedState)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}

	var dryRun *mpvenv.DryRunResult
	if env.MpvFound {
		if dr, derr := mpvenv.DryRunConfigDiff(r.Context(), env.MpvBin, env.ConfigDir, string(userRaw), string(managedRaw), string(nextMpvConf), string(nextManaged)); derr == nil {
			dryRun = &dr
		}
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"mpvConfDiff":       mpvconf.ComputeUnifiedDiff(string(userRaw), string(nextMpvConf), "mpv.conf"),
		"managedDiff":       mpvconf.ComputeUnifiedDiff(string(managedRaw), string(nextManaged), mpvconf.ManagedRelPath),
		"stagedManagedText": string(nextManaged),
		"dryRun":            dryRun,
	})
}

func (s *Server) handleAdminMpvConfCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		GlobalOptions           map[string]string     `json:"globalOptions"`
		ExpectedMpvConfRevision *mpvconf.FileRevision `json:"expectedMpvConfRevision,omitempty"`
		ExpectedManagedRevision *mpvconf.FileRevision `json:"expectedManagedRevision,omitempty"`
		Reason                  string                `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env, _ := s.resolveEnvAndCaps(r.Context())
	mpvConfPath := filepath.Join(env.ConfigDir, "mpv.conf")
	managedPath := filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath))

	userRaw, userRev, err := mpvconf.ReadFileWithRevision(mpvConfPath)
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	managedRaw, managedRev, err := mpvconf.ReadFileWithRevision(managedPath)
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	existingManaged := mpvconf.ParseManagedMpvConf(managedRaw)
	cleanOpts, cerr := cleanOptionsMap(req.GlobalOptions)
	if cerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": cerr.Error()})
		return
	}
	nextManagedState := mpvconf.ManagedState{
		GlobalOptions: cleanOpts,
		PluginPatches: resolveManagedPluginPatches(env.ConfigDir, existingManaged.PluginPatches),
		Profiles:      existingManaged.Profiles,
	}
	nextMpvConf := mpvconf.MountManagedAnchor(userRaw)
	nextManaged, rerr := mpvconf.RenderManagedMpvConf(nextManagedState)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}

	// Unified CAS check on both mpv.conf and managed.mpv.conf BEFORE writing anything!
	revMatches := func(exp *mpvconf.FileRevision, cur mpvconf.FileRevision) bool {
		if exp == nil {
			return true
		}
		return exp.Matches(cur)
	}
	if !revMatches(req.ExpectedMpvConfRevision, userRev) {
		writeJSONResp(w, http.StatusConflict, map[string]any{
			"conflictFile":          "mpv.conf",
			"expectedRevision":      *req.ExpectedMpvConfRevision,
			"actualRevision":        userRev,
			"actualMpvConfRevision": userRev,
			"actualManagedRevision": managedRev,
			"diskDiffFromExpected":  mpvconf.ComputeUnifiedDiff(string(userRaw), string(nextMpvConf), "mpv.conf"),
			"currentDiskText":       string(userRaw),
		})
		return
	}
	if !revMatches(req.ExpectedManagedRevision, managedRev) {
		writeJSONResp(w, http.StatusConflict, map[string]any{
			"conflictFile":          mpvconf.ManagedRelPath,
			"expectedRevision":      *req.ExpectedManagedRevision,
			"actualRevision":        managedRev,
			"actualMpvConfRevision": userRev,
			"actualManagedRevision": managedRev,
			"diskDiffFromExpected":  mpvconf.ComputeUnifiedDiff(string(managedRaw), string(nextManaged), mpvconf.ManagedRelPath),
			"currentDiskText":       string(managedRaw),
		})
		return
	}

	// Mandatory real mpv Dry-run before atomic commit (diff-aware against pre-existing user mpv.conf errors)!
	if env.MpvFound {
		dr, derr := mpvenv.DryRunConfigDiff(r.Context(), env.MpvBin, env.ConfigDir, string(userRaw), string(managedRaw), string(nextMpvConf), string(nextManaged))
		if derr != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": derr.Error()})
			return
		}
		if !dr.OK {
			writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
				"error":  "dry_run_failed",
				"dryRun": dr,
			})
			return
		}
	}

	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "mpvhub-config-commit"
	}
	snap, err := mpvconf.CreateSnapshot(env.ConfigDir, "", reason, []string{"mpv.conf", mpvconf.ManagedRelPath})
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if _, err := mpvconf.AtomicWriteFile(managedPath, nextManaged); err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if string(nextMpvConf) != string(userRaw) {
		if _, err := mpvconf.AtomicWriteFile(mpvConfPath, nextMpvConf); err != nil {
			_, _ = mpvconf.RollbackSnapshot(env.ConfigDir, snap.ID)
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}

	// Commit active preview guard so hot-applied properties stay active
	if s.previewMgr.Status().Active && s.previewMgr.Status().Mode == "external" {
		_ = s.previewMgr.Stop(r.Context(), true)
	}

	payload, perr := s.buildMpvConfState(r.Context())
	if perr != nil {
		payload = map[string]any{"ok": true}
	}
	payload["snapshot"] = snap
	s.adminSSE.Publish("config.saved", map[string]any{"snapshotId": snap.ID})
	writeJSONResp(w, http.StatusOK, payload)
}

func (s *Server) handleAdminMpvConfRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		SnapshotID string `json:"snapshotId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || req.SnapshotID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_snapshot_id"})
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env, _ := s.resolveEnvAndCaps(r.Context())
	if _, err := mpvconf.RollbackSnapshot(env.ConfigDir, req.SnapshotID); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	payload, err := s.buildMpvConfState(r.Context())
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	s.adminSSE.Publish("config.saved", map[string]any{"rolledBackTo": req.SnapshotID})
	writeJSONResp(w, http.StatusOK, payload)
}

func (s *Server) handlePreviewStatus(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, http.StatusOK, s.previewMgr.Status())
}

func (s *Server) handlePreviewAttach(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		InstanceID string `json:"instanceId"`
		MpvSocket  string `json:"mpvSocket,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	sock := strings.TrimSpace(req.MpvSocket)
	if sock == "" && req.InstanceID != "" {
		win, err := s.rtIndex.FindWindow(r.Context(), req.InstanceID)
		if err != nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_not_found"})
			return
		}
		sock = win.MpvSocket
	}
	st, err := s.previewMgr.AttachExternal(r.Context(), sock, req.InstanceID)
	if err != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, st)
}

func (s *Server) resolveSandboxMediaTarget(ctx context.Context, instanceID, reqMediaPath string, reqTimePos float64) (string, float64) {
	mediaPath := strings.TrimSpace(reqMediaPath)
	timePos := reqTimePos
	if mediaPath != "" {
		return mediaPath, timePos
	}
	// When an explicit instanceId is requested, prioritize querying that window first
	if instID := strings.TrimSpace(instanceID); instID != "" {
		if win, err := s.rtIndex.FindWindow(ctx, instID); err == nil && win != nil && strings.TrimSpace(win.MpvSocket) != "" {
			if curPath, curPos := QueryInstanceMediaInfo(ctx, win.MpvSocket); curPath != "" {
				if timePos <= 0 {
					timePos = curPos
				}
				return curPath, timePos
			}
		}
	}
	if curPath, curPos := s.previewMgr.ActiveMediaInfo(ctx); curPath != "" {
		if timePos <= 0 {
			timePos = curPos
		}
		return curPath, timePos
	}
	wins, err := s.rtIndex.ListWindows(ctx)
	if err != nil {
		return "", timePos
	}
	for _, win := range wins {
		if strings.TrimSpace(win.MpvSocket) == "" {
			continue
		}
		if curPath, curPos := QueryInstanceMediaInfo(ctx, win.MpvSocket); curPath != "" {
			if timePos <= 0 {
				timePos = curPos
			}
			return curPath, timePos
		}
	}
	return "", timePos
}

func (s *Server) handlePreviewSandbox(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		GlobalOptions map[string]string `json:"globalOptions"`
		InstanceID    string            `json:"instanceId,omitempty"`
		MediaPath     string            `json:"mediaPath,omitempty"`
		TimePos       float64           `json:"timePos,omitempty"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req)

	env, _ := s.resolveEnvAndCaps(r.Context())
	userRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "mpv.conf"))
	managedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	existingManaged := mpvconf.ParseManagedMpvConf(managedRaw)
	nextMpvConf := mpvconf.MountManagedAnchor(userRaw)
	cleanOpts, cerr := cleanOptionsMap(req.GlobalOptions)
	if cerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": cerr.Error()})
		return
	}
	nextManaged, rerr := mpvconf.RenderManagedMpvConf(mpvconf.ManagedState{
		GlobalOptions: cleanOpts,
		PluginPatches: resolveManagedPluginPatches(env.ConfigDir, existingManaged.PluginPatches),
		Profiles:      existingManaged.Profiles,
	})
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}

	mediaPath, timePos := s.resolveSandboxMediaTarget(r.Context(), req.InstanceID, req.MediaPath, req.TimePos)
	st, err := s.previewMgr.StartSandbox(r.Context(), env.MpvBin, env.ConfigDir, string(nextMpvConf), string(nextManaged), mediaPath, timePos)
	if err != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, st)
}

func (s *Server) handlePreviewApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Key   string `json:"key"`
		Value any    `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	st, err := s.previewMgr.ApplyProperty(r.Context(), req.Key, req.Value)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, st)
}

func (s *Server) handlePreviewStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Commit bool `json:"commit"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req)
	_ = s.previewMgr.Stop(r.Context(), req.Commit)
	writeJSONResp(w, http.StatusOK, s.previewMgr.Status())
}
