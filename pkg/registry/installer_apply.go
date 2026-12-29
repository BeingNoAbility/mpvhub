package registry

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

// ApplyOptions configures transactional execution of a ChangePlan.
type ApplyOptions struct {
	MpvConfigDir           string
	MpvBin                 string
	IndexExpired           bool
	ForceOverwriteModified bool
	LocalArchiveByPkg      map[string]string // optional explicit local archive path (CLI --local dev testing only)
	OnProgress             func(step, detail string)
}

type movedRecord struct{ from, to string }

type overwriteBackup struct {
	dst  string
	data []byte
	mode os.FileMode
}

type stagedPackage struct {
	extracted  []ExtractedFile
	extractDir string
	scanRep    RiskReport
	isLocal    bool
}

type applyTx struct {
	opts                    ApplyOptions
	byID                    map[string]PackageManifest
	source                  TapConfig
	plan                    ChangePlan
	snapID, stagingRoot     string
	lf                      Lockfile
	kb                      KeybindingsStore
	sp                      ShaderPresetsStore
	kbModified, spModified  bool
	ownerOf                 map[string]string
	createdFiles, cleanDirs []string
	movedFiles              []movedRecord
	backedUpOverwrites      []overwriteBackup
	trashCounter            int
}

func newApplyTx(opts ApplyOptions, byID map[string]PackageManifest, source TapConfig, plan ChangePlan, lf Lockfile, snapID, stagingRoot string) *applyTx {
	ownerOf := make(map[string]string)
	for id, lp := range lf.Packages {
		for _, f := range lp.Files {
			ownerOf[ownerPathKey(f.Path)] = id
		}
	}
	return &applyTx{
		opts: opts, byID: byID, source: source, plan: plan,
		snapID: snapID, stagingRoot: stagingRoot, lf: lf,
		kb: LoadKeybindings(opts.MpvConfigDir), sp: LoadShaderPresets(opts.MpvConfigDir),
		ownerOf: ownerOf,
	}
}

func (tx *applyTx) progress(step, detail string) {
	if tx.opts.OnProgress != nil {
		tx.opts.OnProgress(step, detail)
	}
}

func (tx *applyTx) rollback() {
	for i := len(tx.createdFiles) - 1; i >= 0; i-- {
		_ = os.Remove(tx.createdFiles[i])
	}
	for i := len(tx.backedUpOverwrites) - 1; i >= 0; i-- {
		b := tx.backedUpOverwrites[i]
		_ = os.MkdirAll(filepath.Dir(b.dst), 0o750)
		_, _ = mpvconf.AtomicWriteFileMode(b.dst, b.data, b.mode)
	}
	for i := len(tx.movedFiles) - 1; i >= 0; i-- {
		m := tx.movedFiles[i]
		_ = os.MkdirAll(filepath.Dir(m.from), 0o750)
		_ = os.Rename(m.to, m.from)
	}
	_, _ = mpvconf.RollbackSnapshot(tx.opts.MpvConfigDir, tx.snapID)
}

func (tx *applyTx) moveToTrash(absPath string) error {
	_, statErr := os.Stat(absPath)
	if errors.Is(statErr, os.ErrNotExist) {
		return nil
	}
	if statErr != nil {
		return statErr
	}
	tx.trashCounter++
	trashDst := filepath.Join(tx.stagingRoot, "trash", fmt.Sprintf("%04d_%s", tx.trashCounter, filepath.Base(absPath)))
	if err := os.MkdirAll(filepath.Dir(trashDst), 0o700); err != nil {
		return err
	}
	rerr := os.Rename(absPath, trashDst)
	if rerr == nil {
		tx.movedFiles = append(tx.movedFiles, movedRecord{from: absPath, to: trashDst})
		return nil
	}
	raw, err := os.ReadFile(absPath) //nolint:gosec // G304: reads validated package file during cross-device trash fallback
	if err != nil {
		return rerr
	}
	mode := os.FileMode(0o644)
	if st, _ := os.Stat(absPath); st != nil {
		mode = st.Mode().Perm()
	}
	if err := os.WriteFile(trashDst, raw, mode); err != nil { //nolint:gosec // G703: trashDst is scoped inside stagingRoot/trash using filepath.Base
		return err
	}
	if err := os.Remove(absPath); err != nil {
		return err
	}
	tx.backedUpOverwrites = append(tx.backedUpOverwrites, overwriteBackup{dst: absPath, data: raw, mode: mode})
	return nil
}

