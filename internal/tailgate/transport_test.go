package tailgate

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

func spkiPin(cert *x509.Certificate) []byte {
	sum := sha256.Sum256(cert.RawSubjectPublicKeyInfo)
	return sum[:]
}

func hostPort(t *testing.T, addr string) (string, int) {
	t.Helper()
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return h, n
}

func okHandler(hits *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits != nil {
			hits.Add(1)
		}
		io.WriteString(w, "ok")
	})
}

func get(ctx context.Context, hc *http.Client, url string) (string, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := hc.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

func TestPinnedTLSConnectsOnlyToThePinnedCert(t *testing.T) {
	ctx := context.Background()
	pinned := httptest.NewTLSServer(okHandler(nil))
	defer pinned.Close()
	other := httptest.NewTLSServer(okHandler(nil))
	defer other.Close()
	// Both httptest servers share one built-in certificate; give "other"
	// its own key so the pins differ.
	other.Close()
	other = newTLSServerWithKey(t, mustP256(t), okHandler(nil))
	defer other.Close()

	pin := spkiPin(pinned.Certificate())
	hc := NewHTTPClient(pin, 3*time.Second)

	if body, err := get(ctx, hc, pinned.URL); err != nil || body != "ok" {
		t.Fatalf("pinned server: %q, %v", body, err)
	}
	if _, err := get(ctx, hc, other.URL); !errors.Is(err, ErrPinMismatch) {
		t.Errorf("other cert: err = %v, want ErrPinMismatch", err)
	}
	// A client with no (or a short) pin never connects.
	if _, err := get(ctx, NewHTTPClient(nil, 3*time.Second), pinned.URL); !errors.Is(err, ErrPinMismatch) {
		t.Errorf("nil pin: err = %v, want ErrPinMismatch", err)
	}
	if _, err := get(ctx, NewHTTPClient(pin[:16], 3*time.Second), pinned.URL); !errors.Is(err, ErrPinMismatch) {
		t.Errorf("short pin: err = %v, want ErrPinMismatch", err)
	}
}

func TestPinMismatchNeverFallsBackToPlain(t *testing.T) {
	ctx := context.Background()
	var plainHits atomic.Int32
	plain := httptest.NewServer(okHandler(&plainHits))
	defer plain.Close()
	tlsSrv := newTLSServerWithKey(t, mustP256(t), okHandler(nil))
	defer tlsSrv.Close()

	host, apiPort := hostPort(t, plain.Listener.Addr().String())
	_, tlsPort := hostPort(t, tlsSrv.Listener.Addr().String())
	for _, flags := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		link := &store.TailgateLink{Host: host, APIPort: apiPort, AppTLSPort: tlsPort,
			TLSPin: make([]byte, 32), HostAllowsPlain: flags[0], AppAllowsPlain: flags[1]}
		base := BaseURL(link)
		if !strings.HasPrefix(base, "https://") {
			t.Fatalf("flags %v: base %s is not TLS", flags, base)
		}
		if _, err := get(ctx, NewHTTPClient(link.TLSPin, 3*time.Second), base+"/api/v1/app/snapshot"); !errors.Is(err, ErrPinMismatch) {
			t.Errorf("flags %v: err = %v, want ErrPinMismatch", flags, err)
		}
	}
	if plainHits.Load() != 0 {
		t.Errorf("plain port got %d requests after a pin mismatch", plainHits.Load())
	}
}

func TestBaseURL(t *testing.T) {
	cases := []struct {
		host         string
		hostPlain    bool
		appPlain     bool
		want         string
		wantUsePlain bool
	}{
		{"tg-ride.local.mesh", false, false, "https://tg-ride.local.mesh:8471", false},
		{"tg-ride.local.mesh", true, false, "https://tg-ride.local.mesh:8471", false},
		{"tg-ride.local.mesh", false, true, "https://tg-ride.local.mesh:8471", false},
		{"tg-ride.local.mesh", true, true, "http://tg-ride.local.mesh:8470", true},
		{"fe80::1", false, false, "https://[fe80::1]:8471", false},
		{"fe80::1", true, true, "http://[fe80::1]:8470", true},
	}
	for _, c := range cases {
		l := &store.TailgateLink{Host: c.host, APIPort: 8470, AppTLSPort: 8471, HostAllowsPlain: c.hostPlain, AppAllowsPlain: c.appPlain}
		if got := BaseURL(l); got != c.want {
			t.Errorf("BaseURL(%s, host %v, app %v) = %s, want %s", c.host, c.hostPlain, c.appPlain, got, c.want)
		}
		if UsesPlain(l) != c.wantUsePlain {
			t.Errorf("UsesPlain(host %v, app %v) = %v", c.hostPlain, c.appPlain, !c.wantUsePlain)
		}
	}
}

func TestPinnedTLSConfigShape(t *testing.T) {
	cfg := PinnedTLSConfig(make([]byte, 32))
	if cfg.MinVersion < tls.VersionTLS12 {
		t.Errorf("MinVersion %x", cfg.MinVersion)
	}
	if !cfg.InsecureSkipVerify || cfg.VerifyPeerCertificate == nil {
		t.Error("the pin must replace chain verification")
	}
	if cfg.ClientSessionCache != nil {
		t.Error("session resumption would skip the pin check")
	}
	hc := NewHTTPClient(make([]byte, 32), time.Second)
	if hc.Jar != nil || hc.CheckRedirect == nil {
		t.Error("client must have no cookie jar and follow no redirects")
	}
	if tr, ok := hc.Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Error("client must not use an environment proxy")
	}
}

func TestPinnedTLSRefusesOldTLS(t *testing.T) {
	srv := httptest.NewUnstartedServer(okHandler(nil))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11}
	srv.StartTLS()
	defer srv.Close()
	if _, err := get(context.Background(), NewHTTPClient(spkiPin(srv.Certificate()), 3*time.Second), srv.URL); err == nil {
		t.Error("connected over TLS < 1.2")
	}
}

func TestPinnedTLSWithVectorCertificate(t *testing.T) {
	v := loadPairVectors(t)
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), unhex(t, v.Inputs.HostTLSKey))
	if err != nil {
		t.Fatal(err)
	}
	srv := newTLSServerWithKey(t, key, okHandler(nil))
	defer srv.Close()
	pin := unhex(t, v.Derived["tls_pin"])
	if body, err := get(context.Background(), NewHTTPClient(pin, 3*time.Second), srv.URL); err != nil || body != "ok" {
		t.Errorf("vector-pinned server: %q, %v", body, err)
	}
}

func TestPinnedTLSNoRedirect(t *testing.T) {
	var followed atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/next" {
			followed.Add(1)
			return
		}
		http.Redirect(w, r, "/next", http.StatusFound)
	}))
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/", nil)
	resp, err := NewHTTPClient(spkiPin(srv.Certificate()), 3*time.Second).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound || followed.Load() != 0 {
		t.Errorf("status %d, followed %d", resp.StatusCode, followed.Load())
	}
}

func mustP256(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// newTLSServerWithKey serves h over TLS with a self-signed certificate for
// key, like Tailgate's app TLS listener (ECDSA P-256, no host name).
func newTLSServerWithKey(t *testing.T, key *ecdsa.PrivateKey, h http.Handler) *httptest.Server {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "tailgate-app"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(h)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	srv.StartTLS()
	return srv
}
