package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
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

func normalizeLockfile(lf *Lockfile) {
	if lf.Version == 0 {
		lf.Version = 1
	}
	if lf.Packages == nil {
		lf.Packages = make(map[string]LockedPackage)
	}
}

func LoadLockfile(mpvConfigDir string) Lockfile {
	lf := Lockfile{Version: 1, Packages: make(map[string]LockedPackage)}
	if mpvConfigDir != "" {
		if raw, err := os.ReadFile(LockfilePath(mpvConfigDir)); err == nil {
			_ = json.Unmarshal(raw, &lf)
		}
	}
	normalizeLockfile(&lf)
	return lf
}

func SaveLockfile(mpvConfigDir string, lf Lockfile) error {
	normalizeLockfile(&lf)
	raw, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(LockfilePath(mpvConfigDir), append(raw, '\n'))
	return err
}

var fileKindPrefixes = []struct{ prefix, kind string }{
	{"scripts/", "script"}, {"script-opts/", "script-opts"}, {"script-modules/", "script-module"},
	{"shaders/", "shader"}, {"fonts/", "font"},
}

func classifyFileKind(rel string) string {
	r := filepath.ToSlash(strings.TrimLeft(rel, "/"))
	for _, pk := range fileKindPrefixes {
		if strings.HasPrefix(r, pk.prefix) {
			return pk.kind
		}
	}
	if isTopLevelDocFile(r) {
		return "doc"
	}
	return "other"
}

