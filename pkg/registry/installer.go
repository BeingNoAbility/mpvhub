package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

const LockfileRelPath = ".mpvhub/lockfile.json"

func LockfilePath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, filepath.FromSlash(LockfileRelPath))
}

func LoadLockfile(mpvConfigDir string) Lockfile {
	lf := Lockfile{
		Version:  1,
		Packages: make(map[string]LockedPackage),
	}
	if mpvConfigDir == "" {
		return lf
	}
	raw, err := os.ReadFile(LockfilePath(mpvConfigDir))
	if err != nil {
		return lf
	}
	_ = json.Unmarshal(raw, &lf)
	if lf.Version == 0 {
		lf.Version = 1
	}
	if lf.Packages == nil {
		lf.Packages = make(map[string]LockedPackage)
	}
	return lf
}

func SaveLockfile(mpvConfigDir string, lf Lockfile) error {
	if lf.Version == 0 {
		lf.Version = 1
	}
	if lf.Packages == nil {
		lf.Packages = make(map[string]LockedPackage)
	}
	raw, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(LockfilePath(mpvConfigDir), append(raw, '\n'))
	return err
}

func classifyFileKind(rel string) string {
	r := filepath.ToSlash(strings.TrimLeft(rel, "/"))
	switch {
	case strings.HasPrefix(r, "scripts/"):
		return "script"
	case strings.HasPrefix(r, "script-opts/"):
		return "script-opts"
	case strings.HasPrefix(r, "script-modules/"):
		return "script-module"
	case strings.HasPrefix(r, "shaders/"):
		return "shader"
	case strings.HasPrefix(r, "fonts/"):
		return "font"
	case isTopLevelDocFile(r):
		return "doc"
	default:
		return "other"
	}
}

// isTopLevelDocFile permits open-source compliance files (LICENSE*, COPYING*, NOTICE*, README*)
// at archive root, which are routed safely into ~~/.mpvhub/docs/<ns>__<slug>/ instead of ~~/.
func isTopLevelDocFile(rel string) bool {
	if strings.Contains(rel, "/") || strings.Contains(rel, "\\") || strings.HasPrefix(rel, ".") {
		return false
	}
	up := strings.ToUpper(rel)
	for _, prefix := range []string{"LICENSE", "LICENCE", "COPYING", "THIRD-PARTY-LICENSES", "NOTICE", "README"} {
		if strings.HasPrefix(up, prefix) {
			return true
		}
	}
	return false
}

// IsAllowedPackageInstallPath enforces that extracted package files may ONLY land inside standard
// mpv plugin/asset directories (scripts/, script-opts/, script-modules/, shaders/, fonts/) OR be
// top-level open-source compliance docs (LICENSE*/README*), never root mpv.conf / input.conf / .mpvhub/*.
func IsAllowedPackageInstallPath(rel string) bool {
	r := filepath.ToSlash(strings.TrimSpace(rel))
	if r == "" || strings.HasPrefix(r, "/") || strings.Contains(r, "..") {
		return false
	}
	if isTopLevelDocFile(r) {
		return true
	}
	parts := strings.Split(r, "/")
	if len(parts) < 2 {
		return false
	}
	for _, seg := range parts {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return false
		}
	}
	switch parts[0] {
	case "scripts", "script-opts", "script-modules", "shaders", "fonts":
		return true
	default:
		return false
	}
}

func safePkgDirSlug(pkgID string) string {
	s := strings.ReplaceAll(pkgID, "/", "__")
	s = strings.ReplaceAll(s, "..", "_")
	return s
}

func safeDisabledSubdir(pkgID string) string {
	return filepath.ToSlash(filepath.Join(".mpvhub", "disabled", safePkgDirSlug(pkgID)))
}

func safeTemplateSubdir(pkgID string) string {
	return filepath.ToSlash(filepath.Join(".mpvhub", "templates", safePkgDirSlug(pkgID)))
}

func safeDocsSubdir(pkgID string) string {
	return filepath.ToSlash(filepath.Join(".mpvhub", "docs", safePkgDirSlug(pkgID)))
}

func isDisableIsolatableKind(kind string) bool {
	return kind == "script" || kind == "script-module" || kind == "font"
}

// ValidateShaderPaths statically verifies every ~~/-referenced shader file in managed.mpv.conf
// exists on disk (closing the mpv --vo=null GLSL blind spot).
func ValidateShaderPaths(mpvConfigDir, managedConfText string) []string {
	entries, _ := mpvconf.ParseMpvConf([]byte(managedConfText))
	var missing []string
	sep := ":"
	if runtime.GOOS == "windows" {
		sep = ";"
	}
	for _, e := range entries {
		if e.Key != "glsl-shaders" && e.Key != "glsl-shader" && e.Key != "glsl-shaders-append" {
			continue
		}
		for _, part := range strings.Split(e.Value, sep) {
			p := strings.TrimSpace(part)
			if !strings.HasPrefix(p, "~~/") {
				continue
			}
			rel := strings.TrimPrefix(p, "~~/")
			full := filepath.Join(mpvConfigDir, filepath.FromSlash(rel))
			if st, err := os.Stat(full); err != nil || st.IsDir() {
				missing = append(missing, p)
			}
		}
	}
	return missing
}

// RecomputeManagedConfigs deterministically regenerates mpv.conf anchor, managed.mpv.conf, and input.conf
// from ALL currently enabled packages plus existing/extra user global options, keybindings, and shader presets.
func RecomputeManagedConfigs(mpvConfigDir string, lf Lockfile, extraGlobalOpts map[string]string) (mpvConfBytes, managedBytes, inputConfBytes []byte, err error) {
	return RecomputeManagedConfigsWithState(mpvConfigDir, lf, extraGlobalOpts, LoadKeybindings(mpvConfigDir), LoadShaderPresets(mpvConfigDir))
}

// RecomputeManagedConfigsWithKeybindings regenerates managed configs using an explicit KeybindingsStore.
func RecomputeManagedConfigsWithKeybindings(mpvConfigDir string, lf Lockfile, extraGlobalOpts map[string]string, kb KeybindingsStore) (mpvConfBytes, managedBytes, inputConfBytes []byte, err error) {
	return RecomputeManagedConfigsWithState(mpvConfigDir, lf, extraGlobalOpts, kb, LoadShaderPresets(mpvConfigDir))
}

