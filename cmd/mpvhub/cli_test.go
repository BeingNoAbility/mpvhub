package main

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func TestHelpTokensAndUsageOutput(t *testing.T) {
	for _, tok := range []string{"-h", "--help", "-help", "help"} {
		if !isHelpToken(tok) {
			t.Fatalf("expected isHelpToken(%q) = true", tok)
		}
	}
	for _, tok := range []string{"", "studio", "--no-browser", "share", "-v"} {
		if isHelpToken(tok) {
			t.Fatalf("expected isHelpToken(%q) = false", tok)
		}
	}

	var top bytes.Buffer
	printTopLevelUsage(&top)
	topStr := top.String()
	for _, want := range []string{"Usage:", "studio", "doctor", "share", "install", "help"} {
		if !strings.Contains(topStr, want) {
			t.Fatalf("top-level usage missing %q:\n%s", want, topStr)
		}
	}

	var sh bytes.Buffer
	printShareUsage(&sh)
	shStr := sh.String()
	for _, want := range []string{"mpvhub share <export|decode>", "export", "decode"} {
		if !strings.Contains(shStr, want) {
			t.Fatalf("share usage missing %q:\n%s", want, shStr)
		}
	}
}

func TestParseStudioFlagsAndNoBrowserDelegationGuard(t *testing.T) {
	// 1. Valid -no-browser and -no-idle-exit flags
	var buf bytes.Buffer
	opts, err := parseStudioFlags([]string{"-no-browser", "-no-idle-exit", "-runtime-dir", "rt-demo"}, flag.ContinueOnError, &buf)
	if err != nil {
		t.Fatalf("parseStudioFlags valid args failed: %v", err)
	}
	if !opts.NoBrowser || !opts.NoIdleExit || opts.RuntimeDir != "rt-demo" {
		t.Fatalf("unexpected parsed studio options: %+v", opts)
	}

	// 2. --help and -h return flag.ErrHelp and print usage before any GUI delegation
	for _, helpArg := range []string{"--help", "-h"} {
		buf.Reset()
		_, helpErr := parseStudioFlags([]string{helpArg}, flag.ContinueOnError, &buf)
		if !errors.Is(helpErr, flag.ErrHelp) {
			t.Fatalf("parseStudioFlags(%q): expected flag.ErrHelp, got %v", helpArg, helpErr)
		}
		if !strings.Contains(buf.String(), "-no-browser") {
			t.Fatalf("parseStudioFlags(%q) usage missing -no-browser:\n%s", helpArg, buf.String())
		}
	}

	// 3. Invalid flag (--port 19110) returns parse error directly instead of delegating
	buf.Reset()
	_, err = parseStudioFlags([]string{"--port", "19110"}, flag.ContinueOnError, &buf)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		t.Fatalf("expected invalid flag error for --port 19110, got %v", err)
	}
	if !strings.Contains(buf.String(), "flag provided but not defined: -port") {
		t.Fatalf("expected undefined -port error in output, got:\n%s", buf.String())
	}

	// 4. When noBrowser is true, maybeDelegateStudioToGUI MUST NEVER delegate (even under cui_shim)
	if handled, derr := maybeDelegateStudioToGUI([]string{"-no-browser"}, true); handled || derr != nil {
		t.Fatalf("expected maybeDelegateStudioToGUI(noBrowser=true) to skip delegation, got handled=%v err=%v", handled, derr)
	}
}

func TestFormatDoctorReportTextLocale(t *testing.T) {
	rep := mpvconf.DoctorReport{
		MpvVersion:   "0.40.0",
		ConfigDir:    "/home/user/.config/mpv",
		ErrorCount:   1,
		WarningCount: 1,
		InfoCount:    1,
		Findings: []mpvconf.DoctorFinding{
			{
				ID:       "f1",
				Severity: "error",
				Title:    "中文错误标题",
				TitleEN:  "English error title",
				Detail:   "中文错误详情",
				DetailEN: "English error detail",
				Source:   "mpv.conf:L3",
			},
			{
				ID:       "f2",
				Severity: "warning",
				Ignored:  true,
				Title:    "仅中文回退标题",
				Detail:   "仅中文回退详情",
			},
			{
				ID:       "f3",
				Severity: "info",
				TitleEN:  "English-only fallback title",
				DetailEN: "English-only fallback detail",
			},
		},
	}

	// English locale: English header/summary + TitleEN/DetailEN + fallback to Title/Detail when EN empty
	var enBuf bytes.Buffer
	formatDoctorReportText(&enBuf, rep, "en")
	enOut := enBuf.String()
	for _, want := range []string{
		"mpvhub Config Doctor (mpv=0.40.0, configDir=/home/user/.config/mpv)",
		"Summary: 1 error(s), 1 warning(s), 1 info",
		"[error] [mpv.conf:L3] English error title — English error detail",
		"[warning/ignored] 仅中文回退标题 — 仅中文回退详情",
		"[info] English-only fallback title — English-only fallback detail",
	} {
		if !strings.Contains(enOut, want) {
			t.Fatalf("EN doctor output missing %q:\n%s", want, enOut)
		}
	}
	if strings.Contains(enOut, "中文错误标题") || strings.Contains(enOut, "中文错误详情") {
		t.Fatalf("EN doctor output leaked Chinese text when TitleEN/DetailEN exist:\n%s", enOut)
	}

	// Chinese locale: Chinese header/summary + Title/Detail + fallback to TitleEN/DetailEN when ZH empty
	var zhBuf bytes.Buffer
	formatDoctorReportText(&zhBuf, rep, "zh-CN")
	zhOut := zhBuf.String()
	for _, want := range []string{
		"mpvhub 配置体检 (mpv=0.40.0, configDir=/home/user/.config/mpv)",
		"汇总：1 个错误，1 个警告，1 条提示",
		"[error] [mpv.conf:L3] 中文错误标题 — 中文错误详情",
		"[warning/ignored] 仅中文回退标题 — 仅中文回退详情",
		"[info] English-only fallback title — English-only fallback detail",
	} {
		if !strings.Contains(zhOut, want) {
			t.Fatalf("ZH doctor output missing %q:\n%s", want, zhOut)
		}
	}
	if strings.Contains(zhOut, "English error title") || strings.Contains(zhOut, "Summary:") {
		t.Fatalf("ZH doctor output leaked English header/finding text:\n%s", zhOut)
	}

	// When MpvFound is true and MpvVersion is empty, display "detected" instead of empty "mpv=".
	detectedRep := mpvconf.DoctorReport{MpvFound: true, ConfigDir: "/cfg"}
	var detEN, detZH bytes.Buffer
	formatDoctorReportText(&detEN, detectedRep, "en")
	formatDoctorReportText(&detZH, detectedRep, "zh-CN")
	if !strings.Contains(detEN.String(), "(mpv=detected, configDir=/cfg)") {
		t.Fatalf("expected mpv=detected in EN doctor summary, got:\n%s", detEN.String())
	}
	if !strings.Contains(detZH.String(), "(mpv=detected, configDir=/cfg)") {
		t.Fatalf("expected mpv=detected in ZH doctor summary, got:\n%s", detZH.String())
	}

	// When MpvFound is false and MpvVersion is empty, do not claim detected.
	var missingBuf bytes.Buffer
	formatDoctorReportText(&missingBuf, mpvconf.DoctorReport{MpvFound: false, ConfigDir: "/cfg"}, "en")
	if !strings.Contains(missingBuf.String(), "(mpv=, configDir=/cfg)") {
		t.Fatalf("expected empty mpv= when not found, got:\n%s", missingBuf.String())
	}
}
