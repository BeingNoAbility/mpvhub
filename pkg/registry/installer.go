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
	default:
		return "other"
	}
}

// isAllowedPackageInstallPath enforces that extracted package files may ONLY land inside standard
// mpv plugin/asset directories (never root mpv.conf / input.conf / .mpvhub/* or hidden dot-dirs).
func isAllowedPackageInstallPath(rel string) bool {
	r := filepath.ToSlash(strings.TrimSpace(rel))
	if r == "" || strings.HasPrefix(r, "/") || strings.Contains(r, "..") {
		return false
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

func safeDisabledSubdir(pkgID string) string {
	s := strings.ReplaceAll(pkgID, "/", "__")
	s = strings.ReplaceAll(s, "..", "_")
	return filepath.ToSlash(filepath.Join(".mpvhub", "disabled", s))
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
// from ALL currently enabled packages plus existing/extra user global options.
func RecomputeManagedConfigs(mpvConfigDir string, lf Lockfile, extraGlobalOpts map[string]string) (mpvConfBytes, managedBytes, inputConfBytes []byte, err error) {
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

	var patches []mpvconf.PluginPatch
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
		if len(lp.MpvConfPatches) > 0 || len(lp.ShaderFiles) > 0 {
			patches = append(patches, mpvconf.PluginPatch{
				PluginID:    lp.ID,
				Options:     lp.MpvConfPatches,
				ShaderFiles: lp.ShaderFiles,
			})
		}
		bindings = append(bindings, lp.InputBindings...)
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
	OnProgress             func(step, detail string)
}

func downloadArtifact(ctx context.Context, source TapConfig, art ArtifactSpec, dstFile string) error {
	var urls []string
	if art.MirrorPath != "" {
		mp := strings.TrimLeft(art.MirrorPath, "/")
		for _, m := range source.Mirrors {
			if base := strings.TrimRight(strings.TrimSpace(m), "/"); base != "" {
				urls = append(urls, base+"/"+mp)
			}
		}
		if base := strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"); base != "" {
			urls = append(urls, base+"/"+mp)
		}
	}
	if strings.TrimSpace(art.URL) != "" {
		urls = append(urls, strings.TrimSpace(art.URL))
	}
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

// ApplyChangePlan transactionally executes installs, upgrades, slot-disables, and removals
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
	snap, err := mpvconf.CreateSnapshot(opts.MpvConfigDir, "", "store-apply", []string{
		"mpv.conf", mpvconf.ManagedRelPath, "input.conf", LockfileRelPath,
	})
	if err != nil {
		return lf, err
	}

	// Track newly created, moved, and trashed files so any failure rolls back 100% atomically!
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
			_ = os.WriteFile(b.dst, b.data, b.mode)
		}
		for i := len(movedFiles) - 1; i >= 0; i-- {
			m := movedFiles[i]
			_ = os.MkdirAll(filepath.Dir(m.from), 0o755)
			_ = os.Rename(m.to, m.from)
		}
		_, _ = mpvconf.RollbackSnapshot(opts.MpvConfigDir, snap.ID)
	}

	// Build global path -> owner map for Single-Owner Invariant
	ownerOf := make(map[string]string)
	for id, lp := range lf.Packages {
		for _, f := range lp.Files {
			ownerOf[f.Path] = id
		}
	}

	stagingRoot, err := os.MkdirTemp("", "mpvhub-stage-*")
	if err != nil {
		return lf, err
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
			// Cross-device fallback: copy into trash then remove original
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

	// 1. Execute disable actions (explicit or slot conflicts)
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
			if f.Kind != "script" {
				continue
			}
			src := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(f.Path))
			dst := filepath.Join(disAbs, filepath.FromSlash(f.Path))
			if _, serr := os.Stat(src); serr != nil {
				continue
			}
			if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
				rollbackAll()
				return lf, merr
			}
			if rerr := os.Rename(src, dst); rerr != nil {
				rollbackAll()
				return lf, rerr
			}
			movedFiles = append(movedFiles, movedRecord{from: src, to: dst})
		}
		lp.Status = "disabled"
		lp.DisabledDir = disRel
		lf.Packages[act.PackageID] = lp
	}

	// 1b. Execute enable actions (restoring previously disabled scripts cleanly inside the same transaction)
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
				if f.Kind != "script" {
					continue
				}
				src := filepath.Join(disAbs, filepath.FromSlash(f.Path))
				dst := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(f.Path))
				if _, serr := os.Stat(src); serr != nil {
					continue
				}
				if merr := os.MkdirAll(filepath.Dir(dst), 0o755); merr != nil {
					rollbackAll()
					return lf, merr
				}
				if rerr := os.Rename(src, dst); rerr != nil {
					rollbackAll()
					return lf, rerr
				}
				movedFiles = append(movedFiles, movedRecord{from: src, to: dst})
			}
		}
		lp.Status = "enabled"
		lp.DisabledDir = ""
		lf.Packages[act.PackageID] = lp
		if pkg, hasManifest := byID[act.PackageID]; hasManifest {
			for _, depID := range pkg.Requires {
				if dep, ok := lf.Packages[depID]; ok && !containsStr(dep.RequiredBy, pkg.ID) {
					dep.RequiredBy = append(dep.RequiredBy, pkg.ID)
					sort.Strings(dep.RequiredBy)
					lf.Packages[depID] = dep
				}
			}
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
			return lf, fmt.Errorf("missing manifest for %s", act.PackageID)
		}
		if err := ValidatePackageManifest(pkg); err != nil {
			rollbackAll()
			return lf, err
		}
		art, err := SelectArtifact(pkg, runtime.GOOS, runtime.GOARCH)
		if err != nil {
			rollbackAll()
			return lf, err
		}
		normFmt, err := NormalizeArchiveFormat(art.Format)
		if err != nil {
			rollbackAll()
			return lf, err
		}
		progress("download", pkg.ID+"@"+pkg.Version)
		archExt := ".tar.gz"
		if normFmt == "zip" {
			archExt = ".zip"
		}
		archPath := filepath.Join(stagingRoot, fmt.Sprintf("pkg-%04d%s", actIdx, archExt))
		cleanStage := filepath.Clean(stagingRoot) + string(filepath.Separator)
		if !strings.HasPrefix(filepath.Clean(archPath), cleanStage) {
			rollbackAll()
			return lf, fmt.Errorf("security block: staging archive path escaped stagingRoot")
		}
		if err := downloadArtifact(ctx, source, *art, archPath); err != nil {
			rollbackAll()
			return lf, fmt.Errorf("download %s: %w", pkg.ID, err)
		}

		extractDir := filepath.Join(stagingRoot, fmt.Sprintf("u-%04d", actIdx))
		progress("verify", pkg.ID)
		extracted, err := VerifyAndExtract(archPath, art.SHA256, normFmt, extractDir, art.Executables)
		if err != nil {
			rollbackAll()
			return lf, fmt.Errorf("verify/extract %s: %w", pkg.ID, err)
		}
		for _, ef := range extracted {
			if !isAllowedPackageInstallPath(ef.RelPath) {
				rollbackAll()
				return lf, fmt.Errorf("security block: %s archive entry %q is outside allowed package directories (scripts/, script-opts/, script-modules/, shaders/, fonts/)", pkg.ID, ef.RelPath)
			}
		}

		// Local static risk re-scan: EVERY compiled native binary must be explicitly whitelisted in art.Executables!
		scanRep, err := ScanDirectory(extractDir)
		if err != nil {
			rollbackAll()
			return lf, err
		}
		execAllow := make(map[string]bool, len(art.Executables))
		for _, ex := range art.Executables {
			execAllow[filepath.ToSlash(filepath.Clean(strings.TrimSpace(ex)))] = true
		}
		for _, finding := range scanRep.Findings {
			if finding.Rule == "compiled-binary" {
				norm := filepath.ToSlash(filepath.Clean(finding.File))
				if !execAllow[norm] {
					rollbackAll()
					return lf, fmt.Errorf("security block: %s contains undeclared native binary %q", pkg.ID, norm)
				}
			}
		}

		// Verify every declared ShaderFiles entry belongs to files actually extracted from THIS package!
		if len(pkg.ShaderFiles) > 0 {
			extractedSet := make(map[string]bool, len(extracted))
			for _, ef := range extracted {
				extractedSet[ef.RelPath] = true
			}
			for _, sh := range pkg.ShaderFiles {
				rel := strings.TrimPrefix(strings.TrimSpace(sh), "~~/")
				if !extractedSet[rel] {
					rollbackAll()
					return lf, fmt.Errorf("security block: %s declares shaderFile %q not present in package archive", pkg.ID, sh)
				}
			}
		}

		prevPkg, hadPrev := lf.Packages[pkg.ID]
		prevFiles := make(map[string]OwnedFile)
		if hadPrev {
			for _, pf := range prevPkg.Files {
				prevFiles[pf.Path] = pf
			}
		}

		var newOwned []OwnedFile
		progress("install", pkg.ID)
		for _, ef := range extracted {
			rel := ef.RelPath
			kind := classifyFileKind(rel)
			// Enforce Single-Owner Invariant
			if prevOwner, owned := ownerOf[rel]; owned && prevOwner != pkg.ID {
				rollbackAll()
				return lf, fmt.Errorf("single-owner conflict: %s is already owned by %s", rel, prevOwner)
			}

			dstAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(rel))
			srcAbs := filepath.Join(extractDir, filepath.FromSlash(rel))

			if st, serr := os.Stat(dstAbs); serr == nil && !st.IsDir() {
				// File exists on disk!
				if !hadPrev {
					// Unmanaged disk file -> refuse overwrite cleanly (zero legacy adoption!)
					rollbackAll()
					return lf, fmt.Errorf("unmanaged file conflict at %s (refusing overwrite)", rel)
				}
				oldOwned, wasMine := prevFiles[rel]
				if !wasMine {
					rollbackAll()
					return lf, fmt.Errorf("unmanaged file conflict at %s (refusing overwrite)", rel)
				}
				// Verify disk sha256 to protect user-modified files!
				diskHash, _ := HashFileSHA256(dstAbs)
				if diskHash != "" && !strings.EqualFold(diskHash, oldOwned.SHA256) {
					if kind == "script-opts" {
						// Always preserve user-customized script-opts on upgrade
						newOwned = append(newOwned, OwnedFile{Path: rel, SHA256: oldOwned.SHA256, Kind: kind, Executable: ef.Executable})
						continue
					}
					if !opts.ForceOverwriteModified {
						rollbackAll()
						return lf, fmt.Errorf("user-modified file at %s differs from recorded sha256; refusing silent overwrite", rel)
					}
				}
				oldRaw, _ := os.ReadFile(dstAbs)
				backedUpOverwrites = append(backedUpOverwrites, struct {
					dst  string
					data []byte
					mode os.FileMode
				}{dst: dstAbs, data: oldRaw, mode: st.Mode()})
			} else {
				createdFiles = append(createdFiles, dstAbs)
			}

			data, rerr := os.ReadFile(srcAbs)
			if rerr != nil {
				rollbackAll()
				return lf, rerr
			}
			if merr := os.MkdirAll(filepath.Dir(dstAbs), 0o755); merr != nil {
				rollbackAll()
				return lf, merr
			}
			mode := os.FileMode(0o644)
			if ef.Executable && runtime.GOOS != "windows" {
				mode = 0o755
			}
			if werr := os.WriteFile(dstAbs, data, mode); werr != nil {
				rollbackAll()
				return lf, werr
			}
			if ef.Executable && runtime.GOOS != "windows" {
				_ = os.Chmod(dstAbs, 0o755)
			}
			ownerOf[rel] = pkg.ID
			newOwned = append(newOwned, OwnedFile{
				Path:       rel,
				SHA256:     ef.SHA256,
				Kind:       kind,
				Executable: ef.Executable,
			})
		}

		// Clean up obsolete files from older version of this package (reversible via stagingRoot/trash!)
		if hadPrev {
			newSet := make(map[string]bool, len(newOwned))
			for _, nf := range newOwned {
				newSet[nf.Path] = true
			}
			for _, oldF := range prevPkg.Files {
				if newSet[oldF.Path] || oldF.Kind == "script-opts" {
					continue
				}
				oldAbs := filepath.Join(opts.MpvConfigDir, filepath.FromSlash(oldF.Path))
				if err := moveToTrash(oldAbs); err != nil {
					rollbackAll()
					return lf, err
				}
				delete(ownerOf, oldF.Path)
			}
		}

		lp := LockedPackage{
			ID:             pkg.ID,
			Version:        pkg.Version,
			SourceID:       source.ID,
			Status:         "enabled",
			InstallReason:  act.Reason,
			RequiredBy:     prevPkg.RequiredBy,
			Provides:       pkg.Provides,
			Files:          newOwned,
			MpvConfPatches: pkg.MpvConfPatches,
			ShaderFiles:    pkg.ShaderFiles,
			InputBindings:  pkg.InputBindings,
			ScriptOptsName: pkg.ScriptOptsName,
			InstalledAt:    time.Now().UnixMilli(),
		}
		lf.Packages[pkg.ID] = lp

		// Rebuild RequiredBy references cleanly (removing stale deps from previous version first!)
		for id, other := range lf.Packages {
			if containsStr(other.RequiredBy, pkg.ID) {
				other.RequiredBy = removeStr(other.RequiredBy, pkg.ID)
				lf.Packages[id] = other
			}
		}
		for _, depID := range pkg.Requires {
			if dep, ok := lf.Packages[depID]; ok && !containsStr(dep.RequiredBy, pkg.ID) {
				dep.RequiredBy = append(dep.RequiredBy, pkg.ID)
				sort.Strings(dep.RequiredBy)
				lf.Packages[depID] = dep
			}
		}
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
			if lp.Status == "disabled" && f.Kind == "script" && lp.DisabledDir != "" {
				target = filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir), filepath.FromSlash(f.Path))
			}
			if f.Kind == "script-opts" {
				// Preserve user-modified script-opts on uninstall
				if diskHash, herr := HashFileSHA256(target); herr == nil && !strings.EqualFold(diskHash, f.SHA256) {
					continue
				}
			}
			if err := moveToTrash(target); err != nil {
				rollbackAll()
				return lf, err
			}
		}
		if lp.DisabledDir != "" {
			cleanupDirsAfterCommit = append(cleanupDirsAfterCommit, filepath.Join(opts.MpvConfigDir, filepath.FromSlash(lp.DisabledDir)))
		}
		delete(lf.Packages, act.PackageID)
		for id, other := range lf.Packages {
			other.RequiredBy = removeStr(other.RequiredBy, act.PackageID)
			lf.Packages[id] = other
		}
	}

	// 4. Declaratively regenerate managed.mpv.conf + mpv.conf anchor + input.conf
	progress("configure", "regenerating managed.mpv.conf & input.conf")
	prevMpvRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "mpv.conf"))
	prevManagedRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)))
	prevInputRaw, _, _ := mpvconf.ReadFileWithRevision(filepath.Join(opts.MpvConfigDir, "input.conf"))
	nextMpvConf, nextManaged, nextInput, err := RecomputeManagedConfigs(opts.MpvConfigDir, lf, plan.ManagedOptions)
	if err != nil {
		rollbackAll()
		return lf, err
	}

	// 5. Static shader existence check (since --vo=null does not compile GLSL)
	if missingShaders := ValidateShaderPaths(opts.MpvConfigDir, string(nextManaged)); len(missingShaders) > 0 {
		rollbackAll()
		return lf, fmt.Errorf("missing referenced shader files: %s", strings.Join(missingShaders, ", "))
	}

	// 6. Real mpv Dry-run verification BEFORE committing!
	if opts.MpvBin != "" {
		progress("dry-run", "validating with mpv")
		dr, derr := mpvenv.DryRunConfigDiff(ctx, opts.MpvBin, opts.MpvConfigDir, string(prevMpvRaw), string(prevManagedRaw), string(nextMpvConf), string(nextManaged))
		if derr != nil {
			rollbackAll()
			return lf, derr
		}
		if !dr.OK {
			rollbackAll()
			return lf, fmt.Errorf("mpv dry-run failed after package operation: %+v", dr.Issues)
		}
	}

	// 7. Atomically commit managed configs + lockfile.json
	if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, filepath.FromSlash(mpvconf.ManagedRelPath)), nextManaged); err != nil {
		rollbackAll()
		return lf, err
	}
	if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, "mpv.conf"), nextMpvConf); err != nil {
		rollbackAll()
		return lf, err
	}
	if string(nextInput) != string(prevInputRaw) {
		if _, err := mpvconf.AtomicWriteFile(filepath.Join(opts.MpvConfigDir, "input.conf"), nextInput); err != nil {
			rollbackAll()
			return lf, err
		}
	}
	if err := SaveLockfile(opts.MpvConfigDir, lf); err != nil {
		rollbackAll()
		return lf, err
	}

	// Post-commit cleanup of now-empty disabled dirs & parent dirs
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

// SetPackageEnabled delegates directly to PlanToggle + ApplyChangePlan (single transactional engine).
func SetPackageEnabled(ctx context.Context, mpvConfigDir, mpvBin, pkgID string, enable bool) (Lockfile, error) {
	lf := LoadLockfile(mpvConfigDir)
	plan, err := PlanToggle(lf, pkgID, enable)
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
	out := list[:0]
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