func (tx *applyTx) backupOrTrackCreate(absPath, relLabel string, preRead []byte) error {
	st, err := statSafeTarget(tx.opts.MpvConfigDir, absPath, relLabel)
	if os.IsNotExist(err) {
		tx.createdFiles = append(tx.createdFiles, absPath)
		return nil
	}
	if err != nil {
		return err
	}
	oldRaw := preRead
	if oldRaw == nil {
		oldRaw, _ = os.ReadFile(absPath) //nolint:gosec // G304: absPath validated via statSafeTarget under MpvConfigDir
	}
	tx.backedUpOverwrites = append(tx.backedUpOverwrites, overwriteBackup{dst: absPath, data: oldRaw, mode: st.Mode().Perm()})
	return nil
}

func (tx *applyTx) moveIsolatableFiles(files []OwnedFile, srcRoot, dstRoot string) error {
	for _, f := range files {
		if !isDisableIsolatableKind(f.Kind) {
			continue
		}
		src, dst := filepath.Join(srcRoot, filepath.FromSlash(f.Path)), filepath.Join(dstRoot, filepath.FromSlash(f.Path))
		if _, err := os.Stat(src); err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			return err
		}
		tx.movedFiles = append(tx.movedFiles, movedRecord{from: src, to: dst})
	}
	return nil
}

func (tx *applyTx) applyToggleAction(act ChangeAction) error {
	lp, ok := tx.lf.Packages[act.PackageID]
	if !ok || (act.Kind == "disable" && lp.Status == "disabled") || (act.Kind != "disable" && lp.Status == "enabled") {
		return nil
	}
	if act.Kind == "disable" {
		tx.progress("disable", act.PackageID)
		disRel := safeDisabledSubdir(act.PackageID)
		if err := tx.moveIsolatableFiles(lp.Files, tx.opts.MpvConfigDir, filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(disRel))); err != nil {
			return err
		}
		lp.Status, lp.DisabledDir = "disabled", disRel
		tx.lf.Packages[act.PackageID] = lp
		if len(lp.Requires) > 0 {
			syncRequiredByForPackage(&tx.lf, act.PackageID, nil)
		}
		return nil
	}
	tx.progress("enable", act.PackageID)
	if lp.DisabledDir != "" {
		if err := tx.moveIsolatableFiles(lp.Files, filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir)), tx.opts.MpvConfigDir); err != nil {
			return err
		}
	}
	lp.Status, lp.DisabledDir = "enabled", ""
	reqs := lp.Requires
	if pkg, hasManifest := tx.byID[act.PackageID]; hasManifest {
		reqs, lp.Requires = pkg.Requires, append([]string(nil), pkg.Requires...)
		if lp.Name == "" && strings.TrimSpace(pkg.Name) != "" {
			lp.Name = strings.TrimSpace(pkg.Name)
		}
		if len(lp.L10n) == 0 && len(pkg.L10n) > 0 {
			lp.L10n = clonePackageL10n(pkg.L10n)
		}
	}
	tx.lf.Packages[act.PackageID] = lp
	if len(reqs) > 0 {
		syncRequiredByForPackage(&tx.lf, act.PackageID, reqs)
	}
	return nil
}

