package tailgate_test

import (
	"bytes"
	"crypto/sha256"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

// Stub nodes that always give one answer, for the client's error paths
// that the fake (a well-behaved Tailgate) never produces.

var stubKey = bytes.Repeat([]byte{0x5A}, 32)

// signFunc returns the Tailgate-App-Resp header for an answer ("" none).
type signFunc func(reqMAC []byte, status int, body []byte) string

func signStub(reqMAC []byte, status int, body []byte) string {
	return tailgate.RespHeaderValue(tailgate.ResponseMAC(stubKey, status, reqMAC, body))
}

func signWrongKey(reqMAC []byte, status int, body []byte) string {
	return tailgate.RespHeaderValue(tailgate.ResponseMAC(bytes.Repeat([]byte{1}, 32), status, reqMAC, body))
}

func signWrongReq(_ []byte, status int, body []byte) string {
	return tailgate.RespHeaderValue(tailgate.ResponseMAC(stubKey, status, make([]byte, 32), body))
}

func stubHandler(status int, body string, sign signFunc, hits *atomic.Int32) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		h, err := tailgate.ParseRequestHeader(r.Header.Get(tailgate.HeaderRequest))
		if err == nil && sign != nil {
			w.Header().Set(tailgate.HeaderResponse, sign(h.MAC, status, []byte(body)))
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	})
}

func stubServer(t *testing.T, status int, body string, sign signFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	hits := &atomic.Int32{}
	srv := httptest.NewServer(stubHandler(status, body, sign, hits))
	t.Cleanup(srv.Close)
	return srv, hits
}

func stubTLSServer(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	hits := &atomic.Int32{}
	srv := httptest.NewTLSServer(stubHandler(status, body, signStub, hits))
	t.Cleanup(srv.Close)
	return srv, hits
}

func certPin(srv *httptest.Server) []byte {
	sum := sha256.Sum256(srv.Certificate().RawSubjectPublicKeyInfo)
	return sum[:]
}

func hostPortOf(t *testing.T, u string) (string, int) {
	t.Helper()
	for _, p := range []string{"http://", "https://"} {
		if len(u) > len(p) && u[:len(p)] == p {
			u = u[len(p):]
		}
	}
	h, p, err := net.SplitHostPort(u)
	if err != nil {
		t.Fatal(err)
	}
	n, _ := strconv.Atoi(p)
	return h, n
}

// plainLink stores (replacing) a plain link to a stub server and returns
// it; tlsPort is where a move to TLS would go.
func plainLink(t *testing.T, st store.Store, srv *httptest.Server, tlsPort int) *store.TailgateLink {
	t.Helper()
	host, port := hostPortOf(t, srv.URL)
	l := store.TailgateLink{
		Address: host, Host: host, APIPort: port, AppTLSPort: tlsPort, Name: "stub",
		PeerIDPub: bytes.Repeat([]byte{1}, 32), TLSPin: bytes.Repeat([]byte{2}, 32), LinkKey: stubKey,
		CheckNumber: "000000", Scopes: []string{"read", "dial"}, HostAllowsPlain: true, AppAllowsPlain: true,
	}
	if err := st.CreateTailgateLink(l); err != nil {
		t.Fatal(err)
	}
	return &l
}
