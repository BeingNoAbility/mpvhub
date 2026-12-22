package mpvconf

import (
	"fmt"
	"strings"
)

// ComputeUnifiedDiff produces a compact standard unified diff between oldText and newText (0 external deps).
func ComputeUnifiedDiff(oldText, newText, label string) string {
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)
	if strings.Join(oldLines, "\n") == strings.Join(newLines, "\n") && len(oldLines) == len(newLines) {
		return ""
	}

	// LCS DP table (capped cleanly for config files)
	n, m := len(oldLines), len(newLines)
	if n*m > 2_000_000 {
		// Fallback full replace diff for unusually gigantic files
		var b strings.Builder
		fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n", label, label, n, m)
		for _, l := range oldLines {
			b.WriteString("-" + l + "\n")
		}
		for _, l := range newLines {
			b.WriteString("+" + l + "\n")
		}
		return b.String()
	}

	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	type op struct {
		kind byte // ' ', '-', '+'
		text string
	}
	var ops []op
	i, j := 0, 0
	for i < n && j < m {
		if oldLines[i] == newLines[j] {
			ops = append(ops, op{' ', oldLines[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			ops = append(ops, op{'-', oldLines[i]})
			i++
		} else {
			ops = append(ops, op{'+', newLines[j]})
			j++
		}
	}
	for i < n {
		ops = append(ops, op{'-', oldLines[i]})
		i++
	}
	for j < m {
		ops = append(ops, op{'+', newLines[j]})
		j++
	}

	const ctxLines = 3
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", label, label)

	// Emit hunks around changes
	idx := 0
	for idx < len(ops) {
		if ops[idx].kind == ' ' {
			idx++
			continue
		}
		start := idx - ctxLines
		if start < 0 {
			start = 0
		}
		end := idx
		for end < len(ops) {
			if ops[end].kind != ' ' {
				end++
				continue
			}
			// Check if another change exists within 2*ctxLines
			gap := 0
			for end+gap < len(ops) && ops[end+gap].kind == ' ' && gap <= ctxLines*2 {
				gap++
			}
			if end+gap < len(ops) && ops[end+gap].kind != ' ' {
				end += gap
			} else {
				end += min(gap, ctxLines)
				break
			}
		}
		oldStart, newStart := 1, 1
		for k := 0; k < start; k++ {
			if ops[k].kind != '+' {
				oldStart++
			}
			if ops[k].kind != '-' {
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for k := start; k < end; k++ {
			if ops[k].kind != '+' {
				oldCount++
			}
			if ops[k].kind != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for k := start; k < end; k++ {
			b.WriteByte(ops[k].kind)
			b.WriteString(ops[k].text)
			b.WriteByte('\n')
		}
		idx = end
	}
	return b.String()
}

func splitDiffLines(s string) []string {
	if s == "" {
		return nil
	}
	norm := strings.ReplaceAll(strings.TrimPrefix(s, "\xEF\xBB\xBF"), "\r\n", "\n")
	norm = strings.TrimSuffix(norm, "\n")
	if norm == "" {
		return nil
	}
	return strings.Split(norm, "\n")
}
