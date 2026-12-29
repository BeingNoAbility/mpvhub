package inputconf

import (
	"fmt"
	"strings"
)

var mpvCommandPrefixes = map[string]bool{
	"no-osd":            true,
	"osd-bar":           true,
	"osd-msg":           true,
	"osd-msg-bar":       true,
	"osd-auto":          true,
	"raw":               true,
	"expand-properties": true,
	"repeatable":        true,
	"async":             true,
	"sync":              true,
	"scalable":          true,
	"nonscalable":       true,
}

var mpvListOptionSuffixes = []string{
	"-set",
	"-append",
	"-add",
	"-pre",
	"-clr",
	"-del",
	"-remove",
	"-toggle",
}

var highRiskVerbs = map[string]string{
	"run":                "executes external host process via run",
	"subprocess":         "executes external host process via subprocess",
	"load-script":        "loads arbitrary mpv script at runtime",
	"load-config-file":   "loads arbitrary mpv configuration file",
	"load-input-conf":    "replaces or loads arbitrary input.conf file",
	"keybind":            "dynamically rebinds input keys at runtime",
	"define-section":     "defines dynamic input keybinding section",
	"dump-cache":         "writes media stream cache to host filesystem",
	"ab-loop-dump-cache": "writes A-B loop cache to host filesystem",
	"screenshot-to-file": "writes screenshot to arbitrary host file path",
}

var vfFilterVerbs = map[string]bool{
	"vf":        true,
	"vf-append": true,
	"vf-add":    true,
	"vf-pre":    true,
	"vf-set":    true,
	"vf-toggle": true,
}

var mutationVerbs = map[string]bool{
	"set":          true,
	"change-list":  true,
	"cycle":        true,
	"cycle-values": true,
	"add":          true,
	"multiply":     true,
}

func stripMpvListOptionSuffix(k string) string {
	for _, suf := range mpvListOptionSuffixes {
		if strings.HasSuffix(k, suf) {
			return strings.TrimSuffix(k, suf)
		}
	}
	return k
}

func isDisallowedOptionBaseKey(k string) bool {
	if k == "" {
		return true
	}
	if k == "script" || k == "scripts" || strings.HasPrefix(k, "script-") || strings.HasPrefix(k, "scripts-") {
		return true
	}
	if k == "config" || strings.HasPrefix(k, "config-") {
		return true
	}
	if strings.HasPrefix(k, "input-ipc-") || strings.HasPrefix(k, "glsl-shader") || strings.HasPrefix(k, "tls-") {
		return true
	}
	if k == "ytdl-raw-options" || strings.HasPrefix(k, "ytdl-raw-options-") || k == "ytdl-path" {
		return true
	}
	for _, pref := range []string{"stream-lavf-o", "demuxer-lavf-o", "ovcopts", "oacopts", "ofopts"} {
		if k == pref || strings.HasPrefix(k, pref+"-") {
			return true
		}
	}
	for _, listBase := range []string{"external-file", "external-files", "audio-file", "audio-files", "sub-file", "sub-files"} {
		if k == listBase || (strings.HasPrefix(k, listBase+"-") && k != "audio-file-auto") {
			return true
		}
	}
	switch k {
	case "load-scripts", "include", "profile-cond",
		"input-conf", "input-commands", "input-file",
		"log-file", "watch-later-dir", "watch-later-directory",
		"dump-stats", "stream-dump", "stream-record", "record-file", "ao-pcm-file",
		"vo-image-outdir", "demuxer-cache-dir", "cache-dir", "gpu-shader-cache-dir", "icc-cache-dir",
		"http-proxy", "http-header-fields",
		"screenshot-dir", "screenshot-directory", "cookies-file", "load-unsafe-playlists",
		"o", "of", "ovc", "oac":
		return true
	}
	return false
}

// IsDisallowedOptionKey reports whether an mpv option can execute code, load scripts/configs/shaders,
// hijack IPC/TLS/network settings, or redirect host output files.
func IsDisallowedOptionKey(rawKey string) bool {
	k := strings.ToLower(strings.TrimSpace(rawKey))
	if k == "" {
		return true
	}
	k = strings.TrimPrefix(k, "--")
	k = strings.ReplaceAll(k, "_", "-")
	k = strings.TrimPrefix(k, "no-")
	if k == "" {
		return true
	}
	if isDisallowedOptionBaseKey(k) {
		return true
	}
	if base := stripMpvListOptionSuffix(k); base != k && isDisallowedOptionBaseKey(base) {
		return true
	}
	return false
}

