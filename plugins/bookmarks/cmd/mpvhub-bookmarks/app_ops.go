package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func (a *App) currentFileKeyLocked() string {
	if a.currentFile == "" {
		return "__default__"
	}
	return a.currentFile
}

func (a *App) currentTimePos(ctx context.Context) float64 {
	if a.ipc != nil {
		if pos, err := a.ipc.GetPropertyFloat(ctx, "time-pos"); err == nil {
			return pos
		}
	}
	a.mu.Lock()
	pos := a.timePos
	a.mu.Unlock()
	return pos
}

func (a *App) savedBookmarkSummary() (total int, files int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, list := range a.byFile {
		if len(list) > 0 {
			files++
			total += len(list)
		}
	}
	return total, files
}

func (a *App) isZhOSD() bool {
	a.mu.Lock()
	loc := strings.TrimSpace(a.locale)
	a.mu.Unlock()
	if loc != "" {
		return isZhLang(loc)
	}
	for _, k := range []string{"MPVHUB_LOCALE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			return isZhLang(v)
		}
	}
	return false
}

func (a *App) effectiveOSDZh(fallbackZh bool) bool {
	a.mu.Lock()
	loc := strings.TrimSpace(a.locale)
	a.mu.Unlock()
	if loc != "" {
		return isZhLang(loc)
	}
	return fallbackZh
}

func (a *App) showOSD(ctx context.Context, fallbackZh bool, zhMsg, enMsg string) {
	if a.ipc == nil {
		return
	}
	osdMsg := pickLocale(a.effectiveOSDZh(fallbackZh), zhMsg, enMsg)
	_, _ = a.ipc.Command(ctx, []any{"show-text", osdMsg, 1800})
}

func (a *App) persistLocked() {
	raw, err := json.MarshalIndent(a.byFile, "", "  ")
	if err != nil {
		return
	}
	tmp := a.storePath + "." + runtimehub.NewID(4) + ".tmp"
	if os.WriteFile(tmp, raw, 0o600) == nil {
		if err := runtimehub.AtomicReplaceFile(tmp, a.storePath); err != nil {
			_ = os.Remove(tmp)
		}
	}
}

func (a *App) refreshABState(ctx context.Context) string {
	if a.ipc == nil {
		a.mu.Lock()
		st := a.abState
		a.mu.Unlock()
		return st
	}
	abA, errA := a.ipc.GetPropertyFloat(ctx, "ab-loop-a")
	abB, errB := a.ipc.GetPropertyFloat(ctx, "ab-loop-b")
	validA := errA == nil && !math.IsNaN(abA) && !math.IsInf(abA, 0)
	validB := errB == nil && !math.IsNaN(abB) && !math.IsInf(abB, 0)
	st := "off"
	if validA && validB {
		st = "active"
	} else if validA {
		st = "a-set"
	}
	a.mu.Lock()
	a.abState = st
	a.hasABA = validA
	a.hasABB = validB
	if validA {
		a.abA = abA
	} else {
		a.abA = 0
	}
	if validB {
		a.abB = abB
	} else {
		a.abB = 0
	}
	a.mu.Unlock()
	return st
}

func (a *App) formatABStatusLabelLocked(zh bool) string {
	switch a.abState {
	case "a-set":
		if a.hasABA {
			stampA := formatStamp(a.abA)
			return pickLocale(zh, "已设 A "+stampA, "A "+stampA)
		}
		return pickLocale(zh, "已设 A 点", "A Set")
	case "active":
		if a.hasABA && a.hasABB {
			stampA := formatStamp(a.abA)
			stampB := formatStamp(a.abB)
			return pickLocale(zh, "循环 "+stampA+" → "+stampB, stampA+" → "+stampB)
		}
		return pickLocale(zh, "循环中", "Active")
	default:
		return pickLocale(zh, "已关闭", "Off")
	}
}

func formatStamp(sec float64) string {
	if sec < 0 || math.IsNaN(sec) || math.IsInf(sec, 0) {
		sec = 0
	}
	totalTenths := int64(math.Round(sec * 10))
	m := totalTenths / 600
	remTenths := totalTenths % 600
	return fmt.Sprintf("%02d:%02d.%d", m, remTenths/10, remTenths%10)
}

