package osd

import (
	"fmt"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/danmaku"
)

const (
	commentsContentStartY = 178.0
	commentsContentMaxY   = 968.0
)

func formatCommentTimestamp(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).Format("2006-01-02")
}

func drawerGeometry(resX int) (drawerX, drawerW float64, wrapUnits int) {
	if resX <= 0 {
		resX = danmaku.CanonicalPlayResX
	}
	drawerW = 748.0
	if maxW := float64(resX) - 64.0; maxW < drawerW {
		drawerW = maxW
	}
	if drawerW < 520.0 {
		drawerW = 520.0
	}
	drawerX = float64(resX) - drawerW - 32.0
	if drawerX < 24.0 {
		drawerX = 24.0
	}
	wrapUnits = int((drawerW - 60.0) / 13.2)
	if wrapUnits < 32 {
		wrapUnits = 32
	}
	if wrapUnits > 56 {
		wrapUnits = 56
	}
	return drawerX, drawerW, wrapUnits
}

type detailLine struct {
	ass   string
	plain string
}

func buildReviewDetailLines(st CommentsState, wrapUnits int) []detailLine {
	rev := st.SelectedReview
	if rev == nil {
		return nil
	}
	if wrapUnits < 24 {
		wrapUnits = 52
	}
	assBody := wrapASSText(rev.Content.RenderASSText(st.SpoilerRevealed, "F0ECE6"), wrapUnits)
	plainBody := wrapRunes(rev.Content.RenderDisplayText(st.SpoilerRevealed), wrapUnits)
	out := make([]detailLine, 0, len(assBody)+len(rev.Comments)*2)
	for i, aln := range assBody {
		pln := ""
		if i < len(plainBody) {
			pln = plainBody[i]
		}
		out = append(out, detailLine{ass: aln, plain: pln})
	}
	for _, reply := range rev.Comments {
		ts := formatCommentTimestamp(reply.CreatedAt)
		authorHead := reply.Author
		if ts != "" {
			authorHead += " · " + ts
		}
		assReply := fmt.Sprintf(`{\1c&HD0C4B4&}↳ %s: {\1c&HE6E0D6&}%s`, danmaku.EscapeASSText(authorHead), reply.Content.RenderASSText(st.SpoilerRevealed, "E6E0D6"))
		plainReply := fmt.Sprintf("↳ %s: %s", authorHead, reply.Content.RenderDisplayText(st.SpoilerRevealed))
		aLines := wrapASSText(assReply, wrapUnits)
		pLines := wrapRunes(plainReply, wrapUnits)
		for i, aln := range aLines {
			pln := ""
			if i < len(pLines) {
				pln = pLines[i]
			}
			out = append(out, detailLine{ass: aln, plain: pln})
		}
	}
	return out
}

func buildThreadDetailLines(st CommentsState, wrapUnits int) []detailLine {
	th := st.SelectedThread
	if th == nil {
		return nil
	}
	if wrapUnits < 24 {
		wrapUnits = 52
	}
	assBody := wrapASSText(th.Content.RenderASSText(st.SpoilerRevealed, "F4F0EA"), wrapUnits)
	plainBody := wrapRunes(th.Content.RenderDisplayText(st.SpoilerRevealed), wrapUnits)
	out := make([]detailLine, 0, len(assBody)+len(th.Replies)*2+1)
	for i, aln := range assBody {
		pln := ""
		if i < len(plainBody) {
			pln = plainBody[i]
		}
		out = append(out, detailLine{ass: aln, plain: pln})
	}
	if len(th.Replies) > 0 {
		zh := isZhHUD(st.Locale)
		sep := fmt.Sprintf(pickHUDLoc(zh, "── 全部 %d 条回复 ──", "── All %d Replies ──"), len(th.Replies))
		out = append(out, detailLine{ass: `{\1c&HFFD89A&}` + sep, plain: sep})
		for _, rep := range th.Replies {
			ts := formatCommentTimestamp(rep.CreatedAt)
			authorHead := rep.Author
			if ts != "" {
				authorHead += " · " + ts
			}
			assRep := fmt.Sprintf(`{\1c&HD6C6B2&}↳ %s: {\1c&HE4DFD8&}%s`, danmaku.EscapeASSText(authorHead), rep.Content.RenderASSText(st.SpoilerRevealed, "E4DFD8"))
			plainRep := fmt.Sprintf("↳ %s: %s", authorHead, rep.Content.RenderDisplayText(st.SpoilerRevealed))
			aLines := wrapASSText(assRep, wrapUnits)
			pLines := wrapRunes(plainRep, wrapUnits)
			for i, aln := range aLines {
				pln := ""
				if i < len(pLines) {
					pln = pLines[i]
				}
				out = append(out, detailLine{ass: aln, plain: pln})
			}
		}
	}
	return out
}

