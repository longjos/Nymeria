package tailgate

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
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
		{"web port and path", true, "tg-ride.local.mesh", 8470, "http://tg-ride.local.mesh:8480/board/"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := newTestStore(t)
			if tc.linked {
				l := seedLink(t, st)
				l.Host, l.APIPort = tc.host, tc.port
				if tc.name == "web port and path" {
					l.WebPort, l.WebPath = 8480, "/board/"
				}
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

// --- Call and holder logging hooks (#133) ---

const logSnapshotHead = `{"as_of":1764770712,
 "node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1764740000},
 "event":{"id":3,"name":"Spring Ride 2026","short":"SPRING RIDE","active":true,"day":1,"days":2},
 "presence":[],"phones":[],`

const logRolesPat = `"roles":[{"id":13,"number":"1013","name":"SAG 3","kind":"sag","lane":"SAG","priority":0,
   "holder":{"kind":"extension","extension":"2109","operator":"Pat Rios","callsign":"KF4XYZ","licensed":true,"since":1764760000},"next":""}]`

// logCallB9 is answered by REST 7 and started at the snapshot's as_of.
const logCallB9 = `[{"id":"b-9","parties":[{"number":"2101","role":"","role_number":"","state":"up"},{"number":"1027","role":"REST 7","role_number":"1027","state":"up"}],"started_at":1764770712}]`

// logCallB9Ringing: REST 7 is still being rung.
const logCallB9Ringing = `[{"id":"b-9","parties":[{"number":"2101","role":"","role_number":"","state":"up"},{"number":"1027","role":"REST 7","role_number":"1027","state":"Ringing"}],"started_at":1764770712}]`

func logHello(roles, calls string) json.RawMessage {
	return json.RawMessage(`{"node":"tg-ride","ping_ms":1000,"snapshot":` + logSnapshotHead + roles + `,"calls":` + calls + `}}`)
}

// newLogService runs a linked service whose stream delivers one hello; the
// test then drives the mirror directly.
func newLogService(t *testing.T, clk *fakeClock, hello json.RawMessage) *Service {
	t.Helper()
	st := newTestStore(t)
	seedLink(t, st)
	src := &FakeSource{Block: true, Frames: []FakeFrame{{Topic: TopicHello, Data: hello}}}
	svc := NewService(ServiceConfig{Store: st, Version: "test", Clock: clk.Now, Source: src, TickInterval: time.Hour})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	waitUntilT(t, func() bool { return svc.mirror.Epoch() == 1 })
	return svc
}

func waitUntilT(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition not met in time")
}

// drainInternal collects internal events until the channel is quiet.
func drainInternal(svc *Service, quiet time.Duration) []Event {
	var out []Event
	for {
		select {
		case ev := <-svc.Events():
			if ev.Internal() {
				out = append(out, ev)
			}
		case <-time.After(quiet):
			return out
		}
	}
}

func applyT(t *testing.T, svc *Service, topic, data string) {
	t.Helper()
	if err := svc.mirror.ApplyFrame(topic, json.RawMessage(data)); err != nil {
		t.Fatalf("apply %s: %v", topic, err)
	}
}

func TestServiceCallEndedOnce(t *testing.T) {
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, logCallB9))
	drainInternal(svc, 20*time.Millisecond)

	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", AssociationID: "a1", RoleNumber: "1027", RoleName: "REST 7",
		From: "2101", By: "Maria Lopez", ByCallsign: "KD4VVC"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	clk.Advance(2*time.Minute + 5*time.Second)
	applyT(t, svc, TopicCalls, `{"calls":`+logCallB9+`}`) // still up
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Fatalf("call still up but got %+v", evs)
	}
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	applyT(t, svc, TopicCalls, `{"calls":[]}`) // a duplicate frame
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 || evs[0].Type != EventCallEnded {
		t.Fatalf("events = %+v, want one call_ended", evs)
	}
	e := evs[0].Data.(CallEnded)
	if e.CallID != "b-9" || e.Ref != "n-1" || e.NetID != "net-1" || e.UserID != "u1" || e.By != "Maria Lopez" || e.ByCallsign != "KD4VVC" ||
		e.RoleName != "REST 7" || e.RoleNumber != "1027" || e.From != "2101" || e.Duration != 2*time.Minute+5*time.Second ||
		!e.StartedAt.Equal(t0) || !e.EndedAt.Equal(t0.Add(2*time.Minute+5*time.Second)) ||
		e.LogKey != CallLogKey("tg-ride", 1764740000, "b-9", 1764770712) {
		t.Errorf("call ended = %+v", e)
	}
	// A reconnect's hello without the call says nothing more.
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Errorf("reconnect hello re-logged: %+v", evs)
	}
}

