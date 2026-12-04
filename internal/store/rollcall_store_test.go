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
func TestMigrateV33FromV32(t *testing.T) {
	s, path := newTestStore(t)
	now := time.Now().Truncate(time.Second).UTC()
	if err := s.SaveNet(Net{ID: "net-1", Name: "Old", Type: "tactical", Status: "open"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveNetCheckIn(NetCheckIn{ID: "ci-1", NetID: "net-1", Callsign: "W1AW", Status: "available",
		Traffic: "none", CheckedInAt: now, LastHeard: now, MissedRollCalls: 1}); err != nil {
		t.Fatal(err)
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
	if v := currentVersion(t, s2); v != 33 {
		t.Errorf("expected schema version 33, got %d", v)
	}
	n, err := s2.LoadNet("net-1")
	if err != nil || n.RollCallStartedAt != nil || n.RollCallClosedAt != nil {
		t.Errorf("LoadNet after upgrade = %+v, %v", n, err)
	}
	cis, err := s2.LoadNetCheckIns("net-1")
	if err != nil || len(cis) != 1 || cis[0].RollCallPending || cis[0].RollCallAnsweredAt != nil || cis[0].MissedRollCalls != 1 {
		t.Errorf("LoadNetCheckIns after upgrade = %+v, %v", cis, err)
	}
	if err := s2.migrateV33(); err != nil {
		t.Errorf("migrateV33 rerun: %v", err)
	}
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}
