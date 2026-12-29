package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

const KeybindingsRelPath = ".mpvhub/keybindings.json"

// KeybindingOverride stores one user key customization for a managed plugin command.
// Overrides are keyed by stable (pluginId, normalizedCommand) and can ONLY change the
// bound key or disable the binding — never rewrite the underlying mpv command.
type KeybindingOverride struct {
	Key      string `json:"key,omitempty"`
	Disabled bool   `json:"disabled,omitempty"`
}

// KeybindingsStore persists user per-plugin hotkey overrides at ~~/.mpvhub/keybindings.json
// separately from lockfile.json so plugin upgrades, disables, and re-enables preserve customizations.
type KeybindingsStore struct {
	Version   int                                      `json:"version"`
	Overrides map[string]map[string]KeybindingOverride `json:"overrides"`
}

// BindingConflict describes a conflict between a binding's key and another plugin, a script-opt keybinding, or user input.conf.
type BindingConflict struct {
	Source  string `json:"source"` // "plugin" | "script-opt" | "user-input-conf"
	Owner   string `json:"owner"`  // pluginId or "input.conf"
	Key     string `json:"key"`
	Command string `json:"command,omitempty"`
}

// ResolvedPluginBinding is the Studio-facing view of one managed plugin binding (or script-opt keybinding) merged with overrides.
type ResolvedPluginBinding struct {
	PluginID       string                              `json:"pluginId"`
	Source         string                              `json:"source,omitempty"` // "input-binding" (default) | "script-opt"
	OptionKey      string                              `json:"optionKey,omitempty"`
	ScriptOptsName string                              `json:"scriptOptsName,omitempty"`
	Command        string                              `json:"command"`
	DefaultKey     string                              `json:"defaultKey"`
	EffectiveKey   string                              `json:"effectiveKey"`
	Disabled       bool                                `json:"disabled"`
	Overridden     bool                                `json:"overridden"`
	Mode           string                              `json:"mode"` // "press" | "hold"
	Comment        string                              `json:"comment,omitempty"`
	L10n           map[string]mpvconf.InputBindingL10n `json:"l10n,omitempty"`
	Conflicts      []BindingConflict                   `json:"conflicts,omitempty"`
}

func KeybindingsPath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, filepath.FromSlash(KeybindingsRelPath))
}

// LoadKeybindings reads ~~/.mpvhub/keybindings.json, returning an empty store when absent or invalid.
func LoadKeybindings(mpvConfigDir string) KeybindingsStore {
	kb := KeybindingsStore{
		Version:   1,
		Overrides: make(map[string]map[string]KeybindingOverride),
	}
	if strings.TrimSpace(mpvConfigDir) == "" {
		return kb
	}
	raw, err := os.ReadFile(KeybindingsPath(mpvConfigDir))
	if err != nil {
		return kb
	}
	_ = json.Unmarshal(raw, &kb)
	if kb.Version == 0 {
		kb.Version = 1
	}
	if kb.Overrides == nil {
		kb.Overrides = make(map[string]map[string]KeybindingOverride)
	}
	return kb
}

// ValidateAndNormalizeKeybindings cleans and validates a KeybindingsStore, pruning empty maps.
func ValidateAndNormalizeKeybindings(in KeybindingsStore) (KeybindingsStore, error) {
	out := KeybindingsStore{
		Version:   1,
		Overrides: make(map[string]map[string]KeybindingOverride),
	}
	for pkgID, byCmd := range in.Overrides {
		pid := strings.TrimSpace(pkgID)
		if !reValidPkgID.MatchString(pid) {
			return out, fmt.Errorf("invalid package id in keybindings.json: %q", pkgID)
		}
		cleanCmds := make(map[string]KeybindingOverride)
		for rawCmd, ov := range byCmd {
			cmd := mpvconf.NormalizeBindingCommand(rawCmd)
			if cmd == "" || hasControlChar(cmd) {
				return out, fmt.Errorf("invalid command key in keybindings.json for %s", pid)
			}
			k := strings.TrimSpace(ov.Key)
			if ov.Disabled {
				cleanCmds[cmd] = KeybindingOverride{Disabled: true}
				continue
			}
			if k == "" {
				continue
			}
			if !mpvconf.IsValidManagedKey(k) {
				return out, fmt.Errorf("invalid hotkey %q for %s (%s)", k, pid, cmd)
			}
			cleanCmds[cmd] = KeybindingOverride{Key: k, Disabled: false}
		}
		if len(cleanCmds) > 0 {
			out.Overrides[pid] = cleanCmds
		}
	}
	return out, nil
}

