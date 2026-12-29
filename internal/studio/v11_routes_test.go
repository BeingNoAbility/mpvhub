package studio

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
)

func TestV11LocaleLiveScriptOptsAndKeybindingsAPI(t *testing.T) {
	mpvPath, err := exec.LookPath("mpv")
	if err != nil {
		t.Skip("mpv not installed; skipping real-mpv v1.1 live IPC test")
	}

	td := t.TempDir()
	cfgDir := filepath.Join(td, "mpv_cfg")
	rtDir := newShortRuntimeDir(t)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(td, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(td, "cache"))

	_ = os.MkdirAll(filepath.Join(cfgDir, "scripts"), 0o755)
	_ = os.MkdirAll(filepath.Join(cfgDir, "script-opts"), 0o755)

	demoLua := `
local mp = require 'mp'
local options = require 'mp.options'
local opts = { speed_mult = 2.0, tags = "a,b", api_token = "" }
local function publish()
    mp.set_property("user-data/demo-speed", tostring(opts.speed_mult))
    mp.set_property("user-data/demo-tags", tostring(opts.tags))
end
options.read_options(opts, "demo_live", function() publish() end)
publish()
mp.observe_property("user-data/mpvhub-locale", "native", function(_, v)
    mp.set_property_native("user-data/demo-seen-locale", tostring(v or ""))
end)
`
	if werr := os.WriteFile(filepath.Join(cfgDir, "scripts", "demo_live.lua"), []byte(demoLua), 0o644); werr != nil {
		t.Fatal(werr)
	}
	if werr := os.WriteFile(filepath.Join(cfgDir, "script-opts", "demo_live.conf"), []byte("speed_mult=2.0\ntags=a,b\n"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	if werr := os.WriteFile(filepath.Join(cfgDir, "input.conf"), []byte("SPACE cycle pause\n"), 0o644); werr != nil {
		t.Fatal(werr)
	}

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"mpvhub/demo-live": {
				ID:             "mpvhub/demo-live",
				Version:        "1.0.0",
				SourceID:       "local-dev",
				Status:         "enabled",
				ScriptOptsName: "demo_live",
				Files: []registry.OwnedFile{
					{Path: "scripts/demo_live.lua", Kind: "script"},
					{Path: "script-opts/demo_live.conf", Kind: "script-opts"},
				},
				InputBindings: []mpvconf.InputBinding{
					{
						Key:     "Alt+RIGHT",
						Command: "script-binding demo_live/hold",
						Comment: "Hold speed",
						Mode:    "hold",
						L10n:    map[string]mpvconf.InputBindingL10n{"zh-CN": {Comment: "长按倍速"}},
					},
				},
				OptionsSchema: []registry.OptionSchemaField{
					{Key: "speed_mult", Label: "Speed", Type: "number", Default: "2.0"},
					{Key: "tags", Label: "Tags", Type: "string", Default: "a,b"},
					{Key: "api_token", Label: "Token", Type: "secret"},
				},
			},
		},
	}
	if serr := registry.SaveLockfile(cfgDir, lf); serr != nil {
		t.Fatal(serr)
	}

	sockPath := filepath.Join(td, "m.sock")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, mpvPath,
		"--no-config",
		"--vo=null", "--ao=null", "--idle=yes",
		"--input-ipc-server="+sockPath,
		"--script="+filepath.Join(cfgDir, "scripts", "demo_live.lua"),
	)
	if startErr := cmd.Start(); startErr != nil {
		t.Fatalf("start mpv: %v", startErr)
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	var ipc *mpvipc.Client
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c, cerr := mpvipc.Connect(context.Background(), sockPath)
		if cerr == nil {
			ipc = c
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if ipc == nil {
		t.Fatal("failed to connect to test mpv IPC socket")
	}
	defer ipc.Close()

	_, err = runtimehub.Register(rtDir, runtimehub.InstanceRecord{
		InstanceID:   "mpv-v11-test",
		Role:         "mpv",
		PID:          cmd.Process.Pid,
		MpvPID:       cmd.Process.Pid,
		MpvSocket:    sockPath,
		MpvConfigDir: cfgDir,
		MediaTitle:   "Test MPV",
	})
	if err != nil {
		t.Fatalf("runtimehub.Register: %v", err)
	}

	srv, tok, err := StartForTest(ctx, Options{
		MpvConfigDir: cfgDir,
		RuntimeDir:   rtDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}
	baseURL := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, baseURL, tok)

	doPost := func(path string, body any) (int, []byte) {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, baseURL+path, bytes.NewReader(b))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		r, rerr := client.Do(req)
		if rerr != nil {
			t.Fatalf("POST %s: %v", path, rerr)
		}
		defer func() { _ = r.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(r.Body)
		return r.StatusCode, buf.Bytes()
	}

	// 1) POST /api/admin/locale -> persists & broadcasts user-data/mpvhub-locale live to running mpv!
	statusCode, raw := doPost("/api/admin/locale", map[string]string{"locale": "zh-CN"})
	if statusCode != 200 {
		t.Fatalf("POST /api/admin/locale status=%d body=%s", statusCode, raw)
	}
	var locResp struct {
		OK                 bool   `json:"ok"`
		Locale             string `json:"locale"`
		LiveUpdatedWindows int    `json:"liveUpdatedWindows"`
	}
	_ = json.Unmarshal(raw, &locResp)
	if !locResp.OK || locResp.Locale != "zh-CN" || locResp.LiveUpdatedWindows != 1 {
		t.Fatalf("unexpected locale resp: %+v", locResp)
	}
	time.Sleep(120 * time.Millisecond)
	seenLoc, _ := ipc.GetPropertyRaw(context.Background(), "user-data/demo-seen-locale")
	if strings.Trim(string(seenLoc), `"`) != "zh-CN" {
		t.Fatalf("expected live mpv user-data/demo-seen-locale=zh-CN, got %s", seenLoc)
	}

	// 2) POST /api/admin/store/script-opts -> live pushes non-secret values & NEVER leaks secret over mpv IPC!
	statusCode, raw = doPost("/api/admin/store/script-opts", map[string]any{
		"packageId":      "mpvhub/demo-live",
		"scriptOptsName": "demo_live",
		"updates": map[string]string{
			"speed_mult": "3.0",
			"tags":       "x,y#z",
			"api_token":  "TOP_SECRET_NEVER_OVER_IPC",
		},
	})
	if statusCode != 200 {
		t.Fatalf("POST /api/admin/store/script-opts status=%d body=%s", statusCode, raw)
	}
	var soResp registry.ScriptOptsForm
	_ = json.Unmarshal(raw, &soResp)
	if soResp.LiveUpdatedWindows != 1 || !soResp.SecretSavedRequiresRestart {
		t.Fatalf("expected liveUpdatedWindows=1 & secretSavedRequiresRestart=true, got %+v", soResp)
	}
	time.Sleep(150 * time.Millisecond)
	gotSpeed, _ := ipc.GetPropertyRaw(context.Background(), "user-data/demo-speed")
	gotTags, _ := ipc.GetPropertyRaw(context.Background(), "user-data/demo-tags")
	if strings.Trim(string(gotSpeed), `"`) != "3" && strings.Trim(string(gotSpeed), `"`) != "3.0" {
		t.Fatalf("live speed_mult did not update in mpv: got %s", gotSpeed)
	}
	if strings.Trim(string(gotTags), `"`) != "x,y#z" {
		t.Fatalf("live tags (comma + #) corrupted over mpv IPC: got %s", gotTags)
	}
	allOpts, _ := ipc.GetPropertyRaw(context.Background(), "options/script-opts")
	if strings.Contains(string(allOpts), "TOP_SECRET_NEVER_OVER_IPC") || strings.Contains(string(allOpts), "api_token") {
		t.Fatalf("SECURITY VIOLATION: secret leaked into live mpv options/script-opts: %s", allOpts)
	}

	// 3) POST /api/admin/store/keybindings -> rejects arbitrary command, saves key override, resets cleanly
	statusCode, raw = doPost("/api/admin/store/keybindings", map[string]any{
		"packageId": "mpvhub/demo-live",
		"overrides": map[string]any{
			"run /bin/sh": map[string]any{"key": "Alt+z"},
		},
	})
	if statusCode != 400 {
		t.Fatalf("expected 400 rejecting unknown command override, got %d: %s", statusCode, raw)
	}
	statusCode, raw = doPost("/api/admin/store/keybindings", map[string]any{
		"packageId": "mpvhub/demo-live",
		"overrides": map[string]any{
			"script-binding demo_live/hold": map[string]any{"key": "Ctrl+RIGHT"},
		},
	})
	if statusCode != 200 {
		t.Fatalf("keybindings save failed: %d %s", statusCode, raw)
	}
	inpRaw, _ := os.ReadFile(filepath.Join(cfgDir, "input.conf"))
	if !strings.Contains(string(inpRaw), "Ctrl+RIGHT script-binding demo_live/hold") {
		t.Fatalf("expected Ctrl+RIGHT in input.conf, got:\n%s", inpRaw)
	}
	statusCode, raw = doPost("/api/admin/store/keybindings", map[string]any{
		"packageId": "mpvhub/demo-live",
		"resetAll":  true,
	})
	if statusCode != 200 {
		t.Fatalf("keybindings resetAll failed: %d %s", statusCode, raw)
	}
	inpRaw2, _ := os.ReadFile(filepath.Join(cfgDir, "input.conf"))
	if !strings.Contains(string(inpRaw2), "Alt+RIGHT script-binding demo_live/hold") {
		t.Fatalf("expected restored default Alt+RIGHT in input.conf, got:\n%s", inpRaw2)
	}
}
