package studio

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

const maxInputConfBodyBytes = 512 * 1024

var dryRunInputConfDiffFn = mpvenv.DryRunInputConfDiff

func (s *Server) registerInputConfRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/inputconf", s.adminGuard.RequireAuth(s.handleAdminInputConfGet, false))
	mux.HandleFunc("/api/admin/inputconf/live", s.adminGuard.RequireAuth(s.handleAdminInputConfLive, false))
	mux.HandleFunc("/api/admin/inputconf/stage", s.adminGuard.RequireAuth(s.handleAdminInputConfStage, true))
	mux.HandleFunc("/api/admin/inputconf/commit", s.adminGuard.RequireAuth(s.handleAdminInputConfCommit, true))
	mux.HandleFunc("/api/admin/inputconf/rollback", s.adminGuard.RequireAuth(s.handleAdminInputConfRollback, true))
}

func writeInputConfEditError(w http.ResponseWriter, err error) {
	if errors.Is(err, inputconf.ErrManagedAnchorProtected) {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{
			"error":  "managed_anchor_protected",
			"detail": err.Error(),
		})
		return
	}
	writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
}

func (s *Server) handleAdminInputConfGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	payload, err := s.buildInputConfState(r.Context())
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, payload)
}

func (s *Server) handleAdminInputConfStage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Edits []inputconf.BindingEdit `json:"edits"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInputConfBodyBytes)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	env, caps := s.resolveEnvAndCaps(r.Context())
	curRaw, _, err := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	doc := inputconf.ParseDocument(curRaw)
	mut, merr := inputconf.ApplyEdits(doc, req.Edits)
	if merr != nil {
		writeInputConfEditError(w, merr)
		return
	}

	var dryRun *mpvenv.DryRunResult
	if env.MpvFound {
		if dr, derr := dryRunInputConfDiffFn(r.Context(), env.MpvBin, string(curRaw), string(mut.Rendered)); derr == nil {
			dryRun = &dr
		}
	}

	lf := registry.LoadLockfile(env.ConfigDir)
	kb := registry.LoadKeybindings(env.ConfigDir)
	managed, scriptOpts := resolveManagedAndScriptOptBindings(env.ConfigDir, mut.Document, lf, kb)
	bridge := resolveHostBridgeBinding(env.ConfigDir)
	conflicts := buildInputConfConflicts(mut.Document, managed, scriptOpts, bridge, caps)

	highRisk := mut.HighRiskChanges
	if highRisk == nil {
		highRisk = make([]inputconf.HighRiskChange, 0)
	}
	keyWarns := mut.KeyWarnings
	if keyWarns == nil {
		keyWarns = make([]inputconf.KeyWarningItem, 0)
	}
	reasons := mut.RestartReasons
	if reasons == nil {
		reasons = make([]string, 0)
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":                  true,
		"diff":                mpvconf.ComputeUnifiedDiff(string(curRaw), string(mut.Rendered), "input.conf"),
		"dryRun":              dryRun,
		"highRiskChanges":     highRisk,
		"keyWarnings":         keyWarns,
		"conflicts":           conflicts,
		"liveApplicableCount": len(mut.SafeLiveBinds),
		"restartRequired":     mut.RequiresRestart,
		"restartReasons":      reasons,
	})
}

func buildInputConfCASDiff(curRaw []byte, edits []inputconf.BindingEdit) string {
	doc := inputconf.ParseDocument(curRaw)
	if mut, err := inputconf.ApplyEdits(doc, edits); err == nil {
		if diff := mpvconf.ComputeUnifiedDiff(string(curRaw), string(mut.Rendered), "input.conf"); diff != "" {
			return diff
		}
	}
	return mpvconf.ComputeUnifiedDiff("", string(curRaw), "input.conf")
}

func (s *Server) handleAdminInputConfCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Edits               []inputconf.BindingEdit `json:"edits"`
		ExpectedRevision    *mpvconf.FileRevision   `json:"expectedRevision,omitempty"`
		AcknowledgeHighRisk bool                    `json:"acknowledgeHighRisk,omitempty"`
		Reason              string                  `json:"reason,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxInputConfBodyBytes)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env := s.resolveEnvInfo(r.Context())
	inputPath := filepath.Join(env.ConfigDir, "input.conf")
	curRaw, curRev, err := mpvconf.ReadFileWithRevision(inputPath)
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if req.ExpectedRevision != nil && !req.ExpectedRevision.Matches(curRev) {
		writeJSONResp(w, http.StatusConflict, map[string]any{
			"error":                "cas_conflict",
			"conflictFile":         "input.conf",
			"expectedRevision":     *req.ExpectedRevision,
			"actualRevision":       curRev,
			"diskDiffFromExpected": buildInputConfCASDiff(curRaw, req.Edits),
			"currentDiskText":      string(curRaw),
		})
		return
	}

	doc := inputconf.ParseDocument(curRaw)
	mut, merr := inputconf.ApplyEdits(doc, req.Edits)
	if merr != nil {
		writeInputConfEditError(w, merr)
		return
	}

	if env.MpvFound {
		dr, derr := dryRunInputConfDiffFn(r.Context(), env.MpvBin, string(curRaw), string(mut.Rendered))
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

	if len(mut.HighRiskChanges) > 0 && !req.AcknowledgeHighRisk {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
			"error":           "high_risk_confirmation_required",
			"highRiskChanges": mut.HighRiskChanges,
		})
		return
	}

	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		reason = "inputconf-commit"
	}
	snap, serr := mpvconf.CreateSnapshot(env.ConfigDir, "", reason, []string{"input.conf"})
	if serr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
		return
	}
	if _, werr := mpvconf.AtomicWriteFile(inputPath, mut.Rendered); werr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
		return
	}

	liveApplied, skippedCustom := s.broadcastSafeKeybindsToMpv(r.Context(), env, mut.SafeLiveBinds)
	reasons := mut.RestartReasons
	if reasons == nil {
		reasons = make([]string, 0)
	}

	payload, perr := s.buildInputConfState(r.Context())
	if perr != nil {
		payload = map[string]any{"ok": true}
	}
	payload["snapshot"] = snap
	payload["liveAppliedWindows"] = liveApplied
	payload["skippedCustomInputConfWindows"] = skippedCustom
	payload["restartRequired"] = mut.RequiresRestart
	payload["restartReasons"] = reasons

	s.adminSSE.Publish("inputconf.updated", map[string]any{"snapshotId": snap.ID})
	writeJSONResp(w, http.StatusOK, payload)
}

