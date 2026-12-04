package tailgate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/narvel/nymeria/internal/store"
)

// DefaultAPIPort is Tailgate's usual plain API port (apps.md §2).
const DefaultAPIPort = 8470

// discoveryReadLimit caps the discovery answer.
const discoveryReadLimit = 16 << 10

const httpScheme = "http://"

var reHostLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?$`)

// ParseAddress reads what an admin typed for Tailgate's address: host or
// host:port, an IPv4 or IPv6 address (bracketed when it has a port), or a
// pasted http:// URL with no path. The port defaults to 8470.
func ParseAddress(s string) (host string, port int, err error) {
	s = strings.TrimSpace(s)
	bad := func() (string, int, error) {
		return "", 0, fmt.Errorf("tailgate: %q isn't an address: use a host name or IP, optionally with :port", s)
	}
	// Compare the scheme in place: lowercasing the whole string can change
	// its byte length (Unicode), so offsets into it can't index s.
	if len(s) >= len(httpScheme) && strings.EqualFold(s[:len(httpScheme)], httpScheme) {
		s = strings.TrimSuffix(s[len(httpScheme):], "/")
	} else if strings.Contains(s, "://") {
		return bad()
	}
	if s == "" || strings.ContainsAny(s, "/?#@ \t") {
		return bad()
	}
	port = DefaultAPIPort
	host = s
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.Index(s, "]")
		if end < 0 {
			return bad()
		}
		host = s[1:end]
		if rest := s[end+1:]; rest != "" {
			p, ok := strings.CutPrefix(rest, ":")
			if !ok {
				return bad()
			}
			if port, err = parsePort(p); err != nil {
				return bad()
			}
		}
		if ip := net.ParseIP(host); ip == nil || ip.To4() != nil {
			return bad()
		}
		return host, port, nil
	case strings.Count(s, ":") > 1: // bare IPv6, no port
		if net.ParseIP(s) == nil {
			return bad()
		}
		return s, port, nil
	case strings.Contains(s, ":"):
		h, p, _ := strings.Cut(s, ":")
		if port, err = parsePort(p); err != nil {
			return bad()
		}
		host = h
	}
	if net.ParseIP(host) != nil {
		return host, port, nil
	}
	if len(host) > 253 {
		return bad()
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) > 63 || !reHostLabel.MatchString(label) {
			return bad()
		}
	}
	return host, port, nil
}

func parsePort(p string) (int, error) {
	if p == "" || len(p) > 5 {
		return 0, errors.New("bad port")
	}
	n, err := strconv.Atoi(p)
	if err != nil || n < 1 || n > 65535 || p[0] == '+' || p[0] == '-' {
		return 0, errors.New("bad port")
	}
	return n, nil
}

// Discover reads GET http://host:port/.well-known/tailgate. A node that
// answers without apps:[1] (or isn't a Tailgate at all) is ErrOldTailgate;
// no answer is ErrUnreachable; 429 is an *APIError with RetryAfter.
func Discover(ctx context.Context, hc *http.Client, host string, port int) (*Discovery, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, APIBaseURL(host, port)+"/.well-known/tailgate", nil)
	if err != nil {
		return nil, fmt.Errorf("tailgate: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	body, err := readLimited(resp.Body, discoveryReadLimit)
	if err != nil {
		if errors.Is(err, ErrTooLarge) {
			return nil, fmt.Errorf("%w: discovery answer too large", ErrOldTailgate)
		}
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, decodeAPIError(resp, body)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: discovery answered %d", ErrOldTailgate, resp.StatusCode)
	}
	var d Discovery
	if err := json.Unmarshal(body, &d); err != nil {
		return nil, fmt.Errorf("%w: discovery is not JSON", ErrOldTailgate)
	}
	if !slices.Contains(d.Apps, 1) {
		return nil, fmt.Errorf("%w: apps %v", ErrOldTailgate, d.Apps)
	}
	return &d, nil
}

// maxWebPath bounds a board path Nymeria will link to.
const maxWebPath = 256

// validWebPath is a board path Nymeria will put in a link: absolute, at
// most maxWebPath printable ASCII characters, no spaces or backslashes.
func validWebPath(p string) bool {
	if p == "" || p[0] != '/' || len(p) > maxWebPath {
		return false
	}
	for i := 0; i < len(p); i++ {
		if p[i] <= 0x20 || p[i] >= 0x7f || p[i] == '\\' {
			return false
		}
	}
	return true
}

// BoardURL is Tailgate's own web UI, the Board, for "Open Tailgate board":
// http://<host>:<web_port><web_path> with the host Nymeria already uses
// (apps.md §2 at ca66b76). An older Tailgate's discovery has neither
// field, so the API port and "/" stand in, as does any value Nymeria
// can't use. "" when not linked.
func BoardURL(l *store.TailgateLink) string {
	if l == nil || l.Host == "" || !validPort(l.APIPort) {
		return ""
	}
	port, path := l.WebPort, l.WebPath
	if !validPort(port) {
		port = l.APIPort
	}
	if !validWebPath(path) {
		path = "/"
	}
	return APIBaseURL(l.Host, port) + path
}
