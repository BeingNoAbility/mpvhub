package studio

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/inputconf"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvenv"
	"github.com/BeingNoAbility/mpvhub/pkg/mpvipc"
)

// LiveBindingEntry represents one active runtime binding reported by mpv's `input-bindings` property.
type LiveBindingEntry struct {
	Key      string `json:"key"`
	Cmd      string `json:"cmd"`
	Section  string `json:"section"`
	Priority int    `json:"priority"`
	Owner    string `json:"owner,omitempty"`
	IsWeak   bool   `json:"is_weak"`
	Comment  string `json:"comment,omitempty"`
}

func readWindowInputConfProp(ctx context.Context, client *mpvipc.Client) (string, error) {
	raw, err := client.GetPropertyRaw(ctx, "input-conf")
	if err != nil {
		return "", err
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "", nil
	}
	var val string
	if err := json.Unmarshal(raw, &val); err != nil {
		return "", err
	}
	return strings.TrimSpace(val), nil
}

func isCustomInputConf(ctx context.Context, client *mpvipc.Client, rawInputConf, configDir string) bool {
	raw := strings.TrimSpace(rawInputConf)
	if raw == "" {
		return false
	}
	resolved := raw
	if client != nil && (strings.HasPrefix(raw, "~") || !filepath.IsAbs(raw)) {
		if expanded, err := client.ExpandPath(ctx, raw); err == nil && strings.TrimSpace(expanded) != "" {
			resolved = strings.TrimSpace(expanded)
		}
	}
	if strings.TrimSpace(configDir) == "" {
		return true
	}
	expected := filepath.Join(configDir, "input.conf")
	return !samePath(resolved, expected) && !samePath(raw, expected)
}

func filterSafeLiveBinds(safeBinds []inputconf.SafeLiveBind) []inputconf.SafeLiveBind {
	out := make([]inputconf.SafeLiveBind, 0, len(safeBinds))
	for _, b := range safeBinds {
		key := strings.TrimSpace(b.Key)
		cmd := strings.TrimSpace(b.Command)
		comment := strings.TrimSpace(b.Comment)
		if key == "" || cmd == "" {
			continue
		}
		if hasCtrlByte(key) || hasCtrlByte(cmd) || hasCtrlByte(comment) {
			continue
		}
		if inputconf.ValidateKeyToken(key, true) != nil {
			continue
		}
		if inputconf.ClassifyCommandRisk(cmd).Level != inputconf.RiskSafe {
			continue
		}
		out = append(out, inputconf.SafeLiveBind{
			Key:     key,
			Command: cmd,
			Comment: comment,
		})
	}
	return out
}

func (s *Server) handleAdminInputConfLive(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSONResp(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	windowID := strings.TrimSpace(r.URL.Query().Get("windowId"))
	if windowID == "" {
		writeJSONResp(w, http.StatusBadRequest, map[string]string{"error": "missing_window_id"})
		return
	}
	win, err := s.rtIndex.FindWindow(r.Context(), windowID)
	if err != nil || win == nil {
		writeJSONResp(w, http.StatusNotFound, map[string]string{"error": "instance_offline"})
		return
	}
	if strings.TrimSpace(win.MpvSocket) == "" {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": "mpv_ipc_unavailable"})
		return
	}

	cctx, cancel := context.WithTimeout(r.Context(), 2500*time.Millisecond)
	defer cancel()
	client, cerr := mpvipc.Connect(cctx, win.MpvSocket)
	if cerr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": cerr.Error()})
		return
	}
	defer client.Close()

	rawBindings, berr := client.GetPropertyRaw(cctx, "input-bindings")
	if berr != nil {
		writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": berr.Error()})
		return
	}
	bindings := make([]LiveBindingEntry, 0)
	if trimmed := strings.TrimSpace(string(rawBindings)); trimmed != "" && trimmed != "null" {
		if uerr := json.Unmarshal(rawBindings, &bindings); uerr != nil {
			writeJSONResp(w, http.StatusBadGateway, map[string]string{"error": uerr.Error()})
			return
		}
	}

	mpvInputConf, _ := readWindowInputConfProp(cctx, client)
	cfgDir := strings.TrimSpace(win.MpvConfigDir)
	if cfgDir == "" {
		cfgDir = s.resolveEnvInfo(r.Context()).ConfigDir
	}
	customConf := isCustomInputConf(cctx, client, mpvInputConf, cfgDir)

	writeJSONResp(w, http.StatusOK, map[string]any{
		"windowId":        win.WindowID,
		"mpvConfigDir":    win.MpvConfigDir,
		"mpvInputConf":    mpvInputConf,
		"customInputConf": customConf,
		"bindings":        bindings,
	})
}

