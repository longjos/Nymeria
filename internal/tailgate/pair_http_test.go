package tailgate

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// replayTailgate answers the vector requests with the vector answers,
// byte for byte, and checks the client rules (apps.md §1).
func replayTailgate(t *testing.T, v pairVectors) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var confirms atomic.Int32
	mux := http.NewServeMux()
	check := func(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
		if r.Method != http.MethodPost {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type = %q", ct)
		}
		for _, h := range []string{"Origin", "Sec-Fetch-Site", "Cookie", HeaderRequest} {
			if r.Header.Get(h) != "" {
				t.Errorf("pairing request sent %s", h)
			}
		}
		b, _ := io.ReadAll(r.Body)
		return b, true
	}
	mux.HandleFunc("/api/v1/app/hello", func(w http.ResponseWriter, r *http.Request) {
		b, _ := check(w, r)
		if string(b) != v.Messages.HelloReq {
			t.Errorf("hello body = %s", b)
			http.Error(w, `{"error":"not a pairing request"}`, 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, v.Messages.HelloResp)
	})
	mux.HandleFunc("/api/v1/app/confirm", func(w http.ResponseWriter, r *http.Request) {
		b, _ := check(w, r)
		confirms.Add(1)
		if string(b) != v.Messages.ConfirmReq {
			t.Errorf("confirm body = %s", b)
			http.Error(w, `{"error":"not a pairing message"}`, 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, v.Messages.ConfirmResp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv, &confirms
}

func TestPairerAgainstVectorServer(t *testing.T) {
	v := loadPairVectors(t)
	srv, _ := replayTailgate(t, v)
	pr := vectorPairer(t, v)
	ctx := context.Background()

	pd, err := pr.Hello(ctx, srv.URL+"/", "0482 1393 0672")
	if err != nil {
		t.Fatalf("Hello: %v", err)
	}
	if pd.CheckNumber != v.Derived["check"] || pd.Facts.Name != "tg-ride" {
		t.Errorf("preview = %s %+v", pd.CheckNumber, pd.Facts)
	}
	paired, err := pd.Confirm(ctx)
	if err != nil {
		t.Fatalf("Confirm: %v", err)
	}
	if hex.EncodeToString(paired.LinkKey) != v.Derived["link_key"] {
		t.Errorf("link key = %x", paired.LinkKey)
	}
	if _, err := pd.Confirm(ctx); !errors.Is(err, ErrPairingSpent) {
		t.Errorf("second Confirm err = %v, want ErrPairingSpent", err)
	}
}

func TestPairerRejectsBadCodeWithoutNetwork(t *testing.T) {
	v := loadPairVectors(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	if _, err := vectorPairer(t, v).Hello(context.Background(), srv.URL, "1234"); !errors.Is(err, ErrBadCode) {
		t.Errorf("err = %v, want ErrBadCode", err)
	}
	if hits.Load() != 0 {
		t.Error("a malformed code reached the network")
	}
}

func TestPairerValidatesOwnFacts(t *testing.T) {
	v := loadPairVectors(t)
	for name, mut := range map[string]func(p *Pairer){
		"empty name":     func(p *Pairer) { p.Name = "" },
		"long name":      func(p *Pairer) { p.Name = strings.Repeat("N", 33) },
		"non-ascii name": func(p *Pairer) { p.Name = "NYMÉRIA" },
		"long version":   func(p *Pairer) { p.Version = strings.Repeat("1", 33) },
		"bad app id":     func(p *Pairer) { p.App = "Nymeria" },
		"no identity":    func(p *Pairer) { p.Identity = nil },
	} {
		p := vectorPairer(t, v)
		mut(p)
		if _, err := p.Hello(context.Background(), "http://127.0.0.1:1", v.Inputs.Code); err == nil || errors.Is(err, ErrUnreachable) {
			t.Errorf("%s: err = %v, want a facts error before any request", name, err)
		}
	}
}

func TestPairingErrorMapping(t *testing.T) {
	v := loadPairVectors(t)
	cases := []struct {
		name       string
		round      string // which round answers with the error
		status     int
		body       string
		retryAfter string
		check      func(t *testing.T, err error)
	}{
		{"hello 404 code closed", "hello", 404, `{"error":"This node isn't showing an app code."}`, "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.Is(err, ErrCodeClosed) || !errors.As(err, &ae) || ae.Message != "This node isn't showing an app code." {
				t.Errorf("err = %v", err)
			}
		}},
		{"hello 429", "hello", 429, `{"error":"too many pairing requests; try again shortly"}`, "7", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != 7*time.Second {
				t.Errorf("err = %#v", err)
			}
		}},
		{"confirm wrong code", "confirm", 400, `{"error":"Code didn't match, 2 tries left.","field":"code","tries_left":2}` + "\n", "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Field != "code" || ae.Message != "Code didn't match, 2 tries left." || ae.TriesLeft == nil || *ae.TriesLeft != 2 {
				t.Errorf("err = %v (%+v)", err, ae)
			}
		}},
		{"confirm code used up", "confirm", 400, `{"error":"Code used up: too many wrong tries. Show a new code.","field":"code","tries_left":0}` + "\n", "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.TriesLeft == nil || *ae.TriesLeft != 0 {
				t.Errorf("err = %v (%+v)", err, ae)
			}
		}},
		{"confirm wrong code, older tailgate (no tries_left)", "confirm", 400, `{"error":"Code didn't match, 2 tries left.","field":"code"}`, "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.TriesLeft != nil {
				t.Errorf("err = %v (%+v)", err, ae)
			}
		}},
		{"confirm 404 session gone", "confirm", 404, `{"error":"This node isn't showing an app code."}`, "", func(t *testing.T, err error) {
			if !errors.Is(err, ErrCodeClosed) {
				t.Errorf("err = %v", err)
			}
		}},
		{"confirm apps full", "confirm", 409, `{"error":"This node already has 4 app links. Remove one first.","field":"apps"}`, "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != 409 || ae.Field != "apps" {
				t.Errorf("err = %v", err)
			}
		}},
		{"confirm facts", "confirm", 400, `{"error":"The app sent a value this node can't use (name: 1 to 64 printable characters).","field":"facts"}` + "\n", "", func(t *testing.T, err error) {
			// Costs no try but Tailgate drops the session: a pairing failure
			// whose sentence is Tailgate's (apps.md §3.3, bebb90f).
			var ae *APIError
			if !errors.Is(err, ErrPairingFailed) || !errors.As(err, &ae) || ae.Field != "facts" || ae.Status != 400 ||
				ae.Message != "The app sent a value this node can't use (name: 1 to 64 printable characters)." {
				t.Errorf("err = %v", err)
			}
		}},
		{"hello 413", "hello", 413, `{"error":"request too large"}` + "\n", "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.Is(err, ErrRequestTooLarge) || !errors.As(err, &ae) || ae.Status != 413 {
				t.Errorf("err = %v", err)
			}
		}},
		{"hello 429 pairing attempts", "hello", 429, `{"error":"too many pairing attempts; try again shortly"}` + "\n", "9", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != 429 || ae.RetryAfter != 9*time.Second || ae.Message != "too many pairing attempts; try again shortly" {
				t.Errorf("err = %#v", err)
			}
		}},
		{"hello not json error", "hello", 500, `<html>boom</html>`, "", func(t *testing.T, err error) {
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != 500 || ae.Message != "" {
				t.Errorf("err = %v", err)
			}
		}},
		{"hello answer too large", "hello", 200, strings.Repeat("x", 17<<10), "", func(t *testing.T, err error) {
			if !errors.Is(err, ErrTooLarge) {
				t.Errorf("err = %v", err)
			}
		}},
		{"hello 200 garbage", "hello", 200, `{"v":1}`, "", func(t *testing.T, err error) {
			if !errors.Is(err, ErrPairingFailed) {
				t.Errorf("err = %v", err)
			}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/"+c.round) {
					if c.retryAfter != "" {
						w.Header().Set("Retry-After", c.retryAfter)
					}
					w.WriteHeader(c.status)
					io.WriteString(w, c.body)
					return
				}
				io.WriteString(w, v.Messages.HelloResp)
			}))
			defer srv.Close()
			pr := vectorPairer(t, v)
			pd, err := pr.Hello(context.Background(), srv.URL, v.Inputs.Code)
			if c.round == "hello" {
				if pd != nil {
					t.Error("failed hello returned a pending pairing")
				}
				c.check(t, err)
				return
			}
			if err != nil {
				t.Fatalf("Hello: %v", err)
			}
			_, err = pd.Confirm(context.Background())
			c.check(t, err)
			// Any answer ends the pairing: a wrong code burned the session.
			if _, err := pd.Confirm(context.Background()); !errors.Is(err, ErrPairingSpent) {
				t.Errorf("Confirm after an answer: %v, want ErrPairingSpent", err)
			}
			if pd.k != nil || pd.linkKey != nil || pd.code != nil {
				t.Error("secrets kept after the pairing ended")
			}
		})
	}
}

