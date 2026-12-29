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
	"github.com/BeingNoAbility/mpvhub/pkg/registry"
)

func newShortRuntimeDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "mh-*")
	if err != nil {
		t.Fatalf("MkdirTemp runtimeDir: %v", err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil {
			_ = os.RemoveAll(dir)
			t.Fatalf("Chmod runtimeDir: %v", err)
		}
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestMpvConfStageAndCommitPreservesConditionalShadersAndRemovesGlobalOption(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "mpv")
	rtDir := newShortRuntimeDir(t)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))

	if err := os.MkdirAll(filepath.Join(cfgDir, "shaders"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Create dummy shader files referenced by conditional height-tier preset.
	for _, name := range []string{"Anime4K_Restore_CNN_M.glsl", "Anime4K_Upscale_CNN_x2_M.glsl"} {
		if err := os.WriteFile(filepath.Join(cfgDir, "shaders", name), []byte("//!HOOK MAIN\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	lf := registry.Lockfile{
		Version: 1,
		Packages: map[string]registry.LockedPackage{
			"bloc97/anime4k": {
				ID:       "bloc97/anime4k",
				Version:  "4.0.1",
				SourceID: "official",
				Status:   "enabled",
				ShaderPresets: []mpvconf.ShaderPreset{
					{
						ID:      "mode-a",
						Label:   "Mode A (1080p)",
						Default: true,
						When:    &mpvconf.ShaderWhen{MaxHeight: 1080},
						Shaders: []mpvconf.ShaderEntry{
							{Path: "~~/shaders/Anime4K_Restore_CNN_M.glsl", Stage: "pre-scale", Order: 10},
							{Path: "~~/shaders/Anime4K_Upscale_CNN_x2_M.glsl", Stage: "luma-upscale", Order: 20},
						},
					},
				},
			},
			"tomasklaen/uosc": {
				ID:             "tomasklaen/uosc",
				Version:        "5.0.0",
				SourceID:       "official",
				Status:         "enabled",
				MpvConfPatches: map[string]string{"osc": "no"},
			},
		},
	}
	if err := registry.SaveLockfile(cfgDir, lf); err != nil {
		t.Fatalf("SaveLockfile: %v", err)
	}

	// Seed initial managed.mpv.conf via RecomputeManagedConfigs with two global options + a custom profile.
	mpvBytes, managedBytes, _, err := registry.RecomputeManagedConfigs(cfgDir, lf, map[string]string{
		"deband":    "yes",
		"keep-open": "yes",
	})
	if err != nil {
		t.Fatalf("RecomputeManagedConfigs: %v", err)
	}
	managedBytes = append(managedBytes, []byte("[my-hdr]\ntone-mapping=spline\n\n[default]\n")...)
	if werr := os.WriteFile(filepath.Join(cfgDir, "mpv.conf"), mpvBytes, 0o644); werr != nil {
		t.Fatal(werr)
	}
	managedPath := filepath.Join(cfgDir, filepath.FromSlash(mpvconf.ManagedRelPath))
	if merr := os.MkdirAll(filepath.Dir(managedPath), 0o755); merr != nil {
		t.Fatal(merr)
	}
	if werr := os.WriteFile(managedPath, managedBytes, 0o644); werr != nil {
		t.Fatal(werr)
	}
	initManaged := string(managedBytes)
	if !strings.Contains(initManaged, "[mpvhub-shaders-tier-1]") || !strings.Contains(initManaged, "Anime4K_Restore_CNN_M.glsl") {
		t.Fatalf("initial managed.mpv.conf missing conditional shader tier:\n%s", initManaged)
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
		t.Fatalf("StartForTest: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, csrf := exchangeTestSession(t, base, tok)

	postJSON := func(path string, payload any) (int, []byte) {
		raw, _ := json.Marshal(payload)
		req, _ := http.NewRequest(http.MethodPost, base+path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-CSRF-Token", csrf)
		resp, reqErr := client.Do(req)
		if reqErr != nil {
			t.Fatalf("POST %s: %v", path, reqErr)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		return resp.StatusCode, buf.Bytes()
	}

	// 1. Stage changing "deband" and removing "keep-open" (simulating clicking × on keep-open).
	stageStatus, stageRaw := postJSON("/api/admin/mpvconf/stage", map[string]any{
		"globalOptions": map[string]string{"deband": "no"},
	})
	if stageStatus != http.StatusOK {
		t.Fatalf("POST /api/admin/mpvconf/stage status=%d body=%s", stageStatus, stageRaw)
	}
	var stageOut struct {
		StagedManagedText string `json:"stagedManagedText"`
	}
	if uerr := json.Unmarshal(stageRaw, &stageOut); uerr != nil {
		t.Fatalf("decode stage response: %v", uerr)
	}
	for _, want := range []string{
		"[mpvhub-shaders-tier-1]",
		"profile-cond=height > 0 and height <= 1080",
		"Anime4K_Restore_CNN_M.glsl",
		"Anime4K_Upscale_CNN_x2_M.glsl",
		"osc=no",
		"deband=no",
		"[my-hdr]",
		"tone-mapping=spline",
	} {
		if !strings.Contains(stageOut.StagedManagedText, want) {
			t.Fatalf("Stage dropped %q from stagedManagedText:\n%s", want, stageOut.StagedManagedText)
		}
	}
	if strings.Contains(stageOut.StagedManagedText, "keep-open=") {
		t.Fatalf("Stage failed to remove global option keep-open:\n%s", stageOut.StagedManagedText)
	}

	// 2. Commit changing "deband" and removing "keep-open".
	commitStatus, commitRaw := postJSON("/api/admin/mpvconf/commit", map[string]any{
		"globalOptions": map[string]string{"deband": "no"},
		"reason":        "test-preserve-conditional-shaders",
	})
	if commitStatus != http.StatusOK {
		t.Fatalf("POST /api/admin/mpvconf/commit status=%d body=%s", commitStatus, commitRaw)
	}
	diskManagedBytes, err := os.ReadFile(managedPath)
	if err != nil {
		t.Fatalf("read committed managed.mpv.conf: %v", err)
	}
	diskManaged := string(diskManagedBytes)
	for _, want := range []string{
		"[mpvhub-shaders-tier-1]",
		"profile-cond=height > 0 and height <= 1080",
		"Anime4K_Restore_CNN_M.glsl",
		"Anime4K_Upscale_CNN_x2_M.glsl",
		"osc=no",
		"deband=no",
		"[my-hdr]",
		"tone-mapping=spline",
	} {
		if !strings.Contains(diskManaged, want) {
			t.Fatalf("Commit dropped %q from disk managed.mpv.conf:\n%s", want, diskManaged)
		}
	}
	if strings.Contains(diskManaged, "keep-open=") {
		t.Fatalf("Commit failed to remove global option keep-open:\n%s", diskManaged)
	}

	// 3. Remove the remaining global option too (clicking × on last global option -> empty GlobalOptions)
	// and verify conditional shaders & plugin patches STILL survive cleanly!
	commitStatus2, commitRaw2 := postJSON("/api/admin/mpvconf/commit", map[string]any{
		"globalOptions": map[string]string{},
		"reason":        "test-remove-all-global-options",
	})
	if commitStatus2 != http.StatusOK {
		t.Fatalf("second commit status=%d body=%s", commitStatus2, commitRaw2)
	}
	diskManaged2Bytes, err := os.ReadFile(managedPath)
	if err != nil {
		t.Fatalf("read second committed managed.mpv.conf: %v", err)
	}
	diskManaged2 := string(diskManaged2Bytes)
	if !strings.Contains(diskManaged2, "[mpvhub-shaders-tier-1]") || !strings.Contains(diskManaged2, "Anime4K_Restore_CNN_M.glsl") || !strings.Contains(diskManaged2, "osc=no") {
		t.Fatalf("removing last global option wiped conditional shaders or plugin patches:\n%s", diskManaged2)
	}
	if strings.Contains(diskManaged2, "deband=") || strings.Contains(diskManaged2, "keep-open=") {
		t.Fatalf("expected global options deband and keep-open to be removed:\n%s", diskManaged2)
	}

	// 4. Fallback: when lockfile has zero packages, resolveManagedPluginPatches falls back to existingManaged.PluginPatches.
	emptyDir := t.TempDir()
	fallback := []mpvconf.PluginPatch{{PluginID: "legacy/manual", Options: map[string]string{"osc": "no"}}}
	gotFallback := resolveManagedPluginPatches(emptyDir, fallback)
	if len(gotFallback) != 1 || gotFallback[0].PluginID != "legacy/manual" {
		t.Fatalf("expected fallback to existing PluginPatches when lockfile empty, got %+v", gotFallback)
	}
}

func TestAdminDoctorHonorsRequestLocale(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "mpv")
	rtDir := newShortRuntimeDir(t)
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "settings.json"))
	t.Setenv("MPVHUB_CACHE_DIR", filepath.Join(tmp, "cache"))
	_ = os.MkdirAll(cfgDir, 0o755)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv, tok, err := StartForTest(ctx, Options{
		RuntimeDir:   rtDir,
		MpvConfigDir: cfgDir,
		NoBrowser:    true,
		NoIdleExit:   true,
	})
	if err != nil {
		t.Fatalf("StartForTest: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.AdminAddr()
	client, _ := exchangeTestSession(t, base, tok)

	fetchDoctor := func(locale string) mpvconf.DoctorReport {
		req, _ := http.NewRequest(http.MethodGet, base+"/api/admin/doctor", nil)
		if locale != "" {
			req.Header.Set("X-Mpvhub-Locale", locale)
		}
		resp, err := client.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/admin/doctor (%s) failed: resp=%v err=%v", locale, resp, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var rep mpvconf.DoctorReport
		if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
			t.Fatalf("decode doctor report: %v", err)
		}
		return rep
	}

	hasFinding := func(rep mpvconf.DoctorReport, id string) bool {
		for _, f := range rep.Findings {
			if f.ID == id {
				return true
			}
		}
		return false
	}

	repEN := fetchDoctor("en")
	if hasFinding(repEN, "windows-cjk-sub-font") {
		t.Fatalf("Rule 7 windows-cjk-sub-font MUST NOT fire for X-Mpvhub-Locale: en: %+v", repEN.Findings)
	}
	repZH := fetchDoctor("zh-CN")
	if runtime.GOOS == "windows" {
		if !hasFinding(repZH, "windows-cjk-sub-font") {
			t.Fatalf("expected Rule 7 windows-cjk-sub-font on Windows for X-Mpvhub-Locale: zh-CN, got %+v", repZH.Findings)
		}
	} else {
		if hasFinding(repZH, "windows-cjk-sub-font") {
			t.Fatalf("Rule 7 windows-cjk-sub-font MUST NOT fire on non-Windows: %+v", repZH.Findings)
		}
	}
}