// pushLiveKeybind sends a live IPC `keybind` command, using 2-arg form when comment is empty
// and falling back from 3-arg (mpv 0.40+) to 2-arg (mpv 0.37-0.39) if mpv rejects the 3rd arg.
func pushLiveKeybind(ctx context.Context, client *mpvipc.Client, b inputconf.SafeLiveBind) error {
	if b.Comment != "" {
		if _, err := client.Command(ctx, []any{"keybind", b.Key, b.Command, b.Comment}); err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	_, err := client.Command(ctx, []any{"keybind", b.Key, b.Command})
	return err
}

// broadcastSafeKeybindsToMpv pushes ONLY non-high-risk default-section add/update bindings
// to running mpv windows via `["keybind", key, cmd]` (or 3-arg with comment on mpv 0.40+,
// automatically falling back to 2-arg on mpv 0.37-0.39).
// Strictly gated by samePath(win.MpvConfigDir, env.ConfigDir) AND `get_property("input-conf")`
// resolving to "" or `<env.ConfigDir>/input.conf`. NEVER pushes high-risk commands, empty-command
// deletions (`keybind <k> ""`), `load-input-conf`, or `define-section`.
func (s *Server) broadcastSafeKeybindsToMpv(ctx context.Context, env mpvenv.EnvInfo, safeBinds []inputconf.SafeLiveBind) ([]string, []string) {
	liveApplied := make([]string, 0)
	skippedCustom := make([]string, 0)

	binds := filterSafeLiveBinds(safeBinds)
	if len(binds) == 0 {
		return liveApplied, skippedCustom
	}
	targetCanon := canonicalConfigDir(env.ConfigDir)
	if targetCanon == "" {
		return liveApplied, skippedCustom
	}

	listCtx, listCancel := context.WithTimeout(ctx, 800*time.Millisecond)
	wins, err := s.rtIndex.ListWindows(listCtx)
	listCancel()
	if err != nil || len(wins) == 0 {
		return liveApplied, skippedCustom
	}

	for _, win := range wins {
		if strings.TrimSpace(win.MpvSocket) == "" || !samePath(win.MpvConfigDir, targetCanon) {
			continue
		}
		wctx, wcancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		client, cerr := mpvipc.Connect(wctx, win.MpvSocket)
		if cerr != nil {
			wcancel()
			continue
		}
		mpvInputConf, ierr := readWindowInputConfProp(wctx, client)
		if ierr != nil {
			client.Close()
			wcancel()
			continue
		}
		if isCustomInputConf(wctx, client, mpvInputConf, env.ConfigDir) {
			skippedCustom = append(skippedCustom, win.WindowID)
			client.Close()
			wcancel()
			continue
		}
		appliedAll := true
		for _, b := range binds {
			if cmdErr := pushLiveKeybind(wctx, client, b); cmdErr != nil {
				appliedAll = false
				break
			}
		}
		if appliedAll {
			liveApplied = append(liveApplied, win.WindowID)
		}
		client.Close()
		wcancel()
	}
	return liveApplied, skippedCustom
}
