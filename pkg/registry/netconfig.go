package registry

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// NetworkConfig controls how mpvhub fetches registry indexes and plugin archives.
type NetworkConfig struct {
	ProxyMode    string `json:"proxyMode"` // system | custom | direct
	ProxyURL     string `json:"proxyUrl,omitempty"`
	GithubMirror string `json:"githubMirror,omitempty"`
}

var (
	netCfgMu sync.RWMutex
	netCfg   = NetworkConfig{ProxyMode: "system"}
)

// SetNetworkConfig updates the process-wide registry network settings (synced from settings.json).
func SetNetworkConfig(cfg NetworkConfig) {
	mode := strings.ToLower(strings.TrimSpace(cfg.ProxyMode))
	if mode != "system" && mode != "custom" && mode != "direct" {
		mode = "system"
	}
	netCfgMu.Lock()
	netCfg = NetworkConfig{
		ProxyMode:    mode,
		ProxyURL:     strings.TrimSpace(cfg.ProxyURL),
		GithubMirror: strings.TrimRight(strings.TrimSpace(cfg.GithubMirror), "/"),
	}
	netCfgMu.Unlock()
}

// GetNetworkConfig returns the active process-wide registry network settings.
func GetNetworkConfig() NetworkConfig {
	netCfgMu.RLock()
	defer netCfgMu.RUnlock()
	return netCfg
}

func redactProxyURL(u *url.URL) string {
	if u == nil {
		return ""
	}
	cp := *u
	if cp.User != nil {
		cp.User = url.User("***")
	}
	return cp.String()
}

// ResolveEffectiveProxy determines which proxy URL (if any) should be used for target under cfg.
// Loopback target URLs ALWAYS bypass proxies so local test servers work seamlessly.
func ResolveEffectiveProxy(target *url.URL, cfg NetworkConfig) (*url.URL, string, error) {
	if target != nil && isLoopbackHostname(target.Hostname()) {
		return nil, "direct", nil
	}

	mode := strings.ToLower(strings.TrimSpace(cfg.ProxyMode))
	if mode == "" {
		mode = "system"
	}
	switch mode {
	case "direct":
		return nil, "direct", nil

	case "custom":
		raw := strings.TrimSpace(cfg.ProxyURL)
		if raw == "" {
			return nil, "direct", nil
		}
		u, err := url.Parse(raw)
		if err != nil {
			return nil, "custom", fmt.Errorf("invalid custom proxy URL: %w", err)
		}
		return u, "custom", nil

	default: // "system"
		// 1. Standard environment variables (HTTP_PROXY / HTTPS_PROXY / NO_PROXY)
		if target != nil {
			if req, err := http.NewRequest(http.MethodGet, target.String(), nil); err == nil { //nolint:gosec // G704: request is only used for http.ProxyFromEnvironment lookup, never executed
				if u, perr := http.ProxyFromEnvironment(req); perr == nil && u != nil {
					return u, "env", nil
				}
			}
		}
		// 2. ALL_PROXY fallback (common for SOCKS5 proxies on Unix/macOS)
		for _, k := range []string{"ALL_PROXY", "all_proxy"} {
			if raw := strings.TrimSpace(os.Getenv(k)); raw != "" {
				if !strings.Contains(raw, "://") {
					raw = "socks5://" + raw
				}
				if u, err := url.Parse(raw); err == nil && u.Hostname() != "" {
					return u, "env", nil
				}
			}
		}
		// 3. OS-level system proxy (Windows Internet Settings, macOS scutil, Linux GNOME gsettings)
		if u, src := detectOSSystemProxy(target); u != nil {
			return u, src, nil
		}
		return nil, "direct", nil
	}
}

// DetectSystemProxySummary returns a credential-redacted display string of the detected OS/env proxy (or "").
func DetectSystemProxySummary() string {
	probe, _ := url.Parse("https://github.com/")
	u, src, err := ResolveEffectiveProxy(probe, NetworkConfig{ProxyMode: "system"})
	if err != nil || u == nil {
		return ""
	}
	return fmt.Sprintf("%s (%s)", redactProxyURL(u), src)
}

// RewriteWithGithubMirror prefixes eligible github.com / raw.githubusercontent.com URLs
// with mirrorBase (e.g. "https://ghfast.top") while leaving non-GitHub CDN URLs untouched.
func RewriteWithGithubMirror(rawURL, mirrorBase string) string {
	mirror := strings.TrimRight(strings.TrimSpace(mirrorBase), "/")
	if mirror == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Scheme, "https") {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "github.com", "raw.githubusercontent.com", "objects.githubusercontent.com":
		return mirror + "/" + strings.TrimSpace(rawURL)
	default:
		return ""
	}
}

// TestConnectivity probes the official registry signature endpoint using cfg
// (without mutating global settings) and returns round-trip latency and proxy source.
// When cfg.GithubMirror is configured, probes the mirrored GitHub release signature URL directly
// so broken or unreachable mirrors are reliably detected.
func TestConnectivity(ctx context.Context, cfg NetworkConfig) (latencyMs int64, proxyUsed string, resolvedURL string, err error) {
	tap := DefaultOfficialTap()
	probeURL := strings.TrimRight(tap.IndexURL, "/") + "/index.v1.sig.json"
	if strings.TrimSpace(cfg.GithubMirror) != "" {
		ghReleaseSig := "https://github.com/BeingNoAbility/mpvhub-registry/releases/download/registry-blobs-v1/index.v1.sig.json"
		if mirrored := RewriteWithGithubMirror(ghReleaseSig, cfg.GithubMirror); mirrored != "" {
			probeURL = mirrored
		}
	}
	u, err := ValidateRegistryURL(probeURL)
	if err != nil {
		return 0, "", probeURL, err
	}
	pURL, pSrc, perr := ResolveEffectiveProxy(u, cfg)
	if perr != nil {
		return 0, pSrc, probeURL, perr
	}
	if pURL != nil {
		proxyUsed = fmt.Sprintf("%s (%s)", redactProxyURL(pURL), pSrc)
	} else {
		proxyUsed = "direct"
	}

	client := newSafeHTTPClientWithConfig(u, 10*time.Second, cfg)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return 0, proxyUsed, probeURL, err
	}
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return elapsed, proxyUsed, probeURL, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return elapsed, proxyUsed, probeURL, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return elapsed, proxyUsed, probeURL, nil
}
