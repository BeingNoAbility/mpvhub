package studio

import (
	"context"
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

func resolveScriptOptsPackage(ctx context.Context, configDir, pkgID, tapID string) (*registry.LockedPackage, *registry.PackageManifest) {
	lf := registry.LoadLockfile(configDir)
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
		eff := registry.FetchEffectiveIndex(ctx, configDir, lookupTap)
		for i := range eff.Index.Packages {
			if eff.Index.Packages[i].ID == pkgID {
				pkgPtr = &eff.Index.Packages[i]
				break
			}
		}
	} else if lockedPtr.SourceID != "local-dev" {
		eff := registry.FetchEffectiveIndexWithOptions(ctx, configDir, lookupTap, registry.FetchOptions{CacheOnly: true})
		for i := range eff.Index.Packages {
			if eff.Index.Packages[i].ID == pkgID {
				pkgPtr = &eff.Index.Packages[i]
				break
			}
		}
	}
	return lockedPtr, pkgPtr
}

func (s *Server) handleStoreScriptOpts(w http.ResponseWriter, r *http.Request) {
	env, _ := s.resolveEnvAndCaps(r.Context())
	switch r.Method {
	case http.MethodGet:
		s.handleStoreScriptOptsGet(w, r, env)
	case http.MethodPost:
		s.adminGuard.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
			s.handleStoreScriptOptsPost(w, r, env)
		}, true)(w, r)
	default:
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
	}
}

func (s *Server) handleStoreScriptOptsGet(w http.ResponseWriter, r *http.Request, env mpvenv.EnvInfo) {
	pkgID := strings.TrimSpace(r.URL.Query().Get("packageId"))
	tapID := strings.TrimSpace(r.URL.Query().Get("tap"))
	if pkgID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_package_id"})
		return
	}
	lockedPtr, pkgPtr := resolveScriptOptsPackage(r.Context(), env.ConfigDir, pkgID, tapID)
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
}

func hasSecretScriptOpts(pkgPtr *registry.PackageManifest, lockedPtr *registry.LockedPackage, secretKeys map[string]bool, clearSecrets []string) bool {
	if len(secretKeys) > 0 || len(clearSecrets) > 0 {
		return true
	}
	if lockedPtr != nil && lockedPtr.Extension != nil && lockedPtr.Extension.ConfigMode == "0600" {
		return true
	}
	if pkgPtr != nil && pkgPtr.Extension != nil && pkgPtr.Extension.ConfigMode == "0600" {
		return true
	}
	return false
}

func buildScriptOptUpdates(rawUpdates map[string]string, clearSecrets []string, isSecretKey func(string) bool) (map[string]string, map[string]bool, bool) {
	clearSet := make(map[string]bool, len(clearSecrets))
	for _, sk := range clearSecrets {
		clearSet[strings.TrimSpace(sk)] = true
	}
	hasSecretUpdate := false
	cleanUpdates := make(map[string]string, len(rawUpdates))
	for k, v := range rawUpdates {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || strings.ContainsAny(k, "\r\n=") || strings.ContainsAny(v, "\r\n") {
			continue
		}
		if isSecretKey(k) {
			hasSecretUpdate = true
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
	return cleanUpdates, clearSet, hasSecretUpdate
}

func (s *Server) handleStoreScriptOptsPost(w http.ResponseWriter, r *http.Request, env mpvenv.EnvInfo) {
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

	lockedPtr, pkgPtr := resolveScriptOptsPackage(r.Context(), env.ConfigDir, req.PackageID, req.TapID)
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
	hasSecrets := hasSecretScriptOpts(pkgPtr, lockedPtr, secretKeys, req.ClearSecrets)
	cleanUpdates, clearSet, secretInUpdates := buildScriptOptUpdates(req.Updates, req.ClearSecrets, isSecretKey)
	if secretInUpdates {
		hasSecrets = true
	}

	confPath, perr := ResolveSafeScriptOptsPath(env.ConfigDir, "script-opts/"+optName+".conf")
	if perr != nil {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": perr.Error()})
		return
	}

	prevKV, newRev, conflict, werr := s.writeScriptOptsCAS(env.ConfigDir, confPath, optName, cleanUpdates, req.ExpectedRevision, hasSecrets, isSecretKey)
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
}

func (s *Server) writeScriptOptsCAS(configDir, confPath, optName string, cleanUpdates map[string]string, expectedRev *mpvconf.FileRevision, hasSecrets bool, isSecretKey func(string) bool) (map[string]string, mpvconf.FileRevision, *mpvconf.CASConflictError, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	curRaw, _, err := mpvconf.ReadFileWithRevision(confPath)
	if err != nil {
		return nil, mpvconf.FileRevision{}, nil, err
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
	snapRoot := mpvconf.SnapshotsDir(configDir)
	newRev, conflict, werr := mpvconf.AtomicWriteWithCASMode(configDir, confPath, snapRoot, "script-opts-"+optName, nextRaw, expectedRev, forceMode, hasSecrets)
	return prevKV, newRev, conflict, werr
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
		if strings.TrimSpace(win.MpvSocket) == "" || !samePath(win.MpvConfigDir, targetCanon) {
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
		if strings.TrimSpace(win.MpvSocket) == "" || !samePath(win.MpvConfigDir, targetCanon) {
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
