package studio

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func (s *Server) registerStoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/store/index", s.adminGuard.RequireAuth(s.handleStoreIndex, false))
	mux.HandleFunc("/api/admin/store/plan", s.adminGuard.RequireAuth(s.handleStorePlan, true))
	mux.HandleFunc("/api/admin/store/apply", s.adminGuard.RequireAuth(s.handleStoreApply, true))
	mux.HandleFunc("/api/admin/store/script-opts", s.adminGuard.RequireAuth(s.handleStoreScriptOpts, false))
	mux.HandleFunc("/api/admin/store/keybindings", s.adminGuard.RequireAuth(s.handleStoreKeybindings, false))
	mux.HandleFunc("/api/admin/store/shader-presets", s.adminGuard.RequireAuth(s.handleStoreShaderPresets, false))
	mux.HandleFunc("/api/admin/store/taps", s.adminGuard.RequireAuth(s.handleStoreTaps, true))
	mux.HandleFunc("/api/admin/store/share/export", s.adminGuard.RequireAuth(s.handleStoreShareExport, false))
}

func (s *Server) handleStoreShareExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	env, _ := s.resolveEnvAndCaps(r.Context())
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	code, bundle, err := registry.ExportShareCode(env.ConfigDir, name)
	if err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"code":    code,
		"byteLen": len(code),
		"bundle":  bundle,
	})
}

func (s *Server) handleStoreIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	env, _ := s.resolveEnvAndCaps(r.Context())
	tapID := strings.TrimSpace(r.URL.Query().Get("tap"))
	forceRefresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	eff := registry.FetchEffectiveIndexWithOptions(r.Context(), env.ConfigDir, tapID, registry.FetchOptions{
		ForceRefresh: forceRefresh,
	})
	lf := registry.LoadLockfile(env.ConfigDir)
	sp := registry.LoadShaderPresets(env.ConfigDir)
	writeJSONResp(w, http.StatusOK, map[string]any{
		"tap":           eff.Tap,
		"taps":          eff.Taps,
		"index":         eff.Index,
		"envelope":      eff.Envelope,
		"verifiedKeyId": eff.VerifiedKeyID,
		"unsigned":      eff.Unsigned,
		"expired":       eff.Expired,
		"freezeWarning": eff.FreezeWarning,
		"mirrorUsed":    eff.MirrorUsed,
		"fromCache":     eff.FromCache,
		"staleCache":    eff.StaleCache,
		"cachedAt":      eff.CachedAt,
		"previewOnly":   eff.PreviewOnly,
		"securityError": eff.SecurityError,
		"fetchError":    eff.FetchError,
		"stateWarning":  eff.StateWarning,
		"lockfile":      lf,
		"shaderPresets": sp.Active,
		"os":            runtime.GOOS,
		"arch":          runtime.GOARCH,
		"configDir":     env.ConfigDir,
		"mpvFound":      env.MpvFound,
	})
}

type storePlanRequest struct {
	TapID                  string   `json:"tapId,omitempty"`
	Packages               []string `json:"packages,omitempty"`
	RecipeID               string   `json:"recipeId,omitempty"`
	ShareCode              string   `json:"shareCode,omitempty"`
	UpgradeAll             bool     `json:"upgradeAll,omitempty"`
	RemovePackageID        string   `json:"removePackageId,omitempty"`
	TogglePackageID        string   `json:"togglePackageId,omitempty"`
	ToggleEnabled          *bool    `json:"toggleEnabled,omitempty"`
	ForceOverwriteModified bool     `json:"forceOverwriteModified,omitempty"`
}

func findRecipe(idx registry.RegistryIndex, id string) *registry.RecipeSpec {
	if id == "" {
		return nil
	}
	for i := range idx.Recipes {
		if idx.Recipes[i].ID == id {
			return &idx.Recipes[i]
		}
	}
	return nil
}

func resolveStoreRecipe(idx registry.RegistryIndex, req storePlanRequest) (*registry.RecipeSpec, int, string) {
	if strings.TrimSpace(req.ShareCode) != "" {
		bundle, serr := registry.DecodeShareCode(req.ShareCode)
		if serr != nil {
			return nil, http.StatusBadRequest, serr.Error()
		}
		rSpec := bundle.ToRecipeSpec()
		return &rSpec, 0, ""
	}
	if req.RecipeID != "" {
		recipe := findRecipe(idx, req.RecipeID)
		if recipe == nil {
			return nil, http.StatusNotFound, "recipe_not_found"
		}
		return recipe, 0, ""
	}
	return nil, 0, ""
}