// BuildPluginPatches deterministically derives mpv.conf plugin patches and effective stage-ordered
// (including conditional height-tier) shaders for all enabled packages in lf using sp.
func BuildPluginPatches(lf Lockfile, sp ShaderPresetsStore) []mpvconf.PluginPatch {
	if len(lf.Packages) == 0 {
		return nil
	}
	pkgIDs := make([]string, 0, len(lf.Packages))
	for id := range lf.Packages {
		pkgIDs = append(pkgIDs, id)
	}
	sort.Strings(pkgIDs)

	var patches []mpvconf.PluginPatch
	for _, id := range pkgIDs {
		lp := lf.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		effShaders, _ := EffectiveShadersForPackage(lp, sp)
		if len(lp.MpvConfPatches) > 0 || len(effShaders) > 0 {
			var opts map[string]string
			if len(lp.MpvConfPatches) > 0 {
				opts = make(map[string]string, len(lp.MpvConfPatches))
				for k, v := range lp.MpvConfPatches {
					opts[k] = v
				}
			}
			patches = append(patches, mpvconf.PluginPatch{
				PluginID: lp.ID,
				Options:  opts,
				Shaders:  effShaders,
			})
		}
	}
	return patches
}

// RecomputeManagedConfigsWithState regenerates managed configs using explicit KeybindingsStore and ShaderPresetsStore.
func RecomputeManagedConfigsWithState(mpvConfigDir string, lf Lockfile, extraGlobalOpts map[string]string, kb KeybindingsStore, sp ShaderPresetsStore) (mpvConfBytes, managedBytes, inputConfBytes []byte, err error) {
	mpvConfPath := filepath.Join(mpvConfigDir, "mpv.conf")
	managedPath := filepath.Join(mpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	inputPath := filepath.Join(mpvConfigDir, "input.conf")

	userMpvRaw, _, err := mpvconf.ReadFileWithRevision(mpvConfPath)
	if err != nil {
		return nil, nil, nil, err
	}
	curManagedRaw, _, _ := mpvconf.ReadFileWithRevision(managedPath)
	curInputRaw, _, _ := mpvconf.ReadFileWithRevision(inputPath)

	curState := mpvconf.ParseManagedMpvConf(curManagedRaw)
	if curState.GlobalOptions == nil {
		curState.GlobalOptions = make(map[string]string)
	}
	for k, v := range extraGlobalOpts {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			curState.GlobalOptions[k] = v
		}
	}

	patches := BuildPluginPatches(lf, sp)
	var bindings []mpvconf.InputBinding
	pkgIDs := make([]string, 0, len(lf.Packages))
	for id := range lf.Packages {
		pkgIDs = append(pkgIDs, id)
	}
	sort.Strings(pkgIDs)

	for _, id := range pkgIDs {
		lp := lf.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		bindings = append(bindings, EffectiveBindingsForPackage(lp.ID, lp.InputBindings, kb)...)
	}

	nextState := mpvconf.ManagedState{
		GlobalOptions: curState.GlobalOptions,
		PluginPatches: patches,
		Profiles:      curState.Profiles,
	}
	mpvConfBytes = mpvconf.MountManagedAnchor(userMpvRaw)
	managedBytes, err = mpvconf.RenderManagedMpvConf(nextState)
	if err != nil {
		return nil, nil, nil, err
	}
	inputConfBytes, err = mpvconf.UpdateInputConf(curInputRaw, bindings)
	if err != nil {
		return nil, nil, nil, err
	}
	return mpvConfBytes, managedBytes, inputConfBytes, nil
}

// ApplyOptions configures transactional execution of a ChangePlan.
type ApplyOptions struct {
	MpvConfigDir           string
	MpvBin                 string
	IndexExpired           bool
	ForceOverwriteModified bool
	LocalArchiveByPkg      map[string]string // optional explicit local archive path (CLI --local dev testing only)
	OnProgress             func(step, detail string)
}

func downloadArtifact(ctx context.Context, source TapConfig, art ArtifactSpec, dstFile string) error {
	var urls []string
	seen := make(map[string]bool, 6)
	mirrorPrefix := GetNetworkConfig().GithubMirror
	addURL := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if mirrored := RewriteWithGithubMirror(u, mirrorPrefix); mirrored != "" && !seen[mirrored] {
			seen[mirrored] = true
			urls = append(urls, mirrored)
		}
		if !seen[u] {
			seen[u] = true
			urls = append(urls, u)
		}
	}
	mp := strings.TrimLeft(strings.TrimSpace(art.MirrorPath), "/")
	// For lightweight mirror-hosted packages (e.g. blobs/<file> on GitHub Pages + jsDelivr),
	// try IndexURL and non-release Mirrors FIRST so CDN users never stall on GitHub direct downloads.
	if mp != "" {
		if base := strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"); base != "" {
			addURL(base + "/" + mp)
		}
		for _, m := range source.Mirrors {
			base := strings.TrimRight(strings.TrimSpace(m), "/")
			if base == "" {
				continue
			}
			// Flat GitHub Release download URLs cannot serve nested subdirectory paths like "blobs/<file>"
			if strings.Contains(mp, "/") && strings.Contains(base, "/releases/") {
				continue
			}
			addURL(base + "/" + mp)
		}
	}
	addURL(art.URL)
	if len(urls) == 0 {
		return errors.New("artifact has no download URLs")
	}
	var lastErr error
	for _, u := range urls {
		if err := downloadToFileStream(ctx, u, dstFile, MaxArchiveUnpackedBytes); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func clonePackageL10n(src map[string]PackageL10n) map[string]PackageL10n {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]PackageL10n, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func cloneLockfile(lf Lockfile) Lockfile {
	raw, err := json.Marshal(lf)
	if err != nil {
		cp := Lockfile{Version: lf.Version, Packages: make(map[string]LockedPackage, len(lf.Packages))}
		for k, v := range lf.Packages {
			cp.Packages[k] = v
		}
		return cp
	}
	var cp Lockfile
	if err := json.Unmarshal(raw, &cp); err != nil {
		cp = Lockfile{Version: lf.Version, Packages: make(map[string]LockedPackage, len(lf.Packages))}
		for k, v := range lf.Packages {
			cp.Packages[k] = v
		}
	}
	if cp.Packages == nil {
		cp.Packages = make(map[string]LockedPackage)
	}
	return cp
}

func ownerPathKey(rel string) string {
	norm := filepath.ToSlash(filepath.Clean(rel))
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(norm)
	}
	return norm
}

