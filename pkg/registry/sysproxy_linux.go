//go:build !windows && !darwin

package registry

import (
	"context"
	"net"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

func gsettingsGet(schema, key string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gsettings", "get", schema, key).Output() //nolint:gosec // G204: invokes fixed gsettings binary with internal GNOME proxy schema/key names
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(string(out)), "'\"")
}

func detectOSSystemProxy(target *url.URL) (*url.URL, string) {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return nil, ""
	}
	if gsettingsGet("org.gnome.system.proxy", "mode") != "manual" {
		return nil, ""
	}

	trySub := func(sub, scheme string) *url.URL {
		host := gsettingsGet("org.gnome.system.proxy."+sub, "host")
		port := gsettingsGet("org.gnome.system.proxy."+sub, "port")
		if host == "" || port == "" || port == "0" {
			return nil
		}
		u, err := url.Parse(scheme + "://" + net.JoinHostPort(host, port))
		if err != nil {
			return nil
		}
		return u
	}

	if u := trySub("https", "http"); u != nil {
		return u, "linux-gsettings"
	}
	if u := trySub("http", "http"); u != nil {
		return u, "linux-gsettings"
	}
	if u := trySub("socks", "socks5"); u != nil {
		return u, "linux-gsettings"
	}
	return nil, ""
}
