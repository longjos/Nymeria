package tailgate_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
)

func fastBackoff(int) time.Duration { return 20 * time.Millisecond }

// linkedService pairs Nymeria (the real Pairer, through the store's app
// identity) with the fake and starts a service on the stored link.
func linkedService(t *testing.T, f *tailgatetest.Fake, allowPlain bool, mutate func(*tailgate.ServiceConfig)) (*tailgate.Service, *store.SQLiteStore, ed25519.PrivateKey) {
	t.Helper()
	st := newStore(t)
	id, err := tailgate.LoadOrCreateIdentity(st)
	if err != nil {
		t.Fatal(err)
	}
	f.Pair(t, st, id, allowPlain)
	cfg := tailgate.ServiceConfig{Store: st, Version: "test", Backoff: fastBackoff, RevokedRetry: 50 * time.Millisecond, HTTPTimeout: 3 * time.Second}
	if mutate != nil {
		mutate(&cfg)
	}
	svc := tailgate.NewService(cfg)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	return svc, st, id
}

// nextCallFrom returns the next tailgate_callfrom event, skipping others.
func nextCallFrom(t *testing.T, svc *tailgate.Service) (tailgate.Event, tailgate.CallFromMsg) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev := <-svc.Events():
			if ev.Type == tailgate.EventCallFrom {
				return ev, ev.Data.(tailgate.CallFromMsg)
			}
		case <-deadline:
			t.Fatal("no tailgate_callfrom event")
		}
	}
}

func stateIs(svc *tailgate.Service, want string) func() bool {
	return func() bool { return svc.State().Link.State == want }
}

// TestServiceEndToEnd: pair → stream hello → role update → mirror changes
// → dial → callfrom progress to the dialler, against the fake Tailgate.
func TestServiceEndToEnd(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	if !svc.Linked() {
		t.Fatal("not linked")
	}
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	s := svc.State()
	if s.Event == nil || s.Event.Short != "SPRING RIDE" || len(s.Phones) == 0 || s.Phones[0].Number != "2101" || !s.Link.Encrypted || s.Epoch != 1 {
		t.Errorf("after hello: %+v", s)
	}

	f.SetRoles([]tailgate.SnapRole{sag2})
	waitFor(t, "role", func() bool { return len(svc.State().Roles) == 1 })
	if r := svc.State().Roles[0]; r.Holder == nil || r.Holder.Extension != "2109" {
		t.Errorf("role = %+v", r)
	}

	req := tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria Lopez", Callsign: "KD4VVC", Licensed: true}}
	resp, err := svc.Dial(context.Background(), req, tailgate.DialRef{UserID: "u1", NetID: "net-1", AssociationID: "a1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	if resp.Ref == "" || resp.RingTimeout != 30 {
		t.Errorf("dial answer = %+v", resp)
	}
	dials := f.Dials()
	if len(dials) != 1 || dials[0].Ref != resp.Ref || dials[0].To != "1012" || dials[0].By.Callsign != "KD4VVC" {
		t.Errorf("Tailgate got %+v", dials)
	}

	for _, state := range []string{tailgate.CallRingingCaller, tailgate.CallCallerAnswered, tailgate.CallBridged} {
		cf := tailgate.CallFrom{Ref: resp.Ref, State: state}
		if state == tailgate.CallBridged {
			cf.CallID = "b-9"
		}
		f.PushCallFrom(cf)
		ev, msg := nextCallFrom(t, svc)
		if ev.UserID != "u1" || msg.State != state || msg.Ref != resp.Ref || msg.RoleName != "SAG 2" || msg.NetID != "net-1" {
			t.Errorf("%s: event %+v %+v", state, ev, msg)
		}
		if state == tailgate.CallBridged && msg.CallID != "b-9" {
			t.Errorf("bridged without call id: %+v", msg)
		}
	}
}

func TestServiceReconnectMidDialSaysLost(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	resp, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}},
		tailgate.DialRef{UserID: "u1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"})
	if err != nil {
		t.Fatal(err)
	}
	f.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallRingingCaller})
	nextCallFrom(t, svc)

	f.CloseStreams() // Tailgate restarts the stream: no replay of progress
	ev, msg := nextCallFrom(t, svc)
	if ev.UserID != "u1" || msg.State != tailgate.CallLost || msg.Ref != resp.Ref || msg.RoleName != "SAG 2" {
		t.Errorf("lost event = %+v %+v", ev, msg)
	}
	if svc.State().Epoch != 2 {
		t.Errorf("epoch = %d, want 2 after a fresh hello", svc.State().Epoch)
	}
	// The dial may in fact belong to the new stream (the old one was
	// already closed server-side): its real progress still reaches the
	// dialler after "lost".
	f.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallBridged, CallID: "b-1"})
	ev, msg = nextCallFrom(t, svc)
	if ev.UserID != "u1" || msg.State != tailgate.CallBridged || msg.Ref != resp.Ref {
		t.Errorf("progress after lost = %+v %+v", ev, msg)
	}
}