func (tx *applyTx) stageAndVerifyPackage(ctx context.Context, actIdx int, pkg PackageManifest, art *ArtifactSpec) (stagedPackage, error) {
	normFmt, err := NormalizeArchiveFormat(art.Format)
	if err != nil {
		return stagedPackage{}, err
	}
	archExt := ".tar.gz"
	if normFmt == "zip" {
		archExt = ".zip"
	}
	archPath := filepath.Join(tx.stagingRoot, fmt.Sprintf("pkg-%04d%s", actIdx, archExt))
	if !strings.HasPrefix(filepath.Clean(archPath), filepath.Clean(tx.stagingRoot)+string(filepath.Separator)) {
		return stagedPackage{}, errors.New("security block: staging archive path escaped stagingRoot")
	}

	localPath := strings.TrimSpace(tx.opts.LocalArchiveByPkg[pkg.ID])
	isLocal := localPath != ""
	if isLocal {
		tx.progress("local", pkg.ID+"@"+pkg.Version)
		rawArch, rerr := os.ReadFile(localPath) //nolint:gosec // G304: explicit user-specified local archive path for dev install
		if rerr != nil {
			return stagedPackage{}, fmt.Errorf("read local archive %s: %w", localPath, rerr)
		}
		if werr := os.WriteFile(archPath, rawArch, 0o600); werr != nil { //nolint:gosec // G703: archPath prefix-verified inside stagingRoot
			return stagedPackage{}, werr
		}
	} else {
		tx.progress("download", pkg.ID+"@"+pkg.Version)
		if derr := downloadArtifact(ctx, tx.source, *art, archPath); derr != nil {
			return stagedPackage{}, fmt.Errorf("download %s: %w", pkg.ID, derr)
		}
	}

	extractDir := filepath.Join(tx.stagingRoot, fmt.Sprintf("u-%04d", actIdx))
	tx.progress("verify", pkg.ID)
	extracted, err := VerifyAndExtract(archPath, art.SHA256, normFmt, extractDir, art.Executables)
	if err != nil {
		return stagedPackage{}, fmt.Errorf("verify/extract %s: %w", pkg.ID, err)
	}
	scanRep, err := verifyExtractedPackage(pkg, *art, extractDir, extracted, isLocal)
	if err != nil {
		return stagedPackage{}, err
	}
	return stagedPackage{extracted: extracted, extractDir: extractDir, scanRep: scanRep, isLocal: isLocal}, nil
}

func (tx *applyTx) resolveExistingInstallTarget(pkg PackageManifest, ef ExtractedFile, installRel, ownerKey, dstAbs, kind, templateDirRel string, hadPrev bool, prevFiles map[string]OwnedFile) (OwnedFile, bool, error) {
	lst, err := statSafeTarget(tx.opts.MpvConfigDir, dstAbs, installRel)
	if os.IsNotExist(err) {
		tx.createdFiles = append(tx.createdFiles, dstAbs)
		return OwnedFile{}, false, nil
	}
	if err != nil {
		return OwnedFile{}, false, err
	}
	oldOwned, wasMine := prevFiles[ownerKey]
	if !hadPrev || !wasMine {
		if kind != "script-opts" {
			return OwnedFile{}, false, fmt.Errorf("unmanaged file conflict at %s (refusing overwrite)", installRel)
		}
		if !hadPrev {
			tx.progress("warn", fmt.Sprintf("保留已有用户配置 %s（包默认模板已存入 %s）", installRel, templateDirRel))
		}
		tx.ownerOf[ownerKey] = pkg.ID
		return OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Preexisting: true}, true, nil
	}
	if kind == "script-opts" && oldOwned.Preexisting {
		return OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Preexisting: true}, true, nil
	}
	if isFileHashModified(dstAbs, oldOwned.SHA256) {
		if kind == "script-opts" {
			return OwnedFile{Path: installRel, SHA256: oldOwned.SHA256, Kind: kind}, true, nil
		}
		if !tx.opts.ForceOverwriteModified {
			return OwnedFile{}, false, fmt.Errorf("user-modified file at %s differs from recorded sha256; refusing silent overwrite", installRel)
		}
	}
	oldRaw, _ := os.ReadFile(dstAbs) //nolint:gosec // G304: dstAbs validated via statSafeTarget under MpvConfigDir
	tx.backedUpOverwrites = append(tx.backedUpOverwrites, overwriteBackup{dst: dstAbs, data: oldRaw, mode: lst.Mode().Perm()})
	return OwnedFile{}, false, nil
}

