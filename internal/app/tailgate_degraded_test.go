package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/aprs"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
	"github.com/narvel/nymeria/internal/transport"
)

// Degraded mode (#131): Tailgate is an add-on. A Tailgate that accepts
// connections and never answers must not slow the APRS map, the roster or
// messaging, and must not hold up shutdown.

// loopTransport is an in-memory APRS transport: frames pushed into rx are
// "heard"; frames Nymeria sends are recorded.
type loopTransport struct {
	rx   chan aprs.APRSFrame
	mu   sync.Mutex
	sent []aprs.APRSFrame
}

func newLoopTransport() *loopTransport { return &loopTransport{rx: make(chan aprs.APRSFrame, 16)} }

func (l *loopTransport) Connect(context.Context) error  { return nil }
func (l *loopTransport) Close() error                   { return nil }
func (l *loopTransport) Receive() <-chan aprs.APRSFrame { return l.rx }
func (l *loopTransport) Type() string                   { return "loop" }
func (l *loopTransport) Status() transport.TransportStatus {
	return transport.TransportStatus{Type: "loop", Connected: true}
}
func (l *loopTransport) Send(f aprs.APRSFrame) error {
	l.mu.Lock()
	l.sent = append(l.sent, f)
	l.mu.Unlock()
	return nil
}

func (l *loopTransport) sentPayloads() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.sent))
	for _, f := range l.sent {
		out = append(out, f.Payload)
	}
	return out
}

func (l *loopTransport) hear(t *testing.T, tnc2 string) {
	t.Helper()
	f, err := aprs.ParseFrame(tnc2)
	if err != nil {
		t.Fatalf("parse %q: %v", tnc2, err)
	}
	l.rx <- f
}

// quick runs one request through the handler and fails if it takes a
// second or more (a request that waited on Tailgate).
func quick(t *testing.T, h http.Handler, tok, method, path string, body any) (int, string) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	start := time.Now()
	h.ServeHTTP(rr, req)
	if d := time.Since(start); d >= time.Second {
		t.Errorf("%s %s took %v with Tailgate hung", method, path, d)
	}
	return rr.Code, rr.Body.String()
}

