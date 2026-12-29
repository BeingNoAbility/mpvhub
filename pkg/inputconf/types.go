package inputconf

import (
	"errors"
	"sort"
)

const (
	// ManagedAnchorBegin marks the start of the mpvhub-managed block in input.conf.
	ManagedAnchorBegin = "# >>> mpvhub-managed-begin (managed by mpvhub, do not edit inside) >>>"
	// ManagedAnchorEnd marks the end of the mpvhub-managed block in input.conf.
	ManagedAnchorEnd = "# <<< mpvhub-managed-end <<<"
)

// Sentinel errors returned by input.conf parsing, validation, and mutation routines.
var (
	ErrManagedAnchorProtected = errors.New("managed_anchor_protected: cannot edit lines inside mpvhub-managed anchor block")
	ErrInvalidEdit            = errors.New("invalid_edit: invalid input.conf edit")
	ErrInvalidKey             = errors.New("invalid_key: invalid mpv key token")
	ErrInvalidSection         = errors.New("invalid_section: invalid mpv input section")
	ErrLineNotFound           = errors.New("line_not_found: target input.conf line not found")
)

// LineKind classifies a single physical line in input.conf.
type LineKind string

const (
	LineBlank       LineKind = "blank"
	LineComment     LineKind = "comment"
	LineBinding     LineKind = "binding"
	LineAnchorBegin LineKind = "anchor_begin"
	LineAnchorEnd   LineKind = "anchor_end"
)

// Risk level constants for mpv input commands.
const (
	RiskSafe = "safe"
	RiskHigh = "high"
)

// RiskAssessment classifies the execution/configuration security risk of an mpv input command.
type RiskAssessment struct {
	Level   string   `json:"level"`             // "safe" | "high"
	Verbs   []string `json:"verbs,omitempty"`   // flagged dangerous verbs or option targets
	Reasons []string `json:"reasons,omitempty"` // human-readable reason descriptions
}

// Line represents one physical line in input.conf with lossless Raw preservation.
type Line struct {
	LineNo       int            `json:"lineNo"` // 1-based line number
	Kind         LineKind       `json:"kind"`
	Raw          string         `json:"raw"`
	InsideAnchor bool           `json:"insideAnchor,omitempty"`
	Section      string         `json:"section,omitempty"` // "" for default section
	Key          string         `json:"key,omitempty"`
	NormKey      string         `json:"normKey,omitempty"`
	Command      string         `json:"command,omitempty"`
	Comment      string         `json:"comment,omitempty"`
	IsIgnore     bool           `json:"isIgnore,omitempty"`
	Risk         RiskAssessment `json:"risk"`
	KeyWarnings  []string       `json:"keyWarnings,omitempty"`
}

// Document represents a parsed input.conf file with original encoding metadata preserved.
type Document struct {
	Lines            []Line `json:"lines"`
	HasManagedAnchor bool   `json:"hasManagedAnchor"`
	AnchorBeginLine  int    `json:"anchorBeginLine,omitempty"` // 1-based
	AnchorEndLine    int    `json:"anchorEndLine,omitempty"`   // 1-based
	HasTrailingLF    bool   `json:"-"`
	HasBOM           bool   `json:"-"`
	UseCRLF          bool   `json:"-"`
}

// BindingEdit describes a single upsert or delete mutation against user bindings in input.conf.
// LineNo == 0 appends a new binding at EOF after any mpvhub-managed anchor block (mpv last-line-wins);
// LineNo > 0 updates or deletes that specific 1-based user binding line.
type BindingEdit struct {
	Op      string `json:"op"`                // "upsert" | "delete"
	LineNo  int    `json:"lineNo,omitempty"`  // 0 = append at EOF; >0 = target existing user line
	Section string `json:"section,omitempty"` // "" for default section
	Key     string `json:"key,omitempty"`
	Command string `json:"command,omitempty"`
	Comment string `json:"comment,omitempty"`
}

// HighRiskChange identifies a newly added or modified high-risk binding requiring explicit confirmation.
type HighRiskChange struct {
	Op      string         `json:"op"`
	LineNo  int            `json:"lineNo,omitempty"`
	Section string         `json:"section,omitempty"`
	Key     string         `json:"key"`
	Command string         `json:"command"`
	Risk    RiskAssessment `json:"risk"`
}

// SafeLiveBind describes a safe default-section binding eligible for live IPC `keybind` push.
type SafeLiveBind struct {
	Key     string `json:"key"`
	Command string `json:"command"`
	Comment string `json:"comment,omitempty"`
}

