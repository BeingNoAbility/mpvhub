package registry

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

const ShaderPresetsRelPath = ".mpvhub/shader-presets.json"

var reValidPresetID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// ShaderPresetsStore persists user active shader preset choices at ~~/.mpvhub/shader-presets.json,
// separate from lockfile.json so plugin upgrades preserve user choices while uninstalls clean them up.
// Value is either "off" (bypass all shaders for this package) or a declared preset ID (or "default" for simple packs).
type ShaderPresetsStore struct {
	Version int               `json:"version"`
	Active  map[string]string `json:"active"`
}

func ShaderPresetsPath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, filepath.FromSlash(ShaderPresetsRelPath))
}

// LoadShaderPresets reads ~~/.mpvhub/shader-presets.json, returning an empty store when absent or invalid.
func LoadShaderPresets(mpvConfigDir string) ShaderPresetsStore {
	st := ShaderPresetsStore{
		Version: 1,
		Active:  make(map[string]string),
	}
	if strings.TrimSpace(mpvConfigDir) == "" {
		return st
	}
	raw, err := os.ReadFile(ShaderPresetsPath(mpvConfigDir))
	if err != nil {
		return st
	}
	_ = json.Unmarshal(raw, &st)
	if st.Version == 0 {
		st.Version = 1
	}
	if st.Active == nil {
		st.Active = make(map[string]string)
	}
	return st
}

// ValidateAndNormalizeShaderPresets validates package IDs and preset IDs cleanly.
func ValidateAndNormalizeShaderPresets(in ShaderPresetsStore) (ShaderPresetsStore, error) {
	out := ShaderPresetsStore{
		Version: 1,
		Active:  make(map[string]string),
	}
	for pkgID, presetID := range in.Active {
		pid := strings.TrimSpace(pkgID)
		if !reValidPkgID.MatchString(pid) {
			return out, fmt.Errorf("invalid package id in shader-presets.json: %q", pkgID)
		}
		pr := strings.TrimSpace(presetID)
		if pr == "" {
			continue
		}
		if pr != "off" && !reValidPresetID.MatchString(pr) {
			return out, fmt.Errorf("invalid shader preset id %q for %s", pr, pid)
		}
		out.Active[pid] = pr
	}
	return out, nil
}

