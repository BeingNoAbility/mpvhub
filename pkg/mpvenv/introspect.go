package mpvenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// OptionSpec describes a single option discovered dynamically from `mpv --list-options`.
type OptionSpec struct {
	Name       string   `json:"name"`
	Type       string   `json:"type"`
	RawSpec    string   `json:"rawSpec"`
	Default    string   `json:"default,omitempty"`
	Choices    []string `json:"choices,omitempty"`
	Deprecated bool     `json:"deprecated,omitempty"`
	AliasFor   string   `json:"aliasFor,omitempty"`
	Modifiers  []string `json:"modifiers,omitempty"`
}

// Capabilities holds dynamically introspected capabilities of the local mpv binary.
type Capabilities struct {
	MpvBin       string                `json:"mpvBin"`
	VersionLine  string                `json:"versionLine"`
	Version      string                `json:"version"`
	Libplacebo   string                `json:"libplacebo,omitempty"`
	FFmpeg       string                `json:"ffmpeg,omitempty"`
	VOs          []string              `json:"vos"`
	Hwdecs       []string              `json:"hwdecs"`
	AudioDevices []string              `json:"audioDevices,omitempty"`
	Options      map[string]OptionSpec `json:"-"`
	OptionCount  int                   `json:"optionCount"`
	ProbedAt     int64                 `json:"probedAt"`
}

// DryRunIssue describes one parsed error or warning from mpv's config dry-run log.
type DryRunIssue struct {
	Severity string `json:"severity"` // error | warning
	Line     int    `json:"line,omitempty"`
	File     string `json:"file,omitempty"`
	Message  string `json:"message"`
}

// DryRunResult summarizes config validation against the real local mpv binary.
type DryRunResult struct {
	OK       bool          `json:"ok"`
	ExitCode int           `json:"exitCode"`
	Issues   []DryRunIssue `json:"issues"`
	RawLog   string        `json:"rawLog,omitempty"`
}

type capCacheKey struct {
	bin   string
	mtime int64
	size  int64
}

var (
	capCacheMu sync.Mutex
	capCache   = make(map[capCacheKey]*Capabilities)
)

var (
	reOptLine             = regexp.MustCompile(`^ --([a-zA-Z0-9][a-zA-Z0-9_-]*)\s+(.*)$`)
	reSubOptLine          = regexp.MustCompile(`^\s{2,}--([a-zA-Z0-9][a-zA-Z0-9_-]*)\s*$`)
	reTrailingBracketTags = regexp.MustCompile(`(?:\s*\[[^\]]*\])+\s*$`)
	reDefaultVal          = regexp.MustCompile(`\(default:\s*(.*?)\)\s*$`)
	reAliasFor            = regexp.MustCompile(`alias(?:\s+\[deprecated\])?\s+for\s+([a-zA-Z0-9_-]+)`)
	reSemver              = regexp.MustCompile(`mpv\s+v?([0-9]+\.[0-9]+(?:\.[0-9]+)?[^\s]*)`)
	reVersionCopyright    = regexp.MustCompile(`^mpv\s+([A-Za-z0-9][A-Za-z0-9._+-]*)\s+Copyright\b`)
	reVersionGitToken     = regexp.MustCompile(`^mpv\s+([0-9a-fA-F]{7,40}(?:-[^\s]+)?|git-[^\s]+)\b`)
	reLogError            = regexp.MustCompile(`(?i)(Error parsing option|setting option .* failed|Error in |missing closing|unparsable|Failed to open|Option .* was removed|File not found|Cannot open file|unknown profile)`)
	reLogWarning          = regexp.MustCompile(`(?i)(Warning:.*deprecated|is deprecated|was deprecated)`)
	reFileLineRef         = regexp.MustCompile(`([^/\\\s:]+\.conf):(\d+)`)
	reDryRunTmp           = regexp.MustCompile(`mpvhub-dryrun-[^/\\\s:]+`)
	reLogTimestamp        = regexp.MustCompile(`^\[\s*\d+\.\d+\]`)
)

func parseOptionChoices(rest string) []string {
	// Strip parenthetical compound clauses like "(or an integer)" or "(0 to 100)"
	var choices []string
	inParen := 0
	var token strings.Builder
	flush := func() {
		t := strings.TrimSpace(token.String())
		token.Reset()
		if t != "" {
			choices = append(choices, t)
		}
	}
	for i := 0; i < len(rest); i++ {
		switch ch := rest[i]; ch {
		case '(':
			flush()
			inParen++
		case ')':
			if inParen > 0 {
				inParen--
			}
		case ' ', '\t':
			if inParen == 0 {
				flush()
			}
		default:
			if inParen == 0 {
				token.WriteByte(ch)
			}
		}
	}
	flush()
	return choices
}