// SaveKeybindings atomically persists ~~/.mpvhub/keybindings.json (deleting or writing empty overrides cleanly).
func SaveKeybindings(mpvConfigDir string, kb KeybindingsStore) error {
	norm, err := ValidateAndNormalizeKeybindings(kb)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(KeybindingsPath(mpvConfigDir), append(raw, '\n'))
	return err
}

// EffectiveBindingsForPackage merges a package's declared InputBindings with user overrides from kb.
// Disabled bindings are omitted; overridden bindings replace only Key while keeping Command & Comment intact.
func EffectiveBindingsForPackage(pkgID string, base []mpvconf.InputBinding, kb KeybindingsStore) []mpvconf.InputBinding {
	pkgOv := kb.Overrides[pkgID]
	out := make([]mpvconf.InputBinding, 0, len(base))
	for _, b := range base {
		b.PluginID = pkgID
		normCmd := mpvconf.NormalizeBindingCommand(b.Command)
		if ov, exists := pkgOv[normCmd]; exists {
			if ov.Disabled {
				continue
			}
			if strings.TrimSpace(ov.Key) != "" {
				b.Key = strings.TrimSpace(ov.Key)
			}
		}
		out = append(out, b)
	}
	return out
}

func readScriptOptDiskValues(mpvConfigDir, optName string) map[string]string {
	diskVals := make(map[string]string)
	if optName == "" || mpvConfigDir == "" || !reSafeScriptOptName.MatchString(optName) || strings.Contains(optName, "..") {
		return diskVals
	}
	raw, err := os.ReadFile(filepath.Join(mpvConfigDir, "script-opts", optName+".conf")) //nolint:gosec // G304: optName validated against reSafeScriptOptName without path traversal
	if err != nil || len(raw) == 0 {
		return diskVals
	}
	for _, tf := range ParseTemplateConf(raw) {
		diskVals[tf.Key] = tf.Value
	}
	return diskVals
}

func optionFieldL10nToBindingL10n(src map[string]OptionL10n) map[string]mpvconf.InputBindingL10n {
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]mpvconf.InputBindingL10n, len(src))
	for lang, loc := range src {
		if loc.Label != "" {
			out[lang] = mpvconf.InputBindingL10n{Comment: loc.Label}
		}
	}
	return out
}

func collectPackageScriptOptKeybindings(mpvConfigDir, id string, lp LockedPackage) []ResolvedPluginBinding {
	if lp.Status != "enabled" || len(lp.OptionsSchema) == 0 {
		return nil
	}
	var kbFields []OptionSchemaField
	for _, f := range lp.OptionsSchema {
		if f.Type == "keybinding" {
			kbFields = append(kbFields, f)
		}
	}
	if len(kbFields) == 0 {
		return nil
	}
	optName := strings.TrimSpace(lp.ScriptOptsName)
	diskVals := readScriptOptDiskValues(mpvConfigDir, optName)
	out := make([]ResolvedPluginBinding, 0, len(kbFields))
	for _, f := range kbFields {
		effKey := strings.TrimSpace(f.Default)
		if v, exists := diskVals[f.Key]; exists {
			effKey = strings.TrimSpace(v)
		}
		out = append(out, ResolvedPluginBinding{
			PluginID:       id,
			Source:         "script-opt",
			OptionKey:      f.Key,
			ScriptOptsName: optName,
			Command:        "script-opts:" + f.Key,
			DefaultKey:     strings.TrimSpace(f.Default),
			EffectiveKey:   effKey,
			Disabled:       effKey == "",
			Overridden:     mpvconf.NormalizeKeyToken(effKey) != mpvconf.NormalizeKeyToken(f.Default),
			Mode:           "press",
			Comment:        f.Label,
			L10n:           optionFieldL10nToBindingL10n(f.L10n),
		})
	}
	return out
}

