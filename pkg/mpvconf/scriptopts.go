package mpvconf

import (
	"sort"
	"strings"
)

// ParseScriptOpts parses a line-oriented mpv script-opts/<name>.conf file.
// Strictly treats ONLY lines whose first non-whitespace char is '#' as comments,
// so inline color codes like #RRGGBB / #CC000000 are NEVER truncated.
func ParseScriptOpts(raw []byte) (map[string]string, FileFormat) {
	norm, fmtInfo := DetectFormat(raw)
	out := make(map[string]string)
	for _, line := range strings.Split(norm, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		eq := strings.IndexByte(trim, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(trim[:eq])
		v := strings.TrimSpace(trim[eq+1:])
		if k != "" {
			out[k] = v
		}
	}
	return out, fmtInfo
}

// UpdateScriptOpts performs line-preserving updates on script-opts/<name>.conf:
// updates existing keys in-place, appends new keys deterministically, preserves all comments,
// blank lines, unknown keys, inline #RRGGBB color values, UTF-8 BOM, and CRLF endings.
func UpdateScriptOpts(existingRaw []byte, updates map[string]string) []byte {
	norm, fmtInfo := DetectFormat(existingRaw)
	var lines []string
	if norm != "" {
		hadTrailing := strings.HasSuffix(norm, "\n")
		trimmed := norm
		if hadTrailing {
			trimmed = strings.TrimSuffix(norm, "\n")
		}
		if trimmed != "" {
			lines = strings.Split(trimmed, "\n")
		}
	}

	written := make(map[string]bool, len(updates))
	for i, line := range lines {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		k := strings.TrimSpace(line[:eq])
		if newVal, ok := updates[k]; ok {
			lines[i] = k + "=" + newVal
			written[k] = true
		}
	}

	var missing []string
	for k := range updates {
		if !written[k] {
			missing = append(missing, k)
		}
	}
	sort.Strings(missing)
	for _, k := range missing {
		lines = append(lines, k+"="+updates[k])
	}

	res := strings.Join(lines, "\n")
	if res != "" {
		res += "\n"
	}
	return ApplyFormat(res, fmtInfo)
}
