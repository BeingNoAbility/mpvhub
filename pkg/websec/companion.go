package websec

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	pairingTTL            = 60 * time.Second
	maxGlobalPairFailures = 5
	companionSessionTTL   = 24 * time.Hour
)

type PairingInfo struct {
	QRToken   string `json:"qrToken"`
	ShortCode string `json:"shortCode"`
	ExpiresAt int64  `json:"expiresAt"`
}

type activePairing struct {
	qrToken        string
	shortCode      string
	expiresAt      time.Time
	globalFailures int
}

type companionSession struct {
	csrfToken string
	epoch     int64
	expiresAt time.Time
}

// CompanionGuard isolates LAN companion sessions with 60s QR / 6-digit pairing codes
// (global 5-failure invalidation), session-bound CSRF recovery, and epoch-based instant revocation.
type CompanionGuard struct {
	nowFunc            func() time.Time
	ExtraSessionFields func() map[string]any
	OnStatusChange     func()

	mu           sync.Mutex
	pairing      *activePairing
	sessionEpoch int64
	sessions     map[string]companionSession
}

func (g *CompanionGuard) notifyStatusChange() {
	if fn := g.OnStatusChange; fn != nil {
		fn()
	}
}

func NewCompanionGuard() *CompanionGuard {
	return &CompanionGuard{
		nowFunc:      time.Now,
		sessionEpoch: 1,
		sessions:     make(map[string]companionSession),
	}
}

func (g *CompanionGuard) SetNowFunc(fn func() time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if fn == nil {
		g.nowFunc = time.Now
	} else {
		g.nowFunc = fn
	}
}

func (g *CompanionGuard) now() time.Time {
	if g.nowFunc != nil {
		return g.nowFunc()
	}
	return time.Now()
}

func randomSixDigits() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "000000"
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// GeneratePairing creates a fresh 60s 128-bit QR token and 6-digit manual code.
func (g *CompanionGuard) GeneratePairing() PairingInfo {
	g.mu.Lock()
	defer g.mu.Unlock()
	exp := g.now().Add(pairingTTL)
	p := &activePairing{
		qrToken:   randomHex(16),
		shortCode: randomSixDigits(),
		expiresAt: exp,
	}
	g.pairing = p
	return PairingInfo{
		QRToken:   p.qrToken,
		ShortCode: p.shortCode,
		ExpiresAt: exp.UnixMilli(),
	}
}

// CurrentPairing returns the active non-expired pairing info if one exists.
func (g *CompanionGuard) CurrentPairing() (PairingInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pairing == nil || g.now().After(g.pairing.expiresAt) {
		g.pairing = nil
		return PairingInfo{}, false
	}
	return PairingInfo{
		QRToken:   g.pairing.qrToken,
		ShortCode: g.pairing.shortCode,
		ExpiresAt: g.pairing.expiresAt.UnixMilli(),
	}, true
}

// RevokeAll immediately invalidates all paired Companion devices and clears active pairing codes.
func (g *CompanionGuard) RevokeAll() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	count := len(g.sessions)
	g.sessionEpoch++
	g.sessions = make(map[string]companionSession)
	g.pairing = nil
	return count
}

func (g *CompanionGuard) ActiveDeviceCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	n := 0
	for k, s := range g.sessions {
		if s.epoch != g.sessionEpoch || now.After(s.expiresAt) {
			delete(g.sessions, k)
			continue
		}
		n++
	}
	return n
}

func isValidIPLiteralHost(rawHost string) bool {
	h := strings.TrimSpace(rawHost)
	if h == "" {
		return false
	}
	host := h
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		host = parsedHost
	} else if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		host = h[1 : len(h)-1]
	}
	return net.ParseIP(host) != nil
}

func validateCompanionOriginAndFetchSite(w http.ResponseWriter, r *http.Request) bool {
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_fetch_site"})
		return false
	}
	if orig := strings.TrimSpace(r.Header.Get("Origin")); orig != "" {
		u, err := url.Parse(orig)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, strings.TrimSpace(r.Host)) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_origin"})
			return false
		}
	}
	return true
}

