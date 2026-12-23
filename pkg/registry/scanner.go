package registry

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ObjectiveCapabilities enumerates the 5 machine-audited capability categories produced by scanner.go.
var ObjectiveCapabilities = map[string]bool{
	"native-binary": true,
	"subprocess":    true,
	"network":       true,
	"fs-write":      true,
	"dynamic-code":  true,
}

type capPattern struct {
	rule       string
	capability string
	exts       map[string]bool // nil = all text script extensions
	re         *regexp.Regexp
}

var (
	luaExts = map[string]bool{".lua": true}
	jsExts  = map[string]bool{".js": true, ".mjs": true}
	pyExts  = map[string]bool{".py": true}
)

var scriptCapabilityPatterns = []capPattern{
	// native-binary (FFI / native shared library loading)
	{rule: "ffi.load", capability: "native-binary", exts: luaExts, re: regexp.MustCompile(`\bffi\.load\s*\(`)},
	{rule: "ctypes.cdll", capability: "native-binary", exts: pyExts, re: regexp.MustCompile(`\bctypes\.(?:CDLL|WinDLL|OleDLL|cdll\.LoadLibrary|windll\.LoadLibrary)\b`)},

	// subprocess (external process execution)
	{rule: "os.execute", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`\bos\.execute\s*\(`)},
	{rule: "io.popen", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`\bio\.popen\s*\(`)},
	{rule: "mp.subprocess", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`(?:"|')subprocess(?:"|')|mp\.command_native(?:_async)?\s*\(\s*\{[^}]*name\s*=\s*["']subprocess["']`)},
	{rule: "mp.subprocess", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`(?:"|')subprocess(?:"|')|mp\.command_native(?:_async)?\s*\(\s*\{[^}]*name\s*:\s*["']subprocess["']`)},
	{rule: "mp.run", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`mp\.command[v]?\s*\(\s*["']run["']`)},
	{rule: "mp.run", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`mp\.command[v]?\s*\(\s*["']run["']`)},
	{rule: "py.subprocess", capability: "subprocess", exts: pyExts, re: regexp.MustCompile(`\b(?:import\s+subprocess|from\s+subprocess\s+import|subprocess\.(?:Popen|run|call|check_output|check_call)|os\.system\s*\(|os\.popen\s*\()`)},
	{rule: "js.child_process", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`\bchild_process\b`)},

	// network (real outbound network clients only — local loopback ext-v1 HTTP servers are NOT flagged!)
	{rule: "network-cli", capability: "network", re: regexp.MustCompile(`(?i)["'](?:curl|wget|Invoke-WebRequest)["']`)},
	{rule: "lua.network", capability: "network", exts: luaExts, re: regexp.MustCompile(`require\s*\(?\s*["'](?:socket|socket\.http|ssl\.https|http\.request|ltn12)["']`)},
	{rule: "js.network", capability: "network", exts: jsExts, re: regexp.MustCompile(`\b(?:fetch\s*\(|XMLHttpRequest\b)`)},
	{rule: "py.network", capability: "network", exts: pyExts, re: regexp.MustCompile(`\b(?:urllib\.request|http\.client|import\s+requests\b|from\s+requests\b|import\s+httpx\b|from\s+httpx\b|import\s+aiohttp\b|socket\.create_connection\s*\()`)},

	// fs-write (disk file mutation / deletion)
	{rule: "lua.io-write", capability: "fs-write", exts: luaExts, re: regexp.MustCompile(`\bio\.open\s*\([^,\n]+,\s*["'][wa]`)},
	{rule: "lua.os-fs", capability: "fs-write", exts: luaExts, re: regexp.MustCompile(`\bos\.(?:remove|rename)\s*\(`)},
	{rule: "js.mp-write", capability: "fs-write", exts: jsExts, re: regexp.MustCompile(`\bmp\.utils\.write_file\s*\(`)},
	{rule: "py.fs-write", capability: "fs-write", exts: pyExts, re: regexp.MustCompile(`\b(?:open\s*\([^,\n]+,\s*["'][wax]|os\.(?:remove|unlink|replace|rename|makedirs)\s*\(|shutil\.(?:rmtree|move|copy2?)\s*\()|\.(?:write_text|write_bytes)\s*\(`)},

	// dynamic-code (runtime code loading / eval)
	{rule: "lua.dynamic-code", capability: "dynamic-code", exts: luaExts, re: regexp.MustCompile(`\b(?:loadstring|dofile|loadfile)\s*\(|\bload\s*\(`)},
	{rule: "js.dynamic-code", capability: "dynamic-code", exts: jsExts, re: regexp.MustCompile(`\b(?:eval\s*\(|new\s+Function\s*\()`)},
	{rule: "py.dynamic-code", capability: "dynamic-code", exts: pyExts, re: regexp.MustCompile(`\b(?:eval|exec|__import__)\s*\(`)},
}

