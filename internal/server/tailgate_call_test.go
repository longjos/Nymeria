package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
)

// Click-to-call (#130), end to end against the fake Tailgate: the real
// signed client, stream and dial.

type callEnv struct {
	*tgTestEnv
	fake  *tailgatetest.Fake
	netID string
	sag2  string // association: tactical "SAG 2" → role 12 (1012)
	ncs   string // association: tactical "NET CTRL" → role 1 (1000)
	op    *session.User
	opTok string
}

// newCallEnv pairs with a fake Tailgate showing tailgatetest.DialableSnapshot
// (after snap edits it), starts the service, links a net to SPRING RIDE and
// matches SAG 2 and NET CTRL.
func newCallEnv(t *testing.T, snap func(*tailgate.Snapshot)) *callEnv {
	t.Helper()
	return newCallEnvTimeout(t, 3*time.Second, snap)
}

// newCallEnvTimeout is newCallEnv with the service's short-request timeout.
func newCallEnvTimeout(t *testing.T, timeout time.Duration, snap func(*tailgate.Snapshot)) *callEnv {
	t.Helper()
	f := tailgatetest.New(t, tailgatetest.Options{})
	s := tailgatetest.DialableSnapshot()
	if snap != nil {
		snap(&s)
	}
	f.SetSnapshot(s)
	db := store.NewSQLiteStore(filepath.Join(t.TempDir(), "test.db"))
	if err := db.Init(); err != nil {
		t.Fatalf("store init: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	id, err := tailgate.LoadOrCreateIdentity(db)
	if err != nil {
		t.Fatal(err)
	}
	f.Pair(t, db, id, false)
	svc := tailgate.NewService(tailgate.ServiceConfig{
		Store: db, Version: "test", HTTPTimeout: timeout,
		Backoff: func(int) time.Duration { return 20 * time.Millisecond }, RevokedRetry: 50 * time.Millisecond,
	})
	t.Cleanup(svc.Stop)
	env := newTailgateServerOn(t, db, svc)
	startOnAir(t, env)
	waitUntil(t, "link ok", func() bool { return svc.State().Link.State == tailgate.LinkOK })

	ce := &callEnv{tgTestEnv: env, fake: f, netID: makeNet(t, env, "Ride")}
	ce.op, ce.opTok = userWithRole(t, env.sess, "Maria Lopez", session.RoleOperator)
	if w := doJSON(t, env.srv, http.MethodPut, "/api/nets/"+ce.netID+"/tailgate", ce.opTok, map[string]any{"eventId": 3}); w.Code != http.StatusOK {
		t.Fatalf("link net: %d %s", w.Code, w.Body)
	}
	checkInWith(t, env, ce.netID, "W4ABC-9", "SAG 2", "sag")
	checkInWith(t, env, ce.netID, "KD4VVC", "NET CTRL", "command")
	ce.sag2, ce.ncs = "a-sag2", "a-ncs"
	if _, err := db.ApplyTailgateAssociations(ce.netID, []store.TailgateAssociation{
		{ID: ce.sag2, NetID: ce.netID, RoleID: 12, RoleNumber: "1012", RoleName: "SAG 2", TargetKind: store.TailgateTargetTactical, TargetRef: "SAG 2", CreatedAt: time.Now()},
		{ID: ce.ncs, NetID: ce.netID, RoleID: 1, RoleNumber: "1000", RoleName: "NET CTRL", TargetKind: store.TailgateTargetTactical, TargetRef: "NET CTRL", CreatedAt: time.Now()},
	}, nil); err != nil {
		t.Fatal(err)
	}
	return ce
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type callResp struct {
	Ref         string `json:"ref"`
	RingTimeout int    `json:"ringTimeout"`
}

func (ce *callEnv) call(t *testing.T, tok, assocID, phone string) (int, callResp, tgErr) {
	t.Helper()
	w := doJSON(t, ce.srv, http.MethodPost, "/api/nets/"+ce.netID+"/tailgate/call", tok, map[string]any{"associationId": assocID, "myPhone": phone})
	var ok callResp
	var e tgErr
	if w.Code == http.StatusAccepted {
		ok = decodeTG[callResp](t, w.Body.Bytes())
	} else if w.Code != http.StatusUnauthorized && w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), `"code"`) {
		e = decodeTG[tgErr](t, w.Body.Bytes())
	}
	return w.Code, ok, e
}

func TestTailgateCallRoleMatrix(t *testing.T) {
	ce := newCallEnv(t, nil)
	tokens := roleTokens(t, ce.sess)
	cases := []struct {
		role  session.Role
		phone string
		want  int
	}{
		{session.RoleObserver, "2101", http.StatusForbidden},
		{session.RolePlotter, "2101", http.StatusForbidden},
		{session.RoleOperator, "2101", http.StatusAccepted},
		{session.RoleAdmin, "2102", http.StatusAccepted},
	}
	for _, tc := range cases {
		t.Run(string(tc.role), func(t *testing.T) {
			if code, _, e := ce.call(t, tokens[tc.role], ce.sag2, tc.phone); code != tc.want {
				t.Errorf("status %d, want %d (%+v)", code, tc.want, e)
			}
		})
	}
	if code, _, _ := ce.call(t, "", ce.sag2, "2103"); code != http.StatusUnauthorized {
		t.Errorf("no session: %d, want 401", code)
	}
	// Only the two allowed roles reached Tailgate.
	if n := len(ce.fake.Dials()); n != 2 {
		t.Errorf("dials = %d, want 2", n)
	}
}

func TestTailgateCallDialsTheRoleNumberAsTheUser(t *testing.T) {
	ce := newCallEnv(t, nil)
	_, hamTok := userWithRole(t, ce.sess, "kd4vvc-9", session.RoleOperator)

	code, resp, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusAccepted {
		t.Fatalf("status %d: %+v", code, e)
	}
	if !regexp.MustCompile(`^n-[0-9a-f]+$`).MatchString(resp.Ref) || resp.RingTimeout != 30 {
		t.Errorf("answer = %+v", resp)
	}
	if code, _, e := ce.call(t, hamTok, ce.ncs, "2102"); code != http.StatusAccepted {
		t.Fatalf("ham status %d: %+v", code, e)
	}
	dials := ce.fake.Dials()
	if len(dials) != 2 {
		t.Fatalf("dials = %+v", dials)
	}
	want := []tailgate.DialRequest{
		{From: "2101", To: "1012", By: tailgate.DialBy{Name: "Maria Lopez", Callsign: "", Licensed: false}, Ref: resp.Ref},
		{From: "2102", To: "1000", By: tailgate.DialBy{Name: "kd4vvc-9", Callsign: "KD4VVC", Licensed: true}},
	}
	for i, d := range dials {
		w := want[i]
		if d.From != w.From || d.To != w.To || d.By != w.By || (w.Ref != "" && d.Ref != w.Ref) {
			t.Errorf("dial %d = %+v, want %+v", i, d, w)
		}
	}
}

func TestTailgateCallProgressGoesOnlyToTheDialler(t *testing.T) {
	ce := newCallEnv(t, nil)
	otherUser, _ := userWithRole(t, ce.sess, "Priya", session.RoleOperator)
	mine := &ws.Client{ID: "c-op", UserID: ce.op.ID, Send: make(chan []byte, 256)}
	other := &ws.Client{ID: "c-other", UserID: otherUser.ID, Send: make(chan []byte, 256)}
	for _, c := range []*ws.Client{mine, other} {
		ce.srv.hub.Register(c)
		t.Cleanup(func() { ce.srv.hub.Unregister(c) })
	}
	time.Sleep(20 * time.Millisecond)

	code, resp, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusAccepted {
		t.Fatalf("status %d: %+v", code, e)
	}
	ce.fake.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallRingingCaller})

	got := collectWS(t, mine, map[string]bool{tailgate.EventCallFrom: true}, 3*time.Second)
	m, ok := got[tailgate.EventCallFrom]
	if !ok {
		t.Fatal("dialler got no tailgate_callfrom")
	}
	var cf tailgate.CallFromMsg
	if err := json.Unmarshal(m.Data, &cf); err != nil {
		t.Fatal(err)
	}
	if cf.Ref != resp.Ref || cf.State != tailgate.CallRingingCaller || cf.NetID != ce.netID || cf.AssociationID != ce.sag2 ||
		cf.RoleNumber != "1012" || cf.RoleName != "SAG 2" || cf.From != "2101" {
		t.Errorf("callfrom = %s", m.Data)
	}
	if got2 := collectWS(t, other, map[string]bool{tailgate.EventCallFrom: true}, 300*time.Millisecond); len(got2[tailgate.EventCallFrom].Data) > 0 {
		t.Error("another user received the dialler's tailgate_callfrom")
	}
}

func TestTailgateCallErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		snap   func(*tailgate.Snapshot)
		fake   func(*tailgatetest.Fake)
		phone  string
		status int
		code   string
		msg    string
		dialed bool // the request reached Tailgate
	}{
		{name: "busy", snap: func(s *tailgate.Snapshot) {
			s.Calls = []tailgate.SnapCall{{ID: "b-1", Parties: []tailgate.SnapParty{{Number: "2101", State: "up"}, {Number: "2109", State: "up"}}, StartedAt: 1764770000}}
		}, phone: "2101", status: http.StatusConflict, code: "busy", msg: "Your phone 2101 is on another call.", dialed: true},
		{name: "unreachable", snap: func(s *tailgate.Snapshot) {
			s.Presence[0].State = "offline"
		}, phone: "2101", status: http.StatusUnprocessableEntity, code: "unreachable_phone", msg: "Can't reach 2101 right now: is it switched on?", dialed: true},
		{name: "pbx down", snap: func(s *tailgate.Snapshot) {
			s.Node.PbxUp = false
		}, phone: "2101", status: http.StatusServiceUnavailable, code: "pbx_down", msg: "Tailgate's phone system is offline: use the radio net.", dialed: true},
		{name: "no dial scope", fake: func(f *tailgatetest.Fake) { f.SetScopes([]string{"read"}) },
			phone: "2101", status: http.StatusForbidden, code: "scope", msg: "Tailgate doesn't let this app ring phones. Ask the Tailgate admin.", dialed: true},
		{name: "rate", fake: func(f *tailgatetest.Fake) { f.RateLimitNext(20 * time.Second) },
			phone: "2101", status: http.StatusTooManyRequests, code: "rate_limited", msg: "Too many calls from Nymeria in a minute: wait 20 s.", dialed: true},
		// The dial's three 429s, told apart by field (apps.md §8.1 at ca66b76).
		{name: "dial rate (no field)", fake: func(f *tailgatetest.Fake) {
			f.DialFunc(func(tailgate.DialRequest) (int, any) {
				return 429, map[string]string{"error": "Too many calls from this app; try again in a minute."}
			})
		}, phone: "2101", status: http.StatusTooManyRequests, code: "rate_limited", msg: "Too many calls from Nymeria in a minute: wait 60 s.", dialed: true},
		{name: "ref still being answered", fake: func(f *tailgatetest.Fake) {
			f.DialFunc(func(tailgate.DialRequest) (int, any) {
				return 429, map[string]string{"error": "This request is still being answered; try again shortly.", "field": "ref"}
			})
		}, phone: "2101", status: http.StatusTooManyRequests, code: "ref_pending", msg: "Tailgate is still answering this call request: wait a moment before trying again.", dialed: true},
		{name: "a call from this phone in progress", fake: func(f *tailgatetest.Fake) {
			f.DialFunc(func(tailgate.DialRequest) (int, any) {
				return 429, map[string]string{"error": "A call from 2101 is still in progress; try again when it ends.", "field": "from"}
			})
		}, phone: "2101", status: http.StatusTooManyRequests, code: "from_in_flight", msg: "A call from your phone 2101 is still in progress: try again when it ends.", dialed: true},
		{name: "link removed (signed 410)", fake: func(f *tailgatetest.Fake) { f.RemoveDuringNextRequest() },
			phone: "2101", status: http.StatusConflict, code: "unlinked", msg: "Tailgate removed this link. Ask an admin to pair again.", dialed: true},
		{name: "tailgate failed", fake: func(f *tailgatetest.Fake) {
			f.DialFunc(func(tailgate.DialRequest) (int, any) {
				return 500, map[string]string{"error": "Tailgate couldn't place the call."}
			})
		}, phone: "2101", status: http.StatusBadGateway, code: "dial_failed", msg: "Tailgate couldn't place the call.", dialed: true},
		{name: "unknown phone", phone: "2999", status: http.StatusBadRequest, code: "bad_from", msg: "2999 isn't a phone on Tailgate. Pick another."},
		{name: "phone turned off", snap: func(s *tailgate.Snapshot) {
			s.Phones[1].Enabled = false
		}, phone: "2102", status: http.StatusBadRequest, code: "bad_from", msg: "2102 isn't a phone on Tailgate. Pick another."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ce := newCallEnv(t, tc.snap)
			if tc.fake != nil {
				tc.fake(ce.fake)
			}
			before := len(ce.fake.Requests())
			code, _, e := ce.call(t, ce.opTok, ce.sag2, tc.phone)
			if code != tc.status || e.Code != tc.code || e.Error != tc.msg {
				t.Errorf("got %d %q %q, want %d %q %q", code, e.Code, e.Error, tc.status, tc.code, tc.msg)
			}
			if reached := len(ce.fake.Requests()) > before; reached != tc.dialed {
				t.Errorf("reached Tailgate = %v, want %v", reached, tc.dialed)
			}
		})
	}
}

