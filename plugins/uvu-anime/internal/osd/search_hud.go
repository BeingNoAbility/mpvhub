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

type manualHUDLayout struct {
	panelX       float64
	panelW       float64
	maxLineRunes int
	wrapUnits    int
}

func computeManualHUDLayout(resX int) manualHUDLayout {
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
	maxLineRunes := min(max(int((panelW-80.0)/21.0), 36), 68)
	wrapUnits := min(max(int((panelW-90.0)/13.0), 60), 106)
	return manualHUDLayout{
		panelX:       panelX,
		panelW:       panelW,
		maxLineRunes: maxLineRunes,
		wrapUnits:    wrapUnits,
	}
}

func formatManualHUDSubHead(st ManualSearchState, zh bool) string {
	totalItems := len(st.AllCandidates)
	if st.PickingEpisodes {
		totalItems = len(st.AllEpisodes)
	}
	totalItems = max(totalItems, len(st.Candidates))
	totalPages := 1
	if totalItems > 0 {
		totalPages = (totalItems + ManualCandidatesPerPage - 1) / ManualCandidatesPerPage
	}
	curPage := min(max(st.Page+1, 1), totalPages)
	pageTag := ""
	if totalItems > 0 {
		pageTag = fmt.Sprintf(pickHUDLoc(zh, "  ·  第 %d/%d 页（共 %d 项）", "  ·  Page %d/%d (%d items)"), curPage, totalPages, totalItems)
	}
	if st.PickingEpisodes && st.PickedAnime != nil {
		return fmt.Sprintf(pickHUDLoc(zh, "选择分集: 《%s》%s (BS/Esc 返回番剧)", "Pick Episode: %s%s (BS/Esc Back)"), st.PickedAnime.Title, pageTag)
	}
	return fmt.Sprintf(pickHUDLoc(zh, "当前关键词: 「%s」%s", "Keyword: \"%s\"%s"), st.Keyword, pageTag)
}

func renderManualHUDWrappedNotice(b *strings.Builder, visibleLines *[]string, lay manualHUDLayout, font, colorHex, msg string) {
	y := 252.0
	const contentMaxY = 860.0
	for _, ln := range wrapRunes(msg, lay.wrapUnits) {
		if y+30 > contentMaxY {
			break
		}
		_, _ = fmt.Fprintf(b, `{\an7\pos(%.0f,%.0f)\fn%s\fs23\bord1\1c&H%s&}%s`+"\n", lay.panelX+40, y, font, colorHex, danmaku.EscapeASSText(ln))
		*visibleLines = append(*visibleLines, ln)
		y += 34
	}
}

