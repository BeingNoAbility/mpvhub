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
		rc.AddCookie(&http.Cookie{Name: websec.CompanionCookieName, Value: adminCookie.Value})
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
