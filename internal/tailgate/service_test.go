package tailgate

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

func newTestStore(t *testing.T) *store.SQLiteStore {
	t.Helper()
	s := store.NewSQLiteStore(filepath.Join(t.TempDir(), "tg.db"))
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func seedLink(t *testing.T, st store.Store) store.TailgateLink {
	t.Helper()
	l := store.TailgateLink{
		Address: "tg-ride.local.mesh", Host: "tg-ride.local.mesh", APIPort: 8470, AppTLSPort: 8471,
		Name: "tg-ride", Prefix: "445", Version: "0.9.0",
		PeerIDPub: bytes.Repeat([]byte{0xA1}, 32), TLSPin: bytes.Repeat([]byte{0xB2}, 32), LinkKey: bytes.Repeat([]byte{0xC3}, 32),
		CheckNumber: "849423", Scopes: []string{"read", "dial"}, PairedAt: t0, PairedBy: "Maria",
	}
	if err := st.CreateTailgateLink(l); err != nil {
		t.Fatal(err)
	}
	return l
}

func waitEvent(t *testing.T, ch <-chan Event, typ string) Event {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case ev := <-ch:
			if ev.Type == typ {
				return ev
			}
		case <-deadline:
			t.Fatalf("no %s event", typ)
		}
	}
}

func TestServiceUnlinkedIsIdle(t *testing.T) {
	st := newTestStore(t)
	src := &FakeSource{}
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: (&fakeClock{now: t0}).Now, Source: src})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	if svc.Linked() {
		t.Error("Linked() with no link row")
	}
	s := svc.State()
	if s.Link.Linked || s.Link.State != LinkUnlinked || s.Roles == nil {
		t.Errorf("state = %+v", s)
	}
	time.Sleep(50 * time.Millisecond)
	if src.Runs() != 0 {
		t.Errorf("source ran %d times without a link", src.Runs())
	}
}

func TestServiceLinkedStreamsIntoMirror(t *testing.T) {
	st := newTestStore(t)
	l := seedLink(t, st)
	src := &FakeSource{Block: true, Frames: []FakeFrame{
		{Topic: TopicHello, Data: json.RawMessage(`{"node":"tg-ride","ping_ms":1000,"snapshot":` + fullSnapshot + `}`)},
		{Topic: TopicRoles, Data: json.RawMessage(`{"roles":[]}`)},
	}}
	clk := &fakeClock{now: t0}
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: clk.Now, Source: src})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	if !svc.Linked() {
		t.Fatal("not linked")
	}
	waitEvent(t, svc.Events(), EventSnapshot)
	waitEvent(t, svc.Events(), EventRoles)
	s := svc.State()
	if s.Link.State != LinkOK || len(s.Roles) != 0 || len(s.Calls) != 1 || s.Link.Name != "tg-ride" {
		t.Errorf("state = %+v", s)
	}
	if s.Link.Fingerprint != Fingerprint(l.PeerIDPub) || s.Link.CertPin != PinDisplay(l.TLSPin) {
		t.Errorf("link view = %+v", s.Link)
	}
	// The snapshot's link flags are persisted (scopes from Tailgate).
	got, _ := st.LoadTailgateLink()
	if len(got.Scopes) != 2 || got.HostAllowsPlain || got.AppAllowsPlain {
		t.Errorf("stored flags = %+v", got)
	}

	// The ticker drives the link state machine on the injected clock.
	clk.Advance(4 * time.Second)
	svc.tick()
	ev := waitEvent(t, svc.Events(), EventLink)
	if ev.Data.(LinkMsg).Link.State != LinkReconnecting {
		t.Errorf("link event = %+v", ev.Data)
	}
}

func TestServiceCallFromGoesToTheDialler(t *testing.T) {
	st := newTestStore(t)
	seedLink(t, st)
	src := &FakeSource{Block: true, Frames: []FakeFrame{
		{Topic: TopicHello, Data: json.RawMessage(`{"node":"tg-ride","ping_ms":1000,"snapshot":` + fullSnapshot + `}`)},
	}}
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: (&fakeClock{now: t0}).Now, Source: src})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	for ev := waitEvent(t, svc.Events(), EventSnapshot); ev.Data.(SnapshotMsg).State.Epoch == 0; {
		ev = waitEvent(t, svc.Events(), EventSnapshot)
	}

	svc.TrackDial("n-7f3a", DialRef{UserID: "u1", NetID: "net-1", AssociationID: "a1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"})
	svc.mirror.ApplyFrame(TopicCallFrom, json.RawMessage(`{"ref":"n-7f3a","state":"ringing_caller"}`))
	svc.mirror.ApplyFrame(TopicCallFrom, json.RawMessage(`{"ref":"n-unknown","state":"ringing_caller"}`))
	svc.mirror.ApplyFrame(TopicCallFrom, json.RawMessage(`{"ref":"n-7f3a","state":"bridged","call_id":"b-9"}`))

	ev := waitEvent(t, svc.Events(), EventCallFrom)
	msg := ev.Data.(CallFromMsg)
	if ev.UserID != "u1" || msg.Ref != "n-7f3a" || msg.State != "ringing_caller" || msg.NetID != "net-1" || msg.RoleName != "SAG 2" || msg.From != "2101" {
		t.Errorf("callfrom event = %+v %+v", ev, msg)
	}
	ev = waitEvent(t, svc.Events(), EventCallFrom)
	msg = ev.Data.(CallFromMsg)
	if ev.UserID != "u1" || msg.State != "bridged" || msg.CallID != "b-9" {
		t.Errorf("bridged event = %+v", msg)
	}
	select {
	case ev := <-svc.Events():
		if ev.Type == EventCallFrom {
			t.Errorf("unknown ref produced an event: %+v", ev)
		}
	case <-time.After(50 * time.Millisecond):
	}
	// bridged is final (apps.md §8.2): the ref is forgotten.
	svc.mu.Lock()
	_, kept := svc.refs["n-7f3a"]
	svc.mu.Unlock()
	if kept {
		t.Error("dial ref kept after bridged")
	}
}

