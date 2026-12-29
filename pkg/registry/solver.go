package registry

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
)

// ChangeAction describes one atomic package mutation inside a ChangePlan.
type ChangeAction struct {
	Kind             string   `json:"kind"` // install | upgrade | enable | disable | remove
	PackageID        string   `json:"packageId"`
	Version          string   `json:"version,omitempty"`
	OldVersion       string   `json:"oldVersion,omitempty"`
	Reason           string   `json:"reason"` // explicit | dependency | recipe | slot-conflict
	Slot             string   `json:"slot,omitempty"`
	Capabilities     []string `json:"capabilities,omitempty"`
	GatekeeperNotice string   `json:"gatekeeperNotice,omitempty"`
}

// ChangePlan is produced by the dependency, conflict & virtual-slot solver for single-click user confirmation.
type ChangePlan struct {
	Actions             []ChangeAction               `json:"actions"`
	RecipeID            string                       `json:"recipeId,omitempty"`
	ManagedOptions      map[string]string            `json:"managedOptions,omitempty"`
	ShaderPresets       map[string]string            `json:"shaderPresets,omitempty"`
	ScriptOptsDefaults  map[string]map[string]string `json:"scriptOptsDefaults,omitempty"`
	Recommendations     []string                     `json:"recommendations,omitempty"`
	Warnings            []string                     `json:"warnings,omitempty"`
	Capabilities        []string                     `json:"capabilities,omitempty"`
	HasNativeBinary     bool                         `json:"hasNativeBinary"`
	UnverifiedLocalScan bool                         `json:"unverifiedLocalScan,omitempty"`
}

// PlanContext carries optional runtime/environment context for SemVer, Tap isolation, and keybinding conflict checks.
type PlanContext struct {
	SourceID      string
	MpvVersion    string
	MpvhubVersion string
	UserInputKeys map[string]string // hand-written user input.conf bindings outside managed anchor
	Keybindings   KeybindingsStore  // optional user hotkey overrides from ~~/.mpvhub/keybindings.json
}

// SelectArtifact chooses the best matching artifact for (goos, goarch).
func SelectArtifact(pkg PackageManifest, goos, goarch string) (*ArtifactSpec, error) {
	if len(pkg.Artifacts) == 0 {
		return nil, fmt.Errorf("package %s has no downloadable artifacts", pkg.ID)
	}
	bestScore := -1
	var best *ArtifactSpec
	for i := range pkg.Artifacts {
		a := &pkg.Artifacts[i]
		osMatch := a.OS == goos || a.OS == "any" || a.OS == ""
		archMatch := a.Arch == goarch || a.Arch == "any" || a.Arch == ""
		if !osMatch || !archMatch {
			continue
		}
		score := 0
		if a.OS == goos {
			score += 2
		}
		if a.Arch == goarch {
			score += 1
		}
		if score > bestScore {
			bestScore = score
			best = a
		}
	}
	if best == nil {
		return nil, fmt.Errorf("package %s has no compatible artifact for %s/%s", pkg.ID, goos, goarch)
	}
	return best, nil
}

