package mpvipc

import "testing"

func TestNormalizeWindowsPipeName(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"mpvsocket", `\\.\pipe\mpvsocket`},
		{"/tmp/mpvsocket", `\\.\pipe\tmp\mpvsocket`},
		{`\mpv-123`, `\\.\pipe\mpv-123`},
		{`\\.\pipe\mpvhub-42`, `\\.\pipe\mpvhub-42`},
		{`\\?\pipe\mpvhub-42`, `\\?\pipe\mpvhub-42`},
		{"unix:///tmp/a.sock", "unix:///tmp/a.sock"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := NormalizeWindowsPipeName(tc.in); got != tc.want {
			t.Errorf("NormalizeWindowsPipeName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
