package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"
)

var (
	prefixRFC1122        = netip.MustParsePrefix("0.0.0.0/8")
	prefixCGNAT          = netip.MustParsePrefix("100.64.0.0/10")
	prefixReservedClassE = netip.MustParsePrefix("240.0.0.0/4")

	// Package-internal DNS resolver hook so unit tests can verify DNS-rebinding defenses deterministically.
	lookupNetIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, network, host)
	}
)

func allowLoopbackForTests() bool {
	return strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK")) == "1"
}

func normalizeRegistryHost(host string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(host), "."))
}

func isHexDigit(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func isNumericIPv4Part(part string) bool {
	if part == "" {
		return false
	}
	if strings.HasPrefix(part, "0x") || strings.HasPrefix(part, "0X") {
		if len(part) == 2 {
			return false
		}
		for i := 2; i < len(part); i++ {
			if !isHexDigit(part[i]) {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(part); i++ {
		if part[i] < '0' || part[i] > '9' {
			return false
		}
	}
	return true
}

// isNonCanonicalIPv4Literal rejects legacy inet_aton IPv4 forms such as 127.1, 127.0.1,
// octal 0177.0.0.1, decimal 2130706433, or hex 0x7f000001 / 0x7f.1.
func isNonCanonicalIPv4Literal(host string) bool {
	h := normalizeRegistryHost(host)
	if h == "" || strings.Contains(h, ":") {
		return false
	}
	if _, err := netip.ParseAddr(h); err == nil {
		return false
	}
	parts := strings.Split(h, ".")
	if len(parts) < 1 || len(parts) > 4 {
		return false
	}
	for _, p := range parts {
		if !isNumericIPv4Part(p) {
			return false
		}
	}
	return true
}

func isLoopbackHostname(host string) bool {
	h := normalizeRegistryHost(host)
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

func isBlockedAddr(addr netip.Addr) bool {
	if addr.Zone() != "" {
		return true
	}
	a := addr.Unmap()
	return a.IsLoopback() ||
		a.IsPrivate() ||
		a.IsLinkLocalUnicast() ||
		a.IsLinkLocalMulticast() ||
		a.IsUnspecified() ||
		a.IsMulticast() ||
		prefixRFC1122.Contains(a) ||
		prefixCGNAT.Contains(a) ||
		prefixReservedClassE.Contains(a)
}

func isDisallowedAddr(addr netip.Addr, allowLoopback, initialIsLoopback bool) bool {
	a := addr.Unmap()
	if allowLoopback && initialIsLoopback && addr.Zone() == "" && a.IsLoopback() {
		return false
	}
	return isBlockedAddr(addr)
}

func isPrivateOrLocalIP(host string) bool {
	h := normalizeRegistryHost(host)
	if h == "" || h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if isNonCanonicalIPv4Literal(h) {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return isBlockedAddr(addr)
	}
	return false
}

// ValidateRegistryURL checks whether a registry/mirror/artifact URL is permitted.
// Production URLs MUST use https:// on non-private hosts. Loopback URLs (including http://127.0.0.1)
// are allowed ONLY when MPVHUB_REGISTRY_ALLOW_LOOPBACK=1 is explicitly set for local testing.
func ValidateRegistryURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("missing host in registry URL: %s", rawURL)
	}
	if isNonCanonicalIPv4Literal(host) {
		return nil, fmt.Errorf("refusing non-canonical IPv4 literal host: %s", host)
	}
	allowLoopback := allowLoopbackForTests()
	if u.Scheme == "https" {
		if isPrivateOrLocalIP(host) && (!allowLoopback || !isLoopbackHostname(host)) {
			return nil, fmt.Errorf("refusing private/local registry URL host: %s", host)
		}
		return u, nil
	}
	if u.Scheme == "http" && allowLoopback && isLoopbackHostname(host) {
		return u, nil
	}
	return nil, fmt.Errorf("refusing insecure or disallowed registry URL scheme: %s", rawURL)
}

type ctxKeyResolvedProxy struct{}

type resolvedProxyMeta struct {
	kind  string // "http" | "socks5"
	proxy *url.URL
	addr  string // canonical host:port for http/https proxy dial verification
}

func proxyDialAddr(u *url.URL) string {
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func validateProxiedTargetHost(ctx context.Context, host string, allowLoopback, initialIsLoopback bool) error {
	h := normalizeRegistryHost(host)
	if h == "" {
		return errors.New("missing target host")
	}
	if isNonCanonicalIPv4Literal(h) {
		return fmt.Errorf("refusing proxied connection to non-canonical IPv4 literal %s", host)
	}
	if isPrivateOrLocalIP(h) && (!allowLoopback || !initialIsLoopback || !isLoopbackHostname(h)) {
		return fmt.Errorf("refusing proxied connection to private/local host %s", host)
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		if isDisallowedAddr(ip, allowLoopback, initialIsLoopback) {
			return fmt.Errorf("refusing proxied connection to disallowed IP %s", ip.String())
		}
		return nil
	}
	// Resolve hostname locally when DNS is reachable to block DNS-rebinding / internal-host bypasses through proxies.
	if ips, err := lookupNetIP(ctx, "ip", h); err == nil {
		for _, ip := range ips {
			if isDisallowedAddr(ip, allowLoopback, initialIsLoopback) {
				return fmt.Errorf("refusing proxied connection to disallowed resolved IP %s for host %s", ip.String(), host)
			}
		}
	}
	return nil
}

type safeRegistryRoundTripper struct {
	tr                *http.Transport
	cfg               NetworkConfig
	allowLoopback     bool
	initialIsLoopback bool
}

func (s *safeRegistryRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if _, err := ValidateRegistryURL(req.URL.String()); err != nil {
		return nil, err
	}
	if !s.allowLoopback || !s.initialIsLoopback {
		if req.URL.Scheme != "https" {
			return nil, fmt.Errorf("refusing non-HTTPS registry request to %s", req.URL.String())
		}
		if isPrivateOrLocalIP(req.URL.Hostname()) {
			return nil, fmt.Errorf("refusing private/local registry request host %s", req.URL.Hostname())
		}
	}
	proxyURL, _, proxyErr := ResolveEffectiveProxy(req.URL, s.cfg)
	if proxyErr != nil {
		return nil, proxyErr
	}
	if proxyURL != nil {
		if err := validateProxiedTargetHost(req.Context(), req.URL.Hostname(), s.allowLoopback, s.initialIsLoopback); err != nil {
			return nil, err
		}
		scheme := strings.ToLower(proxyURL.Scheme)
		pCopy := *proxyURL
		switch scheme {
		case "socks5", "socks5h":
			ctx := context.WithValue(req.Context(), ctxKeyResolvedProxy{}, resolvedProxyMeta{
				kind:  "socks5",
				proxy: &pCopy,
			})
			return s.tr.RoundTrip(req.Clone(ctx))
		case "http", "https":
			ctx := context.WithValue(req.Context(), ctxKeyResolvedProxy{}, resolvedProxyMeta{
				kind:  "http",
				proxy: &pCopy,
				addr:  proxyDialAddr(&pCopy),
			})
			return s.tr.RoundTrip(req.Clone(ctx))
		default:
			return nil, fmt.Errorf("unsupported proxy scheme %q", proxyURL.Scheme)
		}
	}
	return s.tr.RoundTrip(req)
}

func safeDirectDial(ctx context.Context, dialer *net.Dialer, network, addr string, allowLoopback, initialIsLoopback bool) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if isNonCanonicalIPv4Literal(host) {
		return nil, fmt.Errorf("refusing connection to non-canonical IPv4 literal %s", host)
	}
	ips, err := lookupNetIP(ctx, "ip", normalizeRegistryHost(host))
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, fmt.Errorf("no IP addresses resolved for %s", host)
	}
	for _, ip := range ips {
		if isDisallowedAddr(ip, allowLoopback, initialIsLoopback) {
			return nil, fmt.Errorf("refusing connection to disallowed resolved IP %s for host %s", ip.String(), host)
		}
	}
	var lastErr error
	for _, ip := range ips {
		conn, derr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if derr == nil {
			return conn, nil
		}
		lastErr = derr
	}
	return nil, lastErr
}

func resolveTransportProxy(req *http.Request, cfg NetworkConfig) (*url.URL, error) {
	if meta, ok := req.Context().Value(ctxKeyResolvedProxy{}).(resolvedProxyMeta); ok {
		if meta.kind == "http" {
			return meta.proxy, nil
		}
		return nil, nil
	}
	pURL, _, pErr := ResolveEffectiveProxy(req.URL, cfg)
	if pErr != nil || pURL == nil {
		return nil, pErr
	}
	scheme := strings.ToLower(pURL.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		return nil, nil
	}
	return pURL, nil
}

func checkSafeRedirect(req *http.Request, via []*http.Request, allowLoopback, initialIsLoopback bool) error {
	if len(via) >= 5 {
		return errors.New("too many redirects (max 5)")
	}
	if _, err := ValidateRegistryURL(req.URL.String()); err != nil {
		return err
	}
	if isNonCanonicalIPv4Literal(req.URL.Hostname()) {
		return fmt.Errorf("refusing redirect to non-canonical IPv4 literal %s", req.URL.Hostname())
	}
	if !allowLoopback || !initialIsLoopback {
		if req.URL.Scheme != "https" {
			return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL.String())
		}
		if isPrivateOrLocalIP(req.URL.Hostname()) {
			return fmt.Errorf("refusing redirect to private/loopback host %s", req.URL.Hostname())
		}
	}
	return nil
}

func newSafeHTTPClient(initialURL *url.URL, timeout time.Duration) *http.Client {
	return newSafeHTTPClientWithConfig(initialURL, timeout, GetNetworkConfig())
}

func newSafeHTTPClientWithConfig(initialURL *url.URL, timeout time.Duration, cfg NetworkConfig) *http.Client {
	allowLoopback := allowLoopbackForTests()
	initialIsLoopback := initialURL != nil && isLoopbackHostname(initialURL.Hostname())
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}

	tr := &http.Transport{
		DisableKeepAlives: true,
		Proxy: func(req *http.Request) (*url.URL, error) {
			return resolveTransportProxy(req, cfg)
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if meta, ok := ctx.Value(ctxKeyResolvedProxy{}).(resolvedProxyMeta); ok {
				if meta.kind == "socks5" {
					return dialSOCKS5(ctx, meta.proxy, addr)
				}
				if meta.kind == "http" && strings.EqualFold(addr, meta.addr) {
					return dialer.DialContext(ctx, network, addr)
				}
			}
			return safeDirectDial(ctx, dialer, network, addr, allowLoopback, initialIsLoopback)
		},
	}

	return &http.Client{
		Timeout: timeout,
		Transport: &safeRegistryRoundTripper{
			tr:                tr,
			cfg:               cfg,
			allowLoopback:     allowLoopback,
			initialIsLoopback: initialIsLoopback,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return checkSafeRedirect(req, via, allowLoopback, initialIsLoopback)
		},
	}
}

