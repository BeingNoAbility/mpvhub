package studio

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

var reSafeTapID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (s *Server) handleStoreKeybindings(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		s.handleStoreKeybindingsGet(w, r, env)
	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			s.handleStoreKeybindingsPost(w, r, env)
		}, true)(w, r)
	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func (s *Server) handleStoreKeybindingsGet(w http.ResponseWriter, r *http.Request, env mpvenv.EnvInfo) {
	pkgID := strings.TrimSpace(r.URL.Query().Get("packageId"))
	allMode := pkgID == "" || r.URL.Query().Get("all") == "1"
	lf := registry.LoadLockfile(env.ConfigDir)
	kb := registry.LoadKeybindings(env.ConfigDir)
	inputRaw, rev, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	userKeys := mpvconf.ParseUserInputKeys(inputRaw)
	if allMode {
		bindings, occupied := registry.ResolveGlobalKeybindings(env.ConfigDir, lf, kb, userKeys)
		writeJSONResp(w, http.StatusOK, map[string]any{"bindings": bindings, "occupied": occupied, "inputConfRevision": rev})
		return
	}
	if _, ok := lf.Packages[pkgID]; !ok {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_installed"})
		return
	}
	bindings, occupied := registry.ResolvePackageBindings(env.ConfigDir, pkgID, lf, kb, userKeys)
	writeJSONResp(w, http.StatusOK, map[string]any{"packageId": pkgID, "bindings": bindings, "occupied": occupied, "inputConfRevision": rev})
}

func applyPackageKeybindingOverrides(kb *registry.KeybindingsStore, pkgID string, lp registry.LockedPackage, overrides map[string]registry.KeybindingOverride, resetAll bool) string {
	if kb.Overrides == nil {
		kb.Overrides = make(map[string]map[string]registry.KeybindingOverride)
	}
	if resetAll {
		delete(kb.Overrides, pkgID)
		return ""
	}
	allowedCmds := make(map[string]string, len(lp.InputBindings))
	for _, b := range lp.InputBindings {
		allowedCmds[mpvconf.NormalizeBindingCommand(b.Command)] = strings.TrimSpace(b.Key)
	}
	nextPkgOv := make(map[string]registry.KeybindingOverride)
	for rawCmd, ov := range overrides {
		normCmd := mpvconf.NormalizeBindingCommand(rawCmd)
		defKey, exists := allowedCmds[normCmd]
		if !exists {
			return "unknown_binding_command: " + rawCmd
		}
		if ov.Disabled {
			nextPkgOv[normCmd] = registry.KeybindingOverride{Disabled: true}
			continue
		}
		k := strings.TrimSpace(ov.Key)
		if k == "" || mpvconf.NormalizeKeyToken(k) == mpvconf.NormalizeKeyToken(defKey) {
			continue
		}
		if !mpvconf.IsValidManagedKey(k) {
			return "invalid_hotkey: " + k
		}
		nextPkgOv[normCmd] = registry.KeybindingOverride{Key: k, Disabled: false}
	}
	if len(nextPkgOv) == 0 {
		delete(kb.Overrides, pkgID)
	} else {
		kb.Overrides[pkgID] = nextPkgOv
	}
	return ""
}

func collectSafeManagedLiveBinds(lp registry.LockedPackage, prevBinds, nextBinds []mpvconf.InputBinding) []inputconf.SafeLiveBind {
	if lp.Status != "enabled" {
		return nil
	}
	prevKeyByCmd := make(map[string]string, len(prevBinds))
	for _, b := range prevBinds {
		prevKeyByCmd[mpvconf.NormalizeBindingCommand(b.Command)] = inputconf.NormalizeKeyToken(b.Key)
	}
	var out []inputconf.SafeLiveBind
	for _, b := range nextBinds {
		if b.Disabled {
			continue
		}
		key := strings.TrimSpace(b.Key)
		cmd := mpvconf.NormalizeBindingCommand(b.Command)
		if key == "" || cmd == "" {
			continue
		}
		if prevNorm, existed := prevKeyByCmd[cmd]; existed && prevNorm == inputconf.NormalizeKeyToken(key) {
			continue
		}
		doc := inputconf.ParseDocument([]byte(key + " " + cmd + "\n"))
		if len(doc.Lines) != 1 || doc.Lines[0].Kind != inputconf.LineBinding || doc.Lines[0].Section != "" {
			continue
		}
		if doc.Lines[0].Risk.Level != inputconf.RiskSafe {
			continue
		}
		out = append(out, inputconf.SafeLiveBind{
			Key:     key,
			Command: cmd,
			Comment: strings.TrimSpace(b.Comment),
		})
	}
	return out
}

