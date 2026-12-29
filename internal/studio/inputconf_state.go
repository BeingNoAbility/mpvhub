package studio

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

const defaultBridgeOpenKey = "Ctrl+,"

// ManagedBindingItem represents a Track A managed plugin binding or Track B script-opts keybinding.
type ManagedBindingItem struct {
	PluginID       string                              `json:"pluginId,omitempty"`
	Owner          string                              `json:"owner,omitempty"`
	Source         string                              `json:"source,omitempty"`
	OptionKey      string                              `json:"optionKey,omitempty"`
	ScriptOptsName string                              `json:"scriptOptsName,omitempty"`
	LineNo         int                                 `json:"lineNo,omitempty"`
	Section        string                              `json:"section,omitempty"`
	Key            string                              `json:"key,omitempty"`
	NormKey        string                              `json:"normKey,omitempty"`
	DefaultKey     string                              `json:"defaultKey,omitempty"`
	EffectiveKey   string                              `json:"effectiveKey,omitempty"`
	Command        string                              `json:"command"`
	Disabled       bool                                `json:"disabled,omitempty"`
	Overridden     bool                                `json:"overridden,omitempty"`
	Mode           string                              `json:"mode,omitempty"`
	Comment        string                              `json:"comment,omitempty"`
	L10n           map[string]mpvconf.InputBindingL10n `json:"l10n,omitempty"`
}

// HostBridgeBinding describes the optional mpvhub.lua host bridge hotkey from script-opts/mpvhub.conf.
type HostBridgeBinding struct {
	Installed  bool   `json:"installed"`
	Key        string `json:"key,omitempty"`
	OpenKey    string `json:"openKey,omitempty"`
	DefaultKey string `json:"defaultKey,omitempty"`
	Command    string `json:"command,omitempty"`
	ConfPath   string `json:"confPath,omitempty"`
	ScriptPath string `json:"scriptPath,omitempty"`
}

// PluginBindingTarget represents a selectable command target for the custom binding composer.
type PluginBindingTarget struct {
	ID         string                              `json:"id,omitempty"`
	Source     string                              `json:"source,omitempty"`
	PluginID   string                              `json:"pluginId,omitempty"`
	Owner      string                              `json:"owner,omitempty"`
	Command    string                              `json:"command"`
	DefaultKey string                              `json:"defaultKey,omitempty"`
	Mode       string                              `json:"mode,omitempty"`
	Label      string                              `json:"label,omitempty"`
	LabelEN    string                              `json:"labelEn,omitempty"`
	LabelZH    string                              `json:"labelZh,omitempty"`
	Comment    string                              `json:"comment,omitempty"`
	L10n       map[string]mpvconf.InputBindingL10n `json:"l10n,omitempty"`
}

// AttachedWindowInfo exposes lightweight live mpv window metadata for the Live Bindings Inspector.
type AttachedWindowInfo struct {
	WindowID     string `json:"windowId"`
	InstanceID   string `json:"instanceId"`
	DisplayName  string `json:"displayName"`
	MediaTitle   string `json:"mediaTitle,omitempty"`
	MpvPID       int    `json:"mpvPid,omitempty"`
	MpvConfigDir string `json:"mpvConfigDir,omitempty"`
}

type anchorLineRecord struct {
	line  inputconf.Line
	owner string
	used  bool
}

