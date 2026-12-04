package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/activity"
	"github.com/narvel/nymeria/internal/annotation"
	"github.com/narvel/nymeria/internal/checkpoint"
	"github.com/narvel/nymeria/internal/config"
	"github.com/narvel/nymeria/internal/message"
	"github.com/narvel/nymeria/internal/netcontrol"
	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/station"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/transport"
)

type tgTestEnv struct {
	srv  *Server
	db   *store.SQLiteStore
	sess *session.MemoryManager
	svc  *tailgate.Service
	src  *tailgate.FakeSource
	nets *netcontrol.Manager
	ann  *annotation.Manager
	cps  *checkpoint.Manager
}

const tgTestSnapshot = `{"as_of":1764770712,
 "link":{"label":"NYMERIA-NCS","scopes":["read","dial"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false},
 "node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1764740000},
 "event":{"id":3,"name":"Spring Ride 2026","short":"SPRING RIDE","active":true,"day":1,"days":2},
 "roles":[{"id":12,"number":"1012","name":"SAG 2","kind":"sag","lane":"SAG","priority":0,
   "holder":{"kind":"extension","extension":"2109","operator":"Rosa Diaz","callsign":"KF4XYZ","licensed":true,"since":1764760000},
   "next":"NET CTRL 1000"}],
 "presence":[{"number":"2109","state":"online","last_seen":1764770700,"since":1764760100}],
 "calls":[],
 "phones":[{"number":"2101","name":"Maria's desk","operator_callsign":"KD4VVC","enabled":true}]}`

// newTestTailgateServer builds a server with a real store, sessions and a
// Tailgate service fed by a FakeSource. linked seeds a stored link. The
// service is not started: call env.svc.Start once WS clients are in.
func newTestTailgateServer(t *testing.T, linked bool, frames ...tailgate.FakeFrame) *tgTestEnv {
	t.Helper()
	db := store.NewSQLiteStore(filepath.Join(t.TempDir(), "test.db"))
	if err := db.Init(); err != nil {
		t.Fatalf("store init: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if linked {
		if err := db.CreateTailgateLink(store.TailgateLink{
			Address: "tg-ride.local.mesh", Host: "tg-ride.local.mesh", APIPort: 8470, AppTLSPort: 8471,
			Name: "tg-ride", Prefix: "445", Version: "0.9.0",
			PeerIDPub: bytes.Repeat([]byte{0xA1}, 32), TLSPin: bytes.Repeat([]byte{0xB2}, 32), LinkKey: bytes.Repeat([]byte{0xC3}, 32),
			CheckNumber: "849423", Scopes: []string{"read", "dial"}, PairedAt: time.Now(), PairedBy: "Maria",
		}); err != nil {
			t.Fatal(err)
		}
	}
	src := &tailgate.FakeSource{Block: true, Frames: frames}
	svc := tailgate.NewService(tailgate.ServiceConfig{Store: db, Version: "test", Source: src, TickInterval: time.Hour})
	t.Cleanup(svc.Stop)
	env := newTailgateServerOn(t, db, svc)
	env.src = src
	return env
}

// newTailgateServerOn builds the server around a given store and service.
func newTailgateServerOn(t *testing.T, db *store.SQLiteStore, svc *tailgate.Service) *tgTestEnv {
	t.Helper()
	tracker := station.NewMemoryTracker(config.StationConfig{Callsign: "N0CALL", TrackMaxPoints: 10, StaleTimeout: time.Hour})
	sessMgr := session.NewMemoryManager(session.MemoryManagerConfig{InactivityTimeout: 30 * time.Minute})
	netMgr := netcontrol.NewManager(db, tracker)
	annMgr := annotation.NewManager(db)
	cpMgr := checkpoint.NewManager(db, annMgr)
	srv := New(tracker, transport.NewManager(), message.Engine(nil), db,
		WithSessionManager(sessMgr),
		WithNetControlManager(netMgr),
		WithAnnotationManager(annMgr),
		WithCheckpointManager(cpMgr),
		WithTailgate(svc),
		WithActivityLogger(activity.NewStoreLogger(db)),
	)
	return &tgTestEnv{srv: srv, db: db, sess: sessMgr, svc: svc, nets: netMgr, ann: annMgr, cps: cpMgr}
}

func helloFrame(snapshot string) tailgate.FakeFrame {
	return tailgate.FakeFrame{Topic: tailgate.TopicHello, Data: json.RawMessage(`{"node":"tg-ride","ping_ms":1000,"snapshot":` + snapshot + `}`)}
}

// nullLists reports list-valued keys that decoded as null.
func nullLists(t *testing.T, body []byte) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	var all []string
	findNulls(v, "", &all)
	nullable := map[string]bool{"node": true, "event": true, "receivedAt": true, "lastFrameAt": true, "lastHelloAt": true, "holder": true, "eventLink": true, "onAir": true}
	var out []string
	for _, p := range all {
		key := p[strings.LastIndex(p, ".")+1:]
		if !nullable[key] {
			out = append(out, p)
		}
	}
	return out
}

