package registry

import (
	"errors"
	"fmt"
	"sort"
	"strings"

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

func indexPackagesAndSlots(index RegistryIndex) (map[string]PackageManifest, map[string][]string) {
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
	return byID, providersBySlot
}

func applyRecipeToPlan(recipe *RecipeSpec, byID map[string]PackageManifest, goos string, plan *ChangePlan) ([]string, string, error) {
	if recipe == nil {
		return nil, "explicit", nil
	}
	if err := ValidateRecipe(*recipe); err != nil {
		return nil, "", err
	}
	if err := ValidateRecipeAgainstPackages(*recipe, byID); err != nil {
		return nil, "", err
	}
	plan.RecipeID = recipe.ID
	plan.ManagedOptions = make(map[string]string, len(recipe.Options))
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
	return recipe.Packages, "recipe", nil
}

func sortedLockKeys(lock Lockfile) []string {
	keys := make([]string, 0, len(lock.Packages))
	for id := range lock.Packages {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	return keys
}

func buildSlotProviders(targetIDs []string, byID map[string]PackageManifest, lock Lockfile, lockKeys []string) (map[string]string, map[string]string) {
	targetSlots := make(map[string]string)
	for _, tid := range targetIDs {
		if c, err := ParseDepConstraint(tid, false); err == nil {
			if p, ok := byID[c.PackageID]; ok {
				for _, s := range p.Provides {
					targetSlots[s] = p.ID
				}
			}
		}
	}
	enabledSlots := make(map[string]string)
	for _, id := range lockKeys {
		lp := lock.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		for _, s := range lp.Provides {
			enabledSlots[s] = id
		}
	}
	return targetSlots, enabledSlots
}

type installResolver struct {
	byID                map[string]PackageManifest
	providersBySlot     map[string][]string
	targetSlotProvider  map[string]string
	enabledSlotProvider map[string]string
	pc                  PlanContext
	order               []string
	reasonByID          map[string]string
	visiting            map[string]bool
	visited             map[string]bool
}

func belowMpvVersionFloor(pkg PackageManifest, hostMpvVersion string) bool {
	if pkg.MinMpvVersion == "" || hostMpvVersion == "" {
		return false
	}
	loose, ok := ExtractLooseSemVer(hostMpvVersion)
	if !ok {
		return false
	}
	cmp, cerr := CompareSemVer(loose, pkg.MinMpvVersion)
	return cerr == nil && cmp < 0
}

func filterIncompatibleRecipePackages(
	explicitIDs, recipePkgs []string,
	byID map[string]PackageManifest,
	pc PlanContext,
	plan *ChangePlan,
) []string {
	if len(recipePkgs) == 0 || strings.TrimSpace(pc.MpvVersion) == "" {
		return recipePkgs
	}
	explicitSet := make(map[string]bool, len(explicitIDs))
	for _, raw := range explicitIDs {
		if dc, err := ParseDepConstraint(raw, false); err == nil {
			explicitSet[dc.PackageID] = true
		}
	}
	kept := make([]string, 0, len(recipePkgs))
	for _, raw := range recipePkgs {
		if dc, err := ParseDepConstraint(raw, false); err == nil && !explicitSet[dc.PackageID] {
			if pkg, ok := byID[dc.PackageID]; ok && belowMpvVersionFloor(pkg, pc.MpvVersion) {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf(
					"Skipped %s: requires mpv >= %s (current: %s)",
					pkg.ID, pkg.MinMpvVersion, pc.MpvVersion,
				))
				delete(plan.ShaderPresets, pkg.ID)
				delete(plan.ScriptOptsDefaults, pkg.ID)
				continue
			}
		}
		kept = append(kept, raw)
	}
	return kept
}

func (r *installResolver) checkHostVersionFloors(pkg PackageManifest) error {
	if belowMpvVersionFloor(pkg, r.pc.MpvVersion) {
		return fmt.Errorf("package %s requires mpv >=%s (found %s)", pkg.ID, pkg.MinMpvVersion, r.pc.MpvVersion)
	}
	if pkg.MinMpvhubVersion != "" && r.pc.MpvhubVersion != "" {
		if loose, ok := ExtractLooseSemVer(r.pc.MpvhubVersion); ok {
			if cmp, cerr := CompareSemVer(loose, pkg.MinMpvhubVersion); cerr == nil && cmp < 0 {
				return fmt.Errorf("package %s requires mpvhub >=%s (found %s)", pkg.ID, pkg.MinMpvhubVersion, r.pc.MpvhubVersion)
			}
		}
	}
	return nil
}

func (r *installResolver) visitSlot(slot string) error {
	// 1. Satisfied by a package already in the requested batch
	if pid, ok := r.targetSlotProvider[slot]; ok {
		return r.visit(pid, "dependency")
	}
	// 2. Already satisfied by an enabled installed package
	if _, ok := r.enabledSlotProvider[slot]; ok {
		return nil
	}
	// 3. Auto-select only when unambiguous (exactly 1 provider in index)
	cands := r.providersBySlot[slot]
	if len(cands) == 1 {
		return r.visit(cands[0], "dependency")
	}
	if len(cands) > 1 {
		return fmt.Errorf("virtual slot %s is required but has multiple providers (%s); install one explicitly first", slot, strings.Join(cands, ", "))
	}
	return fmt.Errorf("virtual slot %s is required but no provider was found in registry index", slot)
}

func (r *installResolver) visit(depSpec, reason string) error {
	depSpec = strings.TrimSpace(depSpec)
	if depSpec == "" {
		return nil
	}
	dc, err := ParseDepConstraint(depSpec, true)
	if err != nil {
		return err
	}
	if dc.IsSlot {
		return r.visitSlot(dc.Slot)
	}

	id := dc.PackageID
	pkg, ok := r.byID[id]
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
	if r.visiting[id] {
		return fmt.Errorf("dependency cycle detected involving %s", id)
	}
	if r.visited[id] {
		if r.reasonByID[id] == "dependency" && reason != "dependency" {
			r.reasonByID[id] = reason
		}
		return nil
	}
	if err := ValidatePackageManifest(pkg); err != nil {
		return err
	}
	if err := r.checkHostVersionFloors(pkg); err != nil {
		return err
	}

	r.visiting[id] = true
	for _, dep := range pkg.Requires {
		if err := r.visit(dep, "dependency"); err != nil {
			return err
		}
	}
	r.visiting[id] = false
	r.visited[id] = true
	r.reasonByID[id] = reason
	r.order = append(r.order, id)
	return nil
}

func collectRecommendations(order []string, visited map[string]bool, byID map[string]PackageManifest, lock Lockfile) []string {
	recSet := make(map[string]bool)
	for _, id := range order {
		for _, r := range byID[id].Recommends {
			if visited[r] {
				continue
			}
			if lp, ok := lock.Packages[r]; ok && lp.Status == "enabled" {
				continue
			}
			recSet[r] = true
		}
	}
	out := make([]string, 0, len(recSet))
	for r := range recSet {
		out = append(out, r)
	}
	sort.Strings(out)
	return out
}

func resolveBatchSlotsAndDisables(order []string, byID map[string]PackageManifest, lock Lockfile, lockKeys []string, plan *ChangePlan) (map[string]bool, error) {
	requestedSlots := make(map[string]string)
	for _, id := range order {
		for _, slot := range byID[id].Provides {
			if !strings.HasPrefix(slot, "slot:") {
				continue
			}
			if prev, exists := requestedSlots[slot]; exists && prev != id {
				return nil, fmt.Errorf("conflicting packages %s and %s both provide %s", prev, id, slot)
			}
			requestedSlots[slot] = id
		}
	}

	disabledSet := make(map[string]bool)
	slotKeys := make([]string, 0, len(requestedSlots))
	for s := range requestedSlots {
		slotKeys = append(slotKeys, s)
	}
	sort.Strings(slotKeys)
	for _, slot := range slotKeys {
		incomingID := requestedSlots[slot]
		for _, lockedID := range lockKeys {
			lp := lock.Packages[lockedID]
			if lockedID == incomingID || lp.Status != "enabled" || disabledSet[lockedID] || !containsStr(lp.Provides, slot) {
				continue
			}
			disabledSet[lockedID] = true
			plan.Actions = append(plan.Actions, ChangeAction{
				Kind:      "disable",
				PackageID: lockedID,
				Version:   lp.Version,
				Reason:    "slot-conflict",
				Slot:      slot,
			})
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("槽位 %s 互斥：安装 %s 将安全停用现有 %s（保留其 script-opts 配置）", slot, incomingID, lockedID))
		}
	}
	if err := checkDisabledDependents(lock, disabledSet, requestedSlots); err != nil {
		return nil, err
	}
	return disabledSet, nil
}

