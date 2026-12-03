package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/match"
)

// tgMatchSnapshot is SPRING RIDE on air with five roles.
const tgMatchSnapshot = `{"as_of":1764770712,
 "link":{"label":"NYMERIA-NCS","scopes":["read","dial"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false},
 "node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1764740000},
 "event":{"id":3,"name":"Spring Ride 2026","short":"SPRING RIDE","active":true,"day":1,"days":2},
 "roles":[
  {"id":1,"number":"1000","name":"NET CTRL","kind":"net_control","lane":"","priority":1,
   "holder":{"kind":"extension","extension":"2101","operator":"Maria Lopez","callsign":"KD4VVC","licensed":true,"since":1764760000},"next":""},
  {"id":12,"number":"1012","name":"SAG 2","kind":"sag","lane":"SAG","priority":0,
   "holder":{"kind":"extension","extension":"2109","operator":"Rosa Diaz","callsign":"KF4XYZ","licensed":true,"since":1764760000},"next":"NET CTRL 1000"},
  {"id":13,"number":"1013","name":"SAG 3","kind":"sag","lane":"SAG","priority":0,"holder":null,"next":"NET CTRL 1000"},
  {"id":23,"number":"1023","name":"REST 3","kind":"rest_stop","lane":"","priority":0,"holder":null,"next":"NET CTRL 1000"},
  {"id":30,"number":"1030","name":"MEDICAL","kind":"medical","lane":"","priority":1,"holder":null,"next":"NET CTRL 1000"},
  {"id":50,"number":"1050","name":"COUNTY","kind":"outside_line","lane":"","priority":0,"holder":null,"next":""}],
 "presence":[],
 "calls":[],
 "phones":[{"number":"2101","name":"Maria's desk","operator_callsign":"KD4VVC","enabled":true}]}`

// matchEnv is a linked net with check-ins and a checkpoint.
type matchEnv struct {
	*tgTestEnv
	netID  string
	opTok  string
	ncs    string // KD4VVC, command, no tactical call
	sag2   string // W4ABC-9 "Sag-2"
	medic  string // KO4MED, medical
	eakin  string // checkpoint #3 "Eakin"
	tokens map[session.Role]string
}

func checkInWith(t *testing.T, env *tgTestEnv, netID, call, tactical, category string) string {
	t.Helper()
	ci, err := env.nets.CheckIn(netID, call, "", category)
	if err != nil {
		t.Fatal(err)
	}
	if tactical != "" {
		ci.TacticalCall = tactical
		if ci, err = env.nets.UpdateCheckIn(*ci); err != nil {
			t.Fatal(err)
		}
	}
	return ci.ID
}

