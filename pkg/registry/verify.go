package registry

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BeingNoAbility/mpvhub/pkg/mpvconf"
)

var stateMu sync.Mutex

var (
	ErrIndexRollback        = errors.New("registry index serial rollback detected")
	ErrIndexSignature       = errors.New("registry index Ed25519 signature verification failed")
	ErrIndexGzipBomb        = errors.New("registry index exceeds 16 MiB uncompressed limit")
	ErrIndexDigestInvalid   = errors.New("registry index sha256 or size mismatch")
	ErrRegistryStateCorrupt = errors.New("registry-state.json is corrupted")

	prefixRFC1122        = netip.MustParsePrefix("0.0.0.0/8")
	prefixCGNAT          = netip.MustParsePrefix("100.64.0.0/10")
	prefixReservedClassE = netip.MustParsePrefix("240.0.0.0/4")

	// Package-internal DNS resolver hook so unit tests can verify DNS-rebinding defenses deterministically.
	lookupNetIP = func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, network, host)
	}
)

const (
	// MaxIndexClockSkewSeconds caps how far in the future env.GeneratedAt may be relative to local clock.
	MaxIndexClockSkewSeconds = 24 * 3600
	corruptStateSentinelKey  = "\x00corrupt-registry-state"
)

// SignerKey holds a private key for offline/CI index signing.
type SignerKey struct {
	KeyID      string
	PrivateKey ed25519.PrivateKey
}

// VerifyResult contains the verified RegistryIndex plus freeze/expiry and cache metadata.
type VerifyResult struct {
	Index         RegistryIndex     `json:"index"`
	Envelope      SignatureEnvelope `json:"envelope"`
	VerifiedKeyID string            `json:"verifiedKeyId,omitempty"`
	Unsigned      bool              `json:"unsigned,omitempty"`
	Expired       bool              `json:"expired"` // anti-freeze alert when now > expiresAt
	MirrorUsed    string            `json:"mirrorUsed,omitempty"`
	FreezeWarning string            `json:"freezeWarning,omitempty"`
	FromCache     bool              `json:"fromCache,omitempty"`
	StaleCache    bool              `json:"staleCache,omitempty"`
	CachedAt      int64             `json:"cachedAt,omitempty"`
}

// FetchOptions controls optional registry index fetch behavior (such as bypassing soft disk cache or staying offline).
type FetchOptions struct {
	ForceRefresh bool
	CacheOnly    bool
}

// SignIndex creates a detached SignatureEnvelope covering canonical uncompressed index.v1.json.
func SignIndex(canonicalJSON []byte, serial int64, generatedAt, expiresAt time.Time, signers []SignerKey) (SignatureEnvelope, error) {
	if len(signers) == 0 {
		return SignatureEnvelope{}, errors.New("at least one signer key is required")
	}
	sum := sha256.Sum256(canonicalJSON)
	env := SignatureEnvelope{
		FormatVersion: 1,
		IndexSHA256:   hex.EncodeToString(sum[:]),
		IndexSize:     int64(len(canonicalJSON)),
		Serial:        serial,
		GeneratedAt:   generatedAt.Unix(),
		ExpiresAt:     expiresAt.Unix(),
	}
	payload := env.CanonicalSignPayload()
	for _, s := range signers {
		if len(s.PrivateKey) != ed25519.PrivateKeySize {
			return SignatureEnvelope{}, fmt.Errorf("invalid ed25519 private key size for %s", s.KeyID)
		}
		sig := ed25519.Sign(s.PrivateKey, payload)
		env.Signatures = append(env.Signatures, SignatureEntry{
			KeyID: s.KeyID,
			Sig:   hex.EncodeToString(sig),
		})
	}
	return env, nil
}

