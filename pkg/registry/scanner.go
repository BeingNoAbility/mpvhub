package registry

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type riskPattern struct {
	rule  string
	badge string
	re    *regexp.Regexp
}

var scriptRiskPatterns = []riskPattern{
	{rule: "os.execute", badge: "subprocess-network", re: regexp.MustCompile(`\bos\.execute\s*\(`)},
	{rule: "io.popen", badge: "subprocess-network", re: regexp.MustCompile(`\bio\.popen\s*\(`)},
	{rule: "mp.subprocess", badge: "subprocess-network", re: regexp.MustCompile(`(?:"|')subprocess(?:"|')|mp\.command_native(?:_async)?\s*\(\s*\{[^}]*name\s*=\s*["']subprocess["']`)},
	{rule: "mp.run", badge: "subprocess-network", re: regexp.MustCompile(`mp\.command[v]?\s*\(\s*["']run["']`)},
	{rule: "ffi.load", badge: "native-binary", re: regexp.MustCompile(`\bffi\.load\s*\(`)},
	{rule: "network-cli", badge: "subprocess-network", re: regexp.MustCompile(`(?i)["'](?:curl|wget|powershell|Invoke-WebRequest)["']`)},
}

func isCompiledBinaryMagic(head []byte) bool {
	if len(head) < 2 {
		return false
	}
	if bytes.HasPrefix(head, []byte("\x7fELF")) || bytes.HasPrefix(head, []byte("MZ")) {
		return true
	}
	if len(head) >= 4 {
		for _, m := range [][]byte{
			{0xfe, 0xed, 0xfa, 0xce}, {0xce, 0xfa, 0xed, 0xfe},
			{0xfe, 0xed, 0xfa, 0xcf}, {0xcf, 0xfa, 0xed, 0xfe},
			{0xca, 0xfe, 0xba, 0xbe},
		} {
			if bytes.Equal(head[:4], m) {
				return true
			}
		}
	}
	return false
}

// ScanDirectory performs deterministic static risk analysis on a staged or source package directory.
// Shared identically by both mpvhub-regtool (CI) and mpvhub client (install-time check) so zero drift occurs.
func ScanDirectory(dir string) (RiskReport, error) {
	var rep RiskReport
	badgeSet := make(map[string]bool)

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.IsDir() {
			return werr
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)

		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if isCompiledBinaryMagic(raw) {
			rep.HasNativeBinary = true
			badgeSet["native-binary"] = true
			rep.Findings = append(rep.Findings, RiskFinding{
				File:    rel,
				Rule:    "compiled-binary",
				Badge:   "native-binary",
				Snippet: "bundled native executable",
			})
			return nil
		}

		ext := strings.ToLower(filepath.Ext(rel))
		if ext != ".lua" && ext != ".js" && ext != ".mjs" {
			return nil
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		for idx, line := range lines {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "--") || strings.HasPrefix(trim, "//") {
				continue
			}
			for _, pat := range scriptRiskPatterns {
				if pat.re.MatchString(line) {
					badgeSet[pat.badge] = true
					if pat.badge == "subprocess-network" {
						rep.HasSubprocess = true
					}
					if pat.badge == "native-binary" {
						rep.HasNativeBinary = true
					}
					snip := trim
					if len(snip) > 96 {
						snip = snip[:96] + "..."
					}
					rep.Findings = append(rep.Findings, RiskFinding{
						File:    rel,
						Line:    idx + 1,
						Rule:    pat.rule,
						Badge:   pat.badge,
						Snippet: snip,
					})
				}
			}
		}
		return nil
	})
	if err != nil {
		return rep, err
	}

	if len(badgeSet) == 0 {
		rep.Badges = []string{"pure-script"}
	} else {
		for b := range badgeSet {
			rep.Badges = append(rep.Badges, b)
		}
		sort.Strings(rep.Badges)
	}
	return rep, nil
}
