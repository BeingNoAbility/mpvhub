package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/runtimehub"
	"github.com/BeingNoAbility/mpvhub/pkg/watchdog"
)

var (
	validUnifiedFieldTypes = map[string]bool{
		"bool": true, "number": true, "range": true, "string": true,
		"secret": true, "color": true, "select": true, "tags": true, "keybinding": true,
	}
	validCompanionPrimitives = map[string]bool{"controls": true, "browser": true, "feed": true}
	reExtCheckLocaleKey      = regexp.MustCompile(`^[a-zA-Z]{2,3}(-[a-zA-Z0-9]{2,8})*$`)
)

func validateExtCheckDisplayNameL10n(l10n map[string]string) error {
	for loc, label := range l10n {
		if !reExtCheckLocaleKey.MatchString(loc) {
			return fmt.Errorf("invalid displayNameL10n locale key %q", loc)
		}
		if strings.TrimSpace(label) == "" {
			return fmt.Errorf("empty displayNameL10n label for locale %q", loc)
		}
	}
	return nil
}

func validateAdminReloadResponse(obj map[string]any) error {
	if obj == nil {
		return fmt.Errorf("POST /ext/v1/admin/reload did not return a JSON object")
	}
	okVal, hasOK := obj["ok"]
	if !hasOK {
		return fmt.Errorf("POST /ext/v1/admin/reload missing required boolean field \"ok\"")
	}
	if _, isBool := okVal.(bool); !isBool {
		return fmt.Errorf("POST /ext/v1/admin/reload field \"ok\" must be a boolean")
	}
	for k, v := range obj {
		switch k {
		case "ok":
		case "message":
			if _, isStr := v.(string); !isStr {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"message\" must be a string")
			}
		case "revision":
			rev, isNum := v.(float64)
			if !isNum || rev < 0 || math.IsNaN(rev) || math.IsInf(rev, 0) || math.Trunc(rev) != rev {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"revision\" must be an integer >= 0")
			}
		case "state":
			if _, isObj := v.(map[string]any); !isObj {
				return fmt.Errorf("POST /ext/v1/admin/reload field \"state\" must be a JSON object")
			}
		default:
			return fmt.Errorf("POST /ext/v1/admin/reload returned unexpected field %q", k)
		}
	}
	return nil
}

type extCheckReport struct {
	WindowID  string   `json:"windowId"`
	ServiceID string   `json:"serviceId"`
	PluginID  string   `json:"pluginId"`
	Transport string   `json:"transport"`
	OK        bool     `json:"ok"`
	Checks    []string `json:"checks"`
	Errors    []string `json:"errors,omitempty"`
}

type extCheckRecorder struct {
	ctx      context.Context
	svc      runtimehub.InstanceRecord
	pluginID string
	rep      *extCheckReport
	asJSON   bool
	failures int
}

func (r *extCheckRecorder) fail(msg string) {
	r.failures++
	r.rep.OK = false
	r.rep.Errors = append(r.rep.Errors, msg)
	if !r.asJSON {
		fmt.Printf("  [FAIL] %s\n", msg)
	}
}

func (r *extCheckRecorder) pass(msg string) {
	r.rep.Checks = append(r.rep.Checks, msg)
	if !r.asJSON {
		fmt.Printf("  [PASS] %s\n", msg)
	}
}

func (r *extCheckRecorder) call(locale, method, path string, body []byte) (int, []byte, map[string]any, error) {
	return callExtEndpoint(r.ctx, r.svc, r.pluginID, locale, method, path, body, true)
}

func callExtEndpoint(ctx context.Context, svc runtimehub.InstanceRecord, pluginID, locale, method, path string, body []byte, sendAuth bool) (int, []byte, map[string]any, error) {
	cl := runtimehub.NewRPCClient(svc, 3*time.Second)
	defer cl.CloseIdleConnections()
	var br io.Reader
	if body != nil {
		br = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, runtimehub.RPCBaseURL(svc)+path, br)
	if err != nil {
		return 0, nil, nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if sendAuth && svc.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+svc.RPCSecret)
	}
	if pluginID != "" {
		req.Header.Set("X-Mpvhub-Plugin-Id", pluginID)
	}
	if locale != "" {
		req.Header.Set("X-Mpvhub-Locale", locale)
	}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	return resp.StatusCode, raw, obj, nil
}

