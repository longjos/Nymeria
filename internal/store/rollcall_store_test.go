package store

import (
	"testing"
	"time"
)

// TestNetRollCallRoundTrip: a net's roll call (start, close) and a
// check-in's roll-call state (pending, answered) survive save and load, on
// both LoadNet and LoadNets, and are absent when never set.
func TestNetRollCallRoundTrip(t *testing.T) {
	started := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	closed := started.Add(5 * time.Minute)
	answered := started.Add(2 * time.Minute)

	tests := []struct {
		name     string
		started  *time.Time
		closed   *time.Time
		pending  bool
		answered *time.Time
	}{
		{"never", nil, nil, false, nil},
		{"open, awaiting", &started, nil, true, nil},
		{"open, answered", &started, nil, false, &answered},
		{"closed", &started, &closed, false, &answered},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newTestStore(t)
			defer s.Close()

			n := Net{ID: "net-1", Name: "Test", Type: "tactical", Status: "open",
				RollCallStartedAt: tc.started, RollCallClosedAt: tc.closed}
			if err := s.SaveNet(n); err != nil {
				t.Fatal(err)
			}
			ci := NetCheckIn{ID: "ci-1", NetID: "net-1", Callsign: "W1AW", Status: "available", Traffic: "none",
				CheckedInAt: started.Add(-time.Hour), LastHeard: started,
				RollCallPending: tc.pending, RollCallAnsweredAt: tc.answered}
			if err := s.SaveNetCheckIn(ci); err != nil {
				t.Fatal(err)
			}

			got, err := s.LoadNet("net-1")
			if err != nil {
				t.Fatal(err)
			}
			nets, err := s.LoadNets()
			if err != nil || len(nets) != 1 {
				t.Fatalf("LoadNets = %v, %v", nets, err)
			}
			for _, g := range []Net{*got, nets[0]} {
				if !sameTime(g.RollCallStartedAt, tc.started) || !sameTime(g.RollCallClosedAt, tc.closed) {
					t.Errorf("net roll call = %v..%v, want %v..%v", g.RollCallStartedAt, g.RollCallClosedAt, tc.started, tc.closed)
				}
			}

			cis, err := s.LoadNetCheckIns("net-1")
			if err != nil || len(cis) != 1 {
				t.Fatalf("LoadNetCheckIns = %v, %v", cis, err)
			}
			if cis[0].RollCallPending != tc.pending || !sameTime(cis[0].RollCallAnsweredAt, tc.answered) {
				t.Errorf("check-in roll call = pending %v answered %v, want %v %v",
					cis[0].RollCallPending, cis[0].RollCallAnsweredAt, tc.pending, tc.answered)
			}
		})
	}
}

func TestNetRollCallOpen(t *testing.T) {
	at := time.Now().UTC()
	tests := []struct {
		name string
		n    Net
		want bool
	}{
		{"never started", Net{}, false},
		{"started", Net{RollCallStartedAt: &at}, true},
		{"closed", Net{RollCallStartedAt: &at, RollCallClosedAt: &at}, false},
	}
	for _, tc := range tests {
		if got := tc.n.RollCallOpen(); got != tc.want {
			t.Errorf("%s: RollCallOpen() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestMigrateV33FromV32 simulates a v32 database: Init adds the roll-call
// columns, existing rows load with no roll call, and a rerun is harmless.
//
// Before v33, starting a roll call counted an instant miss for every
// station, so a v32 missed_roll_calls count is not a count of completed
// misses. Left in place, one real miss after the upgrade would reach the
// two-miss Missing threshold. v33 therefore resets the legacy counts of
// every net that has no roll call recorded under the new model.
func TestMigrateV33FromV32(t *testing.T) {
	s, path := newTestStore(t)
	now := time.Now().Truncate(time.Second).UTC()
	for _, id := range []string{"net-1", "net-2"} {
		if err := s.SaveNet(Net{ID: id, Name: "Old " + id, Type: "tactical", Status: "open"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, ci := range []NetCheckIn{
		{ID: "ci-1", NetID: "net-1", Callsign: "W1AW", MissedRollCalls: 1},
		{ID: "ci-2", NetID: "net-1", Callsign: "K4ABC", MissedRollCalls: 3, Status: "missing"},
		{ID: "ci-3", NetID: "net-2", Callsign: "N4XYZ"},
	} {
		if ci.Status == "" {
			ci.Status = "available"
		}
		ci.Traffic, ci.CheckedInAt, ci.LastHeard = "none", now, now
		if err := s.SaveNetCheckIn(ci); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`ALTER TABLE nets DROP COLUMN roll_call_started_at`,
		`ALTER TABLE nets DROP COLUMN roll_call_closed_at`,
		`ALTER TABLE net_check_ins DROP COLUMN roll_call_pending`,
		`ALTER TABLE net_check_ins DROP COLUMN roll_call_answered_at`,
		`UPDATE schema_version SET version = 32`,
	} {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	s.Close()

	s2 := NewSQLiteStore(path)
	if err := s2.Init(); err != nil {
		t.Fatalf("Init from v32: %v", err)
	}
	defer s2.Close()
	if v := currentVersion(t, s2); v != 34 {
		t.Errorf("expected schema version 34, got %d", v)
	}
	n, err := s2.LoadNet("net-1")
	if err != nil || n.RollCallStartedAt != nil || n.RollCallClosedAt != nil {
		t.Errorf("LoadNet after upgrade = %+v, %v", n, err)
	}
	cis, err := s2.LoadNetCheckIns("net-1")
	if err != nil || len(cis) != 2 {
		t.Fatalf("LoadNetCheckIns after upgrade = %+v, %v", cis, err)
	}
	for _, ci := range cis {
		if ci.RollCallPending || ci.RollCallAnsweredAt != nil {
			t.Errorf("%s: roll call after upgrade = pending %v answered %v", ci.Callsign, ci.RollCallPending, ci.RollCallAnsweredAt)
		}
		if ci.MissedRollCalls != 0 {
			t.Errorf("%s: legacy missed_roll_calls = %d after upgrade, want 0", ci.Callsign, ci.MissedRollCalls)
		}
	}
	// The reset touches the count only; a status set before the upgrade
	// (here Missing) is the operator's and stays.
	for _, ci := range cis {
		if ci.Callsign == "K4ABC" && ci.Status != "missing" {
			t.Errorf("K4ABC status = %q after upgrade, want missing", ci.Status)
		}
	}

	// A net that has since run a roll call under the new model keeps its
	// counts when the migration is rerun.
	closedAt := now.Add(time.Minute)
	n.RollCallStartedAt, n.RollCallClosedAt = &now, &closedAt
	if err := s2.SaveNet(*n); err != nil {
		t.Fatal(err)
	}
	cis[0].MissedRollCalls = 1
	if err := s2.SaveNetCheckIn(cis[0]); err != nil {
		t.Fatal(err)
	}
	if err := s2.migrateV33(); err != nil {
		t.Errorf("migrateV33 rerun: %v", err)
	}
	after, err := s2.LoadNetCheckIns("net-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, ci := range after {
		if ci.ID == cis[0].ID && ci.MissedRollCalls != 1 {
			t.Errorf("rerun reset a new-model count: %s missed_roll_calls = %d, want 1", ci.Callsign, ci.MissedRollCalls)
		}
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