func parseOptionSpecLine(name, rawSpec string) OptionSpec {
	spec := strings.TrimSpace(rawSpec)
	opt := OptionSpec{
		Name:       name,
		RawSpec:    spec,
		Deprecated: strings.Contains(strings.ToLower(spec), "[deprecated]"),
	}
	// Strip trailing metadata tags like [deprecated], [file], [not in config files] AFTER
	// recording RawSpec/Deprecated so defaults like (default: [-+-]) stay intact while
	// (default: ...) and Type (e.g. "removed [deprecated]" -> "removed") parse cleanly.
	spec = strings.TrimSpace(reTrailingBracketTags.ReplaceAllString(spec, ""))
	if dm := reDefaultVal.FindStringSubmatch(spec); dm != nil {
		opt.Default = strings.TrimSpace(dm[1])
		spec = strings.TrimSpace(spec[:len(spec)-len(dm[0])])
	}
	if am := reAliasFor.FindStringSubmatch(spec); am != nil {
		opt.Type = "alias"
		opt.AliasFor = am[1]
		return opt
	}
	if strings.HasPrefix(spec, "Choices:") {
		opt.Type = "choices"
		opt.Choices = parseOptionChoices(strings.TrimSpace(strings.TrimPrefix(spec, "Choices:")))
		return opt
	}
	// Take first descriptor phrase before '(' or '['
	base := spec
	if idx := strings.IndexByte(base, '('); idx > 0 {
		base = strings.TrimSpace(base[:idx])
	}
	if idx := strings.IndexByte(base, '['); idx >= 0 {
		base = strings.TrimSpace(base[:idx])
	}
	opt.Type = strings.ToLower(strings.TrimSpace(base))
	return opt
}

// ParseListOptions parses the exact stdout of `mpv --list-options`, supporting indented
// modifier sub-options (e.g. --ad-lavc-o-add) and compound Choices (e.g. "Choices: inf (or an integer)").
func ParseListOptions(raw string) map[string]OptionSpec {
	opts := make(map[string]OptionSpec, 512)
	var lastParent string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if m := reSubOptLine.FindStringSubmatch(line); m != nil {
			if lastParent != "" {
				p := opts[lastParent]
				p.Modifiers = append(p.Modifiers, m[1])
				opts[lastParent] = p
			}
			continue
		}
		m := reOptLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		lastParent = name
		opts[name] = parseOptionSpecLine(name, m[2])
	}
	return opts
}

