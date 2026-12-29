package mpvconf

import (
	"fmt"
	"strings"
)

type diffOp struct {
	kind byte // ' ', '-', '+'
	text string
}

func buildFullReplaceDiff(oldLines, newLines []string, label string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n", label, label, len(oldLines), len(newLines))
	for _, l := range oldLines {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range newLines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

func buildDiffOps(oldLines, newLines []string) []diffOp {
	n, m := len(oldLines), len(newLines)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case oldLines[i] == newLines[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var ops []diffOp
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case oldLines[i] == newLines[j]:
			ops = append(ops, diffOp{' ', oldLines[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			ops = append(ops, diffOp{'-', oldLines[i]})
			i++
		default:
			ops = append(ops, diffOp{'+', newLines[j]})
			j++
		}
	}
	for ; i < n; i++ {
		ops = append(ops, diffOp{'-', oldLines[i]})
	}
	for ; j < m; j++ {
		ops = append(ops, diffOp{'+', newLines[j]})
	}
	return ops
}

func nextDiffHunkEnd(ops []diffOp, idx, ctxLines int) int {
	end := idx
	for end < len(ops) {
		if ops[end].kind != ' ' {
			end++
			continue
		}
		gap := 0
		for end+gap < len(ops) && ops[end+gap].kind == ' ' && gap <= ctxLines*2 {
			gap++
		}
		if end+gap < len(ops) && ops[end+gap].kind != ' ' {
			end += gap
			continue
		}
		end += min(gap, ctxLines)
		break
	}
	return end
}

func writeDiffHunk(b *strings.Builder, ops []diffOp, start, end int) {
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
	fmt.Fprintf(b, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for k := start; k < end; k++ {
		b.WriteByte(ops[k].kind)
		b.WriteString(ops[k].text)
		b.WriteByte('\n')
	}
}

// ComputeUnifiedDiff produces a compact standard unified diff between oldText and newText (0 external deps).
func ComputeUnifiedDiff(oldText, newText, label string) string {
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)
	if len(oldLines) == len(newLines) && strings.Join(oldLines, "\n") == strings.Join(newLines, "\n") {
		return ""
	}

	// LCS DP table (capped cleanly for config files)
	if len(oldLines)*len(newLines) > 2_000_000 {
		return buildFullReplaceDiff(oldLines, newLines, label)
	}

	ops := buildDiffOps(oldLines, newLines)

	const ctxLines = 3
	var b strings.Builder
	fmt.Fprintf(&b, "--- a/%s\n+++ b/%s\n", label, label)

	for idx := 0; idx < len(ops); {
		if ops[idx].kind == ' ' {
			idx++
			continue
		}
		start := max(idx-ctxLines, 0)
		end := nextDiffHunkEnd(ops, idx, ctxLines)
		writeDiffHunk(&b, ops, start, end)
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