func TestPairingFollowsNoRedirect(t *testing.T) {
	v := loadPairVectors(t)
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		io.WriteString(w, v.Messages.HelloResp)
	}))
	defer target.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	// Even a caller-supplied client that would follow redirects doesn't.
	pr := vectorPairer(t, v)
	pr.HTTP = &http.Client{}
	_, err := pr.Hello(context.Background(), srv.URL, v.Inputs.Code)
	var ae *APIError
	if !errors.As(err, &ae) || ae.Status != http.StatusTemporaryRedirect {
		t.Errorf("err = %v, want APIError 307", err)
	}
	if followed.Load() != 0 {
		t.Error("redirect followed")
	}
}

func TestConfirmTransportErrorKeepsPairingForRetry(t *testing.T) {
	v := loadPairVectors(t)
	srv, confirms := replayTailgate(t, v)
	pr := vectorPairer(t, v)
	pd, err := pr.Hello(context.Background(), srv.URL, v.Inputs.Code)
	if err != nil {
		t.Fatal(err)
	}
	good := pd.base
	pd.base = "http://127.0.0.1:1" // nothing listens on port 1
	if _, err := pd.Confirm(context.Background()); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v, want ErrUnreachable", err)
	}
	pd.base = good
	paired, err := pd.Confirm(context.Background())
	if err != nil {
		t.Fatalf("retry Confirm: %v", err)
	}
	if hex.EncodeToString(paired.LinkKey) != v.Derived["link_key"] || confirms.Load() != 1 {
		t.Errorf("retry: key %x, confirms %d", paired.LinkKey, confirms.Load())
	}
}