func TestGetTailgateStateRoles(t *testing.T) {
	env := newTestTailgateServer(t, false)
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The first session is auto-approved as admin; make one per role.
	_, adminTok := userWithRole(t, env.sess, "Admin", session.RoleAdmin)
	tokens := map[session.Role]string{session.RoleAdmin: adminTok}
	for _, r := range []session.Role{session.RoleObserver, session.RolePlotter, session.RoleOperator} {
		_, tok := userWithRole(t, env.sess, "U"+string(r), r)
		tokens[r] = tok
	}
	for role, tok := range tokens {
		w := doJSON(t, env.srv, http.MethodGet, "/api/tailgate/state", tok, nil)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d", role, w.Code)
		}
	}
	if w := doJSON(t, env.srv, http.MethodGet, "/api/tailgate/state", "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no session: status %d, want 401", w.Code)
	}
}

func TestGetTailgateStateUnlinked(t *testing.T) {
	env := newTestTailgateServer(t, false)
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, tok := userWithRole(t, env.sess, "Obs", session.RoleObserver)
	w := doJSON(t, env.srv, http.MethodGet, "/api/tailgate/state", tok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var st tailgate.StateView
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if st.Link.Linked || st.Link.State != tailgate.LinkUnlinked || st.Roles == nil || len(st.Roles) != 0 {
		t.Errorf("state = %+v", st)
	}
	if nulls := nullLists(t, w.Body.Bytes()); len(nulls) > 0 {
		t.Errorf("nulls at %v: %s", nulls, w.Body)
	}
	if !strings.Contains(w.Body.String(), `"linked":false`) || !strings.Contains(w.Body.String(), `"state":"unlinked"`) {
		t.Errorf("body = %s", w.Body)
	}
}

func TestGetTailgateStateLinkedNeverLeaksKeys(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, tok := userWithRole(t, env.sess, "Obs", session.RoleObserver)
	var body []byte
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		w := doJSON(t, env.srv, http.MethodGet, "/api/tailgate/state", tok, nil)
		body = w.Body.Bytes()
		if strings.Contains(string(body), `"state":"ok"`) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var st tailgate.StateView
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatal(err)
	}
	if st.Link.State != tailgate.LinkOK || len(st.Roles) != 1 || st.Roles[0].Holder.Operator != "Rosa Diaz" || st.Link.CertPin != "B2B2-B2B2" {
		t.Errorf("state = %s", body)
	}
	for _, secret := range [][]byte{bytes.Repeat([]byte{0xC3}, 32), bytes.Repeat([]byte{0xB2}, 32), bytes.Repeat([]byte{0xA1}, 32)} {
		for _, enc := range []string{
			strings.ToLower(hexString(secret)), strings.ToUpper(hexString(secret)),
			b64std(secret), b64raw(secret),
		} {
			if strings.Contains(string(body), enc) {
				t.Errorf("state leaks key bytes (%s)", enc[:8])
			}
		}
	}
}

func TestGetTailgateStateNotConfigured(t *testing.T) {
	srv, _, sessMgr := newTestNetServer(t)
	_, tok := userWithRole(t, sessMgr, "Obs", session.RoleObserver)
	w := doJSON(t, srv, http.MethodGet, "/api/tailgate/state", tok, nil)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d, want 503", w.Code)
	}
	var body map[string]string
	json.Unmarshal(w.Body.Bytes(), &body)
	if body["error"] == "" || body["code"] != "not_configured" {
		t.Errorf("body = %v", body)
	}
}

type wsMsg struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

func collectWS(t *testing.T, c *ws.Client, want map[string]bool, d time.Duration) map[string]wsMsg {
	t.Helper()
	got := map[string]wsMsg{}
	deadline := time.After(d)
	for {
		done := true
		for typ := range want {
			if _, ok := got[typ]; !ok {
				done = false
			}
		}
		if done {
			return got
		}
		select {
		case raw := <-c.Send:
			var m wsMsg
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatalf("bad ws message %s", raw)
			}
			if strings.HasPrefix(m.Type, "tailgate_") {
				got[m.Type] = m
			}
		case <-deadline:
			return got
		}
	}
}