// VerifyIndexBytes verifies gzip size limits, canonical JSON sha256, anti-rollback serial,
// Ed25519 signatures (with key rotation & revocation), and anti-freeze expiresAt.
func VerifyIndexBytes(
	indexGzBytes []byte,
	env SignatureEnvelope,
	trustedKeys []TrustedKey,
	lastMaxSerial int64,
	now time.Time,
	allowUnsigned bool,
) (VerifyResult, error) {
	if env.FormatVersion != 1 {
		return VerifyResult{}, fmt.Errorf("unsupported signature envelope version %d", env.FormatVersion)
	}
	if env.Serial < 1 {
		return VerifyResult{}, fmt.Errorf("invalid registry index serial %d (must be >= 1)", env.Serial)
	}
	if env.ExpiresAt <= 0 || env.GeneratedAt <= 0 || env.ExpiresAt <= env.GeneratedAt {
		return VerifyResult{}, fmt.Errorf("invalid signature envelope timestamps (generatedAt=%d expiresAt=%d)", env.GeneratedAt, env.ExpiresAt)
	}
	if env.GeneratedAt > now.Unix()+MaxIndexClockSkewSeconds {
		return VerifyResult{}, fmt.Errorf("%w: signature envelope generatedAt %d exceeds max 24h future clock skew (now=%d)", ErrIndexValidation, env.GeneratedAt, now.Unix())
	}
	if env.ExpiresAt-env.GeneratedAt > MaxIndexTTLDays*24*3600 {
		return VerifyResult{}, fmt.Errorf("signature envelope TTL exceeds %d days", MaxIndexTTLDays)
	}
	if env.Serial < lastMaxSerial {
		return VerifyResult{}, fmt.Errorf("%w: got serial %d < max seen %d", ErrIndexRollback, env.Serial, lastMaxSerial)
	}

	verifiedKeyID := ""
	if !allowUnsigned {
		keyByID := make(map[string]TrustedKey, len(trustedKeys))
		for _, k := range trustedKeys {
			keyByID[k.KeyID] = k
		}
		payload := env.CanonicalSignPayload()
		for _, se := range env.Signatures {
			tk, ok := keyByID[se.KeyID]
			if !ok || tk.Revoked {
				continue
			}
			if tk.NotAfter > 0 && now.Unix() > tk.NotAfter {
				continue
			}
			pubBytes, perr := hex.DecodeString(strings.TrimSpace(tk.PublicKeyHex))
			sigBytes, serr := hex.DecodeString(strings.TrimSpace(se.Sig))
			if perr != nil || serr != nil || len(pubBytes) != ed25519.PublicKeySize || len(sigBytes) != ed25519.SignatureSize {
				continue
			}
			if ed25519.Verify(ed25519.PublicKey(pubBytes), payload, sigBytes) {
				verifiedKeyID = tk.KeyID
				break
			}
		}
		if verifiedKeyID == "" {
			return VerifyResult{}, ErrIndexSignature
		}
	}

	// Stream-decompress with hard 16 MiB cap to defeat gzip bombs.
	gzr, err := gzip.NewReader(bytes.NewReader(indexGzBytes))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("open gzip index: %w", err)
	}
	defer gzr.Close()
	rawJSON, err := io.ReadAll(io.LimitReader(gzr, MaxIndexUncompressedBytes+1))
	if err != nil {
		return VerifyResult{}, fmt.Errorf("decompress index: %w", err)
	}
	if int64(len(rawJSON)) > MaxIndexUncompressedBytes {
		return VerifyResult{}, ErrIndexGzipBomb
	}

	sum := sha256.Sum256(rawJSON)
	gotHex := hex.EncodeToString(sum[:])
	if !strings.EqualFold(gotHex, strings.TrimSpace(env.IndexSHA256)) || int64(len(rawJSON)) != env.IndexSize {
		return VerifyResult{}, fmt.Errorf("%w: sha256=%s size=%d", ErrIndexDigestInvalid, gotHex, len(rawJSON))
	}

	var idx RegistryIndex
	if err := json.Unmarshal(rawJSON, &idx); err != nil {
		return VerifyResult{}, fmt.Errorf("decode index.v1.json: %w", err)
	}
	if idx.FormatVersion != 1 {
		return VerifyResult{}, fmt.Errorf("unsupported registry index formatVersion %d (please upgrade mpvhub)", idx.FormatVersion)
	}
	if idx.Serial != env.Serial {
		return VerifyResult{}, fmt.Errorf("index serial %d mismatches envelope serial %d", idx.Serial, env.Serial)
	}
	if idx.GeneratedAt != env.GeneratedAt {
		return VerifyResult{}, fmt.Errorf("%w: index generatedAt %d mismatches envelope generatedAt %d", ErrIndexValidation, idx.GeneratedAt, env.GeneratedAt)
	}
	if err := ValidateIndex(idx); err != nil {
		return VerifyResult{}, err
	}

	res := VerifyResult{
		Index:         idx,
		Envelope:      env,
		VerifiedKeyID: verifiedKeyID,
		Unsigned:      allowUnsigned && verifiedKeyID == "",
	}
	if env.ExpiresAt > 0 && now.Unix() > env.ExpiresAt {
		res.Expired = true
		res.FreezeWarning = fmt.Sprintf("索引签名已于 %s 过期（防冻结保护已禁止自动安装/升级，请切换镜像源或刷新）。", time.Unix(env.ExpiresAt, 0).Format(time.RFC3339))
	}
	return res, nil
}