var scriptWarningPatterns = []capPattern{
	{rule: "direct-vf-af-set", capability: "warning", re: regexp.MustCompile(`\bmp\.set_property(?:_native)?\s*\(\s*["'](?:vf|af)["']`)},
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

func isShellScriptExt(ext string) bool {
	return ext == ".sh" || ext == ".ps1" || ext == ".bat" || ext == ".cmd"
}

// stripBlockComments removes Lua (--[[...]] / --[=[...]=]) or JS (/*...*/) block comments
// while preserving exact newline counts so line numbers in findings remain 100% accurate.
func stripBlockComments(src, ext string) string {
	var out strings.Builder
	out.Grow(len(src))
	n := len(src)
	i := 0
	if ext == ".lua" {
		for i < n {
			if i+3 < n && src[i] == '-' && src[i+1] == '-' && src[i+2] == '[' {
				j := i + 3
				eqs := 0
				for j < n && src[j] == '=' {
					eqs++
					j++
				}
				if j < n && src[j] == '[' {
					closeTok := "]" + strings.Repeat("=", eqs) + "]"
					end := strings.Index(src[j+1:], closeTok)
					if end >= 0 {
						block := src[i : j+1+end+len(closeTok)]
						for k := 0; k < len(block); k++ {
							if block[k] == '\n' {
								out.WriteByte('\n')
							}
						}
						i = j + 1 + end + len(closeTok)
						continue
					}
				}
			}
			out.WriteByte(src[i])
			i++
		}
		return out.String()
	}
	if ext == ".js" || ext == ".mjs" {
		for i < n {
			if i+1 < n && src[i] == '/' && src[i+1] == '*' {
				end := strings.Index(src[i+2:], "*/")
				if end >= 0 {
					block := src[i : i+2+end+2]
					for k := 0; k < len(block); k++ {
						if block[k] == '\n' {
							out.WriteByte('\n')
						}
					}
					i = i + 2 + end + 2
					continue
				}
			}
			out.WriteByte(src[i])
			i++
		}
		return out.String()
	}
	return src
}

// CapabilitiesSubset reports whether every capability in scanned is declared in declared.
func CapabilitiesSubset(scanned, declared []string) (bool, []string) {
	allow := make(map[string]bool, len(declared))
	for _, c := range declared {
		allow[c] = true
	}
	var undeclared []string
	for _, c := range scanned {
		if !allow[c] {
			undeclared = append(undeclared, c)
		}
	}
	sort.Strings(undeclared)
	return len(undeclared) == 0, undeclared
}

// ScanDirectory performs deterministic static capability analysis on a staged or source package directory.
// Shared identically by both mpvhub-regtool (CI) and mpvhub client (install-time check) so zero drift occurs.
func ScanDirectory(dir string) (RiskReport, error) {
	return ScanDirectoryWithExcludes(dir, nil)
}

// ScanDirectoryWithExcludes performs deterministic static capability analysis while skipping excluded globs
// so `mpvhub-regtool pack --exclude` and `lint --exclude` match the exact archived file set.
func ScanDirectoryWithExcludes(dir string, excludes []string) (RiskReport, error) {
	rep := RiskReport{
		Capabilities: []string{},
	}
	capSet := make(map[string]bool)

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
		if isCompiledBinaryMagic(raw) || isNativeLibExt(rel) {
			rep.HasNativeBinary = true
			capSet["native-binary"] = true
			rule := "compiled-binary"
			snip := "bundled native executable"
			if isNativeLibExt(rel) {
				rule = "native-lib"
				snip = "bundled native shared library"
			}
			rep.Findings = append(rep.Findings, RiskFinding{
				File:       rel,
				Rule:       rule,
				Capability: "native-binary",
				Snippet:    snip,
			})
			return nil
		}

		ext := strings.ToLower(filepath.Ext(rel))
		if isShellScriptExt(ext) {
			rep.HasSubprocess = true
			capSet["subprocess"] = true
			rep.Findings = append(rep.Findings, RiskFinding{
				File:       rel,
				Rule:       "shell-script",
				Capability: "subprocess",
				Snippet:    "bundled shell/batch script (" + ext + ")",
			})
		}
		if ext != ".lua" && ext != ".js" && ext != ".mjs" && ext != ".py" && !isShellScriptExt(ext) {
			return nil
		}

		cleaned := stripBlockComments(strings.ReplaceAll(string(raw), "\r\n", "\n"), ext)
		lines := strings.Split(cleaned, "\n")
		for idx, line := range lines {
			trim := strings.TrimSpace(line)
			if trim == "" {
				continue
			}
			if (ext == ".lua" && strings.HasPrefix(trim, "--")) ||
				((ext == ".js" || ext == ".mjs") && strings.HasPrefix(trim, "//")) ||
				((ext == ".py" || ext == ".sh" || ext == ".ps1") && strings.HasPrefix(trim, "#")) {
				continue
			}
			for _, pat := range scriptCapabilityPatterns {
				if pat.exts != nil && !pat.exts[ext] {
					continue
				}
				if pat.re.MatchString(line) {
					capSet[pat.capability] = true
					if pat.capability == "subprocess" {
						rep.HasSubprocess = true
					}
					if pat.capability == "native-binary" {
						rep.HasNativeBinary = true
					}
					snip := trim
					if len(snip) > 96 {
						snip = snip[:96] + "..."
					}
					rep.Findings = append(rep.Findings, RiskFinding{
						File:       rel,
						Line:       idx + 1,
						Rule:       pat.rule,
						Capability: pat.capability,
						Snippet:    snip,
					})
				}
			}
			if ext == ".lua" || ext == ".js" || ext == ".mjs" {
				for _, wp := range scriptWarningPatterns {
					if wp.re.MatchString(line) {
						snip := trim
						if len(snip) > 96 {
							snip = snip[:96] + "..."
						}
						rep.Warnings = append(rep.Warnings, RiskFinding{
							File:       rel,
							Line:       idx + 1,
							Rule:       wp.rule,
							Capability: "warning",
							Snippet:    snip + " (prefer named @<ns>_<slug> vf/af add/remove filters)",
						})
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return rep, err
	}

	for c := range capSet {
		rep.Capabilities = append(rep.Capabilities, c)
	}
	sort.Strings(rep.Capabilities)
	return rep, nil
}

// ScanArchive extracts a .tar.gz / .tgz / .zip archive into a temporary directory (verifying archive safety)
// and runs ScanDirectory on the extracted files.
func ScanArchive(archivePath string) (RiskReport, error) {
	tmpDir, err := os.MkdirTemp("", "mpvhub-scan-*")
	if err != nil {
		return RiskReport{}, err
	}
	defer os.RemoveAll(tmpDir)

	sha, err := HashFileSHA256(archivePath)
	if err != nil {
		return RiskReport{}, err
	}
	format := "tar.gz"
	if strings.HasSuffix(strings.ToLower(archivePath), ".zip") {
		format = "zip"
	}
	if _, err := VerifyAndExtract(archivePath, sha, format, tmpDir, nil); err != nil {
		return RiskReport{}, fmt.Errorf("extract archive for scan: %w", err)
	}
	return ScanDirectory(tmpDir)
}