// MaxReviewDetailScroll returns the maximum valid DetailScroll line offset for the currently opened review.
func MaxReviewDetailScroll(st CommentsState) int {
	return MaxReviewDetailScrollForCanvas(st, danmaku.CanonicalPlayResX)
}

func MaxReviewDetailScrollForCanvas(st CommentsState, resX int) int {
	_, _, wrapUnits := drawerGeometry(resX)
	allBody := buildReviewDetailLines(st, wrapUnits)
	if len(allBody) == 0 {
		return 0
	}
	availH := commentsContentMaxY - (commentsContentStartY + 34.0)
	visibleLines := int(availH / 28.0)
	if visibleLines < 1 {
		visibleLines = 1
	}
	if len(allBody) <= visibleLines {
		return 0
	}
	return len(allBody) - visibleLines
}

// MaxThreadDetailScrollForCanvas returns the maximum scroll offset for the full thread detail view.
func MaxThreadDetailScrollForCanvas(st CommentsState, resX int) int {
	_, _, wrapUnits := drawerGeometry(resX)
	allBody := buildThreadDetailLines(st, wrapUnits)
	if len(allBody) == 0 {
		return 0
	}
	availH := commentsContentMaxY - (commentsContentStartY + 34.0)
	visibleLines := int(availH / 28.0)
	if visibleLines < 1 {
		visibleLines = 1
	}
	if len(allBody) <= visibleLines {
		return 0
	}
	return len(allBody) - visibleLines
}

func measureThreadHeight(th bangumi.EpisodeCommentThread, expanded, spoilerRevealed bool, wrapUnits int) float64 {
	h := 26.0 // author meta line
	bodyLines := wrapRunes(th.Content.RenderDisplayText(spoilerRevealed), wrapUnits)
	maxBody := 3
	if expanded {
		maxBody = 6
	}
	if len(bodyLines) > maxBody {
		h += float64(maxBody) * 25.0
	} else {
		h += float64(len(bodyLines)) * 25.0
	}
	if expanded && len(th.Replies) > 0 {
		for ri, rep := range th.Replies {
			if ri >= 4 {
				break
			}
			rtxt := fmt.Sprintf("↳ %s: %s", rep.Author, rep.Content.RenderDisplayText(spoilerRevealed))
			h += float64(len(wrapRunes(rtxt, wrapUnits-4))) * 22.0
		}
	}
	return h + 10.0
}

func measureReviewHeight(rev bangumi.SubjectReviewSummary, wrapUnits int) float64 {
	h := 28.0
	if len(wrapRunes(rev.Summary, wrapUnits)) > 0 {
		h += 24.0
	}
	return h + 14.0
}

// computeViewportStart dynamically anchors the scroll viewport so selectedIdx ALWAYS fits inside availH,
// regardless of wrapped lines or expanded reply threads above it.
func computeViewportStart(heights []float64, selectedIdx int, availH float64) int {
	n := len(heights)
	if n == 0 {
		return 0
	}
	if selectedIdx < 0 {
		selectedIdx = 0
	}
	if selectedIdx >= n {
		selectedIdx = n - 1
	}
	used := heights[selectedIdx]
	start := selectedIdx
	for start > 0 {
		if used+heights[start-1] > availH {
			break
		}
		start--
		used += heights[start]
	}
	return start
}

