package registry

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SemVer represents a parsed SemVer 2.0.0 version (MAJOR.MINOR.PATCH[-prerelease][+build]).
type SemVer struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease []string
	Build      string
}

var (
	reSemVer2      = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
	reNumericIdent = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)
	reComparator   = regexp.MustCompile(`^(>=|<=|>|<|=|\^|~)(.+)$`)
)

// IsDisallowedSnapshotVersion rejects "0.0.0+..." versions because SemVer 2.0.0 ignores +build
// metadata during precedence comparison (making all snapshots compare equal).
// Untagged upstream snapshots MUST use monotonic "0.0.YYYYMMDD[+<shortsha>]".
func IsDisallowedSnapshotVersion(raw string) bool {
	return strings.HasPrefix(strings.TrimSpace(raw), "0.0.0+")
}

// ParseSemVer parses a strict SemVer 2.0.0 string (no leading "v", no leading zeros on numeric identifiers).
func ParseSemVer(raw string) (SemVer, error) {
	s := strings.TrimSpace(raw)
	m := reSemVer2.FindStringSubmatch(s)
	if m == nil {
		return SemVer{}, fmt.Errorf("invalid SemVer 2.0.0 version %q", raw)
	}
	maj, err1 := strconv.Atoi(m[1])
	min, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return SemVer{}, fmt.Errorf("invalid SemVer 2.0.0 numbers in %q", raw)
	}
	var pre []string
	if m[4] != "" {
		pre = strings.Split(m[4], ".")
		for _, id := range pre {
			if len(id) > 1 && id[0] == '0' && isAllDigits(id) {
				return SemVer{}, fmt.Errorf("invalid SemVer prerelease identifier %q in %q", id, raw)
			}
		}
	}
	return SemVer{
		Major:      maj,
		Minor:      min,
		Patch:      pat,
		Prerelease: pre,
		Build:      m[5],
	}, nil
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// CompareSemVerStruct compares two parsed SemVer values returning -1, 0, or +1 per SemVer 2.0.0 precedence.
func CompareSemVerStruct(a, b SemVer) int {
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major)
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor)
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch)
	}
	if len(a.Prerelease) == 0 && len(b.Prerelease) == 0 {
		return 0
	}
	if len(a.Prerelease) == 0 {
		return 1
	}
	if len(b.Prerelease) == 0 {
		return -1
	}
	n := len(a.Prerelease)
	if len(b.Prerelease) < n {
		n = len(b.Prerelease)
	}
	for i := 0; i < n; i++ {
		pa, pb := a.Prerelease[i], b.Prerelease[i]
		if pa == pb {
			continue
		}
		aNum := reNumericIdent.MatchString(pa)
		bNum := reNumericIdent.MatchString(pb)
		if aNum && bNum {
			ai, _ := strconv.Atoi(pa)
			bi, _ := strconv.Atoi(pb)
			return cmpInt(ai, bi)
		}
		if aNum != bNum {
			if aNum {
				return -1
			}
			return 1
		}
		if pa < pb {
			return -1
		}
		return 1
	}
	return cmpInt(len(a.Prerelease), len(b.Prerelease))
}

// CompareSemVer compares two SemVer 2.0.0 strings returning -1, 0, or +1 per SemVer 2.0.0 precedence.
func CompareSemVer(aStr, bStr string) (int, error) {
	a, err := ParseSemVer(aStr)
	if err != nil {
		return 0, err
	}
	b, err := ParseSemVer(bStr)
	if err != nil {
		return 0, err
	}
	return CompareSemVerStruct(a, b), nil
}

