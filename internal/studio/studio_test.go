package studio_test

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
	"time"

	"github.com/BeingNoAbility/mpvhub/internal/studio"
	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/singleinst"
)

func TestAtomicWritePreservesSymlinkAndEnforcesCAS(t *testing.T) {
	td := t.TempDir()
	realDir := filepath.Join(td, "dotfiles")
	cfgDir := filepath.Join(td, "mpv", "script-opts")
	snapDir := filepath.Join(td, "mpv", ".mpvhub", "snapshots")
	if err := os.MkdirAll(realDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatal(err)
	}

	realFile := filepath.Join(realDir, "sample_plugin.json")
	if err := os.WriteFile(realFile, []byte(`{"overlayOpacity":0.8}`), 0o644); err != nil {
		t.Fatal(err)
	}
	linkPath := filepath.Join(cfgDir, "sample_plugin.json")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(realFile, linkPath); err != nil {
			t.Fatal(err)
		}
	} else {
		linkPath = realFile
	}

	_, rev1, err := studio.ReadFileWithRevision(linkPath)
	if err != nil || !rev1.Exists {
		t.Fatalf("ReadFileWithRevision failed: rev=%+v err=%v", rev1, err)
	}

	mpvRoot := filepath.Join(td, "mpv")
	// Write with matching CAS succeeds and preserves symlink
	rev2, conflict, err := studio.AtomicWriteWithCAS(mpvRoot, linkPath, snapDir, []byte(`{"overlayOpacity":0.5}`), &rev1)
	if err != nil || conflict != nil {
		t.Fatalf("expected clean CAS write: conflict=%+v err=%v", conflict, err)
	}
	if runtime.GOOS != "windows" {
		st, lerr := os.Lstat(linkPath)
		if lerr != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("symlink was clobbered into regular file!")
		}
	}

	// Snapshot must exist
	snaps, _ := os.ReadDir(snapDir)
	if len(snaps) != 1 {
		t.Fatalf("expected 1 snapshot backup, got %d", len(snaps))
	}

	// Stale rev1 must trigger CAS conflict (409)
	_, conflict2, err := studio.AtomicWriteWithCAS(mpvRoot, linkPath, snapDir, []byte(`{"overlayOpacity":0.9}`), &rev1)
	if err != nil || conflict2 == nil {
		t.Fatalf("expected CAS conflict on stale revision, got conflict=%+v err=%v", conflict2, err)
	}
	if conflict2.ActualRevision.SHA256 != rev2.SHA256 || !strings.Contains(conflict2.CurrentDiskText, "0.5") {
		t.Fatalf("unexpected conflict payload: %+v", conflict2)
	}
}

func TestResolveSafeScriptOptsPathBlocksTraversal(t *testing.T) {
	base := t.TempDir()
	if _, err := studio.ResolveSafeScriptOptsPath(base, "script-opts/sample_plugin.json"); err != nil {
		t.Fatalf("valid script-opts path rejected: %v", err)
	}
	for _, bad := range []string{"../mpv.conf", "script-opts/../../etc/passwd", "scripts/evil.lua"} {
		if _, err := studio.ResolveSafeScriptOptsPath(base, bad); err == nil {
			t.Fatalf("traversal path %q should have been blocked", bad)
		}
	}
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "outside.json")
		_ = os.WriteFile(outside, []byte("{}"), 0o644)
		_ = os.MkdirAll(filepath.Join(base, "script-opts"), 0o755)
		escapeLink := filepath.Join(base, "script-opts", "escape.json")
		if err := os.Symlink(outside, escapeLink); err != nil {
			t.Fatal(err)
		}
		if _, err := studio.ResolveSafeScriptOptsPath(base, "script-opts/escape.json"); err == nil {
			t.Fatal("symlink escaping outside script-opts/ MUST be blocked by EvalSymlinks check!")
		}
	}
}