var builtinScriptBindingTargets = []PluginBindingTarget{
	{ID: "mpv:stats/display-stats", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding stats/display-stats", DefaultKey: "i", Mode: "press", LabelEN: "Stats Overlay (Temporary)", LabelZH: "统计信息面板（临时显示）"},
	{ID: "mpv:stats/display-stats-toggle", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding stats/display-stats-toggle", DefaultKey: "I", Mode: "press", LabelEN: "Stats Overlay (Toggle)", LabelZH: "统计信息面板（常驻切换）"},
	{ID: "mpv:console/enable", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding console/enable", DefaultKey: "`", Mode: "press", LabelEN: "mpv Interactive Console", LabelZH: "mpv 交互控制台"},
	{ID: "mpv:select/select-track", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding select/select-track", Mode: "press", LabelEN: "Select Track Menu", LabelZH: "音轨 / 字幕选择菜单"},
	{ID: "mpv:select/select-playlist", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding select/select-playlist", Mode: "press", LabelEN: "Select Playlist Menu", LabelZH: "播放列表选择菜单"},
	{ID: "mpv:positioning/drag-to-pan", Source: "mpv-builtin", Owner: "mpv", Command: "script-binding positioning/drag-to-pan", Mode: "press", LabelEN: "Drag to Pan Video", LabelZH: "拖拽平移画面"},
}

func extractAnchorLines(doc inputconf.Document) []anchorLineRecord {
	var out []anchorLineRecord
	curOwner := ""
	for _, l := range doc.Lines {
		switch {
		case l.Kind == inputconf.LineAnchorBegin:
			curOwner = ""
		case !l.InsideAnchor:
		case l.Kind == inputconf.LineComment:
			if trim := strings.TrimSpace(l.Raw); strings.HasPrefix(trim, "# --- Plugin: ") && strings.HasSuffix(trim, " ---") {
				curOwner = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trim, "# --- Plugin: "), " ---"))
			}
		case l.Kind == inputconf.LineBinding:
			out = append(out, anchorLineRecord{line: l, owner: curOwner})
		}
	}
	return out
}

func matchAnchorLine(anchors []anchorLineRecord, pluginID, effKey, cmd string) (int, string) {
	nk, normCmd := inputconf.NormalizeKeyToken(effKey), mpvconf.NormalizeBindingCommand(cmd)
	for i := range anchors {
		if !anchors[i].used && (anchors[i].owner == "" || pluginID == "" || anchors[i].owner == pluginID) &&
			anchors[i].line.NormKey == nk && mpvconf.NormalizeBindingCommand(anchors[i].line.Command) == normCmd {
			anchors[i].used = true
			return anchors[i].line.LineNo, anchors[i].line.Section
		}
	}
	return 0, ""
}

func resolveManagedAndScriptOptBindings(configDir string, doc inputconf.Document, lf registry.Lockfile, kb registry.KeybindingsStore) ([]ManagedBindingItem, []ManagedBindingItem) {
	anchors := extractAnchorLines(doc)
	allPlugin, _ := registry.ResolveGlobalKeybindings(configDir, lf, kb, nil)
	managed, scriptOpts := make([]ManagedBindingItem, 0), make([]ManagedBindingItem, 0)
	for _, b := range allPlugin {
		item := ManagedBindingItem{
			PluginID: b.PluginID, Owner: b.PluginID, OptionKey: b.OptionKey, ScriptOptsName: b.ScriptOptsName,
			Key: b.EffectiveKey, NormKey: inputconf.NormalizeKeyToken(b.EffectiveKey), DefaultKey: b.DefaultKey,
			EffectiveKey: b.EffectiveKey, Command: b.Command, Disabled: b.Disabled, Overridden: b.Overridden,
			Mode: b.Mode, Comment: b.Comment, L10n: b.L10n,
		}
		if b.Source == "script-opt" {
			item.Source = "plugin-script-opt"
			scriptOpts = append(scriptOpts, item)
			continue
		}
		item.Source = "plugin-managed"
		if !b.Disabled && b.EffectiveKey != "" {
			item.LineNo, item.Section = matchAnchorLine(anchors, b.PluginID, b.EffectiveKey, b.Command)
		}
		managed = append(managed, item)
	}
	for _, a := range anchors {
		if !a.used {
			owner := a.owner
			if owner == "" {
				owner = "mpvhub-managed"
			}
			managed = append(managed, ManagedBindingItem{
				PluginID: a.owner, Owner: owner, Source: "plugin-managed", LineNo: a.line.LineNo, Section: a.line.Section,
				Key: a.line.Key, NormKey: a.line.NormKey, EffectiveKey: a.line.Key, Command: a.line.Command, Mode: "press", Comment: a.line.Comment,
			})
		}
	}
	return managed, scriptOpts
}

func resolveHostBridgeBinding(configDir string) HostBridgeBinding {
	st := mpvconf.InspectBridge(configDir, nil)
	res := HostBridgeBinding{
		Installed: st.Installed, DefaultKey: defaultBridgeOpenKey,
		Command: "script-message mpvhub-open", ConfPath: st.ConfPath, ScriptPath: st.ScriptPath,
	}
	if !st.Installed {
		return res
	}
	openKey := defaultBridgeOpenKey
	if rawConf, rev, err := mpvconf.ReadFileWithRevision(st.ConfPath); err == nil && rev.Exists {
		kv, _ := mpvconf.ParseScriptOpts(rawConf)
		if val, ok := kv["open_key"]; ok {
			openKey = strings.TrimSpace(val)
		}
	}
	res.Key, res.OpenKey = openKey, openKey
	return res
}

func capabilityOptionFlags(caps *mpvenv.Capabilities) map[string]bool {
	if caps == nil || len(caps.Options) == 0 {
		// Conservative mpv 0.37-safe fallback when introspection is unavailable.
		return map[string]bool{
			"load-stats-overlay": true,
			"load-osd-console":   true,
		}
	}
	flags := make(map[string]bool, len(caps.Options))
	for name, spec := range caps.Options {
		if spec.Type != "removed" {
			flags[name] = true
		}
	}
	return flags
}

func builtinTargetSupported(id string, opts map[string]bool) bool {
	switch id {
	case "mpv:stats/display-stats", "mpv:stats/display-stats-toggle":
		return opts["load-stats-overlay"]
	case "mpv:console/enable":
		return opts["load-console"] || opts["load-osd-console"]
	case "mpv:select/select-track", "mpv:select/select-playlist":
		return opts["load-select"]
	case "mpv:positioning/drag-to-pan":
		return opts["load-positioning"]
	default:
		return true
	}
}

func buildPluginBindingTargets(lf registry.Lockfile, caps *mpvenv.Capabilities) []PluginBindingTarget {
	ids := make([]string, 0, len(lf.Packages))
	for id, lp := range lf.Packages {
		if lp.Status == "enabled" && len(lp.InputBindings) > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	targets := make([]PluginBindingTarget, 0, len(ids)+1+len(builtinScriptBindingTargets))
	for _, id := range ids {
		for _, b := range lf.Packages[id].InputBindings {
			if cmd := mpvconf.NormalizeBindingCommand(b.Command); cmd != "" {
				mode := strings.TrimSpace(b.Mode)
				if mode == "" {
					mode = "press"
				}
				targets = append(targets, PluginBindingTarget{ID: id + ":" + cmd, Source: "plugin", PluginID: id, Owner: id, Command: cmd, DefaultKey: strings.TrimSpace(b.Key), Mode: mode, Label: b.Comment, Comment: b.Comment, L10n: b.L10n})
			}
		}
	}
	targets = append(targets, PluginBindingTarget{ID: "mpvhub:open", Source: "host-bridge", Owner: "mpvhub", Command: "script-message mpvhub-open", DefaultKey: defaultBridgeOpenKey, Mode: "press", LabelEN: "Open mpvhub Studio", LabelZH: "打开 mpvhub Studio"})
	optFlags := capabilityOptionFlags(caps)
	for _, bt := range builtinScriptBindingTargets {
		if builtinTargetSupported(bt.ID, optFlags) {
			targets = append(targets, bt)
		}
	}
	return targets
}

func buildInputConfConflicts(doc inputconf.Document, managed, scriptOpts []ManagedBindingItem, bridge HostBridgeBinding, caps *mpvenv.Capabilities) []inputconf.ConflictItem {
	var sources []inputconf.ConflictSource
	addSrc := func(src, owner, key, cmd, sec string, prio, lineNo int) {
		if strings.TrimSpace(key) != "" {
			sources = append(sources, inputconf.ConflictSource{Source: src, Owner: owner, Key: key, Command: cmd, Section: sec, Priority: prio, LineNo: lineNo})
		}
	}
	for _, l := range doc.UserBindings() {
		addSrc("user-input-conf", "input.conf", l.Key, l.Command, l.Section, 13, l.LineNo)
	}
	for _, b := range managed {
		if !b.Disabled {
			owner := b.Owner
			if owner == "" {
				owner = b.PluginID
			}
			addSrc("plugin-managed", owner, b.EffectiveKey, b.Command, b.Section, 13, b.LineNo)
		}
	}
	for _, b := range scriptOpts {
		if !b.Disabled {
			addSrc("plugin-script-opt", b.PluginID, b.EffectiveKey, b.Command, "", 10, 0)
		}
	}
	if bridge.Installed {
		addSrc("host-bridge", "mpvhub.lua", bridge.OpenKey, bridge.Command, "", 10, 0)
	}
	for _, def := range inputconf.DefaultBuiltInBindingsForOptions(capabilityOptionFlags(caps)) {
		addSrc("mpv-default", "mpv", def.Key, def.Command, "", 0, 0)
	}
	if conflicts := inputconf.ResolveConflicts(sources); conflicts != nil {
		return conflicts
	}
	return make([]inputconf.ConflictItem, 0)
}

func snapshotHasFile(meta mpvconf.SnapshotMeta, relPath string) bool {
	target := filepath.ToSlash(filepath.Clean(relPath))
	for _, f := range meta.Files {
		if filepath.ToSlash(filepath.Clean(f.RelPath)) == target {
			return true
		}
	}
	return false
}

func filterInputConfSnapshots(all []mpvconf.SnapshotMeta) []mpvconf.SnapshotMeta {
	out := make([]mpvconf.SnapshotMeta, 0)
	for _, sn := range all {
		if snapshotHasFile(sn, "input.conf") {
			out = append(out, sn)
		}
	}
	return out
}

func (s *Server) listAttachedWindows(ctx context.Context) []AttachedWindowInfo {
	out := make([]AttachedWindowInfo, 0)
	if s.rtIndex == nil {
		return out
	}
	listCtx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	wins, err := s.rtIndex.ListWindows(listCtx)
	cancel()
	for _, win := range wins {
		if err == nil && strings.TrimSpace(win.MpvSocket) != "" {
			out = append(out, AttachedWindowInfo{WindowID: win.WindowID, InstanceID: win.WindowID, DisplayName: win.DisplayTitle(), MediaTitle: win.MediaTitle, MpvPID: win.MpvPID, MpvConfigDir: win.MpvConfigDir})
		}
	}
	return out
}

func (s *Server) buildInputConfState(ctx context.Context) (map[string]any, error) {
	env, caps := s.resolveEnvAndCaps(ctx)
	raw, rev, err := mpvconf.ReadFileWithRevision(filepath.Join(env.ConfigDir, "input.conf"))
	if err != nil {
		return nil, err
	}
	doc := inputconf.ParseDocument(raw)
	userBindings := doc.UserBindings()
	if userBindings == nil {
		userBindings = make([]inputconf.Line, 0)
	}
	lf, kb := registry.LoadLockfile(env.ConfigDir), registry.LoadKeybindings(env.ConfigDir)
	managed, scriptOpts := resolveManagedAndScriptOptBindings(env.ConfigDir, doc, lf, kb)
	bridge := resolveHostBridgeBinding(env.ConfigDir)
	allSnaps, _ := mpvconf.ListSnapshots(env.ConfigDir)
	optFlags := capabilityOptionFlags(caps)
	return map[string]any{
		"env": env, "fileRevision": rev, "userBindings": userBindings, "managedBindings": managed,
		"scriptOptBindings": scriptOpts, "hostBridgeBinding": bridge, "conflicts": buildInputConfConflicts(doc, managed, scriptOpts, bridge, caps),
		"catalog": inputconf.ActionCatalogForOptions(optFlags), "pluginTargets": buildPluginBindingTargets(lf, caps),
		"snapshots": filterInputConfSnapshots(allSnaps), "attachedWindows": s.listAttachedWindows(ctx),
	}, nil
}
