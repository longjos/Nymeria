package tailgate

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// Transport (apps.md §4): TLS by default with the certificate pinned by
// SHA-256 of its SubjectPublicKeyInfo; plain HTTP only when both Tailgate
// and Nymeria allow it. A pin mismatch stops the link: nothing here ever
// falls back from https to http.

// UsesPlain reports whether the link runs over plain HTTP: only when both
// sides allow it.
func UsesPlain(l *store.TailgateLink) bool { return l.HostAllowsPlain && l.AppAllowsPlain }

// BaseURL is the link's base URL: https://host:app_tls_port for a TLS
// link, http://host:api_port for a plain one.
func BaseURL(l *store.TailgateLink) string {
	if UsesPlain(l) {
		return APIBaseURL(l.Host, l.APIPort)
	}
	return "https://" + net.JoinHostPort(l.Host, strconv.Itoa(l.AppTLSPort))
}

// TLSBaseURL is the link's TLS base URL whatever the plain flags say (for
// a 426 answer or to turn plain on, which must go over TLS).
func TLSBaseURL(l *store.TailgateLink) string {
	return "https://" + net.JoinHostPort(l.Host, strconv.Itoa(l.AppTLSPort))
}

// APIBaseURL is the plain API port's base URL (discovery, pairing).
func APIBaseURL(host string, port int) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port))
}

// PinnedTLSConfig checks exactly one thing about Tailgate's certificate:
// SHA256(leaf SPKI DER) == pin. Chain, host name and dates are not checked
// (the certificate is self-signed). There is no session cache, so every
// connection runs the pin check.
func PinnedTLSConfig(pin []byte) *tls.Config {
	want := append([]byte{}, pin...)
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // replaced by the pin check below
		VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
			if len(want) != sha256.Size {
				return fmt.Errorf("%w: no pin stored", ErrPinMismatch)
			}
			if len(rawCerts) == 0 {
				return fmt.Errorf("%w: no certificate", ErrPinMismatch)
			}
			cert, err := x509.ParseCertificate(rawCerts[0])
			if err != nil {
				return fmt.Errorf("%w: %v", ErrPinMismatch, err)
			}
			got := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
			if subtle.ConstantTimeCompare(got[:], want) != 1 {
				return fmt.Errorf("%w: got %s, want %s", ErrPinMismatch, PinDisplay(got[:]), PinDisplay(want))
			}
			return nil
		},
	}
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func newTransport(tlsCfg *tls.Config, timeout time.Duration) *http.Transport {
	dial := &net.Dialer{Timeout: min(timeout, 10*time.Second), KeepAlive: 30 * time.Second}
	return &http.Transport{
		Proxy:                 nil, // field LAN: never an environment proxy
		DialContext:           dial.DialContext,
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   min(timeout, 10*time.Second),
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     false,
	}
}

func clientFor(tr *http.Transport, total time.Duration) *http.Client {
	return &http.Client{Transport: tr, Timeout: total, CheckRedirect: noRedirect}
}

// NewHTTPClient is the client for a link's signed routes. https
// connections are pinned to pin; the scheme of the URL (BaseURL) decides
// TLS or plain, never this client. timeout bounds dialing, the handshake
// and the wait for response headers, but not reading a body, so the same
// client serves the long-lived stream; callers bound short requests with
// their context.
func NewHTTPClient(pin []byte, timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return clientFor(newTransport(PinnedTLSConfig(pin), timeout), 0)
}

// PlainHTTPClient is for discovery and pairing on the plain API port:
// no redirects, no cookies, no proxy, timeout bounds the whole exchange.
func PlainHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	tr := newTransport(nil, timeout)
	// The plain client never speaks TLS: refuse rather than connect
	// unpinned if a URL ever says https.
	tr.DialTLSContext = func(context.Context, string, string) (net.Conn, error) { return nil, errPlainOnly }
	return clientFor(tr, timeout)
}

var errPlainOnly = errors.New("tailgate: the plain client does not speak TLS")