// TestTailgateCallFromInFlight: Tailgate keeps a phone in flight until its
// dial's final callfrom and says so with field "from" (apps.md §8.1 at
// ca66b76); Nymeria reads the field, not its own memory of the dial.
func TestTailgateCallFromInFlight(t *testing.T) {
	ce := newCallEnv(t, nil)
	code, first, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusAccepted {
		t.Fatalf("first: %d %+v", code, e)
	}
	code, _, e = ce.call(t, ce.opTok, ce.ncs, "2101")
	if code != http.StatusTooManyRequests || e.Code != "from_in_flight" ||
		e.Error != "A call from your phone 2101 is still in progress: try again when it ends." {
		t.Errorf("second: %d %+v", code, e)
	}
	ce.fake.PushCallFrom(tailgate.CallFrom{Ref: first.Ref, State: tailgate.CallNoAnswer})
	waitUntil(t, "no_answer reached Tailgate's side", func() bool {
		code, _, _ := ce.call(t, ce.opTok, ce.ncs, "2101")
		return code == http.StatusAccepted
	})
}

func TestTailgateCallRetryAfterRefusalUsesANewRef(t *testing.T) {
	ce := newCallEnv(t, nil)
	n := 0
	ce.fake.DialFunc(func(tailgate.DialRequest) (int, any) {
		n++
		if n == 1 {
			return 409, map[string]string{"error": "2101 is on a call.", "field": "from"}
		}
		return 0, nil
	})
	if code, _, _ := ce.call(t, ce.opTok, ce.sag2, "2101"); code != http.StatusConflict {
		t.Fatalf("first: %d", code)
	}
	code, resp, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusAccepted {
		t.Fatalf("retry: %d %+v", code, e)
	}
	d := ce.fake.Dials()
	if len(d) != 2 || d[0].Ref == d[1].Ref || d[1].Ref != resp.Ref {
		t.Errorf("dials = %+v", d)
	}
}

