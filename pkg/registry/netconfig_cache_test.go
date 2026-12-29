package registry

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestRewriteWithGithubMirror(t *testing.T) {
	if got := RewriteWithGithubMirror("https://github.com/BeingNoAbility/mpvhub/releases/download/v1.0.0/a.tar.gz", "https://ghfast.top/"); got != "https://ghfast.top/https://github.com/BeingNoAbility/mpvhub/releases/download/v1.0.0/a.tar.gz" {
		t.Fatalf("unexpected github rewrite: %q", got)
	}
	if got := RewriteWithGithubMirror("https://cdn.jsdelivr.net/gh/BeingNoAbility/mpvhub-registry@gh-pages/v1/index.v1.sig.json", "https://ghfast.top/"); got != "" {
		t.Fatalf("expected non-github CDN URL not to be rewritten, got %q", got)
	}
	if got := RewriteWithGithubMirror("http://github.com/a/b", "https://ghfast.top"); got != "" {
		t.Fatalf("expected non-https URL not to be rewritten, got %q", got)
	}
}

func TestResolveEffectiveProxy(t *testing.T) {
	gh, _ := url.Parse("https://github.com/BeingNoAbility/mpvhub")
	loop, _ := url.Parse("http://127.0.0.1:9999/index.v1.sig.json")

	// Loopback ALWAYS bypasses proxy even in custom mode
	if u, src, err := ResolveEffectiveProxy(loop, NetworkConfig{ProxyMode: "custom", ProxyURL: "http://127.0.0.1:7890"}); err != nil || u != nil || src != "direct" {
		t.Fatalf("loopback must bypass proxy: u=%v src=%q err=%v", u, src, err)
	}
	// Direct mode ignores env proxies
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	if u, src, err := ResolveEffectiveProxy(gh, NetworkConfig{ProxyMode: "direct"}); err != nil || u != nil || src != "direct" {
		t.Fatalf("direct mode must not return proxy: u=%v src=%q err=%v", u, src, err)
	}
	// System mode picks up HTTPS_PROXY
	if u, src, err := ResolveEffectiveProxy(gh, NetworkConfig{ProxyMode: "system"}); err != nil || u == nil || src != "env" || u.Host != "127.0.0.1:7890" {
		t.Fatalf("system mode failed to resolve env proxy: u=%v src=%q err=%v", u, src, err)
	}
	// Custom mode picks up explicit SOCKS5
	if u, src, err := ResolveEffectiveProxy(gh, NetworkConfig{ProxyMode: "custom", ProxyURL: "socks5://127.0.0.1:1080"}); err != nil || u == nil || src != "custom" || u.Scheme != "socks5" {
		t.Fatalf("custom mode failed: u=%v src=%q err=%v", u, src, err)
	}
}

