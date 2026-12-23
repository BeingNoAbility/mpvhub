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

// BindingConflict describes a conflict between a binding's key and either another plugin or user input.conf.
type BindingConflict struct {
	Source  string `json:"source"` // "plugin" | "user-input-conf"
	Owner   string `json:"owner"`  // pluginId or "input.conf"
	Key     string `json:"key"`
	Command string `json:"command,omitempty"`
}

// ResolvedPluginBinding is the Studio-facing view of one managed plugin binding merged with overrides.
type ResolvedPluginBinding struct {
	PluginID     string                              `json:"pluginId"`
	Command      string                              `json:"command"`
	DefaultKey   string                              `json:"defaultKey"`
	EffectiveKey string                              `json:"effectiveKey"`
	Disabled     bool                                `json:"disabled"`
	Overridden   bool                                `json:"overridden"`
	Mode         string                              `json:"mode"` // "press" | "hold"
	Comment      string                              `json:"comment,omitempty"`
	L10n         map[string]mpvconf.InputBindingL10n `json:"l10n,omitempty"`
	Conflicts    []BindingConflict                   `json:"conflicts,omitempty"`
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

// BuildOccupiedKeysMap returns a map of normalized key token -> all existing bindings across
// enabled plugins (excluding excludePkgID when non-empty) and hand-written user input.conf entries.
func BuildOccupiedKeysMap(lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string, excludePkgID string) map[string][]BindingConflict {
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

// ResolvePackageBindings returns resolved bindings (with current effective key, override flag, and conflicts)
// for a single installed package.
func ResolvePackageBindings(pkgID string, lf Lockfile, kb KeybindingsStore, userInputKeys map[string]string) ([]ResolvedPluginBinding, map[string][]BindingConflict) {
	lp, ok := lf.Packages[pkgID]
	occ := BuildOccupiedKeysMap(lf, kb, userInputKeys, pkgID)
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
