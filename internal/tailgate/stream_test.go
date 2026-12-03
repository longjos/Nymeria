package tailgate_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
)

// recSink records what a stream delivers.
type recSink struct {
	mu     sync.Mutex
	opened []int
	frames []string // topics
	data   []json.RawMessage
	closed []error
}

func (s *recSink) ApplyFrame(topic string, data json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, topic)
	s.data = append(s.data, append(json.RawMessage{}, data...))
	return nil
}
func (s *recSink) StreamOpened(pingMs int) {
	s.mu.Lock()
	s.opened = append(s.opened, pingMs)
	s.mu.Unlock()
}
func (s *recSink) StreamClosed(err error) {
	s.mu.Lock()
	s.closed = append(s.closed, err)
	s.mu.Unlock()
}

func (s *recSink) topics() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.frames...)
}

func (s *recSink) has(topic string) bool {
	for _, t := range s.topics() {
		if t == topic {
			return true
		}
	}
	return false
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// runStream runs one stream connection in the background.
func runStream(src tailgate.Source, sink tailgate.FrameSink) (cancel func(), done <-chan error) {
	ctx, c := context.WithCancel(context.Background())
	ch := make(chan error, 1)
	go func() { ch <- src.Run(ctx, sink) }()
	return c, ch
}

func waitErr(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end")
		return nil
	}
}

var sag2 = tailgate.SnapRole{ID: 12, Number: "1012", Name: "SAG 2", Kind: "sag", Lane: "SAG",
	Holder: &tailgate.SnapHolder{Kind: "extension", Extension: "2109", Operator: "Rosa Diaz", Callsign: "KF4XYZ", Licensed: true, Since: 1764760000},
	Next:   "NET CTRL 1000"}

func TestStreamHelloThenRoleUpdateIntoMirror(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, st, _ := pairedClient(t, f, false)
	l, _ := st.LoadTailgateLink()
	m := tailgate.NewMirror(time.Now, nil)
	m.SetLinkInfo(tailgate.LinkInfoFromStore(l))

	cancel, done := runStream(&tailgate.StreamSource{Client: c}, m)
	defer cancel()
	waitFor(t, "hello", func() bool { return m.State().Link.State == tailgate.LinkOK })
	if s := m.State(); s.Epoch != 1 || len(s.Roles) != 0 || s.Node == nil || s.Node.Name != "tg-ride" {
		t.Errorf("after hello: %+v", s)
	}
	f.SetRoles([]tailgate.SnapRole{sag2})
	waitFor(t, "roles", func() bool { return len(m.State().Roles) == 1 })
	if r := m.State().Roles[0]; r.Number != "1012" || r.Holder == nil || r.Holder.Operator != "Rosa Diaz" {
		t.Errorf("role = %+v", r)
	}
	cancel()
	if err := waitErr(t, done); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled stream returned %v", err)
	}
}

func TestStreamPingParamIsSigned(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		hostPlain  bool
		appPlain   bool
		wantTarget string
		wantTLS    bool
		wantPingMs int
	}{
		{"tls", false, false, "/api/v1/app/stream?ping=1", true, 1000},
		{"plain", true, true, "/api/v1/app/stream?ping=5", false, 5000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: tc.hostPlain})
			c, _, _ := pairedClient(t, f, tc.appPlain)
			sink := &recSink{}
			cancel, done := runStream(&tailgate.StreamSource{Client: c}, sink)
			waitFor(t, "hello", func() bool { return sink.has(tailgate.TopicHello) })
			cancel()
			waitErr(t, done)
			reqs := f.Requests()
			if len(reqs) != 1 || reqs[0].Target != tc.wantTarget || reqs[0].TLS != tc.wantTLS {
				t.Errorf("requests = %+v", reqs)
			}
			if len(sink.opened) != 1 || sink.opened[0] != tc.wantPingMs {
				t.Errorf("opened = %v", sink.opened)
			}
		})
	}
}

func TestStreamDropsUntrustedFrames(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		corrupt func(*tailgatetest.Fake)
		want    error
	}{
		{"forged mac", (*tailgatetest.Fake).ForgeNextFrame, tailgate.ErrBadFrameMAC},
		{"gapped seq", (*tailgatetest.Fake).SkipNextSeq, tailgate.ErrFrameSeq},
		{"replayed seq", (*tailgatetest.Fake).RepeatNextSeq, tailgate.ErrFrameSeq},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tailgatetest.New(t, tailgatetest.Options{PingEvery: time.Hour})
			c, _, _ := pairedClient(t, f, false)
			sink := &recSink{}
			cancel, done := runStream(&tailgate.StreamSource{Client: c}, sink)
			defer cancel()
			waitFor(t, "hello", func() bool { return sink.has(tailgate.TopicHello) })
			tc.corrupt(f)
			f.SetRoles([]tailgate.SnapRole{sag2})
			err := waitErr(t, done)
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if sink.has(tailgate.TopicRoles) {
				t.Error("an untrusted frame reached the mirror")
			}
		})
	}
}

