package inputconf

import (
	"fmt"
	"regexp"
	"strings"
)

var reValidSection = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

type editSlot struct {
	orig     Line
	deleted  bool
	replaced bool
	newRaw   string
	targeted bool
}

type pendingAppend struct {
	raw     string
	key     string
	section string
	command string
	risk    RiskAssessment
	warns   []string
}

type mutateState struct {
	slots          []editSlot
	appends        []pendingAppend
	highRisk       []HighRiskChange
	safeLive       []SafeLiveBind
	keyWarnings    []KeyWarningItem
	restartReasons []string
	seenReasons    map[string]bool
}

func (m *mutateState) addRestartReason(reason string) {
	if !m.seenReasons[reason] {
		m.seenReasons[reason] = true
		m.restartReasons = append(m.restartReasons, reason)
	}
}

func formatBindingLine(section, key, cmd, comment string) string {
	var b strings.Builder
	b.WriteString(key)
	if section != "" {
		b.WriteString(" {")
		b.WriteString(section)
		b.WriteByte('}')
	}
	b.WriteByte(' ')
	b.WriteString(cmd)
	if comment != "" {
		if strings.HasPrefix(comment, "!") || strings.HasPrefix(comment, "menu:") {
			b.WriteString(" #")
			b.WriteString(comment)
		} else {
			b.WriteString(" # ")
			b.WriteString(comment)
		}
	}
	return b.String()
}

func validateUpsertFields(edit BindingEdit) (section, key, cmd, comment string, err error) {
	if hasControlChar(edit.Section) || hasControlChar(edit.Key) || hasControlChar(edit.Command) || hasControlChar(edit.Comment) {
		return "", "", "", "", fmt.Errorf("%w: edit fields must not contain control characters", ErrInvalidEdit)
	}
	section = strings.TrimSpace(edit.Section)
	if strings.EqualFold(section, "default") {
		section = ""
	}
	if section != "" && !reValidSection.MatchString(section) {
		return "", "", "", "", fmt.Errorf("%w: %q must match ^[A-Za-z0-9_.-]{1,64}$", ErrInvalidSection, section)
	}
	key = CanonicalizeKeyForFile(edit.Key)
	if err = ValidateKeyToken(key, true); err != nil {
		return "", "", "", "", err
	}
	cmd = strings.TrimSpace(edit.Command)
	if cmd == "" {
		return "", "", "", "", fmt.Errorf("%w: command must not be empty", ErrInvalidEdit)
	}
	if firstTok, _ := nextToken(cmd); isSectionToken(firstTok) {
		return "", "", "", "", fmt.Errorf("%w: command must not start with a {section} prefix (use the section field instead)", ErrInvalidEdit)
	}
	if _, _, hasHash := splitCommandAndCommentFlag(cmd); hasHash {
		return "", "", "", "", fmt.Errorf("%w: command must not contain an unquoted '#' comment (use the comment field instead)", ErrInvalidEdit)
	}
	comment = strings.TrimSpace(edit.Comment)
	return section, key, cmd, comment, nil
}

func (m *mutateState) resolveTargetSlot(lineNo int) (*editSlot, error) {
	if lineNo < 1 || lineNo > len(m.slots) {
		return nil, fmt.Errorf("%w: line %d", ErrLineNotFound, lineNo)
	}
	slot := &m.slots[lineNo-1]
	if slot.orig.InsideAnchor || slot.orig.Kind == LineAnchorBegin || slot.orig.Kind == LineAnchorEnd {
		return nil, fmt.Errorf("%w: line %d", ErrManagedAnchorProtected, lineNo)
	}
	if slot.orig.Kind != LineBinding {
		return nil, fmt.Errorf("%w: line %d is not a binding line", ErrInvalidEdit, lineNo)
	}
	if slot.targeted {
		return nil, fmt.Errorf("%w: duplicate edit targeting line %d", ErrInvalidEdit, lineNo)
	}
	slot.targeted = true
	return slot, nil
}

func (m *mutateState) applyDelete(edit BindingEdit) error {
	if edit.LineNo <= 0 {
		return fmt.Errorf("%w: delete requires lineNo > 0", ErrInvalidEdit)
	}
	slot, err := m.resolveTargetSlot(edit.LineNo)
	if err != nil {
		return err
	}
	slot.deleted = true
	m.addRestartReason("binding_deleted")
	return nil
}

