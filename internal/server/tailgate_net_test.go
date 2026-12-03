package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

// tgOffAirSnapshot is tgTestSnapshot with the event off air.
var tgOffAirSnapshot = strings.Replace(tgTestSnapshot, `"active":true`, `"active":false`, 1)

// startOnAir starts the service and waits until the mirror holds the
// snapshot's event.
func startOnAir(t *testing.T, env *tgTestEnv) {
	t.Helper()
	if err := env.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if env.svc.State().Event != nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("mirror never got the event")
}

func makeNet(t *testing.T, env *tgTestEnv, name string) string {
	t.Helper()
	n, err := env.nets.CreateNet(store.Net{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return n.ID
}

func roleTokens(t *testing.T, sess *session.MemoryManager) map[session.Role]string {
	t.Helper()
	_, adminTok := userWithRole(t, sess, "Admin", session.RoleAdmin)
	out := map[session.Role]string{session.RoleAdmin: adminTok}
	for _, r := range []session.Role{session.RoleObserver, session.RolePlotter, session.RoleOperator} {
		_, tok := userWithRole(t, sess, "U"+string(r), r)
		out[r] = tok
	}
	return out
}

func decodeNetTailgate(t *testing.T, body []byte) tailgate.NetTailgateView {
	t.Helper()
	var v tailgate.NetTailgateView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	return v
}

func TestNetTailgateRoleMatrix(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	startOnAir(t, env)
	netID := makeNet(t, env, "Ride")
	tokens := roleTokens(t, env.sess)
	path := "/api/nets/" + netID + "/tailgate"

	cases := []struct {
		role          session.Role
		get, put, del int
	}{
		{session.RoleObserver, http.StatusOK, http.StatusForbidden, http.StatusForbidden},
		{session.RolePlotter, http.StatusOK, http.StatusForbidden, http.StatusForbidden},
		{session.RoleOperator, http.StatusOK, http.StatusOK, http.StatusOK},
		{session.RoleAdmin, http.StatusOK, http.StatusOK, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(string(tc.role), func(t *testing.T) {
			tok := tokens[tc.role]
			if w := doJSON(t, env.srv, http.MethodGet, path, tok, nil); w.Code != tc.get {
				t.Errorf("GET %d, want %d: %s", w.Code, tc.get, w.Body)
			}
			if w := doJSON(t, env.srv, http.MethodPut, path, tok, map[string]any{"eventId": 3}); w.Code != tc.put {
				t.Errorf("PUT %d, want %d: %s", w.Code, tc.put, w.Body)
			}
			if w := doJSON(t, env.srv, http.MethodDelete, path, tok, nil); w.Code != tc.del {
				t.Errorf("DELETE %d, want %d: %s", w.Code, tc.del, w.Body)
			}
		})
	}
	if w := doJSON(t, env.srv, http.MethodGet, path, "", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("no session GET %d, want 401", w.Code)
	}
}

func TestNetTailgateGetView(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	startOnAir(t, env)
	netID := makeNet(t, env, "Ride")
	tokens := roleTokens(t, env.sess)

	w := doJSON(t, env.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate", tokens[session.RoleObserver], nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	if nulls := nullLists(t, w.Body.Bytes()); len(nulls) > 0 {
		t.Errorf("nulls at %v: %s", nulls, w.Body)
	}
	for _, key := range []string{`"eventLink":null`, `"onAir":{`, `"linked":true`, `"linkState":"ok"`, `"boardUrl":"http://tg-ride.local.mesh:8470/"`, `"associations":[]`, `"unmatchedRoles":[`} {
		if !strings.Contains(w.Body.String(), key) {
			t.Errorf("body lacks %s: %s", key, w.Body)
		}
	}
	v := decodeNetTailgate(t, w.Body.Bytes())
	if v.OnAir == nil || v.OnAir.ID != 3 || v.OnAir.Short != "SPRING RIDE" {
		t.Errorf("onAir = %+v", v.OnAir)
	}
	if len(v.UnmatchedRoles) != 0 {
		t.Errorf("unmatchedRoles for an unlinked net = %+v", v.UnmatchedRoles)
	}
	// The link key never reaches a browser.
	for _, leak := range []string{"linkKey", "link_key", b64raw([]byte{0xC3, 0xC3, 0xC3})} {
		if strings.Contains(w.Body.String(), leak) {
			t.Errorf("view leaks %q: %s", leak, w.Body)
		}
	}
}

func TestNetTailgateLinkAndUnlink(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	startOnAir(t, env)
	netID := makeNet(t, env, "Ride")
	opUser, opTok := userWithRole(t, env.sess, "KD4VVC", session.RoleOperator)
	path := "/api/nets/" + netID + "/tailgate"

	w := doJSON(t, env.srv, http.MethodPut, path, opTok, map[string]any{"eventId": 3})
	if w.Code != http.StatusOK {
		t.Fatalf("PUT %d: %s", w.Code, w.Body)
	}
	v := decodeNetTailgate(t, w.Body.Bytes())
	if v.EventLink == nil || v.EventLink.NetID != netID || v.EventLink.EventID != 3 ||
		v.EventLink.EventName != "Spring Ride 2026" || v.EventLink.EventShort != "SPRING RIDE" ||
		v.EventLink.LinkedBy != opUser.Name || v.EventLink.LinkedAt.IsZero() {
		t.Errorf("eventLink = %+v", v.EventLink)
	}
	stored, err := env.db.LoadTailgateNetLink(netID)
	if err != nil || stored == nil || stored.EventID != 3 {
		t.Fatalf("stored = %+v, %v", stored, err)
	}

	w = doJSON(t, env.srv, http.MethodGet, path, opTok, nil)
	if v := decodeNetTailgate(t, w.Body.Bytes()); v.EventLink == nil || v.EventLink.EventID != 3 ||
		len(v.UnmatchedRoles) != 1 || v.UnmatchedRoles[0].Number != "1012" {
		t.Errorf("GET after link = %s", w.Body)
	}

	w = doJSON(t, env.srv, http.MethodDelete, path, opTok, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"eventLink":null`) {
		t.Fatalf("DELETE %d: %s", w.Code, w.Body)
	}
	if stored, _ := env.db.LoadTailgateNetLink(netID); stored != nil {
		t.Errorf("still stored after DELETE: %+v", stored)
	}
	// Idempotent.
	if w := doJSON(t, env.srv, http.MethodDelete, path, opTok, nil); w.Code != http.StatusOK {
		t.Errorf("second DELETE %d", w.Code)
	}
}

func TestNetTailgateManyNetsOneEvent(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	startOnAir(t, env)
	a, b := makeNet(t, env, "North"), makeNet(t, env, "South")
	_, tok := userWithRole(t, env.sess, "Op", session.RoleOperator)
	for _, id := range []string{a, b} {
		if w := doJSON(t, env.srv, http.MethodPut, "/api/nets/"+id+"/tailgate", tok, map[string]any{"eventId": 3}); w.Code != http.StatusOK {
			t.Fatalf("PUT %s %d: %s", id, w.Code, w.Body)
		}
	}
	links, err := env.db.LoadTailgateNetLinks()
	if err != nil || len(links) != 2 {
		t.Fatalf("links = %+v, %v", links, err)
	}
	for _, l := range links {
		if l.EventID != 3 {
			t.Errorf("link = %+v", l)
		}
	}
	// Unlinking one leaves the other.
	doJSON(t, env.srv, http.MethodDelete, "/api/nets/"+a+"/tailgate", tok, nil)
	if l, _ := env.db.LoadTailgateNetLink(b); l == nil {
		t.Error("unlinking one net unlinked the other")
	}
}

func TestNetTailgatePutErrors(t *testing.T) {
	cases := []struct {
		name     string
		linked   bool
		snapshot string
		netID    string // "" = a real net
		body     any
		status   int
		code     string
	}{
		{"event not on air", true, tgOffAirSnapshot, "", map[string]any{"eventId": 3}, http.StatusConflict, "not_on_air"},
		{"other event", true, tgTestSnapshot, "", map[string]any{"eventId": 4}, http.StatusConflict, "not_on_air"},
		{"app not linked", false, "", "", map[string]any{"eventId": 3}, http.StatusConflict, "unlinked"},
		{"missing event id", true, tgTestSnapshot, "", map[string]any{}, http.StatusBadRequest, "bad_request"},
		{"bad json", true, tgTestSnapshot, "", "nope", http.StatusBadRequest, "bad_request"},
		{"unknown net", true, tgTestSnapshot, "no-such-net", map[string]any{"eventId": 3}, http.StatusNotFound, "not_found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var env *tgTestEnv
			if tc.snapshot != "" {
				env = newTestTailgateServer(t, tc.linked, helloFrame(tc.snapshot))
				startOnAir(t, env)
			} else {
				env = newTestTailgateServer(t, tc.linked)
				if err := env.svc.Start(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			id := tc.netID
			if id == "" {
				id = makeNet(t, env, "Ride")
			}
			_, tok := userWithRole(t, env.sess, "Op", session.RoleOperator)
			w := doJSON(t, env.srv, http.MethodPut, "/api/nets/"+id+"/tailgate", tok, tc.body)
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.status, w.Body)
			}
			var body map[string]string
			json.Unmarshal(w.Body.Bytes(), &body)
			if body["code"] != tc.code || body["error"] == "" {
				t.Errorf("body = %s", w.Body)
			}
			if tc.code == "not_on_air" && body["error"] != "That event isn't on air in Tailgate." {
				t.Errorf("copy = %q", body["error"])
			}
			if l, _ := env.db.LoadTailgateNetLink(id); l != nil {
				t.Errorf("stored despite error: %+v", l)
			}
		})
	}
}

func TestNetTailgateUnknownNet(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	startOnAir(t, env)
	_, tok := userWithRole(t, env.sess, "Op", session.RoleOperator)
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		if w := doJSON(t, env.srv, m, "/api/nets/nope/tailgate", tok, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s %d, want 404", m, w.Code)
		}
	}
}

func TestNetTailgateGetOffAirAndUnlinked(t *testing.T) {
	t.Run("off air", func(t *testing.T) {
		env := newTestTailgateServer(t, true, helloFrame(tgOffAirSnapshot))
		startOnAir(t, env)
		netID := makeNet(t, env, "Ride")
		if err := env.db.SaveTailgateNetLink(store.TailgateNetLink{NetID: netID, EventID: 3, EventName: "Spring Ride 2026", EventShort: "SPRING RIDE", LinkedBy: "x", LinkedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		_, tok := userWithRole(t, env.sess, "Obs", session.RoleObserver)
		v := decodeNetTailgate(t, doJSON(t, env.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate", tok, nil).Body.Bytes())
		if v.OnAir != nil || v.EventLink == nil || !v.Linked {
			t.Errorf("view = %+v", v)
		}
		if len(v.UnmatchedRoles) != 0 {
			t.Errorf("unmatched roles off air = %+v", v.UnmatchedRoles)
		}
	})
	t.Run("app unlinked", func(t *testing.T) {
		env := newTestTailgateServer(t, false)
		if err := env.svc.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		netID := makeNet(t, env, "Ride")
		_, tok := userWithRole(t, env.sess, "Obs", session.RoleObserver)
		w := doJSON(t, env.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate", tok, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
		v := decodeNetTailgate(t, w.Body.Bytes())
		if v.Linked || v.OnAir != nil || v.BoardURL != "" || v.LinkState != tailgate.LinkUnlinked {
			t.Errorf("view = %+v", v)
		}
		if nulls := nullLists(t, w.Body.Bytes()); len(nulls) > 0 {
			t.Errorf("nulls at %v", nulls)
		}
	})
}

func TestNetTailgateBroadcastsNetLink(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgTestSnapshot))
	c := &ws.Client{ID: "c1", UserID: "obs", Send: make(chan []byte, 64)}
	env.srv.hub.Register(c)
	defer env.srv.hub.Unregister(c)
	startOnAir(t, env)
	netID := makeNet(t, env, "Ride")
	_, tok := userWithRole(t, env.sess, "Op", session.RoleOperator)

	nextNetLink := func() tailgate.NetLinkMsg {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case raw := <-c.Send:
				var m wsMsg
				json.Unmarshal(raw, &m)
				if m.Type != tailgate.EventNetLink {
					continue
				}
				var d tailgate.NetLinkMsg
				if err := json.Unmarshal(m.Data, &d); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(string(m.Data), `"netId"`) || !strings.Contains(string(m.Data), `"eventLink"`) {
					t.Errorf("payload not camelCase: %s", m.Data)
				}
				return d
			case <-deadline:
				t.Fatal("no tailgate_net_link")
			}
		}
	}

	doJSON(t, env.srv, http.MethodPut, "/api/nets/"+netID+"/tailgate", tok, map[string]any{"eventId": 3})
	if d := nextNetLink(); d.NetID != netID || d.EventLink == nil || d.EventLink.EventID != 3 {
		t.Errorf("after PUT = %+v", d)
	}
	doJSON(t, env.srv, http.MethodDelete, "/api/nets/"+netID+"/tailgate", tok, nil)
	if d := nextNetLink(); d.NetID != netID || d.EventLink != nil {
		t.Errorf("after DELETE = %+v", d)
	}
}