type riskCollector struct {
	verbs       []string
	reasons     []string
	seenVerbs   map[string]bool
	seenReasons map[string]bool
}

func (c *riskCollector) add(verb, reason string) {
	if !c.seenVerbs[verb] {
		c.seenVerbs[verb] = true
		c.verbs = append(c.verbs, verb)
	}
	if !c.seenReasons[reason] {
		c.seenReasons[reason] = true
		c.reasons = append(c.reasons, reason)
	}
}

func inspectMutationRisk(c *riskCollector, verb string, tokens []string, propStart int) {
	propIdx := propStart
	if verb == "cycle-values" {
		for propIdx < len(tokens) && strings.HasPrefix(tokens[propIdx], "!") {
			propIdx++
		}
	}
	if propIdx >= len(tokens) {
		return
	}
	prop := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tokens[propIdx])), "_", "-")
	prop = strings.TrimPrefix(prop, "options/")
	prop = strings.TrimPrefix(prop, "file-local-options/")
	prop = strings.TrimPrefix(prop, "option-info/")
	if IsDisallowedOptionKey(prop) {
		c.add(verb+":"+prop, fmt.Sprintf("%s mutates sensitive option %q", verb, prop))
		return
	}
	propBase := stripMpvListOptionSuffix(strings.TrimPrefix(strings.TrimPrefix(prop, "--"), "no-"))
	if (prop == "vf" || propBase == "vf") && strings.Contains(strings.ToLower(strings.Join(tokens[propIdx+1:], " ")), "vapoursynth") {
		c.add(verb+":vf:vapoursynth", fmt.Sprintf("%s configures vapoursynth video filter", verb))
	}
}

func inspectSubcommandRisk(c *riskCollector, sub string) {
	tokens := tokenizeMpvSubcommand(strings.TrimSpace(sub))
	if len(tokens) == 0 {
		return
	}
	i := 0
	if isSectionToken(tokens[0]) {
		i++
	}
	for i < len(tokens) && mpvCommandPrefixes[strings.ToLower(tokens[i])] {
		i++
	}
	if i >= len(tokens) {
		return
	}
	verb := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tokens[i])), "_", "-")
	if reason, dangerous := highRiskVerbs[verb]; dangerous {
		c.add(verb, reason)
		return
	}
	if vfFilterVerbs[verb] && strings.Contains(strings.ToLower(strings.Join(tokens[i+1:], " ")), "vapoursynth") {
		c.add(verb+":vapoursynth", fmt.Sprintf("%s configures vapoursynth video filter", verb))
		return
	}
	if mutationVerbs[verb] {
		inspectMutationRisk(c, verb, tokens, i+1)
	}
}

// ClassifyCommandRisk analyzes an mpv input command (including prefix chains and ';'-chained
// subcommands) and flags commands that execute external processes, load scripts/configs,
// attach vapoursynth filters, or mutate sensitive options.
// Scans BOTH quote-aware ';'-split segments AND raw ';'-split segments defensively so
// unbalanced-quote smuggling cannot bypass classification.
func ClassifyCommandRisk(cmd string) RiskAssessment {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return RiskAssessment{Level: RiskSafe}
	}
	col := &riskCollector{
		seenVerbs:   make(map[string]bool),
		seenReasons: make(map[string]bool),
	}
	for _, sub := range splitSemicolonQuoteAware(trimmed) {
		inspectSubcommandRisk(col, sub)
	}
	if strings.Contains(trimmed, ";") {
		for _, sub := range strings.Split(trimmed, ";") {
			inspectSubcommandRisk(col, sub)
		}
	}
	if len(col.verbs) == 0 {
		return RiskAssessment{Level: RiskSafe}
	}
	return RiskAssessment{
		Level:   RiskHigh,
		Verbs:   col.verbs,
		Reasons: col.reasons,
	}
}