func inspectExtRegFile(rtDir, instanceID string) (hasLegacyExts, modeBad bool) {
	regFile := filepath.Join(rtDir, "instances", instanceID+".json")
	//nolint:gosec // G304: regFile is runtimeDir/instances/<instanceID>.json
	regRaw, _ := os.ReadFile(regFile)
	var regRawMap map[string]any
	_ = json.Unmarshal(regRaw, &regRawMap)
	_, hasLegacyExts = regRawMap["extensions"]
	if runtime.GOOS != "windows" {
		if st, serr := os.Stat(regFile); serr == nil && st.Mode().Perm() != 0o600 {
			modeBad = true
		}
	}
	return hasLegacyExts, modeBad
}

func validateExtSchemaStructure(obj map[string]any) (int, string) {
	groupIDs := make(map[string]bool)
	if rawGroups, ok := obj["groups"].([]any); ok {
		for _, g := range rawGroups {
			gm, ok := g.(map[string]any)
			if !ok {
				continue
			}
			if id, _ := gm["id"].(string); id != "" {
				groupIDs[id] = true
			}
			if _, hasNested := gm["fields"]; hasNested {
				return 0, "uses legacy nested groups[].fields[] (must use flat fields[] + groups[])"
			}
		}
	}
	rawFields, hasFields := obj["fields"].([]any)
	if !hasFields {
		return 0, "missing flat fields[] array"
	}
	for _, rf := range rawFields {
		fm, ok := rf.(map[string]any)
		if !ok {
			return 0, "non-object entry in fields[]"
		}
		if ft, _ := fm["type"].(string); !validUnifiedFieldTypes[ft] {
			return 0, fmt.Sprintf("invalid field type %q", ft)
		}
		if grp, _ := fm["group"].(string); grp != "" && !groupIDs[grp] {
			return 0, fmt.Sprintf("dangling group reference %q", grp)
		}
	}
	return len(rawFields), ""
}

func (r *extCheckRecorder) checkAdminSchema() any {
	st, _, obj, err := r.call("en", http.MethodGet, "/ext/v1/admin/schema", nil)
	if err != nil || st != http.StatusOK {
		r.fail(fmt.Sprintf("GET /ext/v1/admin/schema failed (status=%d err=%v)", st, err))
		return nil
	}
	if obj["protocolVersion"] != "ext-v1" || obj["schemaVersion"] != float64(1) {
		r.fail("GET /ext/v1/admin/schema missing protocolVersion=ext-v1 or schemaVersion=1")
		return nil
	}
	schemaValues := obj["values"]
	fieldCount, structErr := validateExtSchemaStructure(obj)
	if structErr != "" {
		r.fail("GET /ext/v1/admin/schema " + structErr)
		return schemaValues
	}
	if stZh, _, _, errZh := r.call("zh-CN", http.MethodGet, "/ext/v1/admin/schema", nil); errZh != nil || stZh != http.StatusOK {
		r.fail(fmt.Sprintf("GET /ext/v1/admin/schema (X-Mpvhub-Locale: zh-CN) failed (status=%d err=%v)", stZh, errZh))
		return schemaValues
	}
	r.pass(fmt.Sprintf("GET /ext/v1/admin/schema -> 200 flat fields[%d], valid groups[], and locale header verified", fieldCount))
	return schemaValues
}

func (r *extCheckRecorder) checkAdminTune() {
	payload := []byte(`{"clientSeq":1}`)
	st1, _, _, err1 := r.call("en", http.MethodPost, "/ext/v1/admin/tune", payload)
	st2, _, obj2, err2 := r.call("en", http.MethodPost, "/ext/v1/admin/tune", payload)
	if err1 != nil || st1 != http.StatusOK || err2 != nil || st2 != http.StatusOK {
		r.fail(fmt.Sprintf("POST /ext/v1/admin/tune failed (st1=%d err1=%v st2=%d err2=%v)", st1, err1, st2, err2))
	} else if stale, _ := obj2["stale"].(bool); !stale {
		r.fail("POST /ext/v1/admin/tune did not return stale:true on duplicate/out-of-order clientSeq")
	} else {
		r.pass("POST /ext/v1/admin/tune -> 200 monotonic clientSeq stale:true verified")
	}
}

