package tailgatetest

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/tailgate"
)

// rawApp signs requests by hand so the tests can send what the real
// client never would (replayed seqs, bad MACs, huge bodies).
type rawApp struct {
	t   *testing.T
	f   *Fake
	id  ed25519.PrivateKey
	key []byte
	tls *http.Client
}

type rawAnswer struct {
	status int
	body   []byte
	hdr    http.Header
	reqMAC []byte
}

func newRawApp(t *testing.T, f *Fake, appPlain bool) *rawApp {
	t.Helper()
	st := newStore(t)
	id := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{4}, 32))
	l := f.Pair(t, st, id, appPlain)
	return &rawApp{t: t, f: f, id: id, key: l.LinkKey, tls: tailgate.NewHTTPClient(l.TLSPin, 3*time.Second)}
}

func (a *rawApp) pub() []byte { return a.id.Public().(ed25519.PublicKey) }

// send signs method+target+body with seq and sends it on the plain or TLS
// port. mutateHdr may replace the signed header ("" removes it).
func (a *rawApp) send(onTLS bool, method, target string, seq int64, body []byte, mutateHdr func(string) string) rawAnswer {
	a.t.Helper()
	base, hc := a.f.APIURL(), http.DefaultClient
	if onTLS {
		base, hc = fmt.Sprintf("https://127.0.0.1:%d", a.f.TLSPort()), a.tls
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, base+target, rd)
	if err != nil {
		a.t.Fatal(err)
	}
	mac := tailgate.RequestMAC(a.key, method, target, seq, body)
	hdr := tailgate.HeaderValue(a.pub(), seq, mac)
	if mutateHdr != nil {
		hdr = mutateHdr(hdr)
	}
	if hdr != "" {
		req.Header.Set(tailgate.HeaderRequest, hdr)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return rawAnswer{status: resp.StatusCode, body: b, hdr: resp.Header, reqMAC: mac}
}

func (a *rawApp) dial(seq int64, req tailgate.DialRequest) rawAnswer {
	a.t.Helper()
	b, _ := json.Marshal(req)
	return a.send(true, http.MethodPost, "/api/v1/app/dial", seq, b, nil)
}

// signedOK: the answer carries a verifying MAC and ends with "\n".
func (a *rawApp) signedOK(r rawAnswer) bool {
	if err := tailgate.VerifyResponse(a.key, r.status, r.reqMAC, r.body, r.hdr.Get(tailgate.HeaderResponse)); err != nil {
		return false
	}
	return len(r.body) == 0 || bytes.HasSuffix(r.body, []byte("\n"))
}

func errOf(t *testing.T, r rawAnswer) tailgate.ErrorBody {
	t.Helper()
	var eb tailgate.ErrorBody
	if err := json.Unmarshal(r.body, &eb); err != nil {
		t.Fatalf("error body %q: %v", r.body, err)
	}
	return eb
}

// TestFakeCheckOrder walks the bebb90f ladder (apps.md §5.3): header 401
// → unknown key 410 → body 413 → MAC 401 (all unsigned) → seq 409 → seq
// stored → transport 426 (signed, seq used up) → scope 403.
func TestFakeCheckOrder(t *testing.T) {
	f := New(t, Options{})
	a := newRawApp(t, f, false) // host and app refuse plain: TLS only
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{5}, 32))
	tlsPort := f.TLSPort()
	snap := "/api/v1/app/snapshot"

	steps := []struct {
		name   string
		run    func() rawAnswer
		status int
		signed bool
		check  func(t *testing.T, r rawAnswer)
	}{
		{"no header", func() rawAnswer {
			return a.send(false, "GET", snap, 1, nil, func(string) string { return "" })
		}, 401, false, nil},
		{"unknown key", func() rawAnswer {
			return a.send(false, "GET", snap, 1, nil, func(string) string {
				return tailgate.HeaderValue(other.Public().(ed25519.PublicKey), 1, make([]byte, 32))
			})
		}, 410, false, nil},
		{"body over 16 KiB", func() rawAnswer {
			return a.send(false, "POST", "/api/v1/app/dial", 1, bytes.Repeat([]byte("x"), 16<<10+1), nil)
		}, 413, false, func(t *testing.T, r rawAnswer) {
			if errOf(t, r).Error != "request too large" {
				t.Errorf("body %s", r.body)
			}
		}},
		{"bad mac", func() rawAnswer {
			return a.send(false, "GET", snap, 1, nil, func(string) string {
				return tailgate.HeaderValue(a.pub(), 1, make([]byte, 32))
			})
		}, 401, false, nil},
		{"plain refused: 426 uses up seq 5", func() rawAnswer {
			return a.send(false, "GET", snap, 5, nil, nil)
		}, 426, true, func(t *testing.T, r rawAnswer) {
			want := fmt.Sprintf("{\"app_allows_plain\":false,\"app_tls_port\":%d,\"error\":\"this link is encrypted\",\"host_allows_plain\":false}\n", tlsPort)
			if string(r.body) != want {
				t.Errorf("426 body %q, want %q", r.body, want)
			}
			if got := f.SeqIn(a.pub()); got != 5 {
				t.Errorf("seq_in = %d after 426, want 5", got)
			}
		}},
		{"resending seq 5 on TLS is stale", func() rawAnswer {
			return a.send(true, "GET", snap, 5, nil, nil)
		}, 409, true, func(t *testing.T, r rawAnswer) {
			if eb := errOf(t, r); eb.Error != "stale seq" || eb.SeqIn != 5 || eb.Field != "" {
				t.Errorf("409 body %+v", eb)
			}
		}},
		{"replay on the plain port: seq before transport", func() rawAnswer {
			return a.send(false, "GET", snap, 5, nil, nil)
		}, 409, true, nil},
		{"fresh seq on TLS", func() rawAnswer {
			return a.send(true, "GET", snap, 6, nil, nil)
		}, 200, true, func(t *testing.T, r rawAnswer) {
			var s tailgate.Snapshot
			if err := json.Unmarshal(r.body, &s); err != nil || s.Link == nil || s.Link.Transport != "tls" {
				t.Errorf("snapshot %s: %v", r.body, err)
			}
		}},
		{"no read scope", func() rawAnswer {
			f.SetScopes([]string{"dial"})
			return a.send(true, "GET", snap, 7, nil, nil)
		}, 403, true, func(t *testing.T, r rawAnswer) {
			if eb := errOf(t, r); eb.Error != "This app link can't read the board." || eb.Field != "scopes" {
				t.Errorf("403 body %+v", eb)
			}
		}},
		{"no dial scope", func() rawAnswer {
			f.SetScopes([]string{"read"})
			return a.dial(8, tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}, Ref: "r1"})
		}, 403, true, func(t *testing.T, r rawAnswer) {
			if eb := errOf(t, r); eb.Error != "This app link can't place calls." || eb.Field != "scopes" {
				t.Errorf("403 body %+v", eb)
			}
		}},
		{"link rate", func() rawAnswer {
			f.RateLimitNext(4 * time.Second)
			return a.send(true, "GET", snap, 9, nil, nil)
		}, 429, true, func(t *testing.T, r rawAnswer) {
			if eb := errOf(t, r); eb.Error != "too many requests from this app link; try again shortly" || r.hdr.Get("Retry-After") != "4" {
				t.Errorf("429 body %+v, Retry-After %q", eb, r.hdr.Get("Retry-After"))
			}
		}},
	}
	for _, s := range steps {
		r := s.run()
		if r.status != s.status {
			t.Fatalf("%s: status %d (%s), want %d", s.name, r.status, r.body, s.status)
		}
		hasMAC := r.hdr.Get(tailgate.HeaderResponse) != ""
		if hasMAC != s.signed {
			t.Errorf("%s: signed = %v, want %v", s.name, hasMAC, s.signed)
		}
		if s.signed && !a.signedOK(r) {
			t.Errorf("%s: answer does not verify or lacks the newline: %q", s.name, r.body)
		}
		if s.check != nil {
			s.check(t, r)
		}
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testClock) add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func dialReq(ref, from string) tailgate.DialRequest {
	return tailgate.DialRequest{From: from, To: "1012", By: tailgate.DialBy{Name: "Maria Lopez", Callsign: "KD4VVC", Licensed: true}, Ref: ref}
}

