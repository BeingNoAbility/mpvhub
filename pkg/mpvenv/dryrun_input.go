package mpvenv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reInputLogLine   = regexp.MustCompile(`^\[\s*\d+\.\d+\]\[([efw])\]\[input\]\s+(.*)$`)
	reInputCmdAt     = regexp.MustCompile(`^Command was defined at\s+(.+\.conf):(\d+)\.?$`)
	reInputPathRef   = regexp.MustCompile(`(?:[A-Za-z]:)?[^\s'"]*[/\\]([^/\\\s'":]+\.conf):(\d+)`)
	reInputLineStrip = regexp.MustCompile(`\.conf:\d+`)
)

func sanitizeInputDryRunMessage(msg string) string {
	return strings.TrimSpace(reInputPathRef.ReplaceAllString(msg, "$1:$2"))
}

func attachDefinedAtLocation(issues []DryRunIssue, file string, lineNo int) bool {
	attached := false
	for i := len(issues) - 1; i >= 0; i-- {
		if issues[i].Severity != "error" || issues[i].Line != 0 {
			break
		}
		issues[i].File = file
		issues[i].Line = lineNo
		attached = true
	}
	return attached
}

// ParseInputConfDryRunLog extracts structured [e][input] and [w][input] diagnostics from mpv's
// --log-file output, attaching paired "Command was defined at <file>:<line>." references to the
// preceding input error(s) and redacting host temporary directory paths.
func ParseInputConfDryRunLog(raw string, exitCode int) DryRunResult {
	res := DryRunResult{
		OK:       exitCode == 0,
		ExitCode: exitCode,
		RawLog:   strings.TrimSpace(raw),
	}
	type issueKey struct {
		sev  string
		file string
		line int
		msg  string
	}
	seen := make(map[issueKey]bool)

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trim := strings.TrimSpace(line)
		m := reInputLogLine.FindStringSubmatch(trim)
		if m == nil {
			continue
		}
		lvl := m[1]
		body := sanitizeInputDryRunMessage(m[2])
		if body == "" {
			continue
		}
		if dm := reInputCmdAt.FindStringSubmatch(body); dm != nil {
			file := filepath.Base(strings.ReplaceAll(dm[1], `\`, "/"))
			ln, _ := strconv.Atoi(dm[2])
			if attachDefinedAtLocation(res.Issues, file, ln) {
				continue
			}
		}

		sev := "warning"
		if lvl == "e" || lvl == "f" {
			sev = "error"
			res.OK = false
		}
		issue := DryRunIssue{Severity: sev, Message: body}
		if fm := reFileLineRef.FindStringSubmatch(body); fm != nil {
			issue.File = fm[1]
			issue.Line, _ = strconv.Atoi(fm[2])
		}
		key := issueKey{sev: issue.Severity, file: issue.File, line: issue.Line, msg: issue.Message}
		if seen[key] {
			continue
		}
		seen[key] = true
		res.Issues = append(res.Issues, issue)
	}

	if exitCode != 0 && len(res.Issues) == 0 {
		res.OK = false
		res.Issues = append(res.Issues, DryRunIssue{
			Severity: "error",
			Message:  fmt.Sprintf("mpv exited with code %d", exitCode),
		})
	}
	return res
}

// DryRunInputConf validates an input.conf payload against the real local mpv binary using
// zero-lavfi ~3ms flags (`--no-config --frames=0 --input-conf=<tmp> --log-file=<log>`),
// parsing `[e][input]` and `[w][input]` lines without trusting exit code 0 alone.
func DryRunInputConf(ctx context.Context, mpvBin, inputConfContent string) (DryRunResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(mpvBin) == "" {
		var ok bool
		mpvBin, ok = DiscoverBinary("")
		if !ok {
			return DryRunResult{OK: false}, fmt.Errorf("mpv executable not found")
		}
	}
	tmpDir, err := os.MkdirTemp("", "mpvhub-inputdryrun-*")
	if err != nil {
		return DryRunResult{}, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	inputPath := filepath.Join(tmpDir, "input.conf")
	logPath := filepath.Join(tmpDir, "dryrun.log")
	if werr := os.WriteFile(inputPath, []byte(inputConfContent), 0o600); werr != nil {
		return DryRunResult{}, werr
	}

	consoleFlag := resolveDisableConsoleFlag(ctx, mpvBin)

	cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := BuildMpvCommand(
		cctx,
		mpvBin,
		[]string{tmpDir},
		"--no-config",
		"--osc=no",
		"--load-scripts=no",
		"--load-stats-overlay=no",
		consoleFlag,
		"--idle=no",
		"--force-window=no",
		"--vo=null",
		"--ao=null",
		"--frames=0",
		"--input-conf="+inputPath,
		"--log-file="+logPath,
	)
	outBytes, runErr := cmd.CombinedOutput()
	exitCode := 0
	if runErr != nil {
		var ee *exec.ExitError
		if errors.As(runErr, &ee) {
			exitCode = ee.ExitCode()
		} else {
			return DryRunResult{
				OK:       false,
				ExitCode: -1,
				Issues:   []DryRunIssue{{Severity: "error", Message: runErr.Error()}},
			}, nil
		}
	}

	logBytes, _ := os.ReadFile(logPath) //nolint:gosec // G304: logPath is inside our isolated dry-run temp directory
	rawLog := string(logBytes)
	if strings.TrimSpace(rawLog) == "" && len(outBytes) > 0 {
		rawLog = string(outBytes)
	}
	return ParseInputConfDryRunLog(rawLog, exitCode), nil
}

func normalizeInputDryRunSignature(msg string) string {
	s := normalizeDryRunMsg(msg)
	return reInputLineStrip.ReplaceAllString(s, ".conf:<line>")
}

// DryRunInputConfDiff validates nextContent against real mpv and, when errors occur, compares
// against curContent so pre-existing user input.conf errors downgrade to "[pre-existing]"
// warnings while newly introduced errors still fail validation (OK=false).
func DryRunInputConfDiff(ctx context.Context, mpvBin, curContent, nextContent string) (DryRunResult, error) {
	dr, err := DryRunInputConf(ctx, mpvBin, nextContent)
	if err != nil || dr.OK {
		return dr, err
	}
	baseDR, berr := DryRunInputConf(ctx, mpvBin, curContent)
	if berr == nil && !baseDR.OK {
		baseCounts := make(map[string]int)
		for _, iss := range baseDR.Issues {
			if iss.Severity == "error" {
				baseCounts[normalizeInputDryRunSignature(iss.Message)]++
			}
		}
		if len(baseCounts) > 0 {
			hasNewErr := false
			for i := range dr.Issues {
				if dr.Issues[i].Severity != "error" {
					continue
				}
				sig := normalizeInputDryRunSignature(dr.Issues[i].Message)
				if baseCounts[sig] > 0 {
					baseCounts[sig]--
					dr.Issues[i].Severity = "warning"
					dr.Issues[i].Message = "[pre-existing] " + dr.Issues[i].Message
				} else {
					hasNewErr = true
				}
			}
			if !hasNewErr {
				dr.OK = true
			}
		}
	}
	return dr, nil
}