// eventually polls cond (each poll a quick request) for up to a second.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within 1 s with Tailgate hung", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAPRSKeepsWorkingWithTailgateHung(t *testing.T) {
	for _, tc := range []struct {
		name string
		// hungAtBoot: Tailgate never answers from the start (connecting →
		// down); otherwise it answers, then hangs mid-stream.
		hungAtBoot bool
		// silent: the stream stays open and goes quiet (no pings, no
		// close), the usual field drop: ok → reconnecting → down.
		silent bool
	}{
		{"hung at boot", true, false},
		{"hangs after a good stream", false, false},
		{"stream stays open and goes silent", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tailgatetest.New(t, tailgatetest.Options{})
			f.SetSnapshot(tailgatetest.DialableSnapshot())
			cfg := testConfig(t)
			cfg.Station.Callsign = "KD4VVC"
			db := store.NewSQLiteStore(cfg.Store.Path)
			if err := db.Init(); err != nil {
				t.Fatal(err)
			}
			id, err := tailgate.LoadOrCreateIdentity(db)
			if err != nil {
				t.Fatal(err)
			}
			f.Pair(t, db, id, false)
			db.Close()
			if tc.hungAtBoot {
				f.Hang()
			}

			bootStart := time.Now()
			a, err := New(Options{Config: cfg, ConfigPath: filepath.Join(t.TempDir(), "nymeria.yaml"), Version: "test"})
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			if d := time.Since(bootStart); d >= time.Second {
				t.Errorf("boot took %v with Tailgate hung", d)
			}
			shutdown := func() {
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				start := time.Now()
				if err := a.Shutdown(ctx); err != nil {
					t.Errorf("Shutdown: %v", err)
				}
				if d := time.Since(start); d >= 3*time.Second {
					t.Errorf("Shutdown took %v with Tailgate hung", d)
				}
			}
			defer shutdown()

			h := a.Handler()
			tok := loginToken(t, h, "KD4VVC")
			tgState := func() string {
				_, body := quick(t, h, tok, "GET", "/api/tailgate/state", nil)
				var st struct {
					Link struct {
						State string `json:"state"`
					} `json:"link"`
				}
				_ = json.Unmarshal([]byte(body), &st)
				return st.Link.State
			}
			if !tc.hungAtBoot {
				deadline := time.Now().Add(5 * time.Second)
				for tgState() != tailgate.LinkOK {
					if time.Now().After(deadline) {
						t.Fatal("link never came up")
					}
					time.Sleep(20 * time.Millisecond)
				}
				if tc.silent {
					f.Mute()
				} else {
					f.Hang()
					f.CloseStreams() // the reconnect now hangs
				}
			}
			if s := tgState(); s == tailgate.LinkUnlinked || s == "" {
				t.Fatalf("tailgate state %q, want a linked state", s)
			}
			if tc.silent {
				// Silence past 3 pings: reconnecting, with the stream open.
				deadline := time.Now().Add(8 * time.Second)
				for tgState() != tailgate.LinkReconnecting {
					if time.Now().After(deadline) {
						t.Fatalf("silent stream: state %q, want reconnecting", tgState())
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
			// Nymeria really is waiting on a request Tailgate never answers
			// (a reconnect waits out its 1 s backoff first).
			hanging := func() bool {
				for _, r := range f.Requests() {
					if strings.Contains(r.Target, "/stream") && r.Status == 0 {
						return true
					}
				}
				return false
			}
			for deadline := time.Now().Add(5 * time.Second); !tc.silent && !hanging(); time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("no stream request left hanging on the fake")
				}
			}

			lt := newLoopTransport()
			a.tm.AddNamed("loop-0", lt, "")
			if err := a.tm.ConnectOne(context.Background(), "loop-0"); err != nil {
				t.Fatal(err)
			}

			// APRS ingest: a position reaches the map.
			lt.hear(t, "W4ABC-9>APRS,WIDE1-1:!3553.50N/08410.00W>SAG 2")
			eventually(t, "station on the map", func() bool {
				code, body := quick(t, h, tok, "GET", "/api/stations", nil)
				return code == http.StatusOK && strings.Contains(body, "W4ABC")
			})

			// Roster: create a net, check the station in, read it back.
			code, body := quick(t, h, tok, "POST", "/api/nets", map[string]any{"name": "Spring Ride"})
			if code != http.StatusCreated {
				t.Fatalf("POST /api/nets = %d %s", code, body)
			}
			var n struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal([]byte(body), &n); err != nil || n.ID == "" {
				t.Fatalf("net %s: %v", body, err)
			}
			if code, body = quick(t, h, tok, "POST", "/api/nets/"+n.ID+"/checkin", map[string]any{"callsign": "W4ABC-9", "category": "sag"}); code != http.StatusCreated {
				t.Fatalf("check-in = %d %s", code, body)
			}
			if code, body = quick(t, h, tok, "GET", "/api/nets/"+n.ID, nil); code != http.StatusOK || !strings.Contains(body, "W4ABC-9") {
				t.Errorf("GET net = %d %s", code, body)
			}

			// Messaging: out over the air, and in from the air.
			if code, body = quick(t, h, tok, "POST", "/api/messages", map[string]any{"to": "W4ABC-9", "body": "Phones are down, use the radio"}); code != http.StatusOK {
				t.Fatalf("POST /api/messages = %d %s", code, body)
			}
			eventually(t, "message sent over the air", func() bool {
				for _, p := range lt.sentPayloads() {
					if strings.Contains(p, "Phones are down, use the radio") {
						return true
					}
				}
				return false
			})
			lt.hear(t, "W4ABC-9>APRS::KD4VVC   :Copy, radio only{07")
			eventually(t, "message heard", func() bool {
				code, body := quick(t, h, tok, "GET", "/api/messages", nil)
				return code == http.StatusOK && strings.Contains(body, "Copy, radio only")
			})

			// Tailgate's own status answers too (from the mirror, never a
			// live request).
			if s := tgState(); s == "" {
				t.Error("tailgate state unreadable")
			}

			if tc.silent {
				// Still silent: the link reaches down, and Nymeria still
				// answers at once.
				deadline := time.Now().Add(15 * time.Second)
				for tgState() != tailgate.LinkDown {
					if time.Now().After(deadline) {
						t.Fatalf("silent stream: state %q, want down", tgState())
					}
					time.Sleep(100 * time.Millisecond)
				}
				lt.hear(t, "K4NEW-7>APRS,WIDE1-1:!3554.00N/08410.00W>SAG 3")
				eventually(t, "station heard after down", func() bool {
					code, body := quick(t, h, tok, "GET", "/api/stations", nil)
					return code == http.StatusOK && strings.Contains(body, "K4NEW")
				})
				start := time.Now()
				if code, body := quick(t, h, tok, "GET", "/api/nets/"+n.ID, nil); code != http.StatusOK {
					t.Errorf("GET net while down = %d %s", code, body)
				}
				if d := time.Since(start); d > time.Second {
					t.Errorf("GET net took %v while the link was down", d)
				}
			}
		})
	}
}
