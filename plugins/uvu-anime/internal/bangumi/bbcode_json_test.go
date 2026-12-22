package bangumi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/plugins/uvu-anime/internal/bangumi"
)

func TestRichTextTypedJSONAST(t *testing.T) {
	rt := bangumi.ParseBBCode("[b]粗体[/b] [mask]剧透[/mask] [url=https://bgm.tv/ep/1]链接[/url] [img]https://lain.bgm.tv/pic/a.jpg[/img] (bgm38)", "https://lain.bgm.tv")
	raw, err := json.Marshal(rt)
	if err != nil {
		t.Fatalf("marshal RichText: %v", err)
	}
	s := string(raw)
	for _, want := range []string{`"kind":"styled"`, `"kind":"link"`, `"kind":"image"`, `"kind":"emoji"`, `"hasSpoiler":true`} {
		if !strings.Contains(s, want) {
			t.Fatalf("expected %s in JSON AST, got: %s", want, s)
		}
	}
	var decoded bangumi.RichText
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal RichText: %v", err)
	}
	if !decoded.HasSpoiler || len(decoded.Nodes) != len(rt.Nodes) {
		t.Fatalf("round-trip mismatch: got %+v want %+v", decoded, rt)
	}
}
