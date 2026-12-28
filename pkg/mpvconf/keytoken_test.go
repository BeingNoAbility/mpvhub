package mpvconf

import "testing"

func TestNormalizeKeyTokenShiftAndEdgeCases(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"+", "+"},
		{"Ctrl++", "ctrl++"},
		{"Alt+Ctrl++", "alt+ctrl++"},
		{"d", "d"},
		{"D", "shift+d"},
		{"Shift+d", "shift+d"},
		{"Shift+D", "shift+d"},
		{"j", "j"},
		{"J", "shift+j"},
		{"Alt+j", "alt+j"},
		{"Alt+J", "alt+shift+j"},
		{"Alt+Shift+j", "alt+shift+j"},
		{"Shift+Alt+J", "alt+shift+j"},
		{"Ctrl+Shift+s", "ctrl+shift+s"},
		{"Ctrl+S", "ctrl+shift+s"},
		{"SPACE", "space"},
		{"RIGHT", "right"},
		{"Alt+RIGHT", "alt+right"},
		{"Alt+Shift+RIGHT", "alt+shift+right"},
		{"F1", "f1"},
		{"MBTN_RIGHT", "mbtn_right"},
		{"Shift+SPACE", "shift+space"},
	}
	for _, tc := range cases {
		if got := NormalizeKeyToken(tc.in); got != tc.want {
			t.Errorf("NormalizeKeyToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if NormalizeKeyToken("j") == NormalizeKeyToken("J") {
		t.Fatal("j and J must not collide")
	}
	if NormalizeKeyToken("Alt+j") == NormalizeKeyToken("Alt+J") {
		t.Fatal("Alt+j and Alt+J must not collide")
	}
	if NormalizeKeyToken("D") != NormalizeKeyToken("Shift+d") {
		t.Fatal("D and Shift+d must normalize identically")
	}
}