// PlanInstall resolves transitive dependencies (SemVer ranges + slot:*), pairwise conflicts,
// cross-Tap SourceID protection, virtual slot exclusivity, OS overrides, and multi-plugin warnings.
func PlanInstall(index RegistryIndex, lock Lockfile, pkgIDs []string, recipe *RecipeSpec, goos, goarch string, pctx ...PlanContext) (ChangePlan, error) {
	var pc PlanContext
	if len(pctx) > 0 {
		pc = pctx[0]
	}

	byID := make(map[string]PackageManifest, len(index.Packages))
	providersBySlot := make(map[string][]string)
	for _, p := range index.Packages {
		byID[p.ID] = p
		for _, slot := range p.Provides {
			providersBySlot[slot] = append(providersBySlot[slot], p.ID)
		}
	}
	for slot := range providersBySlot {
		sort.Strings(providersBySlot[slot])
	}

	plan := ChangePlan{}
	rootReason := "explicit"
	targetIDs := append([]string(nil), pkgIDs...)
	if recipe != nil {
		if err := ValidateRecipe(*recipe); err != nil {
			return plan, err
		}
		if err := ValidateRecipeAgainstPackages(*recipe, byID); err != nil {
			return plan, err
		}
		plan.RecipeID = recipe.ID
		rootReason = "recipe"
		targetIDs = append(targetIDs, recipe.Packages...)
		plan.ManagedOptions = make(map[string]string)
		for k, v := range recipe.Options {
			plan.ManagedOptions[k] = v
		}
		if osMap, ok := recipe.OSOptions[goos]; ok {
			for k, v := range osMap {
				plan.ManagedOptions[k] = v
			}
		}
		if len(recipe.ShaderPresets) > 0 {
			plan.ShaderPresets = make(map[string]string, len(recipe.ShaderPresets))
			for pid, pr := range recipe.ShaderPresets {
				plan.ShaderPresets[pid] = pr
			}
		}
		if len(recipe.ScriptOptsDefaults) > 0 {
			plan.ScriptOptsDefaults = make(map[string]map[string]string, len(recipe.ScriptOptsDefaults))
			for pid, kv := range recipe.ScriptOptsDefaults {
				cp := make(map[string]string, len(kv))
				for ok, ov := range kv {
					cp[ok] = ov
				}
				plan.ScriptOptsDefaults[pid] = cp
			}
		}
	}
	if len(targetIDs) == 0 && len(plan.ManagedOptions) == 0 {
		return plan, errors.New("no packages or recipe specified")
	}

	// Precompute slots already explicitly requested in targetIDs so slot:* dependencies prefer them.
	targetSlotProvider := make(map[string]string)
	for _, tid := range targetIDs {
		if c, err := ParseDepConstraint(tid, false); err == nil {
			if p, ok := byID[c.PackageID]; ok {
				for _, s := range p.Provides {
					targetSlotProvider[s] = p.ID
				}
			}
		}
	}
	enabledSlotProvider := make(map[string]string)
	var lockKeysSorted []string
	for id := range lock.Packages {
		lockKeysSorted = append(lockKeysSorted, id)
	}
	sort.Strings(lockKeysSorted)
	for _, id := range lockKeysSorted {
		lp := lock.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		for _, s := range lp.Provides {
			enabledSlotProvider[s] = id
		}
	}

	// DFS dependency resolution with cycle guard, full SemVer range checks, and slot:* resolution
	order := make([]string, 0, len(targetIDs))
	reasonByID := make(map[string]string)
	visiting := make(map[string]bool)
	visited := make(map[string]bool)

	var visit func(depSpec, reason string) error
	visit = func(depSpec, reason string) error {
		depSpec = strings.TrimSpace(depSpec)
		if depSpec == "" {
			return nil
		}
		dc, err := ParseDepConstraint(depSpec, true)
		if err != nil {
			return err
		}
		if dc.IsSlot {
			// 1. Satisfied by a package already in the requested batch
			if pid, ok := targetSlotProvider[dc.Slot]; ok {
				return visit(pid, "dependency")
			}
			// 2. Already satisfied by an enabled installed package
			if _, ok := enabledSlotProvider[dc.Slot]; ok {
				return nil
			}
			// 3. Auto-select only when unambiguous (exactly 1 provider in index)
			cands := providersBySlot[dc.Slot]
			if len(cands) == 1 {
				return visit(cands[0], "dependency")
			}
			if len(cands) > 1 {
				return fmt.Errorf("virtual slot %s is required but has multiple providers (%s); install one explicitly first", dc.Slot, strings.Join(cands, ", "))
			}
			return fmt.Errorf("virtual slot %s is required but no provider was found in registry index", dc.Slot)
		}

		id := dc.PackageID
		pkg, ok := byID[id]
		if !ok {
			return fmt.Errorf("package %q not found in registry index", id)
		}
		if len(dc.Comparators) > 0 {
			matched, cerr := dc.MatchesVersion(pkg.Version)
			if cerr != nil {
				return fmt.Errorf("package %s version check failed: %w", id, cerr)
			}
			if !matched {
				return fmt.Errorf("package %s version %s does not satisfy required %s", id, pkg.Version, dc.RangeString())
			}
		}
		if visiting[id] {
			return fmt.Errorf("dependency cycle detected involving %s", id)
		}
		if visited[id] {
			if reasonByID[id] == "dependency" && reason != "dependency" {
				reasonByID[id] = reason
			}
			return nil
		}
		if err := ValidatePackageManifest(pkg); err != nil {
			return err
		}
		// Optional mpv / mpvhub version floor checks
		if pkg.MinMpvVersion != "" && pc.MpvVersion != "" {
			if loose, ok := ExtractLooseSemVer(pc.MpvVersion); ok {
				if cmp, cerr := CompareSemVer(loose, pkg.MinMpvVersion); cerr == nil && cmp < 0 {
					return fmt.Errorf("package %s requires mpv >=%s (found %s)", id, pkg.MinMpvVersion, pc.MpvVersion)
				}
			}
		}
		if pkg.MinMpvhubVersion != "" && pc.MpvhubVersion != "" {
			if loose, ok := ExtractLooseSemVer(pc.MpvhubVersion); ok {
				if cmp, cerr := CompareSemVer(loose, pkg.MinMpvhubVersion); cerr == nil && cmp < 0 {
					return fmt.Errorf("package %s requires mpvhub >=%s (found %s)", id, pkg.MinMpvhubVersion, pc.MpvhubVersion)
				}
			}
		}

		visiting[id] = true
		for _, dep := range pkg.Requires {
			if err := visit(dep, "dependency"); err != nil {
				return err
			}
		}
		visiting[id] = false
		visited[id] = true
		reasonByID[id] = reason
		order = append(order, id)
		return nil
	}
	for _, id := range targetIDs {
		if err := visit(id, rootReason); err != nil {
			return plan, err
		}
	}

	// Collect soft recommendations not already installed or included in the batch
	recSet := make(map[string]bool)
	for _, id := range order {
		pkg := byID[id]
		for _, r := range pkg.Recommends {
			if visited[r] {
				continue
			}
			if lp, ok := lock.Packages[r]; ok && lp.Status == "enabled" {
				continue
			}
			recSet[r] = true
		}
	}
	for r := range recSet {
		plan.Recommendations = append(plan.Recommendations, r)
	}
	sort.Strings(plan.Recommendations)

	// Check virtual slot conflicts WITHIN the requested batch
	requestedSlots := make(map[string]string)
	for _, id := range order {
		pkg := byID[id]
		for _, slot := range pkg.Provides {
			if !strings.HasPrefix(slot, "slot:") {
				continue
			}
			if prev, exists := requestedSlots[slot]; exists && prev != id {
				return plan, fmt.Errorf("conflicting packages %s and %s both provide %s", prev, id, slot)
			}
			requestedSlots[slot] = id
		}
	}

	// Disable currently enabled packages occupying a slot claimed by incoming packages (deterministic order)
	disabledSet := make(map[string]bool)
	var slotKeys []string
	for s := range requestedSlots {
		slotKeys = append(slotKeys, s)
	}
	sort.Strings(slotKeys)
	for _, slot := range slotKeys {
		incomingID := requestedSlots[slot]
		for _, lockedID := range lockKeysSorted {
			lp := lock.Packages[lockedID]
			if lockedID == incomingID || lp.Status != "enabled" || disabledSet[lockedID] {
				continue
			}
			for _, pslot := range lp.Provides {
				if pslot == slot {
					disabledSet[lockedID] = true
					plan.Actions = append(plan.Actions, ChangeAction{
						Kind:      "disable",
						PackageID: lockedID,
						Version:   lp.Version,
						Reason:    "slot-conflict",
						Slot:      slot,
					})
					plan.Warnings = append(plan.Warnings, fmt.Sprintf("槽位 %s 互斥：安装 %s 将安全停用现有 %s（保留其 script-opts 配置）", slot, incomingID, lockedID))
					break
				}
			}
		}
	}
	if err := checkDisabledDependents(lock, disabledSet, requestedSlots); err != nil {
		return plan, err
	}

	// Enforce explicit pairwise conflicts AND existing dependent Requires (SemVer + slot:*)
	// across the complete post-plan enabled set so upgrading a dependency never breaks dependents.
	postVersions := make(map[string]string)
	postConflicts := make(map[string][]string)
	postRequires := make(map[string][]string)
	postProvides := make(map[string][]string)
	for _, id := range lockKeysSorted {
		lp := lock.Packages[id]
		if lp.Status == "enabled" && !disabledSet[id] {
			postVersions[id] = lp.Version
			postConflicts[id] = lp.Conflicts
			postRequires[id] = lp.Requires
			postProvides[id] = lp.Provides
		}
	}
	for _, id := range order {
		pkg := byID[id]
		postVersions[id] = pkg.Version
		postConflicts[id] = pkg.Conflicts
		postRequires[id] = pkg.Requires
		postProvides[id] = pkg.Provides
	}
	var postIDs []string
	postSlots := make(map[string]bool)
	for id := range postVersions {
		postIDs = append(postIDs, id)
		for _, sl := range postProvides[id] {
			postSlots[sl] = true
		}
	}
	sort.Strings(postIDs)
	for _, id := range postIDs {
		for _, rawConf := range postConflicts[id] {
			dc, cerr := ParseDepConstraint(rawConf, false)
			if cerr != nil {
				continue
			}
			if otherVer, exists := postVersions[dc.PackageID]; exists && dc.PackageID != id {
				if matched, merr := dc.MatchesVersion(otherVer); merr == nil && matched {
					return plan, fmt.Errorf("package conflict: %s conflicts with %s (%s)", id, dc.PackageID, otherVer)
				}
			}
		}
		for _, rawReq := range postRequires[id] {
			dc, rerr := ParseDepConstraint(rawReq, true)
			if rerr != nil {
				continue
			}
			if dc.IsSlot {
				if !postSlots[dc.Slot] {
					return plan, fmt.Errorf("dependency broken: %s requires %s which has no enabled provider after this change", id, dc.Slot)
				}
				continue
			}
			depVer, exists := postVersions[dc.PackageID]
			if !exists {
				return plan, fmt.Errorf("dependency broken: %s requires %s which would not be enabled after this change", id, dc.Raw)
			}
			if len(dc.Comparators) > 0 {
				matched, merr := dc.MatchesVersion(depVer)
				if merr != nil {
					return plan, fmt.Errorf("dependency version check failed for %s -> %s: %w", id, dc.Raw, merr)
				}
				if !matched {
					return plan, fmt.Errorf("dependency conflict: %s requires %s, incompatible with %s@%s", id, dc.Raw, dc.PackageID, depVer)
				}
			}
		}
	}

	capSet := make(map[string]bool)
	for _, id := range order {
		pkg := byID[id]
		art, err := SelectArtifact(pkg, goos, goarch)
		if err != nil {
			return plan, err
		}

		kind := "install"
		oldVer := ""
		if existing, ok := lock.Packages[id]; ok {
			if pc.SourceID != "" && existing.SourceID != "" && existing.SourceID != pc.SourceID {
				return plan, fmt.Errorf("cross-tap hijack blocked: %s is already installed from source %q (refusing silent replace from %q)", id, existing.SourceID, pc.SourceID)
			}
			cmp, cerr := CompareSemVer(pkg.Version, existing.Version)
			if cerr != nil {
				return plan, fmt.Errorf("invalid semver comparison for %s (%s vs %s): %w", id, pkg.Version, existing.Version, cerr)
			}
			if cmp < 0 {
				return plan, fmt.Errorf("refusing implicit downgrade of %s from %s to %s", id, existing.Version, pkg.Version)
			}
			if cmp == 0 && existing.Status == "enabled" {
				continue
			}
			if cmp == 0 && existing.Status == "disabled" {
				kind = "enable"
			} else {
				kind = "upgrade"
				oldVer = existing.Version
			}
		}

		caps := append([]string(nil), pkg.Capabilities...)
		hasNative := len(art.Executables) > 0 || len(art.NativeLibs) > 0
		for _, c := range caps {
			capSet[c] = true
			if c == "native-binary" {
				hasNative = true
			}
		}
		if hasNative {
			plan.HasNativeBinary = true
			capSet["native-binary"] = true
			if !containsStr(caps, "native-binary") {
				caps = append(caps, "native-binary")
				sort.Strings(caps)
			}
		}

		gk := ""
		if goos == "darwin" && hasNative {
			gk = "macOS 提示：该包附带原生可执行文件/动态库，首次启动若遇 Gatekeeper 拦截，请在「系统设置 → 隐私与安全性」放行或执行 xattr -dr com.apple.quarantine。"
		}
		effSysDeps, _, _ := ResolveEffectiveOSManifest(pkg, goos)
		for _, sysDep := range effSysDeps {
			if !mpvenv.CheckSystemDep(sysDep) {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("插件 %s 声明外部命令依赖 %q，当前系统 PATH 未检测到（不阻断安装；请确认已安装或在插件配置中手动指定路径）", id, sysDep))
			}
		}

		plan.Actions = append(plan.Actions, ChangeAction{
			Kind:             kind,
			PackageID:        id,
			Version:          pkg.Version,
			OldVersion:       oldVer,
			Reason:           reasonByID[id],
			Capabilities:     caps,
			GatekeeperNotice: gk,
		})
	}

	// Simulate post-plan enabled packages to surface multi-plugin mpv.conf & input.conf conflict warnings
	simEnabled := simulateEnabledPackages(lock, byID, plan, goos)
	plan.Warnings = append(plan.Warnings, detectConfigAndBindingConflicts(simEnabled, pc.UserInputKeys, pc.Keybindings)...)

	for c := range capSet {
		plan.Capabilities = append(plan.Capabilities, c)
	}
	sort.Strings(plan.Capabilities)
	return plan, nil
}

