package studio

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

var reSafeScriptOptName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
var reSafeTapID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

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
	var plan registry.ChangePlan
	var err error
	pctx := registry.PlanContext{
		SourceID:      eff.Tap.ID,
		MpvVersion:    mpvVer,
		MpvhubVersion: registry.AppVersion,
		UserInputKeys: userInputKeys,
		Keybindings:   registry.LoadKeybindings(env.ConfigDir),
	}
	if req.UpgradeAll {
		plan, _, err = registry.PlanUpgradeAll(eff.Index, lf, runtime.GOOS, runtime.GOARCH, pctx)
	} else {
		var recipe *registry.RecipeSpec
		if strings.TrimSpace(req.ShareCode) != "" {
			bundle, serr := registry.DecodeShareCode(req.ShareCode)
			if serr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": serr.Error()})
				return
			}
			rSpec := bundle.ToRecipeSpec()
			recipe = &rSpec
		} else if req.RecipeID != "" {
			recipe = findRecipe(eff.Index, req.RecipeID)
			if recipe == nil {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "recipe_not_found"})
				return
			}
		}
		plan, err = registry.PlanInstall(eff.Index, lf, req.Packages, recipe, runtime.GOOS, runtime.GOARCH, pctx)
	}
	if err != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
			"error":       err.Error(),
			"previewOnly": eff.PreviewOnly,
		})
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
		pctx := registry.PlanContext{
			SourceID:      eff.Tap.ID,
			MpvVersion:    mpvVer,
			MpvhubVersion: registry.AppVersion,
			UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw),
			Keybindings:   registry.LoadKeybindings(env.ConfigDir),
		}
		if req.UpgradeAll {
			plan, _, err = registry.PlanUpgradeAll(eff.Index, lf, runtime.GOOS, runtime.GOARCH, pctx)
		} else {
			var recipe *registry.RecipeSpec
			if strings.TrimSpace(req.ShareCode) != "" {
				bundle, serr := registry.DecodeShareCode(req.ShareCode)
				if serr != nil {
					writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": serr.Error()})
					return
				}
				rSpec := bundle.ToRecipeSpec()
				recipe = &rSpec
			} else if req.RecipeID != "" {
				recipe = findRecipe(eff.Index, req.RecipeID)
				if recipe == nil {
					writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "recipe_not_found"})
					return
				}
			}
			plan, err = registry.PlanInstall(eff.Index, lf, req.Packages, recipe, runtime.GOOS, runtime.GOARCH, pctx)
		}
		if err != nil {
			writeJSONResp(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
			return
		}
		idx = eff.Index
		source = eff.Tap
		expired = eff.Expired
	}

	// Pause new offline launches AND terminate any cached/inflight offline admin helper for targeted packages
	// BEFORE touching files on disk (prevents Windows ERROR_SHARING_VIOLATION during upgrade/disable/remove).
	if s.offlineExt != nil {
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
		defer resumeOffline()
		for _, id := range offlineTargets {
			s.offlineExt.Stop(id)
		}
	}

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