// RegistryStatePath returns ~~/.mpvhub/registry-state.json.
func RegistryStatePath(mpvConfigDir string) string {
	return filepath.Join(mpvConfigDir, ".mpvhub", "registry-state.json")
}

// globalRegistryStatePath returns the machine-level anti-rollback state file next to settings.json
// so switching between portable and standard mpv config directories never resets maxSerial.
func globalRegistryStatePath() string {
	if override := strings.TrimSpace(os.Getenv("MPVHUB_SETTINGS_PATH")); override != "" {
		return filepath.Join(filepath.Dir(filepath.Clean(override)), "registry-state.json")
	}
	if strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK")) == "1" {
		// Isolate loopback test runs from the host's real UserConfigDir unless MPVHUB_SETTINGS_PATH is set.
		return ""
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "mpvhub", "registry-state.json")
}

func loadStateFromFileUnlocked(p string) (RegistryState, error) {
	st := RegistryState{MaxSerialBySource: make(map[string]int64)}
	if p == "" {
		return st, nil
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, fmt.Errorf("read registry state %s: %w", p, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return st, nil
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return RegistryState{}, fmt.Errorf("%w (%s): %v", ErrRegistryStateCorrupt, p, err)
	}
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	return st, nil
}

func saveStateToFileUnlocked(p string, st RegistryState) error {
	if p == "" {
		return nil
	}
	if st.MaxSerialBySource != nil && st.MaxSerialBySource[corruptStateSentinelKey] != 0 {
		return ErrRegistryStateCorrupt
	}
	if st.MaxSerialBySource == nil {
		st.MaxSerialBySource = make(map[string]int64)
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	_, err = mpvconf.AtomicWriteFile(p, append(raw, '\n'))
	return err
}

func loadRegistryStateUnlocked(mpvConfigDir string) (RegistryState, error) {
	globalSt, gerr := loadStateFromFileUnlocked(globalRegistryStatePath())
	if gerr != nil {
		return RegistryState{}, gerr
	}
	localSt := RegistryState{MaxSerialBySource: make(map[string]int64)}
	if mpvConfigDir != "" {
		var lerr error
		localSt, lerr = loadStateFromFileUnlocked(RegistryStatePath(mpvConfigDir))
		if lerr != nil {
			return RegistryState{}, lerr
		}
	}
	merged := RegistryState{
		MaxSerialBySource: make(map[string]int64),
		Taps:              append([]TapConfig(nil), localSt.Taps...),
	}
	for k, v := range globalSt.MaxSerialBySource {
		merged.MaxSerialBySource[k] = v
	}
	for k, v := range localSt.MaxSerialBySource {
		if v > merged.MaxSerialBySource[k] {
			merged.MaxSerialBySource[k] = v
		}
	}
	if len(merged.Taps) == 0 && len(globalSt.Taps) > 0 {
		merged.Taps = append([]TapConfig(nil), globalSt.Taps...)
	}
	return merged, nil
}

func saveRegistryStateUnlocked(mpvConfigDir string, st RegistryState) error {
	if st.MaxSerialBySource != nil && st.MaxSerialBySource[corruptStateSentinelKey] != 0 {
		return ErrRegistryStateCorrupt
	}
	var firstErr error
	if mpvConfigDir != "" {
		if err := saveStateToFileUnlocked(RegistryStatePath(mpvConfigDir), st); err != nil {
			firstErr = err
		}
	}
	if gp := globalRegistryStatePath(); gp != "" {
		if err := saveStateToFileUnlocked(gp, st); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if mpvConfigDir == "" && globalRegistryStatePath() == "" {
		return errors.New("empty mpvConfigDir")
	}
	return firstErr
}

// LoadRegistryStateStrict loads and merges anti-rollback state, failing closed with
// ErrRegistryStateCorrupt when a non-empty registry-state.json cannot be parsed.
func LoadRegistryStateStrict(mpvConfigDir string) (RegistryState, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	return loadRegistryStateUnlocked(mpvConfigDir)
}

// LoadRegistryState loads merged anti-rollback state. If a non-empty registry-state.json is
// corrupted, it fails closed (never silently resetting MaxSerialBySource to 0) by returning a
// poisoned sentinel state that blocks FetchSignedIndexWithOptions and SaveRegistryState.
func LoadRegistryState(mpvConfigDir string) RegistryState {
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return RegistryState{
			MaxSerialBySource: map[string]int64{
				corruptStateSentinelKey: math.MaxInt64,
				"official":              math.MaxInt64,
			},
		}
	}
	return st
}

func SaveRegistryState(mpvConfigDir string, st RegistryState) error {
	stateMu.Lock()
	defer stateMu.Unlock()
	return saveRegistryStateUnlocked(mpvConfigDir, st)
}

// BumpMaxSerial atomically advances MaxSerialBySource[sourceID] under stateMu across both
// the active mpvConfigDir and global UserConfigDir so switching config dirs never allows rollback.
func BumpMaxSerial(mpvConfigDir, sourceID string, serial int64) error {
	if sourceID == "" || serial <= 0 {
		return nil
	}
	if mpvConfigDir == "" && globalRegistryStatePath() == "" {
		return nil
	}
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return err
	}
	if serial <= st.MaxSerialBySource[sourceID] {
		return nil
	}
	st.MaxSerialBySource[sourceID] = serial
	return saveRegistryStateUnlocked(mpvConfigDir, st)
}

// MutateRegistryState performs an atomic read-modify-write on registry-state.json under stateMu.
func MutateRegistryState(mpvConfigDir string, fn func(*RegistryState) error) (RegistryState, error) {
	stateMu.Lock()
	defer stateMu.Unlock()
	st, err := loadRegistryStateUnlocked(mpvConfigDir)
	if err != nil {
		return st, err
	}
	if err := fn(&st); err != nil {
		return st, err
	}
	if err := saveRegistryStateUnlocked(mpvConfigDir, st); err != nil {
		return st, err
	}
	return st, nil
}

func allowLoopbackForTests() bool {
	return strings.TrimSpace(os.Getenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK")) == "1"
}

func normalizeRegistryHost(host string) string {
	return strings.ToLower(strings.TrimRight(strings.TrimSpace(host), "."))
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
			c := part[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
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
		if isPrivateOrLocalIP(host) && !(allowLoopback && isLoopbackHostname(host)) {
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
	if isPrivateOrLocalIP(h) && !(allowLoopback && initialIsLoopback && isLoopbackHostname(h)) {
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
	if !(s.allowLoopback && s.initialIsLoopback) {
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

func newSafeHTTPClient(initialURL *url.URL, timeout time.Duration) *http.Client {
	return newSafeHTTPClientWithConfig(initialURL, timeout, GetNetworkConfig())
}

func newSafeHTTPClientWithConfig(initialURL *url.URL, timeout time.Duration, cfg NetworkConfig) *http.Client {
	allowLoopback := allowLoopbackForTests()
	initialIsLoopback := initialURL != nil && isLoopbackHostname(initialURL.Hostname())
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}

	safeDirectDial := func(ctx context.Context, network, addr string) (net.Conn, error) {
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

	tr := &http.Transport{
		DisableKeepAlives: true,
		Proxy: func(req *http.Request) (*url.URL, error) {
			if meta, ok := req.Context().Value(ctxKeyResolvedProxy{}).(resolvedProxyMeta); ok {
				if meta.kind == "http" {
					return meta.proxy, nil
				}
				return nil, nil
			}
			pURL, _, pErr := ResolveEffectiveProxy(req.URL, cfg)
			if pErr != nil {
				return nil, pErr
			}
			if pURL == nil {
				return nil, nil
			}
			scheme := strings.ToLower(pURL.Scheme)
			if scheme == "socks5" || scheme == "socks5h" {
				return nil, nil
			}
			return pURL, nil
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if meta, ok := ctx.Value(ctxKeyResolvedProxy{}).(resolvedProxyMeta); ok {
				switch meta.kind {
				case "socks5":
					return dialSOCKS5(ctx, meta.proxy, addr)
				case "http":
					if strings.EqualFold(addr, meta.addr) {
						return dialer.DialContext(ctx, network, addr)
					}
				}
			}
			return safeDirectDial(ctx, network, addr)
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
			if len(via) >= 5 {
				return errors.New("too many redirects (max 5)")
			}
			if _, err := ValidateRegistryURL(req.URL.String()); err != nil {
				return err
			}
			if isNonCanonicalIPv4Literal(req.URL.Hostname()) {
				return fmt.Errorf("refusing redirect to non-canonical IPv4 literal %s", req.URL.Hostname())
			}
			if !(allowLoopback && initialIsLoopback) {
				if req.URL.Scheme != "https" {
					return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL.String())
				}
				if isPrivateOrLocalIP(req.URL.Hostname()) {
					return fmt.Errorf("refusing redirect to private/loopback host %s", req.URL.Hostname())
				}
			}
			return nil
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
	defer resp.Body.Close()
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
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d fetching %s", resp.StatusCode, rawURL)
	}
	f, err := os.OpenFile(dstFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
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

// FetchSignedIndex fetches index.v1.sig.json + index.v1.json.gz with signed disk cache (15m soft TTL),
// mirror & GitHub-mirror fallback, Ed25519 verification, and anti-rollback serial advancement.
func FetchSignedIndex(ctx context.Context, source TapConfig, state *RegistryState, now time.Time) (VerifyResult, error) {
	return FetchSignedIndexWithOptions(ctx, source, state, now, FetchOptions{})
}

// FetchSignedIndexWithOptions performs a signed index fetch with explicit cache control.
func FetchSignedIndexWithOptions(ctx context.Context, source TapConfig, state *RegistryState, now time.Time, opts FetchOptions) (VerifyResult, error) {
	var rawBases []string
	if strings.TrimSpace(source.IndexURL) != "" {
		rawBases = append(rawBases, strings.TrimRight(strings.TrimSpace(source.IndexURL), "/"))
	}
	for _, m := range source.Mirrors {
		if t := strings.TrimRight(strings.TrimSpace(m), "/"); t != "" {
			rawBases = append(rawBases, t)
		}
	}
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

	// Expand bases with optional GitHub mirror prefix. When the user explicitly configured a
	// githubMirror, prioritize mirrored GitHub bases FIRST so slow/blocked direct origins don't stall.
	mirrorPrefix := GetNetworkConfig().GithubMirror
	var bases []string
	seenBase := make(map[string]bool, len(rawBases)*2)
	addBase := func(u string) {
		u = strings.TrimRight(strings.TrimSpace(u), "/")
		if u != "" && !seenBase[u] {
			seenBase[u] = true
			bases = append(bases, u)
		}
	}
	if mirrorPrefix != "" {
		for _, b := range rawBases {
			if mirrored := RewriteWithGithubMirror(b, mirrorPrefix); mirrored != "" {
				addBase(mirrored)
			}
		}
	}
	for _, b := range rawBases {
		addBase(b)
	}

	var lastErr error
	var securityErr error
	var expiredFallback *VerifyResult
	for _, base := range bases {
		sigRaw, serr := fetchRawResource(ctx, base+"/index.v1.sig.json", 256*1024)
		if serr != nil {
			lastErr = serr
			continue
		}
		var env SignatureEnvelope
		if jerr := json.Unmarshal(sigRaw, &env); jerr != nil {
			lastErr = fmt.Errorf("invalid index.v1.sig.json: %w", jerr)
			continue
		}
		gzRaw, gerr := fetchRawResource(ctx, base+"/index.v1.json.gz", MaxIndexUncompressedBytes)
		if gerr != nil {
			lastErr = gerr
			continue
		}
		vr, verr := VerifyIndexBytes(gzRaw, env, source.PublicKeys, lastMax, now, source.AllowUnsigned)
		if verr != nil {
			if IsSecurityError(verr) && securityErr == nil {
				securityErr = verr
			}
			lastErr = verr
			continue
		}
		vr.MirrorUsed = base
		if vr.Expired {
			if expiredFallback == nil || vr.Envelope.Serial > expiredFallback.Envelope.Serial {
				cp := vr
				expiredFallback = &cp
			}
			continue
		}
		if state != nil {
			if state.MaxSerialBySource == nil {
				state.MaxSerialBySource = make(map[string]int64)
			}
			if env.Serial > state.MaxSerialBySource[source.ID] {
				state.MaxSerialBySource[source.ID] = env.Serial
			}
		}
		_ = WriteCachedSignedIndex(source, gzRaw, sigRaw, base, now)
		vr.CachedAt = now.Unix()
		return vr, nil
	}
	if expiredFallback != nil {
		if state != nil {
			if state.MaxSerialBySource == nil {
				state.MaxSerialBySource = make(map[string]int64)
			}
			if expiredFallback.Envelope.Serial > state.MaxSerialBySource[source.ID] {
				state.MaxSerialBySource[source.ID] = expiredFallback.Envelope.Serial
			}
		}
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