func ensureNoSymlinkUnderRoot(rootDir, targetPath string) error {
	cleanRoot := filepath.Clean(rootDir)
	cleanTarget := filepath.Clean(targetPath)
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("security block: target %s escapes config root", targetPath)
	}
	if rel == "." {
		return nil
	}
	cur := cleanRoot
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "" || seg == "." {
			continue
		}
		cur = filepath.Join(cur, seg)
		st, lerr := os.Lstat(cur)
		if lerr != nil {
			if os.IsNotExist(lerr) {
				return nil
			}
			return lerr
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("security block: refusing to follow symlink at %s", cur)
		}
	}
	return nil
}

func atomicWriteInstalledFile(rootDir, targetPath string, data []byte, mode os.FileMode) error {
	if err := ensureNoSymlinkUnderRoot(rootDir, targetPath); err != nil {
		return err
	}
	if st, err := os.Lstat(targetPath); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("security block: refusing to follow symlink at %s", targetPath)
		}
		if st.IsDir() {
			return fmt.Errorf("cannot overwrite directory at %s", targetPath)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	_, err := mpvconf.AtomicWriteFileMode(targetPath, data, mode)
	return err
}

func syncRequiredByForPackage(lf *Lockfile, pkgID string, requires []string) {
	if lf == nil || lf.Packages == nil {
		return
	}
	var allIDs []string
	for id, other := range lf.Packages {
		if containsStr(other.RequiredBy, pkgID) {
			other.RequiredBy = removeStr(other.RequiredBy, pkgID)
			lf.Packages[id] = other
		}
		allIDs = append(allIDs, id)
	}
	sort.Strings(allIDs)
	for _, depSpec := range requires {
		dc, derr := ParseDepConstraint(depSpec, true)
		if derr != nil {
			continue
		}
		if dc.IsSlot {
			for _, id := range allIDs {
				if id == pkgID {
					continue
				}
				other := lf.Packages[id]
				if other.Status != "enabled" || !containsStr(other.Provides, dc.Slot) {
					continue
				}
				if !containsStr(other.RequiredBy, pkgID) {
					other.RequiredBy = append(other.RequiredBy, pkgID)
					sort.Strings(other.RequiredBy)
					lf.Packages[id] = other
				}
				break
			}
			continue
		}
		if dep, ok := lf.Packages[dc.PackageID]; ok && !containsStr(dep.RequiredBy, pkgID) {
			dep.RequiredBy = append(dep.RequiredBy, pkgID)
			sort.Strings(dep.RequiredBy)
			lf.Packages[dc.PackageID] = dep
		}
	}
}

func reconcileRequiredBy(lf *Lockfile) {
	if lf == nil || len(lf.Packages) == 0 {
		return
	}
	ids := make([]string, 0, len(lf.Packages))
	for id := range lf.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		lp := lf.Packages[id]
		if lp.Status == "enabled" && len(lp.Requires) > 0 {
			syncRequiredByForPackage(lf, id, lp.Requires)
		}
	}
}