// PlanUpgradeAll computes an atomic upgrade ChangePlan for all installed packages whose
// source Tap matches pc.SourceID (cross-Tap isolation) and that have a strictly newer SemVer
// version with a compatible artifact for (goos, goarch).
func PlanUpgradeAll(index RegistryIndex, lock Lockfile, goos, goarch string, pctx ...PlanContext) (ChangePlan, []string, error) {
	var pc PlanContext
	if len(pctx) > 0 {
		pc = pctx[0]
	}
	byID := make(map[string]PackageManifest, len(index.Packages))
	for _, p := range index.Packages {
		byID[p.ID] = p
	}
	var ids []string
	for id := range lock.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var upgradeIDs []string
	for _, id := range ids {
		lp := lock.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		if pc.SourceID != "" && lp.SourceID != "" && lp.SourceID != pc.SourceID {
			continue
		}
		pkg, ok := byID[id]
		if !ok {
			continue
		}
		cmp, cerr := CompareSemVer(pkg.Version, lp.Version)
		if cerr != nil || cmp <= 0 {
			continue
		}
		if _, aerr := SelectArtifact(pkg, goos, goarch); aerr != nil {
			continue
		}
		upgradeIDs = append(upgradeIDs, id)
	}
	if len(upgradeIDs) == 0 {
		return ChangePlan{}, nil, nil
	}
	plan, err := PlanInstall(index, lock, upgradeIDs, nil, goos, goarch, pc)
	return plan, upgradeIDs, err
}

