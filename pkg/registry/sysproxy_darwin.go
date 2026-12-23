//go:build darwin

package registry

import (
	"context"
	"net"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

func detectOSSystemProxy(target *url.URL) (*url.URL, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		return nil, ""
	}
	kv := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		parts := strings.SplitN(line, ":", 2)
		if len(parts) != 2 {
			continue
		}
		kv[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
	}

	build := func(scheme, host, port string) *url.URL {
		if host == "" {
			return nil
		}
		authority := host
		if port != "" && port != "0" {
			authority = net.JoinHostPort(host, port)
		} else if strings.Contains(host, ":") && !strings.HasPrefix(host, "[") {
			authority = "[" + host + "]"
		}
		u, err := url.Parse(scheme + "://" + authority)
		if err != nil {
			return nil
		}
		return u
	}

	wantHTTPS := target == nil || !strings.EqualFold(target.Scheme, "http")
	if wantHTTPS && kv["HTTPSEnable"] == "1" {
		if u := build("http", kv["HTTPSProxy"], kv["HTTPSPort"]); u != nil {
			return u, "macos-scutil"
		}
	}
	if kv["HTTPEnable"] == "1" {
		if u := build("http", kv["HTTPProxy"], kv["HTTPPort"]); u != nil {
			return u, "macos-scutil"
		}
	}
	if kv["SOCKSEnable"] == "1" {
		if u := build("socks5", kv["SOCKSProxy"], kv["SOCKSPort"]); u != nil {
			return u, "macos-scutil"
		}
	}
	return nil, ""
}
