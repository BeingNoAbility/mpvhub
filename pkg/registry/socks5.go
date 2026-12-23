package registry

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"time"
)

// dialSOCKS5 establishes a TCP tunnel through an RFC 1928 (and optional RFC 1929 user/pass)
// SOCKS5 proxy using remote hostname resolution (ATYP=0x03) so DNS queries go through the proxy.
func dialSOCKS5(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	if proxyURL == nil {
		return nil, errors.New("nil socks5 proxy URL")
	}
	proxyHost := proxyURL.Hostname()
	proxyPort := proxyURL.Port()
	if proxyPort == "" {
		proxyPort = "1080"
	}
	if proxyHost == "" {
		return nil, errors.New("socks5 proxy URL missing host")
	}

	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return nil, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	targetPortNum, err := strconv.Atoi(targetPortStr)
	if err != nil || targetPortNum < 1 || targetPortNum > 65535 {
		return nil, fmt.Errorf("invalid target port %q", targetPortStr)
	}

	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(proxyHost, proxyPort))
	if err != nil {
		return nil, fmt.Errorf("dial socks5 proxy %s:%s: %w", proxyHost, proxyPort, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	}

	success := false
	defer func() {
		if !success {
			_ = conn.Close()
		}
	}()

	var username, password string
	hasAuth := false
	if proxyURL.User != nil {
		username = proxyURL.User.Username()
		password, _ = proxyURL.User.Password()
		if len(username) > 255 || len(password) > 255 {
			return nil, errors.New("socks5 credentials exceed 255 bytes")
		}
		hasAuth = username != "" || password != ""
	}

	// 1. Greeting: version 5 + offered auth methods
	if hasAuth {
		if _, err := conn.Write([]byte{0x05, 0x02, 0x00, 0x02}); err != nil {
			return nil, err
		}
	} else {
		if _, err := conn.Write([]byte{0x05, 0x01, 0x00}); err != nil {
			return nil, err
		}
	}
	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return nil, fmt.Errorf("socks5 handshake read: %w", err)
	}
	if methodResp[0] != 0x05 {
		return nil, fmt.Errorf("socks5 invalid server version 0x%02x", methodResp[0])
	}
	switch methodResp[1] {
	case 0x00:
		// No authentication required
	case 0x02:
		if !hasAuth {
			return nil, errors.New("socks5 proxy requires username/password authentication")
		}
		authBuf := make([]byte, 0, 3+len(username)+len(password))
		authBuf = append(authBuf, 0x01, byte(len(username)))
		authBuf = append(authBuf, username...)
		authBuf = append(authBuf, byte(len(password)))
		authBuf = append(authBuf, password...)
		if _, err := conn.Write(authBuf); err != nil {
			return nil, err
		}
		var authResp [2]byte
		if _, err := io.ReadFull(conn, authResp[:]); err != nil {
			return nil, fmt.Errorf("socks5 auth read: %w", err)
		}
		if authResp[1] != 0x00 {
			return nil, errors.New("socks5 username/password authentication failed")
		}
	default:
		return nil, fmt.Errorf("socks5 proxy rejected auth methods (0x%02x)", methodResp[1])
	}

	// 2. CONNECT request
	req := make([]byte, 0, 7+len(targetHost))
	req = append(req, 0x05, 0x01, 0x00) // VER=5, CMD=CONNECT, RSV=0
	if ip := net.ParseIP(targetHost); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			req = append(req, 0x01)
			req = append(req, ip4...)
		} else {
			req = append(req, 0x04)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(targetHost) > 255 {
			return nil, errors.New("socks5 target hostname exceeds 255 bytes")
		}
		req = append(req, 0x03, byte(len(targetHost)))
		req = append(req, targetHost...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(targetPortNum))
	req = append(req, portBytes[:]...)
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}

	// 3. CONNECT reply
	var repHdr [4]byte
	if _, err := io.ReadFull(conn, repHdr[:]); err != nil {
		return nil, fmt.Errorf("socks5 connect reply read: %w", err)
	}
	if repHdr[0] != 0x05 {
		return nil, fmt.Errorf("socks5 invalid reply version 0x%02x", repHdr[0])
	}
	if repHdr[1] != 0x00 {
		return nil, fmt.Errorf("socks5 connect failed with reply code 0x%02x", repHdr[1])
	}
	switch repHdr[3] {
	case 0x01:
		var skip [4 + 2]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			return nil, err
		}
	case 0x04:
		var skip [16 + 2]byte
		if _, err := io.ReadFull(conn, skip[:]); err != nil {
			return nil, err
		}
	case 0x03:
		var ln [1]byte
		if _, err := io.ReadFull(conn, ln[:]); err != nil {
			return nil, err
		}
		skip := make([]byte, int(ln[0])+2)
		if _, err := io.ReadFull(conn, skip); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("socks5 unsupported reply atyp 0x%02x", repHdr[3])
	}

	_ = conn.SetDeadline(time.Time{})
	success = true
	return conn, nil
}
