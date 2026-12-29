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
	luaExts   = map[string]bool{".lua": true}
	jsExts    = map[string]bool{".js": true, ".mjs": true}
	pyExts    = map[string]bool{".py": true}
	shellExts = map[string]bool{".sh": true, ".ps1": true, ".bat": true, ".cmd": true}
)

const mpvCmdPrefixRe = `(?:(?:no-osd|osd-bar|osd-msg|osd-msg-bar|osd-auto|raw|expand-properties|repeatable|async|sync|scalable|nonscalable)\s+)*`

var scriptCapabilityPatterns = []capPattern{
	// native-binary (FFI / native shared library loading)
	{rule: "ffi.load", capability: "native-binary", exts: luaExts, re: regexp.MustCompile(`\bffi\.load\s*\(`)},
	{rule: "lua.ffi", capability: "native-binary", exts: luaExts, re: regexp.MustCompile(`\brequire\s*\(?\s*(?:["']ffi["']|\[\[ffi\]\])|\bffi\.(?:C\b|cdef\b)`)},
	{rule: "lua.loadlib", capability: "native-binary", exts: luaExts, re: regexp.MustCompile(`\bpackage\.loadlib\s*\(`)},
	{rule: "ctypes.cdll", capability: "native-binary", exts: pyExts, re: regexp.MustCompile(`\bctypes\.(?:CDLL|WinDLL|OleDLL|cdll\.LoadLibrary|windll\.LoadLibrary)\b|\bfrom\s+ctypes\s+import\s+[^#\n]*\b(?:CDLL|WinDLL|OleDLL)\b`)},

	// subprocess (external process execution)
	{rule: "os.execute", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`\bos\.execute\s*\(`)},
	{rule: "io.popen", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`\bio\.popen\s*\(`)},
	{rule: "mp.subprocess", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`(?:"|')subprocess(?:"|')|mp\.command_native(?:_async)?\s*\(\s*\{[^}]*name\s*=\s*["']subprocess["']|\b(?:mp\.)?utils\.subprocess(?:_detached)?\s*\(`)},
	{rule: "mp.subprocess", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`(?:"|')subprocess(?:"|')|mp\.command_native(?:_async)?\s*\(\s*\{[^}]*name\s*:\s*["']subprocess["']|\b(?:mp\.)?utils\.subprocess(?:_detached)?\s*\(`)},
	{rule: "mp.run", capability: "subprocess", exts: luaExts, re: regexp.MustCompile(`mp\.commandv?\s*\(\s*(?:"(?:[^"\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|["';])|'(?:[^'\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|[';])|\[\[(?:[^\]\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|\]\]|;))|mp\.command_native(?:_async)?\s*\(\s*\{\s*(?:(?:name|command)\s*=\s*\{?\s*)?(?:["']run["']|\[\[run\]\])`)},
	{rule: "mp.run", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`mp\.commandv?\s*\(\s*(?:"(?:[^"\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|["';])|'(?:[^'\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|[';])|` + "`" + `(?:[^` + "`" + `\n]*;\s*)?\s*` + mpvCmdPrefixRe + `(?:run|subprocess)(?:\s|` + "`" + `|;))|mp\.command_native(?:_async)?\s*\(\s*[\{\[]\s*(?:(?:name|command)\s*:\s*[\{\[]?\s*)?["'` + "`" + `]run["'` + "`" + `]`)},
	{rule: "py.subprocess", capability: "subprocess", exts: pyExts, re: regexp.MustCompile(`\b(?:import\s+subprocess|from\s+subprocess\s+import|subprocess\.(?:Popen|run|call|check_output|check_call)|os\.system\s*\(|os\.popen\s*\()`)},
	{rule: "js.child_process", capability: "subprocess", exts: jsExts, re: regexp.MustCompile(`\bchild_process\b`)},

	// network (real outbound network clients only — local loopback ext-v1 HTTP servers are NOT flagged!)
	{rule: "network-cli", capability: "network", re: regexp.MustCompile(`(?i)["'](?:curl|wget|Invoke-WebRequest)["']`)},
	{rule: "shell.network", capability: "network", exts: shellExts, re: regexp.MustCompile(`(?i)\b(?:curl|wget|Invoke-WebRequest|Invoke-RestMethod)\b`)},
	{rule: "lua.network", capability: "network", exts: luaExts, re: regexp.MustCompile(`require\s*\(?\s*["'](?:socket|socket\.http|ssl\.https|http\.request|ltn12)["']`)},
	{rule: "js.network", capability: "network", exts: jsExts, re: regexp.MustCompile(`\b(?:fetch\s*\(|XMLHttpRequest\b)`)},
	{rule: "py.network", capability: "network", exts: pyExts, re: regexp.MustCompile(`\b(?:urllib\.request|from\s+urllib\s+import\b|http\.client|import\s+requests\b|from\s+requests\b|import\s+httpx\b|from\s+httpx\b|import\s+aiohttp\b|from\s+aiohttp\b|socket\.create_connection\s*\()`)},

	// fs-write (disk file mutation / deletion)
	{rule: "lua.io-write", capability: "fs-write", exts: luaExts, re: regexp.MustCompile(`\bio\.open\s*\((?:[^,();\n]|\([^()]*\)|\n){1,200},\s*["'](?:[wa]|r\+b?|rb\+)`)},
	{rule: "lua.os-fs", capability: "fs-write", exts: luaExts, re: regexp.MustCompile(`\bos\.(?:remove|rename)\s*\(`)},
	{rule: "js.mp-write", capability: "fs-write", exts: jsExts, re: regexp.MustCompile(`\bmp\.utils\.write_file\s*\(`)},
	{rule: "py.fs-write", capability: "fs-write", exts: pyExts, re: regexp.MustCompile(`\b(?:(?:io\.)?open\s*\((?:[^,();\n]|\([^()]*\)|\n){1,200},\s*(?:mode\s*=\s*)?["'](?:[wax]|r\+b?|rb\+|b[wax]|br\+)|os\.(?:O_WRONLY|O_RDWR)\b|os\.(?:remove|unlink|replace|rename|makedirs)\s*\(|shutil\.(?:rmtree|move|copy2?)\s*\()|\.(?:write_text|write_bytes)\s*\(`)},

	// dynamic-code (runtime code loading / eval)
	{rule: "lua.dynamic-code", capability: "dynamic-code", exts: luaExts, re: regexp.MustCompile(`\b(?:loadstring|dofile|loadfile)\s*\(|\bload\s*\(`)},
	{rule: "js.dynamic-code", capability: "dynamic-code", exts: jsExts, re: regexp.MustCompile(`\b(?:eval\s*\(|new\s+Function\s*\()`)},
	{rule: "py.dynamic-code", capability: "dynamic-code", exts: pyExts, re: regexp.MustCompile(`\b(?:eval|exec|__import__|importlib\.import_module)\s*\(|\bfrom\s+importlib\s+import\b`)},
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
	return shellExts[ext]
}