// ParseVOHelp parses `mpv --vo=help` into available video output names.
func ParseVOHelp(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// ParseHwdecHelp parses `mpv --hwdec=help` into deduplicated hwdec API names.
func ParseHwdecHelp(raw string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		name := fields[0]
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

func runQuickCmd(ctx context.Context, bin string, args ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := BuildMpvCommand(cctx, bin, nil, args...).CombinedOutput()
	if cctx.Err() != nil {
		return string(out), cctx.Err()
	}
	return string(out), err
}

// ParseVersionOutput extracts the mpv version line, normalized semver/git tag (with optional
// leading 'v' stripped, as emitted by mpv 0.42+ / shinchiro builds), libplacebo, and FFmpeg versions.
// It scans all non-empty lines until the first mpv semver match (tolerating leading Flatpak/Mesa/Vulkan
// stderr warnings), falls back strictly to `mpv <token> Copyright` or a git-hash/git-prefixed build token
// (e.g. official Windows mpv 0.37 `mpv 1c9c2f5 Copyright ...`), and finally uses the first non-empty line.
func ParseVersionOutput(raw string) (versionLine, version, libplacebo, ffmpeg string) {
	firstNonEmpty := ""
	var fallbackCopyLine, fallbackCopyVer string
	var fallbackGitLine, fallbackGitVer string
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if firstNonEmpty == "" {
			firstNonEmpty = line
		}
		if version == "" {
			if m := reSemver.FindStringSubmatch(line); m != nil {
				versionLine = line
				version = m[1]
				continue
			}
			if fallbackCopyVer == "" {
				if m := reVersionCopyright.FindStringSubmatch(line); m != nil {
					fallbackCopyLine = line
					fallbackCopyVer = m[1]
					continue
				}
			}
			if fallbackGitVer == "" {
				if m := reVersionGitToken.FindStringSubmatch(line); m != nil {
					fallbackGitLine = line
					fallbackGitVer = m[1]
					continue
				}
			}
		}
		low := strings.ToLower(line)
		if libplacebo == "" && strings.HasPrefix(low, "libplacebo version:") {
			libplacebo = strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		} else if ffmpeg == "" && strings.HasPrefix(low, "ffmpeg version:") {
			ffmpeg = strings.TrimSpace(strings.SplitN(line, ":", 2)[1])
		}
	}
	if version == "" {
		if fallbackCopyVer != "" {
			versionLine = fallbackCopyLine
			version = fallbackCopyVer
		} else if fallbackGitVer != "" {
			versionLine = fallbackGitLine
			version = fallbackGitVer
		}
	}
	if versionLine == "" {
		versionLine = firstNonEmpty
	}
	return versionLine, version, libplacebo, ffmpeg
}

// Introspect queries the local mpv binary (native or Flatpak) and caches results by binary identity.
func Introspect(ctx context.Context, mpvBin string) (*Capabilities, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(mpvBin) == "" {
		var ok bool
		mpvBin, ok = DiscoverBinary("")
		if !ok {
			return nil, fmt.Errorf("mpv executable not found")
		}
	}
	var key capCacheKey
	if IsFlatpakBinary(mpvBin) {
		key = capCacheKey{bin: mpvBin + "@" + FlatpakCommit(ctx, FlatpakAppID(mpvBin))}
	} else {
		st, err := os.Stat(mpvBin)
		if err != nil {
			return nil, err
		}
		key = capCacheKey{bin: mpvBin, mtime: st.ModTime().UnixNano(), size: st.Size()}
	}

	capCacheMu.Lock()
	if cached, ok := capCache[key]; ok {
		capCacheMu.Unlock()
		return cached, nil
	}
	capCacheMu.Unlock()

	verOut, verErr := runQuickCmd(ctx, mpvBin, "--version")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	listOut, listErr := runQuickCmd(ctx, mpvBin, "--list-options")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	voOut, voErr := runQuickCmd(ctx, mpvBin, "--vo=help")
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	hwOut, hwErr := runQuickCmd(ctx, mpvBin, "--hwdec=help")
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if verErr != nil && listErr != nil && voErr != nil && hwErr != nil {
		return nil, fmt.Errorf("mpv introspection failed: %w", verErr)
	}

	caps := &Capabilities{
		MpvBin:   mpvBin,
		VOs:      ParseVOHelp(voOut),
		Hwdecs:   ParseHwdecHelp(hwOut),
		Options:  ParseListOptions(listOut),
		ProbedAt: time.Now().UnixMilli(),
	}
	caps.OptionCount = len(caps.Options)

	caps.VersionLine, caps.Version, caps.Libplacebo, caps.FFmpeg = ParseVersionOutput(verOut)

	anyTimeout := errors.Is(verErr, context.DeadlineExceeded) ||
		errors.Is(listErr, context.DeadlineExceeded) ||
		errors.Is(voErr, context.DeadlineExceeded) ||
		errors.Is(hwErr, context.DeadlineExceeded)
	hasUsefulData := caps.OptionCount > 0 || caps.Version != "" || len(caps.VOs) > 0 || len(caps.Hwdecs) > 0
	if !hasUsefulData {
		return nil, fmt.Errorf("mpv introspection returned empty capabilities")
	}

	// Never poison capCache with canceled, timed-out, or empty probe snapshots.
	if ctx.Err() == nil && !anyTimeout && (caps.OptionCount > 0 || caps.Version != "") {
		capCacheMu.Lock()
		capCache[key] = caps
		capCacheMu.Unlock()
	}
	return caps, nil
}

// SearchOptions filters dynamically introspected mpv options by keyword (prefix match first).
func (c *Capabilities) SearchOptions(query string, limit int) []OptionSpec {
	if c == nil || len(c.Options) == 0 {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	q := strings.ToLower(strings.TrimSpace(query))
	var exact, rest []OptionSpec
	for _, opt := range c.Options {
		low := strings.ToLower(opt.Name)
		if q == "" || strings.HasPrefix(low, q) {
			exact = append(exact, opt)
		} else if strings.Contains(low, q) || strings.Contains(strings.ToLower(opt.RawSpec), q) {
			rest = append(rest, opt)
		}
	}
	sort.Slice(exact, func(i, j int) bool { return exact[i].Name < exact[j].Name })
	sort.Slice(rest, func(i, j int) bool { return rest[i].Name < rest[j].Name })
	all := append(exact, rest...)
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}

func isSkippedStageEntry(name string) bool {
	switch name {
	case "mpv.conf", ".mpvhub", "scripts", "script-opts", "watch_later":
		return true
	}
	return strings.EqualFold(name, ".git")
}

func stageSingleConfigEntry(realConfigDir, dstDir string, ent os.DirEntry) {
	name := ent.Name()
	if isSkippedStageEntry(name) {
		return
	}
	src := filepath.Join(realConfigDir, name)
	dst := filepath.Join(dstDir, name)
	isDir := ent.IsDir()
	if !isDir && ent.Type()&os.ModeSymlink != 0 {
		if st, serr := os.Stat(src); serr == nil && st.IsDir() {
			isDir = true
		}
	}
	if isDir {
		if err := os.Symlink(src, dst); err != nil {
			_ = copyDirReadOnly(src, dst, 64)
		}
		return
	}
	low := strings.ToLower(name)
	if strings.HasSuffix(low, ".conf") || strings.HasSuffix(low, ".glsl") {
		if raw, rerr := os.ReadFile(src); rerr == nil && len(raw) <= 2*1024*1024 { //nolint:gosec // G304: src is a sibling .conf/.glsl entry from realConfigDir
			_ = os.WriteFile(dst, raw, 0o600) //nolint:gosec // G703: dst is inside the isolated staging directory
		}
	}
}

// StageIsolatedConfigDir populates dstDir with staged mpv.conf + .mpvhub/managed.mpv.conf and
// safely maps sibling user configs (e.g. profiles.conf) plus shaders/ and fonts/ from realConfigDir
// so multi-file include="~~/..." setups validate and preview accurately without touching scripts/.
func StageIsolatedConfigDir(realConfigDir, dstDir, mpvConfContent, managedConfContent string) error {
	if err := os.MkdirAll(filepath.Join(dstDir, ".mpvhub"), 0o700); err != nil {
		return err
	}
	if realConfigDir = strings.TrimSpace(realConfigDir); realConfigDir != "" {
		if entries, err := os.ReadDir(realConfigDir); err == nil {
			for _, ent := range entries {
				stageSingleConfigEntry(realConfigDir, dstDir, ent)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(dstDir, "mpv.conf"), []byte(mpvConfContent), 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dstDir, ".mpvhub", "managed.mpv.conf"), []byte(managedConfContent), 0o600); err != nil {
		return err
	}
	return nil
}

func copyDirReadOnly(srcDir, dstDir string, maxFiles int) error {
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		return err
	}
	count := 0
	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best-effort staging skips unreadable files
		}
		if count >= maxFiles {
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(srcDir, p)
		if rerr != nil {
			return rerr
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dstDir, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		count++
		if raw, rerr := os.ReadFile(p); rerr == nil && len(raw) <= 4*1024*1024 { //nolint:gosec // G304: p is yielded by WalkDir inside realConfigDir
			// Use owner-writable 0600 so os.RemoveAll teardown succeeds cleanly on Windows & Unix.
			_ = os.WriteFile(target, raw, 0o600) //nolint:gosec // G703: target is derived from filepath.Rel inside isolated dstDir
		}
		return nil
	})
}

// DisableConsoleFlag returns "--load-console=no" when caps reports mpv 0.40+ support for
// --load-console, falling back to "--load-osd-console=no" on mpv 0.37-0.39 or unknown caps.
func DisableConsoleFlag(caps *Capabilities) string {
	if caps != nil {
		if opt, ok := caps.Options["load-console"]; ok && opt.Type != "removed" {
			return "--load-console=no"
		}
	}
	return "--load-osd-console=no"
}

func resolveDisableConsoleFlag(ctx context.Context, mpvBin string) string {
	if caps, err := Introspect(ctx, mpvBin); err == nil {
		return DisableConsoleFlag(caps)
	}
	return "--load-osd-console=no"
}

// DryRunConfig validates staged mpv.conf + .mpvhub/managed.mpv.conf against the real mpv binary
// inside an isolated --config-dir (NEVER passing --no-config, which disables ~~/ expansion!) and
// parses --log-file + stderr (NEVER trusting exit==0 alone, since mpv 0.37 exits 0 on invalid options).
func DryRunConfig(ctx context.Context, mpvBin, realConfigDir, mpvConfContent, managedConfContent string) (DryRunResult, error) {
	if strings.TrimSpace(mpvBin) == "" {
		var ok bool
		mpvBin, ok = DiscoverBinary("")
		if !ok {
			return DryRunResult{OK: false}, fmt.Errorf("mpv executable not found")
		}
	}
	tmpDir, err := os.MkdirTemp("", "mpvhub-dryrun-*")
	if err != nil {
		return DryRunResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	if err := StageIsolatedConfigDir(realConfigDir, tmpDir, mpvConfContent, managedConfContent); err != nil {
		return DryRunResult{}, err
	}
	logPath := filepath.Join(tmpDir, "dryrun.log")
	consoleFlag := resolveDisableConsoleFlag(ctx, mpvBin)

	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := BuildMpvCommand(
		cctx,
		mpvBin,
		[]string{tmpDir, realConfigDir},
		"--config-dir="+tmpDir,
		"--load-scripts=no",
		"--load-stats-overlay=no",
		consoleFlag,
		"--idle=no",
		"--force-window=no",
		"--vo=null",
		"--ao=null",
		"--frames=0",
		"--terminal=yes",
		"--msg-level=all=warn",
		"--log-file="+logPath,
	)
	outBytes, runErr := cmd.CombinedOutput()
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return DryRunResult{OK: false, ExitCode: -1, Issues: []DryRunIssue{{Severity: "error", Message: runErr.Error()}}}, nil
		}
	}

	logBytes, _ := os.ReadFile(logPath) //nolint:gosec // G304: logPath is inside our isolated dry-run temp directory
	combined := string(logBytes)
	if len(outBytes) > 0 {
		if combined != "" {
			combined += "\n"
		}
		combined += string(outBytes)
	}
	return ParseDryRunLog(combined, exitCode), nil
}

