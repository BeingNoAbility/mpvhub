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

func RenderCommentsHUDWithCanvas(st CommentsState, resX, resY int) HUDRender {
	if resX <= 0 || resY <= 0 {
		resX = danmaku.CanonicalPlayResX
		resY = danmaku.CanonicalPlayResY
	}
	drawerX, drawerW, wrapUnits := drawerGeometry(resX)
	font := effectiveHUDFont(st.FontName)
	zh := isZhHUD(st.Locale)

	var b strings.Builder
	var visibleLines []string

	// Right-side drawer container
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,32)\p1\bord1.5\shad0\1c&H161210&\1a&H1E&\3c&H5C4D42&\3a&H30&}m 0 0 l %.0f 0 l %.0f 1016 l 0 1016{\p0}`+"\n",
		drawerX, drawerW, drawerW,
	))
	// Header accent bar
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,32)\p1\bord0\shad0\1c&H322822&\1a&H10&}m 0 0 l %.0f 0 l %.0f 92 l 0 92{\p0}`+"\n",
		drawerX, drawerW, drawerW,
	))

	title := st.SubjectTitle
	if strings.TrimSpace(title) == "" {
		title = pickHUDLoc(zh, "Bangumi 剧集评论", "Bangumi Episode Comments")
	}
	epInfo := ""
	if st.EpisodeSort != nil {
		epInfo = fmt.Sprintf(pickHUDLoc(zh, "第%d话", "EP %d"), *st.EpisodeSort)
	}
	if strings.TrimSpace(st.EpisodeTitle) != "" {
		if epInfo != "" {
			epInfo += " · "
		}
		epInfo += st.EpisodeTitle
	}
	headerLine := title
	if epInfo != "" {
		headerLine += " (" + epInfo + ")"
	}
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,46)\fn%s\fs26\b1\bord1\1c&HF6F1EC&\3c&H000000&}%s`+"\n",
		drawerX+22, font, danmaku.EscapeASSText(truncateDisplay(headerLine, max(24, wrapUnits-10))),
	))
	visibleLines = append(visibleLines, headerLine)

	badge := pickHUDLoc(zh, "未匹配条目 (按 B 或 Shift+M 手动匹配 Bangumi)", "Unmatched (press B or Shift+M to match Bangumi)")
	badgeColor := "90A8FF"
	if st.SubjectID != nil && *st.SubjectID > 0 {
		if st.Conflict {
			badge = fmt.Sprintf(pickHUDLoc(zh, "bgm#%d · 多候选冲突，请按 B 或 Shift+M 确认", "bgm#%d · Multiple candidates; press B or Shift+M to confirm"), *st.SubjectID)
			badgeColor = "70B8FF"
		} else {
			badge = fmt.Sprintf(pickHUDLoc(zh, "bgm#%d · %s · 排序:%s", "bgm#%d · %s · Sort: %s"), *st.SubjectID, st.AttributionSrc, st.SortMode.LabelForLocale(zh))
			badgeColor = "98E0B0"
		}
	}
	if st.Loading {
		badge += pickHUDLoc(zh, "  · 加载中…", "  · Loading...")
	}
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,82)\fn%s\fs18\b0\bord1\1c&H%s&\3c&H000000&}%s`+"\n",
		drawerX+22, font, badgeColor, danmaku.EscapeASSText(badge),
	))

	// Tab header + dynamic idx/total position indicator
	epTabColor, revTabColor := "8C8580", "8C8580"
	posCounter := ""
	if st.Tab == TabEpisodeComments {
		epTabColor = "FFD088"
		if st.SelectedThread != nil {
			allLen := len(buildThreadDetailLines(st, wrapUnits))
			if allLen > 0 {
				curLine := st.ThreadDetailScroll + 1
				if curLine > allLen {
					curLine = allLen
				}
				posCounter = fmt.Sprintf(pickHUDLoc(zh, "  行 %d/%d", "  Line %d/%d"), curLine, allLen)
			}
		} else if len(st.Threads) > 0 {
			posCounter = fmt.Sprintf("  %d/%d", clampIdx(st.SelectedIdx, len(st.Threads))+1, len(st.Threads))
		}
	} else {
		revTabColor = "FFD088"
		if st.SelectedReview != nil {
			allLen := len(buildReviewDetailLines(st, wrapUnits))
			if allLen > 0 {
				curLine := st.DetailScroll + 1
				if curLine > allLen {
					curLine = allLen
				}
				posCounter = fmt.Sprintf(pickHUDLoc(zh, "  行 %d/%d", "  Line %d/%d"), curLine, allLen)
			}
		} else if len(st.Reviews) > 0 {
			posCounter = fmt.Sprintf("  %d/%d", clampIdx(st.SelectedIdx, len(st.Reviews))+1, len(st.Reviews))
		}
	}
	revCountLabel := fmt.Sprintf("%d", len(st.Reviews))
	if st.ReviewTotal > len(st.Reviews) {
		revCountLabel = fmt.Sprintf("%d/%d", len(st.Reviews), st.ReviewTotal)
	}
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,134)\fn%s\fs21\b1\bord1\1c&H%s&\3c&H000000&}[1] %s (%d)    {\1c&H%s&}[2] %s (%s){\fs18\1c&HB8B0A8&}%s`+"\n",
		drawerX+22, font, epTabColor, pickHUDLoc(zh, "单集评论", "Comments"), len(st.Threads), revTabColor, pickHUDLoc(zh, "条目长评", "Reviews"), revCountLabel, posCounter,
	))

	y := commentsContentStartY
	maxY := commentsContentMaxY
	textX := drawerX + 28
	highlightW := drawerW - 24

	if st.Loading && len(st.Reviews) == 0 && len(st.Threads) == 0 && st.SelectedReview == nil && st.SelectedThread == nil {
		msg := pickHUDLoc(zh, "正在加载 Bangumi 评论...", "Loading Bangumi comments...")
		b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs22\bord1\1c&HE0E0E0&}%s`+"\n", textX, y, font, msg))
		visibleLines = append(visibleLines, msg)
	} else if st.ErrorText != "" && len(st.Reviews) == 0 && len(st.Threads) == 0 && st.SelectedReview == nil && st.SelectedThread == nil {
		msg := pickHUDLoc(zh, "加载提示: ", "Notice: ") + st.ErrorText
		for _, ln := range wrapRunes(msg, wrapUnits-6) {
			if y > maxY {
				break
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&H8E9AFF&}%s`+"\n", textX, y, font, danmaku.EscapeASSText(ln)))
			visibleLines = append(visibleLines, ln)
			y += 30
		}
	} else if st.Tab == TabEpisodeComments && st.SelectedThread != nil {
		// Full scrollable episode thread detail + ALL replies (no 6-line / 4-reply truncation!)
		th := st.SelectedThread
		ts := formatCommentTimestamp(th.CreatedAt)
		detailHead := fmt.Sprintf("%s", th.Author)
		if ts != "" {
			detailHead += " · " + ts
		}
		if th.ReactionCount > 0 {
			detailHead += fmt.Sprintf("  +%d", th.ReactionCount)
		}
		detailHead += pickHUDLoc(zh, "  (←/BS 返回列表)", "  (←/BS Back)")
		b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs21\b1\bord1\1c&HFFD8A8&}%s`+"\n", textX, y, font, danmaku.EscapeASSText(truncateDisplay(detailHead, wrapUnits-4))))
		visibleLines = append(visibleLines, detailHead)
		y += 34

		allBody := buildThreadDetailLines(st, wrapUnits)
		maxScroll := MaxThreadDetailScrollForCanvas(st, resX)
		startLine := st.ThreadDetailScroll
		if startLine < 0 {
			startLine = 0
		}
		if startLine > maxScroll {
			startLine = maxScroll
		}
		for i := startLine; i < len(allBody); i++ {
			if y+26 > maxY {
				break
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs20\b0\bord1\1c&HF4F0EA&}%s`+"\n", textX, y, font, allBody[i].ass))
			visibleLines = append(visibleLines, allBody[i].plain)
			y += 28
		}
	} else if st.Tab == TabSubjectReviews && st.SelectedReview != nil {
		// Render selected long review detail + comments with rich ASS BBCode formatting
		rev := st.SelectedReview
		detailHead := fmt.Sprintf(pickHUDLoc(zh, "《%s》 · %s (← 返回列表)", "%s · %s (← Back)"), rev.Title, rev.Author)
		b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs22\b1\bord1\1c&HFFD8A8&}%s`+"\n", textX, y, font, danmaku.EscapeASSText(truncateDisplay(detailHead, wrapUnits-4))))
		visibleLines = append(visibleLines, detailHead)
		y += 34

		allBody := buildReviewDetailLines(st, wrapUnits)
		maxScroll := MaxReviewDetailScrollForCanvas(st, resX)
		startLine := st.DetailScroll
		if startLine < 0 {
			startLine = 0
		}
		if startLine > maxScroll {
			startLine = maxScroll
		}
		for i := startLine; i < len(allBody); i++ {
			if y+26 > maxY {
				break
			}
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs20\b0\bord1\1c&HF0ECE6&}%s`+"\n", textX, y, font, allBody[i].ass))
			visibleLines = append(visibleLines, allBody[i].plain)
			y += 28
		}
	} else if st.Tab == TabSubjectReviews {
		if len(st.Reviews) == 0 {
			msg := pickHUDLoc(zh, "暂无条目长评", "No reviews available")
			b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&HB8B0A8&}%s`+"\n", textX, y, font, msg))
			visibleLines = append(visibleLines, msg)
		} else {
			heights := make([]float64, len(st.Reviews))
			for i, rev := range st.Reviews {
				heights[i] = measureReviewHeight(rev, wrapUnits)
			}
			pageStart := computeViewportStart(heights, st.SelectedIdx, maxY-y)
			for idx := pageStart; idx < len(st.Reviews); idx++ {
				if idx > pageStart && y+heights[idx] > maxY {
					break
				}
				rev := st.Reviews[idx]
				selected := idx == st.SelectedIdx
				prefix := "  "
				titleColor := "ECE8E2"
				if selected {
					prefix = "▶ "
					titleColor = "FFD896"
					b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H382E26&\1a&H38&}m 0 0 l %.0f 0 l %.0f 58 l 0 58{\p0}`+"\n", drawerX+12, y-4, highlightW, highlightW))
				}
				ts := formatCommentTimestamp(rev.UpdatedAt)
				head := fmt.Sprintf("%s%s · %s", prefix, rev.Title, rev.Author)
				if ts != "" {
					head += " · " + ts
				}
				head += fmt.Sprintf(pickHUDLoc(zh, " (回帖 %d)", " (%d replies)"), rev.Replies)
				b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs21\b1\bord1\1c&H%s&}%s`+"\n", drawerX+24, y, font, titleColor, danmaku.EscapeASSText(truncateDisplay(head, wrapUnits-2))))
				visibleLines = append(visibleLines, head)
				y += 28
				for _, sumLn := range wrapRunes(rev.Summary, wrapUnits) {
					if y+24 > maxY {
						break
					}
					b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs18\b0\bord1\1c&HCAC4BC&}%s`+"\n", drawerX+42, y, font, danmaku.EscapeASSText(sumLn)))
					y += 24
					break
				}
				y += 14
			}
		}
	} else {
		// Episode Comments Thread list (dynamically height-anchored so SelectedIdx is never clipped)
		if len(st.Threads) == 0 {
			msg := pickHUDLoc(zh,
				"暂无单集吐槽评论 (可按 ←→ 切换条目长评，或按 B / Shift+M 手动匹配)",
				"No episode comments yet (press ←→ for Reviews, or B / Shift+M to match manually)")
			for _, ln := range wrapRunes(msg, wrapUnits-6) {
				b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs21\bord1\1c&HB8B0A8&}%s`+"\n", textX, y, font, danmaku.EscapeASSText(ln)))
				visibleLines = append(visibleLines, ln)
				y += 28
			}
		} else {
			heights := make([]float64, len(st.Threads))
			for i, th := range st.Threads {
				heights[i] = measureThreadHeight(th, th.ID == st.ExpandedThreadID, st.SpoilerRevealed, wrapUnits)
			}
			pageStart := computeViewportStart(heights, st.SelectedIdx, maxY-y)
			for idx := pageStart; idx < len(st.Threads); idx++ {
				if idx > pageStart && y+48 > maxY {
					break
				}
				th := st.Threads[idx]
				selected := idx == st.SelectedIdx
				expanded := th.ID == st.ExpandedThreadID

				if selected {
					b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\p1\bord0\shad0\1c&H342C25&\1a&H34&}m 0 0 l %.0f 0 l %.0f 28 l 0 28{\p0}`+"\n", drawerX+12, y-2, highlightW, highlightW))
				}
				marker := " "
				if selected {
					marker = "▶"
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
						meta += fmt.Sprintf(pickHUDLoc(zh, "  [▾ 收起 %d 回复]", "  [▾ Hide %d replies]"), len(th.Replies))
					} else {
						meta += fmt.Sprintf(pickHUDLoc(zh, "  [▸ %d 回复]", "  [▸ %d replies]"), len(th.Replies))
					}
				}
				b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs20\b1\bord1\1c&HFFD89A&}%s`+"\n", drawerX+22, y, font, danmaku.EscapeASSText(truncateDisplay(meta, wrapUnits))))
				visibleLines = append(visibleLines, meta)
				y += 26

				assBodyLines := wrapASSText(th.Content.RenderASSText(st.SpoilerRevealed, "F4F0EA"), wrapUnits)
				plainBodyLines := wrapRunes(th.Content.RenderDisplayText(st.SpoilerRevealed), wrapUnits)
				maxBody := 3
				if expanded {
					maxBody = 6
				}
				for bi, aln := range assBodyLines {
					if bi >= maxBody || y+24 > maxY {
						break
					}
					b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs20\b0\bord1\1c&HF4F0EA&}%s`+"\n", drawerX+40, y, font, aln))
					if bi < len(plainBodyLines) {
						visibleLines = append(visibleLines, plainBodyLines[bi])
					}
					y += 25
				}

				if expanded && len(th.Replies) > 0 {
					for ri, rep := range th.Replies {
						if ri >= 4 || y+24 > maxY {
							break
						}
						rtxt := fmt.Sprintf("↳ %s: %s", rep.Author, rep.Content.RenderDisplayText(st.SpoilerRevealed))
						for _, rln := range wrapRunes(rtxt, wrapUnits-4) {
							if y+22 > maxY {
								break
							}
							b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,%.0f)\fn%s\fs18\b0\bord1\1c&HD0CBC2&}%s`+"\n", drawerX+56, y, font, danmaku.EscapeASSText(rln)))
							visibleLines = append(visibleLines, rln)
							y += 22
						}
					}
				}
				y += 10
			}
		}
	}

	// Footer hint bar
	b.WriteString(fmt.Sprintf(
		`{\an7\pos(%.0f,982)\p1\bord0\shad0\1c&H241E1A&\1a&H14&}m 0 0 l %.0f 0 l %.0f 66 l 0 66{\p0}`+"\n",
		drawerX, drawerW, drawerW,
	))
	spoilerState := pickHUDLoc(zh, "P:剧透", "P:Spoilers")
	if st.SpoilerRevealed {
		spoilerState = pickHUDLoc(zh, "P:隐剧透", "P:Hide")
	}
	footer := fmt.Sprintf(
		pickHUDLoc(zh, "↑↓/滚轮  Enter全文  S:排序  %s  O:浏览器  B:换番  Esc:关", "↑↓/Wheel  Enter:Full  S:Sort  %s  O:Web  B:Match  Esc:Close"),
		spoilerState,
	)
	b.WriteString(fmt.Sprintf(`{\an7\pos(%.0f,998)\fn%s\fs17\b0\bord1\1c&HBEC0C4&}%s`, drawerX+18, font, danmaku.EscapeASSText(footer)))

	return HUDRender{Data: b.String(), VisibleLines: visibleLines, ResX: resX, ResY: resY}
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
