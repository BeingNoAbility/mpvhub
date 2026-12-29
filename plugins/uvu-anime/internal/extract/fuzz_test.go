package extract

import (
	"strings"
	"testing"
)

func FuzzParseMediaIdentitySignals(f *testing.F) {
	f.Add(
		"[SubGroup] Sousou no Frieren - 01 [1080p][HEVC].mkv",
		"/Anime/Sousou no Frieren/Season 1/[SubGroup] Sousou no Frieren - 01 [1080p][HEVC].mkv",
		"[SubGroup] Sousou no Frieren - 02 [1080p].mkv\n[SubGroup] Sousou no Frieren - 03 [1080p].mkv",
	)
	f.Add(
		"【字幕组】【葬送的芙莉莲】[01][1080P].mp4",
		`D:\番剧\葬送的芙莉莲\第1季\【字幕组】【葬送的芙莉莲】[01][1080P].mp4`,
		"",
	)
	f.Add("Show S02E05.5v2.mkv", "/anime/Show/S02/Show S02E05.5v2.mkv", "")
	f.Add("[Group] Anime SP01 [BD].mkv", "/anime/Anime/OVA/[Group] Anime SP01 [BD].mkv", "")
	f.Add("Kimi no Na wa (2016) [2160p].mkv", "/Movies/Kimi no Na wa/Kimi no Na wa (2016).mkv", "")
	f.Add("", "", "")
	f.Add("[[[【【【unclosed.mkv", "///\\\\\\///", "a.mkv\nb.mkv\n")

	f.Fuzz(func(t *testing.T, fileName, logicalPath, siblingsRaw string) {
		if len(fileName) > 4096 || len(logicalPath) > 4096 || len(siblingsRaw) > 8192 {
			return
		}
		var siblings []string
		if siblingsRaw != "" {
			siblings = strings.Split(siblingsRaw, "\n")
			if len(siblings) > 32 {
				siblings = siblings[:32]
			}
		}

		sig := ParseMediaIdentitySignals(fileName, logicalPath, siblings)
		if len(sig.QueryCandidates) > 5 {
			t.Fatalf("QueryCandidates exceeded cap 5: %d", len(sig.QueryCandidates))
		}
		seen := make(map[string]bool, len(sig.QueryCandidates))
		for _, q := range sig.QueryCandidates {
			if strings.TrimSpace(q) == "" {
				t.Fatalf("empty QueryCandidate in %+v", sig.QueryCandidates)
			}
			if seen[q] {
				t.Fatalf("duplicate QueryCandidate %q in %+v", q, sig.QueryCandidates)
			}
			seen[q] = true
		}
		if strings.Contains(sig.LogicalPath, "\\") || strings.Contains(sig.LogicalPath, "//") {
			t.Fatalf("LogicalPath not normalized: %q", sig.LogicalPath)
		}
		if sig.IsSpecial && sig.EpisodeHint != nil {
			t.Fatalf("IsSpecial and EpisodeHint must be mutually exclusive: %+v", sig)
		}
		if sig.EpisodeDecimalHint != nil && sig.EpisodeHint != nil {
			t.Fatalf("EpisodeDecimalHint and EpisodeHint must be mutually exclusive: %+v", sig)
		}
		if sig.SiblingMinEpisode != nil && sig.SiblingMaxEpisode != nil && *sig.SiblingMinEpisode > *sig.SiblingMaxEpisode {
			t.Fatalf("SiblingMinEpisode (%d) > SiblingMaxEpisode (%d)", *sig.SiblingMinEpisode, *sig.SiblingMaxEpisode)
		}

		cleaned := CleanSearchKeyword(fileName)
		if len([]rune(cleaned)) > 40 {
			t.Fatalf("CleanSearchKeyword exceeded 40 runes: %d (%q)", len([]rune(cleaned)), cleaned)
		}
		_ = ExtractEpisode(fileName)
		_ = ExtractSeason(fileName)
		_ = ExtractSpecialInfo(fileName)
		_ = ExtractFractionalEpisode(fileName)
		_ = FormatSxxExx(fileName)
	})
}