func (r *extCheckRecorder) checkAdminSaveAndReload(configFile string, schemaValues any) {
	sentinel := "__mpvhub_ext_check_sentinel__"
	diskText := "# comment\n" + sentinel + "=1\n"
	if strings.HasSuffix(strings.ToLower(configFile), ".json") {
		diskText = `{"` + sentinel + `": "keep"}`
	}
	if schemaValues == nil {
		schemaValues = map[string]any{}
	}
	vBody, _ := json.Marshal(map[string]any{"values": schemaValues, "currentDiskText": diskText})
	if st, _, obj, verr := r.call("en", http.MethodPost, "/ext/v1/admin/validate", vBody); verr != nil || st != http.StatusOK {
		r.fail(fmt.Sprintf("POST /ext/v1/admin/validate failed (status=%d err=%v)", st, verr))
	} else if valid, _ := obj["valid"].(bool); !valid {
		r.fail(fmt.Sprintf("POST /ext/v1/admin/validate rejected schema values: %v", obj["error"]))
	} else if rendered, _ := obj["renderedText"].(string); !strings.Contains(rendered, sentinel) {
		r.fail("POST /ext/v1/admin/validate dropped unknown key from currentDiskText")
	} else {
		r.pass("POST /ext/v1/admin/validate -> 200 preserves currentDiskText unknown keys")
	}

	reloadCfgPath := ""
	if cfgDir := strings.TrimSpace(r.svc.MpvConfigDir); cfgDir != "" {
		reloadCfgPath = filepath.Join(cfgDir, filepath.FromSlash(configFile))
	}
	rBody, _ := json.Marshal(map[string]any{"configPath": reloadCfgPath})
	if rst, _, robj, rerr := r.call("en", http.MethodPost, "/ext/v1/admin/reload", rBody); rerr != nil || rst != http.StatusOK {
		r.fail(fmt.Sprintf("POST /ext/v1/admin/reload failed (status=%d err=%v)", rst, rerr))
	} else if aerr := validateAdminReloadResponse(robj); aerr != nil {
		r.fail(aerr.Error())
	} else if okVal, _ := robj["ok"].(bool); !okVal {
		r.fail("POST /ext/v1/admin/reload returned ok=false")
	} else {
		r.pass("POST /ext/v1/admin/reload -> 200 schema compliance verified")
	}
}

func (r *extCheckRecorder) checkCompanionManifest() {
	st, raw, obj, err := r.call("en", http.MethodGet, "/ext/v1/companion/manifest", nil)
	if err != nil || st != http.StatusOK {
		r.fail(fmt.Sprintf("GET /ext/v1/companion/manifest failed (status=%d err=%v)", st, err))
		return
	}
	if obj["protocolVersion"] != "ext-v1" || obj["schemaVersion"] != float64(1) {
		r.fail("GET /ext/v1/companion/manifest missing protocolVersion=ext-v1 or schemaVersion=1")
		return
	}
	rawStr := string(raw)
	for _, forbidden := range []string{`"stateKey"`, `"spoilerToggle"`, `"hasSpoiler"`, `"thread-list"`, `"article-list"`} {
		if strings.Contains(rawStr, forbidden) {
			r.fail("GET /ext/v1/companion/manifest contains forbidden legacy field/primitive " + forbidden)
			return
		}
	}
	if tabs, ok := obj["tabs"].([]any); ok {
		for _, t := range tabs {
			if tm, ok := t.(map[string]any); ok {
				if p, _ := tm["primitive"].(string); !validCompanionPrimitives[p] {
					r.fail(fmt.Sprintf("GET /ext/v1/companion/manifest unknown primitive %q (expected controls|browser|feed)", p))
					return
				}
			}
		}
	}
	r.pass("GET /ext/v1/companion/manifest -> 200 neutral 3-primitive contract verified")
}

func (r *extCheckRecorder) checkCompanionState() {
	st, _, obj, err := r.call("en", http.MethodGet, "/ext/v1/companion/state", nil)
	if err != nil || st != http.StatusOK {
		r.fail(fmt.Sprintf("GET /ext/v1/companion/state failed (status=%d err=%v)", st, err))
		return
	}
	_, hasRev := obj["revision"].(float64)
	_, hasState := obj["state"].(map[string]any)
	if !hasRev || !hasState {
		r.fail("GET /ext/v1/companion/state MUST return { revision: int, state: object }")
		return
	}
	r.pass("GET /ext/v1/companion/state -> 200 {revision, state} envelope verified")
}

