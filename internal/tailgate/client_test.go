package tailgate_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
)

func newStore(t *testing.T) *store.SQLiteStore {
	t.Helper()
	s := store.NewSQLiteStore(filepath.Join(t.TempDir(), "tg.db"))
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func appKey(b byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, 32))
}

func pubOf(k ed25519.PrivateKey) []byte { return k.Public().(ed25519.PublicKey) }

// pairedClient pairs a fresh app identity with the fake and returns a
// client on the stored link.
func pairedClient(t *testing.T, f *tailgatetest.Fake, allowPlain bool) (*tailgate.Client, *store.SQLiteStore, ed25519.PrivateKey) {
	t.Helper()
	st := newStore(t)
	id := appKey(3)
	l := f.Pair(t, st, id, allowPlain)
	c := tailgate.NewClient(&l, id, st, tailgate.NewHTTPClient(l.TLSPin, 3*time.Second))
	return c, st, id
}

func storedSeq(t *testing.T, st store.Store) int64 {
	t.Helper()
	l, err := st.LoadTailgateLink()
	if err != nil || l == nil {
		t.Fatalf("load link: %v", err)
	}
	return l.SeqOut
}

func TestClientSnapshotOverPinnedTLS(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgate.Snapshot{Roles: []tailgate.SnapRole{{ID: 12, Number: "1012", Name: "SAG 2", Kind: "sag"}}})
	c, st, _ := pairedClient(t, f, false)
	snap, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Roles) != 1 || snap.Roles[0].Number != "1012" || snap.Link == nil || snap.Link.Transport != "tls" {
		t.Errorf("snapshot = %+v", snap)
	}
	reqs := f.Requests()
	if len(reqs) != 1 || !reqs[0].TLS || reqs[0].Target != "/api/v1/app/snapshot" || reqs[0].Seq != 1 {
		t.Errorf("requests = %+v", reqs)
	}
	if storedSeq(t, st) != 1 {
		t.Errorf("seq_out = %d, want 1", storedSeq(t, st))
	}
}

func TestClientPersistsSeqBeforeSending(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, st, _ := pairedClient(t, f, false)
	var mu sync.Mutex
	var seen []string
	f.OnRequest(func(r tailgatetest.Request) {
		// Tailgate is handling seq r.Seq: Nymeria must already have it on disk.
		got := storedSeq(t, st)
		mu.Lock()
		defer mu.Unlock()
		if got < r.Seq {
			seen = append(seen, r.Target)
		}
	})
	for i := 0; i < 3; i++ {
		if _, err := c.Snapshot(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(seen) != 0 {
		t.Errorf("seq not stored before send for %v", seen)
	}
	var last int64
	for _, r := range f.Requests() {
		if r.Seq <= last {
			t.Errorf("seq %d after %d: not strictly increasing", r.Seq, last)
		}
		last = r.Seq
	}
}

func TestClientStaleSeqResyncsAndRetriesOnce(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, st, id := pairedClient(t, f, false)
	// Nymeria was restored from an old backup: Tailgate is far ahead.
	f.SetSeqIn(pubOf(id), 1041)
	if _, err := c.Snapshot(context.Background()); err != nil {
		t.Fatalf("snapshot after resync: %v", err)
	}
	if got := storedSeq(t, st); got != 1042 {
		t.Errorf("seq_out = %d, want 1042", got)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || reqs[0].Status != 409 || reqs[1].Seq != 1042 || reqs[1].Status != 200 {
		t.Errorf("requests = %+v", reqs)
	}
}

func TestClientSecondStaleSeqIsAnError(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	srv, hits := stubServer(t, 409, `{"error":"stale seq","seq_in":5000}`, signStub)
	c := tailgate.NewClient(plainLink(t, st, srv, 1), appKey(3), st, http.DefaultClient)
	_, err := c.Snapshot(context.Background())
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 409 || !ae.Signed || ae.SeqIn != 5000 {
		t.Errorf("err = %v", err)
	}
	if n := hits.Load(); n != 2 {
		t.Errorf("%d requests: the client retries a stale seq once only", n)
	}
	if got := storedSeq(t, st); got != 5001 {
		t.Errorf("seq_out = %d, want 5001 (raised to seq_in, then one more)", got)
	}
}

func TestClientRejectsBadResponseMAC(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	// Signed with a key Tailgate doesn't hold: Tailgate answers unsigned 401.
	f := tailgatetest.New(t, tailgatetest.Options{})
	l := f.Pair(t, st, appKey(3), false)
	l.LinkKey = bytes.Repeat([]byte{0xEE}, 32)
	c := tailgate.NewClient(&l, appKey(3), st, tailgate.NewHTTPClient(l.TLSPin, 3*time.Second))
	if _, err := c.Snapshot(context.Background()); !errors.Is(err, tailgate.ErrUnauthorized) {
		t.Errorf("err = %v, want ErrUnauthorized", err)
	}

	// Answers whose MAC is missing or made with the wrong key: the body
	// never reaches the caller.
	for name, sign := range map[string]signFunc{"unsigned": nil, "wrong key": signWrongKey, "wrong req mac": signWrongReq} {
		srv, _ := stubServer(t, 200, `{"as_of":1,"roles":[{"number":"666"}]}`, sign)
		c := tailgate.NewClient(plainLink(t, st, srv, 1), appKey(3), st, http.DefaultClient)
		snap, err := c.Snapshot(context.Background())
		if !errors.Is(err, tailgate.ErrBadResponseMAC) || snap != nil {
			t.Errorf("%s answer: snap %+v err %v", name, snap, err)
		}
	}
}

func TestClientUnsignedErrors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		want   error
	}{
		{401, tailgate.ErrUnauthorized},
		{410, tailgate.ErrUnlinked},
		{429, tailgate.ErrThrottled},      // bad-signature limit (apps.md §5.3 step 3)
		{403, tailgate.ErrBadResponseMAC}, // anything else unsigned is dropped
		{503, tailgate.ErrBadResponseMAC},
	}
	st := newStore(t)
	for _, tc := range cases {
		srv, _ := stubServer(t, tc.status, `{"error":"x"}`, nil)
		c := tailgate.NewClient(plainLink(t, st, srv, 1), appKey(3), st, http.DefaultClient)
		if _, err := c.Snapshot(context.Background()); !errors.Is(err, tc.want) {
			t.Errorf("unsigned %d: err %v, want %v", tc.status, err, tc.want)
		}
	}
}

// An unsigned 429 only ever slows Nymeria down: its Retry-After is honoured
// but capped, since on a plain link it may be forged.
func TestClientUnsigned429RetryAfter(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{{"12", 12 * time.Second}, {"86400", tailgate.MaxUnsignedRetryAfter}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", tc.header)
			w.WriteHeader(429)
		}))
		t.Cleanup(srv.Close)
		c := tailgate.NewClient(plainLink(t, st, srv, 1), appKey(3), st, http.DefaultClient)
		_, err := c.Snapshot(context.Background())
		var ae *tailgate.APIError
		if !errors.Is(err, tailgate.ErrThrottled) || !errors.As(err, &ae) || ae.Signed || ae.RetryAfter != tc.want {
			t.Errorf("Retry-After %s: err %v (%+v), want unsigned throttle waiting %v", tc.header, err, ae, tc.want)
		}
	}
}