func RenderCommentsHUD(st CommentsState) HUDRender {
	return RenderCommentsHUDWithCanvas(st, danmaku.CanonicalPlayResX, danmaku.CanonicalPlayResY)
}

type commentsHUDRenderer struct {
	b            strings.Builder
	visibleLines []string
	st           CommentsState
	resX         int
	drawerX      float64
	drawerW      float64
	textX        float64
	highlightW   float64
	wrapUnits    int
	font         string
	zh           bool
}

func RenderCommentsHUDWithCanvas(st CommentsState, resX, resY int) HUDRender {
	if resX <= 0 || resY <= 0 {
		resX = danmaku.CanonicalPlayResX
		resY = danmaku.CanonicalPlayResY
	}
	drawerX, drawerW, wrapUnits := drawerGeometry(resX)
	r := &commentsHUDRenderer{
		st:         st,
		resX:       resX,
		drawerX:    drawerX,
		drawerW:    drawerW,
		textX:      drawerX + 28,
		highlightW: drawerW - 24,
		wrapUnits:  wrapUnits,
		font:       effectiveHUDFont(st.FontName),
		zh:         isZhHUD(st.Locale),
	}
	r.renderFrameAndHeader()
	r.renderTabsHeader()
	r.renderBody()
	r.renderFooter()
	return HUDRender{Data: r.b.String(), VisibleLines: r.visibleLines, ResX: resX, ResY: resY}
}

func (r *commentsHUDRenderer) renderFrameAndHeader() {
	// Right-side drawer container
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,32)\p1\bord1.5\shad0\1c&H161210&\1a&H1E&\3c&H5C4D42&\3a&H30&}m 0 0 l %.0f 0 l %.0f 1016 l 0 1016{\p0}`+"\n",
		r.drawerX, r.drawerW, r.drawerW,
	)
	// Header accent bar
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,32)\p1\bord0\shad0\1c&H322822&\1a&H10&}m 0 0 l %.0f 0 l %.0f 92 l 0 92{\p0}`+"\n",
		r.drawerX, r.drawerW, r.drawerW,
	)

	title := r.st.SubjectTitle
	if strings.TrimSpace(title) == "" {
		title = pickHUDLoc(r.zh, "Bangumi 剧集评论", "Bangumi Episode Comments")
	}
	epInfo := ""
	if r.st.EpisodeSort != nil {
		epInfo = fmt.Sprintf(pickHUDLoc(r.zh, "第%d话", "EP %d"), *r.st.EpisodeSort)
	}
	if strings.TrimSpace(r.st.EpisodeTitle) != "" {
		if epInfo != "" {
			epInfo += " · "
		}
		epInfo += r.st.EpisodeTitle
	}
	headerLine := title
	if epInfo != "" {
		headerLine += " (" + epInfo + ")"
	}
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,46)\fn%s\fs26\b1\bord1\1c&HF6F1EC&\3c&H000000&}%s`+"\n",
		r.drawerX+22, r.font, danmaku.EscapeASSText(truncateDisplay(headerLine, max(24, r.wrapUnits-10))),
	)
	r.visibleLines = append(r.visibleLines, headerLine)

	badge := pickHUDLoc(r.zh, "未匹配条目 (按 B 或 Shift+M 手动匹配 Bangumi)", "Unmatched (press B or Shift+M to match Bangumi)")
	badgeColor := "90A8FF"
	if r.st.SubjectID != nil && *r.st.SubjectID > 0 {
		if r.st.Conflict {
			badge = fmt.Sprintf(pickHUDLoc(r.zh, "bgm#%d · 多候选冲突，请按 B 或 Shift+M 确认", "bgm#%d · Multiple candidates; press B or Shift+M to confirm"), *r.st.SubjectID)
			badgeColor = "70B8FF"
		} else {
			badge = fmt.Sprintf(pickHUDLoc(r.zh, "bgm#%d · %s · 排序:%s", "bgm#%d · %s · Sort: %s"), *r.st.SubjectID, r.st.AttributionSrc, r.st.SortMode.LabelForLocale(r.zh))
			badgeColor = "98E0B0"
		}
	}
	if r.st.Loading {
		badge += pickHUDLoc(r.zh, "  · 加载中…", "  · Loading...")
	}
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,82)\fn%s\fs18\b0\bord1\1c&H%s&\3c&H000000&}%s`+"\n",
		r.drawerX+22, r.font, badgeColor, danmaku.EscapeASSText(badge),
	)
}