func (s *Server) handleStoreKeybindingsPost(w http.ResponseWriter, r *http.Request, env mpvenv.EnvInfo) {
	var req struct {
		PackageID string                                 `json:"packageId"`
		Overrides map[string]registry.KeybindingOverride `json:"overrides,omitempty"`
		ResetAll  bool                                   `json:"resetAll,omitempty"`
		DryRun    bool                                   `json:"dryRun,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	pkgID := strings.TrimSpace(req.PackageID)
	if pkgID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_package_id"})
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	lf := registry.LoadLockfile(env.ConfigDir)
	lp, ok := lf.Packages[pkgID]
	if !ok {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_installed"})
		return
	}

	kb := registry.LoadKeybindings(env.ConfigDir)
	prevEffBinds := registry.EffectiveBindingsForPackage(pkgID, lp.InputBindings, kb)
	if errMsg := applyPackageKeybindingOverrides(&kb, pkgID, lp, req.Overrides, req.ResetAll); errMsg != "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": errMsg})
		return
	}

	normKB, verr := registry.ValidateAndNormalizeKeybindings(kb)
	if verr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": verr.Error()})
		return
	}

	inputPath := filepath.Join(env.ConfigDir, "input.conf")
	curInputRaw, _, _ := mpvconf.ReadFileWithRevision(inputPath)
	_, _, nextInputRaw, rerr := registry.RecomputeManagedConfigsWithKeybindings(env.ConfigDir, lf, nil, normKB)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}
	inputDiff := mpvconf.ComputeUnifiedDiff(string(curInputRaw), string(nextInputRaw), "input.conf")
	userKeys := mpvconf.ParseUserInputKeys(curInputRaw)
	bindings, occupied := registry.ResolvePackageBindings(env.ConfigDir, pkgID, lf, normKB, userKeys)

	if req.DryRun {
		writeJSONResp(w, http.StatusOK, map[string]any{
			"ok": true, "dryRun": true, "packageId": pkgID,
			"inputConfDiff": inputDiff, "bindings": bindings, "occupied": occupied,
		})
		return
	}

	if _, serr := mpvconf.CreateSnapshot(env.ConfigDir, "", "keybindings-save", []string{"input.conf", registry.KeybindingsRelPath}); serr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
		return
	}
	if serr := registry.SaveKeybindings(env.ConfigDir, normKB); serr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
		return
	}
	if string(nextInputRaw) != string(curInputRaw) {
		if _, werr := mpvconf.AtomicWriteFile(inputPath, nextInputRaw); werr != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
			return
		}
	}
	nextEffBinds := registry.EffectiveBindingsForPackage(pkgID, lp.InputBindings, normKB)
	safeLiveBinds := collectSafeManagedLiveBinds(lp, prevEffBinds, nextEffBinds)
	liveApplied, skippedCustom := s.broadcastSafeKeybindsToMpv(r.Context(), env, safeLiveBinds)
	_, nextRev, _ := mpvconf.ReadFileWithRevision(inputPath)
	s.adminSSE.Publish("store.changed", map[string]any{"lockfile": lf})
	if string(nextInputRaw) != string(curInputRaw) {
		s.adminSSE.Publish("inputconf.updated", map[string]any{"packageId": pkgID})
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok": true, "packageId": pkgID, "inputConfDiff": inputDiff,
		"bindings": bindings, "occupied": occupied, "inputConfRevision": nextRev,
		"liveAppliedWindows": liveApplied, "skippedCustomInputConfWindows": skippedCustom,
	})
}

func (s *Server) handleStoreShaderPresets(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		lf := registry.LoadLockfile(env.ConfigDir)
		sp := registry.LoadShaderPresets(env.ConfigDir)
		writeJSONResp(w, http.StatusOK, map[string]any{"active": sp.Active, "packages": buildShaderPackagesSummary(lf, sp)})
	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			s.handleStoreShaderPresetsPost(w, r, env)
		}, true)(w, r)
	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func persistShaderPresetFiles(configDir, mpvConfPath, managedPath string, normSP registry.ShaderPresetsStore, curMpvRaw, nextMpvRaw, curManagedRaw, nextManagedRaw []byte) error {
	if _, serr := mpvconf.CreateSnapshot(configDir, "", "shader-preset-save", []string{"mpv.conf", mpvconf.ManagedRelPath, registry.ShaderPresetsRelPath}); serr != nil {
		return serr
	}
	if serr := registry.SaveShaderPresets(configDir, normSP); serr != nil {
		return serr
	}
	if string(nextManagedRaw) != string(curManagedRaw) {
		if _, werr := mpvconf.AtomicWriteFile(managedPath, nextManagedRaw); werr != nil {
			return werr
		}
	}
	if string(nextMpvRaw) != string(curMpvRaw) {
		if _, werr := mpvconf.AtomicWriteFile(mpvConfPath, nextMpvRaw); werr != nil {
			return werr
		}
	}
	return nil
}

func (s *Server) handleStoreShaderPresetsPost(w http.ResponseWriter, r *http.Request, env mpvenv.EnvInfo) {
	var req struct {
		PackageID string `json:"packageId"`
		PresetID  string `json:"presetId"`
		DryRun    bool   `json:"dryRun,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	pkgID := strings.TrimSpace(req.PackageID)
	presetID := strings.TrimSpace(req.PresetID)
	if pkgID == "" || presetID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_package_or_preset_id"})
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	lf := registry.LoadLockfile(env.ConfigDir)
	lp, ok := lf.Packages[pkgID]
	if !ok {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_installed"})
		return
	}
	if len(lp.Shaders) == 0 && len(lp.ShaderPresets) == 0 {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "package_has_no_shaders"})
		return
	}
	if !isValidPresetForLockedPackage(lp, presetID) {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_shader_preset"})
		return
	}

	sp := registry.LoadShaderPresets(env.ConfigDir)
	if sp.Active == nil {
		sp.Active = make(map[string]string)
	}
	if presetID == registry.DefaultShaderPresetID(lp.Shaders, lp.ShaderPresets) {
		delete(sp.Active, pkgID)
	} else {
		sp.Active[pkgID] = presetID
	}
	normSP, verr := registry.ValidateAndNormalizeShaderPresets(sp)
	if verr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": verr.Error()})
		return
	}

	kb := registry.LoadKeybindings(env.ConfigDir)
	mpvConfPath := filepath.Join(env.ConfigDir, "mpv.conf")
	managedPath := filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	curMpvRaw, _, _ := mpvconf.ReadFileWithRevision(mpvConfPath)
	curManagedRaw, _, _ := mpvconf.ReadFileWithRevision(managedPath)

	nextMpvRaw, nextManagedRaw, _, rerr := registry.RecomputeManagedConfigsWithState(env.ConfigDir, lf, nil, kb, normSP)
	if rerr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": rerr.Error()})
		return
	}
	managedDiff := mpvconf.ComputeUnifiedDiff(string(curManagedRaw), string(nextManagedRaw), mpvconf.ManagedRelPath)
	if req.DryRun {
		writeJSONResp(w, http.StatusOK, map[string]any{
			"ok": true, "dryRun": true, "managedDiff": managedDiff,
			"active": normSP.Active, "packages": buildShaderPackagesSummary(lf, normSP),
		})
		return
	}

	if env.MpvFound {
		dr, derr := mpvenv.DryRunConfigDiff(r.Context(), env.MpvBin, env.ConfigDir, string(curMpvRaw), string(curManagedRaw), string(nextMpvRaw), string(nextManagedRaw))
		if derr != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": derr.Error()})
			return
		}
		if !dr.OK {
			writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{"error": "dry_run_failed", "dryRun": dr})
			return
		}
	}

	if perr := persistShaderPresetFiles(env.ConfigDir, mpvConfPath, managedPath, normSP, curMpvRaw, nextMpvRaw, curManagedRaw, nextManagedRaw); perr != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": perr.Error()})
		return
	}

	// Clear any per-window Companion session override for this package and live-push glsl-shaders via IPC!
	s.clearSessionShaderOverride(pkgID)

	liveUpdated := s.broadcastShadersToMpv(r.Context(), env.ConfigDir, lf, normSP)
	s.adminSSE.Publish("store.changed", map[string]any{"lockfile": lf, "shaderPresets": normSP.Active})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok": true, "managedDiff": managedDiff, "active": normSP.Active,
		"packages": buildShaderPackagesSummary(lf, normSP), "liveUpdatedWindows": liveUpdated,
	})
}