func (a *App) addCurrentBookmark(ctx context.Context, zh bool) (Bookmark, string) {
	pos := a.currentTimePos(ctx)
	var path, title string
	if a.ipc != nil {
		path, _ = a.ipc.GetPropertyString(ctx, "path")
		title, _ = a.ipc.GetPropertyString(ctx, "media-title")
	}

	stamp := formatStamp(pos)
	label := pickLocale(zh, fmt.Sprintf("书签 @ %s", stamp), fmt.Sprintf("Bookmark @ %s", stamp))

	a.mu.Lock()
	if path != "" {
		a.currentFile = path
	}
	if title != "" {
		a.currentTitle = title
	}
	key := a.currentFileKeyLocked()
	bm := Bookmark{
		ID:        runtimehub.NewID(4),
		TimeSec:   math.Round(pos*10) / 10,
		Label:     label,
		CreatedAt: time.Now().UnixMilli(),
	}
	a.byFile[key] = append(a.byFile[key], bm)
	a.persistLocked()
	a.revision++
	a.mu.Unlock()

	bmStamp := formatStamp(bm.TimeSec)
	zhMsg := fmt.Sprintf("已添加书签 %s", bmStamp)
	enMsg := fmt.Sprintf("Added bookmark %s", bmStamp)
	a.showOSD(ctx, zh, zhMsg, enMsg)
	return bm, pickLocale(zh, zhMsg, enMsg)
}

func (a *App) jumpBookmark(ctx context.Context, id string, zh bool) (string, error) {
	a.mu.Lock()
	key := a.currentFileKeyLocked()
	var found *Bookmark
	for i := range a.byFile[key] {
		if a.byFile[key][i].ID == id {
			c := a.byFile[key][i]
			found = &c
			break
		}
	}
	leadIn := a.cfg.LeadInSec
	autoResume := a.cfg.AutoResume
	a.mu.Unlock()
	if found == nil {
		if zh {
			return "", fmt.Errorf("未找到书签 %q", id)
		}
		return "", fmt.Errorf("bookmark %q not found", id)
	}
	target := math.Max(0, found.TimeSec-leadIn)
	if a.ipc != nil {
		if _, err := a.ipc.Command(ctx, []any{"seek", target, "absolute"}); err != nil {
			return "", err
		}
		if autoResume {
			_ = a.ipc.SetProperty(ctx, "pause", false)
		}
	}
	stamp := formatStamp(found.TimeSec)
	zhMsg := fmt.Sprintf("已跳转至 %s（回退偏移 %.1fs）", stamp, leadIn)
	enMsg := fmt.Sprintf("Jumped to %s (lead-in %.1fs)", stamp, leadIn)
	a.showOSD(ctx, zh, zhMsg, enMsg)
	return pickLocale(zh, zhMsg, enMsg), nil
}

func selectPrevBookmark(list []Bookmark, pos, leadIn float64) (Bookmark, bool) {
	if len(list) == 0 {
		return Bookmark{}, false
	}
	sorted := append([]Bookmark(nil), list...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].TimeSec < sorted[j].TimeSec })
	// When leadIn < 0, jumping to bookmark B lands at B.TimeSec - leadIn (> B.TimeSec).
	// Expanding the backward threshold by -leadIn guarantees pressing Alt+Shift+b
	// steps cleanly to the previous bookmark instead of re-selecting B in an infinite loop.
	threshold := math.Max(0.5, -leadIn+0.5)
	chosen := sorted[len(sorted)-1]
	for i := len(sorted) - 1; i >= 0; i-- {
		if sorted[i].TimeSec < pos-threshold {
			chosen = sorted[i]
			break
		}
	}
	return chosen, true
}

func (a *App) jumpPrevBookmark(ctx context.Context) (string, error) {
	pos := a.currentTimePos(ctx)
	a.mu.Lock()
	key := a.currentFileKeyLocked()
	list := append([]Bookmark(nil), a.byFile[key]...)
	leadIn := a.cfg.LeadInSec
	a.mu.Unlock()
	zh := a.isZhOSD()
	chosen, ok := selectPrevBookmark(list, pos, leadIn)
	if !ok {
		msg := pickLocale(zh, "当前视频暂无书签", "No bookmarks for current video")
		if a.ipc != nil {
			_, _ = a.ipc.Command(ctx, []any{"show-text", msg, 1800})
		}
		return "", fmt.Errorf("no bookmarks for current file")
	}
	return a.jumpBookmark(ctx, chosen.ID, zh)
}

func (a *App) deleteBookmark(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFileKeyLocked()
	list := a.byFile[key]
	out := make([]Bookmark, 0, len(list))
	removed := false
	for _, bm := range list {
		if bm.ID == id {
			removed = true
			continue
		}
		out = append(out, bm)
	}
	if !removed {
		return false
	}
	a.byFile[key] = out
	a.persistLocked()
	a.revision++
	return true
}

