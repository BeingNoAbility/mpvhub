package inputconf_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
)

func TestNormalizeKeyTokenChordsAliasesAndModifiers(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"+", "+"},
		{"-", "-"},
		{"Ctrl++", "ctrl++"},
		{"Ctrl+-", "ctrl+-"},
		{"Alt+Shift+-", "alt+shift+-"},
		{"g-T", "g-shift+t"},
		{"g-Shift+t", "g-shift+t"},
		{"g-Shift+T", "g-shift+t"},
		{"Ctrl+g-Shift+Alt+T", "ctrl+g-alt+shift+t"},
		{"g--", "g--"},
		{"Ctrl+--a", "ctrl+--a"},
		{"+-a", "+-a"},
		{"Ctrl++-Shift+a", "ctrl++-shift+a"},
		{"Shift+Ctrl++-G", "ctrl+shift++-shift+g"},
		{"#", "sharp"},
		{"SHARP", "sharp"},
		{"Ctrl+#", "ctrl+sharp"},
		{"g-#", "g-sharp"},
		{"MOUSE_BTN0", "mbtn_left"},
		{"MOUSE_BTN1", "mbtn_mid"},
		{"MOUSE_BTN2", "mbtn_right"},
		{"MOUSE_BTN0_DBL", "mbtn_left_dbl"},
		{"MOUSE_BTN1_DBL", "mbtn_mid_dbl"},
		{"MOUSE_BTN2_DBL", "mbtn_right_dbl"},
		{"MOUSE_BTN3", "wheel_up"},
		{"MOUSE_BTN4", "wheel_down"},
		{"MOUSE_BTN5", "wheel_left"},
		{"MOUSE_BTN6", "wheel_right"},
		{"AXIS_UP", "wheel_up"},
		{"AXIS_DOWN", "wheel_down"},
		{"AXIS_LEFT", "wheel_left"},
		{"AXIS_RIGHT", "wheel_right"},
		{"Ctrl+MOUSE_BTN0_DBL", "ctrl+mbtn_left_dbl"},
		{"Shift+Alt+J", "alt+shift+j"},
		{"D", "shift+d"},
		{"SPACE", "space"},
		{"Ctrl+", "ctrl+"},
	}
	for _, tc := range cases {
		if got := inputconf.NormalizeKeyToken(tc.in); got != tc.want {
			t.Errorf("NormalizeKeyToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
		// Must always be idempotent.
		got := inputconf.NormalizeKeyToken(tc.in)
		if got2 := inputconf.NormalizeKeyToken(got); got2 != got {
			t.Errorf("NormalizeKeyToken not idempotent for %q: %q -> %q", tc.in, got, got2)
		}
	}
	if inputconf.NormalizeKeyToken("g-T") != inputconf.NormalizeKeyToken("g-Shift+t") {
		t.Fatal("g-T and g-Shift+t must normalize identically")
	}
	if inputconf.NormalizeKeyToken("MOUSE_BTN0_DBL") != inputconf.NormalizeKeyToken("MBTN_LEFT_DBL") {
		t.Fatal("MOUSE_BTN0_DBL and MBTN_LEFT_DBL must normalize identically")
	}
	if inputconf.NormalizeKeyToken("AXIS_UP") != inputconf.NormalizeKeyToken("WHEEL_UP") {
		t.Fatal("AXIS_UP and WHEEL_UP must normalize identically")
	}
}

func TestCanonicalizeValidateAndCheckKeyWarnings(t *testing.T) {
	canonCases := map[string]string{
		"":       "",
		"#":      "SHARP",
		"Ctrl+#": "Ctrl+SHARP",
		"g-#":    "g-SHARP",
		"SPACE":  "SPACE",
	}
	for in, want := range canonCases {
		if got := inputconf.CanonicalizeKeyForFile(in); got != want {
			t.Errorf("CanonicalizeKeyForFile(%q) = %q, want %q", in, got, want)
		}
	}

	validUserKeys := []string{"SPACE", "Ctrl+Shift+s", "g-Shift+t", "SHARP", ";", "Ctrl+;", "g-;", "{", "}", "+", "Ctrl++", "Ctrl+-", "-"}
	for _, k := range validUserKeys {
		if err := inputconf.ValidateKeyToken(k, true); err != nil {
			t.Errorf("ValidateKeyToken(%q, true) unexpectedly failed: %v", k, err)
		}
	}

	invalidKeys := []struct {
		key       string
		allowSemi bool
	}{
		{"", true},
		{"SPACE ", true},
		{"Ctrl + a", true},
		{"a\nb", true},
		{"a\x7fb", true},
		{"#", true},
		{"Ctrl+#", true},
		{";", false},
		{"Ctrl+;", false},
		{"a;run", true},
		{"Ctrl+a;b", true},
		{"Ctrl+", true},
		{"{mysec}", true},
		{strings.Repeat("a", 65), true},
	}
	for _, tc := range invalidKeys {
		err := inputconf.ValidateKeyToken(tc.key, tc.allowSemi)
		if !errors.Is(err, inputconf.ErrInvalidKey) {
			t.Errorf("ValidateKeyToken(%q, %v) = %v, want ErrInvalidKey", tc.key, tc.allowSemi, err)
		}
	}

	if w := inputconf.CheckKeyWarnings("Shift+SPACE"); len(w) != 1 || !strings.Contains(w[0], "Shift+SPACE") {
		t.Fatalf("expected Shift+SPACE warning, got %v", w)
	}
	if w := inputconf.CheckKeyWarnings("Ctrl+Shift+SPACE"); len(w) != 1 {
		t.Fatalf("expected Ctrl+Shift+SPACE warning, got %v", w)
	}
	if w := inputconf.CheckKeyWarnings("Shift+1"); len(w) != 1 || !strings.Contains(w[0], "Shift+1") {
		t.Fatalf("expected Shift+1 warning, got %v", w)
	}
	if w := inputconf.CheckKeyWarnings("g-Shift+5-Shift+5"); len(w) != 1 {
		t.Fatalf("expected deduplicated chord warning for Shift+5, got %v", w)
	}
	if w := inputconf.CheckKeyWarnings("Shift+a"); len(w) != 0 {
		t.Fatalf("Shift+a should not warn, got %v", w)
	}
	if w := inputconf.CheckKeyWarnings(""); len(w) != 0 {
		t.Fatalf("empty key should not warn, got %v", w)
	}
}

func TestParseDocumentLosslessRoundTripAnchorsSectionsAndComments(t *testing.T) {
	raw := "\xEF\xBB\xBF" + strings.Join([]string{
		"# Header comment",
		"",
		`SPACE cycle pause #! Play/Pause`,
		`MBTN_RIGHT script-binding uosc/menu #menu: Open Menu`,
		`a show-text "hello # not comment" # real comment`,
		`b show-text "escaped \" # still quoted" # trailing`,
		`c show-text 'single # quoted' # after single`,
		"d show-text `|custom # quoted|` # after custom",
		`UP {discnav} discnav up # disc menu`,
		`{ multiply speed 0.5`,
		`{ {custom} multiply speed 0.5`,
		`; show-text semi`,
		`Ctrl+; show-text ctrl-semi`,
		`m ignore # muted`,
		`Shift+SPACE no-osd ignore`,
		`# Example quote: ` + inputconf.ManagedAnchorBegin,
		inputconf.ManagedAnchorBegin,
		`# orphaned begin does not swallow next line`,
		`k show-text outside-orphan`,
		inputconf.ManagedAnchorBegin,
		`# --- Plugin: demo/uosc ---`,
		`TAB script-binding uosc/toggle-ui`,
		inputconf.ManagedAnchorEnd,
		`g-T seek 10`,
		"",
	}, "\r\n")

	doc := inputconf.ParseDocument([]byte(raw))
	if !doc.HasBOM || !doc.UseCRLF || !doc.HasTrailingLF {
		t.Fatalf("expected BOM+CRLF+TrailingLF, got bom=%v crlf=%v lf=%v", doc.HasBOM, doc.UseCRLF, doc.HasTrailingLF)
	}
	if !bytes.Equal(doc.RenderBytes(), []byte(raw)) {
		t.Fatalf("lossless byte-for-byte round-trip failed!\ngot:\n%q\nwant:\n%q", string(doc.RenderBytes()), raw)
	}
	if !doc.HasManagedAnchor || doc.AnchorBeginLine != 20 || doc.AnchorEndLine != 23 {
		t.Fatalf("unexpected anchor range: has=%v begin=%d end=%d", doc.HasManagedAnchor, doc.AnchorBeginLine, doc.AnchorEndLine)
	}

	user := doc.UserBindings()
	managed := doc.ManagedBindings()
	if len(managed) != 1 || managed[0].Key != "TAB" || !managed[0].InsideAnchor {
		t.Fatalf("unexpected managed bindings: %+v", managed)
	}

	byKey := map[string]inputconf.Line{}
	for _, l := range user {
		keyID := l.Section + "|" + l.Key
		byKey[keyID] = l
	}
	if l := byKey["|SPACE"]; l.Command != "cycle pause" || l.Comment != "! Play/Pause" {
		t.Fatalf("uosc #! comment parse mismatch: %+v", l)
	}
	if l := byKey["|MBTN_RIGHT"]; l.Command != "script-binding uosc/menu" || l.Comment != "menu: Open Menu" {
		t.Fatalf("uosc #menu: comment parse mismatch: %+v", l)
	}
	if l := byKey["|a"]; l.Command != `show-text "hello # not comment"` || l.Comment != "real comment" {
		t.Fatalf("quoted # parse mismatch: %+v", l)
	}
	if l := byKey["|b"]; l.Command != `show-text "escaped \" # still quoted"` || l.Comment != "trailing" {
		t.Fatalf("escaped quote # parse mismatch: %+v", l)
	}
	if l := byKey["|c"]; l.Command != `show-text 'single # quoted'` || l.Comment != "after single" {
		t.Fatalf("single-quoted # parse mismatch: %+v", l)
	}
	if l := byKey["|d"]; l.Command != "show-text `|custom # quoted|`" || l.Comment != "after custom" {
		t.Fatalf("custom-quoted # parse mismatch: %+v", l)
	}
	if l := byKey["discnav|UP"]; l.Section != "discnav" || l.Command != "discnav up" || l.Comment != "disc menu" {
		t.Fatalf("{section} parse mismatch: %+v", l)
	}
	if l := byKey["|{"]; l.Section != "" || l.Command != "multiply speed 0.5" {
		t.Fatalf("literal '{' key parse mismatch: %+v", l)
	}
	if l := byKey["custom|{"]; l.Section != "custom" || l.Command != "multiply speed 0.5" {
		t.Fatalf("literal '{' key with {custom} section parse mismatch: %+v", l)
	}
	if l := byKey["|;"]; l.Command != "show-text semi" {
		t.Fatalf("semicolon key parse mismatch: %+v", l)
	}
	if l := byKey["|Ctrl+;"]; l.Command != "show-text ctrl-semi" {
		t.Fatalf("Ctrl+; key parse mismatch: %+v", l)
	}
	if l := byKey["|m"]; !l.IsIgnore || l.Command != "ignore" {
		t.Fatalf("ignore binding parse mismatch: %+v", l)
	}
	if l := byKey["|Shift+SPACE"]; !l.IsIgnore || len(l.KeyWarnings) != 1 {
		t.Fatalf("Shift+SPACE ignore + warning mismatch: %+v", l)
	}
	if l := byKey["|k"]; l.InsideAnchor || l.Command != "show-text outside-orphan" {
		t.Fatalf("orphaned begin should not mask user line k: %+v", l)
	}
	if l := byKey["|g-T"]; l.NormKey != "g-shift+t" || l.InsideAnchor {
		t.Fatalf("post-anchor chord binding mismatch: %+v", l)
	}
}

func TestParseDocumentEmptyAndNoTrailingLF(t *testing.T) {
	empty := inputconf.ParseDocument(nil)
	if len(empty.Lines) != 0 || empty.RenderLF() != "" || len(empty.RenderBytes()) != 0 {
		t.Fatalf("empty document round-trip failed: %+v", empty)
	}
	noLF := []byte("SPACE cycle pause")
	doc := inputconf.ParseDocument(noLF)
	if doc.HasTrailingLF || !bytes.Equal(doc.RenderBytes(), noLF) {
		t.Fatalf("no-trailing-LF round-trip failed: %q", string(doc.RenderBytes()))
	}
	singleLF := []byte("\n")
	docLF := inputconf.ParseDocument(singleLF)
	if !bytes.Equal(docLF.RenderBytes(), singleLF) {
		t.Fatalf("single-LF round-trip failed: %q", string(docLF.RenderBytes()))
	}
}

func TestClassifyCommandRiskTaxonomyAndBypassResistance(t *testing.T) {
	safeCmds := []string{
		"",
		"cycle pause",
		"no-osd seek 5",
		"repeatable add volume 2",
		"show-text \"hello; world\"",
		"set speed 1.5",
		"cycle-values osd-level 3 1",
		"set video-zoom 0; no-osd set panscan 0",
		"script-binding uosc/menu",
		"script-message mpvhub-open",
		"vf toggle hflip",
		"set audio-file-auto fuzzy",
		"ignore",
	}
	for _, cmd := range safeCmds {
		r := inputconf.ClassifyCommandRisk(cmd)
		if r.Level != inputconf.RiskSafe || len(r.Verbs) != 0 {
			t.Errorf("expected SAFE for %q, got %+v", cmd, r)
		}
	}

	highRiskCmds := []string{
		"run /bin/sh -c id",
		"no-osd async repeatable run calc.exe",
		`"run" /bin/sh`,
		"subprocess -- /bin/echo hi",
		"load-script evil.lua",
		"load-config-file /tmp/evil.conf",
		"load-input-conf /tmp/evil.input.conf",
		"keybind a cycle pause",
		"define-section evil \"a run sh\"",
		"dump-cache 0 10 /tmp/out.mkv",
		"ab-loop-dump-cache /tmp/out.mkv",
		"screenshot-to-file /tmp/shot.png",
		"vf append vapoursynth=evil.vpy",
		"vf-set lavfi=[null],vapoursynth=evil.vpy",
		"set vf vapoursynth=evil.vpy",
		"change-list vf append vapoursynth=evil.vpy",
		"set ytdl-raw-options exec=calc",
		"set options/script evil.lua",
		"set file-local-options/input-ipc-server /tmp/sock",
		"change-list glsl-shaders append /tmp/x.glsl",
		"cycle-values !reverse script-opts a=1 b=2",
		"set profile-cond \"true\"",
		"add config-dir 1",
		"multiply o 1",
		`show-text "hi"; run /bin/sh`,
		`show-text "unclosed; run /bin/sh`,
		`show-text don't; run /bin/sh; show-text won't`,
		`show-text "a"; set scripts-append evil.lua`,
		`set log-file /tmp/pwn.log`,
		`set tls-verify no`,
		// Real-mpv v0.42 bypass regressions (section smuggling, quoted prefixes, C/Unicode escapes, custom quotes, adjacent quotes):
		`{default} run "cmd"`,
		`{mysec} "no-osd" "\x72un" "cmd"`,
		`"no-osd" "async" "run" "cmd"`,
		`"no-osd""run""cmd"`,
		`'no-osd''run''cmd'`,
		`"\x72un" "cmd"`,
		`"\u0072un" "cmd"`,
		`"\U00000072un" "cmd"`,
		`set "\x73cript" "/tmp/evil.lua"`,
		`set "\u0079tdl-raw-options" "exec=calc"`,
		`vf append "\x76apoursynth=evil.vpy"`,
		`set "vf" "\u0076apoursynth=evil.vpy"`,
		"`|run|` \"cmd\"",
		"`|no-osd|` `|run|` \"cmd\"",
		"`|no-osd|``|run|`\"cmd\"",
		"``run`` \"cmd\"",
		"`>run>` \"cmd\"",
		"show-text `|a; safe|`; `|run|` \"cmd\"",
		"set `|script|` \"/tmp/evil.lua\"",
		"vf append `|vapoursynth=evil.vpy|`",
	}
	for _, cmd := range highRiskCmds {
		r := inputconf.ClassifyCommandRisk(cmd)
		if r.Level != inputconf.RiskHigh || len(r.Verbs) == 0 || len(r.Reasons) == 0 {
			t.Errorf("expected HIGH RISK for %q, got %+v", cmd, r)
		}
	}
}

func TestApplyEditsAnchorProtectionAppendEOFHighRiskAndRestart(t *testing.T) {
	orig := strings.Join([]string{
		"SPACE cycle pause #! Play/Pause",
		"r run /bin/echo pre-existing",
		inputconf.ManagedAnchorBegin,
		"# --- Plugin: demo/uosc ---",
		"TAB script-binding uosc/toggle-ui",
		inputconf.ManagedAnchorEnd,
		"",
	}, "\n")
	doc := inputconf.ParseDocument([]byte(orig))

	// 1. Anchor protection: editing anchor begin, inside line, or anchor end MUST return ErrManagedAnchorProtected.
	for _, lineNo := range []int{3, 5, 6} {
		if _, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
			{Op: "upsert", LineNo: lineNo, Key: "x", Command: "cycle mute"},
		}); !errors.Is(err, inputconf.ErrManagedAnchorProtected) {
			t.Fatalf("expected ErrManagedAnchorProtected for upsert line %d, got %v", lineNo, err)
		}
		if _, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
			{Op: "delete", LineNo: lineNo},
		}); !errors.Is(err, inputconf.ErrManagedAnchorProtected) {
			t.Fatalf("expected ErrManagedAnchorProtected for delete line %d, got %v", lineNo, err)
		}
	}

	// 2. Append new safe user binding (LineNo: 0) goes AFTER managed anchor end (mpv last-line-wins!),
	//    auto-maps "#" -> "SHARP", preserves pre-existing untouched high-risk line without flagging HighRiskChanges!
	res, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
		{Op: "upsert", LineNo: 0, Key: "#", Command: "cycle audio", Comment: "Switch audio"},
		{Op: "upsert", LineNo: 1, Key: "SPACE", Command: "cycle pause", Comment: "! Toggle Pause"},
	})
	if err != nil {
		t.Fatalf("ApplyEdits safe edits failed: %v", err)
	}
	if len(res.HighRiskChanges) != 0 {
		t.Fatalf("untouched pre-existing high-risk line must NOT trigger HighRiskChanges: %+v", res.HighRiskChanges)
	}
	if res.RequiresRestart {
		t.Fatalf("safe default-section edits should not require restart: %+v", res.RestartReasons)
	}
	if len(res.SafeLiveBinds) != 2 || res.SafeLiveBinds[0].Key != "SHARP" {
		t.Fatalf("unexpected SafeLiveBinds: %+v", res.SafeLiveBinds)
	}
	idxAnchorEnd := strings.Index(res.RenderedLF, inputconf.ManagedAnchorEnd)
	idxSharp := strings.Index(res.RenderedLF, "SHARP cycle audio # Switch audio")
	if idxAnchorEnd < 0 || idxSharp <= idxAnchorEnd {
		t.Fatalf("appended binding MUST appear AFTER managed anchor end:\n%s", res.RenderedLF)
	}
	if !strings.Contains(res.RenderedLF, "SPACE cycle pause #! Toggle Pause\n") {
		t.Fatalf("uosc #! comment formatting broken:\n%s", res.RenderedLF)
	}
	if !strings.Contains(res.RenderedLF, "r run /bin/echo pre-existing\n") {
		t.Fatalf("untouched pre-existing line lost:\n%s", res.RenderedLF)
	}

	// 3. New high-risk binding + delete + section edit + key rename + Shift+SPACE warning.
	res2, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
		{Op: "delete", LineNo: 1},
		{Op: "upsert", LineNo: 0, Key: "Shift+SPACE", Command: "run /bin/sh -c id"},
		{Op: "upsert", LineNo: 0, Section: "discnav", Key: "UP", Command: "discnav up"},
	})
	if err != nil {
		t.Fatalf("ApplyEdits complex batch failed: %v", err)
	}
	if !res2.RequiresRestart {
		t.Fatal("expected RequiresRestart=true")
	}
	if len(res2.HighRiskChanges) != 1 || res2.HighRiskChanges[0].Key != "Shift+SPACE" || res2.HighRiskChanges[0].LineNo == 0 {
		t.Fatalf("unexpected HighRiskChanges: %+v", res2.HighRiskChanges)
	}
	if len(res2.KeyWarnings) != 1 || res2.KeyWarnings[0].Key != "Shift+SPACE" {
		t.Fatalf("unexpected KeyWarnings: %+v", res2.KeyWarnings)
	}
	if len(res2.SafeLiveBinds) != 0 {
		t.Fatalf("high-risk and section edits must NEVER be in SafeLiveBinds: %+v", res2.SafeLiveBinds)
	}
	if !strings.Contains(res2.RenderedLF, "UP {discnav} discnav up\n") {
		t.Fatalf("expected real mpv KEY {section} CMD formatting:\n%s", res2.RenderedLF)
	}

	// 4. Modifying an existing user line to rename key triggers key_rebound restart reason.
	resRename, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
		{Op: "upsert", LineNo: 1, Key: "p", Command: "cycle pause"},
	})
	if err != nil {
		t.Fatalf("ApplyEdits rename failed: %v", err)
	}
	if !resRename.RequiresRestart || !strings.Contains(strings.Join(resRename.RestartReasons, ","), "key_rebound") {
		t.Fatalf("expected key_rebound restart reason, got %+v", resRename.RestartReasons)
	}

	// 5. No-op empty edits returns exact round-trip.
	resNoop, err := inputconf.ApplyEdits(doc, nil)
	if err != nil || !bytes.Equal(resNoop.Rendered, []byte(orig)) {
		t.Fatalf("empty edits round-trip mismatch: err=%v", err)
	}
}