func (tx *applyTx) installSingleExtractedFile(pkg PackageManifest, extractDir, templateDirRel, docsDirRel string, ef ExtractedFile, hadPrev bool, prevFiles map[string]OwnedFile) (OwnedFile, error) {
	kind := classifyFileKind(ef.RelPath)
	data, err := os.ReadFile(filepath.Join(extractDir, filepath.FromSlash(ef.RelPath))) //nolint:gosec // G304: ef.RelPath is verified extracted file inside staging extractDir
	if err != nil {
		return OwnedFile{}, err
	}
	installRel := ef.RelPath
	if kind == "doc" {
		installRel = filepath.ToSlash(filepath.Join(filepath.FromSlash(docsDirRel), filepath.Base(ef.RelPath)))
	}
	if kind == "script-opts" {
		tmplDst := filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(templateDirRel), filepath.FromSlash(ef.RelPath))
		if berr := tx.backupOrTrackCreate(tmplDst, tmplDst, nil); berr != nil {
			return OwnedFile{}, berr
		}
		if werr := atomicWriteInstalledFile(tx.opts.MpvConfigDir, tmplDst, data, 0o600); werr != nil {
			return OwnedFile{}, werr
		}
	}
	ownerKey := ownerPathKey(installRel)
	if prevOwner, exists := tx.ownerOf[ownerKey]; exists && prevOwner != pkg.ID {
		return OwnedFile{}, fmt.Errorf("single-owner conflict: %s is already owned by %s", installRel, prevOwner)
	}
	dstAbs := filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(installRel))
	preserved, skipWrite, err := tx.resolveExistingInstallTarget(pkg, ef, installRel, ownerKey, dstAbs, kind, templateDirRel, hadPrev, prevFiles)
	if err != nil || skipWrite {
		return preserved, err
	}
	mode := installFileMode(pkg, kind, ef.Executable)
	if werr := atomicWriteInstalledFile(tx.opts.MpvConfigDir, dstAbs, data, mode); werr != nil {
		return OwnedFile{}, werr
	}
	if mode == 0o755 {
		_ = os.Chmod(dstAbs, 0o755) //nolint:gosec // G302: executable permission required for explicitly declared package binaries
	}
	tx.ownerOf[ownerKey] = pkg.ID
	return OwnedFile{Path: installRel, SHA256: ef.SHA256, Kind: kind, Executable: ef.Executable}, nil
}

func (tx *applyTx) installExtractedFiles(pkg PackageManifest, extractDir string, extracted []ExtractedFile, hadPrev bool, prevFiles map[string]OwnedFile) ([]OwnedFile, error) {
	templateDirRel, docsDirRel := safeTemplateSubdir(pkg.ID), safeDocsSubdir(pkg.ID)
	newOwned := make([]OwnedFile, 0, len(extracted))
	tx.progress("install", pkg.ID)
	for _, ef := range extracted {
		owned, err := tx.installSingleExtractedFile(pkg, extractDir, templateDirRel, docsDirRel, ef, hadPrev, prevFiles)
		if err != nil {
			return nil, err
		}
		newOwned = append(newOwned, owned)
	}
	return newOwned, nil
}

func (tx *applyTx) cleanupObsoleteFiles(prevPkg LockedPackage, newOwned []OwnedFile) error {
	newSet := make(map[string]bool, len(newOwned))
	for _, nf := range newOwned {
		newSet[ownerPathKey(nf.Path)] = true
	}
	for _, oldF := range prevPkg.Files {
		if newSet[ownerPathKey(oldF.Path)] || oldF.Kind == "script-opts" {
			continue
		}
		if err := tx.moveToTrash(filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(oldF.Path))); err != nil {
			return err
		}
		delete(tx.ownerOf, ownerPathKey(oldF.Path))
	}
	return nil
}

func (tx *applyTx) applyInstallAction(ctx context.Context, actIdx int, act ChangeAction) error {
	pkg, ok := tx.byID[act.PackageID]
	if !ok {
		return fmt.Errorf("missing manifest for %s", act.PackageID)
	}
	if err := ValidatePackageManifest(pkg); err != nil {
		return err
	}
	art, err := SelectArtifact(pkg, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}
	staged, err := tx.stageAndVerifyPackage(ctx, actIdx, pkg, art)
	if err != nil {
		return err
	}
	prevPkg, hadPrev := tx.lf.Packages[pkg.ID]
	prevFiles := make(map[string]OwnedFile, len(prevPkg.Files))
	for _, pf := range prevPkg.Files {
		prevFiles[ownerPathKey(pf.Path)] = pf
	}
	newOwned, err := tx.installExtractedFiles(pkg, staged.extractDir, staged.extracted, hadPrev, prevFiles)
	if err != nil {
		return err
	}
	if err := tx.cleanupObsoleteFiles(prevPkg, newOwned); err != nil {
		return err
	}
	effSysDeps, effPatches, effBindings := ResolveEffectiveOSManifest(pkg, runtime.GOOS)
	effCaps := append([]string(nil), staged.scanRep.Capabilities...)
	if !staged.isLocal && len(pkg.Capabilities) > 0 {
		effCaps = append([]string(nil), pkg.Capabilities...)
	}
	if err := ValidateInstalledAdminEntry(pkg.ID, pkg.Extension, newOwned, effCaps, staged.scanRep.Findings, runtime.GOOS); err != nil {
		return err
	}
	tx.lf.Packages[pkg.ID] = buildLockedPackage(pkg, prevPkg, tx.source.ID, act.Reason, effSysDeps, effPatches, effBindings, effCaps, newOwned)
	syncRequiredByForPackage(&tx.lf, pkg.ID, pkg.Requires)
	return nil
}