// TestFakeDialRefs: only an accepted ref is replayed; a refused ref may be
// retried; a repeat while the first is still being answered gets 429
// (apps.md §8.1).
func TestFakeDialRefs(t *testing.T) {
	f := New(t, Options{})
	f.SetSnapshot(DialableSnapshot())
	a := newRawApp(t, f, false)

	first := a.dial(1, dialReq("n-a", "2101"))
	if first.status != 202 || !a.signedOK(first) {
		t.Fatalf("dial = %d %s", first.status, first.body)
	}
	again := a.dial(2, dialReq("n-a", "2101"))
	if again.status != 202 || !bytes.Equal(again.body, first.body) || len(f.Dials()) != 1 {
		t.Errorf("repeat of an accepted ref = %d %s, dials %d", again.status, again.body, len(f.Dials()))
	}

	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 409, map[string]string{"error": "2102 is on a call.", "field": "from"}
	})
	if r := a.dial(3, dialReq("n-b", "2102")); r.status != 409 || errOf(t, r).Field != "from" {
		t.Fatalf("busy = %d %s", r.status, r.body)
	}
	f.DialFunc(nil)
	if r := a.dial(4, dialReq("n-b", "2102")); r.status != 202 || len(f.Dials()) != 3 {
		t.Errorf("retry of a refused ref = %d %s, dials %d (want dialled again)", r.status, r.body, len(f.Dials()))
	}

	// A concurrent repeat while the first is in the dial itself.
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		entered <- struct{}{}
		<-release
		return 0, nil
	})
	done := make(chan rawAnswer, 1)
	go func() { done <- a.dial(5, dialReq("n-c", "2103")) }()
	<-entered
	if r := a.dial(6, dialReq("n-c", "2103")); r.status != 429 || !a.signedOK(r) || r.hdr.Get("Retry-After") != "1" ||
		errOf(t, r) != (tailgate.ErrorBody{Error: "This request is still being answered; try again shortly.", Field: "ref"}) {
		t.Errorf("concurrent repeat = %d %s (Retry-After %q), want 429 field ref", r.status, r.body, r.hdr.Get("Retry-After"))
	}
	close(release)
	if r := <-done; r.status != 202 {
		t.Errorf("first of the concurrent pair = %d %s", r.status, r.body)
	}
}