func (s *Server) handleAdminInputConfRollback(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		SnapshotID string `json:"snapshotId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil || strings.TrimSpace(req.SnapshotID) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_snapshot_id"})
		return
	}
	snapID := strings.TrimSpace(req.SnapshotID)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env := s.resolveEnvInfo(r.Context())
	snaps, lerr := mpvconf.ListSnapshots(env.ConfigDir)
	if lerr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": lerr.Error()})
		return
	}
	var matched *mpvconf.SnapshotMeta
	for i := range snaps {
		if snaps[i].ID == snapID {
			matched = &snaps[i]
			break
		}
	}
	if matched == nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "snapshot_not_found"})
		return
	}
	if !snapshotHasFile(*matched, "input.conf") {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "snapshot_missing_input_conf"})
		return
	}

	meta, rerr := mpvconf.RollbackSnapshot(env.ConfigDir, snapID)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}

	payload, perr := s.buildInputConfState(r.Context())
	if perr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": perr.Error()})
		return
	}
	s.adminSSE.Publish("inputconf.updated", map[string]any{"rolledBackTo": snapID})
	if snapshotHasFile(meta, "mpv.conf") || snapshotHasFile(meta, mpvconf.ManagedRelPath) {
		s.adminSSE.Publish("config.saved", map[string]any{"rolledBackTo": snapID})
	}
	writeJSONResp(w, http.StatusOK, payload)
}