func buildStoreIndexPlan(eff registry.EffectiveIndexResult, lf registry.Lockfile, configDir, mpvVer string, userInputKeys map[string]string, req storePlanRequest) (registry.ChangePlan, int, string) {
	pctx := registry.PlanContext{
		SourceID:      eff.Tap.ID,
		MpvVersion:    mpvVer,
		MpvhubVersion: registry.AppVersion,
		UserInputKeys: userInputKeys,
		Keybindings:   registry.LoadKeybindings(configDir),
	}
	if req.UpgradeAll {
		plan, _, err := registry.PlanUpgradeAll(eff.Index, lf, runtime.GOOS, runtime.GOARCH, pctx)
		if err != nil {
			return registry.ChangePlan{}, http.StatusUnprocessableEntity, err.Error()
		}
		return plan, 0, ""
	}
	recipe, status, errMsg := resolveStoreRecipe(eff.Index, req)
	if status != 0 {
		return registry.ChangePlan{}, status, errMsg
	}
	plan, err := registry.PlanInstall(eff.Index, lf, req.Packages, recipe, runtime.GOOS, runtime.GOARCH, pctx)
	if err != nil {
		return registry.ChangePlan{}, http.StatusUnprocessableEntity, err.Error()
	}
	return plan, 0, ""
}

func computePlanDiffs(configDir string, lf registry.Lockfile, idx registry.RegistryIndex, plan registry.ChangePlan) (managedDiff, inputConfDiff string) {
	if configDir == "" {
		return "", ""
	}
	curManagedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(configDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	curInputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(configDir, "input.conf"))
	simLock := registry.Lockfile{Version: lf.Version, Packages: make(map[string]registry.LockedPackage, len(lf.Packages))}
	for k, v := range lf.Packages {
		simLock.Packages[k] = v
	}
	byID := make(map[string]registry.PackageManifest, len(idx.Packages))
	for _, p := range idx.Packages {
		byID[p.ID] = p
	}
	for _, act := range plan.Actions {
		switch act.Kind {
		case "disable":
			if lp, ok := simLock.Packages[act.PackageID]; ok {
				lp.Status = "disabled"
				simLock.Packages[act.PackageID] = lp
			}
		case "enable":
			if lp, ok := simLock.Packages[act.PackageID]; ok {
				lp.Status = "enabled"
				simLock.Packages[act.PackageID] = lp
			}
		case "remove":
			delete(simLock.Packages, act.PackageID)
		case "install", "upgrade":
			if pkg, ok := byID[act.PackageID]; ok {
				_, effPatches, effBindings := registry.ResolveEffectiveOSManifest(pkg, runtime.GOOS)
				simLock.Packages[act.PackageID] = registry.LockedPackage{
					ID:             pkg.ID,
					Version:        pkg.Version,
					Status:         "enabled",
					MpvConfPatches: effPatches,
					Shaders:        pkg.Shaders,
					ShaderPresets:  pkg.ShaderPresets,
					InputBindings:  effBindings,
				}
			}
		}
	}
	kb := registry.LoadKeybindings(configDir)
	sp := registry.LoadShaderPresets(configDir)
	for k, v := range plan.ShaderPresets {
		sp.Active[k] = v
	}
	if _, nextManaged, nextInput, derr := registry.RecomputeManagedConfigsWithState(configDir, simLock, plan.ManagedOptions, kb, sp); derr == nil {
		managedDiff = mpvconf.ComputeUnifiedDiff(string(curManagedRaw), string(nextManaged), mpvconf.ManagedRelPath)
		inputConfDiff = mpvconf.ComputeUnifiedDiff(string(curInputRaw), string(nextInput), "input.conf")
	}
	return managedDiff, inputConfDiff
}

func (s *Server) handleStorePlan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req storePlanRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	env, caps := s.resolveEnvAndCaps(r.Context())
	lf := registry.LoadLockfile(env.ConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	userInputKeys := mpvconf.ParseUserInputKeys(inputRaw)
	mpvVer := ""
	if caps != nil {
		mpvVer = caps.Version
	}

	if strings.TrimSpace(req.RemovePackageID) != "" {
		plan, err := registry.PlanRemove(lf, strings.TrimSpace(req.RemovePackageID))
		if err != nil {
			writeJSONResp(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		mDiff, iDiff := computePlanDiffs(env.ConfigDir, lf, registry.RegistryIndex{}, plan)
		writeJSONResp(w, http.StatusOK, map[string]any{
			"plan":          plan,
			"managedDiff":   mDiff,
			"inputConfDiff": iDiff,
		})
		return
	}

	if strings.TrimSpace(req.TogglePackageID) != "" && req.ToggleEnabled != nil {
		plan, err := registry.PlanToggle(lf, strings.TrimSpace(req.TogglePackageID), *req.ToggleEnabled, registry.PlanContext{
			UserInputKeys: userInputKeys,
			Keybindings:   registry.LoadKeybindings(env.ConfigDir),
		})
		if err != nil {
			writeJSONResp(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		mDiff, iDiff := computePlanDiffs(env.ConfigDir, lf, registry.RegistryIndex{}, plan)
		writeJSONResp(w, http.StatusOK, map[string]any{
			"plan":          plan,
			"managedDiff":   mDiff,
			"inputConfDiff": iDiff,
		})
		return
	}

	eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, req.TapID)
	if eff.SecurityError != "" {
		writeJSONResp(w, http.StatusForbidden, map[string]string{"error": eff.SecurityError})
		return
	}
	plan, status, errMsg := buildStoreIndexPlan(eff, lf, env.ConfigDir, mpvVer, userInputKeys, req)
	if status != 0 {
		if status == http.StatusUnprocessableEntity {
			writeJSONResp(w, status, map[string]any{"error": errMsg, "previewOnly": eff.PreviewOnly})
		} else {
			writeJSONResp(w, status, map[string]string{"error": errMsg})
		}
		return
	}

	mDiff, iDiff := computePlanDiffs(env.ConfigDir, lf, eff.Index, plan)
	scriptOptsDiffs, soWarns, soErr := registry.ComputeScriptOptsDefaultsDiffs(env.ConfigDir, lf, eff.Index, plan)
	if soErr != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
			"error":       soErr.Error(),
			"previewOnly": eff.PreviewOnly,
		})
		return
	}
	if len(soWarns) > 0 {
		plan.Warnings = append(plan.Warnings, soWarns...)
	}
	writeJSONResp(w, http.StatusOK, map[string]any{
		"plan":            plan,
		"expired":         eff.Expired,
		"freezeWarning":   eff.FreezeWarning,
		"previewOnly":     eff.PreviewOnly,
		"managedDiff":     mDiff,
		"inputConfDiff":   iDiff,
		"scriptOptsDiffs": scriptOptsDiffs,
	})
}

