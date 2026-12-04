package tailgate

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

func TestParseAddress(t *testing.T) {
	cases := []struct {
		in   string
		host string
		port int
		ok   bool
	}{
		{"tg-ride.local.mesh", "tg-ride.local.mesh", 8470, true},
		{"  tg-ride.local.mesh  ", "tg-ride.local.mesh", 8470, true},
		{"192.168.18.78:8470", "192.168.18.78", 8470, true},
		{"192.168.18.78", "192.168.18.78", 8470, true},
		{"[::1]:9000", "::1", 9000, true},
		{"fe80::1", "fe80::1", 8470, true},
		{"[fe80::1]", "fe80::1", 8470, true},
		{"http://tg-ride:8470/", "tg-ride", 8470, true},
		{"http://tg-ride", "tg-ride", 8470, true},
		{"TG-RIDE.Local", "TG-RIDE.Local", 8470, true},
		{"", "", 0, false},
		{"   ", "", 0, false},
		{"tg ride", "", 0, false},
		{"tg-ride:0", "", 0, false},
		{"tg-ride:65536", "", 0, false},
		{"tg-ride:abc", "", 0, false},
		{"tg-ride:", "", 0, false},
		{"http://tg-ride/board", "", 0, false},
		{"https://tg-ride:8471", "", 0, false}, // pairing is plain; https would be wrong
		{"tg_ride!", "", 0, false},
		{"-tg.local", "", 0, false},
		{"user@tg-ride", "", 0, false},
		{"tg-ride?x=1", "", 0, false},
		{"HTTP://tg-ride:9000", "tg-ride", 9000, true},
		// Unicode lowercasing grows these bytes; must not panic.
		{"http://" + strings.Repeat("\u023a", 8), "", 0, false},
		{strings.Repeat("\u023a", 8), "", 0, false},
	}
	for _, c := range cases {
		host, port, err := ParseAddress(c.in)
		if c.ok {
			if err != nil || host != c.host || port != c.port {
				t.Errorf("ParseAddress(%q) = %q, %d, %v; want %q, %d", c.in, host, port, err, c.host, c.port)
			}
		} else if err == nil {
			t.Errorf("ParseAddress(%q) = %q, %d; want an error", c.in, host, port)
		}
	}
}

func TestAPIBaseURL(t *testing.T) {
	if got := APIBaseURL("tg-ride", 8470); got != "http://tg-ride:8470" {
		t.Errorf("got %s", got)
	}
	if got := APIBaseURL("::1", 9000); got != "http://[::1]:9000" {
		t.Errorf("got %s", got)
	}
}

