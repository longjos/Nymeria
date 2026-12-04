package server

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/activity"
	"github.com/narvel/nymeria/internal/ics309"
	"github.com/narvel/nymeria/internal/netcontrol"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

// Net-log cross-logging (#133): calls placed through Tailgate and role
// hand-offs on matched seats.

func netEventsOfType(t *testing.T, db *store.SQLiteStore, netID, typ string) []store.NetEvent {
	t.Helper()
	evs, err := db.LoadNetEvents(netID)
	if err != nil {
		t.Fatal(err)
	}
	var out []store.NetEvent
	for _, e := range evs {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

func tailgateCallActivity(t *testing.T, db *store.SQLiteStore) []activity.Entry {
	t.Helper()
	entries, _, err := activity.NewStoreLogger(db).Query(activity.Filter{Action: string(activity.ActionTailgateCall)})
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func callEndedFixture(netID string) tailgate.CallEnded {
	start := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	return tailgate.CallEnded{
		CallID: "b-9", Ref: "n-7f3a", UserID: "u-maria", By: "Maria Lopez", ByCallsign: "KD4VVC",
		NetID: netID, RoleNumber: "1027", RoleName: "REST 7", From: "2101",
		StartedAt: start, EndedAt: start.Add(125 * time.Second), Duration: 125 * time.Second,
	}
}

func TestTailgateCallEndLogsOnce(t *testing.T) {
	env := newTestTailgateServer(t, true)
	netID := makeNet(t, env, "Ride")
	ev := tailgate.Event{Type: tailgate.EventCallEnded, Data: callEndedFixture(netID)}

	env.srv.handleTailgateInternal(ev)
	env.srv.handleTailgateInternal(ev) // a duplicate end (replayed event)

	tl := netEventsOfType(t, env.db, netID, netcontrol.EventTailgateCall)
	if len(tl) != 1 {
		t.Fatalf("timeline entries = %+v, want one", tl)
	}
	if tl[0].Summary != "Maria called REST 7 1027 via Tailgate, 2 min" || tl[0].Callsign != "KD4VVC" {
		t.Errorf("timeline entry = %+v", tl[0])
	}
	var det map[string]any
	if err := json.Unmarshal([]byte(tl[0].Details), &det); err != nil {
		t.Fatal(err)
	}
	if det["callId"] != "b-9" || det["ref"] != "n-7f3a" || det["roleNumber"] != "1027" {
		t.Errorf("timeline details = %s", tl[0].Details)
	}

	acts := tailgateCallActivity(t, env.db)
	if len(acts) != 1 {
		t.Fatalf("activity entries = %+v, want one", acts)
	}
	var d ics309.TailgateCallDetails
	if err := json.Unmarshal([]byte(acts[0].Details), &d); err != nil {
		t.Fatal(err)
	}
	want := ics309.TailgateCallDetails{CallID: "b-9", By: "Maria Lopez", ByCallsign: "KD4VVC", RoleName: "REST 7", RoleNumber: "1027", DurationSec: 125}
	if d != want || acts[0].UserID != "u-maria" || acts[0].UserName != "Maria Lopez" || !acts[0].Timestamp.Equal(callEndedFixture(netID).StartedAt) {
		t.Errorf("activity = %+v details %+v", acts[0], d)
	}

	// Already claimed in the store (e.g. after a restart): nothing more.
	if first, err := env.db.ClaimTailgateCallLog("b-10", "ended", netID, time.Now()); err != nil || !first {
		t.Fatal(first, err)
	}
	other := callEndedFixture(netID)
	other.CallID = "b-10"
	env.srv.handleTailgateInternal(tailgate.Event{Type: tailgate.EventCallEnded, Data: other})
	if n := len(netEventsOfType(t, env.db, netID, netcontrol.EventTailgateCall)); n != 1 {
		t.Errorf("a claimed call was logged again: %d entries", n)
	}
}

func TestTailgateCallEndUnknownNetStillLogs309(t *testing.T) {
	// The net was deleted while the call ran: the ICS-309 row is still
	// written (the call happened).
	env := newTestTailgateServer(t, true)
	env.srv.handleTailgateInternal(tailgate.Event{Type: tailgate.EventCallEnded, Data: callEndedFixture("net-gone")})
	if n := len(tailgateCallActivity(t, env.db)); n != 1 {
		t.Errorf("activity entries = %d, want 1", n)
	}
}

func holderChangedFixture(eventID int64, roleID int64) tailgate.HolderChanged {
	return tailgate.HolderChanged{EventID: eventID, At: time.Now(), Changes: []tailgate.HolderChange{{
		RoleID: roleID, RoleNumber: "1013", RoleName: "SAG 3", Prev: "Pat Rios", Next: "Omar Haddad",
		NextCallsign: "KF4ABC", Summary: "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)",
	}}}
}

func linkNetToEvent(t *testing.T, env *tgTestEnv, netID string, eventID int64) {
	t.Helper()
	if err := env.db.SaveTailgateNetLink(store.TailgateNetLink{NetID: netID, EventID: eventID, EventName: "Spring Ride 2026", LinkedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func matchRole(t *testing.T, env *tgTestEnv, netID string, roleID int64, number, name string) {
	t.Helper()
	if _, err := env.db.ApplyTailgateAssociations(netID, []store.TailgateAssociation{{
		ID: "a-" + netID + "-" + number, NetID: netID, RoleID: roleID, RoleNumber: number, RoleName: name,
		TargetKind: store.TailgateTargetTactical, TargetRef: name, CreatedAt: time.Now(),
	}}, nil); err != nil {
		t.Fatal(err)
	}
}

func TestTailgateHolderChangeOnMatchedSeat(t *testing.T) {
	env := newTestTailgateServer(t, true)
	matched := makeNet(t, env, "Ride A")    // linked to event 3, SAG 3 matched
	matched2 := makeNet(t, env, "Ride B")   // also linked to event 3 (many nets, one event), SAG 3 matched
	unmatched := makeNet(t, env, "Ride C")  // linked to event 3, SAG 3 not matched
	otherEvent := makeNet(t, env, "Ride D") // SAG 3 matched, but linked to event 4
	closed := makeNet(t, env, "Ride E")     // matched and linked, but closed
	for _, n := range []string{matched, matched2, unmatched, closed} {
		linkNetToEvent(t, env, n, 3)
	}
	linkNetToEvent(t, env, otherEvent, 4)
	for _, n := range []string{matched, matched2, otherEvent, closed} {
		matchRole(t, env, n, 13, "1013", "SAG 3")
	}
	if _, _, err := env.nets.CloseNet(closed); err != nil {
		t.Fatal(err)
	}

	env.srv.handleTailgateInternal(tailgate.Event{Type: tailgate.EventHolderChanged, Data: holderChangedFixture(3, 13)})

	for _, n := range []string{matched, matched2} {
		tl := netEventsOfType(t, env.db, n, netcontrol.EventTailgateRole)
		if len(tl) != 1 || tl[0].Summary != "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)" {
			t.Errorf("net %s timeline = %+v", n, tl)
		}
	}
	for _, n := range []string{unmatched, otherEvent, closed} {
		if tl := netEventsOfType(t, env.db, n, netcontrol.EventTailgateRole); len(tl) != 0 {
			t.Errorf("net %s got %+v", n, tl)
		}
	}
	// An unmatched role writes nothing anywhere.
	env.srv.handleTailgateInternal(tailgate.Event{Type: tailgate.EventHolderChanged, Data: holderChangedFixture(3, 77)})
	if tl := netEventsOfType(t, env.db, matched, netcontrol.EventTailgateRole); len(tl) != 1 {
		t.Errorf("unmatched role logged: %+v", tl)
	}
	// Hand-offs are not ICS-309 traffic.
	if n := len(tailgateCallActivity(t, env.db)); n != 0 {
		t.Errorf("holder change wrote %d call rows", n)
	}
}

// End to end against the fake Tailgate: a call placed from Nymeria, bridged,
// then gone from Tailgate's calls, lands once in the net timeline and in
// the ICS-309 report and CSV export, carrying Tailgate's call id.
func TestTailgateCallLoggedEndToEnd(t *testing.T) {
	ce := newCallEnv(t, nil)
	code, resp, e := ce.call(t, ce.opTok, ce.sag2, "2101")
	if code != http.StatusAccepted {
		t.Fatalf("status %d: %+v", code, e)
	}
	call := tailgate.SnapCall{ID: "b-9", StartedAt: time.Now().Unix(), Parties: []tailgate.SnapParty{
		{Number: "2101", State: "up"}, {Number: "2109", Role: "SAG 2", RoleNumber: "1012", State: "ringing"},
	}}
	ce.fake.SetCalls([]tailgate.SnapCall{call})
	waitUntil(t, "call listed", func() bool { return len(ce.svc.State().Calls) == 1 })
	ce.fake.PushCallFrom(tailgate.CallFrom{Ref: resp.Ref, State: tailgate.CallBridged, CallID: "b-9"})
	time.Sleep(50 * time.Millisecond)
	// SAG 2 answers (bridged alone only means it is being rung).
	call.Parties[1].State = "up"
	ce.fake.SetCalls([]tailgate.SnapCall{call})
	time.Sleep(50 * time.Millisecond)
	ce.fake.SetCalls(nil)
	ce.fake.SetCalls(nil) // a duplicate frame

	waitUntil(t, "timeline entry", func() bool {
		return len(netEventsOfType(t, ce.db, ce.netID, netcontrol.EventTailgateCall)) > 0
	})
	time.Sleep(50 * time.Millisecond)
	tl := netEventsOfType(t, ce.db, ce.netID, netcontrol.EventTailgateCall)
	if len(tl) != 1 || !strings.HasPrefix(tl[0].Summary, "Maria called SAG 2 1012 via Tailgate, ") || !strings.Contains(tl[0].Details, `"callId":"b-9"`) {
		t.Fatalf("timeline = %+v", tl)
	}

	_, obsTok := userWithRole(t, ce.sess, "Watcher", session.RoleObserver)
	w := doJSON(t, ce.srv, http.MethodGet, "/api/ics309?netId="+ce.netID, obsTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ics309: %d %s", w.Code, w.Body)
	}
	var rep ics309.Report
	if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
		t.Fatal(err)
	}
	var found *ics309.Row
	for i := range rep.Rows {
		if rep.Rows[i].Method == "Tailgate phone" {
			found = &rep.Rows[i]
		}
	}
	if found == nil || found.From != "Maria Lopez" || found.To != "SAG 2 1012" || !strings.HasSuffix(found.Subject, "(Tailgate call b-9)") {
		t.Fatalf("ics309 rows = %+v", rep.Rows)
	}

	w = doJSON(t, ce.srv, http.MethodGet, "/api/ics309/export?netId="+ce.netID, obsTok, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("ics309 export: %d %s", w.Code, w.Body)
	}
	recs, err := csv.NewReader(strings.NewReader(w.Body.String())).ReadAll()
	if err != nil {
		// Header rows have fewer fields; read leniently.
		r := csv.NewReader(strings.NewReader(w.Body.String()))
		r.FieldsPerRecord = -1
		if recs, err = r.ReadAll(); err != nil {
			t.Fatal(err)
		}
	}
	csvHas := false
	for _, rec := range recs {
		if len(rec) == 6 && rec[5] == "Tailgate phone" && strings.Contains(rec[4], "Tailgate call b-9") && rec[3] == "SAG 2 1012" {
			csvHas = true
		}
	}
	if !csvHas {
		t.Errorf("CSV export lacks the call row:\n%s", w.Body)
	}
}

func TestTailgateCallLogKeyScopesReusedIDs(t *testing.T) {
	// Tailgate restarted and reused b-9: a different log key is a new call.
	env := newTestTailgateServer(t, true)
	netID := makeNet(t, env, "Ride")
	a := callEndedFixture(netID)
	a.LogKey = tailgate.CallLogKey("tg-ride", 1764740000, "b-9", 1764770650)
	b := callEndedFixture(netID)
	b.LogKey = tailgate.CallLogKey("tg-ride", 1764790000, "b-9", 1764790100)
	for _, c := range []tailgate.CallEnded{a, b, b} {
		env.srv.handleTailgateInternal(tailgate.Event{Type: tailgate.EventCallEnded, Data: c})
	}
	if n := len(netEventsOfType(t, env.db, netID, netcontrol.EventTailgateCall)); n != 2 {
		t.Errorf("timeline entries = %d, want 2", n)
	}
	if n := len(tailgateCallActivity(t, env.db)); n != 2 {
		t.Errorf("activity entries = %d, want 2", n)
	}
}

// failingActivity fails every Log while fail is set.
type failingActivity struct {
	activity.Logger
	fail bool
}

func (f *failingActivity) Log(e activity.Entry) error {
	if f.fail {
		return errors.New("database is locked")
	}
	return f.Logger.Log(e)
}

func TestTailgateCallLogReleasesClaimOnWriteFailure(t *testing.T) {
	env := newTestTailgateServer(t, true)
	netID := makeNet(t, env, "Ride")
	fa := &failingActivity{Logger: env.srv.actLogger, fail: true}
	env.srv.actLogger = fa
	ev := tailgate.Event{Type: tailgate.EventCallEnded, Data: callEndedFixture(netID)}

	env.srv.handleTailgateInternal(ev)
	if n := len(tailgateCallActivity(t, env.db)); n != 0 {
		t.Fatalf("activity entries = %d after a failed write, want 0", n)
	}
	if n := len(netEventsOfType(t, env.db, netID, netcontrol.EventTailgateCall)); n != 0 {
		t.Fatalf("timeline entries = %d after a failed write, want 0", n)
	}
	// The next attempt (a replayed event) logs it, once.
	fa.fail = false
	env.srv.handleTailgateInternal(ev)
	env.srv.handleTailgateInternal(ev)
	if n := len(tailgateCallActivity(t, env.db)); n != 1 {
		t.Errorf("activity entries = %d, want 1", n)
	}
	if n := len(netEventsOfType(t, env.db, netID, netcontrol.EventTailgateCall)); n != 1 {
		t.Errorf("timeline entries = %d, want 1", n)
	}
}