// CollectScriptOptKeybindings reads active type:"keybinding" fields across all enabled packages
// (reading current disk script-opts/<name>.conf with fallback to OptionsSchema.Default) so dual-track
// hotkeys participate bidirectionally in global conflict detection!
func CollectScriptOptKeybindings(mpvConfigDir string, lf Lockfile) []ResolvedPluginBinding {
	var ids []string
	for id := range lf.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var out []ResolvedPluginBinding
	for _, id := range ids {
		out = append(out, collectPackageScriptOptKeybindings(mpvConfigDir, id, lf.Packages[id])...)
	}
	return out
}

// BuildOccupiedKeysMap returns a map of normalized key token -> all existing bindings across
// enabled plugins (excluding excludePkgID when non-empty) and hand-written user input.conf entries.
func BuildOccupiedKeysMap(lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string, excludePkgID string) map[string][]BindingConflict {
	return BuildOccupiedKeysMapWithConfigDir("", lf, kb, userInputKeys, excludePkgID)
}

// BuildOccupiedKeysMapWithConfigDir includes both managed inputBindings AND type:"keybinding" script-opts entries.
func BuildOccupiedKeysMapWithConfigDir(mpvConfigDir string, lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string, excludePkgID string) map[string][]BindingConflict {
	occ := make(map[string][]BindingConflict)
	var ids []string
	for id := range lf.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if id == excludePkgID {
			continue
		}
		lp := lf.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		for _, b := range EffectiveBindingsForPackage(id, lp.InputBindings, kb) {
			nk := mpvconf.NormalizeKeyToken(b.Key)
			if nk == "" {
				continue
			}
			occ[nk] = append(occ[nk], BindingConflict{
				Source:  "plugin",
				Owner:   id,
				Key:     b.Key,
				Command: mpvconf.NormalizeBindingCommand(b.Command),
			})
		}
	}
	for _, sb := range CollectScriptOptKeybindings(mpvConfigDir, lf) {
		if sb.PluginID == excludePkgID || sb.Disabled || sb.EffectiveKey == "" {
			continue
		}
		nk := mpvconf.NormalizeKeyToken(sb.EffectiveKey)
		if nk == "" {
			continue
		}
		occ[nk] = append(occ[nk], BindingConflict{
			Source:  "script-opt",
			Owner:   sb.PluginID,
			Key:     sb.EffectiveKey,
			Command: sb.Command,
		})
	}
	var uKeys []string
	for k := range userInputKeys {
		uKeys = append(uKeys, k)
	}
	sort.Strings(uKeys)
	for _, k := range uKeys {
		nk := mpvconf.NormalizeKeyToken(k)
		if nk == "" {
			continue
		}
		occ[nk] = append(occ[nk], BindingConflict{
			Source:  "user-input-conf",
			Owner:   "input.conf",
			Key:     k,
			Command: userInputKeys[k],
		})
	}
	return occ
}