func fetchRawResource(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	u, err := ValidateRegistryURL(rawURL)
	if err != nil {
		return nil, err
	}
	client := newSafeHTTPClient(u, 15*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxBytes)
	}
	return data, nil
}

// downloadToFileStream streams an artifact directly to disk with hard byte caps (avoiding 128 MiB RAM spikes).
func downloadToFileStream(ctx context.Context, rawURL, dstFile string, maxBytes int64) error {
	u, err := ValidateRegistryURL(rawURL)
	if err != nil {
		return err
	}
	client := newSafeHTTPClient(u, 60*time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	f, err := os.OpenFile(dstFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // G304: dstFile is staging download path inside temporary directory
	if err != nil {
		return err
	}
	n, cerr := io.Copy(f, io.LimitReader(resp.Body, maxBytes+1))
	closeErr := f.Close()
	if cerr != nil {
		_ = os.Remove(dstFile)
		return cerr
	}
	if closeErr != nil {
		_ = os.Remove(dstFile)
		return closeErr
	}
	if n > maxBytes {
		_ = os.Remove(dstFile)
		return fmt.Errorf("artifact exceeds %d bytes", maxBytes)
	}
	return nil
}

func collectSourceBaseURLs(source TapConfig) []string {
	var rawBases []string
	if t := strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"); t != "" {
		rawBases = append(rawBases, t)
	}
	for _, m := range source.Mirrors {
		if t := strings.TrimRight(strings.TrimSpace(m), "/"); t != "" {
			rawBases = append(rawBases, t)
		}
	}
	return rawBases
}

// expandMirrorBases prioritizes mirrored GitHub origins when githubMirror is configured so slow/blocked direct origins don't stall.
func expandMirrorBases(rawBases []string, mirrorPrefix string) []string {
	var bases []string
	seen := make(map[string]bool, len(rawBases)*2)
	appendUnique := func(u string) {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u != "" && !seen[u] {
			seen[u] = true
			bases = append(bases, u)
		}
	}
	if mirrorPrefix != "" {
		for _, b := range rawBases {
			if mirrored := RewriteWithGithubMirror(b, mirrorPrefix); mirrored != "" {
				appendUnique(mirrored)
			}
		}
	}
	for _, b := range rawBases {
		appendUnique(b)
	}
	return bases
}

func advanceStateSerial(state *RegistryState, sourceID string, serial int64) {
	if state == nil {
		return
	}
	if state.MaxSerialBySource == nil {
		state.MaxSerialBySource = make(map[string]int64)
	}
	if serial > state.MaxSerialBySource[sourceID] {
		state.MaxSerialBySource[sourceID] = serial
	}
}

func fetchAndVerifyFromBase(ctx context.Context, base string, source TapConfig, lastMax int64, now time.Time) (VerifyResult, []byte, []byte, bool, error) {
	sigRaw, serr := fetchRawResource(ctx, base+"/index.v1.sig.json", 256*1024)
	if serr != nil {
		return VerifyResult{}, nil, nil, false, serr
	}
	var env SignatureEnvelope
	if jerr := json.Unmarshal(sigRaw, &env); jerr != nil {
		return VerifyResult{}, nil, nil, false, fmt.Errorf("invalid index.v1.sig.json: %w", jerr)
	}
	gzRaw, gerr := fetchRawResource(ctx, base+"/index.v1.json.gz", MaxIndexUncompressedBytes)
	if gerr != nil {
		return VerifyResult{}, nil, nil, false, gerr
	}
	vr, verr := VerifyIndexBytes(gzRaw, env, source.PublicKeys, lastMax, now, source.AllowUnsigned)
	if verr != nil {
		return VerifyResult{}, nil, nil, true, verr
	}
	vr.MirrorUsed = base
	return vr, gzRaw, sigRaw, false, nil
}

// FetchSignedIndex fetches index.v1.sig.json + index.v1.json.gz with signed disk cache (15m soft TTL),
// mirror & GitHub-mirror fallback, Ed25519 verification, and anti-rollback serial advancement.
func FetchSignedIndex(ctx context.Context, source TapConfig, state *RegistryState, now time.Time) (VerifyResult, error) {
	return FetchSignedIndexWithOptions(ctx, source, state, now, FetchOptions{})
}

// FetchSignedIndexWithOptions performs a signed index fetch with explicit cache control.
func FetchSignedIndexWithOptions(ctx context.Context, source TapConfig, state *RegistryState, now time.Time, opts FetchOptions) (VerifyResult, error) {
	rawBases := collectSourceBaseURLs(source)
	if len(rawBases) == 0 {
		return VerifyResult{}, errors.New("registry source has no URLs")
	}

	var lastMax int64
	if state != nil && state.MaxSerialBySource != nil {
		if state.MaxSerialBySource[corruptStateSentinelKey] != 0 {
			return VerifyResult{}, fmt.Errorf("%w: %w", ErrIndexRollback, ErrRegistryStateCorrupt)
		}
		lastMax = state.MaxSerialBySource[source.ID]
	}

	// Zero-trust signed disk cache lookup (ALWAYS re-runs full VerifyIndexBytes!).
	cachedVR, _, cacheFresh, hasCache := ReadCachedSignedIndex(source, lastMax, now)
	if hasCache && cacheFresh && !opts.ForceRefresh {
		return cachedVR, nil
	}
	if opts.CacheOnly {
		if hasCache {
			cachedVR.StaleCache = !cacheFresh
			return cachedVR, nil
		}
		return VerifyResult{}, errors.New("signed registry index not cached locally")
	}

	bases := expandMirrorBases(rawBases, GetNetworkConfig().GithubMirror)
	var lastErr, securityErr error
	var expiredFallback *VerifyResult
	for _, base := range bases {
		vr, gzRaw, sigRaw, verifyFailed, err := fetchAndVerifyFromBase(ctx, base, source, lastMax, now)
		if err != nil {
			if verifyFailed && IsSecurityError(err) && securityErr == nil {
				securityErr = err
			}
			lastErr = err
			continue
		}
		if vr.Expired {
			if expiredFallback == nil || vr.Envelope.Serial > expiredFallback.Envelope.Serial {
				cp := vr
				expiredFallback = &cp
			}
			continue
		}
		advanceStateSerial(state, source.ID, vr.Envelope.Serial)
		_ = WriteCachedSignedIndex(source, gzRaw, sigRaw, base, now)
		vr.CachedAt = now.Unix()
		return vr, nil
	}
	if expiredFallback != nil {
		advanceStateSerial(state, source.ID, expiredFallback.Envelope.Serial)
		return *expiredFallback, nil
	}
	if securityErr != nil {
		return VerifyResult{}, securityErr
	}
	// Offline / transient network error resilience: serve verified non-expired stale cache rather than dropping to PreviewOnly!
	if hasCache && !cachedVR.Expired {
		cachedVR.StaleCache = true
		return cachedVR, nil
	}
	if lastErr == nil {
		lastErr = errors.New("failed to fetch signed registry index")
	}
	return VerifyResult{}, lastErr
}