func (s *Server) clearSessionShaderOverride(pkgID string) {
	s.sessionShadersMu.Lock()
	defer s.sessionShadersMu.Unlock()
	for winID, m := range s.sessionShaders {
		delete(m, pkgID)
		if len(m) == 0 {
			delete(s.sessionShaders, winID)
		}
	}
}

func (s *Server) broadcastShadersToMpv(ctx context.Context, configDir string, lf registry.Lockfile, sp registry.ShaderPresetsStore) int {
	targetCanon := canonicalConfigDir(configDir)
	if targetCanon == "" {
		return 0
	}
	listCtx, cancel := context.WithTimeout(ctx, 800*time.Millisecond)
	wins, err := s.rtIndex.ListWindows(listCtx)
	cancel()
	if err != nil || len(wins) == 0 {
		return 0
	}
	updated := 0
	for _, win := range wins {
		if strings.TrimSpace(win.MpvSocket) == "" || !samePath(win.MpvConfigDir, targetCanon) {
			continue
		}
		if _, _, perr := pushShadersToMpvWindow(ctx, win.MpvSocket, lf, sp); perr == nil {
			updated++
		}
	}
	return updated
}

func validateTapForAdd(tap registry.TapConfig) (registry.TapConfig, string) {
	tap.ID = strings.ToLower(strings.TrimSpace(tap.ID))
	tap.Name = strings.TrimSpace(tap.Name)
	tap.IndexURL = strings.TrimSpace(tap.IndexURL)
	tap.Official = false
	if tap.ID == "" || tap.ID == "official" || !reSafeTapID.MatchString(tap.ID) {
		return tap, "invalid_tap_id"
	}
	if tap.Name == "" {
		tap.Name = tap.ID
	}
	if _, err := registry.ValidateRegistryURL(tap.IndexURL); err != nil {
		return tap, "tap_url_must_be_https"
	}
	cleanMirrors := make([]string, 0, len(tap.Mirrors))
	for _, m := range tap.Mirrors {
		m = strings.TrimSpace(m)
		if m == "" {
			continue
		}
		if _, err := registry.ValidateRegistryURL(m); err != nil {
			return tap, "tap_mirror_url_must_be_https"
		}
		cleanMirrors = append(cleanMirrors, m)
	}
	tap.Mirrors = cleanMirrors

	for i := range tap.PublicKeys {
		tap.PublicKeys[i].KeyID = strings.TrimSpace(tap.PublicKeys[i].KeyID)
		tap.PublicKeys[i].PublicKeyHex = strings.TrimSpace(tap.PublicKeys[i].PublicKeyHex)
		rawPub, derr := hex.DecodeString(tap.PublicKeys[i].PublicKeyHex)
		if tap.PublicKeys[i].KeyID == "" || derr != nil || len(rawPub) != ed25519.PublicKeySize {
			return tap, "invalid_tap_ed25519_pubkey"
		}
	}
	if len(tap.PublicKeys) == 0 && !tap.AllowUnsigned {
		return tap, "tap_requires_pubkey_or_explicit_allow_unsigned"
	}
	return tap, ""
}