// ResolveGlobalKeybindings returns the unified list of ALL enabled plugin bindings (both managed inputBindings
// and type:"keybinding" script-opts entries) with full cross-plugin, cross-track, and user input.conf conflict annotations.
func ResolveGlobalKeybindings(mpvConfigDir string, lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string) ([]ResolvedPluginBinding, map[string][]BindingConflict) {
	occ := BuildOccupiedKeysMapWithConfigDir(mpvConfigDir, lf, kb, userInputKeys, "")
	var ids []string
	for id := range lf.Packages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var all []ResolvedPluginBinding
	for _, id := range ids {
		lp := lf.Packages[id]
		if lp.Status != "enabled" {
			continue
		}
		pkgOv := kb.Overrides[id]
		for _, b := range lp.InputBindings {
			normCmd := mpvconf.NormalizeBindingCommand(b.Command)
			effKey := strings.TrimSpace(b.Key)
			disabled := false
			overridden := false
			if ov, exists := pkgOv[normCmd]; exists {
				if ov.Disabled {
					disabled = true
					effKey = ""
					overridden = true
				} else if strings.TrimSpace(ov.Key) != "" {
					effKey = strings.TrimSpace(ov.Key)
					overridden = mpvconf.NormalizeKeyToken(effKey) != mpvconf.NormalizeKeyToken(b.Key)
				}
			}
			mode := b.Mode
			if mode == "" {
				mode = "press"
			}
			all = append(all, ResolvedPluginBinding{
				PluginID:     id,
				Source:       "input-binding",
				Command:      normCmd,
				DefaultKey:   strings.TrimSpace(b.Key),
				EffectiveKey: effKey,
				Disabled:     disabled,
				Overridden:   overridden,
				Mode:         mode,
				Comment:      b.Comment,
				L10n:         b.L10n,
			})
		}
	}
	all = append(all, CollectScriptOptKeybindings(mpvConfigDir, lf)...)

	for i := range all {
		if all[i].Disabled || all[i].EffectiveKey == "" {
			continue
		}
		nk := mpvconf.NormalizeKeyToken(all[i].EffectiveKey)
		for _, hit := range occ[nk] {
			if hit.Owner == all[i].PluginID && hit.Command == all[i].Command {
				continue
			}
			all[i].Conflicts = append(all[i].Conflicts, hit)
		}
	}
	return all, occ
}

// ResolvePackageBindings returns resolved bindings (with current effective key, override flag, and conflicts)
// for a single installed package, including disk-backed Track B script-opts keybindings when mpvConfigDir is set.
func ResolvePackageBindings(mpvConfigDir, pkgID string, lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string) ([]ResolvedPluginBinding, map[string][]BindingConflict) {
	lp, ok := lf.Packages[pkgID]
	occ := BuildOccupiedKeysMapWithConfigDir(mpvConfigDir, lf, kb, userInputKeys, pkgID)
	if !ok {
		return nil, occ
	}
	pkgOv := kb.Overrides[pkgID]
	out := make([]ResolvedPluginBinding, 0, len(lp.InputBindings))
	// Track intra-package key usage too so user overrides colliding within the same plugin are flagged.
	intraOcc := make(map[string][]string)
	for _, b := range lp.InputBindings {
		normCmd := mpvconf.NormalizeBindingCommand(b.Command)
		effKey := strings.TrimSpace(b.Key)
		disabled := false
		overridden := false
		if ov, exists := pkgOv[normCmd]; exists {
			if ov.Disabled {
				disabled = true
				effKey = ""
				overridden = true
			} else if strings.TrimSpace(ov.Key) != "" {
				effKey = strings.TrimSpace(ov.Key)
				overridden = mpvconf.NormalizeKeyToken(effKey) != mpvconf.NormalizeKeyToken(b.Key)
			}
		}
		mode := b.Mode
		if mode == "" {
			mode = "press"
		}
		if !disabled && effKey != "" {
			nk := mpvconf.NormalizeKeyToken(effKey)
			intraOcc[nk] = append(intraOcc[nk], normCmd)
		}
		out = append(out, ResolvedPluginBinding{
			PluginID:     pkgID,
			Command:      normCmd,
			DefaultKey:   strings.TrimSpace(b.Key),
			EffectiveKey: effKey,
			Disabled:     disabled,
			Overridden:   overridden,
			Mode:         mode,
			Comment:      b.Comment,
			L10n:         b.L10n,
		})
	}
	for i := range out {
		if out[i].Disabled || out[i].EffectiveKey == "" {
			continue
		}
		nk := mpvconf.NormalizeKeyToken(out[i].EffectiveKey)
		if hits := occ[nk]; len(hits) > 0 {
			out[i].Conflicts = append(out[i].Conflicts, hits...)
		}
		for _, otherCmd := range intraOcc[nk] {
			if otherCmd != out[i].Command {
				out[i].Conflicts = append(out[i].Conflicts, BindingConflict{
					Source:  "plugin",
					Owner:   pkgID,
					Key:     out[i].EffectiveKey,
					Command: otherCmd,
				})
			}
		}
	}
	return out, occ
}