func seedCheckpoint(t *testing.T, env *tgTestEnv, netID, label string, seq int) string {
	t.Helper()
	ann, err := env.ann.Create(store.Annotation{
		Type: "point", Label: label, Geometry: `{"type":"Point","coordinates":[-84.1,35.9]}`,
		Category: "aid", Status: "active", NetID: netID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.cps.SetMeta(store.CheckpointMeta{AnnotationID: ann.ID, NetID: netID, SequenceNumber: seq}); err != nil {
		t.Fatal(err)
	}
	return ann.ID
}

func newMatchEnv(t *testing.T, ws ...*ws.Client) *matchEnv {
	t.Helper()
	env := newTestTailgateServer(t, true, helloFrame(tgMatchSnapshot))
	for _, c := range ws {
		env.srv.hub.Register(c)
		t.Cleanup(func() { env.srv.hub.Unregister(c) })
	}
	startOnAir(t, env)
	m := &matchEnv{tgTestEnv: env, netID: makeNet(t, env, "Ride")}
	m.tokens = roleTokens(t, env.sess)
	_, m.opTok = userWithRole(t, env.sess, "Priya", session.RoleOperator)
	if w := doJSON(t, env.srv, http.MethodPut, "/api/nets/"+m.netID+"/tailgate", m.opTok, map[string]any{"eventId": 3}); w.Code != http.StatusOK {
		t.Fatalf("link net: %d %s", w.Code, w.Body)
	}
	m.ncs = checkInWith(t, env, m.netID, "KD4VVC", "", "command")
	m.sag2 = checkInWith(t, env, m.netID, "W4ABC-9", "Sag-2", "sag")
	m.medic = checkInWith(t, env, m.netID, "KO4MED", "", "medical")
	m.eakin = seedCheckpoint(t, env, m.netID, "Eakin", 3)
	return m
}

func (m *matchEnv) suggestions(t *testing.T) []match.Suggestion {
	t.Helper()
	w := doJSON(t, m.srv, http.MethodGet, "/api/nets/"+m.netID+"/tailgate/suggestions", m.opTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("suggestions: %d %s", w.Code, w.Body)
	}
	var out []match.Suggestion
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v (%s)", err, w.Body)
	}
	return out
}

type assocResp struct {
	NetID        string                      `json:"netId"`
	Associations []store.TailgateAssociation `json:"associations"`
}

func (m *matchEnv) put(t *testing.T, body map[string]any) (int, assocResp, map[string]string) {
	t.Helper()
	w := doJSON(t, m.srv, http.MethodPut, "/api/nets/"+m.netID+"/tailgate/associations", m.opTok, body)
	var ok assocResp
	var bad map[string]string
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &ok); err != nil {
			t.Fatalf("decode: %v (%s)", err, w.Body)
		}
	} else {
		json.Unmarshal(w.Body.Bytes(), &bad)
	}
	return w.Code, ok, bad
}

func add(roleID int64, kind, ref, reason string) map[string]any {
	return map[string]any{"roleId": roleID, "targetKind": kind, "targetRef": ref, "reason": reason}
}