func TestServiceForgedFrameReconnectsAndReseeds(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{PingEvery: time.Hour})
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.ForgeNextFrame()
	f.SetRoles([]tailgate.SnapRole{sag2}) // forged: dropped, stream closed
	waitFor(t, "fresh hello", func() bool { return svc.State().Epoch == 2 })
	// The re-seeding hello carries the role the forged frame claimed.
	if s := svc.State(); len(s.Roles) != 1 || s.Link.State != tailgate.LinkOK {
		t.Errorf("after reconnect: %+v", s)
	}
	if f.Streams() != 2 {
		t.Errorf("streams = %d, want 2", f.Streams())
	}
}

func TestServiceRevokedIsAWarningAndRetries(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, st, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.Revoke()
	waitFor(t, "revoked", stateIs(svc, tailgate.LinkRevoked))
	// Nothing is deleted on an unsigned 410.
	if l, _ := st.LoadTailgateLink(); l == nil || !svc.Linked() {
		t.Error("link deleted on an unsigned 410")
	}
	// It keeps retrying slowly (RevokedRetry), each time with a new seq;
	// any verified answer would return it to normal.
	l, _ := st.LoadTailgateLink()
	seq := l.SeqOut
	waitFor(t, "slow retry", func() bool { l, _ := st.LoadTailgateLink(); return l.SeqOut > seq })
	if s := svc.State(); s.Link.State != tailgate.LinkRevoked {
		t.Errorf("state %s after retry against a revoked link", s.Link.State)
	}
}

// Live S4e: a Tailgate-side DELETE left nothing in Nymeria's log, so an
// admin had no record of why the link went quiet. The first unsigned 410
// is logged once (with the retry interval); the slow retries are not.
func TestServiceRevokedIsLoggedOnce(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	var mu sync.Mutex
	var lines []string
	svc, st, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) {
		c.Logf = func(format string, args ...any) {
			mu.Lock()
			lines = append(lines, fmt.Sprintf(format, args...))
			mu.Unlock()
		}
	})
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.Revoke()
	waitFor(t, "revoked", stateIs(svc, tailgate.LinkRevoked))
	l, _ := st.LoadTailgateLink()
	seq := l.SeqOut
	// at least two more slow retries
	waitFor(t, "slow retries", func() bool { l, _ := st.LoadTailgateLink(); return l.SeqOut >= seq+2 })
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for _, line := range lines {
		if strings.Contains(line, "doesn't know this link") {
			n++
			if !strings.Contains(line, "retrying every 50ms") {
				t.Errorf("revoked line without the retry interval: %q", line)
			}
		}
	}
	if n != 1 {
		t.Errorf("revoked logged %d times, want 1: %q", n, lines)
	}
}

func TestServicePinMismatchStopsTheLink(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	st := newStore(t)
	id, _ := tailgate.LoadOrCreateIdentity(st)
	l := f.Pair(t, st, id, false)
	l.TLSPin = bytes.Repeat([]byte{0x11}, 32) // Tailgate's certificate "changed"
	if err := st.CreateTailgateLink(l); err != nil {
		t.Fatal(err)
	}
	svc := tailgate.NewService(tailgate.ServiceConfig{Store: st, Version: "test", Backoff: fastBackoff})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer svc.Stop()
	waitFor(t, "stopped", stateIs(svc, tailgate.LinkStopped))
	if s := svc.State(); s.Link.StopReason != "cert_changed" {
		t.Errorf("link = %+v", s.Link)
	}
	got, _ := st.LoadTailgateLink()
	if got.StopReason != "cert_changed" {
		t.Errorf("stored stop reason %q", got.StopReason)
	}
	seq := got.SeqOut
	time.Sleep(150 * time.Millisecond)
	if got, _ := st.LoadTailgateLink(); got.SeqOut != seq {
		t.Error("a stopped link kept retrying")
	}
	if len(f.Requests()) != 0 {
		t.Errorf("fell back to plain: %+v", f.Requests())
	}
}