// PlanRemove computes a safe removal ChangePlan honoring RequiredBy reference counts.
func PlanRemove(lock Lockfile, pkgID string) (ChangePlan, error) {
	lp, ok := lock.Packages[pkgID]
	if !ok {
		return ChangePlan{}, fmt.Errorf("package %q is not installed", pkgID)
	}
	var activeDependents []string
	for _, req := range lp.RequiredBy {
		if dep, exists := lock.Packages[req]; exists && dep.Status == "enabled" {
			activeDependents = append(activeDependents, req)
		}
	}
	if len(activeDependents) > 0 {
		sort.Strings(activeDependents)
		return ChangePlan{}, fmt.Errorf("cannot remove %s: still required by enabled package(s): %s", pkgID, strings.Join(activeDependents, ", "))
	}
	return ChangePlan{
		Actions: []ChangeAction{
			{
				Kind:      "remove",
				PackageID: pkgID,
				Version:   lp.Version,
				Reason:    "explicit",
			},
		},
	}, nil
}

// PlanToggle computes a transactional ChangePlan for enabling or disabling an installed package.
func PlanToggle(lock Lockfile, pkgID string, enable bool, pctx ...PlanContext) (ChangePlan, error) {
	var pc PlanContext
	if len(pctx) > 0 {
		pc = pctx[0]
	}
	lp, ok := lock.Packages[pkgID]
	if !ok {
		return ChangePlan{}, fmt.Errorf("package %q is not installed", pkgID)
	}
	if (enable && lp.Status == "enabled") || (!enable && lp.Status == "disabled") {
		return ChangePlan{}, nil
	}
	if !enable {
		var activeDependents []string
		for _, req := range lp.RequiredBy {
			if dep, exists := lock.Packages[req]; exists && dep.Status == "enabled" {
				activeDependents = append(activeDependents, req)
			}
		}
		if len(activeDependents) > 0 {
			sort.Strings(activeDependents)
			return ChangePlan{}, fmt.Errorf("cannot disable %s: still required by enabled package(s): %s", pkgID, strings.Join(activeDependents, ", "))
		}
		return ChangePlan{
			Actions: []ChangeAction{
				{
					Kind:      "disable",
					PackageID: pkgID,
					Version:   lp.Version,
					Reason:    "explicit",
				},
			},
		}, nil
	}

	var toEnable []string
	enablingSet := make(map[string]bool)
	visiting := make(map[string]bool)
	var allLockIDs []string
	for id := range lock.Packages {
		allLockIDs = append(allLockIDs, id)
	}
	sort.Strings(allLockIDs)

	var collectDeps func(id string) error
	collectDeps = func(id string) error {
		if enablingSet[id] || visiting[id] {
			return nil
		}
		cur, exists := lock.Packages[id]
		if !exists {
			return fmt.Errorf("cannot enable %s: required package %s is not installed", pkgID, id)
		}
		visiting[id] = true

		// 1. Validate persisted LockedPackage.Requires (direct SemVer constraints + slot:*)
		for _, rawReq := range cur.Requires {
			dc, rerr := ParseDepConstraint(rawReq, true)
			if rerr != nil {
				continue
			}
			if dc.IsSlot {
				satisfied := false
				for _, otherID := range allLockIDs {
					if otherID == id {
						continue
					}
					other := lock.Packages[otherID]
					if (other.Status == "enabled" || enablingSet[otherID]) && containsStr(other.Provides, dc.Slot) {
						satisfied = true
						break
					}
				}
				if satisfied {
					continue
				}
				var disabledProviders []string
				for _, otherID := range allLockIDs {
					if otherID == id {
						continue
					}
					other := lock.Packages[otherID]
					if other.Status == "disabled" && containsStr(other.Provides, dc.Slot) {
						disabledProviders = append(disabledProviders, otherID)
					}
				}
				if len(disabledProviders) == 1 {
					if err := collectDeps(disabledProviders[0]); err != nil {
						return err
					}
					continue
				}
				if len(disabledProviders) > 1 {
					return fmt.Errorf("cannot enable %s: required virtual slot %s has multiple disabled providers (%s); enable one explicitly first", pkgID, dc.Slot, strings.Join(disabledProviders, ", "))
				}
				return fmt.Errorf("cannot enable %s: required virtual slot %s has no installed provider", pkgID, dc.Slot)
			}
			dep, ok := lock.Packages[dc.PackageID]
			if !ok {
				return fmt.Errorf("cannot enable %s: required dependency %s is not installed", pkgID, dc.Raw)
			}
			if len(dc.Comparators) > 0 {
				matched, merr := dc.MatchesVersion(dep.Version)
				if merr != nil {
					return fmt.Errorf("cannot enable %s: dependency %s version check failed: %w", pkgID, dc.Raw, merr)
				}
				if !matched {
					return fmt.Errorf("cannot enable %s: installed dependency %s@%s does not satisfy %s", pkgID, dc.PackageID, dep.Version, dc.RangeString())
				}
			}
			if dep.Status == "disabled" {
				if err := collectDeps(dc.PackageID); err != nil {
					return err
				}
			}
		}

		// 2. Legacy lockfiles without persisted Requires: fall back to reverse RequiredBy links
		var depIDs []string
		for _, otherID := range allLockIDs {
			other := lock.Packages[otherID]
			if otherID == id || other.Status != "disabled" {
				continue
			}
			if containsStr(other.RequiredBy, id) {
				depIDs = append(depIDs, otherID)
			}
		}
		for _, depID := range depIDs {
			if err := collectDeps(depID); err != nil {
				return err
			}
		}
		visiting[id] = false
		enablingSet[id] = true
		toEnable = append(toEnable, id)
		return nil
	}
	if err := collectDeps(pkgID); err != nil {
		return ChangePlan{}, err
	}

	requestedSlots := make(map[string]string)
	for _, id := range toEnable {
		cur := lock.Packages[id]
		for _, slot := range cur.Provides {
			if !strings.HasPrefix(slot, "slot:") {
				continue
			}
			if prev, exists := requestedSlots[slot]; exists && prev != id {
				return ChangePlan{}, fmt.Errorf("conflicting packages %s and %s both provide %s", prev, id, slot)
			}
			requestedSlots[slot] = id
		}
	}

	plan := ChangePlan{}
	disabledSet := make(map[string]bool)
	var slotKeys []string
	for s := range requestedSlots {
		slotKeys = append(slotKeys, s)
	}
	sort.Strings(slotKeys)
	otherIDs := allLockIDs
	for _, slot := range slotKeys {
		incomingID := requestedSlots[slot]
		for _, otherID := range otherIDs {
			other := lock.Packages[otherID]
			if enablingSet[otherID] || other.Status != "enabled" || disabledSet[otherID] {
				continue
			}
			for _, oslot := range other.Provides {
				if oslot == slot {
					disabledSet[otherID] = true
					plan.Actions = append(plan.Actions, ChangeAction{
						Kind:      "disable",
						PackageID: otherID,
						Version:   other.Version,
						Reason:    "slot-conflict",
						Slot:      slot,
					})
					plan.Warnings = append(plan.Warnings, fmt.Sprintf("槽位 %s 互斥：启用 %s 将安全停用现有 %s（保留其 script-opts 配置）", slot, incomingID, otherID))
					break
				}
			}
		}
	}
	if err := checkDisabledDependents(lock, disabledSet, requestedSlots); err != nil {
		return ChangePlan{}, err
	}

	// Enforce pairwise conflicts AND Requires invariants across post-toggle enabled packages
	postActive := make(map[string]LockedPackage)
	postActiveSlots := make(map[string]bool)
	for _, id := range otherIDs {
		cur := lock.Packages[id]
		if (cur.Status == "enabled" && !disabledSet[id]) || enablingSet[id] {
			postActive[id] = cur
			for _, sl := range cur.Provides {
				postActiveSlots[sl] = true
			}
		}
	}
	var postActiveIDs []string
	for id := range postActive {
		postActiveIDs = append(postActiveIDs, id)
	}
	sort.Strings(postActiveIDs)
	for _, id := range postActiveIDs {
		cur := postActive[id]
		for _, rawConf := range cur.Conflicts {
			dc, cerr := ParseDepConstraint(rawConf, false)
			if cerr != nil {
				continue
			}
			if other, exists := postActive[dc.PackageID]; exists && dc.PackageID != id {
				if matched, merr := dc.MatchesVersion(other.Version); merr == nil && matched {
					return ChangePlan{}, fmt.Errorf("cannot enable %s: conflicts with enabled package %s (%s)", pkgID, dc.PackageID, other.Version)
				}
			}
		}
		for _, rawReq := range cur.Requires {
			dc, rerr := ParseDepConstraint(rawReq, true)
			if rerr != nil {
				continue
			}
			if dc.IsSlot {
				if !postActiveSlots[dc.Slot] {
					return ChangePlan{}, fmt.Errorf("cannot enable %s: %s requires %s which has no enabled provider", pkgID, id, dc.Slot)
				}
				continue
			}
			dep, exists := postActive[dc.PackageID]
			if !exists {
				return ChangePlan{}, fmt.Errorf("cannot enable %s: %s requires %s which would not be enabled", pkgID, id, dc.Raw)
			}
			if len(dc.Comparators) > 0 {
				matched, merr := dc.MatchesVersion(dep.Version)
				if merr != nil || !matched {
					return ChangePlan{}, fmt.Errorf("cannot enable %s: %s requires %s, incompatible with %s@%s", pkgID, id, dc.Raw, dc.PackageID, dep.Version)
				}
			}
		}
	}

	for _, id := range toEnable {
		cur := lock.Packages[id]
		reason := "dependency"
		if id == pkgID {
			reason = "explicit"
		}
		plan.Actions = append(plan.Actions, ChangeAction{
			Kind:      "enable",
			PackageID: id,
			Version:   cur.Version,
			Reason:    reason,
		})
	}

	simEnabled := simulateEnabledPackages(lock, nil, plan, "")
	plan.Warnings = append(plan.Warnings, detectConfigAndBindingConflicts(simEnabled, pc.UserInputKeys, pc.Keybindings)...)
	return plan, nil
}