func (r *commentsHUDRenderer) renderTabsHeader() {
	epTabColor, revTabColor := "8C8580", "8C8580"
	posCounter := ""
	if r.st.Tab == TabEpisodeComments {
		epTabColor = "FFD088"
		posCounter = r.formatPositionCounter(
			r.st.SelectedThread != nil,
			func() int { return len(buildThreadDetailLines(r.st, r.wrapUnits)) },
			r.st.ThreadDetailScroll,
			len(r.st.Threads),
		)
	} else {
		revTabColor = "FFD088"
		posCounter = r.formatPositionCounter(
			r.st.SelectedReview != nil,
			func() int { return len(buildReviewDetailLines(r.st, r.wrapUnits)) },
			r.st.DetailScroll,
			len(r.st.Reviews),
		)
	}
	revCountLabel := fmt.Sprintf("%d", len(r.st.Reviews))
	if r.st.ReviewTotal > len(r.st.Reviews) {
		revCountLabel = fmt.Sprintf("%d/%d", len(r.st.Reviews), r.st.ReviewTotal)
	}
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,134)\fn%s\fs21\b1\bord1\1c&H%s&\3c&H000000&}[1] %s (%d)    {\1c&H%s&}[2] %s (%s){\fs18\1c&HB8B0A8&}%s`+"\n",
		r.drawerX+22, r.font, epTabColor, pickHUDLoc(r.zh, "单集评论", "Comments"), len(r.st.Threads), revTabColor, pickHUDLoc(r.zh, "条目长评", "Reviews"), revCountLabel, posCounter,
	)
}

func (r *commentsHUDRenderer) formatPositionCounter(inDetail bool, detailLen func() int, scroll, listLen int) string {
	if inDetail {
		allLen := detailLen()
		if allLen <= 0 {
			return ""
		}
		curLine := min(scroll+1, allLen)
		return fmt.Sprintf(pickHUDLoc(r.zh, "  行 %d/%d", "  Line %d/%d"), curLine, allLen)
	}
	if listLen > 0 {
		return fmt.Sprintf("  %d/%d", clampIdx(r.st.SelectedIdx, listLen)+1, listLen)
	}
	return ""
}

func (r *commentsHUDRenderer) renderBody() {
	empty := len(r.st.Reviews) == 0 && len(r.st.Threads) == 0 && r.st.SelectedReview == nil && r.st.SelectedThread == nil
	switch {
	case r.st.Loading && empty:
		msg := pickHUDLoc(r.zh, "正在加载 Bangumi 评论...", "Loading Bangumi comments...")
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs22\bord1\1c&HE0E0E0&}%s`+"\n", r.textX, commentsContentStartY, r.font, msg)
		r.visibleLines = append(r.visibleLines, msg)
	case r.st.ErrorText != "" && empty:
		r.renderErrorNotice()
	case r.st.Tab == TabEpisodeComments && r.st.SelectedThread != nil:
		r.renderThreadDetail()
	case r.st.Tab == TabSubjectReviews && r.st.SelectedReview != nil:
		r.renderReviewDetail()
	case r.st.Tab == TabSubjectReviews:
		r.renderReviewsList()
	default:
		r.renderThreadsList()
	}
}