// SaveShaderPresets atomically persists ~~/.mpvhub/shader-presets.json.
func SaveShaderPresets(mpvConfigDir string, st ShaderPresetsStore) error {
	norm, err := ValidateAndNormalizeShaderPresets(st)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(norm, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(ShaderPresetsPath(mpvConfigDir), append(raw, '\n'))
	return err
}

// IntersectShaderWhen intersects two optional 1D height intervals.
// Returns (nil, true) when both are nil; returns (nil, false) when the intersection is empty.
func IntersectShaderWhen(a, b *mpvconf.ShaderWhen) (*mpvconf.ShaderWhen, bool) {
	if a == nil && b == nil {
		return nil, true
	}
	lo := 0
	hi := 0
	if a != nil {
		if a.MinHeight > lo {
			lo = a.MinHeight
		}
		if a.MaxHeight > 0 && (hi == 0 || a.MaxHeight < hi) {
			hi = a.MaxHeight
		}
	}
	if b != nil {
		if b.MinHeight > lo {
			lo = b.MinHeight
		}
		if b.MaxHeight > 0 && (hi == 0 || b.MaxHeight < hi) {
			hi = b.MaxHeight
		}
	}
	if lo > 0 && hi > 0 && lo > hi {
		return nil, false
	}
	if lo == 0 && hi == 0 {
		return nil, true
	}
	return &mpvconf.ShaderWhen{MinHeight: lo, MaxHeight: hi}, true
}

// DefaultShaderPresetID returns the default preset ID for a package with ShaderPresets,
// or "default" for a simple package with flat Shaders, or "" if it has no shaders.
func DefaultShaderPresetID(shaders []mpvconf.ShaderEntry, presets []mpvconf.ShaderPreset) string {
	if len(presets) > 0 {
		for _, pr := range presets {
			if pr.Default {
				return pr.ID
			}
		}
		return presets[0].ID
	}
	if len(shaders) > 0 {
		return "default"
	}
	return ""
}

// EffectiveShadersForPackage resolves the active shader list and active preset ID for one LockedPackage,
// honoring ~~/.mpvhub/shader-presets.json (including the built-in "off" bypass state) and intersecting
// preset-level When with per-shader When.
func EffectiveShadersForPackage(lp LockedPackage, store ShaderPresetsStore) ([]mpvconf.ShaderEntry, string) {
	if len(lp.Shaders) == 0 && len(lp.ShaderPresets) == 0 {
		return nil, ""
	}
	chosen := strings.TrimSpace(store.Active[lp.ID])
	if chosen == "off" {
		return nil, "off"
	}
	if len(lp.ShaderPresets) > 0 {
		var selected *mpvconf.ShaderPreset
		if chosen != "" {
			for i := range lp.ShaderPresets {
				if lp.ShaderPresets[i].ID == chosen {
					selected = &lp.ShaderPresets[i]
					break
				}
			}
		}
		if selected == nil {
			for i := range lp.ShaderPresets {
				if lp.ShaderPresets[i].Default {
					selected = &lp.ShaderPresets[i]
					break
				}
			}
		}
		if selected == nil {
			selected = &lp.ShaderPresets[0]
		}
		out := make([]mpvconf.ShaderEntry, 0, len(selected.Shaders))
		for _, sh := range selected.Shaders {
			mergedWhen, ok := IntersectShaderWhen(selected.When, sh.When)
			if !ok {
				continue
			}
			cp := sh
			cp.When = mergedWhen
			out = append(out, cp)
		}
		return out, selected.ID
	}
	return append([]mpvconf.ShaderEntry(nil), lp.Shaders...), "default"
}

// ResolveEffectiveOSManifest applies pkg.OSOverrides[goos] deterministically on the server side:
//   - systemDeps: full replace when override is non-nil (even empty slice [])
//   - mpvConfPatches: shallow merge over base map
//   - inputBindings: merge by normalizedCommand (inheriting comment/mode/l10n; disabled:true drops binding; new commands append)
func ResolveEffectiveOSManifest(pkg PackageManifest, goos string) (sysDeps []string, patches map[string]string, bindings []mpvconf.InputBinding) {
	sysDeps = append([]string(nil), pkg.SystemDeps...)
	if len(pkg.MpvConfPatches) > 0 {
		patches = make(map[string]string, len(pkg.MpvConfPatches))
		for k, v := range pkg.MpvConfPatches {
			patches[k] = v
		}
	}
	bindings = append([]mpvconf.InputBinding(nil), pkg.InputBindings...)

	ov, hasOv := pkg.OSOverrides[goos]
	if !hasOv {
		return sysDeps, patches, bindings
	}
	if ov.SystemDeps != nil {
		sysDeps = append([]string(nil), (*ov.SystemDeps)...)
	}
	if len(ov.MpvConfPatches) > 0 {
		if patches == nil {
			patches = make(map[string]string, len(ov.MpvConfPatches))
		}
		for k, v := range ov.MpvConfPatches {
			patches[k] = v
		}
	}
	if len(ov.InputBindings) > 0 {
		bindings = mergeOSInputBindings(bindings, ov.InputBindings)
	}
	return sysDeps, patches, bindings
}

func mergeOSInputBindings(base, overrides []mpvconf.InputBinding) []mpvconf.InputBinding {
	byNorm := make(map[string]int, len(base))
	for i, b := range base {
		byNorm[mpvconf.NormalizeBindingCommand(b.Command)] = i
	}
	dropped := make(map[int]bool)
	var appended []mpvconf.InputBinding
	for _, ob := range overrides {
		nc := mpvconf.NormalizeBindingCommand(ob.Command)
		idx, exists := byNorm[nc]
		if !exists {
			if !ob.Disabled {
				appended = append(appended, ob)
			}
			continue
		}
		if ob.Disabled {
			dropped[idx] = true
			continue
		}
		base[idx] = applyOSInputBindingOverride(base[idx], ob)
	}
	merged := make([]mpvconf.InputBinding, 0, len(base)+len(appended))
	for i, b := range base {
		if !dropped[i] {
			merged = append(merged, b)
		}
	}
	return append(merged, appended...)
}

func applyOSInputBindingOverride(cur, ob mpvconf.InputBinding) mpvconf.InputBinding {
	if key := strings.TrimSpace(ob.Key); key != "" {
		cur.Key = key
	}
	if mode := strings.TrimSpace(ob.Mode); mode != "" {
		cur.Mode = mode
	}
	if strings.TrimSpace(ob.Comment) != "" {
		cur.Comment = ob.Comment
	}
	if len(ob.L10n) > 0 {
		cur.L10n = ob.L10n
	}
	return cur
}