func TestServiceUnlink(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, st, id := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	remote, err := svc.Unlink(context.Background(), "removed in Nymeria")
	if err != nil || remote != nil {
		t.Fatalf("unlink: remote %v, err %v", remote, err)
	}
	if f.Linked(id.Public().(ed25519.PublicKey)) {
		t.Error("Tailgate still holds the link")
	}
	if l, _ := st.LoadTailgateLink(); l != nil || svc.Linked() {
		t.Error("link row kept after unlink")
	}
	if seed, _ := st.LoadTailgateIdentity(); seed == nil {
		t.Error("identity deleted on unlink")
	}
	if s := svc.State(); s.Link.Linked || s.Link.State != tailgate.LinkUnlinked || len(s.Roles) != 0 {
		t.Errorf("state after unlink = %+v", s.Link)
	}
	streams := f.Streams()
	time.Sleep(100 * time.Millisecond)
	if f.Streams() != streams {
		t.Error("stream reconnected after unlink")
	}
	if _, err := svc.Dial(context.Background(), tailgate.DialRequest{}, tailgate.DialRef{}); !errors.Is(err, tailgate.ErrNotLinked) {
		t.Errorf("dial after unlink: %v", err)
	}
}

func TestServiceUnlinkIsBestEffort(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, st, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) { c.HTTPTimeout = 200 * time.Millisecond })
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.Hang()
	remote, err := svc.Unlink(context.Background(), "removed in Nymeria")
	if err != nil || remote == nil {
		t.Errorf("remote %v, err %v: want a remote error and a local delete", remote, err)
	}
	if l, _ := st.LoadTailgateLink(); l != nil {
		t.Error("link kept after a best-effort unlink")
	}
}

func TestServiceSetTransportReconnectsPlain(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	svc, st, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	tr, err := svc.SetTransport(context.Background(), true)
	if err != nil || tr.Transport != tailgate.TransportPlain {
		t.Fatalf("transport = %+v, %v", tr, err)
	}
	waitFor(t, "plain stream", func() bool {
		s := svc.State()
		return s.Epoch >= 2 && s.Link.State == tailgate.LinkOK && s.Link.Transport == tailgate.TransportPlain
	})
	if l, _ := st.LoadTailgateLink(); !l.AppAllowsPlain {
		t.Error("app plain switch not stored")
	}
	reqs := f.Requests()
	if last := reqs[len(reqs)-1]; last.TLS || last.Target != "/api/v1/app/stream?ping=5" {
		t.Errorf("last request %+v, want a plain stream with ping=5", last)
	}
}

func TestServiceStopIsPromptWithHungNode(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.Hang()
	svc, _, _ := linkedService(t, f, false, nil)
	time.Sleep(50 * time.Millisecond)
	done := make(chan struct{})
	go func() { svc.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(2500 * time.Millisecond):
		t.Fatal("Stop did not return with a hung node")
	}
}

func TestServiceDialErrors(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	// Each refusal keeps Tailgate's status, field and sentence for S9's copy.
	cases := []struct {
		status int
		body   map[string]string
	}{
		{403, map[string]string{"error": "This app link can't place calls.", "field": "scopes"}},
		{409, map[string]string{"error": "2101 is on a call.", "field": "from"}},
		{422, map[string]string{"error": "2101 isn't registered: its phone is off or out of range.", "field": "from"}},
		{500, map[string]string{"error": "Tailgate couldn't place the call."}},
		{503, map[string]string{"error": "The phone system is offline: use the radio net."}},
	}
	for _, c := range cases {
		f.DialFunc(func(tailgate.DialRequest) (int, any) { return c.status, c.body })
		_, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}}, tailgate.DialRef{UserID: "u1"})
		var ae *tailgate.APIError
		if !errors.As(err, &ae) || ae.Status != c.status || ae.Field != c.body["field"] || ae.Message != c.body["error"] || !ae.Signed {
			t.Errorf("%d: err = %v (%+v)", c.status, err, ae)
		}
	}
	// A failed dial is forgotten: a stray callfrom for it reaches nobody.
	f.PushCallFrom(tailgate.CallFrom{Ref: f.Dials()[0].Ref, State: tailgate.CallRingingCaller})
	deadline := time.After(200 * time.Millisecond)
	for {
		select {
		case ev := <-svc.Events():
			if ev.Type == tailgate.EventCallFrom {
				t.Fatalf("callfrom for a failed dial: %+v", ev)
			}
		case <-deadline:
			return
		}
	}
}

