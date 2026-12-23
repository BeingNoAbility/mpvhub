package studio

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

var reSafeScriptOptName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
var reSafeTapID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (s *Server) registerStoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/store/index", s.adminGuard.RequireAuth(s.handleStoreIndex, false))
	mux.HandleFunc("/api/admin/store/plan", s.adminGuard.RequireAuth(s.handleStorePlan, true))
	mux.HandleFunc("/api/admin/store/apply", s.adminGuard.RequireAuth(s.handleStoreApply, true))
	mux.HandleFunc("/api/admin/store/script-opts", s.adminGuard.RequireAuth(s.handleStoreScriptOpts, false))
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
				simLock.Packages[act.PackageID] = registry.LockedPackage{
					ID:             pkg.ID,
					Version:        pkg.Version,
					Status:         "enabled",
					MpvConfPatches: pkg.MpvConfPatches,
					Shaders:        pkg.Shaders,
					InputBindings:  pkg.InputBindings,
				}
			}
		}
	}
	if _, nextManaged, nextInput, derr := registry.RecomputeManagedConfigs(configDir, simLock, plan.ManagedOptions); derr == nil {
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
	writeJSONResp(w, http.StatusOK, map[string]any{
		"plan":          plan,
		"expired":       eff.Expired,
		"freezeWarning": eff.FreezeWarning,
		"previewOnly":   eff.PreviewOnly,
		"managedDiff":   mDiff,
		"inputConfDiff": iDiff,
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

	s.adminSSE.Publish("store.changed", map[string]any{"lockfile": nextLock})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":       true,
		"lockfile": nextLock,
		"plan":     plan,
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
			optName := strings.TrimSpace(req.ScriptOptsName)
			if optName == "" || !reSafeScriptOptName.MatchString(optName) || strings.Contains(optName, "..") {
				writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_script_opts_name"})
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
			secretKeys := registry.SecretOptionKeys(pkgPtr, lockedPtr)
			hasSecrets := len(secretKeys) > 0 || len(req.ClearSecrets) > 0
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
				// Write-only secret 3-state: empty/omitted preserves existing disk value unless listed in clearSecrets!
				if secretKeys[k] && v == "" && !clearSet[k] {
					continue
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

			var forceMode os.FileMode
			if hasSecrets {
				forceMode = 0o600
			}

			s.writeMu.Lock()
			curRaw, _, err := mpvconf.ReadFileWithRevision(confPath)
			if err != nil {
				s.writeMu.Unlock()
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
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

			// If any live L3 ext-v1 extension shares this exact canonical script-opts/*.conf, broadcast reload immediately.
			_, _ = s.broadcastReloadForConfigPath(r.Context(), confPath, "")

			form, _ := registry.DiscoverScriptOptsForm(env.ConfigDir, pkgPtr, lockedPtr)
			form.FileRevision = newRev
			writeJSONResp(w, http.StatusOK, form)
		}, true)(w, r)

	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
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
