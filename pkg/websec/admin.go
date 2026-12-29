package websec

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	AdminCookieName     = "mpvhub_admin"
	CompanionCookieName = "mpvhub_companion"

	StrictCSPHeader = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data:; object-src 'none'; frame-ancestors 'none'"

	bootstrapTokenTTL = 30 * time.Second
	maxBootstrapQueue = 8
	adminSessionTTL   = 12 * time.Hour
)

type bootstrapEntry struct {
	token     string
	expiresAt time.Time
}

type adminSession struct {
	csrfToken string
	expiresAt time.Time
}

// AdminGuard enforces localhost-only anti-DNS-Rebinding, strict CSP, zero CORS,
// single-use URL fragment #token bootstrap exchange, F5 session recovery, and CSRF checks.
type AdminGuard struct {
	expectedHostPort   string
	nowFunc            func() time.Time
	ExtraSessionFields func() map[string]any

	mu        sync.Mutex
	bootstrap []bootstrapEntry
	sessions  map[string]adminSession
}

func NewAdminGuard(expectedHostPort string) *AdminGuard {
	return &AdminGuard{
		expectedHostPort: expectedHostPort,
		nowFunc:          time.Now,
		sessions:         make(map[string]adminSession),
	}
}

func (g *AdminGuard) SetNowFunc(fn func() time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if fn == nil {
		g.nowFunc = time.Now
	} else {
		g.nowFunc = fn
	}
}

func (g *AdminGuard) now() time.Time {
	if g.nowFunc != nil {
		return g.nowFunc()
	}
	return time.Now()
}

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func isJSONContentType(r *http.Request) bool {
	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	if ct == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return false
	}
	return strings.EqualFold(mediaType, "application/json")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func applyBaseSecurityHeaders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", StrictCSPHeader)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
	}
}

// MintBootstrapToken issues a single-use 256-bit token (30s TTL) delivered via #token=.
func (g *AdminGuard) MintBootstrapToken() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	g.pruneBootstrapLocked(now)
	tok := randomHex(32)
	g.bootstrap = append(g.bootstrap, bootstrapEntry{
		token:     tok,
		expiresAt: now.Add(bootstrapTokenTTL),
	})
	if len(g.bootstrap) > maxBootstrapQueue {
		g.bootstrap = g.bootstrap[len(g.bootstrap)-maxBootstrapQueue:]
	}
	return tok
}

func (g *AdminGuard) BootstrapURL(token string) string {
	return "http://" + g.expectedHostPort + "/#token=" + token
}

func (g *AdminGuard) pruneBootstrapLocked(now time.Time) {
	kept := g.bootstrap[:0]
	for _, b := range g.bootstrap {
		if now.Before(b.expiresAt) {
			kept = append(kept, b)
		}
	}
	g.bootstrap = kept
}

func (g *AdminGuard) consumeBootstrap(token string) bool {
	if token == "" {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	g.pruneBootstrapLocked(now)
	for i, entry := range g.bootstrap {
		if subtle.ConstantTimeCompare([]byte(entry.token), []byte(token)) == 1 {
			g.bootstrap = append(g.bootstrap[:i], g.bootstrap[i+1:]...)
			return true
		}
	}
	return false
}

func (g *AdminGuard) expectedOrigin() string {
	return "http://" + g.expectedHostPort
}

func (g *AdminGuard) checkSameOriginHeaders(r *http.Request, requireOrigin bool) bool {
	sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))
	if sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin != "" {
		return origin == g.expectedOrigin()
	}
	return !requireOrigin
}

// Middleware enforces exact Host == 127.0.0.1:<port> (rejecting localhost & DNS rebinding)
// and attaches strict CSP and zero-CORS security headers to all responses.
func (g *AdminGuard) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		applyBaseSecurityHeaders(w, r)
		if r.Host != g.expectedHostPort {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_host"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HandleExchange handles POST /api/auth/exchange, consuming a single-use #token and issuing
// an HttpOnly SameSite=Strict session cookie plus a session-bound CSRF token.
func (g *AdminGuard) HandleExchange(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !isJSONContentType(r) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported_media_type"})
		return
	}
	if !g.checkSameOriginHeaders(r, false) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_origin"})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	if !g.consumeBootstrap(strings.TrimSpace(req.Token)) {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_or_expired_token"})
		return
	}

	sid := randomHex(32)
	csrf := randomHex(32)
	exp := g.now().Add(adminSessionTTL)
	g.mu.Lock()
	g.sessions[sid] = adminSession{csrfToken: csrf, expiresAt: exp}
	g.mu.Unlock()

	// Loopback Admin runs over plain HTTP; explicitly omit Secure while enforcing HttpOnly + SameSite=Strict.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: loopback HTTP admin session intentionally omits Secure while enforcing HttpOnly and SameSite=Strict
		Name:     AdminCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	resp := map[string]any{
		"authenticated": true,
		"csrfToken":     csrf,
		"expiresAt":     exp.UnixMilli(),
	}
	if fn := g.ExtraSessionFields; fn != nil {
		for k, v := range fn() {
			if k == "authenticated" || k == "csrfToken" || k == "expiresAt" {
				continue
			}
			resp[k] = v
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (g *AdminGuard) lookupSession(r *http.Request) (adminSession, bool) {
	// Strictly accept ONLY mpvhub_admin; never accept mpvhub_companion (cross-port isolation).
	c, err := r.Cookie(AdminCookieName)
	if err != nil || c.Value == "" {
		return adminSession{}, false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	sess, ok := g.sessions[c.Value]
	if !ok {
		return adminSession{}, false
	}
	if now.After(sess.expiresAt) {
		delete(g.sessions, c.Value)
		return adminSession{}, false
	}
	return sess, true
}

// HandleSession handles GET /api/auth/session so F5 refresh or duplicated tabs cleanly
// recover the session-bound CSRF token without needing the consumed #token.
func (g *AdminGuard) HandleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_fetch_site"})
		return
	}
	sess, ok := g.lookupSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	resp := map[string]any{
		"authenticated": true,
		"csrfToken":     sess.csrfToken,
		"expiresAt":     sess.expiresAt.UnixMilli(),
	}
	if fn := g.ExtraSessionFields; fn != nil {
		for k, v := range fn() {
			if k == "authenticated" || k == "csrfToken" || k == "expiresAt" {
				continue
			}
			resp[k] = v
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// RequireAuth protects Admin API and SSE routes.
// For write routes (POST/PUT/PATCH/DELETE), enforces Cookie + application/json + X-CSRF-Token + Origin/Sec-Fetch-Site.
func (g *AdminGuard) RequireAuth(next http.HandlerFunc, isWrite bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_fetch_site"})
			return
		}
		sess, ok := g.lookupSession(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if isWrite {
			if !isJSONContentType(r) {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported_media_type"})
				return
			}
			if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" && origin != g.expectedOrigin() {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_origin"})
				return
			}
			gotCSRF := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
			if gotCSRF == "" || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(sess.csrfToken)) != 1 {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_csrf_token"})
				return
			}
		}
		next(w, r)
	}
}