func (r *commentsHUDRenderer) renderErrorNotice() {
	y := commentsContentStartY
	msg := pickHUDLoc(r.zh, "加载提示: ", "Notice: ") + r.st.ErrorText
	for _, ln := range wrapRunes(msg, r.wrapUnits-6) {
		if y > commentsContentMaxY {
			break
		}
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&H8E9AFF&}%s`+"\n", r.textX, y, r.font, danmaku.EscapeASSText(ln))
		r.visibleLines = append(r.visibleLines, ln)
		y += 30
	}
}

func (r *commentsHUDRenderer) renderDetailLines(allBody []detailLine, startLine, maxScroll int, bodyColor string, y float64) {
	if startLine < 0 {
		startLine = 0
	}
	if startLine > maxScroll {
		startLine = maxScroll
	}
	for i := startLine; i < len(allBody); i++ {
		if y+26 > commentsContentMaxY {
			break
		}
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs20\b0\bord1\1c&H%s&}%s`+"\n", r.textX, y, r.font, bodyColor, allBody[i].ass)
		r.visibleLines = append(r.visibleLines, allBody[i].plain)
		y += 28
	}
}

func (r *commentsHUDRenderer) renderThreadDetail() {
	// Full scrollable episode thread detail + ALL replies (no 6-line / 4-reply truncation!)
	th := r.st.SelectedThread
	detailHead := th.Author
	if ts := formatCommentTimestamp(th.CreatedAt); ts != "" {
		detailHead += " · " + ts
	}
	if th.ReactionCount > 0 {
		detailHead += fmt.Sprintf("  +%d", th.ReactionCount)
	}
	detailHead += pickHUDLoc(r.zh, "  (←/BS 返回列表)", "  (←/BS Back)")
	fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs21\b1\bord1\1c&HFFD8A8&}%s`+"\n", r.textX, commentsContentStartY, r.font, danmaku.EscapeASSText(truncateDisplay(detailHead, r.wrapUnits-4)))
	r.visibleLines = append(r.visibleLines, detailHead)

	allBody := buildThreadDetailLines(r.st, r.wrapUnits)
	maxScroll := MaxThreadDetailScrollForCanvas(r.st, r.resX)
	r.renderDetailLines(allBody, r.st.ThreadDetailScroll, maxScroll, "F4F0EA", commentsContentStartY+34)
}

func (r *commentsHUDRenderer) renderReviewDetail() {
	// Render selected long review detail + comments with rich ASS BBCode formatting
	rev := r.st.SelectedReview
	detailHead := fmt.Sprintf(pickHUDLoc(r.zh, "《%s》 · %s (← 返回列表)", "%s · %s (← Back)"), rev.Title, rev.Author)
	fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs22\b1\bord1\1c&HFFD8A8&}%s`+"\n", r.textX, commentsContentStartY, r.font, danmaku.EscapeASSText(truncateDisplay(detailHead, r.wrapUnits-4)))
	r.visibleLines = append(r.visibleLines, detailHead)

	allBody := buildReviewDetailLines(r.st, r.wrapUnits)
	maxScroll := MaxReviewDetailScrollForCanvas(r.st, r.resX)
	r.renderDetailLines(allBody, r.st.DetailScroll, maxScroll, "F0ECE6", commentsContentStartY+34)
}