func TestTailgateMatchRoleMatrix(t *testing.T) {
	m := newMatchEnv(t)
	cases := []struct {
		role     session.Role
		get, put int
	}{
		{session.RoleObserver, http.StatusForbidden, http.StatusForbidden},
		{session.RolePlotter, http.StatusForbidden, http.StatusForbidden},
		{session.RoleOperator, http.StatusOK, http.StatusOK},
		{session.RoleAdmin, http.StatusOK, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(string(tc.role), func(t *testing.T) {
			tok := m.tokens[tc.role]
			if w := doJSON(t, m.srv, http.MethodGet, "/api/nets/"+m.netID+"/tailgate/suggestions", tok, nil); w.Code != tc.get {
				t.Errorf("GET suggestions %d, want %d: %s", w.Code, tc.get, w.Body)
			}
			if w := doJSON(t, m.srv, http.MethodPut, "/api/nets/"+m.netID+"/tailgate/associations", tok, map[string]any{"add": []any{}, "remove": []any{}}); w.Code != tc.put {
				t.Errorf("PUT associations %d, want %d: %s", w.Code, tc.put, w.Body)
			}
		})
	}
}

func TestTailgateSuggestionsEndpoint(t *testing.T) {
	m := newMatchEnv(t)
	w := doJSON(t, m.srv, http.MethodGet, "/api/nets/"+m.netID+"/tailgate/suggestions", m.opTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for _, k := range []string{`"roleId"`, `"roleNumber"`, `"targetKind"`, `"targetRef"`, `"targetLabel"`, `"reason"`, `"strength"`, `"flag"`} {
		if !strings.Contains(w.Body.String(), k) {
			t.Errorf("body lacks %s: %s", k, w.Body)
		}
	}
	got := map[string]string{}
	for _, s := range m.suggestions(t) {
		got[s.RoleNumber] = s.TargetKind + ":" + s.TargetRef + "/" + s.Reason
	}
	want := map[string]string{
		"1000": "checkin:" + m.ncs + "/callsign", // holder KD4VVC = check-in KD4VVC
		"1012": "tactical:SAG 2/tactical",        // "Sag-2"
		"1023": "checkpoint:" + m.eakin + "/stop",
		"1030": "checkin:" + m.medic + "/kind",
	}
	if len(got) != len(want) {
		t.Errorf("got %v\nwant %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("role %s: got %q, want %q", k, got[k], v)
		}
	}

	// Nothing auto-confirms.
	assocs, err := m.db.LoadTailgateAssociations(m.netID)
	if err != nil || len(assocs) != 0 {
		t.Errorf("associations after suggesting: %v %v", assocs, err)
	}

	// An empty answer is [], never null.
	empty := newTestTailgateServer(t, true, helloFrame(tgMatchSnapshot))
	startOnAir(t, empty)
	netID := makeNet(t, empty, "Quiet")
	_, tok := userWithRole(t, empty.sess, "Op", session.RoleOperator)
	doJSON(t, empty.srv, http.MethodPut, "/api/nets/"+netID+"/tailgate", tok, map[string]any{"eventId": 3})
	if w := doJSON(t, empty.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate/suggestions", tok, nil); strings.TrimSpace(w.Body.String()) != "[]" {
		t.Errorf("empty suggestions = %d %s", w.Code, w.Body)
	}
}

func TestTailgateSuggestionsNeedLinkedNet(t *testing.T) {
	env := newTestTailgateServer(t, true, helloFrame(tgMatchSnapshot))
	startOnAir(t, env)
	netID := makeNet(t, env, "Ride")
	_, tok := userWithRole(t, env.sess, "Op", session.RoleOperator)
	w := doJSON(t, env.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate/suggestions", tok, nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"not_on_air"`) {
		t.Errorf("unlinked net: %d %s", w.Code, w.Body)
	}
	if w := doJSON(t, env.srv, http.MethodGet, "/api/nets/nope/tailgate/suggestions", tok, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown net: %d", w.Code)
	}

	unlinked := newTestTailgateServer(t, false)
	netID = makeNet(t, unlinked, "Ride")
	_, tok = userWithRole(t, unlinked.sess, "Op", session.RoleOperator)
	w = doJSON(t, unlinked.srv, http.MethodGet, "/api/nets/"+netID+"/tailgate/suggestions", tok, nil)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"code":"unlinked"`) {
		t.Errorf("no app link: %d %s", w.Code, w.Body)
	}
}

func TestTailgateAssociationsApply(t *testing.T) {
	m := newMatchEnv(t)
	code, res, bad := m.put(t, map[string]any{"add": []any{
		// Client-sent role names are ignored: the mirror is the source.
		map[string]any{"roleId": 12, "roleNumber": "9999", "roleName": "WRONG", "targetKind": "tactical", "targetRef": "sag-2", "reason": "tactical"},
		add(23, "checkpoint", m.eakin, "stop"),
		add(30, "checkin", m.medic, ""),
	}})
	if code != http.StatusOK {
		t.Fatalf("PUT %d %v", code, bad)
	}
	if res.NetID != m.netID || len(res.Associations) != 3 {
		t.Fatalf("response = %+v", res)
	}
	byRole := map[int64]store.TailgateAssociation{}
	for _, a := range res.Associations {
		byRole[a.RoleID] = a
	}
	if a := byRole[12]; a.RoleNumber != "1012" || a.RoleName != "SAG 2" || a.TargetKind != "tactical" || a.TargetRef != "SAG 2" || a.Reason != "tactical" || a.CreatedBy != "Priya" || a.ID == "" {
		t.Errorf("SAG 2 = %+v", a)
	}
	if a := byRole[30]; a.Reason != "manual" || a.TargetRef != m.medic {
		t.Errorf("MEDICAL = %+v", a)
	}

	// GET /api/nets/{id}/tailgate lists them; the rest stay unmatched.
	w := doJSON(t, m.srv, http.MethodGet, "/api/nets/"+m.netID+"/tailgate", m.tokens[session.RoleObserver], nil)
	v := decodeNetTailgate(t, w.Body.Bytes())
	if len(v.Associations) != 3 || len(v.UnmatchedRoles) != 2 {
		t.Errorf("net view: %d associations, %d unmatched", len(v.Associations), len(v.UnmatchedRoles))
	}

	// Suggestions skip what is matched.
	for _, s := range m.suggestions(t) {
		if s.RoleID == 12 || s.RoleID == 23 || s.RoleID == 30 {
			t.Errorf("suggested a matched role: %+v", s)
		}
	}

	// Remove one and re-target another in the same call.
	code, res, bad = m.put(t, map[string]any{
		"remove": []string{byRole[30].ID, byRole[12].ID},
		"add":    []any{add(12, "checkin", m.ncs, "manual")},
	})
	if code != http.StatusOK || len(res.Associations) != 2 {
		t.Fatalf("PUT %d %v %+v", code, bad, res)
	}
	// Removing an id twice (an Undo race) is harmless.
	if code, _, bad = m.put(t, map[string]any{"remove": []string{byRole[30].ID}}); code != http.StatusOK {
		t.Errorf("repeat remove %d %v", code, bad)
	}
}

func TestTailgateAssociationsConflicts(t *testing.T) {
	m := newMatchEnv(t)
	if code, _, bad := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "tactical"), add(23, "checkpoint", m.eakin, "stop")}}); code != http.StatusOK {
		t.Fatalf("seed: %d %v", code, bad)
	}
	cases := []struct {
		name   string
		body   map[string]any
		status int
		code   string
		msg    string
	}{
		{"role already matched", map[string]any{"add": []any{add(12, "checkin", m.ncs, "")}}, http.StatusConflict, "role_matched", "SAG 2 is already matched in this net."},
		{"target already matched to another role", map[string]any{"add": []any{add(13, "tactical", "sag 2", "")}}, http.StatusConflict, "target_matched", "W4ABC-9 is already matched to SAG 2."},
		{"one role twice in one call", map[string]any{"add": []any{add(13, "checkin", m.ncs, ""), add(13, "checkin", m.medic, "")}}, http.StatusConflict, "role_matched", ""},
		{"one check-in for two roles in one call", map[string]any{"add": []any{add(13, "checkin", m.ncs, ""), add(1, "checkin", m.ncs, "")}}, http.StatusConflict, "target_matched", "KD4VVC is already matched to SAG 3."},
		{"unknown role", map[string]any{"add": []any{add(777, "checkin", m.ncs, "")}}, http.StatusUnprocessableEntity, "unknown_role", ""},
		{"tactical call nobody has", map[string]any{"add": []any{add(13, "tactical", "SAG 9", "")}}, http.StatusUnprocessableEntity, "unknown_target", ""},
		{"unknown check-in", map[string]any{"add": []any{add(13, "checkin", "nope", "")}}, http.StatusUnprocessableEntity, "unknown_target", ""},
		{"unknown checkpoint", map[string]any{"add": []any{add(13, "checkpoint", "nope", "")}}, http.StatusUnprocessableEntity, "unknown_target", ""},
		{"outside line", map[string]any{"add": []any{add(50, "checkin", m.medic, "")}}, http.StatusUnprocessableEntity, "not_matchable", ""},
		{"bad kind", map[string]any{"add": []any{add(13, "person", "x", "")}}, http.StatusBadRequest, "bad_request", ""},
		{"bad reason", map[string]any{"add": []any{add(13, "checkin", m.ncs, "vibes")}}, http.StatusBadRequest, "bad_request", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, bad := m.put(t, tc.body)
			if code != tc.status || bad["code"] != tc.code {
				t.Errorf("got %d %v, want %d %s", code, bad, tc.status, tc.code)
			}
			if tc.msg != "" && bad["error"] != tc.msg {
				t.Errorf("error %q, want %q", bad["error"], tc.msg)
			}
		})
	}
	// Nothing was applied by the refused calls.
	if got, _ := m.db.LoadTailgateAssociations(m.netID); len(got) != 2 {
		t.Errorf("associations = %+v", got)
	}

	// A checkpoint may take several roles.
	if code, res, bad := m.put(t, map[string]any{"add": []any{add(13, "checkpoint", m.eakin, "")}}); code != http.StatusOK || len(res.Associations) != 3 {
		t.Errorf("second role on a checkpoint: %d %v", code, bad)
	}
}

func TestTailgateAssociationsNeedOnAirForAdds(t *testing.T) {
	m := newMatchEnv(t)
	code, res, _ := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "")}})
	if code != http.StatusOK {
		t.Fatal(code)
	}
	if w := doJSON(t, m.srv, http.MethodDelete, "/api/nets/"+m.netID+"/tailgate", m.opTok, nil); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if code, _, bad := m.put(t, map[string]any{"add": []any{add(13, "checkin", m.ncs, "")}}); code != http.StatusConflict || bad["code"] != "not_on_air" {
		t.Errorf("add to an unlinked net: %d %v", code, bad)
	}
	// Removing still works (cleaning up after the event).
	if code, res2, bad := m.put(t, map[string]any{"remove": []string{res.Associations[0].ID}}); code != http.StatusOK || len(res2.Associations) != 0 {
		t.Errorf("remove from an unlinked net: %d %v", code, bad)
	}
	if w := doJSON(t, m.srv, http.MethodPut, "/api/nets/nope/tailgate/associations", m.opTok, map[string]any{}); w.Code != http.StatusNotFound {
		t.Errorf("unknown net: %d", w.Code)
	}
}

// TestTailgateMatchSurvivesHandOff is J6 end to end: the SAG 2 driver
// checks out and the next one checks in under the same tactical call.
func TestTailgateMatchSurvivesHandOff(t *testing.T) {
	m := newMatchEnv(t)
	code, res, _ := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "tactical")}})
	if code != http.StatusOK {
		t.Fatal(code)
	}
	assocID := res.Associations[0].ID

	if err := m.nets.CheckOut(m.netID, m.sag2); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond) // a later check-in time
	next := checkInWith(t, m.tgTestEnv, m.netID, "KF4NEW", "SAG 2", "sag")

	got, err := m.db.LoadTailgateAssociations(m.netID)
	if err != nil || len(got) != 1 || got[0].ID != assocID {
		t.Fatalf("after hand-off: %+v %v", got, err)
	}
	ci, ok := match.Resolve(match.Assoc{TargetKind: got[0].TargetKind, TargetRef: got[0].TargetRef}, matchCheckIns(m.nets.GetCheckIns(m.netID)))
	if !ok || ci.ID != next {
		t.Errorf("SAG 2 resolves to %+v, want the new check-in %s", ci, next)
	}
	// The seat stays taken: the new driver isn't offered to another role,
	// and another role can't take the seat.
	for _, s := range m.suggestions(t) {
		if s.TargetRef == "SAG 2" || s.TargetRef == next {
			t.Errorf("seat suggested again: %+v", s)
		}
	}
	if code, _, bad := m.put(t, map[string]any{"add": []any{add(13, "tactical", "SAG 2", "")}}); code != http.StatusConflict || bad["error"] != "KF4NEW is already matched to SAG 2." {
		t.Errorf("second role on the seat: %d %v", code, bad)
	}
}

func TestTailgateAssociationsBroadcast(t *testing.T) {
	c := &ws.Client{ID: "c1", UserID: "obs", Send: make(chan []byte, 256)}
	m := newMatchEnv(t, c)
	code, _, _ := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "")}})
	if code != http.StatusOK {
		t.Fatal(code)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case raw := <-c.Send:
			var msg wsMsg
			json.Unmarshal(raw, &msg)
			if msg.Type != tailgate.EventAssociations {
				continue
			}
			var d assocResp
			if err := json.Unmarshal(msg.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.NetID != m.netID || len(d.Associations) != 1 || d.Associations[0].RoleID != 12 {
				t.Errorf("payload %s", msg.Data)
			}
			if !strings.Contains(string(msg.Data), `"netId"`) || !strings.Contains(string(msg.Data), `"targetKind"`) {
				t.Errorf("not camelCase: %s", msg.Data)
			}
			return
		case <-deadline:
			t.Fatal("no tailgate_associations")
		}
	}
}

func TestMatchTargetKindsMatchStore(t *testing.T) {
	if match.KindTactical != store.TailgateTargetTactical || match.KindCheckpoint != store.TailgateTargetCheckpoint || match.KindCheckIn != store.TailgateTargetCheckIn {
		t.Error("match target kinds differ from the store's")
	}
}

// Two operators confirming different roles onto one seat at once: exactly
// one wins, the rest get 409 target_matched (#128).
func TestTailgateAssociationsConcurrentSeat(t *testing.T) {
	m := newMatchEnv(t)
	roles := []int64{1, 12, 13, 23, 30}
	codes := make([]int, len(roles))
	errCodes := make([]string, len(roles))
	var wg sync.WaitGroup
	for i, id := range roles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := doJSON(t, m.srv, http.MethodPut, "/api/nets/"+m.netID+"/tailgate/associations", m.opTok,
				map[string]any{"add": []any{add(id, "checkin", m.medic, "manual")}})
			codes[i] = w.Code
			var bad map[string]string
			json.Unmarshal(w.Body.Bytes(), &bad)
			errCodes[i] = bad["code"]
		}()
	}
	wg.Wait()
	ok := 0
	for i, c := range codes {
		switch {
		case c == http.StatusOK:
			ok++
		case c == http.StatusConflict && errCodes[i] == "target_matched":
		default:
			t.Errorf("role %d: %d %s", roles[i], c, errCodes[i])
		}
	}
	got, _ := m.db.LoadTailgateAssociations(m.netID)
	if ok != 1 || len(got) != 1 {
		t.Errorf("%d PUTs won, %d stored; want exactly one", ok, len(got))
	}
}

// Undo re-adds the exact association an Unlink removed, even when the seat
// is vacant now (its holder checked out) — but only with undo set.
func TestTailgateAssociationsUndoVacantSeat(t *testing.T) {
	m := newMatchEnv(t)
	code, res, bad := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "tactical"), add(30, "checkin", m.medic, "manual")}})
	if code != http.StatusOK {
		t.Fatalf("seed: %d %v", code, bad)
	}
	if err := m.nets.CheckOut(m.netID, m.sag2); err != nil {
		t.Fatal(err)
	}
	if err := m.nets.CheckOut(m.netID, m.medic); err != nil {
		t.Fatal(err)
	}
	ids := []string{res.Associations[0].ID, res.Associations[1].ID}
	if code, _, bad := m.put(t, map[string]any{"remove": ids}); code != http.StatusOK {
		t.Fatalf("unlink: %d %v", code, bad)
	}
	// A fresh add to a vacant seat is refused…
	if code, _, bad := m.put(t, map[string]any{"add": []any{add(12, "tactical", "SAG 2", "")}}); code != http.StatusUnprocessableEntity {
		t.Errorf("fresh add to vacant seat: %d %v", code, bad)
	}
	undo := func(roleID int64, kind, ref, reason string) map[string]any {
		a := add(roleID, kind, ref, reason)
		a["undo"] = true
		return a
	}
	cases := []struct {
		name   string
		in     map[string]any
		status int
	}{
		{"vacant tactical seat", undo(12, "tactical", "SAG 2", "tactical"), http.StatusOK},
		{"checked-out check-in", undo(30, "checkin", m.medic, "manual"), http.StatusOK},
		{"check-in never in this net", undo(13, "checkin", "nope", "manual"), http.StatusUnprocessableEntity},
		{"checkpoint gone", undo(23, "checkpoint", "nope", "stop"), http.StatusUnprocessableEntity},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if code, _, bad := m.put(t, map[string]any{"add": []any{tc.in}}); code != tc.status {
				t.Errorf("got %d %v, want %d", code, bad, tc.status)
			}
		})
	}
	got, _ := m.db.LoadTailgateAssociations(m.netID)
	if len(got) != 2 || got[0].Reason != "tactical" || got[0].TargetRef != "SAG 2" {
		t.Errorf("restored = %+v", got)
	}
}
