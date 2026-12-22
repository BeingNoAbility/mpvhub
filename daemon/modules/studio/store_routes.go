package studio

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BeingNoAbility/mpvhub/daemon/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/daemon/pkg/registry"
)

var reSafeScriptOptName = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
var reSafeTapID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (s *Server) registerStoreRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/admin/store/index", s.adminGuard.RequireAuth(s.handleStoreIndex, false))
	mux.HandleFunc("/api/admin/store/plan", s.adminGuard.RequireAuth(s.handleStorePlan, true))
	mux.HandleFunc("/api/admin/store/apply", s.adminGuard.RequireAuth(s.handleStoreApply, true))
	mux.HandleFunc("/api/admin/store/toggle", s.adminGuard.RequireAuth(s.handleStoreToggle, true))
	mux.HandleFunc("/api/admin/store/script-opts", s.adminGuard.RequireAuth(s.handleStoreScriptOpts, false))
	mux.HandleFunc("/api/admin/store/taps", s.adminGuard.RequireAuth(s.handleStoreTaps, true))
}

func (s *Server) handleStoreIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	env, _ := s.resolveEnvAndCaps(r.Context())
	tapID := strings.TrimSpace(r.URL.Query().Get("tap"))
	eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, tapID)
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
		"previewOnly":   eff.PreviewOnly,
		"securityError": eff.SecurityError,
		"fetchError":    eff.FetchError,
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
	RemovePackageID        string   `json:"removePackageId,omitempty"`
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
	env, _ := s.resolveEnvAndCaps(r.Context())
	lf := registry.LoadLockfile(env.ConfigDir)

	if strings.TrimSpace(req.RemovePackageID) != "" {
		plan, err := registry.PlanRemove(lf, strings.TrimSpace(req.RemovePackageID))
		if err != nil {
			writeJSONResp(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		}
		writeJSONResp(w, http.StatusOK, map[string]any{
			"plan": plan,
		})
		return
	}

	eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, req.TapID)
	if eff.SecurityError != "" {
		writeJSONResp(w, http.StatusForbidden, map[string]string{"error": eff.SecurityError})
		return
	}
	var recipe *registry.RecipeSpec
	if req.RecipeID != "" {
		recipe = findRecipe(eff.Index, req.RecipeID)
		if recipe == nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "recipe_not_found"})
			return
		}
	}

	plan, err := registry.PlanInstall(eff.Index, lf, req.Packages, recipe, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]any{
			"error":       err.Error(),
			"previewOnly": eff.PreviewOnly,
		})
		return
	}

	// Compute preview managed.mpv.conf diff when recipe options or package patches are involved.
	managedDiff := ""
	if env.ConfigDir != "" {
		curManagedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
		simLock := registry.Lockfile{Version: lf.Version, Packages: make(map[string]registry.LockedPackage, len(lf.Packages))}
		for k, v := range lf.Packages {
			simLock.Packages[k] = v
		}
		byID := make(map[string]registry.PackageManifest, len(eff.Index.Packages))
		for _, p := range eff.Index.Packages {
			byID[p.ID] = p
		}
		for _, act := range plan.Actions {
			switch act.Kind {
			case "disable":
				if lp, ok := simLock.Packages[act.PackageID]; ok {
					lp.Status = "disabled"
					simLock.Packages[act.PackageID] = lp
				}
			case "install", "upgrade":
				if pkg, ok := byID[act.PackageID]; ok {
					simLock.Packages[act.PackageID] = registry.LockedPackage{
						ID:             pkg.ID,
						Version:        pkg.Version,
						Status:         "enabled",
						MpvConfPatches: pkg.MpvConfPatches,
						InputBindings:  pkg.InputBindings,
					}
				}
			}
		}
		if _, nextManaged, _, derr := registry.RecomputeManagedConfigs(env.ConfigDir, simLock, plan.ManagedOptions); derr == nil {
			managedDiff = mpvconf.ComputeUnifiedDiff(string(curManagedRaw), string(nextManaged), mpvconf.ManagedRelPath)
		}
	}

	writeJSONResp(w, http.StatusOK, map[string]any{
		"plan":          plan,
		"expired":       eff.Expired,
		"freezeWarning": eff.FreezeWarning,
		"previewOnly":   eff.PreviewOnly,
		"managedDiff":   managedDiff,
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

	env, _ := s.resolveEnvAndCaps(r.Context())
	lf := registry.LoadLockfile(env.ConfigDir)

	var (
		plan   registry.ChangePlan
		idx    registry.RegistryIndex
		source registry.TapConfig
		expired bool
		err    error
	)

	if strings.TrimSpace(req.RemovePackageID) != "" {
		// Uninstalling works cleanly even offline — only lockfile metadata is needed!
		plan, err = registry.PlanRemove(lf, strings.TrimSpace(req.RemovePackageID))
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
		var recipe *registry.RecipeSpec
		if req.RecipeID != "" {
			recipe = findRecipe(eff.Index, req.RecipeID)
			if recipe == nil {
				writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "recipe_not_found"})
				return
			}
		}
		plan, err = registry.PlanInstall(eff.Index, lf, req.Packages, recipe, runtime.GOOS, runtime.GOARCH)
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

func (s *Server) handleStoreToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	var req struct {
		PackageID string `json:"packageId"`
		Enabled   bool   `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req); err != nil || strings.TrimSpace(req.PackageID) == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}

	s.idleCtrl.AddInFlightJob(1)
	defer s.idleCtrl.AddInFlightJob(-1)

	env, _ := s.resolveEnvAndCaps(r.Context())
	lf, err := registry.SetPackageEnabled(r.Context(), env.ConfigDir, env.MpvBin, strings.TrimSpace(req.PackageID), req.Enabled)
	if err != nil {
		writeJSONResp(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	s.adminSSE.Publish("store.changed", map[string]any{"lockfile": lf})
	writeJSONResp(w, http.StatusOK, map[string]any{
		"ok":       true,
		"lockfile": lf,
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
		var pkgPtr *registry.PackageManifest
		eff := registry.FetchEffectiveIndex(r.Context(), env.ConfigDir, tapID)
		for i := range eff.Index.Packages {
			if eff.Index.Packages[i].ID == pkgID {
				pkgPtr = &eff.Index.Packages[i]
				break
			}
		}
		if lockedPtr == nil && pkgPtr == nil {
			writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "package_not_found"})
			return
		}
		form, err := registry.DiscoverScriptOptsForm(env.ConfigDir, pkgPtr, lockedPtr)
		if err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSONResp(w, http.StatusOK, form)

	case http.MethodPost:
		// Enforce CSRF + JSON content type manually because GET/POST share this route path.
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				PackageID        string                `json:"packageId"`
				ScriptOptsName   string                `json:"scriptOptsName"`
				Updates          map[string]string     `json:"updates"`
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
			cleanUpdates := make(map[string]string, len(req.Updates))
			for k, v := range req.Updates {
				k = strings.TrimSpace(k)
				v = strings.TrimSpace(v)
				if k != "" && !strings.ContainsAny(k, "\r\n=") && !strings.ContainsAny(v, "\r\n") {
					cleanUpdates[k] = v
				}
			}
			confPath := filepath.Join(env.ConfigDir, "script-opts", optName+".conf")
			curRaw, curRev, err := mpvconf.ReadFileWithRevision(confPath)
			if err != nil {
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
			nextRaw := mpvconf.UpdateScriptOpts(curRaw, cleanUpdates)
			if req.ExpectedRevision != nil {
				exp := req.ExpectedRevision
				if exp.Exists != curRev.Exists || (curRev.Exists && exp.SHA256 != curRev.SHA256) {
					writeJSONResp(w, http.StatusConflict, mpvconf.CASConflictError{
						ExpectedRevision:     *exp,
						ActualRevision:       curRev,
						DiskDiffFromExpected: mpvconf.ComputeUnifiedDiff(string(nextRaw), string(curRaw), "script-opts/"+optName+".conf"),
						CurrentDiskText:      string(curRaw),
					})
					return
				}
			}
			_, _ = mpvconf.CreateSnapshot(env.ConfigDir, "", "script-opts-"+optName, []string{"script-opts/" + optName + ".conf"})
			newRev, err := mpvconf.AtomicWriteFile(confPath, nextRaw)
			if err != nil {
				writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}

			lf := registry.LoadLockfile(env.ConfigDir)
			var lockedPtr *registry.LockedPackage
			if lp, ok := lf.Packages[req.PackageID]; ok {
				lpCopy := lp
				lockedPtr = &lpCopy
			}
			var pkgPtr *registry.PackageManifest
			for i := range registry.BuiltinPreviewIndex().Packages {
				p := registry.BuiltinPreviewIndex().Packages[i]
				if p.ID == req.PackageID {
					pkgPtr = &p
					break
				}
			}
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
	env, _ := s.resolveEnvAndCaps(r.Context())
	state := registry.LoadRegistryState(env.ConfigDir)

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
		u, err := url.Parse(tap.IndexURL)
		if err != nil || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost"))) {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tap_url_must_be_https"})
			return
		}
		if len(tap.PublicKeys) == 0 && !tap.AllowUnsigned {
			writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "tap_requires_pubkey_or_explicit_allow_unsigned"})
			return
		}
		replaced := false
		for i := range state.Taps {
			if state.Taps[i].ID == tap.ID {
				state.Taps[i] = tap
				replaced = true
				break
			}
		}
		if !replaced {
			state.Taps = append(state.Taps, tap)
		}
		if err := registry.SaveRegistryState(env.ConfigDir, state); err != nil {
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
		filtered := make([]registry.TapConfig, 0, len(state.Taps))
		for _, t := range state.Taps {
			if t.ID != target {
				filtered = append(filtered, t)
			}
		}
		state.Taps = filtered
		delete(state.MaxSerialBySource, target)
		if err := registry.SaveRegistryState(env.ConfigDir, state); err != nil {
			writeJSONResp(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSONResp(w, http.StatusOK, map[string]any{"taps": registry.ResolveTaps(state)})

	default:
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "unknown_action"})
	}
}