// A 429 or 5xx means Tailgate did not run the confirm, so the hello session
// is still live: the pairing stays open and the byte-identical body can be
// sent again (after Retry-After) without a new code or check number.
func TestConfirmRateLimitOrServerErrorKeepsPairingForRetry(t *testing.T) {
	v := loadPairVectors(t)
	for _, c := range []struct {
		name   string
		status int
		body   string
	}{
		{"429", 429, `{"error":"too many pairing requests; try again shortly"}`},
		{"503", 503, `<html>busy</html>`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var refused atomic.Bool
			var lastBody string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/hello") {
					io.WriteString(w, v.Messages.HelloResp)
					return
				}
				b, _ := io.ReadAll(r.Body)
				if lastBody != "" && string(b) != lastBody {
					t.Error("retry body is not byte-identical")
				}
				lastBody = string(b)
				if !refused.Swap(true) {
					w.Header().Set("Retry-After", "3")
					w.WriteHeader(c.status)
					io.WriteString(w, c.body)
					return
				}
				io.WriteString(w, v.Messages.ConfirmResp)
			}))
			defer srv.Close()
			pd, err := vectorPairer(t, v).Hello(context.Background(), srv.URL, v.Inputs.Code)
			if err != nil {
				t.Fatal(err)
			}
			_, err = pd.Confirm(context.Background())
			var ae *APIError
			if !errors.As(err, &ae) || ae.Status != c.status || ae.RetryAfter != 3*time.Second {
				t.Fatalf("err = %#v, want APIError %d with Retry-After", err, c.status)
			}
			paired, err := pd.Confirm(context.Background())
			if err != nil {
				t.Fatalf("retry Confirm: %v", err)
			}
			if hex.EncodeToString(paired.LinkKey) != v.Derived["link_key"] {
				t.Errorf("link key %x", paired.LinkKey)
			}
		})
	}
}

func TestHelloUnreachable(t *testing.T) {
	v := loadPairVectors(t)
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := vectorPairer(t, v).Hello(context.Background(), url, v.Inputs.Code); !errors.Is(err, ErrUnreachable) {
		t.Errorf("err = %v, want ErrUnreachable", err)
	}
}