func (r *extCheckRecorder) checkEvents() {
	ectx, ecancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer ecancel()
	cl := runtimehub.NewRPCClient(r.svc, 2*time.Second)
	defer cl.CloseIdleConnections()
	req, _ := http.NewRequestWithContext(ectx, http.MethodGet, runtimehub.RPCBaseURL(r.svc)+"/ext/v1/events", nil)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("X-Mpvhub-Plugin-Id", r.pluginID)
	req.Header.Set("X-Mpvhub-Locale", "en")
	if r.svc.RPCSecret != "" {
		req.Header.Set("Authorization", "Bearer "+r.svc.RPCSecret)
	}
	resp, eerr := cl.Do(req)
	if eerr != nil || resp == nil || resp.StatusCode != http.StatusOK || !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		stCode, ct := 0, ""
		if resp != nil {
			stCode, ct = resp.StatusCode, resp.Header.Get("Content-Type")
			_ = resp.Body.Close()
		}
		r.fail(fmt.Sprintf("GET /ext/v1/events failed (status=%d contentType=%q err=%v)", stCode, ct, eerr))
		return
	}
	_ = resp.Body.Close()
	r.pass("GET /ext/v1/events -> 200 text/event-stream verified")
}

type extServiceProbe struct {
	winID            string
	svc              runtimehub.InstanceRecord
	regHasLegacyExts bool
	regModeBad       bool
	transportErr     error
	unauthStatus     int
	healthErr        error
}

func probeExtService(ctx context.Context, rtDir string, svc runtimehub.InstanceRecord) (extServiceProbe, []runtimehub.ExtensionDecl) {
	winID := svc.InstanceID
	if svc.MpvPID > 0 {
		winID = fmt.Sprintf("mpv-%d", svc.MpvPID)
	}
	regHasLegacyExts, regModeBad := inspectExtRegFile(rtDir, svc.InstanceID)
	transportErr := runtimehub.ValidateRPCTransport(rtDir, svc.RPCNetwork, svc.RPCAddr, svc.RPCSecret)
	var health runtimehub.HealthResponse
	var healthErr error
	var unauthStatus int
	if transportErr == nil {
		if svc.RPCSecret != "" {
			unauthStatus, _, _, _ = callExtEndpoint(ctx, svc, "", "", http.MethodGet, "/ext/v1/health", nil, false)
		}
		health, healthErr = runtimehub.ProbeHealth(ctx, nil, rtDir, svc)
	}
	decls := health.Extensions
	if len(decls) == 0 {
		decls = []runtimehub.ExtensionDecl{{PluginID: "(health-unavailable)"}}
	}
	return extServiceProbe{
		winID: winID, svc: svc, regHasLegacyExts: regHasLegacyExts, regModeBad: regModeBad,
		transportErr: transportErr, unauthStatus: unauthStatus, healthErr: healthErr,
	}, decls
}

