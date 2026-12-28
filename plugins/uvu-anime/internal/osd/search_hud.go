package osd

import (
	"fmt"
	"strings"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
)

const ManualCandidatesPerPage = 8

func RenderManualSearchHUD(st ManualSearchState) HUDRender {
	return RenderManualSearchHUDWithCanvas(st, danmaku.CanonicalPlayResX, danmaku.CanonicalPlayResY)
}

func RenderManualSearchHUDWithCanvas(st ManualSearchState, resX, resY int) HUDRender {
	if resX <= 0 || resY <= 0 {
		resX = danmaku.CanonicalPlayResX
		resY = danmaku.CanonicalPlayResY
	}
	font := effectiveHUDFont(st.FontName)
	zh := isZhHUD(st.Locale)
	panelW := 1480.0
	if maxW := float64(resX) - 80.0; maxW < panelW {
		panelW = maxW
	}
	if panelW < 920.0 {
		panelW = 920.0
	}
	panelX := (float64(resX) - panelW) / 2.0
	if panelX < 20.0 {
		panelX = 20.0
	}
	maxLineRunes := int((panelW - 80.0) / 21.0)
	if maxLineRunes < 36 {
		maxLineRunes = 36
	}
	if maxLineRunes > 68 {
		maxLineRunes = 68
	}
	wrapUnits := int((panelW - 90.0) / 13.0)
	if wrapUnits < 60 {
		wrapUnits = 60
	}
	if wrapUnits > 106 {
		wrapUnits = 106
	}

	var b strings.Builder
	var visibleLines []string

	// Centered panel
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,120)\p1\bord2\shad0\1c&H161412&\1a&H18&\3c&H6A584A&\3a&H30&}m 0 0 l %.0f 0 l %.0f 840 l 0 840{\p0}`+"\n",
		panelX, panelW, panelW,
	))
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,120)\p1\bord0\shad0\1c&H2C241E&\1a&H10&}m 0 0 l %.0f 0 l %.0f 110 l 0 110{\p0}`+"\n",
		panelX, panelW, panelW,
	))

	modeLabel := pickHUDLoc(zh, "[1] 弹幕番剧匹配 (Dandanplay)", "[1] Danmaku Source (Dandanplay)")
	altLabel := pickHUDLoc(zh, "[2] Bangumi 评论条目", "[2] Bangumi Entry")
	dmCol, bgmCol := "FFD48A", "9C948C"
	if st.Target == SearchTargetBangumi {
		dmCol, bgmCol = "9C948C", "FFD48A"
	}

	panelTitle := pickHUDLoc(zh, "UvU 无输入法快速选番", "UvU Quick Matcher")
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,138)\fn%s\fs28\b1\bord1\1c&HF6F2EC&}%s   {\fs22\1c&H%s&}%s   {\1c&H%s&}%s`+"\n",
		panelX+36, font, panelTitle, dmCol, modeLabel, bgmCol, altLabel,
	))

	totalItems := len(st.AllCandidates)
	if st.PickingEpisodes {
		totalItems = len(st.AllEpisodes)
	}
	if totalItems < len(st.Candidates) {
		totalItems = len(st.Candidates)
	}
	totalPages := 1
	if totalItems > 0 {
		totalPages = (totalItems + ManualCandidatesPerPage - 1) / ManualCandidatesPerPage
	}
	curPage := st.Page + 1
	if curPage < 1 {
		curPage = 1
	}
	if curPage > totalPages {
		curPage = totalPages
	}
	pageTag := ""
	if totalItems > 0 {
		pageTag = fmt.Sprintf(pickHUDLoc(zh, "  ·  第 %d/%d 页（共 %d 项）", "  ·  Page %d/%d (%d items)"), curPage, totalPages, totalItems)
	}

	subHead := fmt.Sprintf(pickHUDLoc(zh, "当前关键词: 「%s」%s", "Keyword: \"%s\"%s"), st.Keyword, pageTag)
	if st.PickingEpisodes && st.PickedAnime != nil {
		subHead = fmt.Sprintf(pickHUDLoc(zh, "选择分集: 《%s》%s (BS/Esc 返回番剧)", "Pick Episode: %s%s (BS/Esc Back)"), st.PickedAnime.Title, pageTag)
	}
	b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,184)\fn%s\fs22\b0\bord1\1c&HCAC4BC&}%s`+"\n", panelX+36, font, danmaku.EscapeASSText(truncateDisplay(subHead, maxLineRunes))))
	visibleLines = append(visibleLines, subHead)

	y := 252.0
	const contentMaxY = 860.0
	if st.Loading {
		msg := pickHUDLoc(zh, "正在检索候选列表...", "Searching candidates...")
		b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs25\bord1\1c&HE6E2DC&}%s`+"\n", panelX+40, y, font, msg))
		visibleLines = append(visibleLines, msg)
	} else if st.ErrorText != "" {
		msg := pickHUDLoc(zh, "检索提示: ", "Notice: ") + st.ErrorText
		for _, ln := range wrapRunes(msg, wrapUnits) {
			if y+30 > contentMaxY {
				break
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs23\bord1\1c&H8E9AFF&}%s`+"\n", panelX+40, y, font, danmaku.EscapeASSText(ln)))
			visibleLines = append(visibleLines, ln)
			y += 34
		}
	} else if len(st.Candidates) == 0 {
		msg := pickHUDLoc(zh,
			"未找到候选条目；可按 K 输入关键词，Tab 切换检索源，或按 R 重试",
			"No candidates found; press K to enter a keyword, Tab to switch source, or R to retry")
		for _, ln := range wrapRunes(msg, wrapUnits) {
			if y+30 > contentMaxY {
				break
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs23\bord1\1c&HB8B0A8&}%s`+"\n", panelX+40, y, font, danmaku.EscapeASSText(ln)))
			visibleLines = append(visibleLines, ln)
			y += 34
		}
	} else {
		rowHighlightW := panelW - 48
		for idx, cand := range st.Candidates {
			if idx >= ManualCandidatesPerPage {
				break
			}
			selected := idx == st.SelectedIdx
			if selected {
				b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H3E3228&\1a&H28&}m 0 0 l %.0f 0 l %.0f 62 l 0 62{\p0}`+"\n", panelX+24, y-6, rowHighlightW, rowHighlightW))
			}
			rowColor := "EFECE6"
			marker := " "
			if selected {
				rowColor = "FFD998"
				marker = "▶"
			}
			line := fmt.Sprintf("%s [%d] %s", marker, idx+1, cand.Title)
			if cand.Subtitle != "" {
				line += "   ·   " + cand.Subtitle
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs24\b1\bord1\1c&H%s&}%s`+"\n", panelX+40, y, font, rowColor, danmaku.EscapeASSText(truncateDisplay(line, maxLineRunes-2))))
			visibleLines = append(visibleLines, line)
			y += 72
		}
	}

	b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,886)\p1\bord0\shad0\1c&H241E1A&\1a&H12&}m 0 0 l %.0f 0 l %.0f 74 l 0 74{\p0}`+"\n", panelX, panelW, panelW))
	footer := pickHUDLoc(zh,
		"1-8 / ↑↓/滚轮+Enter 选择  |  ←→/PgUpDn 翻页  |  K: 搜词  |  Tab: 换源  |  R: 重试  |  BS/Esc: 返回/关",
		"1-8 / ↑↓+Enter Pick  |  ←→/PgUpDn Page  |  K: Search  |  Tab: Switch  |  R: Retry  |  BS/Esc: Back/Close")
	b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,910)\fn%s\fs19\b0\bord1\1c&HC0C4CA&}%s`, panelX+36, font, danmaku.EscapeASSText(footer)))

	return HUDRender{Data: b.String(), VisibleLines: visibleLines, ResX: resX, ResY: resY}
}

func RenderToast(text string) string {
	return RenderToastWithFont(text, "")
}

func measureDisplayUnits(s string) int {
	u := 0
	for _, r := range s {
		if r > 0x7f {
			u += 2
		} else {
			u++
		}
	}
	return u
}

// RenderToastWithFont renders a top-left OSD toast whose background box auto-sizes and wraps
// up to 2 lines so long guidance messages never overflow their box or clip mid-hint.
func RenderToastWithFont(text, fontName string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	font := effectiveHUDFont(fontName)
	const maxUnitsPerLine = 74
	lines := wrapRunes(trimmed, maxUnitsPerLine)
	if len(lines) > 2 {
		r := []rune(lines[1])
		if len(r) > 2 {
			lines[1] = string(r[:len(r)-1]) + "…"
		} else {
			lines[1] += "…"
		}
		lines = lines[:2]
	}
	maxUnits := 0
	for _, ln := range lines {
		if u := measureDisplayUnits(ln); u > maxUnits {
			maxUnits = u
		}
	}
	boxW := maxUnits*12 + 44
	if boxW < 340 {
		boxW = 340
	}
	if boxW > 1120 {
		boxW = 1120
	}
	boxH := 54
	if len(lines) == 2 {
		boxH = 86
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(42,36)\p1\bord1\shad0\1c&H181412&\1a&H28&\3c&H605044&}m 0 0 l %d 0 l %d %d l 0 %d{\p0}`+"\n",
		boxW, boxW, boxH, boxH,
	))
	for i, ln := range lines {
		y := 48 + i*30
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(fmt.Sprintf(
			`{\an7\pos(60,%d)\fn%s\fs22\b1\bord1\1c&HFFF2DF&\3c&H000000&}%s`,
			y, font, danmaku.EscapeASSText(ln),
		))
	}
	return b.String()
}