func TestSingleInstanceLockAndTOCTOUWait(t *testing.T) {
	rtDir := t.TempDir()
	lock1, ok1, err := singleinst.TryAcquire(rtDir)
	if err != nil || !ok1 {
		t.Fatalf("first lock acquire failed: ok=%v err=%v", ok1, err)
	}
	defer lock1.Release()

	// Second acquire must fail cleanly
	_, ok2, err := singleinst.TryAcquire(rtDir)
	if err != nil || ok2 {
		t.Fatalf("second lock acquire should return acquired=false, got ok=%v err=%v", ok2, err)
	}

	// Simulate brief TOCTOU delay before owner publishes studio.json
	go func() {
		time.Sleep(120 * time.Millisecond)
		_ = lock1.WriteDescriptor(singleinst.StudioDescriptor{
			PID:            os.Getpid(),
			AdminAddr:      "127.0.0.1:45678",
			ControlNetwork: "tcp",
			ControlAddr:    "127.0.0.1:45679",
			StartedAt:      time.Now().UnixMilli(),
		})
	}()

	desc, err := singleinst.WaitAndReadDescriptor(context.Background(), rtDir, 2*time.Second)
	if err != nil || desc.AdminAddr != "127.0.0.1:45678" {
		t.Fatalf("WaitAndReadDescriptor failed: desc=%+v err=%v", desc, err)
	}
}

func TestCompanionPlanePhysicallyIsolatesAdminRoutes(t *testing.T) {
	rtDir, err := os.MkdirTemp("", "mh-*")
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if cerr := os.Chmod(rtDir, 0o700); cerr != nil {
			_ = os.RemoveAll(rtDir)
			t.Fatal(cerr)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(rtDir) })
	if merr := os.MkdirAll(filepath.Join(rtDir, "instances"), 0o700); merr != nil {
		t.Fatal(merr)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, tok, err := studio.StartForTest(ctx, studio.Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: t.TempDir(),
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}
	defer srv.Close()

	// Verify SocketPath <= 100 bytes check
	if runtime.GOOS != "windows" {
		if _, serr := runtimehub.SocketPath(strings.Repeat("/a", 55), "c.sock"); serr == nil {
			t.Fatal("expected >100 byte unix socket path to be rejected")
		}
	}

	// Authenticate Admin & start Companion
	client := &http.Client{Timeout: 3 * time.Second}
	exReq, _ := http.NewRequest(http.MethodPost, "http://"+srv.AdminAddr()+"/api/auth/exchange", bytes.NewBufferString(`{"token":"`+tok+`"}`))
	exReq.Header.Set("Content-Type", "application/json")
	exResp, err := client.Do(exReq)
	if err != nil || exResp.StatusCode != http.StatusOK {
		t.Fatalf("admin exchange failed: resp=%v err=%v", exResp, err)
	}
	var exBody struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.NewDecoder(exResp.Body).Decode(&exBody)
	_ = exResp.Body.Close()
	adminCookie := exResp.Cookies()[0]

	startReq, _ := http.NewRequest(http.MethodPost, "http://"+srv.AdminAddr()+"/api/admin/companion/start", bytes.NewBufferString(`{}`))
	startReq.AddCookie(adminCookie)
	startReq.Header.Set("Content-Type", "application/json")
	startReq.Header.Set("X-CSRF-Token", exBody.CSRFToken)
	startResp, err := client.Do(startReq)
	if err != nil || startResp.StatusCode != http.StatusOK {
		t.Fatalf("companion start failed: resp=%v err=%v", startResp, err)
	}
	var compStatus struct {
		Port    int `json:"port"`
		Pairing struct {
			ShortCode string `json:"shortCode"`
			QRSvg     string `json:"qrSvg"`
		} `json:"pairing"`
	}
	_ = json.NewDecoder(startResp.Body).Decode(&compStatus)
	_ = startResp.Body.Close()
	if compStatus.Port <= 0 || compStatus.Pairing.ShortCode == "" || !strings.Contains(compStatus.Pairing.QRSvg, "<svg") {
		t.Fatalf("unexpected companion start status: %+v", compStatus)
	}

	// Companion port MUST return 404 on every admin/config/store route!
	compBase := "http://127.0.0.1:" + itoa(compStatus.Port)
	for _, forbidden := range []string{"/api/admin/status", "/api/admin/instances", "/api/admin/store/index", "/api/admin/store/apply", "/api/config/save", "/api/store/install"} {
		resp, err := client.Get(compBase + forbidden)
		if err != nil {
			t.Fatalf("companion GET %s: %v", forbidden, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("Companion route %s MUST return 404, got %d", forbidden, resp.StatusCode)
		}
	}
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