func TestServiceTickFlushesDroppedSnapshot(t *testing.T) {
	st := newTestStore(t)
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: (&fakeClock{now: t0}).Now})
	// Fill the channel, then drop one mirror-state event.
	for i := 0; i <= eventBuffer; i++ {
		svc.events.send(Event{Type: EventRoles})
	}
	if !svc.events.needSnapshot() {
		t.Fatal("no drop recorded")
	}
	for i := 0; i < eventBuffer; i++ {
		<-svc.Events()
	}
	svc.tick() // a quiet link: no further event, the tick flushes
	select {
	case ev := <-svc.Events():
		if ev.Type != EventSnapshot {
			t.Errorf("tick sent %q, want tailgate_snapshot", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("tick did not flush the pending snapshot")
	}
}

func TestServiceDoneClosesOnStop(t *testing.T) {
	st := newTestStore(t)
	svc := NewService(ServiceConfig{Store: st, Version: "test"})
	select {
	case <-svc.Done():
		t.Fatal("Done closed before Stop")
	default:
	}
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	svc.Stop()
	select {
	case <-svc.Done():
	case <-time.After(time.Second):
		t.Fatal("Done not closed after Stop")
	}
	svc.Stop() // idempotent, no double close
}

func TestServiceStopIsPrompt(t *testing.T) {
	st := newTestStore(t)
	seedLink(t, st)
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: time.Now, Source: &FakeSource{Block: true}})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { svc.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not return")
	}
	svc.Stop() // idempotent
}

func TestServiceStoredStopReason(t *testing.T) {
	st := newTestStore(t)
	seedLink(t, st)
	if err := st.SetTailgateLinkStopReason("cert_changed"); err != nil {
		t.Fatal(err)
	}
	src := &FakeSource{Block: true}
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: time.Now, Source: src})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	if s := svc.State(); s.Link.State != LinkStopped || s.Link.StopReason != "cert_changed" {
		t.Errorf("link = %+v", s.Link)
	}
	time.Sleep(50 * time.Millisecond)
	if src.Runs() != 0 {
		t.Error("a stopped link must not stream")
	}
}

func TestBackoff(t *testing.T) {
	want := []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 10 * time.Second, 10 * time.Second}
	for n, w := range want {
		if got := Backoff(n); got != w {
			t.Errorf("Backoff(%d) = %v, want %v", n, got, w)
		}
	}
}

func TestCallFromError(t *testing.T) {
	t.Parallel()
	cases := []struct{ state, err, want string }{
		{CallFailed, "busy", "busy"},
		{CallFailed, "unreachable", "unreachable"},
		{CallFailed, "pbx_down", "pbx_down"},
		{CallFailed, "internal", "internal"},
		{CallFailed, "declined", "internal"}, // unknown → internal (§8.2)
		{CallFailed, "", "internal"},
		{CallBridged, "", ""},
		{CallRingingCaller, "busy", ""},
		{CallNoAnswer, "", ""},
	}
	for _, c := range cases {
		if got := CallFromError(c.state, c.err); got != c.want {
			t.Errorf("CallFromError(%q, %q) = %q, want %q", c.state, c.err, got, c.want)
		}
	}
}

func TestServiceBoardURL(t *testing.T) {
	cases := []struct {
		name   string
		linked bool
		host   string
		port   int
		want   string
	}{
		{"unlinked", false, "", 0, ""},
		{"name", true, "tg-ride.local.mesh", 8470, "http://tg-ride.local.mesh:8470/"},
		{"ipv6", true, "fd00::5", 9000, "http://[fd00::5]:9000/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestStore(t)
			if tc.linked {
				l := seedLink(t, st)
				l.Host, l.APIPort = tc.host, tc.port
				if err := st.CreateTailgateLink(l); err != nil {
					t.Fatal(err)
				}
			}
			svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: (&fakeClock{now: t0}).Now, Source: &FakeSource{Block: true}})
			if err := svc.Start(context.Background()); err != nil {
				t.Fatal(err)
			}
			defer svc.Stop()
			if got := svc.BoardURL(); got != tc.want {
				t.Errorf("BoardURL() = %q, want %q", got, tc.want)
			}
		})
	}
}
