package browser_test

import (
	"testing"

	"github.com/BeingNoAbility/uvu-mpv-plugin/daemon/pkg/browser"
)

func TestValidateURL(t *testing.T) {
	good := []string{
		"http://127.0.0.1:41234/#token=deadbeef",
		"https://bgm.tv/ep/12345",
	}
	for _, u := range good {
		if _, err := browser.ValidateURL(u); err != nil {
			t.Fatalf("expected valid URL %q, got error: %v", u, err)
		}
	}
	bad := []string{
		"",
		"http://localhost:41234/#token=abc",
		"http://192.168.1.10:8080/",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"https://bgm.tv/a b",
		"https://bgm.tv/\"quote\"",
		"https://bgm.tv/\nnewline",
	}
	for _, u := range bad {
		if _, err := browser.ValidateURL(u); err == nil {
			t.Fatalf("expected rejected URL %q", u)
		}
	}
}
