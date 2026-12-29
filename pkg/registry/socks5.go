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

	targetHost, targetPort, err := parseSOCKS5Target(targetAddr)
	if err != nil {
		return nil, err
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

	if err := socks5Handshake(conn, proxyURL.User); err != nil {
		return nil, err
	}
	if err := socks5SendConnect(conn, targetHost, targetPort); err != nil {
		return nil, err
	}
	if err := socks5ReadReply(conn); err != nil {
		return nil, err
	}

	_ = conn.SetDeadline(time.Time{})
	success = true
	return conn, nil
}

func parseSOCKS5Target(targetAddr string) (string, uint16, error) {
	targetHost, targetPortStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return "", 0, fmt.Errorf("invalid target address %q: %w", targetAddr, err)
	}
	portNum, err := strconv.ParseUint(targetPortStr, 10, 16)
	if err != nil || portNum == 0 {
		return "", 0, fmt.Errorf("invalid target port %q", targetPortStr)
	}
	return targetHost, uint16(portNum), nil
}

func socks5Handshake(conn net.Conn, user *url.Userinfo) error {
	var username, password string
	hasAuth := false
	if user != nil {
		username = user.Username()
		password, _ = user.Password()
		if len(username) > 255 || len(password) > 255 {
			return errors.New("socks5 credentials exceed 255 bytes")
		}
		hasAuth = username != "" || password != ""
	}

	greeting := []byte{0x05, 0x01, 0x00}
	if hasAuth {
		greeting = []byte{0x05, 0x02, 0x00, 0x02}
	}
	if _, err := conn.Write(greeting); err != nil {
		return err
	}

	var methodResp [2]byte
	if _, err := io.ReadFull(conn, methodResp[:]); err != nil {
		return fmt.Errorf("socks5 handshake read: %w", err)
	}
	if methodResp[0] != 0x05 {
		return fmt.Errorf("socks5 invalid server version 0x%02x", methodResp[0])
	}
	switch methodResp[1] {
	case 0x00:
		return nil
	case 0x02:
		if !hasAuth {
			return errors.New("socks5 proxy requires username/password authentication")
		}
		return socks5Authenticate(conn, username, password)
	default:
		return fmt.Errorf("socks5 proxy rejected auth methods (0x%02x)", methodResp[1])
	}
}

func socks5Authenticate(conn net.Conn, username, password string) error {
	uLen, err := checkedSOCKS5Len(len(username))
	if err != nil {
		return errors.New("socks5 credentials exceed 255 bytes")
	}
	pLen, err := checkedSOCKS5Len(len(password))
	if err != nil {
		return errors.New("socks5 credentials exceed 255 bytes")
	}
	authBuf := make([]byte, 0, 3+len(username)+len(password))
	authBuf = append(authBuf, 0x01, uLen)
	authBuf = append(authBuf, username...)
	authBuf = append(authBuf, pLen)
	authBuf = append(authBuf, password...)
	if _, err := conn.Write(authBuf); err != nil {
		return err
	}
	var authResp [2]byte
	if _, err := io.ReadFull(conn, authResp[:]); err != nil {
		return fmt.Errorf("socks5 auth read: %w", err)
	}
	if authResp[1] != 0x00 {
		return errors.New("socks5 username/password authentication failed")
	}
	return nil
}

func checkedSOCKS5Len(n int) (byte, error) {
	if n < 0 || n > 255 {
		return 0, fmt.Errorf("length %d out of byte range", n)
	}
	return byte(n), nil
}

func socks5SendConnect(conn net.Conn, targetHost string, targetPort uint16) error {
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
		hostLen, err := checkedSOCKS5Len(len(targetHost))
		if err != nil {
			return errors.New("socks5 target hostname exceeds 255 bytes")
		}
		req = append(req, 0x03, hostLen)
		req = append(req, targetHost...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], targetPort)
	req = append(req, portBytes[:]...)
	_, err := conn.Write(req)
	return err
}

func socks5ReadReply(conn net.Conn) error {
	var repHdr [4]byte
	if _, err := io.ReadFull(conn, repHdr[:]); err != nil {
		return fmt.Errorf("socks5 connect reply read: %w", err)
	}
	if repHdr[0] != 0x05 {
		return fmt.Errorf("socks5 invalid reply version 0x%02x", repHdr[0])
	}
	if repHdr[1] != 0x00 {
		return fmt.Errorf("socks5 connect failed with reply code 0x%02x", repHdr[1])
	}
	switch repHdr[3] {
	case 0x01:
		var skip [4 + 2]byte
		_, err := io.ReadFull(conn, skip[:])
		return err
	case 0x04:
		var skip [16 + 2]byte
		_, err := io.ReadFull(conn, skip[:])
		return err
	case 0x03:
		var ln [1]byte
		if _, err := io.ReadFull(conn, ln[:]); err != nil {
			return err
		}
		skip := make([]byte, int(ln[0])+2)
		_, err := io.ReadFull(conn, skip)
		return err
	default:
		return fmt.Errorf("socks5 unsupported reply atyp 0x%02x", repHdr[3])
	}
}