func checkSingleExtDecl(ctx context.Context, probe extServiceProbe, decl runtimehub.ExtensionDecl, asJSON bool) (extCheckReport, int) {
	rep := extCheckReport{WindowID: probe.winID, ServiceID: probe.svc.InstanceID, PluginID: decl.PluginID, Transport: probe.svc.RPCNetwork, OK: true}
	if !asJSON {
		fmt.Printf("Checking %s (window=%s service=%s transport=%s)\n", decl.PluginID, probe.winID, probe.svc.InstanceID, probe.svc.RPCNetwork)
	}
	rec := &extCheckRecorder{ctx: ctx, svc: probe.svc, pluginID: decl.PluginID, rep: &rep, asJSON: asJSON}
	if probe.regHasLegacyExts {
		rec.fail("instances/<id>.json MUST be transport-only (remove extensions[] from registration file; serve via GET /ext/v1/health)")
	} else if probe.regModeBad {
		rec.fail("instances/<id>.json permissions MUST be 0600")
	} else {
		rec.pass("instances/<id>.json transport-only & 0600 verified")
	}
	if probe.transportErr != nil {
		rec.fail("RPCTransport: " + probe.transportErr.Error())
		return rep, rec.failures
	}
	rec.pass("RPCTransport security verified")
	if probe.svc.RPCSecret != "" {
		if probe.unauthStatus != http.StatusUnauthorized {
			rec.fail(fmt.Sprintf("Unauthenticated GET /ext/v1/health returned HTTP %d (expected 401)", probe.unauthStatus))
		} else {
			rec.pass("Unauthenticated GET /ext/v1/health -> 401")
		}
	}
	if probe.healthErr != nil {
		rec.fail("GET /ext/v1/health: " + probe.healthErr.Error())
		return rep, rec.failures
	}
	rec.pass("GET /ext/v1/health -> 200 protocolVersion=ext-v1 instanceId/startedAt/extensions[] verified")
	if len(decl.DisplayNameL10n) > 0 {
		if lerr := validateExtCheckDisplayNameL10n(decl.DisplayNameL10n); lerr != nil {
			rec.fail("GET /ext/v1/health " + lerr.Error())
		} else {
			rec.pass(fmt.Sprintf("GET /ext/v1/health displayNameL10n (%d locale(s)) verified", len(decl.DisplayNameL10n)))
		}
	}
	var schemaValues any
	if decl.Capabilities.AdminSchema {
		schemaValues = rec.checkAdminSchema()
	}
	if decl.Capabilities.AdminTune {
		rec.checkAdminTune()
	}
	if decl.Capabilities.AdminSave && decl.ConfigFile != "" {
		rec.checkAdminSaveAndReload(decl.ConfigFile, schemaValues)
	}
	if decl.Capabilities.CompanionManifest {
		rec.checkCompanionManifest()
	}
	if decl.Capabilities.CompanionState {
		rec.checkCompanionState()
	}
	if decl.Capabilities.Events {
		rec.checkEvents()
	}
	return rep, rec.failures
}

func emitExtCheckSummary(reports []extCheckReport, checked, failures int, asJSON bool) {
	if asJSON {
		if reports == nil {
			reports = []extCheckReport{}
		}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(reports)
		if checked == 0 || failures > 0 {
			os.Exit(1)
		}
		return
	}
	if checked == 0 {
		fmt.Println("No matching live ext-v1 extensions found.")
		os.Exit(1)
	}
	if failures > 0 {
		fmt.Fprintf(os.Stderr, "ext-check FAILED (%d issue(s) across %d extension(s))\n", failures, checked)
		os.Exit(1)
	}
	fmt.Printf("ext-check OK: %d extension(s) passed all ext-v1 contract checks.\n", checked)
}

// runExtCheck verifies live L3 extensions against the endgame ext-v1 contract.
func runExtCheck(args []string) {
	fs := flag.NewFlagSet("ext-check", flag.ExitOnError)
	runtimeDir := fs.String("runtime-dir", "", "optional override runtime directory")
	asJSON := fs.Bool("json", false, "output machine-readable JSON report")
	_ = fs.Parse(args)
	target := ""
	if fs.NArg() > 0 {
		target = strings.TrimSpace(fs.Arg(0))
	}
	rtDir := *runtimeDir
	if rtDir == "" {
		var err error
		if rtDir, err = runtimehub.EnsureRuntimeDir(); err != nil {
			fmt.Fprintf(os.Stderr, "mpvhub ext-check: %v\n", err)
			os.Exit(1)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Strictly read-only scan of <runtimeDir>/instances/*.json (NEVER deletes records)
	rawRecs, err := runtimehub.ListRawRecords(rtDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mpvhub ext-check: %v\n", err)
		os.Exit(1)
	}
	var reports []extCheckReport
	checked, failures := 0, 0
	for _, svc := range rawRecs {
		if svc.Role != "extension" || svc.PID <= 0 || !watchdog.IsParentAlive(svc.PID) {
			continue
		}
		probe, decls := probeExtService(ctx, rtDir, svc)
		for _, decl := range decls {
			if target != "" && target != probe.winID && target != decl.PluginID && target != svc.InstanceID {
				continue
			}
			checked++
			rep, failCount := checkSingleExtDecl(ctx, probe, decl, *asJSON)
			failures += failCount
			reports = append(reports, rep)
		}
	}
	emitExtCheckSummary(reports, checked, failures, *asJSON)
}