func checkDisabledDependents(lock Lockfile, disabledSet map[string]bool, requestedSlots map[string]string) error {
	var ids []string
	for id := range disabledSet {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, lockedID := range ids {
		lp := lock.Packages[lockedID]
		var activeDeps []string
		for _, req := range lp.RequiredBy {
			if disabledSet[req] {
				continue
			}
			dep, exists := lock.Packages[req]
			if !exists || dep.Status != "enabled" {
				continue
			}
			// If dep has persisted Requires and ONLY depends on lockedID via a slot:* that is
			// being seamlessly replaced by requestedSlots, allow the slot provider swap.
			if len(dep.Requires) > 0 && len(requestedSlots) > 0 {
				stillBroken := false
				for _, rawReq := range dep.Requires {
					dc, rerr := ParseDepConstraint(rawReq, true)
					if rerr != nil {
						continue
					}
					if !dc.IsSlot && dc.PackageID == lockedID {
						stillBroken = true
						break
					}
					if dc.IsSlot && containsStr(lp.Provides, dc.Slot) && requestedSlots[dc.Slot] == "" {
						stillBroken = true
						break
					}
				}
				if !stillBroken {
					continue
				}
			}
			activeDeps = append(activeDeps, req)
		}
		if len(activeDeps) > 0 {
			sort.Strings(activeDeps)
			return fmt.Errorf("cannot disable slot competitor %s: still required by enabled package(s): %s", lockedID, strings.Join(activeDeps, ", "))
		}
	}
	return nil
}

type simPkgConfig struct {
	id            string
	patches       map[string]string
	bindings      []mpvconf.InputBinding
	optionsSchema []OptionSchemaField
}

func simulateEnabledPackages(lock Lockfile, byID map[string]PackageManifest, plan ChangePlan, goos string) []simPkgConfig {
	state := make(map[string]simPkgConfig)
	for id, lp := range lock.Packages {
		if lp.Status == "enabled" {
			state[id] = simPkgConfig{id: id, patches: lp.MpvConfPatches, bindings: lp.InputBindings, optionsSchema: lp.OptionsSchema}
		}
	}
	for _, act := range plan.Actions {
		switch act.Kind {
		case "disable", "remove":
			delete(state, act.PackageID)
		case "enable":
			if lp, ok := lock.Packages[act.PackageID]; ok {
				state[act.PackageID] = simPkgConfig{id: lp.ID, patches: lp.MpvConfPatches, bindings: lp.InputBindings, optionsSchema: lp.OptionsSchema}
			}
		case "install", "upgrade":
			if byID != nil {
				if pkg, ok := byID[act.PackageID]; ok {
					_, patches, bindings := ResolveEffectiveOSManifest(pkg, goos)
					state[act.PackageID] = simPkgConfig{id: pkg.ID, patches: patches, bindings: bindings, optionsSchema: pkg.OptionsSchema}
				}
			}
		}
	}
	var ids []string
	for id := range state {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]simPkgConfig, 0, len(ids))
	for _, id := range ids {
		out = append(out, state[id])
	}
	return out
}

