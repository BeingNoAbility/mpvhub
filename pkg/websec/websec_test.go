package websec_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/websec"
)

func TestAdminGuardSecurityBaseline(t *testing.T) {
	const hostPort = "127.0.0.1:43210"
	g := websec.NewAdminGuard(hostPort)
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	g.SetNowFunc(func() time.Time { return now })

	mux := http.NewServeMux()
	mux.HandleFunc("/api/auth/exchange", g.HandleExchange)
	mux.HandleFunc("/api/auth/session", g.HandleSession)
	mux.HandleFunc("/api/admin/ping", g.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}, false))
	mux.HandleFunc("/api/admin/write", g.RequireAuth(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"saved":true}`))
	}, true))
	handler := g.Middleware(mux)

	// 1. Anti-DNS-Rebinding: reject evil.com and localhost ambiguity
	for _, badHost := range []string{"evil.example:43210", "localhost:43210", "[::1]:43210"} {
		req := httptest.NewRequest(http.MethodGet, "http://"+hostPort+"/api/auth/session", nil)
		req.Host = badHost
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Host=%q: want 403, got %d", badHost, rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("CORS header must never be emitted")
		}
		if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Fatalf("missing strict CSP header: %q", rec.Header().Get("Content-Security-Policy"))
		}
	}

	// 2. Single-use #token exchange + expiry + replay rejection
	expiredTok := g.MintBootstrapToken()
	now = now.Add(31 * time.Second)
	{
		req := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/auth/exchange", bytes.NewBufferString(`{"token":"`+expiredTok+`"}`))
		req.Host = hostPort
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("expired token: want 401, got %d", rec.Code)
		}
	}

	tok := g.MintBootstrapToken()
	req := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/auth/exchange", bytes.NewBufferString(`{"token":"`+tok+`"}`))
	req.Host = hostPort
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid exchange: want 200, got %d (%s)", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != websec.AdminCookieName || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("unexpected admin cookie: %+v", cookies)
	}
	adminCookie := cookies[0]
	var exResp struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &exResp)
	if exResp.CSRFToken == "" {
		t.Fatalf("missing csrfToken in exchange response")
	}

	// Replay same token must fail
	{
		r2 := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/auth/exchange", bytes.NewBufferString(`{"token":"`+tok+`"}`))
		r2.Host = hostPort
		r2.Header.Set("Content-Type", "application/json")
		w2 := httptest.NewRecorder()
		handler.ServeHTTP(w2, r2)
		if w2.Code != http.StatusUnauthorized {
			t.Fatalf("replayed token: want 401, got %d", w2.Code)
		}
	}

	// 3. F5 refresh recovery via GET /api/auth/session
	{
		rs := httptest.NewRequest(http.MethodGet, "http://"+hostPort+"/api/auth/session", nil)
		rs.Host = hostPort
		rs.AddCookie(adminCookie)
		rs.Header.Set("Sec-Fetch-Site", "same-origin")
		ws := httptest.NewRecorder()
		handler.ServeHTTP(ws, rs)
		if ws.Code != http.StatusOK {
			t.Fatalf("session recovery: want 200, got %d", ws.Code)
		}
		var sResp struct {
			CSRFToken string `json:"csrfToken"`
		}
		_ = json.Unmarshal(ws.Body.Bytes(), &sResp)
		if sResp.CSRFToken != exResp.CSRFToken {
			t.Fatalf("session CSRF mismatch: got %q want %q", sResp.CSRFToken, exResp.CSRFToken)
		}
	}

	// Cross-site Sec-Fetch-Site rejected on session & reads
	{
		rs := httptest.NewRequest(http.MethodGet, "http://"+hostPort+"/api/auth/session", nil)
		rs.Host = hostPort
		rs.AddCookie(adminCookie)
		rs.Header.Set("Sec-Fetch-Site", "cross-site")
		ws := httptest.NewRecorder()
		handler.ServeHTTP(ws, rs)
		if ws.Code != http.StatusForbidden {
			t.Fatalf("cross-site session: want 403, got %d", ws.Code)
		}
	}

	// Cross-port isolation: companion cookie rejected on Admin
	{
		rc := httptest.NewRequest(http.MethodGet, "http://"+hostPort+"/api/admin/ping", nil)
		rc.Host = hostPort
		rc.AddCookie(&http.Cookie{Name: websec.CompanionCookieName, Value: adminCookie.Value}) //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		wc := httptest.NewRecorder()
		handler.ServeHTTP(wc, rc)
		if wc.Code != http.StatusUnauthorized {
			t.Fatalf("companion cookie on admin: want 401, got %d", wc.Code)
		}
	}

	// 4. Write endpoint guards: Content-Type 415, missing CSRF 403, bad Origin 403, valid 200
	{
		rw := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/admin/write", bytes.NewBufferString(`{}`))
		rw.Host = hostPort
		rw.AddCookie(adminCookie)
		rw.Header.Set("Content-Type", "text/plain")
		rw.Header.Set("X-CSRF-Token", exResp.CSRFToken)
		ww := httptest.NewRecorder()
		handler.ServeHTTP(ww, rw)
		if ww.Code != http.StatusUnsupportedMediaType {
			t.Fatalf("non-JSON write: want 415, got %d", ww.Code)
		}
	}
	{
		rw := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/admin/write", bytes.NewBufferString(`{}`))
		rw.Host = hostPort
		rw.AddCookie(adminCookie)
		rw.Header.Set("Content-Type", "application/json")
		ww := httptest.NewRecorder()
		handler.ServeHTTP(ww, rw)
		if ww.Code != http.StatusForbidden {
			t.Fatalf("missing CSRF write: want 403, got %d", ww.Code)
		}
	}
	{
		rw := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/admin/write", bytes.NewBufferString(`{}`))
		rw.Host = hostPort
		rw.AddCookie(adminCookie)
		rw.Header.Set("Content-Type", "application/json")
		rw.Header.Set("X-CSRF-Token", exResp.CSRFToken)
		rw.Header.Set("Origin", "http://evil.example")
		ww := httptest.NewRecorder()
		handler.ServeHTTP(ww, rw)
		if ww.Code != http.StatusForbidden {
			t.Fatalf("bad Origin write: want 403, got %d", ww.Code)
		}
	}
	{
		rw := httptest.NewRequest(http.MethodPost, "http://"+hostPort+"/api/admin/write", bytes.NewBufferString(`{}`))
		rw.Host = hostPort
		rw.AddCookie(adminCookie)
		rw.Header.Set("Content-Type", "application/json")
		rw.Header.Set("X-CSRF-Token", exResp.CSRFToken)
		rw.Header.Set("Origin", "http://"+hostPort)
		ww := httptest.NewRecorder()
		handler.ServeHTTP(ww, rw)
		if ww.Code != http.StatusOK {
			t.Fatalf("valid admin write: want 200, got %d", ww.Code)
		}
	}
}

func TestCompanionGuardPairingLockoutAndRevocation(t *testing.T) {
	cg := websec.NewCompanionGuard()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cg.SetNowFunc(func() time.Time { return now })

	mux := http.NewServeMux()
	mux.HandleFunc("/api/companion/pair", cg.HandlePair)
	mux.HandleFunc("/api/companion/session", cg.HandleSession)
	handler := cg.Middleware(mux)

	// DNS Rebinding Host (non-IP hostname) and cross-origin HandlePair MUST be rejected with 403!
	{
		badHostReq := httptest.NewRequest(http.MethodPost, "http://evil.example:12345/api/companion/pair", bytes.NewBufferString(`{"code":"000000"}`))
		badHostReq.Host = "evil.example:12345"
		badHostReq.Header.Set("Content-Type", "application/json")
		badHostRec := httptest.NewRecorder()
		handler.ServeHTTP(badHostRec, badHostReq)
		if badHostRec.Code != http.StatusForbidden {
			t.Fatalf("DNS Host on Companion MUST return 403, got %d", badHostRec.Code)
		}
	}
	{
		badOrigReq := httptest.NewRequest(http.MethodPost, "http://192.0.2.50:12345/api/companion/pair", bytes.NewBufferString(`{"code":"000000"}`))
		badOrigReq.Header.Set("Content-Type", "application/json")
		badOrigReq.Header.Set("Origin", "http://evil.example")
		badOrigRec := httptest.NewRecorder()
		handler.ServeHTTP(badOrigRec, badOrigReq)
		if badOrigRec.Code != http.StatusForbidden {
			t.Fatalf("Cross-origin HandlePair MUST return 403, got %d", badOrigRec.Code)
		}
	}

	p := cg.GeneratePairing()
	// 5 global failures invalidate active pairing immediately
	for i := 1; i <= 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/pair", bytes.NewBufferString(`{"code":"999999"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		want := http.StatusUnauthorized
		if i == 5 {
			want = http.StatusTooManyRequests
		}
		if rec.Code != want {
			t.Fatalf("failure #%d: want %d, got %d", i, want, rec.Code)
		}
	}
	// Even correct code must now fail until regenerated
	{
		req := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/pair", bytes.NewBufferString(`{"code":"`+p.ShortCode+`"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("invalidated pairing still accepted: got %d", rec.Code)
		}
	}

	// Regenerate and pair cleanly
	p2 := cg.GeneratePairing()
	req := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/pair", bytes.NewBufferString(`{"token":"`+p2.QRToken+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid QR pair: want 200, got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != websec.CompanionCookieName || !cookies[0].HttpOnly || cookies[0].Secure {
		t.Fatalf("companion cookie must be HttpOnly and non-Secure for LAN HTTP: %+v", cookies)
	}
	compCookie := cookies[0]

	// RevokeAll immediately invalidates paired device
	if n := cg.RevokeAll(); n != 1 {
		t.Fatalf("expected 1 revoked device, got %d", n)
	}
	rs := httptest.NewRequest(http.MethodGet, "http://192.168.1.50:12345/api/companion/session", nil)
	rs.AddCookie(compCookie)
	ws := httptest.NewRecorder()
	handler.ServeHTTP(ws, rs)
	if ws.Code != http.StatusUnauthorized {
		t.Fatalf("revoked companion cookie: want 401, got %d", ws.Code)
	}
}

func TestExtraSessionFieldsAndForeignCookieIsolationOnLoopback(t *testing.T) {
	const adminHost = "127.0.0.1:43211"
	const compHost = "127.0.0.1:43212"

	ag := websec.NewAdminGuard(adminHost)
	ag.ExtraSessionFields = func() map[string]any {
		return map[string]any{
			"uiPrefs": map[string]any{
				"uiMode":         "pro",
				"theme":          "dark",
				"onboardingDone": true,
			},
			// Attempt to overwrite reserved auth fields MUST be ignored.
			"authenticated": false,
			"csrfToken":     "hijacked",
		}
	}
	cg := websec.NewCompanionGuard()
	cg.ExtraSessionFields = func() map[string]any {
		return map[string]any{
			"defaultLocale": "zh-CN",
			"defaultTheme":  "dark",
			"authenticated": false,
			"csrfToken":     "hijacked",
		}
	}

	adminMux := http.NewServeMux()
	adminMux.HandleFunc("/api/auth/exchange", ag.HandleExchange)
	adminMux.HandleFunc("/api/auth/session", ag.HandleSession)
	adminHandler := ag.Middleware(adminMux)

	compMux := http.NewServeMux()
	compMux.HandleFunc("/api/companion/pair", cg.HandlePair)
	compMux.HandleFunc("/api/companion/session", cg.HandleSession)
	compHandler := cg.Middleware(compMux)

	// 1. Admin exchange & session inject uiPrefs without overwriting reserved auth fields
	tok := ag.MintBootstrapToken()
	req := httptest.NewRequest(http.MethodPost, "http://"+adminHost+"/api/auth/exchange", bytes.NewBufferString(`{"token":"`+tok+`"}`))
	req.Host = adminHost
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	adminHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin exchange failed: %d %s", rec.Code, rec.Body.String())
	}
	var adminEx map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &adminEx)
	if adminEx["authenticated"] != true || adminEx["csrfToken"] == "hijacked" {
		t.Fatalf("reserved admin auth fields must not be overwritten: %+v", adminEx)
	}
	uiPrefs, _ := adminEx["uiPrefs"].(map[string]any)
	if uiPrefs["uiMode"] != "pro" || uiPrefs["theme"] != "dark" || uiPrefs["onboardingDone"] != true {
		t.Fatalf("admin exchange missing uiPrefs: %+v", adminEx)
	}
	adminCookie := rec.Result().Cookies()[0]

	// 2. Companion pair & session inject defaultLocale & defaultTheme without overwriting reserved auth fields
	p := cg.GeneratePairing()
	preq := httptest.NewRequest(http.MethodPost, "http://"+compHost+"/api/companion/pair", bytes.NewBufferString(`{"token":"`+p.QRToken+`"}`))
	preq.Host = compHost
	preq.Header.Set("Content-Type", "application/json")
	prec := httptest.NewRecorder()
	compHandler.ServeHTTP(prec, preq)
	if prec.Code != http.StatusOK {
		t.Fatalf("companion pair failed: %d %s", prec.Code, prec.Body.String())
	}
	var compEx map[string]any
	_ = json.Unmarshal(prec.Body.Bytes(), &compEx)
	if compEx["authenticated"] != true || compEx["csrfToken"] == "hijacked" || compEx["defaultLocale"] != "zh-CN" || compEx["defaultTheme"] != "dark" {
		t.Fatalf("companion pair extra fields mismatch: %+v", compEx)
	}
	compCookie := prec.Result().Cookies()[0]

	// 3. Shared 127.0.0.1 host: AdminGuard strictly ignores mpvhub_comp_prefs & mpvhub_companion
	{
		r := httptest.NewRequest(http.MethodGet, "http://"+adminHost+"/api/auth/session", nil)
		r.Host = adminHost
		r.AddCookie(&http.Cookie{Name: "mpvhub_comp_prefs", Value: "locale=en&theme=light"})  //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		r.AddCookie(&http.Cookie{Name: websec.CompanionCookieName, Value: adminCookie.Value}) //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		w := httptest.NewRecorder()
		adminHandler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("AdminGuard must reject requests with only foreign cookies on 127.0.0.1, got %d", w.Code)
		}
	}
	{
		// When valid mpvhub_admin is present alongside foreign cookies, AdminGuard succeeds & returns uiPrefs
		r := httptest.NewRequest(http.MethodGet, "http://"+adminHost+"/api/auth/session", nil)
		r.Host = adminHost
		r.AddCookie(&http.Cookie{Name: "mpvhub_comp_prefs", Value: "locale=en&theme=light"}) //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		r.AddCookie(compCookie)
		r.AddCookie(adminCookie)
		w := httptest.NewRecorder()
		adminHandler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("AdminGuard should accept valid mpvhub_admin while ignoring foreign cookies, got %d", w.Code)
		}
		var sess map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &sess)
		if m, _ := sess["uiPrefs"].(map[string]any); m["theme"] != "dark" {
			t.Fatalf("AdminGuard /session missing uiPrefs: %+v", sess)
		}
	}

	// 4. Shared 127.0.0.1 host: CompanionGuard strictly ignores mpvhub_comp_prefs & mpvhub_admin
	{
		r := httptest.NewRequest(http.MethodGet, "http://"+compHost+"/api/companion/session", nil)
		r.Host = compHost
		r.AddCookie(&http.Cookie{Name: "mpvhub_comp_prefs", Value: "locale=en&theme=light"}) //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		r.AddCookie(&http.Cookie{Name: websec.AdminCookieName, Value: compCookie.Value})     //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		w := httptest.NewRecorder()
		compHandler.ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("CompanionGuard must reject requests with only foreign cookies on 127.0.0.1, got %d", w.Code)
		}
	}
	{
		// When valid mpvhub_companion is present alongside foreign cookies, CompanionGuard succeeds & returns defaultLocale/defaultTheme
		r := httptest.NewRequest(http.MethodGet, "http://"+compHost+"/api/companion/session", nil)
		r.Host = compHost
		r.AddCookie(&http.Cookie{Name: "mpvhub_comp_prefs", Value: "locale=en&theme=light"}) //nolint:gosec // G124: synthetic test request cookie for loopback HTTP isolation test
		r.AddCookie(adminCookie)
		r.AddCookie(compCookie)
		w := httptest.NewRecorder()
		compHandler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("CompanionGuard should accept valid mpvhub_companion while ignoring foreign cookies, got %d", w.Code)
		}
		var sess map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &sess)
		if sess["defaultLocale"] != "zh-CN" || sess["defaultTheme"] != "dark" {
			t.Fatalf("CompanionGuard /session missing defaultLocale/defaultTheme: %+v", sess)
		}
	}
}

func TestRankLANInterfacesNeverDefaultsVirtualTUNOrCGNAT(t *testing.T) {
	// 1. Clash/sing-box 198.18.x.x as default egress MUST NOT beat real RFC1918 LAN!
	got := websec.RankLANInterfaces([]websec.LANInterface{
		{Name: "Meta", IP: "198.18.0.1"},
		{Name: "Wi-Fi", IP: "192.168.1.50"},
	}, "198.18.0.1")
	if len(got) != 2 {
		t.Fatalf("expected 2 interfaces, got %+v", got)
	}
	if got[0].IP != "192.168.1.50" || !got[0].Default || got[0].Virtual {
		t.Fatalf("expected real RFC1918 Wi-Fi first with Default=true,Virtual=false; got %+v", got[0])
	}
	if got[1].IP != "198.18.0.1" || got[1].Default || !got[1].Virtual {
		t.Fatalf("expected 198.18.0.1 second with Default=false,Virtual=true; got %+v", got[1])
	}

	// 2. Tailscale / CGNAT 100.64.0.0/10 as default egress MUST NOT beat real RFC1918 LAN!
	gotCGNAT := websec.RankLANInterfaces([]websec.LANInterface{
		{Name: "eth0", IP: "100.64.12.34"},
		{Name: "Ethernet", IP: "10.0.0.15"},
	}, "100.64.12.34")
	if len(gotCGNAT) != 2 {
		t.Fatalf("expected 2 interfaces, got %+v", gotCGNAT)
	}
	if gotCGNAT[0].IP != "10.0.0.15" || !gotCGNAT[0].Default || gotCGNAT[0].Virtual {
		t.Fatalf("expected real RFC1918 10.0.0.15 to win Default=true over CGNAT, got %+v", gotCGNAT)
	}
	if gotCGNAT[1].IP != "100.64.12.34" || gotCGNAT[1].Default || !gotCGNAT[1].Virtual {
		t.Fatalf("expected CGNAT 100.64.12.34 marked Virtual=true, Default=false, got %+v", gotCGNAT)
	}

	// 3. Virtual-only machine: neither 198.18 nor 100.64 wins Default=true, both flagged Virtual=true
	gotVirtOnly := websec.RankLANInterfaces([]websec.LANInterface{
		{Name: "utun3", IP: "198.18.0.2"},
		{Name: "tailscale0", IP: "100.100.1.2"},
	}, "198.18.0.2")
	if len(gotVirtOnly) != 2 {
		t.Fatalf("expected 2 virtual interfaces, got %+v", gotVirtOnly)
	}
	for _, item := range gotVirtOnly {
		if item.Default || !item.Virtual {
			t.Fatalf("virtual interface must never get Default=true and must set Virtual=true: %+v", item)
		}
	}

	// 4. Two real RFC1918 interfaces: the OS default egress wins Default=true
	gotTwoLAN := websec.RankLANInterfaces([]websec.LANInterface{
		{Name: "Ethernet", IP: "10.0.0.2"},
		{Name: "Wi-Fi", IP: "192.168.1.88"},
	}, "192.168.1.88")
	if len(gotTwoLAN) != 2 || gotTwoLAN[0].IP != "192.168.1.88" || !gotTwoLAN[0].Default || gotTwoLAN[1].Default {
		t.Fatalf("expected real default egress 192.168.1.88 to win Default=true, got %+v", gotTwoLAN)
	}
}

func TestCompanionGuardOnStatusChangeCallbacks(t *testing.T) {
	cg := websec.NewCompanionGuard()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cg.SetNowFunc(func() time.Time { return now })

	var changes []int
	cg.OnStatusChange = func() {
		// Re-entering guard methods inside OnStatusChange MUST NOT deadlock (proves g.mu released first!)
		_, _ = cg.CurrentPairing()
		changes = append(changes, cg.ActiveDeviceCount())
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/companion/pair", cg.HandlePair)
	mux.HandleFunc("/api/companion/logout", cg.HandleLogout)
	handler := cg.Middleware(mux)

	// 1. 4 wrong codes do NOT fire OnStatusChange; 5th (lockout) DOES fire with 0 active devices
	cg.GeneratePairing()
	for i := 1; i <= 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/pair", bytes.NewBufferString(`{"code":"999999"}`))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if i < 5 && len(changes) != 0 {
			t.Fatalf("OnStatusChange should not fire on attempt #%d before lockout", i)
		}
	}
	if len(changes) != 1 || changes[0] != 0 {
		t.Fatalf("expected 1 OnStatusChange callback on 5-failure lockout (active=0), got %v", changes)
	}

	// 2. Successful HandlePair fires OnStatusChange with active=1
	p := cg.GeneratePairing()
	pairReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/pair", bytes.NewBufferString(`{"token":"`+p.QRToken+`"}`))
	pairReq.Header.Set("Content-Type", "application/json")
	pairRec := httptest.NewRecorder()
	handler.ServeHTTP(pairRec, pairReq)
	if pairRec.Code != http.StatusOK {
		t.Fatalf("expected 200 pair, got %d", pairRec.Code)
	}
	if len(changes) != 2 || changes[1] != 1 {
		t.Fatalf("expected OnStatusChange on successful pair (active=1), got %v", changes)
	}
	var pairBody struct {
		CSRFToken string `json:"csrfToken"`
	}
	_ = json.Unmarshal(pairRec.Body.Bytes(), &pairBody)
	compCookie := pairRec.Result().Cookies()[0]

	// 3. Authenticated HandleLogout fires OnStatusChange with active=0
	outReq := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/logout", nil)
	outReq.AddCookie(compCookie)
	outReq.Header.Set("X-CSRF-Token", pairBody.CSRFToken)
	outRec := httptest.NewRecorder()
	handler.ServeHTTP(outRec, outReq)
	if outRec.Code != http.StatusOK {
		t.Fatalf("expected 200 logout, got %d", outRec.Code)
	}
	if len(changes) != 3 || changes[2] != 0 {
		t.Fatalf("expected OnStatusChange on logout (active=0), got %v", changes)
	}

	// 4. Unauthenticated logout does NOT spuriously fire OnStatusChange
	outReq2 := httptest.NewRequest(http.MethodPost, "http://192.168.1.50:12345/api/companion/logout", nil)
	outRec2 := httptest.NewRecorder()
	handler.ServeHTTP(outRec2, outReq2)
	if len(changes) != 3 {
		t.Fatalf("unauthenticated logout should not fire OnStatusChange, got %v", changes)
	}
}