func TestTailgateCallPreconditions(t *testing.T) {
	ce := newCallEnv(t, nil)
	other := makeNet(t, ce.tgTestEnv, "Other")

	post := func(netID string, body any) (int, tgErr) {
		w := doJSON(t, ce.srv, http.MethodPost, "/api/nets/"+netID+"/tailgate/call", ce.opTok, body)
		return w.Code, decodeTG[tgErr](t, w.Body.Bytes())
	}
	cases := []struct {
		name   string
		netID  string
		body   any
		status int
		code   string
	}{
		{"no phone", ce.netID, map[string]any{"associationId": ce.sag2}, http.StatusBadRequest, "bad_request"},
		{"no association", ce.netID, map[string]any{"myPhone": "2101"}, http.StatusBadRequest, "bad_request"},
		{"unknown association", ce.netID, map[string]any{"associationId": "nope", "myPhone": "2101"}, http.StatusNotFound, "not_found"},
		{"net not linked", other, map[string]any{"associationId": ce.sag2, "myPhone": "2101"}, http.StatusConflict, "not_on_air"},
		{"unknown net", "missing", map[string]any{"associationId": ce.sag2, "myPhone": "2101"}, http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code, e := post(tc.netID, tc.body); code != tc.status || e.Code != tc.code {
				t.Errorf("got %d %+v, want %d %s", code, e, tc.status, tc.code)
			}
		})
	}
	if n := len(ce.fake.Dials()); n != 0 {
		t.Errorf("dials = %d, want 0", n)
	}
}