func TestServiceCallEndedAcrossReconnect(t *testing.T) {
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, logCallB9))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	clk.Advance(time.Minute)
	svc.mirror.StreamClosed(nil)
	// The new stream's hello still has the call: nothing yet.
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, logCallB9)))
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Fatalf("call still up after reconnect but got %+v", evs)
	}
	clk.Advance(30 * time.Second)
	applyT(t, svc, TopicPing, `{"as_of":1764770772}`) // the call is still listed at t0+1m30
	clk.Advance(30 * time.Second)
	svc.mirror.StreamClosed(nil)
	// The call ended while the link was down: the next hello ends it, once,
	// at the old stream's last frame (the outage is not call time).
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 || evs[0].Type != EventCallEnded || evs[0].Data.(CallEnded).Duration != 90*time.Second {
		t.Fatalf("events = %+v, want one call_ended of 90 s", evs)
	}
}

func TestServiceCallEndedAfterLongOutage(t *testing.T) {
	// The call really ends 2 min in; the link is down for 25 min. The log
	// says 2 min, not 27.
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, logCallB9))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	clk.Advance(2 * time.Minute)
	applyT(t, svc, TopicPing, `{"as_of":1764770832}`)
	svc.mirror.StreamClosed(nil)
	clk.Advance(25 * time.Minute)
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 {
		t.Fatalf("events = %+v, want one call_ended", evs)
	}
	e := evs[0].Data.(CallEnded)
	if e.Duration != 2*time.Minute || !e.StartedAt.Equal(t0) || !e.EndedAt.Equal(t0.Add(2*time.Minute)) {
		t.Errorf("call ended = %+v, want 2 min from t0", e)
	}
}

func TestServiceCallStartUsesTailgateStartedAt(t *testing.T) {
	// Tailgate says the call started 90 s before as_of (Maria's phone rang
	// first); the bridged frame arrives later. The start is Tailgate's,
	// mapped through as_of so clock skew cancels.
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	clk.Advance(10 * time.Second)
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	applyT(t, svc, TopicCalls, `{"calls":`+strings.Replace(logCallB9, "1764770712", "1764770622", 1)+`}`)
	clk.Advance(time.Minute)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 {
		t.Fatalf("events = %+v, want one call_ended", evs)
	}
	e := evs[0].Data.(CallEnded)
	if !e.StartedAt.Equal(t0.Add(-90*time.Second)) || e.Duration != 160*time.Second {
		t.Errorf("call ended = %+v, want start t0-90s, 160 s", e)
	}
}

func TestServiceUnansweredBridgedCallNotLogged(t *testing.T) {
	// bridged only means the role is being rung (apps.md §8.2): if it never
	// answers, no call is logged.
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	applyT(t, svc, TopicCalls, `{"calls":`+logCallB9Ringing+`}`)
	clk.Advance(40 * time.Second)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	if evs := drainInternal(svc, 30*time.Millisecond); len(evs) != 0 {
		t.Errorf("events = %+v, want none", evs)
	}
	svc.mu.Lock()
	n := len(svc.calls)
	svc.mu.Unlock()
	if n != 0 {
		t.Errorf("%d calls still tracked", n)
	}
}