// TestBoardURL: "Open Tailgate board" is http://<host>:<web_port><web_path>
// with the host Nymeria already uses (apps.md §2 at ca66b76). An older
// Tailgate sends neither field: api_port and "/". A value Nymeria can't
// use falls back the same way.
func TestBoardURL(t *testing.T) {
	link := func(host string, api, web int, path string) *store.TailgateLink {
		return &store.TailgateLink{Host: host, APIPort: api, AppTLSPort: 8471, WebPort: web, WebPath: path}
	}
	tests := []struct {
		name string
		l    *store.TailgateLink
		want string
	}{
		{"today's tailgate", link("tg-ride.local.mesh", 8470, 8470, "/"), "http://tg-ride.local.mesh:8470/"},
		{"older tailgate (absent)", link("tg-ride.local.mesh", 8470, 0, ""), "http://tg-ride.local.mesh:8470/"},
		{"own port and path", link("10.0.0.5", 8470, 8480, "/board/"), "http://10.0.0.5:8480/board/"},
		{"ipv6 host", link("fd00::5", 8470, 8480, "/b"), "http://[fd00::5]:8480/b"},
		{"port only", link("tg", 8470, 8480, ""), "http://tg:8480/"},
		{"path only", link("tg", 8470, 0, "/board"), "http://tg:8470/board"},
		{"port out of range", link("tg", 8470, 70000, "/"), "http://tg:8470/"},
		{"path not absolute", link("tg", 8470, 8470, "board"), "http://tg:8470/"},
		{"path with a space", link("tg", 8470, 8470, "/a b"), "http://tg:8470/"},
		{"path with a control", link("tg", 8470, 8470, "/a\nb"), "http://tg:8470/"},
		{"path not ascii", link("tg", 8470, 8470, "/bórd"), "http://tg:8470/"},
		{"path too long", link("tg", 8470, 8470, "/"+strings.Repeat("a", 300)), "http://tg:8470/"},
		{"not linked", nil, ""},
		{"no host", link("", 8470, 8470, "/"), ""},
		{"no api port", link("tg", 0, 0, ""), ""},
	}
	for _, tt := range tests {
		if got := BoardURL(tt.l); got != tt.want {
			t.Errorf("%s: BoardURL = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func discoveryServer(t *testing.T, status int, body string) (string, int) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/tailgate" || r.Method != http.MethodGet {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			t.Error("discovery sent Origin or Cookie")
		}
		if status == 429 {
			w.Header().Set("Retry-After", "12")
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	host, portS, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portS)
	return host, port
}

func TestDiscover(t *testing.T) {
	const good = `{"name":"tg-ride","prefix":"445","sip_port":5062,"iax_port":4579,"api_port":8470,"version":"0.9.0",
 "fingerprint":"1FAE-2AD7","pairing":[1],"pairing_open":false,"trunk":"Pair from Connections → Other Tailgate nodes.",
 "apps":[1],"app_tls_port":8471,"apps_open":true,"web_port":8480,"web_path":"/board/","future_key":{"x":1}}`
	ctx := context.Background()

	host, port := discoveryServer(t, 200, good)
	d, err := Discover(ctx, PlainHTTPClient(2*time.Second), host, port)
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if d.Name != "tg-ride" || d.AppTLSPort != 8471 || !d.AppsOpen || d.Version != "0.9.0" {
		t.Errorf("discovery = %+v", d)
	}
	if d.WebPort != 8480 || d.WebPath != "/board/" {
		t.Errorf("web_port/web_path = %d %q, want 8480 /board/", d.WebPort, d.WebPath)
	}

	for name, body := range map[string]string{
		"no apps":    `{"name":"tg-ride","api_port":8470,"version":"0.8.0","pairing":[1]}`,
		"apps v2":    `{"name":"tg-ride","api_port":8470,"apps":[2],"app_tls_port":8471}`,
		"not json":   `<html>router login</html>`,
		"empty apps": `{"name":"tg-ride","apps":[]}`,
	} {
		host, port := discoveryServer(t, 200, body)
		if _, err := Discover(ctx, PlainHTTPClient(2*time.Second), host, port); !errors.Is(err, ErrOldTailgate) {
			t.Errorf("%s: err = %v, want ErrOldTailgate", name, err)
		}
	}

	host, port = discoveryServer(t, 404, "not found")
	if _, err := Discover(ctx, PlainHTTPClient(2*time.Second), host, port); !errors.Is(err, ErrOldTailgate) {
		t.Errorf("404: err = %v, want ErrOldTailgate", err)
	}

	host, port = discoveryServer(t, 429, `{"error":"slow down"}`)
	_, err = Discover(ctx, PlainHTTPClient(2*time.Second), host, port)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != 12*time.Second {
		t.Errorf("429: err = %v", err)
	}
}

func TestDiscoverUnreachable(t *testing.T) {
	ctx := context.Background()
	// Refused: a listener that was closed.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	if _, err := Discover(ctx, PlainHTTPClient(2*time.Second), "127.0.0.1", port); !errors.Is(err, ErrUnreachable) {
		t.Errorf("refused: err = %v, want ErrUnreachable", err)
	}

	// Timeout: a server that never answers.
	hang := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-hang:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(hang)
	host, portS, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ = strconv.Atoi(portS)
	start := time.Now()
	if _, err := Discover(ctx, PlainHTTPClient(200*time.Millisecond), host, port); !errors.Is(err, ErrUnreachable) {
		t.Errorf("timeout: err = %v, want ErrUnreachable", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("discovery did not time out promptly")
	}
}
