package mpvipc

import "strings"

// NormalizeWindowsPipeName converts mpv shorthand IPC names on Windows (such as
// "mpvsocket" or "/tmp/mpvsocket") into canonical Win32 named pipe paths
// (`\\.\pipe\mpvsocket` / `\\.\pipe\tmp\mpvsocket`), matching mpv's own behavior.
func NormalizeWindowsPipeName(addr string) string {
	s := strings.TrimSpace(addr)
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	if strings.HasPrefix(low, `\\.\pipe\`) || strings.HasPrefix(low, `\\?\pipe\`) || strings.Contains(s, "://") {
		return s
	}
	trimmed := strings.TrimLeft(s, `/\`)
	if trimmed == "" {
		return s
	}
	trimmed = strings.ReplaceAll(trimmed, "/", `\`)
	return `\\.\pipe\` + trimmed
}
