package netcontrol

import (
	"errors"
	"strings"
	"testing"

	"github.com/narvel/nymeria/internal/store"
)

// rcStep is one action in a roll-call scenario. who names a station by
// callsign; err, when set, is the error the step must return.
type rcStep struct {
	op  string // start, force, respond, close, checkout, checkin, recheckin, closenet, status
	who string
	arg string
	err error
}

// rcWant is one station's roll-call state after the scenario.
type rcWant struct {
	pending  bool
	missed   int
	status   string
	answered bool // RollCallAnsweredAt set
}

func TestRollCallTransitions(t *testing.T) {
	tests := []struct {
		name     string
		stations []string
		steps    []rcStep
		open     bool
		want     map[string]rcWant
	}{
		{
			name:     "start awaits every active station and misses nobody",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}},
			open:     true,
			want: map[string]rcWant{
				"KD7BBC": {pending: true, status: OpAvailable},
				"W1AW":   {pending: true, status: OpAvailable},
			},
		},
		{
			name:     "start skips checked-out stations",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "checkout", who: "W1AW"}, {op: "start"}},
			open:     true,
			want: map[string]rcWant{
				"KD7BBC": {pending: true, status: OpAvailable},
				"W1AW":   {status: OpReleased},
			},
		},
		{
			name:     "respond answers and clears the wait",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "respond", who: "KD7BBC"}},
			open:     true,
			want: map[string]rcWant{
				"KD7BBC": {status: OpAvailable, answered: true},
				"W1AW":   {pending: true, status: OpAvailable},
			},
		},
		{
			name:     "close counts one miss for each unanswered station",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "respond", who: "KD7BBC"}, {op: "close"}},
			want: map[string]rcWant{
				"KD7BBC": {status: OpAvailable, answered: true},
				"W1AW":   {missed: 1, status: OpAvailable},
			},
		},
		{
			name:     "start while open is refused without force and changes nothing",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "start", err: ErrRollCallOpen}},
			open:     true,
			want:     map[string]rcWant{"KD7BBC": {pending: true, status: OpAvailable}},
		},
		{
			name:     "forced start closes the open roll call first, carrying its misses",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "respond", who: "KD7BBC"}, {op: "force"}},
			open:     true,
			want: map[string]rcWant{
				"KD7BBC": {pending: true, status: OpAvailable, answered: true},
				"W1AW":   {pending: true, missed: 1, status: OpAvailable},
			},
		},
		{
			name:     "two completed misses mark the station Missing",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "close"}, {op: "start"}, {op: "close"}},
			want:     map[string]rcWant{"KD7BBC": {missed: 2, status: OpMissing}},
		},
		{
			name:     "two starts in a row never mark anyone Missing",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "force"}},
			open:     true,
			want:     map[string]rcWant{"KD7BBC": {pending: true, missed: 1, status: OpAvailable}},
		},
		{
			name:     "an answer resets the consecutive miss count",
			stations: []string{"KD7BBC"},
			steps: []rcStep{
				{op: "start"}, {op: "close"},
				{op: "start"}, {op: "respond", who: "KD7BBC"}, {op: "close"},
				{op: "start"}, {op: "close"},
			},
			want: map[string]rcWant{"KD7BBC": {missed: 1, status: OpAvailable, answered: true}},
		},
		{
			name:     "a station already Missing stays Missing and keeps counting",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "status", who: "KD7BBC", arg: OpMissing}, {op: "start"}, {op: "close"}},
			want:     map[string]rcWant{"KD7BBC": {missed: 1, status: OpMissing}},
		},
		{
			name:     "a station that checks out mid roll call is not awaited or missed",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "checkout", who: "W1AW"}, {op: "close"}},
			want: map[string]rcWant{
				"KD7BBC": {missed: 1, status: OpAvailable},
				"W1AW":   {status: OpReleased},
			},
		},
		{
			name:     "a station that checks in mid roll call is not awaited",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "checkin", who: "N4NEW"}, {op: "close"}},
			want: map[string]rcWant{
				"KD7BBC": {missed: 1, status: OpAvailable},
				"N4NEW":  {status: OpAvailable},
			},
		},
		{
			name:     "undoing a check-out mid roll call keeps the station awaited",
			stations: []string{"KD7BBC", "W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "checkout", who: "W1AW"}, {op: "recheckin", who: "W1AW"}},
			open:     true,
			want: map[string]rcWant{
				"KD7BBC": {pending: true, status: OpAvailable},
				"W1AW":   {pending: true, status: OpAvailable},
			},
		},
		{
			name:     "an undone check-out that was still awaited is missed on close",
			stations: []string{"W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "checkout", who: "W1AW"}, {op: "recheckin", who: "W1AW"}, {op: "close"}},
			want:     map[string]rcWant{"W1AW": {missed: 1, status: OpAvailable}},
		},
		{
			name:     "undoing a check-out keeps an answer to the open roll call",
			stations: []string{"W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "respond", who: "W1AW"}, {op: "checkout", who: "W1AW"}, {op: "recheckin", who: "W1AW"}},
			open:     true,
			want:     map[string]rcWant{"W1AW": {status: OpAvailable, answered: true}},
		},
		{
			name:     "checking back in with no roll call open is not awaited",
			stations: []string{"W1AW"},
			steps:    []rcStep{{op: "start"}, {op: "close"}, {op: "checkout", who: "W1AW"}, {op: "recheckin", who: "W1AW"}},
			want:     map[string]rcWant{"W1AW": {status: OpAvailable}},
		},
		{
			name:     "a status change does not answer or drop the wait",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "status", who: "KD7BBC", arg: OpOnScene}},
			open:     true,
			want:     map[string]rcWant{"KD7BBC": {pending: true, status: OpOnScene}},
		},
		{
			name:     "close with no roll call open is refused",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "close", err: ErrNoRollCall}},
			want:     map[string]rcWant{"KD7BBC": {status: OpAvailable}},
		},
		{
			name:     "close twice is refused the second time and counts once",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "close"}, {op: "close", err: ErrNoRollCall}},
			want:     map[string]rcWant{"KD7BBC": {missed: 1, status: OpAvailable}},
		},
		{
			name:     "respond with no roll call open clears earlier misses",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "close"}, {op: "respond", who: "KD7BBC"}},
			want:     map[string]rcWant{"KD7BBC": {status: OpAvailable, answered: true}},
		},
		{
			name:     "closing the net ends the roll call without counting misses",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "start"}, {op: "closenet"}},
			want:     map[string]rcWant{"KD7BBC": {status: OpAvailable}},
		},
		{
			name:     "a closed net cannot start a roll call",
			stations: []string{"KD7BBC"},
			steps:    []rcStep{{op: "closenet"}, {op: "start", err: ErrNetClosed}},
			want:     map[string]rcWant{"KD7BBC": {status: OpAvailable}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			if err := mgr.OpenNet(n.ID); err != nil {
				t.Fatal(err)
			}
			ids := map[string]string{}
			for _, cs := range tc.stations {
				ci, err := mgr.CheckIn(n.ID, cs, "", "")
				if err != nil {
					t.Fatal(err)
				}
				ids[cs] = ci.ID
			}
			for i, s := range tc.steps {
				var err error
				switch s.op {
				case "start":
					_, err = mgr.StartRollCall(n.ID, false)
				case "force":
					_, err = mgr.StartRollCall(n.ID, true)
				case "respond":
					err = mgr.RecordRollCallResponse(n.ID, ids[s.who])
				case "close":
					_, err = mgr.CloseRollCall(n.ID)
				case "checkout":
					err = mgr.CheckOut(n.ID, ids[s.who])
				case "checkin":
					var ci *store.NetCheckIn
					ci, err = mgr.CheckIn(n.ID, s.who, "", "")
					if ci != nil {
						ids[s.who] = ci.ID
					}
				case "recheckin":
					var ci *store.NetCheckIn
					ci, err = mgr.ReCheckIn(n.ID, ids[s.who])
					if ci != nil {
						ids[s.who] = ci.ID
					}
				case "closenet":
					_, _, err = mgr.CloseNet(n.ID)
				case "status":
					cur := findCheckIn(t, mgr, n.ID, ids[s.who])
					cur.Status = s.arg
					_, err = mgr.UpdateCheckIn(cur)
				default:
					t.Fatalf("unknown op %q", s.op)
				}
				if s.err != nil {
					if !errors.Is(err, s.err) {
						t.Fatalf("step %d %s: err = %v, want %v", i, s.op, err, s.err)
					}
				} else if err != nil {
					t.Fatalf("step %d %s: %v", i, s.op, err)
				}
				drainEvents(mgr)
			}

			net, _ := mgr.GetNet(n.ID)
			if got := net.RollCallOpen(); got != tc.open {
				t.Errorf("RollCallOpen = %v, want %v", got, tc.open)
			}
			for cs, w := range tc.want {
				ci := findCheckIn(t, mgr, n.ID, ids[cs])
				got := rcWant{pending: ci.RollCallPending, missed: ci.MissedRollCalls, status: ci.Status, answered: ci.RollCallAnsweredAt != nil}
				if got != w {
					t.Errorf("%s = %+v, want %+v", cs, got, w)
				}
			}

			// The store agrees with memory (pending, misses and the net's state persist).
			s := mgr.store
			cis, err := s.LoadNetCheckIns(n.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, ci := range cis {
				mem := findCheckIn(t, mgr, n.ID, ci.ID)
				if ci.RollCallPending != mem.RollCallPending || ci.MissedRollCalls != mem.MissedRollCalls || ci.Status != mem.Status {
					t.Errorf("%s stored %v/%d/%s, memory %v/%d/%s", ci.Callsign,
						ci.RollCallPending, ci.MissedRollCalls, ci.Status, mem.RollCallPending, mem.MissedRollCalls, mem.Status)
				}
			}
			stored, err := s.LoadNet(n.ID)
			if err != nil {
				t.Fatal(err)
			}
			if stored.RollCallOpen() != tc.open {
				t.Errorf("stored RollCallOpen = %v, want %v", stored.RollCallOpen(), tc.open)
			}
		})
	}
}