// isTopLevelDocFile permits open-source compliance files (LICENSE*, COPYING*, NOTICE*, README*)
// at archive root, which are routed safely into ~~/.mpvhub/docs/<ns>__<slug>/ instead of ~~/.
func isTopLevelDocFile(rel string) bool {
	if strings.ContainsAny(rel, `/\`) || strings.HasPrefix(rel, ".") {
		return false
	}
	up := strings.ToUpper(rel)
	return slices.ContainsFunc([]string{"LICENSE", "LICENCE", "COPYING", "THIRD-PARTY-LICENSES", "NOTICE", "README"}, func(p string) bool {
		return strings.HasPrefix(up, p)
	})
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
	if len(parts) < 2 || slices.ContainsFunc(parts, func(s string) bool { return s == "" || strings.HasPrefix(s, ".") }) {
		return false
	}
	return slices.Contains([]string{"scripts", "script-opts", "script-modules", "shaders", "fonts"}, parts[0])
}

func safePkgDirSlug(pkgID string) string {
	return strings.ReplaceAll(strings.ReplaceAll(pkgID, "/", "__"), "..", "_")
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
			full := filepath.Join(mpvConfigDir, filepath.FromSlash(strings.TrimPrefix(p, "~~/")))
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
	var patches []mpvconf.PluginPatch
	for _, id := range sortedLockKeys(lf) {
		lp := lf.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		effShaders, _ := EffectiveShadersForPackage(lp, sp)
		if len(lp.MpvConfPatches) == 0 && len(effShaders) == 0 {
			continue
		}
		patches = append(patches, mpvconf.PluginPatch{PluginID: lp.ID, Options: maps.Clone(lp.MpvConfPatches), Shaders: effShaders})
	}
	return patches
}

// RecomputeManagedConfigsWithState regenerates managed configs using explicit KeybindingsStore and ShaderPresetsStore.
func RecomputeManagedConfigsWithState(mpvConfigDir string, lf Lockfile, extraGlobalOpts map[string]string, kb KeybindingsStore, sp ShaderPresetsStore) (mpvConfBytes, managedBytes, inputConfBytes []byte, err error) {
	userMpvRaw, _, err := mpvconf.ReadFileWithRevision(filepath.Join(mpvConfigDir, "mpv.conf"))
	if err != nil {
		return nil, nil, nil, err
	}
	curManagedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(mpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	curInputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(mpvConfigDir, "input.conf"))

	curState := mpvconf.ParseManagedMpvConf(curManagedRaw)
	if curState.GlobalOptions == nil {
		curState.GlobalOptions = make(map[string]string)
	}
	for k, v := range extraGlobalOpts {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			curState.GlobalOptions[k] = v
		}
	}

	var bindings []mpvconf.InputBinding
	for _, id := range sortedLockKeys(lf) {
		if lp := lf.Packages[id]; lp.Status == "enabled" {
			bindings = append(bindings, EffectiveBindingsForPackage(lp.ID, lp.InputBindings, kb)...)
		}
	}
	nextState := mpvconf.ManagedState{GlobalOptions: curState.GlobalOptions, PluginPatches: BuildPluginPatches(lf, sp), Profiles: curState.Profiles}
	mpvConfBytes = mpvconf.MountManagedAnchor(userMpvRaw)
	if managedBytes, err = mpvconf.RenderManagedMpvConf(nextState); err != nil {
		return nil, nil, nil, err
	}
	if inputConfBytes, err = mpvconf.UpdateInputConf(curInputRaw, bindings); err != nil {
		return nil, nil, nil, err
	}
	return mpvConfBytes, managedBytes, inputConfBytes, nil
}

func appendArtifactURLCandidate(urls *[]string, seen map[string]bool, rawURL, mirrorPrefix string) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return
	}
	if mirrored := RewriteWithGithubMirror(u, mirrorPrefix); mirrored != "" && !seen[mirrored] {
		seen[mirrored] = true
		*urls = append(*urls, mirrored)
	}
	if !seen[u] {
		seen[u] = true
		*urls = append(*urls, u)
	}
}

func downloadArtifact(ctx context.Context, source TapConfig, art ArtifactSpec, dstFile string) error {
	var urls []string
	seen := make(map[string]bool, 6)
	mirrorPrefix := GetNetworkConfig().GithubMirror
	mp := strings.TrimLeft(strings.TrimSpace(art.MirrorPath), "/")
	// For lightweight mirror-hosted packages (e.g. blobs/<file> on GitHub Pages + jsDelivr),
	// try IndexURL and non-release Mirrors FIRST so CDN users never stall on GitHub direct downloads.
	if mp != "" {
		if base := strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"); base != "" {
			appendArtifactURLCandidate(&urls, seen, base+"/"+mp, mirrorPrefix)
		}
		for _, m := range source.Mirrors {
			base := strings.TrimRight(strings.TrimSpace(m), "/")
			if base == "" || (strings.Contains(mp, "/") && strings.Contains(base, "/releases/")) {
				continue
			}
			appendArtifactURLCandidate(&urls, seen, base+"/"+mp, mirrorPrefix)
		}
	}
	appendArtifactURLCandidate(&urls, seen, art.URL, mirrorPrefix)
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
	return maps.Clone(src)
}

func cloneLockfile(lf Lockfile) Lockfile {
	if raw, err := json.Marshal(lf); err == nil {
		var cp Lockfile
		if json.Unmarshal(raw, &cp) == nil {
			if cp.Packages == nil {
				cp.Packages = make(map[string]LockedPackage)
			}
			return cp
		}
	}
	return Lockfile{Version: lf.Version, Packages: maps.Clone(lf.Packages)}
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
	rel, err := filepath.Rel(cleanRoot, filepath.Clean(targetPath))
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
		if os.IsNotExist(lerr) {
			return nil
		}
		if lerr != nil {
			return lerr
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("security block: refusing to follow symlink at %s", cur)
		}
	}
	return nil
}

func statSafeTarget(rootDir, absPath, relLabel string) (os.FileInfo, error) {
	if err := ensureNoSymlinkUnderRoot(rootDir, absPath); err != nil {
		return nil, err
	}
	st, err := os.Lstat(absPath)
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("security block: refusing to follow symlink at %s", relLabel)
	}
	if st.IsDir() {
		return nil, fmt.Errorf("cannot overwrite directory at %s", relLabel)
	}
	return st, nil
}

func atomicWriteInstalledFile(rootDir, targetPath string, data []byte, mode os.FileMode) error {
	if _, err := statSafeTarget(rootDir, targetPath, targetPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o750); err != nil {
		return err
	}
	_, err := mpvconf.AtomicWriteFileMode(targetPath, data, mode)
	return err
}

func addRequiredByForSlot(lf *Lockfile, allIDs []string, pkgID, slot string) {
	for _, id := range allIDs {
		if id == pkgID {
			continue
		}
		other := lf.Packages[id]
		if other.Status != "enabled" || !containsStr(other.Provides, slot) {
			continue
		}
		if !containsStr(other.RequiredBy, pkgID) {
			other.RequiredBy = append(other.RequiredBy, pkgID)
			sort.Strings(other.RequiredBy)
			lf.Packages[id] = other
		}
		return
	}
}

func syncRequiredByForPackage(lf *Lockfile, pkgID string, requires []string) {
	if lf == nil || lf.Packages == nil {
		return
	}
	for id, other := range lf.Packages {
		if containsStr(other.RequiredBy, pkgID) {
			other.RequiredBy = removeStr(other.RequiredBy, pkgID)
			lf.Packages[id] = other
		}
	}
	allIDs := sortedLockKeys(*lf)
	for _, depSpec := range requires {
		dc, derr := ParseDepConstraint(depSpec, true)
		if derr != nil {
			continue
		}
		if dc.IsSlot {
			addRequiredByForSlot(lf, allIDs, pkgID, dc.Slot)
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
	for _, id := range sortedLockKeys(*lf) {
		if lp := lf.Packages[id]; lp.Status == "enabled" && len(lp.Requires) > 0 {
			syncRequiredByForPackage(lf, id, lp.Requires)
		}
	}
}

func verifyScannedBinaries(pkgID string, art ArtifactSpec, findings []RiskFinding) error {
	execAllow := make(map[string]bool, len(art.Executables))
	for _, ex := range art.Executables {
		execAllow[filepath.ToSlash(filepath.Clean(strings.TrimSpace(ex)))] = true
	}
	libAllow := make(map[string]bool, len(art.NativeLibs))
	for _, lb := range art.NativeLibs {
		libAllow[filepath.ToSlash(filepath.Clean(strings.TrimSpace(lb)))] = true
	}
	for _, finding := range findings {
		norm := filepath.ToSlash(filepath.Clean(finding.File))
		if finding.Rule == "compiled-binary" && !execAllow[norm] {
			return fmt.Errorf("security block: %s contains undeclared native executable %q", pkgID, norm)
		}
		if finding.Rule == "native-lib" && !libAllow[norm] && !execAllow[norm] {
			return fmt.Errorf("security block: %s contains undeclared native library %q", pkgID, norm)
		}
	}
	return nil
}

func verifyDeclaredShadersExtracted(pkg PackageManifest, extracted []ExtractedFile) error {
	if len(pkg.Shaders) == 0 && len(pkg.ShaderPresets) == 0 {
		return nil
	}
	extractedSet := make(map[string]bool, len(extracted))
	for _, ef := range extracted {
		extractedSet[ef.RelPath] = true
	}
	for _, sh := range pkg.Shaders {
		if !extractedSet[strings.TrimPrefix(strings.TrimSpace(sh.Path), "~~/")] {
			return fmt.Errorf("security block: %s declares shader %q not present in package archive", pkg.ID, sh.Path)
		}
	}
	for _, pr := range pkg.ShaderPresets {
		for _, sh := range pr.Shaders {
			if !extractedSet[strings.TrimPrefix(strings.TrimSpace(sh.Path), "~~/")] {
				return fmt.Errorf("security block: %s preset %q declares shader %q not present in package archive", pkg.ID, pr.ID, sh.Path)
			}
		}
	}
	return nil
}

func verifyExtractedPackage(pkg PackageManifest, art ArtifactSpec, extractDir string, extracted []ExtractedFile, isLocal bool) (RiskReport, error) {
	for _, ef := range extracted {
		if !IsAllowedPackageInstallPath(ef.RelPath) {
			return RiskReport{}, fmt.Errorf("security block: %s archive entry %q is outside allowed package directories (scripts/, script-opts/, script-modules/, shaders/, fonts/, or top-level LICENSE/README)", pkg.ID, ef.RelPath)
		}
	}
	scanRep, err := ScanDirectory(extractDir)
	if err != nil {
		return RiskReport{}, err
	}
	if !isLocal {
		if okCap, undeclared := CapabilitiesSubset(scanRep.Capabilities, pkg.Capabilities); !okCap {
			return RiskReport{}, fmt.Errorf("security block: %s archive exhibits undeclared capabilities [%s] not attested in registry index", pkg.ID, strings.Join(undeclared, ", "))
		}
	}
	if err := verifyScannedBinaries(pkg.ID, art, scanRep.Findings); err != nil {
		return RiskReport{}, err
	}
	if err := verifyDeclaredShadersExtracted(pkg, extracted); err != nil {
		return RiskReport{}, err
	}
	return scanRep, nil
}

func buildLockedPackage(pkg PackageManifest, prevPkg LockedPackage, sourceID, reason string, effSysDeps []string, effPatches map[string]string, effBindings []mpvconf.InputBinding, effCaps []string, newOwned []OwnedFile) LockedPackage {
	lp := LockedPackage{
		ID: pkg.ID, Name: strings.TrimSpace(pkg.Name), L10n: clonePackageL10n(pkg.L10n),
		Version: pkg.Version, SourceID: sourceID, Status: "enabled", InstallReason: reason,
		RequiredBy: append([]string(nil), prevPkg.RequiredBy...),
		Provides:   append([]string(nil), pkg.Provides...),
		Requires:   append([]string(nil), pkg.Requires...),
		Conflicts:  append([]string(nil), pkg.Conflicts...),
		SystemDeps: effSysDeps, Capabilities: effCaps, Files: newOwned,
		MpvConfPatches: effPatches, Shaders: pkg.Shaders, ShaderPresets: pkg.ShaderPresets,
		InputBindings: effBindings, ScriptOptsName: pkg.ScriptOptsName,
		OptionGroups: pkg.OptionGroups, OptionsSchema: pkg.OptionsSchema,
		Extension: pkg.Extension, InstalledAt: time.Now().UnixMilli(),
	}
	if slices.ContainsFunc(newOwned, func(f OwnedFile) bool { return f.Kind == "script-opts" }) {
		lp.TemplateDir = safeTemplateSubdir(pkg.ID)
	}
	if slices.ContainsFunc(newOwned, func(f OwnedFile) bool { return f.Kind == "doc" }) {
		lp.DocsDir = safeDocsSubdir(pkg.ID)
	}
	return lp
}

func isFileHashModified(target, expectedSHA256 string) bool {
	diskHash, err := HashFileSHA256(target)
	return err == nil && diskHash != "" && !strings.EqualFold(diskHash, expectedSHA256)
}

func installFileMode(pkg PackageManifest, kind string, executable bool) os.FileMode {
	if executable && runtime.GOOS != "windows" {
		return 0o755
	}
	if kind == "script-opts" && (HasSecretOptions(&pkg) || (pkg.Extension != nil && pkg.Extension.ConfigMode == "0600")) {
		return 0o600
	}
	return 0o644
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
	if art, aerr := SelectArtifact(pkg, runtime.GOOS, runtime.GOARCH); aerr == nil {
		artCopy := *art
		artCopy.SHA256, artCopy.Format = sha, format
		pkg.Artifacts = []ArtifactSpec{artCopy}
	} else {
		pkg.Artifacts = []ArtifactSpec{{OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: sha, Format: format}}
	}
	idx := RegistryIndex{FormatVersion: 1, Serial: 1, Packages: []PackageManifest{pkg}}
	lf := LoadLockfile(opts.MpvConfigDir)
	inputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "input.conf"))
	mpvVer := ""
	if opts.MpvBin != "" {
		if caps, cerr := mpvenv.Introspect(ctx, opts.MpvBin); cerr == nil && caps != nil {
			mpvVer = caps.Version
		}
	}
	plan, err := PlanInstall(idx, lf, []string{pkg.ID}, nil, runtime.GOOS, runtime.GOARCH, PlanContext{
		SourceID: "local-dev", MpvVersion: mpvVer, MpvhubVersion: AppVersion,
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
	plan, err := PlanToggle(lf, pkgID, enable, PlanContext{UserInputKeys: mpvconf.ParseUserInputKeys(inputRaw)})
	if err != nil || len(plan.Actions) == 0 {
		return lf, err
	}
	return ApplyChangePlan(ctx, ApplyOptions{MpvConfigDir: mpvConfigDir, MpvBin: mpvBin}, RegistryIndex{}, TapConfig{}, plan)
}

func pruneEmptyParentDirs(dir, stopAt string) {
	cleanStop := filepath.Clean(stopAt)
	for cur := filepath.Clean(dir); cur != cleanStop && strings.HasPrefix(cur, cleanStop); cur = filepath.Dir(cur) {
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		_ = os.Remove(cur)
	}
}

func containsStr(list []string, target string) bool {
	return slices.Contains(list, target)
}

func buildApplySnapPaths(plan ChangePlan, byID map[string]PackageManifest, lf Lockfile) []string {
	snapPaths := []string{"mpv.conf", mpvconf.ManagedRelPath, "input.conf", LockfileRelPath, KeybindingsRelPath, ShaderPresetsRelPath}
	for pid := range plan.ScriptOptsDefaults {
		optName := byID[pid].ScriptOptsName
		if optName == "" {
			optName = lf.Packages[pid].ScriptOptsName
		}
		if optName != "" && reSafeScriptOptName.MatchString(optName) && !strings.Contains(optName, "..") {
			snapPaths = append(snapPaths, "script-opts/"+optName+".conf")
		}
	}
	return snapPaths
}

func removeStr(list []string, target string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == target })
}