func normalizeDryRunMsg(msg string) string {
	s := reLogTimestamp.ReplaceAllString(strings.TrimSpace(msg), "")
	return reDryRunTmp.ReplaceAllString(strings.TrimSpace(s), "<dryrun>")
}

// DryRunConfigDiff validates staged mpv.conf + managed.mpv.conf against real mpv.
// When the staged dry-run reports errors, it runs a baseline dry-run on the existing disk config
// and only blocks on errors newly introduced by the staged changes (downgrading pre-existing user
// config errors to warnings so unrelated saves are never falsely blocked).
func DryRunConfigDiff(ctx context.Context, mpvBin, realConfigDir, curMpvConf, curManagedConf, nextMpvConf, nextManagedConf string) (DryRunResult, error) {
	dr, err := DryRunConfig(ctx, mpvBin, realConfigDir, nextMpvConf, nextManagedConf)
	if err != nil || dr.OK {
		return dr, err
	}
	baseDR, berr := DryRunConfig(ctx, mpvBin, realConfigDir, curMpvConf, curManagedConf)
	if berr != nil || baseDR.OK {
		return dr, nil //nolint:nilerr // baseline probe failure falls back to reporting the staged dry-run result
	}
	baseErrs := make(map[string]bool)
	for _, iss := range baseDR.Issues {
		if iss.Severity == "error" {
			baseErrs[normalizeDryRunMsg(iss.Message)] = true
		}
	}
	if len(baseErrs) == 0 {
		return dr, nil
	}
	hasNewErr := false
	for i := range dr.Issues {
		if dr.Issues[i].Severity != "error" {
			continue
		}
		if baseErrs[normalizeDryRunMsg(dr.Issues[i].Message)] {
			dr.Issues[i].Severity = "warning"
			dr.Issues[i].Message = "[pre-existing] " + dr.Issues[i].Message
		} else {
			hasNewErr = true
		}
	}
	if !hasNewErr {
		dr.OK = true
	}
	return dr, nil
}