func (g *CompanionGuard) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		applyBaseSecurityHeaders(w, r)
		if !isValidIPLiteralHost(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_host"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// HandlePair handles POST /api/companion/pair using either QR 128-bit token or 6-digit code.
// Global 5 consecutive failures immediately invalidate the active pairing code.
func (g *CompanionGuard) HandlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !validateCompanionOriginAndFetchSite(w, r) {
		return
	}
	if !isJSONContentType(r) {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported_media_type"})
		return
	}
	var req struct {
		Token string `json:"token"`
		Code  string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_json"})
		return
	}
	tok := strings.TrimSpace(req.Token)
	code := strings.TrimSpace(req.Code)
	if tok == "" && code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing_credentials"})
		return
	}

	g.mu.Lock()
	now := g.now()
	if g.pairing == nil || now.After(g.pairing.expiresAt) {
		g.pairing = nil
		g.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "pairing_expired"})
		return
	}
	matched := false
	if tok != "" && subtle.ConstantTimeCompare([]byte(tok), []byte(g.pairing.qrToken)) == 1 {
		matched = true
	} else if code != "" && subtle.ConstantTimeCompare([]byte(code), []byte(g.pairing.shortCode)) == 1 {
		matched = true
	}
	if !matched {
		g.pairing.globalFailures++
		if g.pairing.globalFailures >= maxGlobalPairFailures {
			g.pairing = nil
			g.mu.Unlock()
			g.notifyStatusChange()
			writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "pairing_invalidated"})
			return
		}
		remaining := maxGlobalPairFailures - g.pairing.globalFailures
		g.mu.Unlock()
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":             "invalid_pairing_code",
			"attemptsRemaining": remaining,
		})
		return
	}

	// Consume single-use pairing code upon successful device pairing.
	g.pairing = nil
	sid := randomHex(32)
	csrf := randomHex(32)
	exp := now.Add(companionSessionTTL)
	g.sessions[sid] = companionSession{
		csrfToken: csrf,
		epoch:     g.sessionEpoch,
		expiresAt: exp,
	}
	g.mu.Unlock()
	g.notifyStatusChange()

	// LAN Companion runs over plain HTTP; explicitly omit Secure flag while enforcing HttpOnly + SameSite=Strict.
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: LAN HTTP companion session intentionally omits Secure while enforcing HttpOnly and SameSite=Strict
		Name:     CompanionCookieName,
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

func (g *CompanionGuard) lookupSession(r *http.Request) (companionSession, string, bool) {
	// Strictly accept ONLY mpvhub_companion; never accept mpvhub_admin.
	c, err := r.Cookie(CompanionCookieName)
	if err != nil || c.Value == "" {
		return companionSession{}, "", false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	sess, ok := g.sessions[c.Value]
	if !ok {
		return companionSession{}, "", false
	}
	if sess.epoch != g.sessionEpoch || now.After(sess.expiresAt) {
		delete(g.sessions, c.Value)
		return companionSession{}, "", false
	}
	return sess, c.Value, true
}

func (g *CompanionGuard) HandleSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_fetch_site"})
		return
	}
	sess, _, ok := g.lookupSession(r)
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

func (g *CompanionGuard) HandleLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method_not_allowed"})
		return
	}
	if !validateCompanionOriginAndFetchSite(w, r) {
		return
	}
	sess, sid, ok := g.lookupSession(r)
	if ok {
		gotCSRF := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
		if gotCSRF == "" || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(sess.csrfToken)) != 1 {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_csrf_token"})
			return
		}
		g.mu.Lock()
		delete(g.sessions, sid)
		g.mu.Unlock()
		g.notifyStatusChange()
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: LAN HTTP companion logout cookie intentionally omits Secure while enforcing HttpOnly and SameSite=Strict
		Name:     CompanionCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (g *CompanionGuard) RequireAuth(next http.HandlerFunc, isWrite bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if isWrite {
			if !validateCompanionOriginAndFetchSite(w, r) {
				return
			}
		} else if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && sfs != "same-origin" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden_fetch_site"})
			return
		}
		sess, _, ok := g.lookupSession(r)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if isWrite {
			if !isJSONContentType(r) {
				writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "unsupported_media_type"})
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