func detectConfigAndBindingConflicts(pkgs []simPkgConfig, userKeys map[string]string, kb KeybindingsStore) []string {
	var warnings []string

	// 1. Multi-plugin mpvConfPatches key conflict detection (same key, different values)
	type valOwner struct {
		pkgID string
		val   string
	}
	patchOwners := make(map[string][]valOwner)
	for _, p := range pkgs {
		for k, v := range p.patches {
			patchOwners[k] = append(patchOwners[k], valOwner{pkgID: p.id, val: v})
		}
	}
	var pKeys []string
	for k := range patchOwners {
		pKeys = append(pKeys, k)
	}
	sort.Strings(pKeys)
	for _, k := range pKeys {
		owners := patchOwners[k]
		if len(owners) < 2 {
			continue
		}
		first := owners[0].val
		conflict := false
		var parts []string
		for _, o := range owners {
			if o.val != first {
				conflict = true
			}
			parts = append(parts, fmt.Sprintf("%s=%s", o.pkgID, o.val))
		}
		if conflict {
			warnings = append(warnings, fmt.Sprintf("配置项 %s 存在多插件值冲突（%s）；如需固定请直接在「mpv 配置」全局托管区覆盖", k, strings.Join(parts, " vs ")))
		}
	}

	// 2. Effective InputBindings + script-opt keybinding fields conflicts
	userByNorm := make(map[string]string, len(userKeys))
	for uk, ucmd := range userKeys {
		if nk := mpvconf.NormalizeKeyToken(uk); nk != "" {
			userByNorm[nk] = ucmd
		}
	}
	type keyHit struct {
		display string
		owners  []string
	}
	keyOwners := make(map[string]*keyHit)
	addKey := func(k, owner string) {
		nk := mpvconf.NormalizeKeyToken(k)
		if nk == "" {
			return
		}
		h := keyOwners[nk]
		if h == nil {
			h = &keyHit{display: k}
			keyOwners[nk] = h
		}
		h.owners = append(h.owners, owner)
	}
	for _, p := range pkgs {
		for _, b := range EffectiveBindingsForPackage(p.id, p.bindings, kb) {
			addKey(strings.TrimSpace(b.Key), p.id)
		}
		for _, f := range p.optionsSchema {
			if f.Type == "keybinding" && strings.TrimSpace(f.Default) != "" {
				addKey(strings.TrimSpace(f.Default), p.id+" (script-opts:"+f.Key+")")
			}
		}
	}
	var bKeys []string
	for nk := range keyOwners {
		bKeys = append(bKeys, nk)
	}
	sort.Strings(bKeys)
	for _, nk := range bKeys {
		h := keyOwners[nk]
		if len(h.owners) > 1 {
			warnings = append(warnings, fmt.Sprintf("快捷键 %s 被多个插件同时声明（%s），后者将在 input.conf 中生效", h.display, strings.Join(h.owners, ", ")))
		}
		if userCmd, exists := userByNorm[nk]; exists {
			warnings = append(warnings, fmt.Sprintf("快捷键 %s 与用户 input.conf 手写绑定（%s）冲突（托管区追加在末尾，请确认是否调整）", h.display, userCmd))
		}
	}
	return warnings
}