func TestApplyEditsValidationErrors(t *testing.T) {
	doc := inputconf.ParseDocument([]byte("# comment\nSPACE cycle pause\n"))
	badEdits := []struct {
		name string
		edit []inputconf.BindingEdit
		want error
	}{
		{"bad_op", []inputconf.BindingEdit{{Op: "move", LineNo: 2}}, inputconf.ErrInvalidEdit},
		{"delete_zero", []inputconf.BindingEdit{{Op: "delete", LineNo: 0}}, inputconf.ErrInvalidEdit},
		{"negative_line", []inputconf.BindingEdit{{Op: "upsert", LineNo: -1, Key: "a", Command: "cycle mute"}}, inputconf.ErrInvalidEdit},
		{"missing_line", []inputconf.BindingEdit{{Op: "delete", LineNo: 99}}, inputconf.ErrLineNotFound},
		{"comment_line", []inputconf.BindingEdit{{Op: "delete", LineNo: 1}}, inputconf.ErrInvalidEdit},
		{"duplicate_target", []inputconf.BindingEdit{
			{Op: "upsert", LineNo: 2, Key: "SPACE", Command: "cycle pause"},
			{Op: "delete", LineNo: 2},
		}, inputconf.ErrInvalidEdit},
		{"control_char_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "a", Command: "cycle mute\nrun sh"}}, inputconf.ErrInvalidEdit},
		{"empty_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "a", Command: "   "}}, inputconf.ErrInvalidEdit},
		{"bad_section", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Section: "bad sec!", Key: "a", Command: "cycle mute"}}, inputconf.ErrInvalidSection},
		{"bad_key", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "a;run", Command: "cycle mute"}}, inputconf.ErrInvalidKey},
		{"section_smuggled_in_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F1", Command: `{default} run "cmd"`}}, inputconf.ErrInvalidEdit},
		{"custom_section_smuggled_in_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F1", Command: `{mysec} cycle pause`}}, inputconf.ErrInvalidEdit},
		{"unquoted_hash_in_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F1", Command: `cycle pause # smuggled`}}, inputconf.ErrInvalidEdit},
		{"bare_hash_in_cmd", []inputconf.BindingEdit{{Op: "upsert", LineNo: 0, Key: "F1", Command: `cycle pause #`}}, inputconf.ErrInvalidEdit},
	}
	for _, tc := range badEdits {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := inputconf.ApplyEdits(doc, tc.edit); !errors.Is(err, tc.want) {
				t.Fatalf("ApplyEdits(%s) = %v, want %v", tc.name, err, tc.want)
			}
		})
	}

	// Quoted '#' (double/custom quotes) inside edit.Command MUST remain allowed!
	for _, safeCmd := range []string{`show-text "color #FF0000"`, "show-text `|color #FF0000|`"} {
		res, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
			{Op: "upsert", LineNo: 0, Key: "F2", Command: safeCmd, Comment: "color note"},
		})
		if err != nil || len(res.HighRiskChanges) != 0 || len(res.SafeLiveBinds) != 1 {
			t.Fatalf("expected quoted # command %q to succeed safely: err=%v res=%+v", safeCmd, err, res)
		}
	}

	// Escaped/custom-quoted high-risk commands submitted via ApplyEdits MUST land in HighRiskChanges and NEVER SafeLiveBinds!
	for _, sneaky := range []string{`"no-osd" "async" "run" "cmd"`, `"\x72un" "cmd"`, "`|run|` \"cmd\"", `set "\x73cript" "/tmp/evil.lua"`} {
		res, err := inputconf.ApplyEdits(doc, []inputconf.BindingEdit{
			{Op: "upsert", LineNo: 0, Key: "F3", Command: sneaky},
		})
		if err != nil {
			t.Fatalf("ApplyEdits(%q) unexpected error: %v", sneaky, err)
		}
		if len(res.HighRiskChanges) != 1 || len(res.SafeLiveBinds) != 0 || !res.RequiresRestart {
			t.Fatalf("sneaky command %q must trigger HighRiskChanges and NEVER SafeLiveBinds: %+v", sneaky, res)
		}
	}
}