func (tx *applyTx) applyRemoveAction(act ChangeAction) error {
	lp, ok := tx.lf.Packages[act.PackageID]
	if !ok {
		return nil
	}
	tx.progress("remove", act.PackageID)
	for _, f := range lp.Files {
		target := filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(f.Path))
		if lp.Status == "disabled" && isDisableIsolatableKind(f.Kind) && lp.DisabledDir != "" {
			target = filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir), filepath.FromSlash(f.Path))
		}
		if f.Kind == "script-opts" && (f.Preexisting || isFileHashModified(target, f.SHA256)) {
			continue
		}
		if err := tx.moveToTrash(target); err != nil {
			return err
		}
	}
	for _, relDir := range []string{lp.DisabledDir, lp.TemplateDir, lp.DocsDir} {
		if relDir != "" {
			tx.cleanDirs = append(tx.cleanDirs, filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(relDir)))
		}
	}
	delete(tx.lf.Packages, act.PackageID)
	if _, hadOv := tx.kb.Overrides[act.PackageID]; hadOv {
		delete(tx.kb.Overrides, act.PackageID)
		tx.kbModified = true
	}
	if _, hadSP := tx.sp.Active[act.PackageID]; hadSP {
		delete(tx.sp.Active, act.PackageID)
		tx.spModified = true
	}
	syncRequiredByForPackage(&tx.lf, act.PackageID, nil)
	return nil
}

func (tx *applyTx) applyRecipeScriptOptsDefaults() error {
	if len(tx.plan.ScriptOptsDefaults) == 0 {
		return nil
	}
	evals, err := evaluateScriptOptsDefaults(tx.opts.MpvConfigDir, tx.lf, tx.byID, tx.plan.ScriptOptsDefaults)
	if err != nil {
		return err
	}
	for _, ev := range evals {
		if len(ev.applyMap) == 0 {
			continue
		}
		tx.progress("configure", "seeding "+ev.relPath)
		if err := tx.backupOrTrackCreate(ev.absPath, ev.relPath, ev.curRaw); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if lp := tx.lf.Packages[ev.pkgID]; ev.hasSecrets || (lp.Extension != nil && lp.Extension.ConfigMode == "0600") {
			mode = 0o600
		}
		if err := atomicWriteInstalledFile(tx.opts.MpvConfigDir, ev.absPath, ev.nextRaw, mode); err != nil {
			return err
		}
	}
	return nil
}