// TestFakeDialRate: 6 dials that rang per minute per link; refused dials
// don't count; a phone stays in flight until its final callfrom.
func TestFakeDialRate(t *testing.T) {
	clk := &testClock{now: time.Unix(1764770000, 0)}
	f := New(t, Options{Now: clk.Now})
	f.SetSnapshot(DialableSnapshot())
	a := newRawApp(t, f, false)
	seq := int64(0)
	next := func() int64 { seq++; return seq }

	// Refused dials first: they don't count toward the 6.
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 422, map[string]string{"error": "2101 isn't registered: its phone is off or out of range.", "field": "from"}
	})
	for i := 0; i < 3; i++ {
		if r := a.dial(next(), dialReq(fmt.Sprintf("x-%d", i), "2101")); r.status != 422 {
			t.Fatalf("refused dial = %d %s", r.status, r.body)
		}
	}
	f.DialFunc(nil)

	// A phone with a dial in progress can't dial again until it ends.
	if r := a.dial(next(), dialReq("r-0", "2101")); r.status != 202 {
		t.Fatalf("dial = %d %s", r.status, r.body)
	}
	r := a.dial(next(), dialReq("r-0b", "2101"))
	if r.status != 429 || errOf(t, r) != (tailgate.ErrorBody{Error: "A call from 2101 is still in progress; try again when it ends.", Field: "from"}) || r.hdr.Get("Retry-After") == "" {
		t.Errorf("second dial from a busy phone = %d %s (Retry-After %q)", r.status, r.body, r.hdr.Get("Retry-After"))
	}
	f.PushCallFrom(tailgate.CallFrom{Ref: "r-0", State: tailgate.CallNoAnswer})

	for i := 1; i < 6; i++ {
		ref := fmt.Sprintf("r-%d", i)
		if r := a.dial(next(), dialReq(ref, "2101")); r.status != 202 {
			t.Fatalf("dial %d = %d %s", i, r.status, r.body)
		}
		f.PushCallFrom(tailgate.CallFrom{Ref: ref, State: tailgate.CallBridged, CallID: "b-" + ref})
		clk.add(time.Second)
	}
	r = a.dial(next(), dialReq("r-6", "2101"))
	if r.status != 429 || !a.signedOK(r) || errOf(t, r) != (tailgate.ErrorBody{Error: "Too many calls from this app; try again in a minute."}) {
		t.Fatalf("7th dial in a minute = %d %s, want 429 without a field", r.status, r.body)
	}
	if ra, _ := strconv.Atoi(r.hdr.Get("Retry-After")); ra < 1 || ra > 60 {
		t.Errorf("Retry-After = %q", r.hdr.Get("Retry-After"))
	}
	clk.add(61 * time.Second)
	if r := a.dial(next(), dialReq("r-7", "2101")); r.status != 202 {
		t.Errorf("dial after the minute = %d %s", r.status, r.body)
	}
}