func TestCatalogDefaultsAndConflictPrecedence(t *testing.T) {
	cat := inputconf.ActionCatalog()
	if len(cat) < 15 {
		t.Fatalf("expected curated everyday catalog, got %d items", len(cat))
	}
	seenID := map[string]bool{}
	for _, a := range cat {
		if a.ID == "" || a.Category == "" || a.DefaultKey == "" || a.Command == "" || a.LabelEN == "" || a.LabelZH == "" {
			t.Fatalf("incomplete catalog action: %+v", a)
		}
		if seenID[a.ID] {
			t.Fatalf("duplicate catalog action id %q", a.ID)
		}
		seenID[a.ID] = true
		if err := inputconf.ValidateKeyToken(a.DefaultKey, false); err != nil {
			t.Fatalf("catalog action %s has invalid DefaultKey %q: %v", a.ID, a.DefaultKey, err)
		}
		if r := inputconf.ClassifyCommandRisk(a.Command); r.Level != inputconf.RiskSafe {
			t.Fatalf("catalog action %s command %q classified as %+v, want safe", a.ID, a.Command, r)
		}
		for _, alt := range a.AltCommands {
			if r := inputconf.ClassifyCommandRisk(alt.Command); r.Level != inputconf.RiskSafe {
				t.Fatalf("catalog action %s alt command %q classified as %+v, want safe", a.ID, alt.Command, r)
			}
		}
	}

	defs := inputconf.DefaultBuiltInBindings()
	if defs["space"].Command != "cycle pause" || defs["sharp"].Command != "cycle audio" || defs["mbtn_left_dbl"].Command != "cycle fullscreen" {
		t.Fatalf("unexpected DefaultBuiltInBindings entries: space=%+v sharp=%+v dbl=%+v", defs["space"], defs["sharp"], defs["mbtn_left_dbl"])
	}

	// Verify 4-source precedence: priority 13 (last line wins) > priority 10 (script-opt) > priority 0 (mpv-default).
	conflicts := inputconf.ResolveConflicts([]inputconf.ConflictSource{
		{Source: "mpv-default", Owner: "mpv", Key: "SPACE", Command: "cycle pause", Priority: 0},
		{Source: "plugin-script-opt", Owner: "demo/plugin-b", Key: "space", Command: "script-opts:toggle", Priority: 10},
		{Source: "plugin-managed", Owner: "demo/uosc", Key: "SPACE", Command: "script-binding uosc/pause", Priority: 13, LineNo: 5},
		{Source: "user-input-conf", Owner: "input.conf", Key: "SPACE", Command: "cycle pause", Priority: 13, LineNo: 12},
		{Source: "user-input-conf", Owner: "input.conf", Key: "g-T", Command: "seek 5", Priority: 13, LineNo: 2},
		{Source: "plugin-managed", Owner: "demo/x", Key: "g-Shift+t", Command: "seek 10", Priority: 13, LineNo: 8},
		{Source: "user-input-conf", Owner: "input.conf", Key: "F9", Command: "show-text unique", Priority: 13, LineNo: 20},
	})
	if len(conflicts) != 2 {
		t.Fatalf("expected exactly 2 conflict groups (space and g-shift+t), got %+v", conflicts)
	}
	if conflicts[0].NormKey != "g-shift+t" || conflicts[0].Winner.LineNo != 8 || !conflicts[0].Winner.Wins {
		t.Fatalf("expected chord g-Shift+t at line 8 to win over g-T at line 2: %+v", conflicts[0])
	}
	if conflicts[1].NormKey != "space" || conflicts[1].Winner.Source != "user-input-conf" || conflicts[1].Winner.LineNo != 12 {
		t.Fatalf("expected post-anchor user SPACE at line 12 to win: %+v", conflicts[1])
	}
}

