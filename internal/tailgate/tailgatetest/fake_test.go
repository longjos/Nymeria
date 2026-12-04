package tailgatetest

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

type pairVectors struct {
	Inputs struct {
		Code       string `json:"code"`
		Salt       string `json:"salt"`
		AppSeed    string `json:"app_ed25519_seed"`
		HostSeed   string `json:"host_ed25519_seed"`
		AppRandom  string `json:"app_random"`
		HostRandom string `json:"host_random"`
		HostTLSKey string `json:"host_tls_key_p256"`
	} `json:"inputs"`
	Derived  map[string]string `json:"derived"`
	Messages struct {
		HelloReq    string `json:"hello_req"`
		HelloResp   string `json:"hello_resp"`
		ConfirmReq  string `json:"confirm_req"`
		ConfirmResp string `json:"confirm_resp"`
	} `json:"messages"`
}

func unhex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func loadPairVectors(t *testing.T) pairVectors {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "pair_vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v pairVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestFakePairingMatchesTailgateVectors seeds the fake with the vectors'
// host inputs and pairs with the vectors' app inputs: every pairing body
// must be byte-identical to what Tailgate's own code produced. This is what
// makes the fake a faithful stand-in for Tailgate.
func TestFakePairingMatchesTailgateVectors(t *testing.T) {
	v := loadPairVectors(t)
	tlsKey, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), unhex(t, v.Inputs.HostTLSKey))
	if err != nil {
		t.Fatal(err)
	}
	f := New(t, Options{
		Rand:     bytes.NewReader(unhex(t, v.Inputs.HostRandom)),
		Salt:     unhex(t, v.Inputs.Salt),
		HostSeed: unhex(t, v.Inputs.HostSeed),
		TLSKey:   tlsKey,
		Code:     v.Inputs.Code,
		// The vectors were made on Tailgate's default ports.
		FactsAPIPort: 8470, FactsTLSPort: 8471,
	})
	if got := hex.EncodeToString(f.Pin()); got != v.Derived["tls_pin"] {
		t.Fatalf("fake TLS pin %s, vector %s", got, v.Derived["tls_pin"])
	}

	var sawConfirm []byte
	p := &tailgate.Pairer{
		Rand:     bytes.NewReader(unhex(t, v.Inputs.AppRandom)),
		Identity: ed25519.NewKeyFromSeed(unhex(t, v.Inputs.AppSeed)),
		Name:     "NYMERIA-NCS", Version: "1.4.0",
		HTTP: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.HasSuffix(r.URL.Path, "/confirm") {
				b, _ := io.ReadAll(r.Body)
				sawConfirm = b
				r.Body = io.NopCloser(bytes.NewReader(b))
			}
			return http.DefaultTransport.RoundTrip(r)
		})},
	}
	ctx := context.Background()
	pd, err := p.Hello(ctx, f.APIURL(), v.Inputs.Code)
	if err != nil {
		t.Fatalf("hello: %v", err)
	}
	if got := string(f.LastHelloResp()); got != v.Messages.HelloResp {
		t.Errorf("fake hello_resp differs from Tailgate's:\n got %s\nwant %s", got, v.Messages.HelloResp)
	}
	if pd.CheckNumber != v.Derived["check"] {
		t.Errorf("check %s, want %s", pd.CheckNumber, v.Derived["check"])
	}
	paired, err := pd.Confirm(ctx)
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if string(sawConfirm) != v.Messages.ConfirmReq {
		t.Errorf("confirm_req differs from the vector")
	}
	if got := string(f.LastConfirmResp()); got != v.Messages.ConfirmResp {
		t.Errorf("fake confirm_resp differs from Tailgate's:\n got %s\nwant %s", got, v.Messages.ConfirmResp)
	}
	if hex.EncodeToString(paired.LinkKey) != v.Derived["link_key"] {
		t.Error("app link key differs from the vector")
	}
	appPub := ed25519.NewKeyFromSeed(unhex(t, v.Inputs.AppSeed)).Public().(ed25519.PublicKey)
	if hex.EncodeToString(f.LinkKey(appPub)) != v.Derived["link_key"] {
		t.Error("fake's link key differs from the vector")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newStore(t *testing.T) *store.SQLiteStore {
	t.Helper()
	s := store.NewSQLiteStore(filepath.Join(t.TempDir(), "tg.db"))
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestFakeWrongCodeBurnsAfterThreeTries(t *testing.T) {
	f := New(t, Options{})
	id := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	p := &tailgate.Pairer{Identity: id, Name: "NYMERIA-TEST", Version: "test"}
	ctx := context.Background()
	wants := []string{"2 tries left", "1 try", "Code used up"}
	for i, want := range wants {
		pd, err := p.Hello(ctx, f.APIURL(), "111122223333")
		if err != nil {
			t.Fatalf("hello %d: %v", i, err)
		}
		_, err = pd.Confirm(ctx)
		var ae *tailgate.APIError
		if !errors.As(err, &ae) || ae.Field != "code" || !strings.Contains(ae.Message, strings.Split(want, " ")[0]) {
			t.Errorf("try %d: %v, want %q", i, err, want)
		}
		// tries_left carries the count (apps.md §3.3 at ca66b76).
		if ae != nil && (ae.TriesLeft == nil || *ae.TriesLeft != 2-i) {
			t.Errorf("try %d: tries_left %v, want %d", i, ae.TriesLeft, 2-i)
		}
	}
	if _, err := p.Hello(ctx, f.APIURL(), f.Code()); err == nil {
		t.Error("hello after the code burned should be 404")
	}
}

func TestFakePairHelperAndDiscovery(t *testing.T) {
	f := New(t, Options{})
	st := newStore(t)
	id := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{9}, 32))
	l := f.Pair(t, st, id, false)
	if !bytes.Equal(l.TLSPin, f.Pin()) || l.APIPort != f.APIPort() || l.AppTLSPort != f.TLSPort() || l.Host != "127.0.0.1" {
		t.Errorf("link = %+v", l)
	}
	if !f.Linked(id.Public().(ed25519.PublicKey)) {
		t.Error("fake holds no link")
	}
	d, err := tailgate.Discover(context.Background(), tailgate.PlainHTTPClient(3*time.Second), f.Host(), f.APIPort())
	if err != nil || d.AppTLSPort != f.TLSPort() || d.Fingerprint != tailgate.Fingerprint(f.HostIDPub()) {
		t.Errorf("discover = %+v, %v", d, err)
	}
	// The board is on the API port at "/" today (apps.md §2 at ca66b76).
	if d != nil && (d.WebPort != f.APIPort() || d.WebPath != "/") {
		t.Errorf("web_port %d web_path %q, want %d /", d.WebPort, d.WebPath, f.APIPort())
	}
	for _, tc := range []struct {
		opts Options
		port int
		path string
	}{{Options{WebPort: 8480, WebPath: "/board/"}, 8480, "/board/"}, {Options{NoWebLocation: true}, 0, ""}} {
		f2 := New(t, tc.opts)
		d, err := tailgate.Discover(context.Background(), tailgate.PlainHTTPClient(3*time.Second), f2.Host(), f2.APIPort())
		if err != nil || d.WebPort != tc.port || d.WebPath != tc.path {
			t.Errorf("%+v: discover = %+v, %v", tc.opts, d, err)
		}
	}
}