// shebangInterpreterExt inspects the first `#!` line of an extensionless script and returns
// the matching script extension so the body is audited with the corresponding language rules.
func shebangInterpreterExt(firstLine string) string {
	line := strings.TrimSpace(strings.TrimPrefix(firstLine, "#!"))
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return ".sh"
	}
	interp := strings.ToLower(filepath.Base(fields[0]))
	if interp == "env" {
		for _, tok := range fields[1:] {
			if strings.HasPrefix(tok, "-") || strings.Contains(tok, "=") {
				continue
			}
			interp = strings.ToLower(filepath.Base(tok))
			break
		}
	}
	switch {
	case strings.HasPrefix(interp, "python"):
		return ".py"
	case interp == "node" || interp == "nodejs" || interp == "deno" || interp == "bun":
		return ".js"
	case strings.HasPrefix(interp, "lua"):
		return ".lua"
	case interp == "pwsh" || interp == "powershell":
		return ".ps1"
	default:
		return ".sh"
	}
}

func computeLineStarts(s string) []int {
	starts := []int{0}
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func lineNumberAt(lineStarts []int, offset int) int {
	// Returns 1-based line number containing byte offset.
	return sort.Search(len(lineStarts), func(i int) bool { return lineStarts[i] > offset })
}

func truncateSnippet(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 96 {
		return s[:96] + "..."
	}
	return s
}

func snippetForMatch(cleaned string, lineStarts []int, lineNum int, matchStart, matchEnd int) string {
	if lineNum >= 1 && lineNum <= len(lineStarts) {
		ls := lineStarts[lineNum-1]
		le := len(cleaned)
		if lineNum < len(lineStarts) {
			le = lineStarts[lineNum] - 1
		}
		if trim := strings.TrimSpace(cleaned[ls:le]); trim != "" {
			return truncateSnippet(trim)
		}
	}
	raw := strings.Join(strings.Fields(cleaned[matchStart:matchEnd]), " ")
	return truncateSnippet(raw)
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

type lineRuleKey struct {
	line int
	rule string
}

func classifyAndRecordScriptHeader(rel string, raw []byte, rep *RiskReport, capSet map[string]bool) string {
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
		return ext
	}
	if ext == "" && bytes.HasPrefix(raw, []byte("#!")) {
		firstLine := string(raw)
		if nl := strings.IndexByte(firstLine, '\n'); nl >= 0 {
			firstLine = firstLine[:nl]
		}
		firstLine = strings.TrimRight(firstLine, "\r")
		rep.HasSubprocess = true
		capSet["subprocess"] = true
		rep.Findings = append(rep.Findings, RiskFinding{
			File:       rel,
			Line:       1,
			Rule:       "shebang-script",
			Capability: "subprocess",
			Snippet:    truncateSnippet(firstLine),
		})
		return shebangInterpreterExt(firstLine)
	}
	return ext
}

func isScannableScriptExt(ext string) bool {
	return ext == ".lua" || ext == ".js" || ext == ".mjs" || ext == ".py" || isShellScriptExt(ext)
}

func scanScriptCapabilities(rel, cleaned, scanExt string, lineStarts []int, rep *RiskReport, capSet map[string]bool) {
	seenFinding := make(map[lineRuleKey]bool)
	for _, pat := range scriptCapabilityPatterns {
		if pat.exts != nil && !pat.exts[scanExt] {
			continue
		}
		for _, loc := range pat.re.FindAllStringIndex(cleaned, -1) {
			lineNum := lineNumberAt(lineStarts, loc[0])
			key := lineRuleKey{line: lineNum, rule: pat.rule}
			if seenFinding[key] {
				continue
			}
			seenFinding[key] = true
			capSet[pat.capability] = true
			if pat.capability == "subprocess" {
				rep.HasSubprocess = true
			}
			if pat.capability == "native-binary" {
				rep.HasNativeBinary = true
			}
			rep.Findings = append(rep.Findings, RiskFinding{
				File:       rel,
				Line:       lineNum,
				Rule:       pat.rule,
				Capability: pat.capability,
				Snippet:    snippetForMatch(cleaned, lineStarts, lineNum, loc[0], loc[1]),
			})
		}
	}
}

func scanScriptWarnings(rel, cleaned string, lineStarts []int, rep *RiskReport) {
	seenWarn := make(map[lineRuleKey]bool)
	for _, wp := range scriptWarningPatterns {
		for _, loc := range wp.re.FindAllStringIndex(cleaned, -1) {
			lineNum := lineNumberAt(lineStarts, loc[0])
			key := lineRuleKey{line: lineNum, rule: wp.rule}
			if seenWarn[key] {
				continue
			}
			seenWarn[key] = true
			rep.Warnings = append(rep.Warnings, RiskFinding{
				File:       rel,
				Line:       lineNum,
				Rule:       wp.rule,
				Capability: "warning",
				Snippet:    snippetForMatch(cleaned, lineStarts, lineNum, loc[0], loc[1]) + " (prefer named @<ns>_<slug> vf/af add/remove filters)",
			})
		}
	}
}

func scanSingleFile(p, rel string, rep *RiskReport, capSet map[string]bool) error {
	raw, err := os.ReadFile(p) //nolint:gosec // G304: file path walked directly under scan root directory
	if err != nil {
		return err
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

	scanExt := classifyAndRecordScriptHeader(rel, raw, rep, capSet)
	if !isScannableScriptExt(scanExt) {
		return nil
	}

	cleaned := stripBlockComments(strings.ReplaceAll(string(raw), "\r\n", "\n"), scanExt)
	lineStarts := computeLineStarts(cleaned)
	scanScriptCapabilities(rel, cleaned, scanExt, lineStarts, rep, capSet)
	if scanExt == ".lua" || scanExt == ".js" || scanExt == ".mjs" {
		scanScriptWarnings(rel, cleaned, lineStarts, rep)
	}
	return nil
}

// ScanDirectoryWithExcludes performs deterministic static capability analysis while skipping excluded globs
// so `mpvhub-regtool pack --exclude` and `lint --exclude` match the exact archived file set.
func ScanDirectoryWithExcludes(dir string, excludes []string) (RiskReport, error) {
	rep := RiskReport{
		Capabilities: []string{},
	}
	capSet := make(map[string]bool)

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || p == dir {
			return werr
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
		return scanSingleFile(p, rel, &rep, capSet)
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
	defer func() { _ = os.RemoveAll(tmpDir) }()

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
