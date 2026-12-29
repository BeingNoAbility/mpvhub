package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

func TestAdminDoctorRedactQueryParam(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := filepath.Join(tmp, "Users", "alice_test_user")
	cfgDir := filepath.Join(fakeHome, ".config", "mpv")
	rtDir := filepath.Join(tmp, "rt")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		t.Fatal(err)
	}

	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))
	if runtime.GOOS == "windows" {
		t.Setenv("USERPROFILE", fakeHome)
	} else {
		t.Setenv("HOME", fakeHome)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest failed: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, _ := exchangeTestSession(t, base, tok)

	fetchDoctor := func(query string) mpvconf.DoctorReport {
		t.Helper()
		resp, err := client.Get(base + "/api/admin/doctor" + query)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/admin/doctor%s failed: status=%v err=%v", query, resp, err)
		}
		defer resp.Body.Close()
		var rep mpvconf.DoctorReport
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatalf("decode doctor report: %v", err)
		}
		return rep
	}

	// Default unredacted doctor response keeps the full local ConfigDir.
	unredacted := fetchDoctor("")
	if !strings.Contains(unredacted.ConfigDir, "alice_test_user") {
		t.Fatalf("expected unredacted ConfigDir to contain username, got %q", unredacted.ConfigDir)
	}

	// ?redact=0 remains unredacted.
	explicitOff := fetchDoctor("?redact=0")
	if !strings.Contains(explicitOff.ConfigDir, "alice_test_user") {
		t.Fatalf("expected ?redact=0 ConfigDir to stay unredacted, got %q", explicitOff.ConfigDir)
	}

	// ?redact=1 and ?redact=true redact home dir & username using authoritative mpvconf.RedactDoctorReport.
	for _, q := range []string{"?redact=1", "?redact=true", "?redact=TRUE"} {
		redacted := fetchDoctor(q)
		if strings.Contains(redacted.ConfigDir, "alice_test_user") || !strings.HasPrefix(redacted.ConfigDir, "~") {
			t.Fatalf("GET /api/admin/doctor%s did not redact ConfigDir: %q", q, redacted.ConfigDir)
		}
		raw, _ := json.Marshal(redacted)
		if strings.Contains(string(raw), "alice_test_user") {
			t.Fatalf("GET /api/admin/doctor%s leaked username in JSON payload: %s", q, string(raw))
		}
	}
}

func TestAdminSettingsExposesIdleExitCliDisabled(t *testing.T) {
	for _, noIdle := range []bool{true, false} {
		name := "noIdleExit=false"
		if noIdle {
			name = "noIdleExit=true"
		}
		t.Run(name, func(t *testing.T) {
			tmp := t.TempDir()
			rtDir := filepath.Join(tmp, "rt")
			cfgDir := filepath.Join(tmp, "mpv")
			_ = os.MkdirAll(rtDir, 0o700)
			_ = os.MkdirAll(cfgDir, 0o755)
			t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "settings.json"))
			t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			srv, tok, err := StartForTest(ctx, Options{
				RuntimeDir:   rtDir,
				MpvConfigDir: cfgDir,
				NoBrowser:    true,
				NoIdleExit:   noIdle,
			})
			if err != nil {
				t.Fatalf("StartForTest failed: %v", err)
			}
			defer srv.Close()

			base := "http://" + srv.AdminAddr()
			client, csrf := exchangeTestSession(t, base, tok)

			// 1. GET /api/admin/settings must include exact key "idleExitCliDisabled"
			resp, err := client.Get(base + "/api/admin/settings")
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("GET /api/admin/settings failed: status=%v err=%v", resp, err)
			}
			var getPayload map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&getPayload); err != nil {
				resp.Body.Close()
				t.Fatalf("decode GET settings: %v", err)
			}
			resp.Body.Close()
			gotVal, ok := getPayload["idleExitCliDisabled"].(bool)
			if !ok || gotVal != noIdle {
				t.Fatalf("GET idleExitCliDisabled = (%v, ok=%v), want %v", getPayload["idleExitCliDisabled"], ok, noIdle)
			}

			// 2. POST /api/admin/settings must also include exact key "idleExitCliDisabled"
			body, _ := json.Marshal(map[string]any{
				"proxyMode":      "direct",
				"autoExitOnIdle": true,
				"idleExitSec":    60,
			})
			req, _ := http.NewRequest(http.MethodPost, base+"/api/admin/settings", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-CSRF-Token", csrf)
			postResp, err := client.Do(req)
			if err != nil || postResp.StatusCode != http.StatusOK {
				t.Fatalf("POST /api/admin/settings failed: status=%v err=%v", postResp, err)
			}
			var postPayload map[string]any
			if err := json.NewDecoder(postResp.Body).Decode(&postPayload); err != nil {
				postResp.Body.Close()
				t.Fatalf("decode POST settings: %v", err)
			}
			postResp.Body.Close()
			postVal, ok := postPayload["idleExitCliDisabled"].(bool)
			if !ok || postVal != noIdle {
				t.Fatalf("POST idleExitCliDisabled = (%v, ok=%v), want %v", postPayload["idleExitCliDisabled"], ok, noIdle)
			}
		})
	}
}