// TestFakeDialChecks: every refusal of apps.md §8.1, in Tailgate's order
// (ref, by, from, to, phone system, presence, ..., the dial itself).
func TestFakeDialChecks(t *testing.T) {
	type mut func(*tailgate.Snapshot)
	cases := []struct {
		name   string
		body   string // raw body, "" = marshal req
		req    tailgate.DialRequest
		snap   mut
		status int
		field  string
		msg    string
	}{
		{"invalid json", "{", tailgate.DialRequest{}, nil, 400, "", "invalid JSON"},
		{"bad ref", "", dialReq("bad ref!", "2101"), nil, 400, "ref", "ref: 1 to 32 of A-Z a-z 0-9 _ -"},
		{"bad ref before bad from", "", dialReq("", "abc"), nil, 400, "ref", "ref: 1 to 32 of A-Z a-z 0-9 _ -"},
		{"no by.name", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1"}, nil, 400, "by", "by.name: 1 to 64 printable characters"},
		{"by.name with NBSP", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1", By: tailgate.DialBy{Name: "Maria\u00a0Lopez"}}, nil, 400, "by", "by.name: 1 to 64 printable characters"},
		{"by.name with a control", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1", By: tailgate.DialBy{Name: "Maria\tLopez"}}, nil, 400, "by", "by.name: 1 to 64 printable characters"},
		{"by.name all spaces", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1", By: tailgate.DialBy{Name: "   "}}, nil, 400, "by", "by.name: 1 to 64 printable characters"},
		{"by.name 65 characters", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1", By: tailgate.DialBy{Name: strings.Repeat("é", 65)}}, nil, 400, "by", "by.name: 1 to 64 printable characters"},
		{"bad by.callsign", "", tailgate.DialRequest{From: "2101", To: "1012", Ref: "r1", By: tailgate.DialBy{Name: "M", Callsign: "kd4vvc"}}, nil, 400, "by", "by.callsign: up to 12 of A-Z 0-9 /"},
		{"from not a number", "", dialReq("r1", "desk"), nil, 400, "from", "That isn't a phone on this node."},
		{"from unknown", "", dialReq("r1", "2999"), nil, 400, "from", "2999 isn't a phone on this node."},
		{"from turned off", "", dialReq("r1", "2101"), func(s *tailgate.Snapshot) { s.Phones[0].Enabled = false }, 400, "from", "2101 isn't a phone on this node."},
		{"to not a role", "", tailgate.DialRequest{From: "2101", To: "2109", Ref: "r1", By: tailgate.DialBy{Name: "M"}}, nil, 400, "to", "Only role numbers can be called from an app."},
		{"no active event", "", dialReq("r1", "2101"), func(s *tailgate.Snapshot) { s.Event.Active = false }, 400, "to", "Only role numbers can be called from an app."},
		{"to before phone system", "", tailgate.DialRequest{From: "2101", To: "2109", Ref: "r1", By: tailgate.DialBy{Name: "M"}}, func(s *tailgate.Snapshot) { s.Node.PbxUp = false }, 400, "to", "Only role numbers can be called from an app."},
		{"phone system down", "", dialReq("r1", "2101"), func(s *tailgate.Snapshot) { s.Node.PbxUp = false; s.Presence[0].State = "offline" }, 503, "", "The phone system is offline: use the radio net."},
		{"from offline", "", dialReq("r1", "2101"), func(s *tailgate.Snapshot) { s.Presence[0].State = "offline" }, 422, "from", "2101 isn't registered: its phone is off or out of range."},
		{"from on a call", "", dialReq("r1", "2101"), func(s *tailgate.Snapshot) {
			s.Calls = []tailgate.SnapCall{{ID: "b-1", Parties: []tailgate.SnapParty{{Number: "2101", State: "up"}}}}
		}, 409, "from", "2101 is on a call."},
	}
	f := New(t, Options{})
	a := newRawApp(t, f, false) // one link (pairing is slow); a fresh seq per case
	for i, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := DialableSnapshot()
			if c.snap != nil {
				c.snap(&s)
			}
			f.SetSnapshot(s)
			seq := int64(i + 1)
			var r rawAnswer
			if c.body != "" {
				r = a.send(true, "POST", "/api/v1/app/dial", seq, []byte(c.body), nil)
			} else {
				r = a.dial(seq, c.req)
			}
			if r.status != c.status || !a.signedOK(r) {
				t.Fatalf("status %d %q, want signed %d", r.status, r.body, c.status)
			}
			if eb := errOf(t, r); eb.Field != c.field || eb.Error != c.msg {
				t.Errorf("error %+v, want field %q %q", eb, c.field, c.msg)
			}
			if len(f.Dials()) != 0 {
				t.Errorf("a refused dial reached the phone system: %+v", f.Dials())
			}
		})
	}
}

// TestFakeDialFuncAnswers: a scripted answer for the dial itself (500).
func TestFakeDialFuncAnswers(t *testing.T) {
	f := New(t, Options{})
	f.SetSnapshot(DialableSnapshot())
	a := newRawApp(t, f, false)
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 500, map[string]string{"error": "Tailgate couldn't place the call."}
	})
	r := a.dial(1, dialReq("r1", "2101"))
	if r.status != 500 || !a.signedOK(r) || !strings.Contains(string(r.body), "couldn't place") {
		t.Errorf("dial = %d %q", r.status, r.body)
	}
}