func handleStoreTapAdd(w http.ResponseWriter, configDir string, rawTap registry.TapConfig) {
	tap, errMsg := validateTapForAdd(rawTap)
	if errMsg != "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": errMsg})
		return
	}
	state, err := registry.MutateRegistryState(configDir, func(st *registry.RegistryState) error {
		for i := range st.Taps {
			if st.Taps[i].ID == tap.ID {
				st.Taps[i] = tap
				return nil
			}
		}
		st.Taps = append(st.Taps, tap)
		return nil
	})
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"taps": registry.ResolveTaps(state)})
}

func handleStoreTapRemove(w http.ResponseWriter, configDir, rawID string) {
	target := strings.TrimSpace(rawID)
	if target == "" || target == "official" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "cannot_remove_official_tap"})
		return
	}
	state, err := registry.MutateRegistryState(configDir, func(st *registry.RegistryState) error {
		filtered := make([]registry.TapConfig, 0, len(st.Taps))
		for _, t := range st.Taps {
			if t.ID != target {
				filtered = append(filtered, t)
			}
		}
		st.Taps = filtered
		delete(st.MaxSerialBySource, target)
		return nil
	})
	if err != nil {
		writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{"taps": registry.ResolveTaps(state)})
}

func (s *Server) handleStoreTaps(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		Action string             `json:"action"` // add | remove
		ID     string             `json:"id,omitempty"`
		Tap    registry.TapConfig `json:"tap,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env, _ := s.resolveEnvAndCaps(r.Context())
	switch req.Action {
	case "add":
		handleStoreTapAdd(w, env.ConfigDir, req.Tap)
	case "remove":
		handleStoreTapRemove(w, env.ConfigDir, req.ID)
	default:
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "unknown_action"})
	}
}