// TestFakePairingAnswerBytes: a successful hello or confirm is the bare JSON
// value; every error answer ends in "\n" (apps.md §1 at ca66b76).
func TestFakePairingAnswerBytes(t *testing.T) {
	f := New(t, Options{})
	post := func(path string, body []byte) (int, []byte) {
		t.Helper()
		resp, err := http.Post(f.APIURL()+path, "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, b
	}
	id := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{8}, 32))
	p := &tailgate.Pairer{Identity: id, Name: "NYMERIA-TEST", Version: "test"}
	pd, err := p.Hello(context.Background(), f.APIURL(), f.Code())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pd.Confirm(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"hello": f.LastHelloResp(), "confirm": f.LastConfirmResp()} {
		if len(b) == 0 || b[len(b)-1] != '}' {
			t.Errorf("%s 200 = %q, want the bare JSON value", name, b)
		}
	}
	for _, path := range []string{"/api/v1/app/hello", "/api/v1/app/confirm"} {
		status, b := post(path, []byte("{"))
		if status < 400 || !bytes.HasSuffix(b, []byte("}\n")) {
			t.Errorf("%s error = %d %q, want a body ending in \\n", path, status, b)
		}
	}
}

// TestFakePairingToleratesNewline: Nymeria hashes what arrived, so a
// Tailgate whose pairing answers did end in "\n" still pairs.
func TestFakePairingToleratesNewline(t *testing.T) {
	f := New(t, Options{PairingNewline: true})
	st := newStore(t)
	id := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{6}, 32))
	f.Pair(t, st, id, false)
	if b := f.LastHelloResp(); !bytes.HasSuffix(b, []byte("}\n")) {
		t.Errorf("hello answer %q lacks the newline the option asks for", b)
	}
	if !f.Linked(id.Public().(ed25519.PublicKey)) {
		t.Error("not paired")
	}
}
