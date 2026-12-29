package registry

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

// ScriptOptsDefaultChange describes one key evaluated from recipe.scriptOptsDefaults.
type ScriptOptsDefaultChange struct {
	PackageID      string `json:"packageId"`
	ScriptOptsName string `json:"scriptOptsName"`
	File           string `json:"file"`
	Key            string `json:"key"`
	Value          string `json:"value"`
	Status         string `json:"status"` // "apply" | "preserved-user" | "already-set"
	ExistingValue  string `json:"existingValue,omitempty"`
}

// ScriptOptsDiff captures the unified diff and per-key decisions for one plugin's script-opts file.
type ScriptOptsDiff struct {
	PackageID      string                    `json:"packageId"`
	ScriptOptsName string                    `json:"scriptOptsName"`
	File           string                    `json:"file"`
	Diff           string                    `json:"diff"`
	Changes        []ScriptOptsDefaultChange `json:"changes"`
	PreservedCount int                       `json:"preservedCount,omitempty"`
}

type evaluatedScriptOptFile struct {
	pkgID      string
	optName    string
	relPath    string
	absPath    string
	hasSecrets bool
	curRaw     []byte
	nextRaw    []byte
	applyMap   map[string]string
	changes    []ScriptOptsDefaultChange
	preserved  int
}

func resolveScriptOptsName(pkgPtr *PackageManifest, lockedPtr *LockedPackage) string {
	if pkgPtr != nil && strings.TrimSpace(pkgPtr.ScriptOptsName) != "" {
		return strings.TrimSpace(pkgPtr.ScriptOptsName)
	}
	if lockedPtr != nil && strings.TrimSpace(lockedPtr.ScriptOptsName) != "" {
		return strings.TrimSpace(lockedPtr.ScriptOptsName)
	}
	return ""
}

func loadTemplateScriptOptsDefaults(mpvConfigDir, pid, optName string, lockedPtr *LockedPackage) map[string]string {
	tmplDefaults := make(map[string]string)
	tmplDir := safeTemplateSubdir(pid)
	if lockedPtr != nil && lockedPtr.TemplateDir != "" {
		tmplDir = lockedPtr.TemplateDir
	}
	tmplPath := filepath.Join(mpvConfigDir, filepath.FromSlash(tmplDir), "script-opts", optName+".conf")
	tmplRaw, err := os.ReadFile(tmplPath) //nolint:gosec // G304: reads packaged default template under validated safeTemplateSubdir and optName
	if err != nil || len(tmplRaw) == 0 {
		return tmplDefaults
	}
	parsed, _ := mpvconf.ParseScriptOpts(tmplRaw)
	for tk, tv := range parsed {
		tmplDefaults[tk] = strings.TrimSpace(tv)
	}
	return tmplDefaults
}

func evaluateSingleScriptOptDefault(pid, optName, relPath, k, desired string, diskKV, tmplDefaults, schemaDefaults map[string]string, secretKeys, schemaExists map[string]bool) (ScriptOptsDefaultChange, bool, error) {
	if !reValidOptKey.MatchString(k) || hasControlChar(k) || hasControlChar(desired) {
		return ScriptOptsDefaultChange{}, false, fmt.Errorf("recipe scriptOptsDefaults: invalid key/value %s.%s", pid, k)
	}
	if secretKeys[k] || IsSensitiveScriptOptKeyName(k) {
		return ScriptOptsDefaultChange{}, false, fmt.Errorf("security block: recipe scriptOptsDefaults refuses secret key %s.%s", pid, k)
	}
	if len(schemaExists) > 0 && !schemaExists[k] {
		return ScriptOptsDefaultChange{}, false, fmt.Errorf("recipe scriptOptsDefaults: unknown option %q for %s", k, pid)
	}

	diskVal, existsOnDisk := diskKV[k]
	diskTrim := strings.TrimSpace(diskVal)
	pkgDefault, hasTmplDef := tmplDefaults[k]
	if !hasTmplDef {
		pkgDefault = schemaDefaults[k]
	}

	change := ScriptOptsDefaultChange{
		PackageID:      pid,
		ScriptOptsName: optName,
		File:           relPath,
		Key:            k,
		Value:          desired,
		ExistingValue:  diskTrim,
	}
	if existsOnDisk && diskTrim == desired {
		change.Status = "already-set"
		return change, false, nil
	}
	if !existsOnDisk || diskTrim == "" || diskTrim == pkgDefault {
		change.Status = "apply"
		return change, true, nil
	}
	change.Status = "preserved-user"
	return change, false, nil
}