func (s *Server) handleStoreScriptOpts(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		pkgID := strings.TrimSpace(r.URL.Query().Get("packageId"))
		tapID := strings.TrimSpace(r.URL.Query().Get("tap"))
		if pkgID == "" {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_package_id"})
			return
		}
		lf := registry.LoadLockfile(env.ConfigDir)
		var lockedPtr *registry.LockedPackage
		if lp, ok := lf.Packages[pkgID]; ok {
			lpCopy := lp
			lockedPtr = &lpCopy
		}
		lookupTap := tapID
		if lockedPtr != nil && lockedPtr.SourceID != "" && lockedPtr.SourceID != "local-dev" {
			lookupTap = lockedPtr.SourceID
		}
		var pkgPtr *registry.PackageManifest
		if lockedPtr == nil {
			eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, lookupTap)
			for i := range eff.Index.Packages {
				if eff.Index.Packages[i].ID == pkgID {
					pkgPtr = &eff.Index.Packages[i]
					break
				}
			}
		} else if lockedPtr.SourceID != "local-dev" {
			eff := registry.FetchEffectiveIndexWithOptions(r.Context(), env.ConfigDir, lookupTap, registry.FetchOptions{CacheOnly: true})
			for i := range eff.Index.Packages {
				if eff.Index.Packages[i].ID == pkgID {
					pkgPtr = &eff.Index.Packages[i]
					break
				}
			}
		}
		if lockedPtr == nil && pkgPtr == nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_found"})
			return
		}
		form, err := registry.DiscoverScriptOptsForm(env.ConfigDir, pkgPtr, lockedPtr)
		if err != nil {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if strings.EqualFold(strings.TrimSpace(form.ScriptOptsName), "mpvhub") {
			writeJSONResp(w, http.StatusForbidden, map[string]string{"error": "protected_script_opts_name"})
			return
		}
		writeJSONResp(w, http.StatusOK, form)

	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				PackageID        string                `json:"packageId"`
				TapID            string                `json:"tapId,omitempty"`
				ScriptOptsName   string                `json:"scriptOptsName"`
				Updates          map[string]string     `json:"updates"`
				ClearSecrets     []string              `json:"clearSecrets,omitempty"`
				ExpectedRevision *mpvconf.FileRevision `json:"expectedRevision,omitempty"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&req); err != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
				return
			}
			req.PackageID = strings.TrimSpace(req.PackageID)
			if req.PackageID == "" {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_package_id"})
				return
			}
			optName := strings.TrimSpace(req.ScriptOptsName)
			if optName == "" || !reSafeScriptOptName.MatchString(optName) || strings.Contains(optName, "..") {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_script_opts_name"})
				return
			}
			if strings.EqualFold(optName, "mpvhub") {
				writeJSONResp(w, http.StatusForbidden, map[string]string{"error": "protected_script_opts_name"})
				return
			}

			lf := registry.LoadLockfile(env.ConfigDir)
			var lockedPtr *registry.LockedPackage
			if lp, ok := lf.Packages[req.PackageID]; ok {
				lpCopy := lp
				lockedPtr = &lpCopy
			}
			lookupTap := req.TapID
			if lockedPtr != nil && lockedPtr.SourceID != "" && lockedPtr.SourceID != "local-dev" {
				lookupTap = lockedPtr.SourceID
			}
			var pkgPtr *registry.PackageManifest
			if lockedPtr == nil {
				eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, lookupTap)
				for i := range eff.Index.Packages {
					if eff.Index.Packages[i].ID == req.PackageID {
						pkgPtr = &eff.Index.Packages[i]
						break
					}
				}
			} else if lockedPtr.SourceID != "local-dev" {
				eff := registry.FetchEffectiveIndexWithOptions(r.Context(), env.ConfigDir, lookupTap, registry.FetchOptions{CacheOnly: true})
				for i := range eff.Index.Packages {
					if eff.Index.Packages[i].ID == req.PackageID {
						pkgPtr = &eff.Index.Packages[i]
						break
					}
				}
			}
			if lockedPtr == nil && pkgPtr == nil {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_found"})
				return
			}
			if !scriptOptsOwnedByPackage(env.ConfigDir, optName, pkgPtr, lockedPtr) {
				writeJSONResp(w, http.StatusForbidden, map[string]string{"error": "script_opts_not_owned_by_package"})
				return
			}

			secretKeys := registry.SecretOptionKeys(pkgPtr, lockedPtr)
			isSecretKey := func(k string) bool {
				return secretKeys[k] || registry.IsSensitiveScriptOptKeyName(k)
			}
			hasSecrets := len(secretKeys) > 0 || len(req.ClearSecrets) > 0
			if lockedPtr != nil && lockedPtr.Extension != nil && lockedPtr.Extension.ConfigMode == "0600" {
				hasSecrets = true
			}
			if pkgPtr != nil && pkgPtr.Extension != nil && pkgPtr.Extension.ConfigMode == "0600" {
				hasSecrets = true
			}
			clearSet := make(map[string]bool, len(req.ClearSecrets))
			for _, sk := range req.ClearSecrets {
				clearSet[strings.TrimSpace(sk)] = true
			}

			cleanUpdates := make(map[string]string, len(req.Updates))
			for k, v := range req.Updates {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if k == "" || strings.ContainsAny(k, "\r\n=") || strings.ContainsAny(v, "\r\n") {
					continue
				}
				if isSecretKey(k) {
					hasSecrets = true
					// Write-only secret 3-state: empty/omitted preserves existing disk value unless listed in clearSecrets!
					if v == "" && !clearSet[k] {
						continue
					}
				}
				cleanUpdates[k] = v
			}
			for sk := range clearSet {
				if sk != "" && !strings.ContainsAny(sk, "\r\n=") {
					cleanUpdates[sk] = ""
				}
			}

			confPath, perr := ResolveSafeScriptOptsPath(env.ConfigDir, "script-opts/"+optName+".conf")
			if perr != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
				return
			}

			s.writeMu.Lock()
			curRaw, _, err := mpvconf.ReadFileWithRevision(confPath)
			if err != nil {
				s.writeMu.Unlock()
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			prevKV, _ := mpvconf.ParseScriptOpts(curRaw)
			if existingFileIs0600(confPath) {
				hasSecrets = true
			}
			if !hasSecrets {
				for k := range prevKV {
					if isSecretKey(k) {
						hasSecrets = true
						break
					}
				}
			}
			var forceMode os.FileMode
			if hasSecrets {
				forceMode = 0o600
			}
			nextRaw := mpvconf.UpdateScriptOpts(curRaw, cleanUpdates)
			snapRoot := mpvconf.SnapshotsDir(env.ConfigDir)
			newRev, conflict, werr := mpvconf.AtomicWriteWithCASMode(env.ConfigDir, confPath, snapRoot, "script-opts-"+optName, nextRaw, req.ExpectedRevision, forceMode, hasSecrets)
			s.writeMu.Unlock()

			if conflict != nil {
				writeJSONResp(w, http.StatusConflict, conflict)
				return
			}
			if werr != nil {
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
				return
			}

			// Compute changed non-secret keys for live IPC push (STRICTLY never push secret fields!).
			livePush := make(map[string]string)
			secretChanged := len(clearSet) > 0
			for k, v := range cleanUpdates {
				if isSecretKey(k) || clearSet[k] {
					secretChanged = true
					continue
				}
				prevVal, existed := prevKV[k]
				if !existed || strings.TrimSpace(prevVal) != v {
					livePush[k] = v
				}
			}
			liveUpdated := 0
			if len(livePush) > 0 {
				liveUpdated = s.broadcastScriptOptsToMpv(r.Context(), env.ConfigDir, optName, livePush)
			}

			// If any live L3 ext-v1 extension shares this exact canonical script-opts/*.conf, broadcast reload immediately.
			_, _ = s.broadcastReloadForConfigPath(r.Context(), confPath, "")

			form, _ := registry.DiscoverScriptOptsForm(env.ConfigDir, pkgPtr, lockedPtr)
			form.FileRevision = newRev
			form.LiveUpdatedWindows = liveUpdated
			form.SecretSavedRequiresRestart = secretChanged
			writeJSONResp(w, http.StatusOK, form)
		}, true)(w, r)

	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func scriptOptsOwnedByPackage(mpvConfigDir, optName string, pkg *registry.PackageManifest, locked *registry.LockedPackage) bool {
	if strings.EqualFold(strings.TrimSpace(optName), "mpvhub") {
		return false
	}
	matchName := func(candidate string) bool {
		c := strings.TrimSpace(candidate)
		if c == "" {
			return false
		}
		if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
			return strings.EqualFold(c, optName)
		}
		return c == optName
	}
	if pkg != nil && matchName(pkg.ScriptOptsName) {
		return true
	}
	if locked != nil {
		if matchName(locked.ScriptOptsName) {
			return true
		}
		for _, f := range locked.Files {
			rel := filepath.ToSlash(strings.TrimSpace(f.Path))
			if strings.HasPrefix(rel, "script-opts/") && strings.HasSuffix(strings.ToLower(rel), ".conf") {
				base := filepath.Base(rel)
				name := strings.TrimSuffix(base, filepath.Ext(base))
				if matchName(name) {
					return true
				}
			}
		}
	}
	if form, err := registry.DiscoverScriptOptsForm(mpvConfigDir, pkg, locked); err == nil {
		if matchName(form.ScriptOptsName) {
			return true
		}
	}
	return false
}

func canonicalPath(p string) string {
	d := strings.TrimSpace(p)
	if d == "" {
		return ""
	}
	if abs, err := filepath.Abs(d); err == nil {
		d = abs
	}
	if resolved, err := resolveExistingBase(d); err == nil && resolved != "" {
		d = resolved
	}
	return filepath.Clean(d)
}

func samePath(a, b string) bool {
	ca := canonicalPath(a)
	cb := canonicalPath(b)
	if ca == "" || cb == "" {
		return false
	}
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.EqualFold(ca, cb)
	}
	return ca == cb
}

func canonicalConfigDir(dir string) string {
	return canonicalPath(dir)
}

func hasCtrlByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// broadcastScriptOptsToMpv pushes changed non-secret script-opts keys live to all running mpv windows
// sharing the exact canonical MpvConfigDir via `change-list script-opts append <name>-<key>=<val>`
// plus a trailing `script-message mpvhub-script-opts-updated <name>` notification.
func (s *Server) broadcastScriptOptsToMpv(ctx context.Context, configDir, optName string, updates map[string]string) int {
	if len(updates) == 0 || optName == "" || hasCtrlByte(optName) {
		return 0
	}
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
	var keys []string
	for k, v := range updates {
		if k == "" || hasCtrlByte(k) || hasCtrlByte(v) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return 0
	}
	updated := 0
	for _, win := range wins {
		if strings.TrimSpace(win.MpvSocket) == "" {
			continue
		}
		if !samePath(win.MpvConfigDir, targetCanon) {
			continue
		}
		wctx, wcancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		client, cerr := mpvipc.Connect(wctx, win.MpvSocket)
		if cerr != nil {
			wcancel()
			continue
		}
		ok := true
		for _, k := range keys {
			entry := optName + "-" + k + "=" + updates[k]
			if _, cmdErr := client.Command(wctx, []any{"change-list", "script-opts", "append", entry}); cmdErr != nil {
				ok = false
				break
			}
		}
		if ok {
			_, _ = client.Command(wctx, []any{"script-message", "mpvhub-script-opts-updated", optName})
			updated++
		}
		client.Close()
		wcancel()
	}
	return updated
}

// broadcastLocaleToMpv pushes user-data/mpvhub-locale to all running mpv windows sharing configDir.
func (s *Server) broadcastLocaleToMpv(ctx context.Context, configDir, locale string) int {
	if strings.TrimSpace(locale) == "" || hasCtrlByte(locale) {
		return 0
	}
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
		if strings.TrimSpace(win.MpvSocket) == "" {
			continue
		}
		if !samePath(win.MpvConfigDir, targetCanon) {
			continue
		}
		wctx, wcancel := context.WithTimeout(ctx, 1200*time.Millisecond)
		client, cerr := mpvipc.Connect(wctx, win.MpvSocket)
		if cerr != nil {
			wcancel()
			continue
		}
		if err := client.SetProperty(wctx, "user-data/mpvhub-locale", locale); err == nil {
			updated++
		}
		client.Close()
		wcancel()
	}
	return updated
}

func (s *Server) handleStoreKeybindings(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		pkgID := strings.TrimSpace(r.URL.Query().Get("packageId"))
		allMode := pkgID == "" || r.URL.Query().Get("all") == "1"
		lf := registry.LoadLockfile(env.ConfigDir)
		kb := registry.LoadKeybindings(env.ConfigDir)
		inputRaw, rev, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
		userKeys := mpvconf.ParseUserInputKeys(inputRaw)
		if allMode {
			bindings, occupied := registry.ResolveGlobalKeybindings(env.ConfigDir, lf, kb, userKeys)
			writeJSONResp(w, http.StatusOK, map[string]any{
				"bindings":          bindings,
				"occupied":          occupied,
				"inputConfRevision": rev,
			})
			return
		}
		if _, ok := lf.Packages[pkgID]; !ok {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_installed"})
			return
		}
		bindings, occupied := registry.ResolvePackageBindings(env.ConfigDir, pkgID, lf, kb, userKeys)
		writeJSONResp(w, http.StatusOK, map[string]any{
			"packageId":         pkgID,
			"bindings":          bindings,
			"occupied":          occupied,
			"inputConfRevision": rev,
		})

	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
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

			allowedCmds := make(map[string]string, len(lp.InputBindings))
			for _, b := range lp.InputBindings {
				allowedCmds[mpvconf.NormalizeBindingCommand(b.Command)] = strings.TrimSpace(b.Key)
			}

			kb := registry.LoadKeybindings(env.ConfigDir)
			if kb.Overrides == nil {
				kb.Overrides = make(map[string]map[string]registry.KeybindingOverride)
			}
			if req.ResetAll {
				delete(kb.Overrides, pkgID)
			} else {
				nextPkgOv := make(map[string]registry.KeybindingOverride)
				for rawCmd, ov := range req.Overrides {
					normCmd := mpvconf.NormalizeBindingCommand(rawCmd)
					defKey, exists := allowedCmds[normCmd]
					if !exists {
						writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "unknown_binding_command: " + rawCmd})
						return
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
						writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_hotkey: " + k})
						return
					}
					nextPkgOv[normCmd] = registry.KeybindingOverride{Key: k, Disabled: false}
				}
				if len(nextPkgOv) == 0 {
					delete(kb.Overrides, pkgID)
				} else {
					kb.Overrides[pkgID] = nextPkgOv
				}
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
					"ok":            true,
					"dryRun":        true,
					"packageId":     pkgID,
					"inputConfDiff": inputDiff,
					"bindings":      bindings,
					"occupied":      occupied,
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
			_, nextRev, _ := mpvconf.ReadFileWithRevision(inputPath)
			s.adminSSE.Publish("store.changed", map[string]any{"lockfile": lf})
			writeJSONResp(w, http.StatusOK, map[string]any{
				"ok":                true,
				"packageId":         pkgID,
				"inputConfDiff":     inputDiff,
				"bindings":          bindings,
				"occupied":          occupied,
				"inputConfRevision": nextRev,
			})
		}, true)(w, r)

	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func (s *Server) handleStoreShaderPresets(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		lf := registry.LoadLockfile(env.ConfigDir)
		sp := registry.LoadShaderPresets(env.ConfigDir)
		writeJSONResp(w, http.StatusOK, map[string]any{
			"active":   sp.Active,
			"packages": buildShaderPackagesSummary(lf, sp),
		})

	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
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
			defaultID := registry.DefaultShaderPresetID(lp.Shaders, lp.ShaderPresets)
			if presetID == defaultID {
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
					"ok":          true,
					"dryRun":      true,
					"managedDiff": managedDiff,
					"active":      normSP.Active,
					"packages":    buildShaderPackagesSummary(lf, normSP),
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
					writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
						"error":  "dry_run_failed",
						"dryRun": dr,
					})
					return
				}
			}

			if _, serr := mpvconf.CreateSnapshot(env.ConfigDir, "", "shader-preset-save", []string{"mpv.conf", mpvconf.ManagedRelPath, registry.ShaderPresetsRelPath}); serr != nil {
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
				return
			}
			if serr := registry.SaveShaderPresets(env.ConfigDir, normSP); serr != nil {
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": serr.Error()})
				return
			}
			if string(nextManagedRaw) != string(curManagedRaw) {
				if _, werr := mpvconf.AtomicWriteFile(managedPath, nextManagedRaw); werr != nil {
					writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
					return
				}
			}
			if string(nextMpvRaw) != string(curMpvRaw) {
				if _, werr := mpvconf.AtomicWriteFile(mpvConfPath, nextMpvRaw); werr != nil {
					writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": werr.Error()})
					return
				}
			}

			// Clear any per-window Companion session override for this package and live-push glsl-shaders via IPC!
			s.sessionShadersMu.Lock()
			for winID, m := range s.sessionShaders {
				delete(m, pkgID)
				if len(m) == 0 {
					delete(s.sessionShaders, winID)
				}
			}
			s.sessionShadersMu.Unlock()

			liveUpdated := s.broadcastShadersToMpv(r.Context(), env.ConfigDir, lf, normSP)
			s.adminSSE.Publish("store.changed", map[string]any{
				"lockfile":      lf,
				"shaderPresets": normSP.Active,
			})
			writeJSONResp(w, http.StatusOK, map[string]any{
				"ok":                 true,
				"managedDiff":        managedDiff,
				"active":             normSP.Active,
				"packages":           buildShaderPackagesSummary(lf, normSP),
				"liveUpdatedWindows": liveUpdated,
			})
		}, true)(w, r)

	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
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
		if strings.TrimSpace(win.MpvSocket) == "" {
			continue
		}
		if !samePath(win.MpvConfigDir, targetCanon) {
			continue
		}
		if _, _, perr := pushShadersToMpvWindow(ctx, win.MpvSocket, lf, sp); perr == nil {
			updated++
		}
	}
	return updated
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
		tap := req.Tap
		tap.ID = strings.ToLower(strings.TrimSpace(tap.ID))
		tap.Name = strings.TrimSpace(tap.Name)
		tap.IndexURL = strings.TrimSpace(tap.IndexURL)
		tap.Official = false
		if tap.ID == "" || tap.ID == "official" || !reSafeTapID.MatchString(tap.ID) {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_tap_id"})
			return
		}
		if tap.Name == "" {
			tap.Name = tap.ID
		}
		if _, err := registry.ValidateRegistryURL(tap.IndexURL); err != nil {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tap_url_must_be_https"})
			return
		}
		cleanMirrors := make([]string, 0, len(tap.Mirrors))
		for _, m := range tap.Mirrors {
			m = strings.TrimSpace(m)
			if m == "" {
				continue
			}
			if _, err := registry.ValidateRegistryURL(m); err != nil {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tap_mirror_url_must_be_https"})
				return
			}
			cleanMirrors = append(cleanMirrors, m)
		}
		tap.Mirrors = cleanMirrors

		for i := range tap.PublicKeys {
			tap.PublicKeys[i].KeyID = strings.TrimSpace(tap.PublicKeys[i].KeyID)
			tap.PublicKeys[i].PublicKeyHex = strings.TrimSpace(tap.PublicKeys[i].PublicKeyHex)
			rawPub, derr := hex.DecodeString(tap.PublicKeys[i].PublicKeyHex)
			if tap.PublicKeys[i].KeyID == "" || derr != nil || len(rawPub) != ed25519.PublicKeySize {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_tap_ed25519_pubkey"})
				return
			}
		}
		if len(tap.PublicKeys) == 0 && !tap.AllowUnsigned {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tap_requires_pubkey_or_explicit_allow_unsigned"})
			return
		}

		state, err := registry.MutateRegistryState(env.ConfigDir, func(st *registry.RegistryState) error {
			replaced := false
			for i := range st.Taps {
				if st.Taps[i].ID == tap.ID {
					st.Taps[i] = tap
					replaced = true
					break
				}
			}
			if !replaced {
				st.Taps = append(st.Taps, tap)
			}
			return nil
		})
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"taps": registry.ResolveTaps(state)})

	case "remove":
		target := strings.TrimSpace(req.ID)
		if target == "" || target == "official" {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "cannot_remove_official_tap"})
			return
		}
		state, err := registry.MutateRegistryState(env.ConfigDir, func(st *registry.RegistryState) error {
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

	default:
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "unknown_action"})
	}
}
