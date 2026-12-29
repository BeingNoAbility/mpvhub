package bangumi_test

import (
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
)

func TestParseBBCodeNestedAndCrossNestedSpoilers(t *testing.T) {
	cases := []struct {
		name           string
		input          string
		secret         string
		wantPlain      string
		wantLinkURL    string
		wantASSReveal  string
	}{
		{
			name:          "mask_with_unclosed_underline",
			input:         "[mask][u]secret[/mask]",
			secret:        "secret",
			wantPlain:     "secret",
			wantASSReveal: `{\u1}secret{\u0}`,
		},
		{
			name:          "mask_with_cross_nested_bold",
			input:         "[mask][b]secret[/mask][/b]",
			secret:        "secret",
			wantPlain:     "secret[/b]",
			wantASSReveal: `{\b1}secret{\b0}`,
		},
		{
			name:        "mask_with_unclosed_url",
			input:       "[mask][url=https://bgm.tv/ep/1]text[/mask]",
			secret:      "text",
			wantPlain:   "text",
			wantLinkURL: "https://bgm.tv/ep/1",
		},
		{
			name:          "mask_with_multiple_unclosed_inner_tags",
			input:         "[mask][b][u]deep-spoiler[/mask]",
			secret:        "deep-spoiler",
			wantPlain:     "deep-spoiler",
			wantASSReveal: `{\b1}{\u1}deep-spoiler{\u0}{\b0}`,
		},
		{
			name:      "mask_closed_by_spoiler_alias",
			input:     "[mask]alias-one[/spoiler]",
			secret:    "alias-one",
			wantPlain: "alias-one",
		},
		{
			name:      "spoiler_closed_by_mask_alias",
			input:     "[spoiler][i]alias-two[/mask]",
			secret:    "alias-two",
			wantPlain: "alias-two",
		},
		{
			name:      "outer_bold_unwinds_unclosed_inner_mask",
			input:     "[b]visible [mask]hidden-inside-bold[/b]",
			secret:    "hidden-inside-bold",
			wantPlain: "visible hidden-inside-bold",
		},
		{
			name:      "nested_masks_match_nearest",
			input:     "[mask]outer [mask]inner[/mask] tail[/mask]",
			secret:    "inner",
			wantPlain: "outer inner tail",
		},
		{
			name:      "mask_with_invalid_unclosed_url_keeps_masked_without_fake_closing_tag",
			input:     "[mask][url]not-a-valid-url[/mask]",
			secret:    "not-a-valid-url",
			wantPlain: "[url]not-a-valid-url",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := bangumi.ParseBBCode(tc.input, "https://lain.bgm.tv")
			if !rt.HasSpoiler {
				t.Fatalf("expected HasSpoiler=true for %q, got nodes=%+v", tc.input, rt.Nodes)
			}

			maskedDisplay := rt.RenderDisplayText(false)
			if strings.Contains(maskedDisplay, tc.secret) {
				t.Fatalf("RenderDisplayText(false) leaked secret %q: %q", tc.secret, maskedDisplay)
			}
			if strings.Contains(maskedDisplay, "[mask]") || strings.Contains(maskedDisplay, "[/mask]") ||
				strings.Contains(maskedDisplay, "[spoiler]") || strings.Contains(maskedDisplay, "[/spoiler]") {
				t.Fatalf("RenderDisplayText(false) leaked raw spoiler tag: %q", maskedDisplay)
			}
			if !strings.Contains(maskedDisplay, "[剧透已隐藏 · 按P展开]") {
				t.Fatalf("RenderDisplayText(false) missing spoiler mask placeholder: %q", maskedDisplay)
			}

			maskedASS := rt.RenderASSText(false, "")
			if strings.Contains(maskedASS, tc.secret) {
				t.Fatalf("RenderASSText(false) leaked secret %q: %q", tc.secret, maskedASS)
			}
			if strings.Contains(maskedASS, "[mask]") || strings.Contains(maskedASS, "[/mask]") {
				t.Fatalf("RenderASSText(false) leaked raw [mask] tag: %q", maskedASS)
			}

			if gotPlain := bangumi.PlainText(rt.Nodes); gotPlain != tc.wantPlain {
				t.Fatalf("PlainText mismatch: got=%q want=%q (nodes=%+v)", gotPlain, tc.wantPlain, rt.Nodes)
			}

			revealedDisplay := rt.RenderDisplayText(true)
			if !strings.Contains(revealedDisplay, tc.secret) {
				t.Fatalf("RenderDisplayText(true) missing revealed secret %q: %q", tc.secret, revealedDisplay)
			}

			if tc.wantASSReveal != "" {
				revealedASS := rt.RenderASSText(true, "")
				if !strings.Contains(revealedASS, tc.wantASSReveal) {
					t.Fatalf("RenderASSText(true) missing %q in %q", tc.wantASSReveal, revealedASS)
				}
			}

			if tc.wantLinkURL != "" {
				foundLink := false
				var walk func([]bangumi.RichTextNode)
				walk = func(nodes []bangumi.RichTextNode) {
					for _, n := range nodes {
						if n.Kind == bangumi.NodeLink && n.URL == tc.wantLinkURL {
							foundLink = true
						}
						walk(n.Children)
					}
				}
				walk(rt.Nodes)
				if !foundLink {
					t.Fatalf("expected NodeLink with URL %q inside spoiler AST, got %+v", tc.wantLinkURL, rt.Nodes)
				}
			}
		})
	}
}