func (s *Server) pauseAndStopOfflineForPlan(plan registry.ChangePlan, req storePlanRequest) func() {
	if s.offlineExt == nil {
		return func() {}
	}
	var offlineTargets []string
	for _, act := range plan.Actions {
		offlineTargets = append(offlineTargets, act.PackageID)
	}
	if req.RemovePackageID != "" {
		offlineTargets = append(offlineTargets, strings.TrimSpace(req.RemovePackageID))
	}
	if req.TogglePackageID != "" {
		offlineTargets = append(offlineTargets, strings.TrimSpace(req.TogglePackageID))
	}
	resumeOffline := s.offlineExt.Pause(offlineTargets)
	for _, id := range offlineTargets {
		s.offlineExt.Stop(id)
	}
	return resumeOffline
}

func (s *Server) handleStoreApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req storePlanRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&req); err != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	env, caps := s.resolveEnvAndCaps(r.Context())
	lf := registry.LoadLockfile(env.ConfigDir)
	mpvVer := ""
	if caps != nil {
		mpvVer = caps.Version
	}

	var (
		plan    registry.ChangePlan
		idx     registry.RegistryIndex
		source  registry.TapConfig
		expired bool
		err     error
	)

	if strings.TrimSpace(req.RemovePackageID) != "" {
		plan, err = registry.PlanRemove(lf, strings.TrimSpace(req.RemovePackageID))
		if err != nil {
			writeJSONResp(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
	} else if strings.TrimSpace(req.TogglePackageID) != "" && req.ToggleEnabled != nil {
		plan, err = registry.PlanToggle(lf, strings.TrimSpace(req.TogglePackageID), *req.ToggleEnabled)
		if err != nil {
			writeJSONResp(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
	} else {
		eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, req.TapID)
		if eff.SecurityError != "" {
			writeJSONResp(w, http.StatusForbidden, map[string]string{"error": eff.SecurityError})
			return
		}
		if eff.PreviewOnly {
			writeJSONResp(w, http.StatusServiceUnavailable, map[string]string{
				"error": "offline preview mode cannot install packages; connect to a verified signed registry or add a Tap first",
			})
			return
		}
		inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
		var status int
		var errMsg string
		plan, status, errMsg = buildStoreIndexPlan(eff, lf, env.ConfigDir, mpvVer, mpvconf.ParseUserInputKeys(inputRaw), req)
		if status != 0 {
			writeJSONResp(w, status, map[string]string{"error": errMsg})
			return
		}
		idx = eff.Index
		source = eff.Tap
		expired = eff.Expired
	}

	// Pause new offline launches AND terminate any cached/inflight offline admin helper for targeted packages
	// BEFORE touching files on disk (prevents Windows ERROR_SHARING_VIOLATION during upgrade/disable/remove).
	resumeOffline := s.pauseAndStopOfflineForPlan(plan, req)
	defer resumeOffline()

	nextLock, err := registry.ApplyChangePlan(r.Context(), registry.ApplyOptions{
		MpvConfigDir:           env.ConfigDir,
		MpvBin:                 env.MpvBin,
		IndexExpired:           expired,
		ForceOverwriteModified: req.ForceOverwriteModified,
		OnProgress: func(step, detail string) {
			s.adminSSE.Publish("store.progress", map[string]any{
				"step":   step,
				"detail": detail,
			})
		},
	}, idx, source, plan)
	if err != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}

	sp := registry.LoadShaderPresets(env.ConfigDir)
	s.adminSSE.Publish("store.changed", map[string]any{"lockfile": nextLock, "shaderPresets": sp.Active})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":            true,
		"lockfile":      nextLock,
		"shaderPresets": sp.Active,
		"plan":          plan,
	})
}
