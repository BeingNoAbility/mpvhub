package inputconf

import (
	"bytes"
	"strings"
	"testing"
)

func FuzzParseInputConfRoundTrip(f *testing.F) {
	f.Add([]byte("SPACE cycle pause #! Play/Pause\nMBTN_RIGHT script-binding uosc/menu #menu: Open\n"))
	f.Add([]byte("\xEF\xBB\xBFUP {discnav} discnav up\r\n; show-text \"a # b\" # note\r\n"))
	f.Add([]byte(ManagedAnchorBegin + "\nTAB script-binding uosc/toggle-ui\n" + ManagedAnchorEnd + "\ng-T seek 5\n"))
	f.Add([]byte(ManagedAnchorBegin + "\nSPACE cycle pause\n# orphan begin only"))
	f.Add([]byte("{ multiply speed 0.5\n{ {mysec} multiply speed 0.5\nignore-key ignore\n"))
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 64*1024 {
			return
		}
		doc := ParseDocument(raw)

		// On pure LF or pure CRLF inputs (no mixed CR/LF), RenderBytes must be lossless byte-for-byte.
		data := bytes.TrimPrefix(raw, []byte(utf8BOM))
		hasCRLF := bytes.Contains(data, []byte("\r\n"))
		hasBareLF := bytes.Contains(bytes.ReplaceAll(data, []byte("\r\n"), nil), []byte("\n"))
		if !hasCRLF || !hasBareLF {
			if got := doc.RenderBytes(); !bytes.Equal(got, raw) {
				t.Fatalf("ParseDocument -> RenderBytes not lossless:\ngot:  %q\nwant: %q", string(got), string(raw))
			}
		}

		// Re-parsing rendered output must always stabilize identically.
		rendered1 := doc.RenderBytes()
		doc2 := ParseDocument(rendered1)
		if !bytes.Equal(rendered1, doc2.RenderBytes()) {
			t.Fatalf("ParseDocument failed to stabilize on second round-trip")
		}

		// Every parsed line must have consistent 1-based LineNo, valid Risk level, and idempotent NormKey.
		for i, l := range doc.Lines {
			if l.LineNo != i+1 {
				t.Fatalf("line %d has mismatched LineNo %d", i, l.LineNo)
			}
			if l.Risk.Level != RiskSafe && l.Risk.Level != RiskHigh {
				t.Fatalf("line %d has invalid Risk.Level %q", l.LineNo, l.Risk.Level)
			}
			if l.NormKey != NormalizeKeyToken(l.NormKey) {
				t.Fatalf("NormKey not idempotent for key %q: %q", l.Key, l.NormKey)
			}
			if l.InsideAnchor {
				if _, err := ApplyEdits(doc, []BindingEdit{{Op: "delete", LineNo: l.LineNo}}); err == nil {
					t.Fatalf("ApplyEdits allowed deleting protected anchor line %d", l.LineNo)
				}
			}
		}
	})
}

func FuzzClassifyInputCommandRisk(f *testing.F) {
	seeds := []string{
		"",
		"cycle pause",
		"no-osd seek 5",
		"run /bin/sh -c id",
		"no-osd async repeatable run calc.exe",
		"subprocess -- echo hi",
		"load-script evil.lua",
		"set ytdl-raw-options exec=id",
		"change-list glsl-shaders append a.glsl",
		"cycle-values !reverse script-opts a=1 b=2",
		"vf append vapoursynth=evil.vpy",
		`show-text "hello; world"; run /bin/sh`,
		`show-text "unclosed; run /bin/sh`,
		`show-text don't; run /bin/sh; show-text won't`,
		`set options/input-ipc-server /tmp/sock`,
		`show-text "safe # text"`,
		`{default} run "cmd"`,
		`"no-osd" "async" "run" "cmd"`,
		`"\x72un" "cmd"`,
		`"\u0072un" "cmd"`,
		`set "\x73cript" "/tmp/evil.lua"`,
		"`|no-osd|` `|run|` \"cmd\"",
		"``run`` \"cmd\"",
		"`>run>` \"cmd\"",
		`vf append "\x76apoursynth=evil.vpy"`,
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, cmd string) {
		if len(cmd) > 16*1024 {
			return
		}
		res := ClassifyCommandRisk(cmd)
		if res.Level != RiskSafe && res.Level != RiskHigh {
			t.Fatalf("ClassifyCommandRisk(%q) returned invalid level %q", cmd, res.Level)
		}
		if res.Level == RiskHigh && (len(res.Verbs) == 0 || len(res.Reasons) == 0) {
			t.Fatalf("high-risk classification missing verbs/reasons for %q: %+v", cmd, res)
		}
		if res.Level == RiskSafe && (len(res.Verbs) != 0 || len(res.Reasons) != 0) {
			t.Fatalf("safe classification must not carry verbs/reasons for %q: %+v", cmd, res)
		}

		// Appending a chained dangerous command MUST always classify as high risk regardless of prefix/quotes.
		if !strings.ContainsAny(cmd, "\r\n") {
			chained := cmd + "; run /bin/sh"
			if r := ClassifyCommandRisk(chained); r.Level != RiskHigh {
				t.Fatalf("chained '; run /bin/sh' evaded risk classifier! cmd=%q res=%+v", chained, r)
			}
		}
	})
}