func (r *commentsHUDRenderer) renderReviewsList() {
	y := commentsContentStartY
	if len(r.st.Reviews) == 0 {
		msg := pickHUDLoc(r.zh, "暂无条目长评", "No reviews available")
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&HB8B0A8&}%s`+"\n", r.textX, y, r.font, msg)
		r.visibleLines = append(r.visibleLines, msg)
		return
	}
	heights := make([]float64, len(r.st.Reviews))
	for i, rev := range r.st.Reviews {
		heights[i] = measureReviewHeight(rev, r.wrapUnits)
	}
	pageStart := computeViewportStart(heights, r.st.SelectedIdx, commentsContentMaxY-y)
	for idx := pageStart; idx < len(r.st.Reviews); idx++ {
		if idx > pageStart && y+heights[idx] > commentsContentMaxY {
			break
		}
		rev := r.st.Reviews[idx]
		prefix, titleColor := "  ", "ECE8E2"
		if idx == r.st.SelectedIdx {
			prefix, titleColor = "▶ ", "FFD896"
			fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H382E26&\1a&H38&}m 0 0 l %.0f 0 l %.0f 58 l 0 58{\p0}`+"\n", r.drawerX+12, y-4, r.highlightW, r.highlightW)
		}
		head := fmt.Sprintf("%s%s · %s", prefix, rev.Title, rev.Author)
		if ts := formatCommentTimestamp(rev.UpdatedAt); ts != "" {
			head += " · " + ts
		}
		head += fmt.Sprintf(pickHUDLoc(r.zh, " (回帖 %d)", " (%d replies)"), rev.Replies)
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs21\b1\bord1\1c&H%s&}%s`+"\n", r.drawerX+24, y, r.font, titleColor, danmaku.EscapeASSText(truncateDisplay(head, r.wrapUnits-2)))
		r.visibleLines = append(r.visibleLines, head)
		y += 28
		if sumLines := wrapRunes(rev.Summary, r.wrapUnits); len(sumLines) > 0 && y+24 <= commentsContentMaxY {
			fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs18\b0\bord1\1c&HCAC4BC&}%s`+"\n", r.drawerX+42, y, r.font, danmaku.EscapeASSText(sumLines[0]))
			y += 24
		}
		y += 14
	}
}

func (r *commentsHUDRenderer) renderThreadsList() {
	y := commentsContentStartY
	if len(r.st.Threads) == 0 {
		msg := pickHUDLoc(r.zh,
			"暂无单集吐槽评论 (可按 ←→ 切换条目长评，或按 B / Shift+M 手动匹配)",
			"No episode comments yet (press ←→ for Reviews, or B / Shift+M to match manually)")
		for _, ln := range wrapRunes(msg, r.wrapUnits-6) {
			fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&HB8B0A8&}%s`+"\n", r.textX, y, r.font, danmaku.EscapeASSText(ln))
			r.visibleLines = append(r.visibleLines, ln)
			y += 28
		}
		return
	}
	heights := make([]float64, len(r.st.Threads))
	for i, th := range r.st.Threads {
		heights[i] = measureThreadHeight(th, th.ID == r.st.ExpandedThreadID, r.st.SpoilerRevealed, r.wrapUnits)
	}
	pageStart := computeViewportStart(heights, r.st.SelectedIdx, commentsContentMaxY-y)
	for idx := pageStart; idx < len(r.st.Threads); idx++ {
		if idx > pageStart && y+48 > commentsContentMaxY {
			break
		}
		y = r.renderThreadItem(r.st.Threads[idx], idx == r.st.SelectedIdx, y)
	}
}

func (r *commentsHUDRenderer) renderThreadItem(th bangumi.EpisodeCommentThread, selected bool, y float64) float64 {
	expanded := th.ID == r.st.ExpandedThreadID
	marker := " "
	if selected {
		marker = "▶"
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H342C25&\1a&H34&}m 0 0 l %.0f 0 l %.0f 28 l 0 28{\p0}`+"\n", r.drawerX+12, y-2, r.highlightW, r.highlightW)
	}
	meta := fmt.Sprintf("%s %s", marker, th.Author)
	if ts := formatCommentTimestamp(th.CreatedAt); ts != "" {
		meta += " · " + ts
	}
	if th.ReactionCount > 0 {
		meta += fmt.Sprintf("  +%d", th.ReactionCount)
	}
	if len(th.Replies) > 0 {
		if expanded {
			meta += fmt.Sprintf(pickHUDLoc(r.zh, "  [▾ 收起 %d 回复]", "  [▾ Hide %d replies]"), len(th.Replies))
		} else {
			meta += fmt.Sprintf(pickHUDLoc(r.zh, "  [▸ %d 回复]", "  [▸ %d replies]"), len(th.Replies))
		}
	}
	fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs20\b1\bord1\1c&HFFD89A&}%s`+"\n", r.drawerX+22, y, r.font, danmaku.EscapeASSText(truncateDisplay(meta, r.wrapUnits)))
	r.visibleLines = append(r.visibleLines, meta)
	y += 26

	assBodyLines := wrapASSText(th.Content.RenderASSText(r.st.SpoilerRevealed, "F4F0EA"), r.wrapUnits)
	plainBodyLines := wrapRunes(th.Content.RenderDisplayText(r.st.SpoilerRevealed), r.wrapUnits)
	maxBody := 3
	if expanded {
		maxBody = 6
	}
	for bi, aln := range assBodyLines {
		if bi >= maxBody || y+24 > commentsContentMaxY {
			break
		}
		fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs20\b0\bord1\1c&HF4F0EA&}%s`+"\n", r.drawerX+40, y, r.font, aln)
		if bi < len(plainBodyLines) {
			r.visibleLines = append(r.visibleLines, plainBodyLines[bi])
		}
		y += 25
	}
	if expanded && len(th.Replies) > 0 {
		y = r.renderExpandedReplies(th.Replies, y)
	}
	return y + 10
}