// TestServiceDialPhoneSystemDown: pbx_up false is Tailgate's up-front 503
// (failed.error pbx_down is reserved and not sent, apps.md §8.2).
func TestServiceDialPhoneSystemDown(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	s := tailgatetest.DialableSnapshot()
	s.Node.PbxUp = false
	f.SetSnapshot(s)
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	_, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}}, tailgate.DialRef{UserID: "u1"})
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 503 || ae.Message != "The phone system is offline: use the radio net." {
		t.Errorf("err = %v", err)
	}
	if len(f.Dials()) != 0 {
		t.Errorf("dialled with the phone system down: %+v", f.Dials())
	}
}

// TestServiceDialRefusedRefMayRetry: a refused ref is not kept by Tailgate
// (apps.md §8.1, bebb90f), so the same ref can be sent again, is dialled
// for real, and its progress reaches the dialler.
func TestServiceDialRefusedRefMayRetry(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 409, map[string]string{"error": "2101 is on a call.", "field": "from"}
	})
	req := tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}, Ref: "n-retry1"}
	meta := tailgate.DialRef{UserID: "u1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"}
	if _, err := svc.Dial(context.Background(), req, meta); err == nil {
		t.Fatal("want the busy refusal")
	}
	f.DialFunc(nil)
	resp, err := svc.Dial(context.Background(), req, meta)
	if err != nil || resp.Ref != "n-retry1" {
		t.Fatalf("retry = %+v, %v", resp, err)
	}
	if n := len(f.Dials()); n != 2 {
		t.Errorf("Tailgate dialled %d times, want 2 (the refused ref was not replayed)", n)
	}
	f.PushCallFrom(tailgate.CallFrom{Ref: "n-retry1", State: tailgate.CallRingingCaller})
	if ev, msg := nextCallFrom(t, svc); ev.UserID != "u1" || msg.Ref != "n-retry1" {
		t.Errorf("callfrom = %+v %+v", ev, msg)
	}
}

// TestServiceUnknownFailedErrorIsInternal: an app treats a failed.error it
// doesn't know as internal (apps.md §8.2).
func TestServiceUnknownFailedErrorIsInternal(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	resp, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}},
		tailgate.DialRef{UserID: "u1", RoleName: "SAG 2"})
	if err != nil {
		t.Fatal(err)
	}
	f.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallFailed, Error: "weird"})
	if _, msg := nextCallFrom(t, svc); msg.State != tailgate.CallFailed || msg.Error != tailgate.CallErrInternal {
		t.Errorf("callfrom = %+v", msg)
	}
}

// TestServiceDialDuringReconnectKeepsProgress: a dial placed while the
// stream is down is reported on the next stream, so the fresh hello must
// not call it lost, and its progress must reach the dialler.
func TestServiceDialDuringReconnectKeepsProgress(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	closed := make(chan struct{}, 4)
	svc, _, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) {
		c.Backoff = func(int) time.Duration {
			select {
			case closed <- struct{}{}:
			default:
			}
			return 300 * time.Millisecond
		}
	})
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.CloseStreams()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not close")
	}
	// In the backoff: no stream is open.
	resp, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}},
		tailgate.DialRef{UserID: "u1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "fresh hello", func() bool { return svc.State().Epoch == 2 })
	f.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallCallerAnswered})
	ev, msg := nextCallFrom(t, svc)
	if ev.UserID != "u1" || msg.State != tailgate.CallCallerAnswered || msg.Ref != resp.Ref {
		t.Errorf("first callfrom = %+v %+v, want caller_answered (not lost)", ev, msg)
	}
}

// TestServiceDialTimeoutKeepsRef: when the answer is lost the call may
// still be placed, so the ref is kept and its progress still arrives.
func TestServiceDialTimeoutKeepsRef(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) { c.HTTPTimeout = 200 * time.Millisecond })
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		time.Sleep(400 * time.Millisecond) // placed, but the 202 comes too late
		return 0, nil
	})
	_, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "M"}}, tailgate.DialRef{UserID: "u1", RoleName: "SAG 2"})
	if err == nil {
		t.Fatal("dial answered in time; want a timeout")
	}
	waitFor(t, "dial reached Tailgate", func() bool { return len(f.Dials()) == 1 })
	f.PushCallFrom(tailgate.CallFrom{Ref: f.Dials()[0].Ref, State: tailgate.CallRingingCaller})
	ev, msg := nextCallFrom(t, svc)
	if ev.UserID != "u1" || msg.State != tailgate.CallRingingCaller {
		t.Errorf("callfrom = %+v %+v", ev, msg)
	}
}

