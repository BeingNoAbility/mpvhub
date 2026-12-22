package browser

import (
	"errors"
	"net"
	"net/url"
	"strings"
)

// ValidateURL ensures rawURL is strictly a safe https:// URL or a loopback
// http://127.0.0.1:<port>/... URL without control characters, whitespace, or quotes.
func ValidateURL(rawURL string) (string, error) {
	s := strings.TrimSpace(rawURL)
	if s == "" || len(s) > 4096 {
		return "", errors.New("invalid browser URL length")
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f || c == '"' || c == '\'' || c == '`' || c == '\\' {
			return "", errors.New("browser URL contains forbidden characters")
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	switch scheme {
	case "https":
		if u.Host == "" {
			return "", errors.New("https URL missing host")
		}
		return u.String(), nil
	case "http":
		host, port, splitErr := net.SplitHostPort(u.Host)
		if splitErr != nil || host != "127.0.0.1" || port == "" {
			return "", errors.New("http URL is restricted to 127.0.0.1:<port>")
		}
		return u.String(), nil
	default:
		return "", errors.New("unsupported URL scheme")
	}
}

// Open launches rawURL in the OS default browser after strict validation.
func Open(rawURL string) error {
	safe, err := ValidateURL(rawURL)
	if err != nil {
		return err
	}
	return openPlatform(safe)
}