// TestFakeDialAcceptsUnicodeNames: by.name is 1–64 printable Unicode code
// points (apps.md §8.1 at ca66b76), accents included.
func TestFakeDialAcceptsUnicodeNames(t *testing.T) {
	f := New(t, Options{})
	f.SetSnapshot(DialableSnapshot())
	a := newRawApp(t, f, false)
	for i, name := range []string{"José Núñez", "Zoë O'Brien-Łukasz", strings.Repeat("é", 64), "Jose\u0301"} {
		req := tailgate.DialRequest{From: "2101", To: "1012", Ref: fmt.Sprintf("u-%d", i), By: tailgate.DialBy{Name: name}}
		if r := a.dial(int64(i+1), req); r.status != 202 {
			t.Errorf("%q: %d %s", name, r.status, r.body)
		}
		f.PushCallFrom(tailgate.CallFrom{Ref: req.Ref, State: tailgate.CallNoAnswer})
	}
}

// TestFakeSignedGone: a link removed while its request is checked answers
// a signed 410 (apps.md §5.3 row 4 at ca66b76); later requests get the
// usual unsigned one.
func TestFakeSignedGone(t *testing.T) {
	f := New(t, Options{})
	a := newRawApp(t, f, false)
	f.RemoveDuringNextRequest()
	r := a.send(true, "GET", "/api/v1/app/snapshot", 1, nil, nil)
	if r.status != 410 || !a.signedOK(r) || errOf(t, r).Error != "unknown link" {
		t.Fatalf("removed mid-request = %d %q (signed %v)", r.status, r.body, a.signedOK(r))
	}
	if f.Linked(a.pub()) {
		t.Error("link kept")
	}
	r = a.send(true, "GET", "/api/v1/app/snapshot", 2, nil, nil)
	if r.status != 410 || r.hdr.Get(tailgate.HeaderResponse) != "" {
		t.Errorf("next request = %d, signed %v; want an unsigned 410", r.status, r.hdr.Get(tailgate.HeaderResponse) != "")
	}
}