func cmpInt(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// SemVerComparator represents one comparator clause (>=, <=, >, <, =, ^, ~).
type SemVerComparator struct {
	Op      string
	Version SemVer
	Raw     string
}

// Matches evaluates whether v satisfies this comparator per standard SemVer range rules.
func (c SemVerComparator) Matches(v SemVer) bool {
	cmp := CompareSemVerStruct(v, c.Version)
	switch c.Op {
	case "=":
		return cmp == 0
	case ">=":
		return cmp >= 0
	case ">":
		return cmp > 0
	case "<=":
		return cmp <= 0
	case "<":
		return cmp < 0
	case "^":
		if cmp < 0 {
			return false
		}
		var upper SemVer
		switch {
		case c.Version.Major > 0:
			upper = SemVer{Major: c.Version.Major + 1, Prerelease: []string{"0"}}
		case c.Version.Minor > 0:
			upper = SemVer{Major: 0, Minor: c.Version.Minor + 1, Prerelease: []string{"0"}}
		default:
			upper = SemVer{Major: 0, Minor: 0, Patch: c.Version.Patch + 1, Prerelease: []string{"0"}}
		}
		return CompareSemVerStruct(v, upper) < 0
	case "~":
		if cmp < 0 {
			return false
		}
		upper := SemVer{Major: c.Version.Major, Minor: c.Version.Minor + 1, Prerelease: []string{"0"}}
		return CompareSemVerStruct(v, upper) < 0
	default:
		return false
	}
}

// DepConstraint represents a parsed requires or conflicts constraint:
// either a virtual slot ("slot:<name>", NO version range) or a package ID with optional SemVer comparators.
type DepConstraint struct {
	Raw         string
	IsSlot      bool
	Slot        string
	PackageID   string
	Comparators []SemVerComparator
}

// MatchesVersion checks whether ver satisfies all SemVer comparators on this constraint.
func (d DepConstraint) MatchesVersion(ver string) (bool, error) {
	if len(d.Comparators) == 0 {
		return true, nil
	}
	v, err := ParseSemVer(ver)
	if err != nil {
		return false, err
	}
	for _, c := range d.Comparators {
		if !c.Matches(v) {
			return false, nil
		}
	}
	return true, nil
}

// RangeString returns a human-readable summary of the version comparators (or empty if unconstrained).
func (d DepConstraint) RangeString() string {
	if len(d.Comparators) == 0 {
		return ""
	}
	parts := make([]string, 0, len(d.Comparators))
	for _, c := range d.Comparators {
		parts = append(parts, c.Raw)
	}
	return strings.Join(parts, " ")
}

// ParseDepConstraint parses a requires/conflicts spec:
//   - "slot:<name>" (only when allowSlot is true; version ranges forbidden on slots)
//   - "<ns>/<slug>"
//   - "<ns>/<slug>>=1.0.0" or "<ns>/<slug> >=1.0.0 <2.0.0" or "<ns>/<slug> ^1.2.0" or "<ns>/<slug> >=1.0.0,<2.0.0"
func ParseDepConstraint(raw string, allowSlot bool) (DepConstraint, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DepConstraint{}, fmt.Errorf("empty dependency constraint")
	}
	if strings.HasPrefix(s, "slot:") {
		if !allowSlot {
			return DepConstraint{}, fmt.Errorf("virtual slot %q is not permitted here (must be a package id)", raw)
		}
		if strings.ContainsAny(s, " \t,><=^~") {
			return DepConstraint{}, fmt.Errorf("virtual slot %q must not include a version range", raw)
		}
		if err := ValidateSlot(s); err != nil {
			return DepConstraint{}, err
		}
		return DepConstraint{Raw: s, IsSlot: true, Slot: s}, nil
	}

	// Split leading <ns>/<slug> from optional comparator range (supports both "pkg>=1.0.0" and "pkg >=1.0.0 <2.0.0").
	splitAt := -1
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '>', '<', '=', '^', '~':
			splitAt = i
		}
		if splitAt >= 0 {
			break
		}
	}
	pkgID := s
	rangeRaw := ""
	if splitAt >= 0 {
		pkgID = strings.TrimSpace(s[:splitAt])
		rangeRaw = strings.TrimSpace(s[splitAt:])
	}
	if !reValidPkgID.MatchString(pkgID) {
		return DepConstraint{}, fmt.Errorf("invalid package id %q in constraint %q", pkgID, raw)
	}
	if rangeRaw == "" {
		return DepConstraint{Raw: s, PackageID: pkgID}, nil
	}

	// Tokenize comma- or whitespace-separated comparators.
	normalized := strings.ReplaceAll(rangeRaw, ",", " ")
	tokens := strings.Fields(normalized)
	if len(tokens) == 0 {
		return DepConstraint{}, fmt.Errorf("empty version range in constraint %q", raw)
	}
	comps := make([]SemVerComparator, 0, len(tokens))
	for _, tok := range tokens {
		m := reComparator.FindStringSubmatch(tok)
		if m == nil {
			return DepConstraint{}, fmt.Errorf("invalid SemVer comparator %q in constraint %q (expected >=, <=, >, <, =, ^, or ~)", tok, raw)
		}
		sv, err := ParseSemVer(m[2])
		if err != nil {
			return DepConstraint{}, fmt.Errorf("invalid SemVer in constraint %q: %w", raw, err)
		}
		if IsDisallowedSnapshotVersion(m[2]) {
			return DepConstraint{}, fmt.Errorf("disallowed 0.0.0+ snapshot version in constraint %q", raw)
		}
		comps = append(comps, SemVerComparator{Op: m[1], Version: sv, Raw: tok})
	}
	return DepConstraint{
		Raw:         s,
		PackageID:   pkgID,
		Comparators: comps,
	}, nil
}

// ExtractLooseSemVer extracts leading X.Y(.Z) from runtime version strings like "0.37.0-dirty" or "0.38".
func ExtractLooseSemVer(raw string) (string, bool) {
	s := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	re := regexp.MustCompile(`^(\d+)\.(\d+)(?:\.(\d+))?`)
	m := re.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	patch := m[3]
	if patch == "" {
		patch = "0"
	}
	return m[1] + "." + m[2] + "." + patch, true
}