func TestDialSOCKS5MockHandshake(t *testing.T) {
	// Start an echo target server
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = echoLn.Close() }()
	go func() {
		for {
			c, aerr := echoLn.Accept()
			if aerr != nil {
				return
			}
			go func(conn net.Conn) {
				defer func() { _ = conn.Close() }()
				_, _ = io.Copy(conn, conn)
			}(c)
		}
	}()

	// Start minimal RFC 1928 + RFC 1929 SOCKS5 mock server requiring user/pass "u":"p"
	socksLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = socksLn.Close() }()
	go func() {
		c, aerr := socksLn.Accept()
		if aerr != nil {
			return
		}
		defer func() { _ = c.Close() }()
		var hdr [2]byte
		if _, rerr := io.ReadFull(c, hdr[:]); rerr != nil {
			return
		}
		methods := make([]byte, hdr[1])
		_, _ = io.ReadFull(c, methods)
		// Request username/password auth (0x02)
		_, _ = c.Write([]byte{0x05, 0x02})

		var authVer [2]byte
		_, _ = io.ReadFull(c, authVer[:])
		uname := make([]byte, authVer[1])
		_, _ = io.ReadFull(c, uname)
		var pLen [1]byte
		_, _ = io.ReadFull(c, pLen[:])
		pass := make([]byte, pLen[0])
		_, _ = io.ReadFull(c, pass)
		if string(uname) != "u" || string(pass) != "p" {
			_, _ = c.Write([]byte{0x01, 0x01})
			return
		}
		_, _ = c.Write([]byte{0x01, 0x00})

		// CONNECT request
		var reqHdr [4]byte
		_, _ = io.ReadFull(c, reqHdr[:])
		var targetHost string
		switch reqHdr[3] {
		case 0x01:
			var ip [4]byte
			_, _ = io.ReadFull(c, ip[:])
			targetHost = net.IP(ip[:]).String()
		case 0x03:
			var ln [1]byte
			_, _ = io.ReadFull(c, ln[:])
			hostBytes := make([]byte, ln[0])
			_, _ = io.ReadFull(c, hostBytes)
			targetHost = string(hostBytes)
		}
		var portBytes [2]byte
		_, _ = io.ReadFull(c, portBytes[:])
		port := binary.BigEndian.Uint16(portBytes[:])

		up, derr := net.Dial("tcp", net.JoinHostPort(targetHost, itoaPort(port)))
		if derr != nil {
			_, _ = c.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
			return
		}
		defer func() { _ = up.Close() }()
		_, _ = c.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		go func() { _, _ = io.Copy(up, c) }()
		_, _ = io.Copy(c, up)
	}()

	proxyURL, _ := url.Parse("socks5://u:p@" + socksLn.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dialSOCKS5(ctx, proxyURL, echoLn.Addr().String())
	if err != nil {
		t.Fatalf("dialSOCKS5 failed: %v", err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte("hello-socks5")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 12)
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "hello-socks5" {
		t.Fatalf("unexpected echo payload: %q", string(buf))
	}
}

func itoaPort(p uint16) string {
	return net.JoinHostPort("", string([]byte{
		byte('0' + (p/10000)%10),
		byte('0' + (p/1000)%10),
		byte('0' + (p/100)%10),
		byte('0' + (p/10)%10),
		byte('0' + p%10),
	}))[1:]
}

func TestSignedDiskCacheLifecycleAndTamperDefense(t *testing.T) {
	t.Setenv("MPVHUB_REGISTRY_ALLOW_LOOPBACK", "1")
	cacheDir := t.TempDir()
	t.Setenv("MPVHUB_CACHE_DIR", cacheDir)

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	idx := RegistryIndex{
		FormatVersion: 1,
		Serial:        3,
		GeneratedAt:   now.Unix(),
		Packages: []PackageManifest{{
			SchemaVersion: 1, ID: "mpvhub/demo",
			Name: "Demo", Summary: "Demo pkg", Category: "script", Version: "1.0.0",
		}},
	}
	rawJSON, _ := json.Marshal(idx)
	var gzBuf bytes.Buffer
	gzw := gzip.NewWriter(&gzBuf)
	_, _ = gzw.Write(rawJSON)
	_ = gzw.Close()
	env, err := SignIndex(rawJSON, 3, now, now.Add(30*24*time.Hour), []SignerKey{{KeyID: "k1", PrivateKey: priv}})
	if err != nil {
		t.Fatal(err)
	}
	sigRaw, _ := json.Marshal(env)

	var hits atomic.Int32
	var offline atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if offline.Load() {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		switch r.URL.Path {
		case "/index.v1.sig.json":
			_, _ = w.Write(sigRaw)
		case "/index.v1.json.gz":
			_, _ = w.Write(gzBuf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tap := TapConfig{
		ID:         "official",
		Name:       "Test",
		IndexURL:   srv.URL,
		PublicKeys: []TrustedKey{{KeyID: "k1", PublicKeyHex: hex.EncodeToString(pub)}},
	}
	state := RegistryState{MaxSerialBySource: map[string]int64{}}

	// 1. First fetch hits network and populates signed disk cache
	vr1, err := FetchSignedIndexWithOptions(context.Background(), tap, &state, now, FetchOptions{})
	if err != nil {
		t.Fatalf("initial fetch failed: %v", err)
	}
	if vr1.FromCache || hits.Load() != 2 {
		t.Fatalf("expected live fetch with 2 requests, got fromCache=%v hits=%d", vr1.FromCache, hits.Load())
	}

	// 2. Second fetch within 15m TTL serves verified cache with ZERO network calls
	vr2, err := FetchSignedIndexWithOptions(context.Background(), tap, &state, now.Add(2*time.Minute), FetchOptions{})
	if err != nil {
		t.Fatalf("cached fetch failed: %v", err)
	}
	if !vr2.FromCache || hits.Load() != 2 {
		t.Fatalf("expected cache hit with 0 extra HTTP requests, got fromCache=%v hits=%d", vr2.FromCache, hits.Load())
	}

	// 3. ForceRefresh bypasses soft cache and hits network
	vr3, err := FetchSignedIndexWithOptions(context.Background(), tap, &state, now.Add(2*time.Minute), FetchOptions{ForceRefresh: true})
	if err != nil || vr3.FromCache || hits.Load() != 4 {
		t.Fatalf("expected ForceRefresh to hit network: err=%v fromCache=%v hits=%d", err, vr3.FromCache, hits.Load())
	}

	// 4. Stale cache (>15m) + server offline -> still serves verified non-expired stale cache!
	offline.Store(true)
	vr4, err := FetchSignedIndexWithOptions(context.Background(), tap, &state, now.Add(30*time.Minute), FetchOptions{})
	if err != nil || !vr4.FromCache || !vr4.StaleCache {
		t.Fatalf("expected verified stale cache fallback when offline, got err=%v fromCache=%v stale=%v", err, vr4.FromCache, vr4.StaleCache)
	}

	// 5. Tamper with cached index.v1.json.gz on disk -> Ed25519/SHA256 MUST reject tampered cache!
	cDir := tapCacheDir(tap)
	_ = os.WriteFile(filepath.Join(cDir, "index.v1.json.gz"), []byte("tampered"), 0o600)
	if _, err := FetchSignedIndexWithOptions(context.Background(), tap, &state, now.Add(3*time.Minute), FetchOptions{}); err == nil {
		t.Fatalf("tampered disk cache MUST NOT be trusted")
	}

	// 6. ClearIndexCache cleans up cleanly
	if err := ClearIndexCache(); err != nil {
		t.Fatal(err)
	}
	if entries, _, _ := CacheSummary(); entries != 0 {
		t.Fatalf("expected 0 cache entries after clear, got %d", entries)
	}
}

func TestGlobalAntiRollbackPersistsAcrossConfigDirSwitch(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("MPVHUB_SETTINGS_PATH", filepath.Join(tmp, "global", "settings.json"))
	dirA := filepath.Join(tmp, "cfg-a")
	dirB := filepath.Join(tmp, "cfg-b")

	if err := BumpMaxSerial(dirA, "official", 7); err != nil {
		t.Fatalf("BumpMaxSerial dirA failed: %v", err)
	}
	// Switching to a brand-new portable/standard configDir MUST still enforce maxSerial >= 7!
	stB := LoadRegistryState(dirB)
	if stB.MaxSerialBySource["official"] != 7 {
		t.Fatalf("expected global maxSerial=7 when switching to dirB, got %d", stB.MaxSerialBySource["official"])
	}
}