func (m *mutateState) applyUpsert(edit BindingEdit) error {
	if edit.LineNo < 0 {
		return fmt.Errorf("%w: lineNo must be >= 0", ErrInvalidEdit)
	}
	sec, key, cmd, comment, err := validateUpsertFields(edit)
	if err != nil {
		return err
	}
	raw := formatBindingLine(sec, key, cmd, comment)
	parsedLine := parseBindingLine(raw)
	risk := parsedLine.Risk
	warns := CheckKeyWarnings(key)

	if edit.LineNo == 0 {
		m.appends = append(m.appends, pendingAppend{
			raw: raw, key: key, section: sec, command: cmd, risk: risk, warns: warns,
		})
		if sec != "" {
			m.addRestartReason("section_binding")
		}
		if risk.Level == RiskHigh {
			m.addRestartReason("high_risk_binding")
		} else if sec == "" {
			m.safeLive = append(m.safeLive, SafeLiveBind{Key: key, Command: cmd, Comment: comment})
		}
		return nil
	}

	slot, err := m.resolveTargetSlot(edit.LineNo)
	if err != nil {
		return err
	}
	slot.replaced = true
	slot.newRaw = raw

	changed := raw != slot.orig.Raw
	if changed && risk.Level == RiskHigh {
		m.highRisk = append(m.highRisk, HighRiskChange{
			Op: "upsert", LineNo: edit.LineNo, Section: sec, Key: key, Command: cmd, Risk: risk,
		})
		m.addRestartReason("high_risk_binding")
	}
	if len(warns) > 0 {
		m.keyWarnings = append(m.keyWarnings, KeyWarningItem{LineNo: edit.LineNo, Key: key, Warnings: warns})
	}
	if slot.orig.Section != "" || sec != "" {
		m.addRestartReason("section_binding")
	}
	if NormalizeKeyToken(slot.orig.Key) != NormalizeKeyToken(key) || slot.orig.Section != sec {
		m.addRestartReason("key_rebound")
	}
	if changed && sec == "" && risk.Level == RiskSafe {
		m.safeLive = append(m.safeLive, SafeLiveBind{Key: key, Command: cmd, Comment: comment})
	}
	return nil
}

func renderRawLines(lines []string, hasBOM, useCRLF, trailingLF bool) (string, []byte) {
	lf := ""
	if len(lines) > 0 {
		lf = strings.Join(lines, "\n")
		if trailingLF {
			lf += "\n"
		}
	}
	out := lf
	if useCRLF {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	if hasBOM {
		out = utf8BOM + out
	}
	return lf, []byte(out)
}

// ApplyEdits validates and applies a batch of user edits against doc without mutating doc in place.
//   - Rejects any edit targeting a line inside a paired mpvhub-managed anchor (ErrManagedAnchorProtected)
//   - Appends new bindings (LineNo == 0) at EOF after `# <<< mpvhub-managed-end <<<` (mpv last-line-wins)
//   - Reports HighRiskChanges strictly for newly added or modified high-risk bindings
//   - Computes SafeLiveBinds (safe default-section upserts only) and honest RequiresRestart reasons
func ApplyEdits(doc Document, edits []BindingEdit) (MutateResult, error) {
	if len(edits) == 0 {
		return MutateResult{
			Document:   ParseDocument(doc.RenderBytes()),
			Rendered:   doc.RenderBytes(),
			RenderedLF: doc.RenderLF(),
		}, nil
	}

	st := &mutateState{
		slots:       make([]editSlot, len(doc.Lines)),
		seenReasons: make(map[string]bool),
	}
	for i, l := range doc.Lines {
		st.slots[i] = editSlot{orig: l}
	}

	for _, edit := range edits {
		switch strings.ToLower(strings.TrimSpace(edit.Op)) {
		case "upsert":
			if err := st.applyUpsert(edit); err != nil {
				return MutateResult{}, err
			}
		case "delete":
			if err := st.applyDelete(edit); err != nil {
				return MutateResult{}, err
			}
		default:
			return MutateResult{}, fmt.Errorf("%w: unsupported op %q (expected upsert or delete)", ErrInvalidEdit, edit.Op)
		}
	}

	outLines := make([]string, 0, len(st.slots)+len(st.appends))
	origToNewLine := make(map[int]int, len(st.slots))
	for i, slot := range st.slots {
		if slot.deleted {
			continue
		}
		if slot.replaced {
			outLines = append(outLines, slot.newRaw)
		} else {
			outLines = append(outLines, slot.orig.Raw)
		}
		origToNewLine[i+1] = len(outLines)
	}
	for i := range st.highRisk {
		if mapped, ok := origToNewLine[st.highRisk[i].LineNo]; ok {
			st.highRisk[i].LineNo = mapped
		}
	}
	for i := range st.keyWarnings {
		if mapped, ok := origToNewLine[st.keyWarnings[i].LineNo]; ok {
			st.keyWarnings[i].LineNo = mapped
		}
	}
	for _, ap := range st.appends {
		outLines = append(outLines, ap.raw)
		newLineNo := len(outLines)
		if ap.risk.Level == RiskHigh {
			st.highRisk = append(st.highRisk, HighRiskChange{
				Op: "upsert", LineNo: newLineNo, Section: ap.section, Key: ap.key, Command: ap.command, Risk: ap.risk,
			})
		}
		if len(ap.warns) > 0 {
			st.keyWarnings = append(st.keyWarnings, KeyWarningItem{LineNo: newLineNo, Key: ap.key, Warnings: ap.warns})
		}
	}

	trailingLF := doc.HasTrailingLF || len(outLines) > 0
	lf, rendered := renderRawLines(outLines, doc.HasBOM, doc.UseCRLF, trailingLF)
	return MutateResult{
		Document:        ParseDocument(rendered),
		Rendered:        rendered,
		RenderedLF:      lf,
		HighRiskChanges: st.highRisk,
		SafeLiveBinds:   st.safeLive,
		KeyWarnings:     st.keyWarnings,
		RequiresRestart: len(st.restartReasons) > 0,
		RestartReasons:  st.restartReasons,
	}, nil
}
