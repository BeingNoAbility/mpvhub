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

var reSemVer2 = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)
var reNumericIdent = regexp.MustCompile(`^(0|[1-9][0-9]*)$`)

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
			// Numeric pre-release identifiers MUST NOT include leading zeros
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

// CompareSemVer compares two SemVer 2.0.0 strings returning -1, 0, or +1 per SemVer 2.0.0 precedence.
// Build metadata (+...) is ignored in precedence comparison.
func CompareSemVer(aStr, bStr string) (int, error) {
	a, err := ParseSemVer(aStr)
	if err != nil {
		return 0, err
	}
	b, err := ParseSemVer(bStr)
	if err != nil {
		return 0, err
	}
	if a.Major != b.Major {
		return cmpInt(a.Major, b.Major), nil
	}
	if a.Minor != b.Minor {
		return cmpInt(a.Minor, b.Minor), nil
	}
	if a.Patch != b.Patch {
		return cmpInt(a.Patch, b.Patch), nil
	}
	// Normal version has higher precedence than a pre-release version
	if len(a.Prerelease) == 0 && len(b.Prerelease) == 0 {
		return 0, nil
	}
	if len(a.Prerelease) == 0 {
		return 1, nil
	}
	if len(b.Prerelease) == 0 {
		return -1, nil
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
			return cmpInt(ai, bi), nil
		}
		if aNum != bNum {
			// Numeric identifiers always have lower precedence than non-numeric identifiers
			if aNum {
				return -1, nil
			}
			return 1, nil
		}
		if pa < pb {
			return -1, nil
		}
		return 1, nil
	}
	return cmpInt(len(a.Prerelease), len(b.Prerelease)), nil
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

// ParseDepSpec parses a v1 requires entry: either "<ns>/<slug>" or "<ns>/<slug>>=X.Y.Z".
func ParseDepSpec(raw string) (pkgID string, minVer string, err error) {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, ">="); idx >= 0 {
		pkgID = strings.TrimSpace(s[:idx])
		minVer = strings.TrimSpace(s[idx+2:])
		if !reValidPkgID.MatchString(pkgID) {
			return "", "", fmt.Errorf("invalid dependency package id %q in %q", pkgID, raw)
		}
		if _, verr := ParseSemVer(minVer); verr != nil {
			return "", "", fmt.Errorf("invalid dependency min version in %q: %w", raw, verr)
		}
		return pkgID, minVer, nil
	}
	if !reValidPkgID.MatchString(s) {
		return "", "", fmt.Errorf("invalid dependency spec %q (expected <ns>/<slug> or <ns>/<slug>>=X.Y.Z)", raw)
	}
	return s, "", nil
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
