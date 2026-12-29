package bangumi

import (
	"encoding/json"
	"strings"
	"testing"
)

func assertNoRawSpoilerOutsideSpoiler(t *testing.T, nodes []RichTextNode, inSpoiler bool) {
	t.Helper()
	for _, n := range nodes {
		if n.Kind == NodeLink && n.HasURL {
			low := strings.ToLower(n.URL)
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				t.Fatalf("unsafe NodeLink URL: %q", n.URL)
			}
		}
		if n.Kind == NodeImage && n.HasURL {
			low := strings.ToLower(n.URL)
			if !strings.HasPrefix(low, "http://") && !strings.HasPrefix(low, "https://") {
				t.Fatalf("unsafe NodeImage URL: %q", n.URL)
			}
		}
		nextSpoiler := inSpoiler || (n.Kind == NodeStyled && n.Style == StyleSpoiler)
		if n.Kind == NodeText && !nextSpoiler {
			low := strings.ToLower(n.Text)
			for _, tok := range []string{"[mask]", "[/mask]", "[spoiler]", "[/spoiler]"} {
				if strings.Contains(low, tok) {
					t.Fatalf("raw spoiler tag %q leaked outside spoiler node in text %q", tok, n.Text)
				}
			}
		}
		assertNoRawSpoilerOutsideSpoiler(t, n.Children, nextSpoiler)
	}
}

func sanitizeInnerSpoilerBody(s string) string {
	var b strings.Builder
	count := 0
	for _, r := range s {
		if r == '[' || r == ']' || r == '(' || r == ')' || r == '\x00' {
			continue
		}
		b.WriteRune(r)
		count++
		if count >= 160 {
			break
		}
	}
	return b.String()
}

func FuzzParseBBCode(f *testing.F) {
	for _, seed := range []string{
		"plain text",
		"[mask]secret[/mask]",
		"[spoiler][b]secret[/b][/spoiler]",
		"[mask][u]cross-nested[/mask][/u]",
		"[b]before [mask]hidden[/mask] after[/b]",
		"[url=javascript:alert(1)]click[/url]",
		"[img]https://lain.bgm.tv/a.jpg[/img]",
		"[photo]../../etc/passwd[/photo]",
		"[color=#ff00aa][size=18]styled[/size][/color]",
		"(bgm38)(=A=)(musume_01)",
		strings.Repeat("[b]", 20) + "deep" + strings.Repeat("[/b]", 20),
		"[mask]unclosed",
		"[/mask][/spoiler][][/",
	} {
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 32*1024 {
			return
		}
		rt := ParseBBCode(src, "https://lain.bgm.tv")
		if rt.HasSpoiler != containsSpoiler(rt.Nodes) {
			t.Fatalf("HasSpoiler=%v disagrees with containsSpoiler=%v", rt.HasSpoiler, containsSpoiler(rt.Nodes))
		}
		_ = PlainText(rt.Nodes)
		_ = rt.RenderDisplayText(false)
		_ = rt.RenderDisplayText(true)
		_ = rt.RenderASSText(false, "")
		_ = rt.RenderASSText(true, "FFFFFF")
		if rawJSON, err := json.Marshal(rt); err == nil {
			var roundTrip RichText
			if uerr := json.Unmarshal(rawJSON, &roundTrip); uerr != nil {
				t.Fatalf("RichText JSON round-trip failed: %v", uerr)
			}
		}

		// Balanced [mask]/[spoiler] invariant: raw [mask]/[/mask]/[spoiler]/[/spoiler] must NEVER leak
		// outside spoiler nodes, and masked display/ASS must hide the inner spoiler text.
		inner := sanitizeInnerSpoilerBody(src)
		variants := []string{
			"[mask]" + inner + "[/mask]",
			"[spoiler]" + inner + "[/spoiler]",
			"[mask][b]" + inner + "[/b][/mask]",
			"[mask][u]" + inner + "[/mask]",
			"[b]prefix [mask]" + inner + "[/mask] suffix[/b]",
		}
		for _, v := range variants {
			vrt := ParseBBCode(v, "https://lain.bgm.tv")
			if !vrt.HasSpoiler {
				t.Fatalf("balanced spoiler %q did not set HasSpoiler=true", v)
			}
			assertNoRawSpoilerOutsideSpoiler(t, vrt.Nodes, false)
			maskedDisp := strings.ToLower(vrt.RenderDisplayText(false))
			maskedASS := strings.ToLower(vrt.RenderASSText(false, ""))
			for _, tok := range []string{"[mask]", "[/mask]", "[spoiler]", "[/spoiler]"} {
				if strings.Contains(maskedDisp, tok) {
					t.Fatalf("RenderDisplayText(false) leaked %q for %q -> %q", tok, v, maskedDisp)
				}
				if strings.Contains(maskedASS, tok) {
					t.Fatalf("RenderASSText(false) leaked %q for %q -> %q", tok, v, maskedASS)
				}
			}
		}
	})
}