// ParseDryRunLog extracts structured errors and warnings from mpv dry-run output.
func ParseDryRunLog(raw string, exitCode int) DryRunResult {
	res := DryRunResult{
		OK:       exitCode == 0,
		ExitCode: exitCode,
		RawLog:   strings.TrimSpace(raw),
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" {
			continue
		}
		if strings.Contains(trim, "No files played") {
			continue
		}
		sev := ""
		if reLogError.MatchString(trim) {
			sev = "error"
			res.OK = false
		} else if reLogWarning.MatchString(trim) {
			sev = "warning"
		}
		if sev == "" {
			continue
		}
		if seen[trim] {
			continue
		}
		seen[trim] = true
		issue := DryRunIssue{Severity: sev, Message: trim}
		if fm := reFileLineRef.FindStringSubmatch(trim); fm != nil {
			issue.File = fm[1]
			var ln int
			_, _ = fmt.Sscanf(fm[2], "%d", &ln)
			issue.Line = ln
		}
		res.Issues = append(res.Issues, issue)
	}
	if exitCode != 0 && len(res.Issues) == 0 {
		res.Issues = append(res.Issues, DryRunIssue{
			Severity: "error",
			Message:  fmt.Sprintf("mpv exited with code %d", exitCode),
		})
	}
	return res
}