func TestTailgateCallRoleLeftTheEvent(t *testing.T) {
	ce := newCallEnv(t, nil)
	ce.fake.SetRoles(tailgatetest.DialableSnapshot().Roles[:1]) // SAG 2 gone
	waitUntil(t, "roles", func() bool { return len(ce.svc.State().Roles) == 1 })
	code, _, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusConflict || e.Code != "role_gone" || e.Error != "SAG 2 is no longer in SPRING RIDE." {
		t.Errorf("got %d %+v", code, e)
	}
}

func TestTailgateCallLinkDown(t *testing.T) {
	// A stored link whose stream never says hello: connecting, never ok.
	env := newTestTailgateServer(t, true)
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	netID := makeNet(t, env, "Ride")
	_, tok := userWithRole(t, env.sess, "KD4VVC", session.RoleOperator)
	w := doJSON(t, env.srv, http.MethodPost, "/api/nets/"+netID+"/tailgate/call", tok, map[string]any{"associationId": "a", "myPhone": "2101"})
	e := decodeTG[tgErr](t, w.Body.Bytes())
	if w.Code != http.StatusServiceUnavailable || e.Code != "link_down" || e.Error != "Tailgate unreachable: use the radio" {
		t.Errorf("got %d %+v", w.Code, e)
	}
}

func TestTailgateCallUnlinked(t *testing.T) {
	env := newTestTailgateServer(t, false)
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	netID := makeNet(t, env, "Ride")
	_, tok := userWithRole(t, env.sess, "KD4VVC", session.RoleOperator)
	w := doJSON(t, env.srv, http.MethodPost, "/api/nets/"+netID+"/tailgate/call", tok, map[string]any{"associationId": "a", "myPhone": "2101"})
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusConflict || e.Code != "unlinked" {
		t.Errorf("got %d %+v", w.Code, e)
	}
}

// --- My phone (GET|PUT /api/users/me/phone) ---

type myPhoneResp struct {
	Callsign    string  `json:"callsign"`
	Extension   *string `json:"extension"`
	CanRemember bool    `json:"canRemember"`
}

