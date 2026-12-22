package registry

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ChangeAction describes one atomic package mutation inside a ChangePlan.
type ChangeAction struct {
	Kind             string   `json:"kind"` // install | upgrade | enable | disable | remove
	PackageID        string   `json:"packageId"`
	Version          string   `json:"version,omitempty"`
	OldVersion       string   `json:"oldVersion,omitempty"`
	Reason           string   `json:"reason"` // explicit | dependency | recipe | slot-conflict
	Slot             string   `json:"slot,omitempty"`
	RiskBadges       []string `json:"riskBadges,omitempty"`
	GatekeeperNotice string   `json:"gatekeeperNotice,omitempty"`
}

// ChangePlan is produced by the dependency & virtual-slot solver for single-click user confirmation.
type ChangePlan struct {
	Actions         []ChangeAction    `json:"actions"`
	RecipeID        string            `json:"recipeId,omitempty"`
	ManagedOptions  map[string]string `json:"managedOptions,omitempty"`
	Warnings        []string          `json:"warnings,omitempty"`
	RiskBadges      []string          `json:"riskBadges,omitempty"`
	HasNativeBinary bool              `json:"hasNativeBinary"`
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

// PlanInstall resolves transitive dependencies and provides:["slot:*"] conflicts into an atomic ChangePlan.
func PlanInstall(index RegistryIndex, lock Lockfile, pkgIDs []string, recipe *RecipeSpec, goos, goarch string) (ChangePlan, error) {
	byID := make(map[string]PackageManifest, len(index.Packages))
	for _, p := range index.Packages {
		byID[p.ID] = p
	}

	plan := ChangePlan{}
	rootReason := "explicit"
	targetIDs := append([]string(nil), pkgIDs...)
	if recipe != nil {
		if err := ValidateRecipe(*recipe); err != nil {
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
	}
	if len(targetIDs) == 0 && len(plan.ManagedOptions) == 0 {
		return plan, errors.New("no packages or recipe specified")
	}

	// DFS dependency resolution with cycle guard
	order := make([]string, 0, len(targetIDs))
	reasonByID := make(map[string]string)
	visiting := make(map[string]bool)
	visited := make(map[string]bool)

	var visit func(id, reason string) error
	visit = func(id, reason string) error {
		id = strings.TrimSpace(id)
		if id == "" {
			return nil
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
		pkg, ok := byID[id]
		if !ok {
			return fmt.Errorf("package %q not found in registry index", id)
		}
		if err := ValidatePackageManifest(pkg); err != nil {
			return err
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
	var lockedIDs []string
	for id := range lock.Packages {
		lockedIDs = append(lockedIDs, id)
	}
	sort.Strings(lockedIDs)
	for _, slot := range slotKeys {
		incomingID := requestedSlots[slot]
		for _, lockedID := range lockedIDs {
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
	// Ensure no slot-disabled package is still required by an unrelated enabled package
	for lockedID := range disabledSet {
		lp := lock.Packages[lockedID]
		var activeDeps []string
		for _, req := range lp.RequiredBy {
			if disabledSet[req] {
				continue
			}
			if dep, exists := lock.Packages[req]; exists && dep.Status == "enabled" {
				activeDeps = append(activeDeps, req)
			}
		}
		if len(activeDeps) > 0 {
			sort.Strings(activeDeps)
			return plan, fmt.Errorf("cannot disable slot competitor %s: still required by enabled package(s): %s", lockedID, strings.Join(activeDeps, ", "))
		}
	}

	badgeSet := make(map[string]bool)
	for _, id := range order {
		pkg := byID[id]
		art, err := SelectArtifact(pkg, goos, goarch)
		if err != nil {
			return plan, err
		}

		kind := "install"
		oldVer := ""
		if existing, ok := lock.Packages[id]; ok {
			if existing.Version == pkg.Version && existing.Status == "enabled" {
				// Already installed at same version & enabled
				continue
			}
			if existing.Version == pkg.Version && existing.Status == "disabled" {
				kind = "enable"
			} else {
				kind = "upgrade"
				oldVer = existing.Version
			}
		}

		badges := append([]string(nil), pkg.RiskBadges...)
		if len(badges) == 0 {
			badges = []string{"pure-script"}
		}
		hasNative := len(art.Executables) > 0
		for _, b := range badges {
			badgeSet[b] = true
			if b == "native-binary" {
				hasNative = true
			}
		}
		if hasNative {
			plan.HasNativeBinary = true
			badgeSet["native-binary"] = true
		}

		gk := ""
		if goos == "darwin" && hasNative {
			gk = "macOS 提示：该包附带原生可执行文件，首次启动若遇 Gatekeeper 拦截，请在「系统设置 → 隐私与安全性」放行或执行 xattr -dr com.apple.quarantine。"
		}

		plan.Actions = append(plan.Actions, ChangeAction{
			Kind:             kind,
			PackageID:        id,
			Version:          pkg.Version,
			OldVersion:       oldVer,
			Reason:           reasonByID[id],
			RiskBadges:       badges,
			GatekeeperNotice: gk,
		})
	}

	for b := range badgeSet {
		plan.RiskBadges = append(plan.RiskBadges, b)
	}
	sort.Strings(plan.RiskBadges)
	return plan, nil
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

// PlanToggle computes a transactional ChangePlan for enabling or disabling an installed package:
// - enable: re-runs provides:["slot:*"] conflict resolution to safely disable any enabled slot competitor;
// - disable: enforces RequiredBy reference protection so active dependents are never broken.
func PlanToggle(lock Lockfile, pkgID string, enable bool) (ChangePlan, error) {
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

	// Recursively collect disabled dependencies (packages whose RequiredBy includes an enabling package)
	// in post-order so dependencies are re-enabled before dependents.
	var toEnable []string
	enablingSet := make(map[string]bool)
	visiting := make(map[string]bool)
	var collectDeps func(id string)
	collectDeps = func(id string) {
		if enablingSet[id] || visiting[id] {
			return
		}
		visiting[id] = true
		var depIDs []string
		for otherID, other := range lock.Packages {
			if otherID == id || other.Status != "disabled" {
				continue
			}
			if containsStr(other.RequiredBy, id) {
				depIDs = append(depIDs, otherID)
			}
		}
		sort.Strings(depIDs)
		for _, depID := range depIDs {
			collectDeps(depID)
		}
		visiting[id] = false
		enablingSet[id] = true
		toEnable = append(toEnable, id)
	}
	collectDeps(pkgID)

	// Check slot conflicts within the re-enabling batch itself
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

	// Disable any currently-enabled competitor occupying a slot claimed by any package being enabled
	plan := ChangePlan{}
	disabledSet := make(map[string]bool)
	var slotKeys []string
	for s := range requestedSlots {
		slotKeys = append(slotKeys, s)
	}
	sort.Strings(slotKeys)
	for _, slot := range slotKeys {
		incomingID := requestedSlots[slot]
		var otherIDs []string
		for otherID := range lock.Packages {
			otherIDs = append(otherIDs, otherID)
		}
		sort.Strings(otherIDs)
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
	return plan, nil
}