// ApplyChangePlan transactionally executes installs, upgrades, slot-disables, enables, and removals
// with Single-Owner enforcement, disk SHA-256 tamper protection, snapshot + full rollback,
// declarative managed.mpv.conf regeneration, shader existence checks, and real mpv Dry-run!
func ApplyChangePlan(ctx context.Context, opts ApplyOptions, index RegistryIndex, source TapConfig, plan ChangePlan) (Lockfile, error) {
	if opts.IndexExpired {
		return LoadLockfile(opts.MpvConfigDir), errors.New("registry index is expired (anti-freeze protection); refresh or switch mirror before installing")
	}
	if opts.MpvConfigDir == "" {
		return Lockfile{}, errors.New("empty mpvConfigDir")
	}
	progress := func(step, detail string) {
		if opts.OnProgress != nil {
			opts.OnProgress(step, detail)
		}
	}

	if err := validateOptionMap("change-plan", plan.ManagedOptions); err != nil {
		return LoadLockfile(opts.MpvConfigDir), err
	}
	byID := make(map[string]PackageManifest, len(index.Packages))
	for _, p := range index.Packages {
		byID[p.ID] = p
	}

	lf := LoadLockfile(opts.MpvConfigDir)
	origLF := cloneLockfile(lf)
	kb := LoadKeybindings(opts.MpvConfigDir)
	kbModified := false
	sp := LoadShaderPresets(opts.MpvConfigDir)
	spModified := false
	snapPaths := []string{
		"mpv.conf", mpvconf.ManagedRelPath, "input.conf", LockfileRelPath, KeybindingsRelPath, ShaderPresetsRelPath,
	}
	for pid := range plan.ScriptOptsDefaults {
		optName := ""
		if p, ok := byID[pid]; ok && p.ScriptOptsName != "" {
			optName = p.ScriptOptsName
		} else if lp, ok := lf.Packages[pid]; ok && lp.ScriptOptsName != "" {
			optName = lp.ScriptOptsName
		}
		if optName != "" && reSafeScriptOptName.MatchString(optName) && !strings.Contains(optName, "..") {
			snapPaths = append(snapPaths, "script-opts/"+optName+".conf")
		}
	}
	snap, err := mpvconf.CreateSnapshot(opts.MpvConfigDir, "", "store-apply", snapPaths)
	if err != nil {
		return origLF, err
	}

	var createdFiles []string
	type movedRecord struct{ from, to string }
	var movedFiles []movedRecord
	var backedUpOverwrites []struct {
		dst  string
		data []byte
		mode os.FileMode
	}

	rollbackAll := func() {
		for i := len(createdFiles) - 1; i >= 0; i-- {
			_ = os.Remove(createdFiles[i])
		}
		for i := len(backedUpOverwrites) - 1; i >= 0; i-- {
			b := backedUpOverwrites[i]
			_ = os.MkdirAll(filepath.Dir(b.dst), 0o755)
			_, _ = mpvconf.AtomicWriteFileMode(b.dst, b.data, b.mode)
		}
		for i := len(movedFiles) - 1; i >= 0; i-- {
			m := movedFiles[i]
			_ = os.MkdirAll(filepath.Dir(m.from), 0o755)
			_ = os.Rename(m.to, m.from)
		}
		_, _ = mpvconf.RollbackSnapshot(opts.MpvConfigDir, snap.ID)
	}

	ownerOf := make(map[string]string)
	for id, lp := range lf.Packages {
		for _, f := range lp.Files {
			ownerOf[ownerPathKey(f.Path)] = id
		}
	}

	stagingRoot, err := os.MkdirTemp("", "mpvhub-stage-*")
	if err != nil {
		return origLF, err
	}
	defer os.RemoveAll(stagingRoot)

	trashCounter := 0
	moveToTrash := func(absPath string) error {
		if _, serr := os.Stat(absPath); serr != nil {
			return nil
		}
		trashCounter++
		trashDst := filepath.Join(stagingRoot, "trash", fmt.Sprintf("%04d_%s", trashCounter, filepath.Base(absPath)))
		if merr := os.MkdirAll(filepath.Dir(trashDst), 0o700); merr != nil {
			return merr
		}
		if rerr := os.Rename(absPath, trashDst); rerr != nil {
			raw, rerr2 := os.ReadFile(absPath)
			if rerr2 != nil {
				return rerr
			}
			st, _ := os.Stat(absPath)
			mode := os.FileMode(0o644)
			if st != nil {
				mode = st.Mode().Perm()
			}
			if werr := os.WriteFile(trashDst, raw, mode); werr != nil {
				return werr
			}
			if rmErr := os.Remove(absPath); rmErr != nil {
				return rmErr
			}
			backedUpOverwrites = append(backedUpOverwrites, struct {
				dst  string
				data []byte
				mode os.FileMode
			}{dst: absPath, data: raw, mode: mode})
			return nil
		}
		movedFiles = append(movedFiles, movedRecord{from: absPath, to: trashDst})
		return nil
	}

	// 1. Execute disable actions (isolating scripts/, script-modules/, and fonts/ cleanly)
	for _, act := range plan.Actions {
		if act.Kind != "disable" {
			continue
		}
		lp, ok := lf.Packages[act.PackageID]
		if !ok || lp.Status == "disabled" {
			continue
		}
		progress("disable", act.PackageID)
		disRel := safeDisabledSubdir(act.PackageID)
		disAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(disRel))
		for _, f := range lp.Files {
			if !isDisableIsolatableKind(f.Kind) {
				continue
			}
			src := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(f.Path))
			dst := filepath.Join(disAbs, filepath.FromSlash(f.Path))
			if _, serr := os.Stat(src); serr != nil {
				continue
			}
			if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
				rollbackAll()
				return origLF, merr
			}
			if rerr := os.Rename(src, dst); rerr != nil {
				rollbackAll()
				return origLF, rerr
			}
			movedFiles = append(movedFiles, movedRecord{from: src, to: dst})
		}
		lp.Status = "disabled"
		lp.DisabledDir = disRel
		lf.Packages[act.PackageID] = lp
		if len(lp.Requires) > 0 {
			for id, other := range lf.Packages {
				if containsStr(other.RequiredBy, act.PackageID) {
					other.RequiredBy = removeStr(other.RequiredBy, act.PackageID)
					lf.Packages[id] = other
				}
			}
		}
	}

	// 1b. Execute enable actions (restoring disabled scripts/, script-modules/, and fonts/)
	for _, act := range plan.Actions {
		if act.Kind != "enable" {
			continue
		}
		lp, ok := lf.Packages[act.PackageID]
		if !ok || lp.Status == "enabled" {
			continue
		}
		progress("enable", act.PackageID)
		if lp.DisabledDir != "" {
			disAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir))
			for _, f := range lp.Files {
				if !isDisableIsolatableKind(f.Kind) {
					continue
				}
				src := filepath.Join(disAbs, filepath.FromSlash(f.Path))
				dst := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(f.Path))
				if _, serr := os.Stat(src); serr != nil {
					continue
				}
				if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
					rollbackAll()
					return origLF, merr
				}
				if rerr := os.Rename(src, dst); rerr != nil {
					rollbackAll()
					return origLF, rerr
				}
				movedFiles = append(movedFiles, movedRecord{from: src, to: dst})
			}
		}
		lp.Status = "enabled"
		lp.DisabledDir = ""
		reqs := lp.Requires
		if pkg, hasManifest := byID[act.PackageID]; hasManifest {
			reqs = pkg.Requires
			lp.Requires = append([]string(nil), pkg.Requires...)
			if lp.Name == "" && strings.TrimSpace(pkg.Name) != "" {
				lp.Name = strings.TrimSpace(pkg.Name)
			}
			if len(lp.L10n) == 0 && len(pkg.L10n) > 0 {
				lp.L10n = clonePackageL10n(pkg.L10n)
			}
		}
		lf.Packages[act.PackageID] = lp
		if len(reqs) > 0 {
			syncRequiredByForPackage(&lf, act.PackageID, reqs)
		}
	}

	// 2. Execute install / upgrade actions
	for actIdx, act := range plan.Actions {
		if act.Kind != "install" && act.Kind != "upgrade" {
			continue
		}
		pkg, ok := byID[act.PackageID]
		if !ok {
			rollbackAll()
			return origLF, fmt.Errorf("missing manifest for %s", act.PackageID)
		}
		if err := ValidatePackageManifest(pkg); err != nil {
			rollbackAll()
			return origLF, err
		}
		art, err := SelectArtifact(pkg, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			rollbackAll()
			return origLF, err
		}
		normFmt, err := NormalizeArchiveFormat(art.Format)
		if err != nil {
			rollbackAll()
			return origLF, err
		}
		archExt := ".tar.gz"
		if normFmt == "zip" {
			archExt = ".zip"
		}
		archPath := filepath.Join(stagingRoot, fmt.Sprintf("pkg-%04d%s", actIdx, archExt))
		cleanStage := filepath.Clean(stagingRoot) + string(filepath.Separator)
		if !strings.HasPrefix(filepath.Clean(archPath), cleanStage) {
			rollbackAll()
			return origLF, fmt.Errorf("security block: staging archive path escaped stagingRoot")
		}

		if localPath := strings.TrimSpace(opts.LocalArchiveByPkg[pkg.ID]); localPath != "" {
			progress("local", pkg.ID+"@"+pkg.Version)
			rawArch, rerr := os.ReadFile(localPath)
			if rerr != nil {
				rollbackAll()
				return origLF, fmt.Errorf("read local archive %s: %w", localPath, rerr)
			}
			if werr := os.WriteFile(archPath, rawArch, 0o600); werr != nil {
				rollbackAll()
				return origLF, werr
			}
		} else {
			progress("download", pkg.ID+"@"+pkg.Version)
			if err := downloadArtifact(ctx, source, *art, archPath); err != nil {
				rollbackAll()
				return origLF, fmt.Errorf("download %s: %w", pkg.ID, err)
			}
		}

		extractDir := filepath.Join(stagingRoot, fmt.Sprintf("u-%04d", actIdx))
		progress("verify", pkg.ID)
		extracted, err := VerifyAndExtract(archPath, art.SHA256, normFmt, extractDir, art.Executables)
		if err != nil {
			rollbackAll()
			return origLF, fmt.Errorf("verify/extract %s: %w", pkg.ID, err)
		}
		for _, ef := range extracted {
			if !IsAllowedPackageInstallPath(ef.RelPath) {
				rollbackAll()
				return origLF, fmt.Errorf("security block: %s archive entry %q is outside allowed package directories (scripts/, script-opts/, script-modules/, shaders/, fonts/, or top-level LICENSE/README)", pkg.ID, ef.RelPath)
			}
		}

		// Local static capability re-scan:
		// 1. EVERY compiled binary must match art.Executables, EVERY native lib must match art.NativeLibs (or art.Executables).
		// 2. For registry-indexed packages, scanned capabilities MUST be a subset of index-attested pkg.Capabilities!
		scanRep, err := ScanDirectory(extractDir)
		if err != nil {
			rollbackAll()
			return origLF, err
		}
		isLocalInstall := strings.TrimSpace(opts.LocalArchiveByPkg[pkg.ID]) != ""
		if !isLocalInstall {
			if okCap, undeclared := CapabilitiesSubset(scanRep.Capabilities, pkg.Capabilities); !okCap {
				rollbackAll()
				return origLF, fmt.Errorf("security block: %s archive exhibits undeclared capabilities [%s] not attested in registry index", pkg.ID, strings.Join(undeclared, ", "))
			}
		}
		execAllow := make(map[string]bool, len(art.Executables))
		for _, ex := range art.Executables {
			execAllow[filepath.ToSlash(filepath.Clean(strings.TrimSpace(ex)))] = true
		}
		libAllow := make(map[string]bool, len(art.NativeLibs))
		for _, lb := range art.NativeLibs {
			libAllow[filepath.ToSlash(filepath.Clean(strings.TrimSpace(lb)))] = true
		}
		for _, finding := range scanRep.Findings {
			norm := filepath.ToSlash(filepath.Clean(finding.File))
			if finding.Rule == "compiled-binary" && !execAllow[norm] {
				rollbackAll()
				return origLF, fmt.Errorf("security block: %s contains undeclared native executable %q", pkg.ID, norm)
			}
			if finding.Rule == "native-lib" && !libAllow[norm] && !execAllow[norm] {
				rollbackAll()
				return origLF, fmt.Errorf("security block: %s contains undeclared native library %q", pkg.ID, norm)
			}
		}

		// Verify every declared Shaders and ShaderPresets entry belongs to files actually extracted from THIS package!
		if len(pkg.Shaders) > 0 || len(pkg.ShaderPresets) > 0 {
			extractedSet := make(map[string]bool, len(extracted))
			for _, ef := range extracted {
				extractedSet[ef.RelPath] = true
			}
			for _, sh := range pkg.Shaders {
				rel := strings.TrimPrefix(strings.TrimSpace(sh.Path), "~~/")
				if !extractedSet[rel] {
					rollbackAll()
					return origLF, fmt.Errorf("security block: %s declares shader %q not present in package archive", pkg.ID, sh.Path)
				}
			}
			for _, pr := range pkg.ShaderPresets {
				for _, sh := range pr.Shaders {
					rel := strings.TrimPrefix(strings.TrimSpace(sh.Path), "~~/")
					if !extractedSet[rel] {
						rollbackAll()
						return origLF, fmt.Errorf("security block: %s preset %q declares shader %q not present in package archive", pkg.ID, pr.ID, sh.Path)
					}
				}
			}
		}

		prevPkg, hadPrev := lf.Packages[pkg.ID]
		prevFiles := make(map[string]OwnedFile)
		if hadPrev {
			for _, pf := range prevPkg.Files {
				prevFiles[ownerPathKey(pf.Path)] = pf
			}
		}

		templateDirRel := safeTemplateSubdir(pkg.ID)
		docsDirRel := safeDocsSubdir(pkg.ID)
		hasTemplates := false
		hasDocs := false
		var newOwned []OwnedFile
		progress("install", pkg.ID)
		for _, ef := range extracted {
			origRel := ef.RelPath
			kind := classifyFileKind(origRel)
			srcAbs := filepath.Join(extractDir, filepath.FromSlash(origRel))
			data, rerr := os.ReadFile(srcAbs)
			if rerr != nil {
				rollbackAll()
				return origLF, rerr
			}

			// Route top-level LICENSE/README docs safely to ~~/.mpvhub/docs/<ns>__<slug>/
			installRel := origRel
			if kind == "doc" {
				installRel = filepath.ToSlash(filepath.Join(filepath.FromSlash(docsDirRel), filepath.Base(origRel)))
				hasDocs = true
			}

			// Always persist packaged script-opts default template under ~~/.mpvhub/templates/<ns>__<slug>/
			if kind == "script-opts" {
				hasTemplates = true
				tmplDst := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(templateDirRel), filepath.FromSlash(origRel))
				if serr := ensureNoSymlinkUnderRoot(opts.MpvConfigDir, tmplDst); serr != nil {
					rollbackAll()
					return origLF, serr
				}
				if tst, tserr := os.Lstat(tmplDst); tserr == nil {
					if tst.Mode()&os.ModeSymlink != 0 {
						rollbackAll()
						return origLF, fmt.Errorf("security block: refusing to follow symlink at %s", tmplDst)
					}
					if tst.IsDir() {
						rollbackAll()
						return origLF, fmt.Errorf("cannot overwrite directory at %s", tmplDst)
					}
					oldTmplRaw, _ := os.ReadFile(tmplDst)
					backedUpOverwrites = append(backedUpOverwrites, struct {
						dst  string
						data []byte
						mode os.FileMode
					}{dst: tmplDst, data: oldTmplRaw, mode: tst.Mode().Perm()})
				} else if os.IsNotExist(tserr) {
					createdFiles = append(createdFiles, tmplDst)
				} else {
					rollbackAll()
					return origLF, tserr
				}
				if werr := atomicWriteInstalledFile(opts.MpvConfigDir, tmplDst, data, 0o600); werr != nil {
					rollbackAll()
					return origLF, werr
				}
			}

			// Enforce Single-Owner Invariant (case-insensitive on Windows/macOS)
			ownerKey := ownerPathKey(installRel)
			if prevOwner, owned := ownerOf[ownerKey]; owned && prevOwner != pkg.ID {
				rollbackAll()
				return origLF, fmt.Errorf("single-owner conflict: %s is already owned by %s", installRel, prevOwner)
			}

			dstAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(installRel))
			if serr := ensureNoSymlinkUnderRoot(opts.MpvConfigDir, dstAbs); serr != nil {
				rollbackAll()
				return origLF, serr
			}
			lst, lerr := os.Lstat(dstAbs)
			if lerr == nil && lst.Mode()&os.ModeSymlink != 0 {
				rollbackAll()
				return origLF, fmt.Errorf("security block: refusing to follow symlink at %s", installRel)
			}
			if lerr != nil && !os.IsNotExist(lerr) {
				rollbackAll()
				return origLF, lerr
			}
			if lerr == nil && lst.IsDir() {
				rollbackAll()
				return origLF, fmt.Errorf("cannot overwrite directory at %s", installRel)
			}
			if lerr == nil {
				if !hadPrev {
					// On first install, preserve pre-existing user script-opts/*.conf cleanly instead of aborting!
					// Mark Preexisting=true so future upgrades NEVER overwrite and uninstall NEVER deletes it!
					if kind == "script-opts" {
						progress("warn", fmt.Sprintf("保留已有用户配置 %s（包默认模板已存入 %s）", installRel, templateDirRel))
						ownerOf[ownerKey] = pkg.ID
						newOwned = append(newOwned, OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Preexisting: true})
						continue
					}
					rollbackAll()
					return origLF, fmt.Errorf("unmanaged file conflict at %s (refusing overwrite)", installRel)
				}
				oldOwned, wasMine := prevFiles[ownerKey]
				if !wasMine {
					if kind == "script-opts" {
						ownerOf[ownerKey] = pkg.ID
						newOwned = append(newOwned, OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Preexisting: true})
						continue
					}
					rollbackAll()
					return origLF, fmt.Errorf("unmanaged file conflict at %s (refusing overwrite)", installRel)
				}
				if kind == "script-opts" && oldOwned.Preexisting {
					newOwned = append(newOwned, OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Preexisting: true})
					continue
				}
				diskHash, _ := HashFileSHA256(dstAbs)
				if diskHash != "" && !strings.EqualFold(diskHash, oldOwned.SHA256) {
					if kind == "script-opts" {
						newOwned = append(newOwned, OwnedFile{Path: installRel, SHA256: oldOwned.SHA256, Kind: kind})
						continue
					}
					if !opts.ForceOverwriteModified {
						rollbackAll()
						return origLF, fmt.Errorf("user-modified file at %s differs from recorded sha256; refusing silent overwrite", installRel)
					}
				}
				oldRaw, _ := os.ReadFile(dstAbs)
				backedUpOverwrites = append(backedUpOverwrites, struct {
					dst  string
					data []byte
					mode os.FileMode
				}{dst: dstAbs, data: oldRaw, mode: lst.Mode().Perm()})
			} else {
				createdFiles = append(createdFiles, dstAbs)
			}

			mode := os.FileMode(0o644)
			if kind == "script-opts" && (HasSecretOptions(&pkg) || (pkg.Extension != nil && pkg.Extension.ConfigMode == "0600")) {
				mode = 0o600
			}
			if ef.Executable && runtime.GOOS != "windows" {
				mode = 0o755
			}
			if werr := atomicWriteInstalledFile(opts.MpvConfigDir, dstAbs, data, mode); werr != nil {
				rollbackAll()
				return origLF, werr
			}
			if ef.Executable && runtime.GOOS != "windows" {
				_ = os.Chmod(dstAbs, 0o755)
			}
			ownerOf[ownerKey] = pkg.ID
			newOwned = append(newOwned, OwnedFile{
				Path:       installRel,
				SHA256:     ef.SHA256,
				Kind:       kind,
				Executable: ef.Executable,
			})
		}

		// Clean up obsolete files from older version of this package (reversible via stagingRoot/trash!)
		if hadPrev {
			newSet := make(map[string]bool, len(newOwned))
			for _, nf := range newOwned {
				newSet[ownerPathKey(nf.Path)] = true
			}
			for _, oldF := range prevPkg.Files {
				if newSet[ownerPathKey(oldF.Path)] || oldF.Kind == "script-opts" {
					continue
				}
				oldAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(oldF.Path))
				if err := moveToTrash(oldAbs); err != nil {
					rollbackAll()
					return origLF, err
				}
				delete(ownerOf, ownerPathKey(oldF.Path))
			}
		}

		effSysDeps, effPatches, effBindings := ResolveEffectiveOSManifest(pkg, runtime.GOOS)
		effCaps := append([]string(nil), scanRep.Capabilities...)
		if !isLocalInstall && len(pkg.Capabilities) > 0 {
			effCaps = append([]string(nil), pkg.Capabilities...)
		}
		if err := ValidateInstalledAdminEntry(pkg.ID, pkg.Extension, newOwned, effCaps, scanRep.Findings, runtime.GOOS); err != nil {
			rollbackAll()
			return origLF, err
		}
		lp := LockedPackage{
			ID:             pkg.ID,
			Name:           strings.TrimSpace(pkg.Name),
			L10n:           clonePackageL10n(pkg.L10n),
			Version:        pkg.Version,
			SourceID:       source.ID,
			Status:         "enabled",
			InstallReason:  act.Reason,
			RequiredBy:     append([]string(nil), prevPkg.RequiredBy...),
			Provides:       append([]string(nil), pkg.Provides...),
			Requires:       append([]string(nil), pkg.Requires...),
			Conflicts:      append([]string(nil), pkg.Conflicts...),
			SystemDeps:     effSysDeps,
			Capabilities:   effCaps,
			Files:          newOwned,
			MpvConfPatches: effPatches,
			Shaders:        pkg.Shaders,
			ShaderPresets:  pkg.ShaderPresets,
			InputBindings:  effBindings,
			ScriptOptsName: pkg.ScriptOptsName,
			OptionGroups:   pkg.OptionGroups,
			OptionsSchema:  pkg.OptionsSchema,
			Extension:      pkg.Extension,
			InstalledAt:    time.Now().UnixMilli(),
		}
		if hasTemplates {
			lp.TemplateDir = templateDirRel
		}
		if hasDocs {
			lp.DocsDir = docsDirRel
		}
		lf.Packages[pkg.ID] = lp

		// Rebuild RequiredBy references cleanly (tracking both direct package deps and slot:* deps!)
		syncRequiredByForPackage(&lf, pkg.ID, pkg.Requires)
	}

	// 3. Execute remove actions (preserve user-modified script-opts; reversible via stagingRoot/trash!)
	var cleanupDirsAfterCommit []string
	for _, act := range plan.Actions {
		if act.Kind != "remove" {
			continue
		}
		lp, ok := lf.Packages[act.PackageID]
		if !ok {
			continue
		}
		progress("remove", act.PackageID)
		for _, f := range lp.Files {
			target := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(f.Path))
			if lp.Status == "disabled" && isDisableIsolatableKind(f.Kind) && lp.DisabledDir != "" {
				target = filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir), filepath.FromSlash(f.Path))
			}
			if f.Kind == "script-opts" {
				if f.Preexisting {
					continue
				}
				if diskHash, herr := HashFileSHA256(target); herr == nil && !strings.EqualFold(diskHash, f.SHA256) {
					continue
				}
			}
			if err := moveToTrash(target); err != nil {
				rollbackAll()
				return origLF, err
			}
		}
		if lp.DisabledDir != "" {
			cleanupDirsAfterCommit = append(cleanupDirsAfterCommit, filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir)))
		}
		if lp.TemplateDir != "" {
			cleanupDirsAfterCommit = append(cleanupDirsAfterCommit, filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.TemplateDir)))
		}
		if lp.DocsDir != "" {
			cleanupDirsAfterCommit = append(cleanupDirsAfterCommit, filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DocsDir)))
		}
		delete(lf.Packages, act.PackageID)
		if _, hadOv := kb.Overrides[act.PackageID]; hadOv {
			delete(kb.Overrides, act.PackageID)
			kbModified = true
		}
		if _, hadSP := sp.Active[act.PackageID]; hadSP {
			delete(sp.Active, act.PackageID)
			spModified = true
		}
		for id, other := range lf.Packages {
			other.RequiredBy = removeStr(other.RequiredBy, act.PackageID)
			lf.Packages[id] = other
		}
	}

	// Reconcile RequiredBy across all enabled packages (handles slot provider swaps cleanly)
	reconcileRequiredBy(&lf)

	// 3b. Apply recipe.scriptOptsDefaults cleanly (unmodified/missing keys only, strictly zero secrets!)
	if len(plan.ScriptOptsDefaults) > 0 {
		evals, derr := evaluateScriptOptsDefaults(opts.MpvConfigDir, lf, byID, plan.ScriptOptsDefaults)
		if derr != nil {
			rollbackAll()
			return origLF, derr
		}
		for _, ev := range evals {
			if len(ev.applyMap) == 0 {
				continue
			}
			progress("configure", "seeding "+ev.relPath)
			if serr := ensureNoSymlinkUnderRoot(opts.MpvConfigDir, ev.absPath); serr != nil {
				rollbackAll()
				return origLF, serr
			}
			if st, serr := os.Lstat(ev.absPath); serr == nil {
				if st.Mode()&os.ModeSymlink != 0 {
					rollbackAll()
					return origLF, fmt.Errorf("security block: refusing to follow symlink at %s", ev.relPath)
				}
				if st.IsDir() {
					rollbackAll()
					return origLF, fmt.Errorf("cannot overwrite directory at %s", ev.relPath)
				}
				backedUpOverwrites = append(backedUpOverwrites, struct {
					dst  string
					data []byte
					mode os.FileMode
				}{dst: ev.absPath, data: ev.curRaw, mode: st.Mode().Perm()})
			} else if os.IsNotExist(serr) {
				createdFiles = append(createdFiles, ev.absPath)
			} else {
				rollbackAll()
				return origLF, serr
			}
			mode := os.FileMode(0o644)
			lp := lf.Packages[ev.pkgID]
			if ev.hasSecrets || (lp.Extension != nil && lp.Extension.ConfigMode == "0600") {
				mode = 0o600
			}
			if werr := atomicWriteInstalledFile(opts.MpvConfigDir, ev.absPath, ev.nextRaw, mode); werr != nil {
				rollbackAll()
				return origLF, werr
			}
		}
	}

	// 3c. Apply recipe.shaderPresets cleanly to ~~/.mpvhub/shader-presets.json
	if len(plan.ShaderPresets) > 0 {
		for pid, presetID := range plan.ShaderPresets {
			if _, installed := lf.Packages[pid]; installed {
				sp.Active[pid] = presetID
				spModified = true
			}
		}
	}

	// 4. Declaratively regenerate managed.mpv.conf + mpv.conf anchor + input.conf
	progress("configure", "regenerating managed.mpv.conf & input.conf")
	prevMpvRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "mpv.conf"))
	prevManagedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	prevInputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "input.conf"))
	nextMpvConf, nextManaged, nextInput, err := RecomputeManagedConfigsWithState(opts.MpvConfigDir, lf, plan.ManagedOptions, kb, sp)
	if err != nil {
		rollbackAll()
		return origLF, err
	}

	// 5. Static shader existence check (since --vo=null does not compile GLSL)
	if missingShaders := ValidateShaderPaths(opts.MpvConfigDir, string(nextManaged)); len(missingShaders) > 0 {
		rollbackAll()
		return origLF, fmt.Errorf("missing referenced shader files: %s", strings.Join(missingShaders, ", "))
	}

	// 6. Real mpv Dry-run verification BEFORE committing!
	if opts.MpvBin != "" {
		progress("dry-run", "validating with mpv")
		dr, derr := mpvenv.DryRunConfigDiff(ctx, opts.MpvBin, opts.MpvConfigDir, string(prevMpvRaw), string(prevManagedRaw), string(nextMpvConf), string(nextManaged))
		if derr != nil {
			rollbackAll()
			return origLF, derr
		}
		if !dr.OK {
			rollbackAll()
			return origLF, fmt.Errorf("mpv dry-run failed after package operation: %+v", dr.Issues)
		}
	}

	// 7. Atomically commit managed configs + lockfile.json
	if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)), nextManaged); err != nil {
		rollbackAll()
		return origLF, err
	}
	if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, "mpv.conf"), nextMpvConf); err != nil {
		rollbackAll()
		return origLF, err
	}
	if string(nextInput) != string(prevInputRaw) {
		if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, "input.conf"), nextInput); err != nil {
			rollbackAll()
			return origLF, err
		}
	}
	if kbModified {
		if err := SaveKeybindings(opts.MpvConfigDir, kb); err != nil {
			rollbackAll()
			return origLF, err
		}
	}
	if spModified {
		if err := SaveShaderPresets(opts.MpvConfigDir, sp); err != nil {
			rollbackAll()
			return origLF, err
		}
	}
	if err := SaveLockfile(opts.MpvConfigDir, lf); err != nil {
		rollbackAll()
		return origLF, err
	}

	// Post-commit cleanup of now-empty dirs & parent dirs
	for _, d := range cleanupDirsAfterCommit {
		_ = os.RemoveAll(d)
	}
	for _, act := range plan.Actions {
		if act.Kind == "enable" || act.Kind == "upgrade" {
			_ = os.RemoveAll(filepath.Join(opts.MpvConfigDir, filepath.FromSlash(safeDisabledSubdir(act.PackageID))))
		}
	}
	for _, m := range movedFiles {
		pruneEmptyParentDirs(filepath.Dir(m.from), opts.MpvConfigDir)
	}

	progress("done", "complete")
	return lf, nil
}