func (tx *applyTx) commitManagedConfigsWithRollback(ctx context.Context) error {
	cfgDir := tx.opts.MpvConfigDir
	managedPath := filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	mpvPath, inputPath := filepath.Join(cfgDir, "mpv.conf"), filepath.Join(cfgDir, "input.conf")

	tx.progress("configure", "regenerating managed.mpv.conf & input.conf")
	prevMpvRaw, _, _ := mpvconf.ReadFileWithRevision(mpvPath)
	prevManagedRaw, _, _ := mpvconf.ReadFileWithRevision(managedPath)
	prevInputRaw, _, _ := mpvconf.ReadFileWithRevision(inputPath)
	nextMpvConf, nextManaged, nextInput, err := RecomputeManagedConfigsWithState(cfgDir, tx.lf, tx.plan.ManagedOptions, tx.kb, tx.sp)
	if err != nil {
		return err
	}
	if missing := ValidateShaderPaths(cfgDir, string(nextManaged)); len(missing) > 0 {
		return fmt.Errorf("missing referenced shader files: %s", strings.Join(missing, ", "))
	}
	if tx.opts.MpvBin != "" {
		tx.progress("dry-run", "validating with mpv")
		dr, derr := mpvenv.DryRunConfigDiff(ctx, tx.opts.MpvBin, cfgDir, string(prevMpvRaw), string(prevManagedRaw), string(nextMpvConf), string(nextManaged))
		if derr != nil {
			return derr
		}
		if !dr.OK {
			return fmt.Errorf("mpv dry-run failed after package operation: %+v", dr.Issues)
		}
	}
	if _, err := mpvconf.AtomicWriteFile(managedPath, nextManaged); err != nil {
		return err
	}
	if _, err := mpvconf.AtomicWriteFile(mpvPath, nextMpvConf); err != nil {
		return err
	}
	if string(nextInput) != string(prevInputRaw) {
		if _, err := mpvconf.AtomicWriteFile(inputPath, nextInput); err != nil {
			return err
		}
	}
	if tx.kbModified {
		if err := SaveKeybindings(cfgDir, tx.kb); err != nil {
			return err
		}
	}
	if tx.spModified {
		if err := SaveShaderPresets(cfgDir, tx.sp); err != nil {
			return err
		}
	}
	return SaveLockfile(cfgDir, tx.lf)
}

func (tx *applyTx) runAction(ctx context.Context, actIdx int, act ChangeAction) error {
	switch act.Kind {
	case "disable", "enable":
		return tx.applyToggleAction(act)
	case "install", "upgrade":
		return tx.applyInstallAction(ctx, actIdx, act)
	case "remove":
		return tx.applyRemoveAction(act)
	default:
		return nil
	}
}

func (tx *applyTx) execute(ctx context.Context) error {
	for _, kinds := range [][]string{{"disable"}, {"enable"}, {"install", "upgrade"}, {"remove"}} {
		for actIdx, act := range tx.plan.Actions {
			if slices.Contains(kinds, act.Kind) {
				if err := tx.runAction(ctx, actIdx, act); err != nil {
					return err
				}
			}
		}
	}
	reconcileRequiredBy(&tx.lf)
	if err := tx.applyRecipeScriptOptsDefaults(); err != nil {
		return err
	}
	for pid, presetID := range tx.plan.ShaderPresets {
		if _, installed := tx.lf.Packages[pid]; installed {
			tx.sp.Active[pid], tx.spModified = presetID, true
		}
	}
	return tx.commitManagedConfigsWithRollback(ctx)
}

func (tx *applyTx) postCommitCleanup() {
	for _, d := range tx.cleanDirs {
		_ = os.RemoveAll(d)
	}
	for _, act := range tx.plan.Actions {
		if act.Kind == "enable" || act.Kind == "upgrade" {
			_ = os.RemoveAll(filepath.Join(tx.opts.MpvConfigDir, filepath.FromSlash(safeDisabledSubdir(act.PackageID))))
		}
	}
	for _, m := range tx.movedFiles {
		pruneEmptyParentDirs(filepath.Dir(m.from), tx.opts.MpvConfigDir)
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
	if err := validateOptionMap("change-plan", plan.ManagedOptions); err != nil {
		return LoadLockfile(opts.MpvConfigDir), err
	}
	byID := make(map[string]PackageManifest, len(index.Packages))
	for _, p := range index.Packages {
		byID[p.ID] = p
	}
	lf := LoadLockfile(opts.MpvConfigDir)
	origLF := cloneLockfile(lf)
	snap, err := mpvconf.CreateSnapshot(opts.MpvConfigDir, "", "store-apply", buildApplySnapPaths(plan, byID, lf))
	if err != nil {
		return origLF, err
	}
	stagingRoot, err := os.MkdirTemp("", "mpvhub-stage-*")
	if err != nil {
		return origLF, err
	}
	defer func() { _ = os.RemoveAll(stagingRoot) }()

	tx := newApplyTx(opts, byID, source, plan, lf, snap.ID, stagingRoot)
	if err := tx.execute(ctx); err != nil {
		tx.rollback()
		return origLF, err
	}
	tx.postCommitCleanup()
	tx.progress("done", "complete")
	return tx.lf, nil
}