func TestTailgateBridgeBroadcastsAndTargetsCallFrom(t *testing.T) {
	env := newTestTailgateServer(t, true,
		helloFrame(tgTestSnapshot),
		tailgate.FakeFrame{Topic: tailgate.TopicRoles, Data: json.RawMessage(`{"roles":[]}`)},
		tailgate.FakeFrame{Topic: tailgate.TopicPresence, Data: json.RawMessage(`{"presence":[{"number":"2109","state":"offline","last_seen":1764770700,"since":1764770716}]}`)},
		tailgate.FakeFrame{Topic: tailgate.TopicCalls, Data: json.RawMessage(`{"calls":[{"id":"b-9","parties":[{"number":"2101","role":"","role_number":"","state":"up"},{"number":"2109","role":"SAG 2","role_number":"1012","state":"ringing"}],"started_at":1764770720}]}`)},
		tailgate.FakeFrame{Topic: tailgate.TopicPhones, Data: json.RawMessage(`{"phones":[]}`)},
		tailgate.FakeFrame{Topic: tailgate.TopicCallFrom, Data: json.RawMessage(`{"ref":"n-7f3a","state":"ringing_caller"}`)},
	)
	u1 := &ws.Client{ID: "c1", UserID: "u1", Send: make(chan []byte, 64)}
	u2 := &ws.Client{ID: "c2", UserID: "u2", Send: make(chan []byte, 64)}
	env.srv.hub.Register(u1)
	env.srv.hub.Register(u2)
	defer env.srv.hub.Unregister(u1)
	defer env.srv.hub.Unregister(u2)
	time.Sleep(50 * time.Millisecond)

	env.svc.TrackDial("n-7f3a", tailgate.DialRef{UserID: "u1", NetID: "net-1", AssociationID: "a1", RoleNumber: "1012", RoleName: "SAG 2", From: "2101"})
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}

	want := map[string]bool{
		tailgate.EventSnapshot: true, tailgate.EventRoles: true, tailgate.EventPresence: true,
		tailgate.EventCalls: true, tailgate.EventPhones: true, tailgate.EventCallFrom: true,
	}
	got := collectWS(t, u1, want, 2*time.Second)
	for typ := range want {
		if _, ok := got[typ]; !ok {
			t.Errorf("u1 missing %s", typ)
		}
	}
	for typ, m := range got {
		if nulls := nullLists(t, m.Data); len(nulls) > 0 {
			t.Errorf("%s has null lists at %v: %s", typ, nulls, m.Data)
		}
	}
	if m, ok := got[tailgate.EventCalls]; ok {
		if !strings.Contains(string(m.Data), `"roleNumber":"1012"`) || !strings.Contains(string(m.Data), `"startedAt":1764770720`) || !strings.Contains(string(m.Data), `"asOf"`) {
			t.Errorf("calls payload not camelCase: %s", m.Data)
		}
	}
	if m, ok := got[tailgate.EventPresence]; ok && !strings.Contains(string(m.Data), `"lastSeen":1764770700`) {
		t.Errorf("presence payload: %s", m.Data)
	}
	if m, ok := got[tailgate.EventCallFrom]; ok {
		var cf tailgate.CallFromMsg
		json.Unmarshal(m.Data, &cf)
		if cf.Ref != "n-7f3a" || cf.State != "ringing_caller" || cf.NetID != "net-1" || cf.RoleName != "SAG 2" {
			t.Errorf("callfrom = %s", m.Data)
		}
	}

	// u2 gets the broadcasts but never u1's call progress.
	got2 := collectWS(t, u2, map[string]bool{tailgate.EventCalls: true, tailgate.EventCallFrom: true}, 300*time.Millisecond)
	if _, ok := got2[tailgate.EventCalls]; !ok {
		t.Error("u2 missing the broadcast tailgate_calls")
	}
	if _, ok := got2[tailgate.EventCallFrom]; ok {
		t.Error("u2 received u1's tailgate_callfrom")
	}
}

func TestForwardTailgateEventSkipsInternal(t *testing.T) {
	s := &Server{hub: ws.NewHub()}
	go s.hub.Run()
	c := &ws.Client{ID: "c", UserID: "u", Send: make(chan []byte, 8)}
	s.hub.Register(c)
	time.Sleep(20 * time.Millisecond)
	s.forwardTailgateEvent(tailgate.Event{Type: tailgate.EventCallEnded, Data: map[string]string{"callId": "b-9"}})
	s.forwardTailgateEvent(tailgate.Event{Type: tailgate.EventRoles, Data: tailgate.RolesMsg{Roles: []tailgate.RoleView{}}})
	select {
	case raw := <-c.Send:
		if !strings.Contains(string(raw), `"type":"tailgate_roles"`) {
			t.Errorf("first message = %s, want tailgate_roles (internal events never sent)", raw)
		}
	case <-time.After(time.Second):
		t.Fatal("no message")
	}
	select {
	case raw := <-c.Send:
		t.Errorf("unexpected %s", raw)
	case <-time.After(50 * time.Millisecond):
	}
}

func hexString(b []byte) string { return hex.EncodeToString(b) }
func b64std(b []byte) string    { return base64.StdEncoding.EncodeToString(b) }
func b64raw(b []byte) string    { return base64.RawStdEncoding.EncodeToString(b) }