func evaluatePackageScriptOptsDefaults(mpvConfigDir, pid string, kv map[string]string, pkgPtr *PackageManifest, lockedPtr *LockedPackage) (evaluatedScriptOptFile, error) {
	optName := resolveScriptOptsName(pkgPtr, lockedPtr)
	if optName == "" || !reSafeScriptOptName.MatchString(optName) || strings.Contains(optName, "..") {
		return evaluatedScriptOptFile{}, fmt.Errorf("recipe scriptOptsDefaults: package %s has missing or invalid scriptOptsName %q", pid, optName)
	}

	secretKeys := SecretOptionKeys(pkgPtr, lockedPtr)
	schemaDefaults := make(map[string]string)
	schemaExists := make(map[string]bool)
	for _, f := range EffectiveOptionsSchema(pkgPtr, lockedPtr) {
		schemaExists[f.Key] = true
		schemaDefaults[f.Key] = strings.TrimSpace(f.Default)
	}

	tmplDefaults := loadTemplateScriptOptsDefaults(mpvConfigDir, pid, optName, lockedPtr)
	relPath := "script-opts/" + optName + ".conf"
	absPath := filepath.Join(mpvConfigDir, filepath.FromSlash(relPath))
	curRaw, _, _ := mpvconf.ReadFileWithRevision(absPath)
	diskKV := make(map[string]string)
	if len(curRaw) > 0 {
		diskKV, _ = mpvconf.ParseScriptOpts(curRaw)
	}

	optKeys := make([]string, 0, len(kv))
	for k := range kv {
		optKeys = append(optKeys, k)
	}
	sort.Strings(optKeys)

	applyMap := make(map[string]string)
	changes := make([]ScriptOptsDefaultChange, 0, len(optKeys))
	preserved := 0
	for _, k := range optKeys {
		desired := strings.TrimSpace(kv[k])
		ch, shouldApply, err := evaluateSingleScriptOptDefault(pid, optName, relPath, k, desired, diskKV, tmplDefaults, schemaDefaults, secretKeys, schemaExists)
		if err != nil {
			return evaluatedScriptOptFile{}, err
		}
		if shouldApply {
			applyMap[k] = desired
		} else if ch.Status == "preserved-user" {
			preserved++
		}
		changes = append(changes, ch)
	}

	nextRaw := curRaw
	if len(applyMap) > 0 {
		nextRaw = mpvconf.UpdateScriptOpts(curRaw, applyMap)
	}
	return evaluatedScriptOptFile{
		pkgID:      pid,
		optName:    optName,
		relPath:    relPath,
		absPath:    absPath,
		hasSecrets: len(secretKeys) > 0,
		curRaw:     curRaw,
		nextRaw:    nextRaw,
		applyMap:   applyMap,
		changes:    changes,
		preserved:  preserved,
	}, nil
}

func evaluateScriptOptsDefaults(mpvConfigDir string, lf Lockfile, byID map[string]PackageManifest, defaults map[string]map[string]string) ([]evaluatedScriptOptFile, error) {
	if len(defaults) == 0 || strings.TrimSpace(mpvConfigDir) == "" {
		return nil, nil
	}
	pkgIDs := make([]string, 0, len(defaults))
	for pid := range defaults {
		pkgIDs = append(pkgIDs, pid)
	}
	sort.Strings(pkgIDs)

	var results []evaluatedScriptOptFile
	for _, pid := range pkgIDs {
		kv := defaults[pid]
		if len(kv) == 0 {
			continue
		}
		var pkgPtr *PackageManifest
		if p, ok := byID[pid]; ok {
			pCopy := p
			pkgPtr = &pCopy
		}
		var lockedPtr *LockedPackage
		if lp, ok := lf.Packages[pid]; ok {
			lpCopy := lp
			lockedPtr = &lpCopy
		}
		ev, err := evaluatePackageScriptOptsDefaults(mpvConfigDir, pid, kv, pkgPtr, lockedPtr)
		if err != nil {
			return nil, err
		}
		results = append(results, ev)
	}
	return results, nil
}

// ComputeScriptOptsDefaultsDiffs previews the exact unified diffs and user-preservation decisions
// for plan.ScriptOptsDefaults before confirmation in Studio.
func ComputeScriptOptsDefaultsDiffs(mpvConfigDir string, lf Lockfile, idx RegistryIndex, plan ChangePlan) ([]ScriptOptsDiff, []string, error) {
	byID := make(map[string]PackageManifest, len(idx.Packages))
	for _, p := range idx.Packages {
		byID[p.ID] = p
	}
	evals, err := evaluateScriptOptsDefaults(mpvConfigDir, lf, byID, plan.ScriptOptsDefaults)
	if err != nil {
		return nil, nil, err
	}
	var diffs []ScriptOptsDiff
	var warnings []string
	for _, ev := range evals {
		diffText := ""
		if len(ev.applyMap) > 0 {
			diffText = mpvconf.ComputeUnifiedDiff(string(ev.curRaw), string(ev.nextRaw), ev.relPath)
		}
		diffs = append(diffs, ScriptOptsDiff{
			PackageID:      ev.pkgID,
			ScriptOptsName: ev.optName,
			File:           ev.relPath,
			Diff:           diffText,
			Changes:        ev.changes,
			PreservedCount: ev.preserved,
		})
		for _, ch := range ev.changes {
			if ch.Status == "preserved-user" {
				warnings = append(warnings, fmt.Sprintf("已保留你的自定义设置：%s (%s=%s，未覆写为配方默认值 %s)", ev.pkgID, ch.Key, ch.ExistingValue, ch.Value))
			}
		}
	}
	return diffs, warnings, nil
}