func findCheckIn(t *testing.T, mgr *Manager, netID, id string) store.NetCheckIn {
	t.Helper()
	for _, ci := range mgr.GetCheckIns(netID) {
		if ci.ID == id {
			return ci
		}
	}
	t.Fatalf("check-in %q not found", id)
	return store.NetCheckIn{}
}

// TestRollCallNetState: start stamps the net and returns it; close stamps
// the close; a forced restart opens a new one with a fresh start time.
func TestRollCallNetState(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")

	started, err := mgr.StartRollCall(n.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if !started.RollCallOpen() || started.RollCallClosedAt != nil {
		t.Fatalf("after start: %+v", started)
	}
	if !eventTypesContain(mgr, EventNetUpdated) {
		t.Error("start must broadcast net_updated")
	}

	closed, err := mgr.CloseRollCall(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if closed.RollCallOpen() || closed.RollCallClosedAt == nil || !closed.RollCallStartedAt.Equal(*started.RollCallStartedAt) {
		t.Fatalf("after close: %+v", closed)
	}

	again, err := mgr.StartRollCall(n.ID, false)
	if err != nil {
		t.Fatalf("start after close: %v", err)
	}
	if !again.RollCallOpen() || again.RollCallStartedAt.Before(*started.RollCallStartedAt) {
		t.Fatalf("restart: %+v", again)
	}

	if _, err := mgr.StartRollCall("nope", false); err == nil {
		t.Error("unknown net: want error")
	}
	if _, err := mgr.CloseRollCall("nope"); err == nil {
		t.Error("unknown net: want error")
	}
}

// TestRollCallTimeline: the log says when a roll call started, how it
// ended (answered of awaited, who missed) and who went Missing.
func TestRollCallTimeline(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	mgr.CheckIn(n.ID, "W1AW", "", "")

	mgr.StartRollCall(n.ID, false)
	mgr.RecordRollCallResponse(n.ID, a.ID)
	mgr.CloseRollCall(n.ID)
	mgr.StartRollCall(n.ID, false)
	mgr.RecordRollCallResponse(n.ID, a.ID)
	mgr.CloseRollCall(n.ID)

	evs, err := mgr.GetEvents(n.ID)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, e := range evs {
		summaries = append(summaries, e.Summary)
	}
	all := strings.Join(summaries, "\n")
	for _, want := range []string{
		"Roll call started: 2 stations",
		"Roll call closed: 1 of 2 answered; missed: W1AW",
		"W1AW marked missing after 2 missed roll calls",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("timeline lacks %q:\n%s", want, all)
		}
	}
}

// TestUpdateCheckInKeepsRollCallState: the client's copy of a check-in
// never overwrites the server-owned roll-call fields.
func TestUpdateCheckInKeepsRollCallState(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	stale := *ci // the client's copy from before the roll call

	mgr.StartRollCall(n.ID, false)
	mgr.CloseRollCall(n.ID)
	mgr.StartRollCall(n.ID, false)

	stale.Status = OpEnRoute
	got, err := mgr.UpdateCheckIn(stale)
	if err != nil {
		t.Fatal(err)
	}
	if !got.RollCallPending || got.MissedRollCalls != 1 || got.Status != OpEnRoute {
		t.Errorf("after update: pending %v missed %d status %s", got.RollCallPending, got.MissedRollCalls, got.Status)
	}
}