func TestStreamOpenErrors(t *testing.T) {
	t.Parallel()
	t.Run("revoked", func(t *testing.T) {
		f := tailgatetest.New(t, tailgatetest.Options{})
		c, _, _ := pairedClient(t, f, false)
		f.Revoke()
		_, done := runStream(&tailgate.StreamSource{Client: c}, &recSink{})
		if err := waitErr(t, done); !errors.Is(err, tailgate.ErrUnlinked) {
			t.Errorf("err = %v, want ErrUnlinked", err)
		}
	})
	t.Run("pin mismatch", func(t *testing.T) {
		f := tailgatetest.New(t, tailgatetest.Options{})
		st := newStore(t)
		l := f.Pair(t, st, appKey(3), false)
		l.TLSPin = bytes.Repeat([]byte{0x11}, 32)
		c := tailgate.NewClient(&l, appKey(3), st, tailgate.NewHTTPClient(l.TLSPin, 3*time.Second))
		_, done := runStream(&tailgate.StreamSource{Client: c}, &recSink{})
		if err := waitErr(t, done); !errors.Is(err, tailgate.ErrPinMismatch) {
			t.Errorf("err = %v, want ErrPinMismatch", err)
		}
	})
	t.Run("no read scope", func(t *testing.T) {
		f := tailgatetest.New(t, tailgatetest.Options{})
		c, _, _ := pairedClient(t, f, false)
		f.SetScopes([]string{"dial"})
		_, done := runStream(&tailgate.StreamSource{Client: c}, &recSink{})
		var ae *tailgate.APIError
		if err := waitErr(t, done); !errors.As(err, &ae) || ae.Status != 403 {
			t.Errorf("err = %v, want 403", err)
		}
	})
}

func TestStreamIdleCloses(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{PingEvery: time.Hour})
	c, _, _ := pairedClient(t, f, false)
	src := &tailgate.StreamSource{Client: c, Idle: func(int) time.Duration { return 150 * time.Millisecond }}
	start := time.Now()
	_, done := runStream(src, &recSink{})
	if err := waitErr(t, done); !errors.Is(err, tailgate.ErrStreamIdle) {
		t.Errorf("err = %v, want ErrStreamIdle", err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Errorf("idle close took %v", d)
	}
}

func TestStreamIdleDefaultIsThreePings(t *testing.T) {
	t.Parallel()
	for pingMs, want := range map[int]time.Duration{1000: 3 * time.Second, 5000: 15 * time.Second, 0: 3 * time.Second} {
		if got := tailgate.StreamIdleTimeout(pingMs); got != want {
			t.Errorf("StreamIdleTimeout(%d) = %v, want %v", pingMs, got, want)
		}
	}
}

func TestStreamReadsVectorFrames(t *testing.T) {
	t.Parallel()
	// The vectors' frames, served as SSE with the vectors' link key and
	// stream request MAC, must all pass (MACs, seq) and arrive in order.
	frames := loadVectorStream(t)
	sink := &recSink{}
	err := tailgate.ReadFrames(bytes.NewReader(frames.sse), frames.linkKey, frames.reqMAC, sink, nil)
	if !errors.Is(err, tailgate.ErrStreamClosed) {
		t.Errorf("err = %v, want ErrStreamClosed at EOF", err)
	}
	got := sink.topics()
	if len(got) != len(frames.topics) {
		t.Fatalf("topics %v, want %v", got, frames.topics)
	}
	for i := range got {
		if got[i] != frames.topics[i] || string(sink.data[i]) != frames.data[i] {
			t.Errorf("frame %d: %s %s", i, got[i], sink.data[i])
		}
	}
}

type vectorStream struct {
	sse     []byte
	linkKey []byte
	reqMAC  []byte
	topics  []string
	data    []string
}

func loadVectorStream(t *testing.T) vectorStream {
	t.Helper()
	b, err := os.ReadFile("testdata/sign_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v struct {
		LinkKey string `json:"link_key"`
		Stream  struct {
			StreamReqMAC string `json:"stream_req_mac"`
			Frames       []struct {
				Topic string `json:"topic"`
				Data  string `json:"data"`
				Line  string `json:"line"`
			} `json:"frames"`
		} `json:"stream"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	out := vectorStream{}
	out.linkKey, _ = hex.DecodeString(v.LinkKey)
	out.reqMAC, _ = hex.DecodeString(v.Stream.StreamReqMAC)
	var sse bytes.Buffer
	sse.WriteString(": comment lines are ignored\n\n")
	for _, fr := range v.Stream.Frames {
		sse.WriteString("event: " + fr.Topic + "\r\ndata: " + fr.Line + "\r\n\r\n")
		out.topics = append(out.topics, fr.Topic)
		out.data = append(out.data, fr.Data)
	}
	out.sse = sse.Bytes()
	return out
}

// rttSink also takes the round trip measured while opening the stream.
type rttSink struct {
	recSink
	rtt []int
}

func (s *rttSink) SetRTT(ms int) {
	s.mu.Lock()
	s.rtt = append(s.rtt, ms)
	s.mu.Unlock()
}

// Opening the stream is a signed round trip: a sink that keeps the RTT
// gets it, so the linked view shows one without "Check now".
func TestStreamOpenReportsRTT(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	c, _, _ := pairedClient(t, f, false)
	sink := &rttSink{}
	cancel, done := runStream(&tailgate.StreamSource{Client: c}, sink)
	defer cancel()
	waitFor(t, "hello", func() bool { return sink.has(tailgate.TopicHello) })
	sink.mu.Lock()
	got := append([]int{}, sink.rtt...)
	sink.mu.Unlock()
	if len(got) != 1 || got[0] < 1 {
		t.Errorf("rtt reported = %v, want one value >= 1", got)
	}
	cancel()
	waitErr(t, done)
}