func (a *App) listNodes(zh bool) []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFileKeyLocked()
	list := append([]Bookmark(nil), a.byFile[key]...)
	if a.cfg.SortOrder == "recent" {
		sort.SliceStable(list, func(i, j int) bool { return list[i].CreatedAt > list[j].CreatedAt })
	} else {
		sort.SliceStable(list, func(i, j int) bool { return list[i].TimeSec < list[j].TimeSec })
	}
	delLabel := pickLocale(zh, "删除", "Delete")
	nodes := make([]map[string]any, 0, len(list))
	for _, bm := range list {
		confirm := pickLocale(zh, fmt.Sprintf("确认删除「%s」？", bm.Label), fmt.Sprintf("Delete %q?", bm.Label))
		nodes = append(nodes, map[string]any{
			"id":         bm.ID,
			"title":      bm.Label,
			"subtitle":   a.currentTitle,
			"badge":      formatStamp(bm.TimeSec),
			"expandable": false,
			"actions": []map[string]any{{
				"actionId":    "delete_bookmark",
				"label":       delLabel,
				"variant":     "danger",
				"confirmText": confirm,
			}},
		})
	}
	return nodes
}

func (a *App) extStateEnvelope() (int64, map[string]any) {
	return a.extStateEnvelopeForLocale(false)
}

func (a *App) extStateEnvelopeForLocale(zh bool) (int64, map[string]any) {
	a.mu.Lock()
	defer a.mu.Unlock()
	key := a.currentFileKeyLocked()
	return a.revision, map[string]any{
		"bookmarkCount": len(a.byFile[key]),
		"abStatus":      a.abState,
		"abStatusLabel": a.formatABStatusLabelLocked(zh),
		"leadInSec":     a.cfg.LeadInSec,
		"autoResume":    a.cfg.AutoResume,
		"sortOrder":     a.cfg.SortOrder,
	}
}

func (a *App) secretState() map[string]any {
	a.mu.Lock()
	tok := a.cfg.SyncToken
	a.mu.Unlock()
	if env := strings.TrimSpace(os.Getenv(envSyncTok)); env != "" {
		return map[string]any{"syncToken": map[string]any{"configured": true, "source": "env", "maskedHint": maskSecret(env)}}
	}
	if strings.TrimSpace(tok) != "" {
		return map[string]any{"syncToken": map[string]any{"configured": true, "source": "file", "maskedHint": maskSecret(tok)}}
	}
	return map[string]any{"syncToken": map[string]any{"configured": false}}
}

func (a *App) handleIPCPropertyChange(ctx context.Context, ev mpvipc.Event) {
	switch ev.Name {
	case "path":
		var s string
		if json.Unmarshal(ev.Data, &s) == nil && s != "" {
			a.mu.Lock()
			if a.currentFile != s {
				a.currentFile = s
				a.revision++
			}
			a.mu.Unlock()
		}
	case "media-title":
		var s string
		if json.Unmarshal(ev.Data, &s) == nil {
			a.mu.Lock()
			a.currentTitle = s
			a.mu.Unlock()
		}
	case "time-pos":
		var f float64
		if json.Unmarshal(ev.Data, &f) == nil {
			a.mu.Lock()
			a.timePos = f
			a.mu.Unlock()
		}
	case "user-data/mpvhub-locale":
		var s string
		if json.Unmarshal(ev.Data, &s) == nil {
			a.mu.Lock()
			a.locale = s
			a.mu.Unlock()
		}
	case "user-data/mpvhub-bookmarks-cmd":
		var raw string
		if json.Unmarshal(ev.Data, &raw) == nil && raw != "" {
			var cmd struct {
				Cmd string `json:"cmd"`
			}
			if json.Unmarshal([]byte(raw), &cmd) == nil {
				switch cmd.Cmd {
				case "add":
					_, _ = a.addCurrentBookmark(ctx, a.isZhOSD())
				case "jump_prev":
					_, _ = a.jumpPrevBookmark(ctx)
				}
			}
		}
	}
}

func (a *App) runIPCWatcher(ctx context.Context) {
	_ = a.ipc.ObserveProperty(ctx, 1, "path")
	_ = a.ipc.ObserveProperty(ctx, 2, "media-title")
	_ = a.ipc.ObserveProperty(ctx, 3, "time-pos")
	_ = a.ipc.ObserveProperty(ctx, 4, "user-data/mpvhub-bookmarks-cmd")
	_ = a.ipc.ObserveProperty(ctx, 5, "user-data/mpvhub-locale")
	if p, err := a.ipc.GetPropertyString(ctx, "path"); err == nil && p != "" {
		a.mu.Lock()
		a.currentFile = p
		a.mu.Unlock()
	}
	if t, err := a.ipc.GetPropertyString(ctx, "media-title"); err == nil && t != "" {
		a.mu.Lock()
		a.currentTitle = t
		a.mu.Unlock()
	}
	if loc, err := a.ipc.GetPropertyString(ctx, "user-data/mpvhub-locale"); err == nil && loc != "" {
		a.mu.Lock()
		a.locale = loc
		a.mu.Unlock()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.ipc.Done():
			return
		case ev, ok := <-a.ipc.Events():
			if !ok {
				return
			}
			if ev.Event == "property-change" {
				a.handleIPCPropertyChange(ctx, ev)
			}
		}
	}
}