// TestServiceDialRetryRefusedKeepsFirstRef: after a timed-out dial the
// caller retries the same ref; Tailgate answers 429 because the first
// request is still being answered (apps.md §8.1). That refusal is about
// the retry, not the first dial, which may still ring: its progress must
// keep reaching the dialler.
func TestServiceDialRetryRefusedKeepsFirstRef(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) { c.HTTPTimeout = 200 * time.Millisecond })
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	release := make(chan struct{})
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		<-release // the first dial is still being answered
		return 0, nil
	})
	req := tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}, Ref: "n-retry1"}
	meta := tailgate.DialRef{UserID: "u1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"}
	if _, err := svc.Dial(context.Background(), req, meta); err == nil {
		t.Fatal("dial answered in time; want a timeout")
	}
	_, err := svc.Dial(context.Background(), req, meta)
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 429 {
		close(release)
		t.Fatalf("retry = %v, want Tailgate's 429", err)
	}
	close(release)
	waitFor(t, "first dial placed", func() bool { return len(f.Dials()) == 1 })
	f.PushCallFrom(tailgate.CallFrom{Ref: "n-retry1", State: tailgate.CallRingingCaller})
	if ev, msg := nextCallFrom(t, svc); ev.UserID != "u1" || msg.Ref != "n-retry1" || msg.State != tailgate.CallRingingCaller {
		t.Errorf("callfrom = %+v %+v", ev, msg)
	}
}

// TestServiceStreamPingFollowsTLSMove: a plain stream refused with 426
// moves to TLS, and the TLS stream asks for the TLS ping (1 s).
func TestServiceStreamPingFollowsTLSMove(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	svc, _, _ := linkedService(t, f, true, nil)
	waitFor(t, "plain hello", func() bool {
		s := svc.State()
		return s.Link.State == tailgate.LinkOK && s.Link.Transport == tailgate.TransportPlain
	})
	f.SetHostAllowsPlain(false)
	waitFor(t, "tls stream", func() bool {
		s := svc.State()
		return s.Epoch >= 2 && s.Link.State == tailgate.LinkOK && s.Link.Transport != tailgate.TransportPlain
	})
	// The stream in use is the last one opened (the fake records a live
	// stream's status when it ends).
	var last tailgatetest.Request
	for _, r := range f.Requests() {
		if strings.HasPrefix(r.Target, "/api/v1/app/stream") {
			last = r
		}
	}
	if !last.TLS || last.Target != "/api/v1/app/stream?ping=1" {
		t.Errorf("last stream %+v, want TLS with ping=1 (requests %+v)", last, f.Requests())
	}
}

// TestServiceStreamFollowsHostPlainOn: the Tailgate admin allows plain on a
// link whose app side already does. Tailgate closes the stream without a
// link frame first, so Nymeria reconnects on TLS with its old flags; the
// hello then says the link is plain. Nymeria must move the stream to the
// plain port with the plain ping (apps.md §9.2: "the app reconnects on the
// new base URL"), not keep a TLS stream with 1 s pings while it shows the
// link as plain (live interop pass at ca66b76).
func TestServiceStreamFollowsHostPlainOn(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: false})
	svc, _, _ := linkedService(t, f, true, nil)
	waitFor(t, "tls hello", func() bool {
		s := svc.State()
		return s.Link.State == tailgate.LinkOK && s.Link.Transport == tailgate.TransportTLS
	})
	f.SetHostAllowsPlain(true)
	lastStream := func() tailgatetest.Request {
		var last tailgatetest.Request
		for _, r := range f.Requests() {
			if strings.HasPrefix(r.Target, "/api/v1/app/stream") {
				last = r
			}
		}
		return last
	}
	waitFor(t, "plain stream", func() bool {
		s := svc.State()
		last := lastStream()
		return s.Link.State == tailgate.LinkOK && s.Link.Transport == tailgate.TransportPlain &&
			!last.TLS && last.Target == "/api/v1/app/stream?ping=5"
	})
	if s := svc.State(); s.Link.PingMs != 5000 {
		t.Errorf("pingMs = %d, want 5000 on a plain stream", s.Link.PingMs)
	}
}