func checkPostPackageConstraints(id string, conflicts, requires []string, postVersions map[string]string, postSlots map[string]bool) error {
	for _, rawConf := range conflicts {
		dc, cerr := ParseDepConstraint(rawConf, false)
		if cerr != nil {
			continue
		}
		if otherVer, exists := postVersions[dc.PackageID]; exists && dc.PackageID != id {
			if matched, merr := dc.MatchesVersion(otherVer); merr == nil && matched {
				return fmt.Errorf("package conflict: %s conflicts with %s (%s)", id, dc.PackageID, otherVer)
			}
		}
	}
	for _, rawReq := range requires {
		dc, rerr := ParseDepConstraint(rawReq, true)
		if rerr != nil {
			continue
		}
		if dc.IsSlot {
			if !postSlots[dc.Slot] {
				return fmt.Errorf("dependency broken: %s requires %s which has no enabled provider after this change", id, dc.Slot)
			}
			continue
		}
		depVer, exists := postVersions[dc.PackageID]
		if !exists {
			return fmt.Errorf("dependency broken: %s requires %s which would not be enabled after this change", id, dc.Raw)
		}
		if len(dc.Comparators) > 0 {
			matched, merr := dc.MatchesVersion(depVer)
			if merr != nil {
				return fmt.Errorf("dependency version check failed for %s -> %s: %w", id, dc.Raw, merr)
			}
			if !matched {
				return fmt.Errorf("dependency conflict: %s requires %s, incompatible with %s@%s", id, dc.Raw, dc.PackageID, depVer)
			}
		}
	}
	return nil
}