func renderManualHUDCandidates(b *strings.Builder, visibleLines *[]string, lay manualHUDLayout, font string, st ManualSearchState) {
	y := 252.0
	rowHighlightW := lay.panelW - 48
	for idx, cand := range st.Candidates {
		if idx >= ManualCandidatesPerPage {
			break
		}
		selected := idx == st.SelectedIdx
		if selected {
			_, _ = fmt.Fprintf(b, `{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H3E3228&\1a&H28&}m 0 0 l %.0f 0 l %.0f 62 l 0 62{\p0}`+"\n", lay.panelX+24, y-6, rowHighlightW, rowHighlightW)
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
		_, _ = fmt.Fprintf(b, `{\an7\pos(%.0f,%.0f)\fn%s\fs24\b1\bord1\1c&H%s&}%s`+"\n", lay.panelX+40, y, font, rowColor, danmaku.EscapeASSText(truncateDisplay(line, lay.maxLineRunes-2)))
		*visibleLines = append(*visibleLines, line)
		y += 72
	}
}

func RenderManualSearchHUDWithCanvas(st ManualSearchState, resX, resY int) HUDRender {
	if resX <= 0 || resY <= 0 {
		resX = danmaku.CanonicalPlayResX
		resY = danmaku.CanonicalPlayResY
	}
	font := effectiveHUDFont(st.FontName)
	zh := isZhHUD(st.Locale)
	lay := computeManualHUDLayout(resX)

	var b strings.Builder
	var visibleLines []string

	// Centered panel
	_, _ = fmt.Fprintf(&b,
		`{\an7\pos(%.0f,120)\p1\bord2\shad0\1c&H161412&\1a&H18&\3c&H6A584A&\3a&H30&}m 0 0 l %.0f 0 l %.0f 840 l 0 840{\p0}`+"\n",
		lay.panelX, lay.panelW, lay.panelW,
	)
	_, _ = fmt.Fprintf(&b,
		`{\an7\pos(%.0f,120)\p1\bord0\shad0\1c&H2C241E&\1a&H10&}m 0 0 l %.0f 0 l %.0f 110 l 0 110{\p0}`+"\n",
		lay.panelX, lay.panelW, lay.panelW,
	)

	modeLabel := pickHUDLoc(zh, "[1] 弹幕番剧匹配 (Dandanplay)", "[1] Danmaku Source (Dandanplay)")
	altLabel := pickHUDLoc(zh, "[2] Bangumi 评论条目", "[2] Bangumi Entry")
	dmCol, bgmCol := "FFD48A", "9C948C"
	if st.Target == SearchTargetBangumi {
		dmCol, bgmCol = "9C948C", "FFD48A"
	}

	panelTitle := pickHUDLoc(zh, "UvU 无输入法快速选番", "UvU Quick Matcher")
	_, _ = fmt.Fprintf(&b,
		`{\an7\pos(%.0f,138)\fn%s\fs28\b1\bord1\1c&HF6F2EC&}%s   {\fs22\1c&H%s&}%s   {\1c&H%s&}%s`+"\n",
		lay.panelX+36, font, panelTitle, dmCol, modeLabel, bgmCol, altLabel,
	)

	subHead := formatManualHUDSubHead(st, zh)
	_, _ = fmt.Fprintf(&b, `{\an7\pos(%.0f,184)\fn%s\fs22\b0\bord1\1c&HCAC4BC&}%s`+"\n", lay.panelX+36, font, danmaku.EscapeASSText(truncateDisplay(subHead, lay.maxLineRunes)))
	visibleLines = append(visibleLines, subHead)

	switch {
	case st.Loading:
		msg := pickHUDLoc(zh, "正在检索候选列表...", "Searching candidates...")
		_, _ = fmt.Fprintf(&b, `{\an7\pos(%.0f,%.0f)\fn%s\fs25\bord1\1c&HE6E2DC&}%s`+"\n", lay.panelX+40, 252.0, font, msg)
		visibleLines = append(visibleLines, msg)
	case st.ErrorText != "":
		msg := pickHUDLoc(zh, "检索提示: ", "Notice: ") + st.ErrorText
		renderManualHUDWrappedNotice(&b, &visibleLines, lay, font, "8E9AFF", msg)
	case len(st.Candidates) == 0:
		msg := pickHUDLoc(zh,
			"未找到候选条目；可按 K 输入关键词，Tab 切换检索源，或按 R 重试",
			"No candidates found; press K to enter a keyword, Tab to switch source, or R to retry")
		renderManualHUDWrappedNotice(&b, &visibleLines, lay, font, "B8B0A8", msg)
	default:
		renderManualHUDCandidates(&b, &visibleLines, lay, font, st)
	}

	_, _ = fmt.Fprintf(&b, `{\an7\pos(%.0f,886)\p1\bord0\shad0\1c&H241E1A&\1a&H12&}m 0 0 l %.0f 0 l %.0f 74 l 0 74{\p0}`+"\n", lay.panelX, lay.panelW, lay.panelW)
	footer := pickHUDLoc(zh,
		"1-8 / ↑↓/滚轮+Enter 选择  |  ←→/PgUpDn 翻页  |  K: 搜词  |  Tab: 换源  |  R: 重试  |  BS/Esc: 返回/关",
		"1-8 / ↑↓+Enter Pick  |  ←→/PgUpDn Page  |  K: Search  |  Tab: Switch  |  R: Retry  |  BS/Esc: Back/Close")
	_, _ = fmt.Fprintf(&b, `{\an7\pos(%.0f,910)\fn%s\fs19\b0\bord1\1c&HC0C4CA&}%s`, lay.panelX+36, font, danmaku.EscapeASSText(footer))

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
	boxW := min(max(maxUnits*12+44, 340), 1120)
	boxH := 54
	if len(lines) == 2 {
		boxH = 86
	}
	var b strings.Builder
	_, _ = fmt.Fprintf(&b,
		`{\an7\pos(42,36)\p1\bord1\shad0\1c&H181412&\1a&H28&\3c&H605044&}m 0 0 l %d 0 l %d %d l 0 %d{\p0}`+"\n",
		boxW, boxW, boxH, boxH,
	)
	for i, ln := range lines {
		y := 48 + i*30
		if i > 0 {
			b.WriteByte('\n')
		}
		_, _ = fmt.Fprintf(&b,
			`{\an7\pos(60,%d)\fn%s\fs22\b1\bord1\1c&HFFF2DF&\3c&H000000&}%s`,
			y, font, danmaku.EscapeASSText(ln),
		)
	}
	return b.String()
}