// KeyWarningItem associates key-syntax warnings (e.g. Shift+SPACE) with an edited binding.
type KeyWarningItem struct {
	LineNo   int      `json:"lineNo,omitempty"`
	Key      string   `json:"key"`
	Warnings []string `json:"warnings"`
}

// MutateResult holds the resulting Document, rendered bytes, risk audit, safe live binds, and restart state.
type MutateResult struct {
	Document        Document         `json:"document"`
	Rendered        []byte           `json:"-"`
	RenderedLF      string           `json:"-"`
	HighRiskChanges []HighRiskChange `json:"highRiskChanges,omitempty"`
	SafeLiveBinds   []SafeLiveBind   `json:"safeLiveBinds,omitempty"`
	KeyWarnings     []KeyWarningItem `json:"keyWarnings,omitempty"`
	RequiresRestart bool             `json:"requiresRestart"`
	RestartReasons  []string         `json:"restartReasons,omitempty"`
}

// CatalogVariant offers an alternative safe mpv command for a catalog action (e.g. seek step or wheel mode).
type CatalogVariant struct {
	Command string `json:"command"`
	LabelEN string `json:"labelEn"`
	LabelZH string `json:"labelZh"`
}

// CatalogAction describes one curated everyday mpv action for the Shortcuts manager UI.
type CatalogAction struct {
	ID          string           `json:"id"`
	Category    string           `json:"category"` // playback | volume-mouse | subtitles-audio | window-capture
	DefaultKey  string           `json:"defaultKey"`
	Command     string           `json:"command"`
	LabelEN     string           `json:"labelEn"`
	LabelZH     string           `json:"labelZh"`
	DescEN      string           `json:"descEn"`
	DescZH      string           `json:"descZh"`
	AltCommands []CatalogVariant `json:"altCommands,omitempty"`
}

// DefaultBinding holds one built-in mpv keybinding for conflict visibility.
type DefaultBinding struct {
	Key     string `json:"key"`
	Command string `json:"command"`
}

// ConflictSource represents one binding competing for a normalized key within a section.
type ConflictSource struct {
	Source   string `json:"source"` // "user-input-conf" | "plugin-managed" | "plugin-script-opt" | "host-bridge" | "mpv-default"
	Owner    string `json:"owner"`
	Key      string `json:"key"`
	Command  string `json:"command"`
	Section  string `json:"section,omitempty"`
	Priority int    `json:"priority"` // 20..25 forced, 13 input.conf/managed, 6..11 script-opt/bridge, 0 builtin
	LineNo   int    `json:"lineNo,omitempty"`
	Wins     bool   `json:"wins"`
}

// ConflictItem groups all competing sources for a single (section, normKey) pair with the effective winner.
type ConflictItem struct {
	NormKey string           `json:"normKey"`
	Section string           `json:"section,omitempty"`
	Winner  ConflictSource   `json:"winner"`
	Sources []ConflictSource `json:"sources"`
}

func hasControlChar(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// ResolveConflicts groups competing binding sources by (section, normKey), marks the runtime
// winner using mpv's precedence model (higher Priority wins; within equal priority e.g. input.conf
// priority 13, higher LineNo wins because mpv is last-line-wins), and returns all conflicts with >= 2 sources.
func ResolveConflicts(sources []ConflictSource) []ConflictItem {
	type groupKey struct {
		section string
		normKey string
	}
	groups := make(map[groupKey][]ConflictSource)
	for _, src := range sources {
		nk := NormalizeKeyToken(src.Key)
		if nk == "" {
			continue
		}
		gk := groupKey{section: src.Section, normKey: nk}
		groups[gk] = append(groups[gk], src)
	}
	var out []ConflictItem
	for gk, list := range groups {
		if len(list) < 2 {
			continue
		}
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Priority != list[j].Priority {
				return list[i].Priority > list[j].Priority
			}
			if list[i].LineNo != list[j].LineNo {
				return list[i].LineNo > list[j].LineNo
			}
			if list[i].Source != list[j].Source {
				return list[i].Source < list[j].Source
			}
			if list[i].Owner != list[j].Owner {
				return list[i].Owner < list[j].Owner
			}
			return list[i].Command < list[j].Command
		})
		for i := range list {
			list[i].Wins = i == 0
		}
		out = append(out, ConflictItem{
			NormKey: gk.normKey,
			Section: gk.section,
			Winner:  list[0],
			Sources: list,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Section != out[j].Section {
			return out[i].Section < out[j].Section
		}
		return out[i].NormKey < out[j].NormKey
	})
	return out
}