// InstallLocalPackage installs a package directly from a local manifest + archive file (Gate B CLI DX),
// running the FULL validation, SHA-256, directory allowlist, static risk scan, single-owner, and real mpv Dry-run pipeline.
func InstallLocalPackage(ctx context.Context, opts ApplyOptions, pkg PackageManifest, archivePath string) (Lockfile, error) {
	if err := ValidatePackageManifest(pkg); err != nil {
		return LoadLockfile(opts.MpvConfigDir), err
	}
	sha, err := HashFileSHA256(archivePath)
	if err != nil {
		return LoadLockfile(opts.MpvConfigDir), err
	}
	format := "tar.gz"
	if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
		format = "zip"
	}
	// If manifest already declares an artifact matching current OS/arch, preserve its executables/nativeLibs; otherwise synthesize one.
	if art, aerr := SelectArtifact(pkg, runtime.GOOS, runtime.GOARCH); aerr == nil {
		artCopy := *art
		artCopy.SHA256 = sha
		artCopy.Format = format
		pkg.Artifacts = []ArtifactSpec{artCopy}
	} else {
		pkg.Artifacts = []ArtifactSpec{{
			OS:     runtime.GOOS,
			Arch:   runtime.GOARCH,
			SHA256: sha,
			Format: format,
		}}
	}
	idx := RegistryIndex{
		FormatVersion: 1,
		Serial:        1,
		Packages:      []PackageManifest{pkg},
	}
	lf := LoadLockfile(opts.MpvConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "input.conf"))
	mpvVer := ""
	if opts.MpvBin != "" {
		if caps, cerr := mpvenv.Introspect(ctx, opts.MpvBin); cerr == nil && caps != nil {
			mpvVer = caps.Version
		}
	}
	plan, err := PlanInstall(idx, lf, []string{pkg.ID}, nil, runtime.GOOS, runtime.GOARCH, PlanContext{
		SourceID:      "local-dev",
		MpvVersion:    mpvVer,
		MpvhubVersion: AppVersion,
		UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw),
	})
	if err != nil {
		return lf, err
	}
	if opts.LocalArchiveByPkg == nil {
		opts.LocalArchiveByPkg = make(map[string]string)
	}
	opts.LocalArchiveByPkg[pkg.ID] = archivePath
	return ApplyChangePlan(ctx, opts, idx, TapConfig{ID: "local-dev"}, plan)
}

// SetPackageEnabled delegates directly to PlanToggle + ApplyChangePlan (single transactional engine).
func SetPackageEnabled(ctx context.Context, mpvConfigDir, mpvBin, pkgID string, enable bool) (Lockfile, error) {
	lf := LoadLockfile(mpvConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(mpvConfigDir, "input.conf"))
	plan, err := PlanToggle(lf, pkgID, enable, PlanContext{
		UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw),
	})
	if err != nil {
		return lf, err
	}
	if len(plan.Actions) == 0 {
		return lf, nil
	}
	return ApplyChangePlan(ctx, ApplyOptions{
		MpvConfigDir: mpvConfigDir,
		MpvBin:       mpvBin,
	}, RegistryIndex{}, TapConfig{}, plan)
}

func pruneEmptyParentDirs(dir, stopAt string) {
	cleanStop := filepath.Clean(stopAt)
	for {
		cur := filepath.Clean(dir)
		if cur == cleanStop || !strings.HasPrefix(cur, cleanStop) {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		_ = os.Remove(cur)
		dir = filepath.Dir(cur)
	}
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func removeStr(list []string, target string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}

func nonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}