func TestServiceReusedCallIDAfterTailgateRestart(t *testing.T) {
	// Tailgate restarts and its call ids start over: the second b-9 is a
	// different call, with a different log key.
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, logCallB9))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	clk.Advance(time.Minute)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)

	svc.mirror.StreamClosed(nil)
	restarted := strings.Replace(string(logHello(logRolesPat, `[]`)), `"started_at":1764740000`, `"started_at":1764790000`, 1)
	applyT(t, svc, TopicHello, restarted)
	svc.TrackDial("n-2", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101", By: "Maria Lopez"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-2","state":"bridged","call_id":"b-9"}`)
	applyT(t, svc, TopicCalls, `{"calls":`+logCallB9+`}`)
	clk.Advance(time.Minute)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 2 {
		t.Fatalf("events = %+v, want two call_ended", evs)
	}
	a, b := evs[0].Data.(CallEnded), evs[1].Data.(CallEnded)
	if a.CallID != b.CallID || a.LogKey == b.LogKey {
		t.Errorf("log keys %q and %q, want different keys for the same call id", a.LogKey, b.LogKey)
	}
}

func TestServiceCallNotLoggedWhenNotBridged(t *testing.T) {
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	drainInternal(svc, 20*time.Millisecond)
	for _, state := range []string{"no_answer", "failed"} {
		ref := "n-" + state
		svc.TrackDial(ref, DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101"})
		applyT(t, svc, TopicCallFrom, `{"ref":"`+ref+`","state":"`+state+`"}`)
	}
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	// Someone else's bridged call (not our ref) is not ours to log.
	applyT(t, svc, TopicCallFrom, `{"ref":"n-other","state":"bridged","call_id":"b-7"}`)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	if evs := drainInternal(svc, 30*time.Millisecond); len(evs) != 0 {
		t.Errorf("events = %+v, want none", evs)
	}
}

func TestServiceBridgedCallSeenLater(t *testing.T) {
	// bridged before the calls frame that lists the call: an older calls
	// frame without it must not end it.
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	drainInternal(svc, 20*time.Millisecond)
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Fatalf("ended before it was seen: %+v", evs)
	}
	applyT(t, svc, TopicCalls, `{"calls":`+logCallB9+`}`)
	clk.Advance(30 * time.Second)
	applyT(t, svc, TopicCalls, `{"calls":[]}`)
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 || evs[0].Type != EventCallEnded {
		t.Fatalf("events = %+v, want one call_ended", evs)
	}
}

func TestServiceUnseenBridgedCallIsForgotten(t *testing.T) {
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	svc.TrackDial("n-1", DialRef{UserID: "u1", NetID: "net-1", RoleNumber: "1027", RoleName: "REST 7", From: "2101"})
	applyT(t, svc, TopicCallFrom, `{"ref":"n-1","state":"bridged","call_id":"b-9"}`)
	clk.Advance(dialRefTTL + time.Second)
	svc.tick()
	svc.mu.Lock()
	n := len(svc.calls)
	svc.mu.Unlock()
	if n != 0 {
		t.Errorf("%d calls still tracked", n)
	}
}

func TestServiceHolderChanged(t *testing.T) {
	clk := &fakeClock{now: t0}
	svc := newLogService(t, clk, logHello(logRolesPat, `[]`))
	// The first hello after start compares with nothing: no change.
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Fatalf("first hello produced %+v", evs)
	}
	omar := `"roles":[{"id":13,"number":"1013","name":"SAG 3","kind":"sag","lane":"SAG","priority":0,
   "holder":{"kind":"person","operator":"Omar Haddad","callsign":"KF4ABC","licensed":true,"since":1764770000},"next":""}]`
	applyT(t, svc, TopicRoles, `{`+omar+`}`)
	applyT(t, svc, TopicRoles, `{`+omar+`}`) // a duplicate frame
	evs := drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 || evs[0].Type != EventHolderChanged {
		t.Fatalf("events = %+v, want one holder_changed", evs)
	}
	hc := evs[0].Data.(HolderChanged)
	if hc.EventID != 3 || len(hc.Changes) != 1 || hc.Changes[0].Summary != "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)" || !hc.At.Equal(t0) {
		t.Errorf("holder changed = %+v", hc)
	}
	// A reconnect's hello compares with the mirror it replaces.
	svc.mirror.StreamClosed(nil)
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	evs = drainInternal(svc, 30*time.Millisecond)
	if len(evs) != 1 || evs[0].Data.(HolderChanged).Changes[0].Summary != "SAG 3 1013: Omar Haddad → Pat Rios (Tailgate)" {
		t.Errorf("reconnect events = %+v", evs)
	}
	svc.mirror.StreamClosed(nil)
	applyT(t, svc, TopicHello, string(logHello(logRolesPat, `[]`)))
	if evs := drainInternal(svc, 20*time.Millisecond); len(evs) != 0 {
		t.Errorf("unchanged reconnect produced %+v", evs)
	}
}
