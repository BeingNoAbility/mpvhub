package registry

import (
	"fmt"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func findActiveDependents(lock Lockfile, lp LockedPackage) []string {
	var active []string
	for _, req := range lp.RequiredBy {
		if dep, exists := lock.Packages[req]; exists && dep.Status == "enabled" {
			active = append(active, req)
		}
	}
	sort.Strings(active)
	return active
}

// PlanRemove computes a safe removal ChangePlan honoring RequiredBy reference counts.
func PlanRemove(lock Lockfile, pkgID string) (ChangePlan, error) {
	lp, ok := lock.Packages[pkgID]
	if !ok {
		return ChangePlan{}, fmt.Errorf("package %q is not installed", pkgID)
	}
	if active := findActiveDependents(lock, lp); len(active) > 0 {
		return ChangePlan{}, fmt.Errorf("cannot remove %s: still required by enabled package(s): %s", pkgID, strings.Join(active, ", "))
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

func planDisablePackage(lock Lockfile, pkgID string, lp LockedPackage) (ChangePlan, error) {
	if active := findActiveDependents(lock, lp); len(active) > 0 {
		return ChangePlan{}, fmt.Errorf("cannot disable %s: still required by enabled package(s): %s", pkgID, strings.Join(active, ", "))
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

type enableDepCollector struct {
	lock        Lockfile
	rootPkgID   string
	allLockIDs  []string
	toEnable    []string
	enablingSet map[string]bool
	visiting    map[string]bool
}

func (c *enableDepCollector) collectSlotDep(curID, slot string) error {
	for _, otherID := range c.allLockIDs {
		if otherID == curID {
			continue
		}
		other := c.lock.Packages[otherID]
		if (other.Status == "enabled" || c.enablingSet[otherID]) && containsStr(other.Provides, slot) {
			return nil
		}
	}
	var disabledProviders []string
	for _, otherID := range c.allLockIDs {
		if otherID == curID {
			continue
		}
		other := c.lock.Packages[otherID]
		if other.Status == "disabled" && containsStr(other.Provides, slot) {
			disabledProviders = append(disabledProviders, otherID)
		}
	}
	if len(disabledProviders) == 1 {
		return c.collect(disabledProviders[0])
	}
	if len(disabledProviders) > 1 {
		return fmt.Errorf("cannot enable %s: required virtual slot %s has multiple disabled providers (%s); enable one explicitly first", c.rootPkgID, slot, strings.Join(disabledProviders, ", "))
	}
	return fmt.Errorf("cannot enable %s: required virtual slot %s has no installed provider", c.rootPkgID, slot)
}

func (c *enableDepCollector) collectPackageDep(dc DepConstraint) error {
	dep, ok := c.lock.Packages[dc.PackageID]
	if !ok {
		return fmt.Errorf("cannot enable %s: required dependency %s is not installed", c.rootPkgID, dc.Raw)
	}
	if len(dc.Comparators) > 0 {
		matched, merr := dc.MatchesVersion(dep.Version)
		if merr != nil {
			return fmt.Errorf("cannot enable %s: dependency %s version check failed: %w", c.rootPkgID, dc.Raw, merr)
		}
		if !matched {
			return fmt.Errorf("cannot enable %s: installed dependency %s@%s does not satisfy %s", c.rootPkgID, dc.PackageID, dep.Version, dc.RangeString())
		}
	}
	if dep.Status == "disabled" {
		return c.collect(dc.PackageID)
	}
	return nil
}

func (c *enableDepCollector) collect(id string) error {
	if c.enablingSet[id] || c.visiting[id] {
		return nil
	}
	cur, exists := c.lock.Packages[id]
	if !exists {
		return fmt.Errorf("cannot enable %s: required package %s is not installed", c.rootPkgID, id)
	}
	c.visiting[id] = true

	// 1. Validate persisted LockedPackage.Requires (direct SemVer constraints + slot:*)
	for _, rawReq := range cur.Requires {
		dc, rerr := ParseDepConstraint(rawReq, true)
		if rerr != nil {
			continue
		}
		if dc.IsSlot {
			if err := c.collectSlotDep(id, dc.Slot); err != nil {
				return err
			}
			continue
		}
		if err := c.collectPackageDep(dc); err != nil {
			return err
		}
	}

	// 2. Legacy lockfiles without persisted Requires: fall back to reverse RequiredBy links
	for _, otherID := range c.allLockIDs {
		other := c.lock.Packages[otherID]
		if otherID == id || other.Status != "disabled" || !containsStr(other.RequiredBy, id) {
			continue
		}
		if err := c.collect(otherID); err != nil {
			return err
		}
	}
	c.visiting[id] = false
	c.enablingSet[id] = true
	c.toEnable = append(c.toEnable, id)
	return nil
}

func resolveEnableSlotConflicts(lock Lockfile, allLockIDs, toEnable []string, enablingSet map[string]bool, plan *ChangePlan) (map[string]bool, error) {
	requestedSlots := make(map[string]string)
	for _, id := range toEnable {
		for _, slot := range lock.Packages[id].Provides {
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
		for _, otherID := range allLockIDs {
			other := lock.Packages[otherID]
			if enablingSet[otherID] || other.Status != "enabled" || disabledSet[otherID] || !containsStr(other.Provides, slot) {
				continue
			}
			disabledSet[otherID] = true
			plan.Actions = append(plan.Actions, ChangeAction{
				Kind:      "disable",
				PackageID: otherID,
				Version:   other.Version,
				Reason:    "slot-conflict",
				Slot:      slot,
			})
			plan.Warnings = append(plan.Warnings, fmt.Sprintf("槽位 %s 互斥：启用 %s 将安全停用现有 %s（保留其 script-opts 配置）", slot, incomingID, otherID))
		}
	}
	if err := checkDisabledDependents(lock, disabledSet, requestedSlots); err != nil {
		return nil, err
	}
	return disabledSet, nil
}

func checkPostTogglePkgInvariants(pkgID, curID string, cur LockedPackage, postActive map[string]LockedPackage, postActiveSlots map[string]bool) error {
	for _, rawConf := range cur.Conflicts {
		dc, cerr := ParseDepConstraint(rawConf, false)
		if cerr != nil {
			continue
		}
		if other, exists := postActive[dc.PackageID]; exists && dc.PackageID != curID {
			if matched, merr := dc.MatchesVersion(other.Version); merr == nil && matched {
				return fmt.Errorf("cannot enable %s: conflicts with enabled package %s (%s)", pkgID, dc.PackageID, other.Version)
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
				return fmt.Errorf("cannot enable %s: %s requires %s which has no enabled provider", pkgID, curID, dc.Slot)
			}
			continue
		}
		dep, exists := postActive[dc.PackageID]
		if !exists {
			return fmt.Errorf("cannot enable %s: %s requires %s which would not be enabled", pkgID, curID, dc.Raw)
		}
		if len(dc.Comparators) > 0 {
			matched, merr := dc.MatchesVersion(dep.Version)
			if merr != nil || !matched {
				return fmt.Errorf("cannot enable %s: %s requires %s, incompatible with %s@%s", pkgID, curID, dc.Raw, dc.PackageID, dep.Version)
			}
		}
	}
	return nil
}

func validatePostToggleInvariants(lock Lockfile, pkgID string, allLockIDs []string, disabledSet, enablingSet map[string]bool) error {
	postActive := make(map[string]LockedPackage)
	postActiveSlots := make(map[string]bool)
	for _, id := range allLockIDs {
		cur := lock.Packages[id]
		if (cur.Status == "enabled" && !disabledSet[id]) || enablingSet[id] {
			postActive[id] = cur
			for _, sl := range cur.Provides {
				postActiveSlots[sl] = true
			}
		}
	}
	postActiveIDs := make([]string, 0, len(postActive))
	for id := range postActive {
		postActiveIDs = append(postActiveIDs, id)
	}
	sort.Strings(postActiveIDs)
	for _, id := range postActiveIDs {
		if err := checkPostTogglePkgInvariants(pkgID, id, postActive[id], postActive, postActiveSlots); err != nil {
			return err
		}
	}
	return nil
}

func planEnablePackage(lock Lockfile, pkgID string, pc PlanContext) (ChangePlan, error) {
	allLockIDs := sortedLockKeys(lock)
	collector := &enableDepCollector{
		lock:        lock,
		rootPkgID:   pkgID,
		allLockIDs:  allLockIDs,
		enablingSet: make(map[string]bool),
		visiting:    make(map[string]bool),
	}
	if err := collector.collect(pkgID); err != nil {
		return ChangePlan{}, err
	}

	plan := ChangePlan{}
	disabledSet, err := resolveEnableSlotConflicts(lock, allLockIDs, collector.toEnable, collector.enablingSet, &plan)
	if err != nil {
		return ChangePlan{}, err
	}
	if err := validatePostToggleInvariants(lock, pkgID, allLockIDs, disabledSet, collector.enablingSet); err != nil {
		return ChangePlan{}, err
	}

	for _, id := range collector.toEnable {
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
		return planDisablePackage(lock, pkgID, lp)
	}
	return planEnablePackage(lock, pkgID, pc)
}

func isDependentStillBrokenBySlotSwap(dep, lp LockedPackage, lockedID string, requestedSlots map[string]string) bool {
	if len(dep.Requires) == 0 || len(requestedSlots) == 0 {
		return true
	}
	for _, rawReq := range dep.Requires {
		dc, rerr := ParseDepConstraint(rawReq, true)
		if rerr != nil {
			continue
		}
		if !dc.IsSlot && dc.PackageID == lockedID {
			return true
		}
		if dc.IsSlot && containsStr(lp.Provides, dc.Slot) && requestedSlots[dc.Slot] == "" {
			return true
		}
	}
	return false
}

func checkDisabledDependents(lock Lockfile, disabledSet map[string]bool, requestedSlots map[string]string) error {
	ids := make([]string, 0, len(disabledSet))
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
			if isDependentStillBrokenBySlotSwap(dep, lp, lockedID, requestedSlots) {
				activeDeps = append(activeDeps, req)
			}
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
	ids := make([]string, 0, len(state))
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

func detectMpvPatchConflicts(pkgs []simPkgConfig) []string {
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
	pKeys := make([]string, 0, len(patchOwners))
	for k := range patchOwners {
		pKeys = append(pKeys, k)
	}
	sort.Strings(pKeys)
	var warnings []string
	for _, k := range pKeys {
		owners := patchOwners[k]
		if len(owners) < 2 {
			continue
		}
		first := owners[0].val
		conflict := false
		parts := make([]string, 0, len(owners))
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
	return warnings
}

func detectKeybindingConflicts(pkgs []simPkgConfig, userKeys map[string]string, kb KeybindingsStore) []string {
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
	bKeys := make([]string, 0, len(keyOwners))
	for nk := range keyOwners {
		bKeys = append(bKeys, nk)
	}
	sort.Strings(bKeys)
	var warnings []string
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

func detectConfigAndBindingConflicts(pkgs []simPkgConfig, userKeys map[string]string, kb KeybindingsStore) []string {
	warnings := detectMpvPatchConflicts(pkgs)
	return append(warnings, detectKeybindingConflicts(pkgs, userKeys, kb)...)
}