func TestClientUnlinkedAfterRevoke(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, _, _ := pairedClient(t, f, false)
	f.Revoke()
	_, err := c.Snapshot(context.Background())
	var ae *tailgate.APIError
	if !errors.Is(err, tailgate.ErrUnlinked) || !errors.As(err, &ae) || ae.Signed {
		t.Errorf("err = %v, want unsigned ErrUnlinked", err)
	}
}

func TestClientPlainLinkMovesToTLSOn426(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	c, st, _ := pairedClient(t, f, true)
	if !c.Plain() {
		t.Fatal("both sides allow plain: link should be plain")
	}
	// Tailgate's admin turns plain off: the plain port answers a signed 426.
	f.SetHostAllowsPlain(false)
	if _, err := c.Snapshot(context.Background()); err != nil {
		t.Fatalf("snapshot after 426: %v", err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || reqs[0].Status != 426 || reqs[0].TLS || !reqs[1].TLS || reqs[1].Status != 200 {
		t.Errorf("requests = %+v", reqs)
	}
	// A 426 uses up its seq (apps.md, bebb90f): the TLS resend is fresh.
	if len(reqs) == 2 && reqs[1].Seq <= reqs[0].Seq {
		t.Errorf("TLS resend reused seq %d after 426 at %d", reqs[1].Seq, reqs[0].Seq)
	}
	if c.Plain() {
		t.Error("client still plain after 426")
	}
	l, _ := st.LoadTailgateLink()
	if l.HostAllowsPlain {
		t.Error("HostAllowsPlain not persisted false after 426")
	}
}

func TestClient426OnTLSIsEncryptedOnly(t *testing.T) {
	t.Parallel()
	// Both ports answer 426: plain → 426 → one retry over TLS → 426 again.
	st := newStore(t)
	tlsSrv, tlsHits := stubTLSServer(t, 426, `{"error":"this link is encrypted"}`)
	_, tlsPort := hostPortOf(t, tlsSrv.URL)
	// The 426 names the TLS port to move to; the stored one is stale.
	srv, hits := stubServer(t, 426, fmt.Sprintf(`{"error":"this link is encrypted","app_tls_port":%d}`, tlsPort), signStub)
	l := plainLink(t, st, srv, 1)
	l.TLSPin = certPin(tlsSrv)
	c := tailgate.NewClient(l, appKey(3), st, tailgate.NewHTTPClient(l.TLSPin, 3*time.Second))
	_, err := c.Snapshot(context.Background())
	var ae *tailgate.APIError
	if !errors.Is(err, tailgate.ErrEncryptedOnly) || !errors.As(err, &ae) || ae.Message != "Tailgate keeps this link encrypted." {
		t.Errorf("err = %v", err)
	}
	if hits.Load() != 1 || tlsHits.Load() != 1 {
		t.Errorf("plain %d, tls %d requests; want 1 and 1", hits.Load(), tlsHits.Load())
	}
}

func TestClientRateLimitRetryAfter(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, _, _ := pairedClient(t, f, false)
	f.RateLimitNext(7 * time.Second)
	_, err := c.Snapshot(context.Background())
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != 7*time.Second || !ae.Signed {
		t.Errorf("err = %v (%+v)", err, ae)
	}
}

func TestClientDialUnlinkTransport(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	c, st, id := pairedClient(t, f, false)
	ctx := context.Background()

	req := tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria Lopez", Callsign: "KD4VVC", Licensed: true}, Ref: "n-7f3a"}
	resp, err := c.Dial(ctx, req)
	if err != nil || resp.Ref != "n-7f3a" || resp.RingTimeout != 30 {
		t.Fatalf("dial = %+v, %v", resp, err)
	}
	// Same ref again: the first answer, nothing dialled twice on Tailgate.
	if resp2, err := c.Dial(ctx, req); err != nil || *resp2 != *resp {
		t.Errorf("repeat dial = %+v, %v", resp2, err)
	}

	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 409, map[string]string{"error": "2101 is on a call."}
	})
	req.Ref = "n-busy"
	_, err = c.Dial(ctx, req)
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 409 || ae.Message != "2101 is on a call." {
		t.Errorf("busy dial err = %v", err)
	}
	// A refused ref is not kept (apps.md §8.1): once the phone is free the
	// same ref is dialled for real.
	f.DialFunc(nil)
	if resp3, err := c.Dial(ctx, req); err != nil || resp3.Ref != "n-busy" {
		t.Errorf("retried refused ref = %+v, %v", resp3, err)
	}

	// Turn plain on (must go over TLS); the link becomes plain.
	tr, err := c.SetTransport(ctx, true)
	if err != nil || tr.Transport != "plain" || !tr.AppAllowsPlain {
		t.Fatalf("transport = %+v, %v", tr, err)
	}
	if !c.Plain() {
		t.Error("client not plain after transport")
	}
	l, _ := st.LoadTailgateLink()
	if !l.AppAllowsPlain || !l.HostAllowsPlain {
		t.Errorf("flags not persisted: %+v", l)
	}
	last := f.Requests()[len(f.Requests())-1]
	if !last.TLS || last.Target != "/api/v1/app/transport" {
		t.Errorf("plain turned on over %+v", last)
	}

	if err := c.Unlink(ctx, "removed in Nymeria"); err != nil {
		t.Fatalf("unlink: %v", err)
	}
	if f.Linked(pubOf(id)) {
		t.Error("fake still linked after unlink")
	}
}