func TestCapabilityFilteredCatalogAndBuiltInBindings(t *testing.T) {
	findMbtnRight := func(cat []inputconf.CatalogAction) inputconf.CatalogAction {
		t.Helper()
		for _, a := range cat {
			if a.ID == "mbtn-right" {
				return a
			}
		}
		t.Fatal("mbtn-right action missing from catalog")
		return inputconf.CatalogAction{}
	}

	// nil opts preserves backward-compatible modern catalog & defaults (context-menu primary & first).
	mbtnNil := findMbtnRight(inputconf.ActionCatalogForOptions(nil))
	if mbtnNil.Command != "script-binding select/context-menu" {
		t.Fatalf("nil opts mbtn-right Command = %q, want script-binding select/context-menu", mbtnNil.Command)
	}
	if len(mbtnNil.AltCommands) != 3 ||
		mbtnNil.AltCommands[0].Command != "script-binding select/context-menu" ||
		mbtnNil.AltCommands[0].LabelEN != "Context Menu (Default)" ||
		mbtnNil.AltCommands[1].Command != "cycle pause" ||
		mbtnNil.AltCommands[1].LabelEN != "Play / Pause" {
		t.Fatalf("nil opts mbtn-right AltCommands mismatch: %+v", mbtnNil.AltCommands)
	}
	if got := inputconf.DefaultBuiltInBindingsForOptions(nil)["mbtn_right"].Command; got != "script-binding select/context-menu" {
		t.Fatalf("nil opts MBTN_RIGHT default = %q, want script-binding select/context-menu", got)
	}

	// mpv 0.37 option map (no load-context-menu): MBTN_RIGHT -> cycle pause, Play / Pause (Default) first, omit context-menu.
	opts037 := map[string]bool{
		"load-stats-overlay": true,
		"load-osd-console":   true,
	}
	mbtn037 := findMbtnRight(inputconf.ActionCatalogForOptions(opts037))
	if mbtn037.Command != "cycle pause" {
		t.Fatalf("0.37 mbtn-right Command = %q, want cycle pause", mbtn037.Command)
	}
	if len(mbtn037.AltCommands) != 2 ||
		mbtn037.AltCommands[0].Command != "cycle pause" ||
		mbtn037.AltCommands[0].LabelEN != "Play / Pause (Default)" ||
		mbtn037.AltCommands[0].LabelZH != "播放 / 暂停（默认）" ||
		mbtn037.AltCommands[1].Command != "ignore" {
		t.Fatalf("0.37 mbtn-right AltCommands mismatch: %+v", mbtn037.AltCommands)
	}
	defs037 := inputconf.DefaultBuiltInBindingsForOptions(opts037)
	if defs037["mbtn_right"].Command != "cycle pause" {
		t.Fatalf("0.37 MBTN_RIGHT default = %q, want cycle pause", defs037["mbtn_right"].Command)
	}
	if defs037["i"].Command != "script-binding stats/display-stats" || defs037["`"].Command != "script-binding console/enable" {
		t.Fatalf("0.37 stats/console defaults unexpectedly missing: i=%+v `=%+v", defs037["i"], defs037["`"])
	}

	// mpv 0.42 option map (with load-context-menu): MBTN_RIGHT -> script-binding select/context-menu, Context Menu (Default) first.
	opts042 := map[string]bool{
		"load-stats-overlay": true,
		"load-console":       true,
		"load-select":        true,
		"load-positioning":   true,
		"load-context-menu":  true,
	}
	mbtn042 := findMbtnRight(inputconf.ActionCatalogForOptions(opts042))
	if mbtn042.Command != "script-binding select/context-menu" {
		t.Fatalf("0.42 mbtn-right Command = %q, want script-binding select/context-menu", mbtn042.Command)
	}
	if len(mbtn042.AltCommands) != 3 ||
		mbtn042.AltCommands[0].Command != "script-binding select/context-menu" ||
		mbtn042.AltCommands[0].LabelEN != "Context Menu (Default)" ||
		mbtn042.AltCommands[0].LabelZH != "内置右键菜单（默认）" ||
		mbtn042.AltCommands[1].Command != "cycle pause" ||
		mbtn042.AltCommands[1].LabelEN != "Play / Pause" {
		t.Fatalf("0.42 mbtn-right AltCommands mismatch: %+v", mbtn042.AltCommands)
	}
	defs042 := inputconf.DefaultBuiltInBindingsForOptions(opts042)
	if defs042["mbtn_right"].Command != "script-binding select/context-menu" {
		t.Fatalf("0.42 MBTN_RIGHT default = %q, want script-binding select/context-menu", defs042["mbtn_right"].Command)
	}

	// Stripped build without stats/console omits those dead built-in script bindings.
	defsStripped := inputconf.DefaultBuiltInBindingsForOptions(map[string]bool{"vo": true})
	if _, ok := defsStripped["i"]; ok {
		t.Fatal("stripped build without load-stats-overlay should omit i stats default")
	}
	if _, ok := defsStripped["`"]; ok {
		t.Fatal("stripped build without load-console/load-osd-console should omit ` console default")
	}
}
