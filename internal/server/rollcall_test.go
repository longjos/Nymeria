package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
)

// TestRollCallEndpoints: start (409 while one is open unless forced),
// respond, close (409 when none is open), the camelCase net and check-in
// payloads, and Operator gating.
func TestRollCallEndpoints(t *testing.T) {
	srv, netMgr, _, sessMgr := newTestRideServer(t)
	n, err := netMgr.CreateNet(store.Net{Name: "Net"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	netMgr.OpenNet(n.ID)
	a, _ := netMgr.CheckIn(n.ID, "KD7BBC", "", "")
	netMgr.CheckIn(n.ID, "W1AW", "", "")
	_, op := userWithRole(t, sessMgr, "OP", session.RoleOperator)
	_, obs := userWithRole(t, sessMgr, "OBS", session.RoleObserver)
	base := "/api/nets/" + n.ID + "/rollcall"

	steps := []struct {
		name   string
		path   string
		token  string
		body   any
		status int
		open   *bool // net payload's roll call state, when the response is a net
	}{
		{"observer cannot start", base, obs, nil, http.StatusForbidden, nil},
		{"close with none open", base + "/close", op, nil, http.StatusConflict, nil},
		{"start", base, op, nil, http.StatusOK, ptr(true)},
		{"second start needs confirmation", base, op, nil, http.StatusConflict, nil},
		{"second start, forced", base, op, map[string]bool{"force": true}, http.StatusOK, ptr(true)},
		{"respond", base + "/" + a.ID, op, nil, http.StatusOK, nil},
		{"respond, unknown check-in", base + "/nope", op, nil, http.StatusNotFound, nil},
		{"observer cannot close", base + "/close", obs, nil, http.StatusForbidden, nil},
		{"close", base + "/close", op, nil, http.StatusOK, ptr(false)},
		{"unknown net", "/api/nets/nope/rollcall", op, nil, http.StatusNotFound, nil},
	}
	for _, s := range steps {
		w := doJSON(t, srv, "POST", s.path, s.token, s.body)
		if w.Code != s.status {
			t.Fatalf("%s: %d, want %d (%s)", s.name, w.Code, s.status, w.Body.String())
		}
		if w.Code == http.StatusConflict && s.path == base {
			var body map[string]any
			json.Unmarshal(w.Body.Bytes(), &body)
			if body["code"] != "rollcall_open" {
				t.Errorf("%s: code = %v, want rollcall_open", s.name, body["code"])
			}
		}
		if s.open != nil {
			var raw map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
				t.Fatalf("%s: decode: %v", s.name, err)
			}
			if _, ok := raw["rollCallStartedAt"]; !ok {
				t.Errorf("%s: net payload lacks rollCallStartedAt: %s", s.name, w.Body.String())
			}
			_, closed := raw["rollCallClosedAt"]
			if closed == *s.open {
				t.Errorf("%s: rollCallClosedAt present = %v, want open %v", s.name, closed, *s.open)
			}
		}
	}

	// The net payload carries the roll-call state in camelCase.
	w := doJSON(t, srv, "GET", "/api/nets/"+n.ID, op, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get net = %d", w.Code)
	}
	var payload struct {
		Net      map[string]any   `json:"net"`
		CheckIns []map[string]any `json:"checkIns"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode net: %v", err)
	}
	if payload.Net["rollCallStartedAt"] == nil || payload.Net["rollCallClosedAt"] == nil {
		t.Errorf("net lacks roll call times: %v", payload.Net)
	}
	for _, ci := range payload.CheckIns {
		if _, ok := ci["rollCallPending"]; !ok {
			t.Errorf("check-in lacks rollCallPending: %v", ci)
		}
		switch ci["callsign"] {
		case "KD7BBC":
			if ci["missedRollCalls"] != float64(0) || ci["rollCallAnsweredAt"] == nil {
				t.Errorf("KD7BBC: %v", ci)
			}
		case "W1AW":
			// Missed the forced-over roll call and the closed one: Missing.
			if ci["missedRollCalls"] != float64(2) || ci["status"] != "missing" || ci["rollCallPending"] != false {
				t.Errorf("W1AW: %v", ci)
			}
		}
	}
}

func ptr[T any](v T) *T { return &v }