func (r *commentsHUDRenderer) renderExpandedReplies(replies []bangumi.EpisodeReply, y float64) float64 {
	for ri, rep := range replies {
		if ri >= 4 || y+24 > commentsContentMaxY {
			break
		}
		rtxt := fmt.Sprintf("↳ %s: %s", rep.Author, rep.Content.RenderDisplayText(r.st.SpoilerRevealed))
		for _, rln := range wrapRunes(rtxt, r.wrapUnits-4) {
			if y+22 > commentsContentMaxY {
				break
			}
			fmt.Fprintf(&r.b, `{\an7\pos(%.0f,%.0f)\fn%s\fs18\b0\bord1\1c&HD0CBC2&}%s`+"\n", r.drawerX+56, y, r.font, danmaku.EscapeASSText(rln))
			r.visibleLines = append(r.visibleLines, rln)
			y += 22
		}
	}
	return y
}

func (r *commentsHUDRenderer) renderFooter() {
	fmt.Fprintf(&r.b,
		`{\an7\pos(%.0f,982)\p1\bord0\shad0\1c&H241E1A&\1a&H14&}m 0 0 l %.0f 0 l %.0f 66 l 0 66{\p0}`+"\n",
		r.drawerX, r.drawerW, r.drawerW,
	)
	spoilerState := pickHUDLoc(r.zh, "P:剧透", "P:Spoilers")
	if r.st.SpoilerRevealed {
		spoilerState = pickHUDLoc(r.zh, "P:隐剧透", "P:Hide")
	}
	footer := fmt.Sprintf(
		pickHUDLoc(r.zh, "↑↓/滚轮  Enter全文  S:排序  %s  O:浏览器  B:换番  Esc:关", "↑↓/Wheel  Enter:Full  S:Sort  %s  O:Web  B:Match  Esc:Close"),
		spoilerState,
	)
	fmt.Fprintf(&r.b, `{\an7\pos(%.0f,998)\fn%s\fs17\b0\bord1\1c&HBEC0C4&}%s`, r.drawerX+18, r.font, danmaku.EscapeASSText(footer))
}

func clampIdx(idx, n int) int {
	if idx < 0 {
		return 0
	}
	if idx >= n {
		return n - 1
	}
	return idx
}

func truncateDisplay(s string, maxRunes int) string {
	if maxRunes < 2 {
		maxRunes = 2
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes-1]) + "…"
}
