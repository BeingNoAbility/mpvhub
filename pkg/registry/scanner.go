package registry

import (
	"bytes"
	"encoding/binary"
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

var scriptWarningPatterns = []riskPattern{
	{rule: "direct-vf-af-set", badge: "warning", re: regexp.MustCompile(`\bmp\.set_property(?:_native)?\s*\(\s*["'](?:vf|af)["']`)},
}

// isCompiledBinaryMagic checks ELF, Mach-O, and true Windows PE headers (verifying DOS header e_lfanew -> "PE\0\0"
// so plain text files starting with "MZ" are never misclassified as native executables).
func isCompiledBinaryMagic(raw []byte) bool {
	if len(raw) >= 4 {
		if bytes.HasPrefix(raw, []byte("\x7fELF")) {
			return true
		}
		for _, m := range [][]byte{
			{0xfe, 0xed, 0xfa, 0xce}, {0xce, 0xfa, 0xed, 0xfe},
			{0xfe, 0xed, 0xfa, 0xcf}, {0xcf, 0xfa, 0xed, 0xfe},
			{0xca, 0xfe, 0xba, 0xbe},
		} {
			if bytes.Equal(raw[:4], m) {
				return true
			}
		}
	}
	if len(raw) >= 0x40 && raw[0] == 'M' && raw[1] == 'Z' {
		peOff := binary.LittleEndian.Uint32(raw[0x3c:0x40])
		if peOff >= 0x40 && uint64(peOff)+4 <= uint64(len(raw)) && bytes.Equal(raw[peOff:peOff+4], []byte{'P', 'E', 0, 0}) {
			return true
		}
	}
	return false
}

func isNativeLibExt(rel string) bool {
	ext := strings.ToLower(filepath.Ext(rel))
	return ext == ".dll" || ext == ".so" || ext == ".dylib" || strings.Contains(strings.ToLower(filepath.Base(rel)), ".so.")
}

// ScanDirectory performs deterministic static risk analysis on a staged or source package directory.
// Shared identically by both mpvhub-regtool (CI) and mpvhub client (install-time check) so zero drift occurs.
func ScanDirectory(dir string) (RiskReport, error) {
	return ScanDirectoryWithExcludes(dir, nil)
}

// ScanDirectoryWithExcludes performs deterministic static risk analysis while skipping excluded globs
// so `mpvhub-regtool pack --exclude` and `lint --exclude` match the exact archived file set.
func ScanDirectoryWithExcludes(dir string, excludes []string) (RiskReport, error) {
	var rep RiskReport
	badgeSet := make(map[string]bool)

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if p == dir {
			return nil
		}
		rel, rerr := filepath.Rel(dir, p)
		if rerr != nil {
			return rerr
		}
		rel = filepath.ToSlash(rel)
		if len(excludes) > 0 && MatchesExcludePattern(rel, excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}

		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		if isCompiledBinaryMagic(raw) {
			rep.HasNativeBinary = true
			badgeSet["native-binary"] = true
			rule := "compiled-binary"
			snip := "bundled native executable"
			if isNativeLibExt(rel) {
				rule = "native-lib"
				snip = "bundled native shared library"
			}
			rep.Findings = append(rep.Findings, RiskFinding{
				File:    rel,
				Rule:    rule,
				Badge:   "native-binary",
				Snippet: snip,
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
			for _, wp := range scriptWarningPatterns {
				if wp.re.MatchString(line) {
					snip := trim
					if len(snip) > 96 {
						snip = snip[:96] + "..."
					}
					rep.Warnings = append(rep.Warnings, RiskFinding{
						File:    rel,
						Line:    idx + 1,
						Rule:    wp.rule,
						Badge:   "warning",
						Snippet: snip + " (prefer named @<ns>_<slug> vf/af add/remove filters)",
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