// S4e review: once revoked, the slow retries were silent and a restored
// link left no trace in the log; a non-410 error between 410s also
// re-logged the revoked line. A hello after a revoke is logged once as the
// link answering again, and only then can the revoked line appear again.
func TestServiceRevokedThenRestoredIsLogged(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	var mu sync.Mutex
	var lines []string
	svc, _, _ := linkedService(t, f, false, func(c *tailgate.ServiceConfig) {
		c.Logf = func(format string, args ...any) {
			mu.Lock()
			lines = append(lines, fmt.Sprintf(format, args...))
			mu.Unlock()
		}
	})
	count := func(sub string) int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, line := range lines {
			if strings.Contains(line, sub) {
				n++
			}
		}
		return n
	}
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	for round := 1; round <= 2; round++ {
		f.Revoke()
		waitFor(t, "revoked", stateIs(svc, tailgate.LinkRevoked))
		f.Restore()
		waitFor(t, "hello again", stateIs(svc, tailgate.LinkOK))
		waitFor(t, "answered again logged", func() bool { return count("link answered again") == round })
		if n := count("doesn't know this link"); n != round {
			t.Errorf("round %d: revoked logged %d times, want %d", round, n, round)
		}
	}
}

// TestServiceSignedGoneForgetsTheLink: a signed 410 is authentic (apps.md
// §5.3 at ca66b76): Tailgate removed the link. Nymeria forgets its side as
// if unlinked (the identity stays) and says so, and stops asking. An
// unsigned 410 stays a warning (TestServiceRevokedIsAWarningAndRetries).
func TestServiceSignedGoneForgetsTheLink(t *testing.T) {
	t.Parallel()
	for _, via := range []string{"stream", "request"} {
		t.Run(via, func(t *testing.T) {
			f := tailgatetest.New(t, tailgatetest.Options{})
			f.SetSnapshot(tailgatetest.DialableSnapshot())
			svc, st, _ := linkedService(t, f, false, nil)
			waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
			f.RemoveDuringNextRequest()
			if via == "stream" {
				f.CloseStreams() // the reconnect's stream request gets the signed 410
			} else {
				_, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}}, tailgate.DialRef{UserID: "u1", From: "2101"})
				if !errors.Is(err, tailgate.ErrLinkRemoved) {
					t.Fatalf("dial: err = %v, want ErrLinkRemoved", err)
				}
			}
			waitFor(t, "forgotten", func() bool { return !svc.Linked() })
			if l, _ := st.LoadTailgateLink(); l != nil {
				t.Error("link row kept after a signed 410")
			}
			if seed, _ := st.LoadTailgateIdentity(); seed == nil {
				t.Error("identity deleted")
			}
			if s := svc.State(); s.Link.Linked || s.Link.State != tailgate.LinkUnlinked {
				t.Errorf("state = %+v", s.Link)
			}
			v := svc.Settings()
			if v.Linked || v.Warning != "Tailgate removed this link, so Nymeria forgot it. Pair again to use Tailgate." {
				t.Errorf("settings = linked %v warning %q", v.Linked, v.Warning)
			}
			reqs := len(f.Requests())
			time.Sleep(150 * time.Millisecond)
			if len(f.Requests()) != reqs {
				t.Error("Nymeria kept asking after the link was removed")
			}
		})
	}
}

// TestServiceDialRefRepeatKeepsTracking: a 429 "still being answered"
// (field ref) means the first send of that ref may still dial: its
// progress must still reach the dialler.
func TestServiceDialRefRepeatKeepsTracking(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	f.SetSnapshot(tailgatetest.DialableSnapshot())
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "hello", stateIs(svc, tailgate.LinkOK))
	f.DialFunc(func(tailgate.DialRequest) (int, any) {
		return 429, map[string]string{"error": "This request is still being answered; try again shortly.", "field": "ref"}
	})
	_, err := svc.Dial(context.Background(), tailgate.DialRequest{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria"}, Ref: "n-1"}, tailgate.DialRef{UserID: "u1", From: "2101"})
	var ae *tailgate.APIError
	if !errors.As(err, &ae) || ae.Status != 429 || ae.Field != "ref" {
		t.Fatalf("err = %v", err)
	}
	f.PushCallFrom(tailgate.CallFrom{Ref: "n-1", State: tailgate.CallRingingCaller})
	if ev, m := nextCallFrom(t, svc); ev.UserID != "u1" || m.Ref != "n-1" {
		t.Errorf("progress went to %q (%+v)", ev.UserID, m)
	}
}