func validatePostInstallInvariants(lock Lockfile, lockKeys []string, disabledSet map[string]bool, order []string, byID map[string]PackageManifest) error {
	postVersions := make(map[string]string)
	postConflicts := make(map[string][]string)
	postRequires := make(map[string][]string)
	postProvides := make(map[string][]string)
	for _, id := range lockKeys {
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
	postIDs := make([]string, 0, len(postVersions))
	postSlots := make(map[string]bool)
	for id := range postVersions {
		postIDs = append(postIDs, id)
		for _, sl := range postProvides[id] {
			postSlots[sl] = true
		}
	}
	sort.Strings(postIDs)
	for _, id := range postIDs {
		if err := checkPostPackageConstraints(id, postConflicts[id], postRequires[id], postVersions, postSlots); err != nil {
			return err
		}
	}
	return nil
}

func determineInstallActionKind(pkg PackageManifest, existing LockedPackage, hasExisting bool, pc PlanContext) (kind, oldVer string, skip bool, err error) {
	if !hasExisting {
		return "install", "", false, nil
	}
	if pc.SourceID != "" && existing.SourceID != "" && existing.SourceID != pc.SourceID {
		return "", "", false, fmt.Errorf("cross-tap hijack blocked: %s is already installed from source %q (refusing silent replace from %q)", pkg.ID, existing.SourceID, pc.SourceID)
	}
	cmp, cerr := CompareSemVer(pkg.Version, existing.Version)
	if cerr != nil {
		return "", "", false, fmt.Errorf("invalid semver comparison for %s (%s vs %s): %w", pkg.ID, pkg.Version, existing.Version, cerr)
	}
	if cmp < 0 {
		return "", "", false, fmt.Errorf("refusing implicit downgrade of %s from %s to %s", pkg.ID, existing.Version, pkg.Version)
	}
	if cmp == 0 && existing.Status == "enabled" {
		return "", "", true, nil
	}
	if cmp == 0 && existing.Status == "disabled" {
		return "enable", "", false, nil
	}
	return "upgrade", existing.Version, false, nil
}

func buildInstallActions(order []string, reasonByID map[string]string, byID map[string]PackageManifest, lock Lockfile, goos, goarch string, pc PlanContext, plan *ChangePlan) error {
	capSet := make(map[string]bool)
	for _, id := range order {
		pkg := byID[id]
		art, err := SelectArtifact(pkg, goos, goarch)
		if err != nil {
			return err
		}
		existing, hasExisting := lock.Packages[id]
		kind, oldVer, skip, err := determineInstallActionKind(pkg, existing, hasExisting, pc)
		if err != nil {
			return err
		}
		if skip {
			continue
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
	for c := range capSet {
		plan.Capabilities = append(plan.Capabilities, c)
	}
	sort.Strings(plan.Capabilities)
	return nil
}

// PlanInstall resolves transitive dependencies (SemVer ranges + slot:*), pairwise conflicts,
// cross-Tap SourceID protection, virtual slot exclusivity, OS overrides, and multi-plugin warnings.
func PlanInstall(index RegistryIndex, lock Lockfile, pkgIDs []string, recipe *RecipeSpec, goos, goarch string, pctx ...PlanContext) (ChangePlan, error) {
	var pc PlanContext
	if len(pctx) > 0 {
		pc = pctx[0]
	}

	byID, providersBySlot := indexPackagesAndSlots(index)
	plan := ChangePlan{}
	recipePkgs, rootReason, err := applyRecipeToPlan(recipe, byID, goos, &plan)
	if err != nil {
		return plan, err
	}
	if len(pkgIDs) == 0 && len(recipePkgs) == 0 && len(plan.ManagedOptions) == 0 {
		return plan, errors.New("no packages or recipe specified")
	}
	if recipe != nil {
		recipePkgs = filterIncompatibleRecipePackages(pkgIDs, recipePkgs, byID, pc, &plan)
	}
	targetIDs := append(append([]string(nil), pkgIDs...), recipePkgs...)

	lockKeys := sortedLockKeys(lock)
	targetSlots, enabledSlots := buildSlotProviders(targetIDs, byID, lock, lockKeys)
	resolver := &installResolver{
		byID:                byID,
		providersBySlot:     providersBySlot,
		targetSlotProvider:  targetSlots,
		enabledSlotProvider: enabledSlots,
		pc:                  pc,
		order:               make([]string, 0, len(targetIDs)),
		reasonByID:          make(map[string]string),
		visiting:            make(map[string]bool),
		visited:             make(map[string]bool),
	}
	for _, id := range targetIDs {
		if verr := resolver.visit(id, rootReason); verr != nil {
			return plan, verr
		}
	}

	plan.Recommendations = collectRecommendations(resolver.order, resolver.visited, byID, lock)
	disabledSet, err := resolveBatchSlotsAndDisables(resolver.order, byID, lock, lockKeys, &plan)
	if err != nil {
		return plan, err
	}
	if err = validatePostInstallInvariants(lock, lockKeys, disabledSet, resolver.order, byID); err != nil {
		return plan, err
	}
	if err = buildInstallActions(resolver.order, resolver.reasonByID, byID, lock, goos, goarch, pc, &plan); err != nil {
		return plan, err
	}

	// Simulate post-plan enabled packages to surface multi-plugin mpv.conf & input.conf conflict warnings
	simEnabled := simulateEnabledPackages(lock, byID, plan, goos)
	plan.Warnings = append(plan.Warnings, detectConfigAndBindingConflicts(simEnabled, pc.UserInputKeys, pc.Keybindings)...)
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
	var upgradeIDs []string
	for _, id := range sortedLockKeys(lock) {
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