func TestClientDialScope(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{Scopes: []string{"read"}})
	c, _, _ := pairedClient(t, f, false)
	_, err := c.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}, Ref: "r1"})
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 403 || !strings.Contains(ae.Message, "can't place calls") || ae.Field != "scopes" {
		t.Errorf("err = %v", err)
	}
}

func TestClientPinMismatchNeverFallsBackToPlain(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	st := newStore(t)
	id := appKey(3)
	l := f.Pair(t, st, id, false)
	l.TLSPin = bytes.Repeat([]byte{0x11}, 32) // the certificate "changed"
	c := tailgate.NewClient(&l, id, st, tailgate.NewHTTPClient(l.TLSPin, 3*time.Second))
	_, err := c.Snapshot(context.Background())
	if !errors.Is(err, tailgate.ErrPinMismatch) {
		t.Errorf("err = %v, want ErrPinMismatch", err)
	}
	for _, r := range f.Requests() {
		if !r.TLS {
			t.Errorf("fell back to plain: %+v", r)
		}
	}
}

func TestClientHungNodeTimesOut(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, _, _ := pairedClient(t, f, false)
	c.Timeout = 200 * time.Millisecond
	f.Hang()
	start := time.Now()
	_, err := c.Snapshot(context.Background())
	if err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("hung node: err %v after %v", err, time.Since(start))
	}
}

func TestClientStreamOpenVerifiesHeader(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, _, _ := pairedClient(t, f, false)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	conn, err := c.OpenStream(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Body.Close()
	if len(conn.ReqMAC) != 32 {
		t.Errorf("stream request MAC %x", conn.ReqMAC)
	}
	reqs := f.Requests()
	if reqs[len(reqs)-1].Target != "/api/v1/app/stream?ping=1" {
		t.Errorf("target %q", reqs[len(reqs)-1].Target)
	}
}

func TestClientStreamOpenRejectsBadHeaderMAC(t *testing.T) {
	t.Parallel()
	st := newStore(t)
	for name, sign := range map[string]signFunc{"unsigned": nil, "wrong key": signWrongKey} {
		srv, _ := stubServer(t, 200, "", sign)
		c := tailgate.NewClient(plainLink(t, st, srv, 1), appKey(3), st, http.DefaultClient)
		if _, err := c.OpenStream(context.Background(), 5); !errors.Is(err, tailgate.ErrBadResponseMAC) {
			t.Errorf("%s stream answer: err %v", name, err)
		}
	}
}