func TestMyPhoneRoleMatrix(t *testing.T) {
	env := newTestTailgateServer(t, false)
	tokens := roleTokens(t, env.sess)
	cases := []struct {
		role     session.Role
		get, put int
	}{
		{session.RoleObserver, http.StatusForbidden, http.StatusForbidden},
		{session.RolePlotter, http.StatusForbidden, http.StatusForbidden},
		{session.RoleOperator, http.StatusOK, http.StatusUnprocessableEntity}, // "UOperator" is no callsign
		{session.RoleAdmin, http.StatusOK, http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(string(tc.role), func(t *testing.T) {
			if w := doJSON(t, env.srv, http.MethodGet, "/api/users/me/phone", tokens[tc.role], nil); w.Code != tc.get {
				t.Errorf("GET %d, want %d", w.Code, tc.get)
			}
			if w := doJSON(t, env.srv, http.MethodPut, "/api/users/me/phone", tokens[tc.role], map[string]any{"extension": "2101"}); w.Code != tc.put {
				t.Errorf("PUT %d, want %d: %s", w.Code, tc.put, w.Body)
			}
		})
	}
	if w := doJSON(t, env.srv, http.MethodGet, "/api/users/me/phone", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no session: %d", w.Code)
	}
}

func TestMyPhoneRememberedByCallsign(t *testing.T) {
	env := newTestTailgateServer(t, false)
	_, tok := userWithRole(t, env.sess, "KD4VVC", session.RoleOperator)
	_, ssidTok := userWithRole(t, env.sess, "kd4vvc-7", session.RoleOperator)
	_, nameTok := userWithRole(t, env.sess, "Maria", session.RoleOperator)

	get := func(tok string) myPhoneResp {
		w := doJSON(t, env.srv, http.MethodGet, "/api/users/me/phone", tok, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %d %s", w.Code, w.Body)
		}
		if !strings.Contains(w.Body.String(), `"extension":`) {
			t.Errorf("extension key missing: %s", w.Body)
		}
		return decodeTG[myPhoneResp](t, w.Body.Bytes())
	}
	if p := get(tok); p.Callsign != "KD4VVC" || p.Extension != nil || !p.CanRemember {
		t.Errorf("fresh = %+v", p)
	}
	w := doJSON(t, env.srv, http.MethodPut, "/api/users/me/phone", tok, map[string]any{"extension": " 2101 "})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %d %s", w.Code, w.Body)
	}
	if p := decodeTG[myPhoneResp](t, w.Body.Bytes()); p.Extension == nil || *p.Extension != "2101" {
		t.Errorf("PUT answer = %s", w.Body)
	}
	// Another session with the same callsign (any SSID) sees it: sessions
	// live in memory, the callsign is what persists.
	if p := get(ssidTok); p.Callsign != "KD4VVC" || p.Extension == nil || *p.Extension != "2101" {
		t.Errorf("same callsign = %+v", p)
	}
	if row, err := env.db.LoadTailgateMyPhone("KD4VVC"); err != nil || row == nil || row.Extension != "2101" {
		t.Errorf("stored = %+v, %v", row, err)
	}

	// No callsign: works per call, never remembered.
	if p := get(nameTok); p.Callsign != "" || p.CanRemember || p.Extension != nil {
		t.Errorf("no callsign = %+v", p)
	}
	w = doJSON(t, env.srv, http.MethodPut, "/api/users/me/phone", nameTok, map[string]any{"extension": "2101"})
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusUnprocessableEntity || e.Code != "no_callsign" ||
		e.Error != "Sign in with your callsign to remember a phone." {
		t.Errorf("no callsign PUT = %d %+v", w.Code, e)
	}

	// Bad numbers are refused; empty forgets.
	if w := doJSON(t, env.srv, http.MethodPut, "/api/users/me/phone", tok, map[string]any{"extension": "21a1"}); w.Code != http.StatusBadRequest {
		t.Errorf("bad extension: %d", w.Code)
	}
	w = doJSON(t, env.srv, http.MethodPut, "/api/users/me/phone", tok, map[string]any{"extension": ""})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"extension":null`) {
		t.Errorf("forget: %d %s", w.Code, w.Body)
	}
	if p := get(tok); p.Extension != nil {
		t.Errorf("after forget = %+v", p)
	}
}

func TestSessionCallsign(t *testing.T) {
	cases := []struct {
		name, callsign, want string
	}{
		{"KD4VVC", "", "KD4VVC"},
		{"kd4vvc", "", "KD4VVC"},
		{" KD4VVC-9 ", "", "KD4VVC"},
		{"W4ABC", "", "W4ABC"},
		{"N0CALL-15", "", "N0CALL"},
		{"2E0ABC", "", "2E0ABC"},
		{"Maria", "", ""},
		{"Maria Lopez", "", ""},
		{"KD4VVC Maria", "", ""},
		{"ABC", "", ""},
		{"12345", "", ""},
		{"", "", ""},
		{"Maria", "kf4xyz-3", "KF4XYZ"}, // an explicit callsign wins
	}
	for _, tc := range cases {
		u := &session.User{Name: tc.name, Callsign: tc.callsign}
		if got := sessionCallsign(u); got != tc.want {
			t.Errorf("sessionCallsign(%q, %q) = %q, want %q", tc.name, tc.callsign, got, tc.want)
		}
	}
	if got := sessionCallsign(nil); got != "" {
		t.Errorf("nil user = %q", got)
	}
}

func TestDialByName(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Maria Lopez", "Maria Lopez"},
		{"  Rosa\tDiaz ", "Rosa Diaz"},
		{"José Núñez", "José Núñez"},                                     // printable, not only ASCII (apps.md §8.1)
		{"Jose\u0301 Nu\u0303n\u0303ez", "Jose\u0301 Nu\u0303n\u0303ez"}, // combining accents are marks: kept
		{"Maria\u00a0Lopez", "Maria Lopez"},                              // NBSP never reaches Tailgate
		{"\u00a0Maria\u2003\u2003Lopez\u00a0", "Maria Lopez"},            // nor any other Unicode space
		{"Ma\u200bria\u200d", "Maria"},                                   // zero-width (format) characters dropped
		{"Maria\u0085Lopez\u2028", "Maria Lopez"},                        // C1 / line separators
		{"\u00a0\u00a0", "Nymeria operator"},
		{"Ana\xffMaria", "AnaMaria"}, // invalid UTF-8 dropped
		{"A\x00B\x7fC", "ABC"},
		{"", "Nymeria operator"},
		{" \t ", "Nymeria operator"},
		{strings.Repeat("x", 80), strings.Repeat("x", 64)},
		{strings.Repeat("é", 80), strings.Repeat("é", 64)},
	}
	for _, tc := range cases {
		got := dialByName(tc.in)
		if got != tc.want {
			t.Errorf("dialByName(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if !validDialByName(got) {
			t.Errorf("dialByName(%q) = %q breaks apps.md §8.1", tc.in, got)
		}
	}
}

// validDialByName is Tailgate's by.name rule (apps.md §8.1 at ca66b76):
// valid UTF-8, 1–64 code points, each unicode.IsPrint, not all spaces.
func validDialByName(s string) bool {
	if !utf8.ValidString(s) || strings.TrimSpace(s) == "" {
		return false
	}
	n := 0
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
		n++
	}
	return n >= 1 && n <= 64
}

func TestTailgateDialTimeoutKeepsTheRef(t *testing.T) {
	// The request may have reached Tailgate: the browser keeps following
	// the ref so later progress (ringing, bridged) still shows.
	w := httptest.NewRecorder()
	(&Server{}).writeDialError(w, "2101", "n-abc", context.DeadlineExceeded)
	if w.Code != http.StatusGatewayTimeout {
		t.Fatalf("status %d", w.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "dial_unknown" || body["ref"] != "n-abc" || body["error"] == "" {
		t.Errorf("body = %v", body)
	}
}

// TestTailgateDialConnectTimeoutIsLinkDown: a timeout while connecting
// means the request never left Nymeria, so Tailgate cannot ring: that is
// link_down (use the radio), not an unknown outcome to keep following.
func TestTailgateDialConnectTimeoutIsLinkDown(t *testing.T) {
	cases := []struct {
		name     string
		err      error
		wantCode int
		want     string
	}{
		{"connect deadline", fmt.Errorf("%w: %w", tailgate.ErrUnreachable, &url.Error{Op: "Post", URL: "https://x", Err: &net.OpError{Op: "dial", Net: "tcp", Err: context.DeadlineExceeded}}), http.StatusServiceUnavailable, "link_down"},
		{"connect i/o timeout", fmt.Errorf("%w: %w", tailgate.ErrUnreachable, &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}), http.StatusServiceUnavailable, "link_down"},
		{"read timeout after send", fmt.Errorf("%w: %w", tailgate.ErrUnreachable, &net.OpError{Op: "read", Net: "tcp", Err: os.ErrDeadlineExceeded}), http.StatusGatewayTimeout, "dial_unknown"},
		{"request deadline", fmt.Errorf("%w: %w", tailgate.ErrUnreachable, context.DeadlineExceeded), http.StatusGatewayTimeout, "dial_unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			(&Server{}).writeDialError(w, "2101", "n-abc", tc.err)
			var body map[string]string
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != tc.wantCode || body["code"] != tc.want {
				t.Errorf("%v -> %d %v, want %d %s", tc.err, w.Code, body, tc.wantCode, tc.want)
			}
		})
	}
}

// TestTailgateCallHungTailgate (#131): a Tailgate that takes requests and
// never answers costs one bounded wait. The dial ends within the service's
// request timeout (the ref is kept: Tailgate may still ring), and nothing
// else in Nymeria waits on it meanwhile.
func TestTailgateCallHungTailgate(t *testing.T) {
	const timeout = 500 * time.Millisecond
	ce := newCallEnvTimeout(t, timeout, nil)
	ce.fake.Hang()

	type result struct {
		code int
		body string
		took time.Duration
	}
	done := make(chan result, 1)
	go func() {
		start := time.Now()
		w := doJSON(t, ce.srv, http.MethodPost, "/api/nets/"+ce.netID+"/tailgate/call", ce.opTok, map[string]any{"associationId": ce.sag2, "myPhone": "2101"})
		done <- result{w.Code, w.Body.String(), time.Since(start)}
	}()

	// While the dial hangs, the rest of the server answers at once.
	for _, path := range []string{"/api/stations", "/api/nets/" + ce.netID, "/api/tailgate/state", "/api/nets/" + ce.netID + "/tailgate"} {
		start := time.Now()
		w := doJSON(t, ce.srv, http.MethodGet, path, ce.opTok, nil)
		if w.Code != http.StatusOK {
			t.Errorf("GET %s during a hung dial = %d %s", path, w.Code, w.Body)
		}
		if d := time.Since(start); d > 200*time.Millisecond {
			t.Errorf("GET %s took %v during a hung dial", path, d)
		}
	}

	select {
	case r := <-done:
		if r.took > timeout+time.Second {
			t.Errorf("hung dial took %v, want about %v", r.took, timeout)
		}
		var body map[string]string
		if err := json.Unmarshal([]byte(r.body), &body); err != nil {
			t.Fatalf("body %q: %v", r.body, err)
		}
		if r.code != http.StatusGatewayTimeout || body["code"] != "dial_unknown" || body["ref"] == "" {
			t.Errorf("hung dial = %d %v", r.code, body)
		}
	case <-time.After(timeout + 3*time.Second):
		t.Fatal("dial against a hung Tailgate never returned")
	}
}
