package match

import (
	"reflect"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Sag-2", "SAG 2"},
		{"SAG2", "SAG 2"},
		{"sag 2", "SAG 2"},
		{" SAG  2 ", "SAG 2"},
		{"SAG 2", "SAG 2"},
		{"sag_2", "SAG 2"},
		{"REST3", "REST 3"},
		{"Rest Stop 3", "REST STOP 3"},
		{"NET CTRL", "NET CTRL"},
		{"Net-Ctrl", "NET CTRL"},
		{"Sag-2 (Rosa)", "SAG 2"},
		{"SAG 12", "SAG 12"},
		{"", ""},
		{"  ", ""},
		{"(Rosa)", ""},
	}
	for _, tc := range cases {
		if got := Normalize(tc.in); got != tc.want {
			t.Errorf("Normalize(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBaseCall(t *testing.T) {
	cases := []struct{ in, want string }{
		{"KD4VVC-9", "KD4VVC"},
		{"kd4vvc", "KD4VVC"},
		{" W4ABC-15 ", "W4ABC"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := BaseCall(tc.in); got != tc.want {
			t.Errorf("BaseCall(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// fixture roles, check-ins and checkpoints for a small ride.
var (
	netCtrl = Role{ID: 1, Number: "1000", Name: "NET CTRL", Kind: "net_control", HolderCallsign: "KD4VVC"}
	sag2    = Role{ID: 12, Number: "1012", Name: "SAG 2", Kind: "sag", HolderCallsign: "KF4XYZ"}
	sag3    = Role{ID: 13, Number: "1013", Name: "SAG 3", Kind: "sag"}
	rest3   = Role{ID: 23, Number: "1023", Name: "REST 3", Kind: "rest_stop"}
	medical = Role{ID: 30, Number: "1030", Name: "MEDICAL", Kind: "medical"}

	t0 = time.Date(2026, 5, 2, 7, 0, 0, 0, time.UTC)
)

func ci(id, call, tac, cat string) CheckIn {
	return CheckIn{ID: id, Callsign: call, TacticalCall: tac, Category: cat, CheckedInAt: t0}
}

// pairs reduces suggestions to role number → "kind:ref/reason[flag]".
func pairs(ss []Suggestion) map[string]string {
	out := map[string]string{}
	for _, s := range ss {
		v := s.TargetKind + ":" + s.TargetRef + "/" + s.Reason
		if s.Flag != "" {
			v += "[" + s.Flag + "]"
		}
		out[s.RoleNumber] = v
	}
	return out
}

func TestSuggest(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		want map[string]string
	}{
		{
			name: "outside lines are never suggested, even with a matching name or holder",
			in: Input{
				Roles:    []Role{{ID: 50, Number: "1050", Name: "COUNTY", Kind: "outside_line", HolderCallsign: "KD4VVC"}},
				CheckIns: []CheckIn{ci("c1", "KD4VVC", "County", "command")},
			},
			want: map[string]string{},
		},
		{
			name: "holder callsign equals check-in base call (SSID on the check-in)",
			in: Input{
				Roles:    []Role{netCtrl},
				CheckIns: []CheckIn{ci("c1", "KD4VVC-7", "", "command")},
			},
			want: map[string]string{"1000": "checkin:c1/callsign[ends_at_checkout]"},
		},
		{
			name: "holder callsign with SSID, check-in has a tactical call",
			in: Input{
				Roles:    []Role{{ID: 1, Number: "1000", Name: "NET CTRL", Kind: "net_control", HolderCallsign: "kd4vvc-9"}},
				CheckIns: []CheckIn{ci("c1", "KD4VVC", "Net Control", "command")},
			},
			want: map[string]string{"1000": "tactical:NET CONTROL/callsign"},
		},
		{
			name: "holder callsign matches a tracked station of a check-in",
			in: Input{
				Roles:    []Role{sag2},
				CheckIns: []CheckIn{{ID: "c2", Callsign: "W4ABC-9", Trackers: []string{"KF4XYZ-7"}, CheckedInAt: t0}},
			},
			want: map[string]string{"1012": "checkin:c2/callsign[ends_at_checkout]"},
		},
		{
			name: "club trackers share a base call: callsign is ambiguous, tactical wins",
			in: Input{
				Roles: []Role{
					{ID: 12, Number: "1012", Name: "SAG 2", Kind: "sag", HolderCallsign: "W4ABC"},
					{ID: 13, Number: "1013", Name: "SAG 3", Kind: "sag", HolderCallsign: "W4ABC"},
				},
				CheckIns: []CheckIn{
					ci("c7", "W4ABC-7", "SAG 1", "sag"),
					ci("c8", "W4ABC-8", "Sag-2", "sag"),
					ci("c9", "W4ABC-9", "SAG3", "sag"),
				},
			},
			want: map[string]string{"1012": "tactical:SAG 2/tactical", "1013": "tactical:SAG 3/tactical"},
		},
		{
			name: "tactical normalisation",
			in: Input{
				Roles:    []Role{sag2, sag3},
				CheckIns: []CheckIn{ci("c2", "W4ABC-9", "sag-2", "mobile"), ci("c3", "KF4AAA", "Sag3", "mobile")},
			},
			// SAG 2's holder KF4XYZ isn't checked in: tactical name decides.
			want: map[string]string{"1012": "tactical:SAG 2/tactical", "1013": "tactical:SAG 3/tactical"},
		},
		{
			name: "callsign beats tactical name for the same role",
			in: Input{
				Roles: []Role{sag2},
				CheckIns: []CheckIn{
					ci("a", "W4ABC-9", "SAG 2", "sag"),
					ci("b", "KF4XYZ", "SAG 9", "sag"),
				},
			},
			want: map[string]string{"1012": "tactical:SAG 9/callsign"},
		},
		{
			name: "rest stop number matches the checkpoint sequence",
			in: Input{
				Roles: []Role{rest3},
				Checkpoints: []Checkpoint{
					{AnnotationID: "cp1", Label: "Flat Creek", Category: "aid", Seq: 1},
					{AnnotationID: "cp3", Label: "Eakin", Category: "aid", Seq: 3},
				},
			},
			want: map[string]string{"1023": "checkpoint:cp3/stop"},
		},
		{
			name: "checkpoint label contains the role name",
			in: Input{
				Roles:       []Role{rest3},
				Checkpoints: []Checkpoint{{AnnotationID: "cpx", Label: "Rest-3 Eakin", Category: "aid", Seq: 0}},
			},
			want: map[string]string{"1023": "checkpoint:cpx/stop"},
		},
		{
			name: "stop number applies to rest_stop roles only",
			in: Input{
				Roles:       []Role{sag3},
				Checkpoints: []Checkpoint{{AnnotationID: "cp3", Label: "Eakin", Category: "aid", Seq: 3}},
			},
			want: map[string]string{},
		},
		{
			name: "a checkpoint may take several roles",
			in: Input{
				Roles: []Role{
					rest3,
					{ID: 24, Number: "1123", Name: "REST 3", Kind: "rest_stop"}, // the desk phone and the marshal
				},
				Checkpoints: []Checkpoint{{AnnotationID: "cp3", Label: "Eakin", Category: "aid", Seq: 3}},
			},
			want: map[string]string{"1023": "checkpoint:cp3/stop", "1123": "checkpoint:cp3/stop"},
		},
		{
			name: "kind only when unique",
			in: Input{
				Roles:    []Role{medical, sag3},
				CheckIns: []CheckIn{ci("m", "KO4MED", "", "medical"), ci("s1", "KA1AAA", "", "sag"), ci("s2", "KA1BBB", "", "sag")},
			},
			// Two SAG check-ins: no kind hint for SAG 3.
			want: map[string]string{"1030": "checkin:m/kind[ends_at_checkout]"},
		},
		{
			name: "net_control kind hints at the command check-in",
			in: Input{
				Roles:    []Role{{ID: 1, Number: "1000", Name: "NET CTRL", Kind: "net_control"}},
				CheckIns: []CheckIn{ci("c", "KD4VVC", "NCS", "command")},
			},
			want: map[string]string{"1000": "tactical:NCS/kind"},
		},
		{
			name: "a non-checkpoint target goes to one role only",
			in: Input{
				Roles: []Role{
					{ID: 1, Number: "1000", Name: "NET CTRL", Kind: "net_control", HolderCallsign: "KD4VVC"},
					{ID: 2, Number: "1001", Name: "NET CTRL 2", Kind: "net_control", HolderCallsign: "KD4VVC"},
				},
				CheckIns: []CheckIn{ci("c", "KD4VVC", "", "command")},
			},
			want: map[string]string{"1000": "checkin:c/callsign[ends_at_checkout]"},
		},
		{
			name: "a stronger claim on a target wins over a weaker one",
			in: Input{
				Roles: []Role{
					{ID: 30, Number: "1030", Name: "MEDICAL", Kind: "medical"},
					{ID: 31, Number: "1031", Name: "MED 2", Kind: "medical", HolderCallsign: "KO4MED"},
				},
				CheckIns: []CheckIn{ci("m", "KO4MED", "", "medical")},
			},
			want: map[string]string{"1031": "checkin:m/callsign[ends_at_checkout]"},
		},
		{
			name: "released check-ins are ignored",
			in: Input{
				Roles:    []Role{sag2},
				CheckIns: []CheckIn{{ID: "old", Callsign: "KF4XYZ", TacticalCall: "SAG 2", Released: true, CheckedInAt: t0}},
			},
			want: map[string]string{},
		},
		{
			name: "roles and targets already matched are skipped",
			in: Input{
				Roles:    []Role{sag2, sag3, rest3},
				CheckIns: []CheckIn{ci("c2", "W4ABC-9", "SAG 2", "sag"), ci("c3", "KF4AAA", "SAG 3", "sag")},
				Checkpoints: []Checkpoint{
					{AnnotationID: "cp3", Label: "Eakin", Category: "aid", Seq: 3},
				},
				Existing: []Assoc{
					{ID: "a1", RoleID: 12, TargetKind: KindTactical, TargetRef: "SAG 2"}, // SAG 2 done
					{ID: "a2", RoleID: 99, TargetKind: KindTactical, TargetRef: "SAG 3"}, // SAG 3's target taken by another role
					{ID: "a3", RoleID: 98, TargetKind: KindCheckpoint, TargetRef: "cp3"}, // checkpoints may take several
				},
			},
			want: map[string]string{"1023": "checkpoint:cp3/stop"},
		},
		{
			name: "a check-in matched by id is skipped",
			in: Input{
				Roles:    []Role{netCtrl},
				CheckIns: []CheckIn{ci("c1", "KD4VVC", "", "command")},
				Existing: []Assoc{{ID: "a", RoleID: 5, TargetKind: KindCheckIn, TargetRef: "c1"}},
			},
			want: map[string]string{},
		},
		{
			name: "nothing to match",
			in:   Input{},
			want: map[string]string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Suggest(tc.in)
			if got == nil {
				t.Fatal("Suggest returned nil (must be an empty list)")
			}
			if p := pairs(got); !reflect.DeepEqual(p, tc.want) {
				t.Errorf("got %v\nwant %v", p, tc.want)
			}
			seen := map[int64]bool{}
			for _, s := range got {
				if seen[s.RoleID] {
					t.Errorf("role %d suggested twice", s.RoleID)
				}
				seen[s.RoleID] = true
			}
		})
	}
}

func TestSuggestFields(t *testing.T) {
	got := Suggest(Input{
		Roles: []Role{netCtrl, sag2, rest3, medical},
		CheckIns: []CheckIn{
			ci("c1", "KD4VVC", "", "command"),
			ci("c2", "W4ABC-9", "Sag 2", "sag"),
			ci("m", "KO4MED", "", "medical"),
		},
		Checkpoints: []Checkpoint{{AnnotationID: "cp3", Label: "Eakin", Category: "aid", Seq: 3}},
	})
	want := []Suggestion{
		{RoleID: 1, RoleNumber: "1000", RoleName: "NET CTRL", TargetKind: KindCheckIn, TargetRef: "c1", TargetLabel: "KD4VVC", Reason: ReasonCallsign, Strength: 3, Flag: FlagEndsAtCheckout},
		{RoleID: 12, RoleNumber: "1012", RoleName: "SAG 2", TargetKind: KindTactical, TargetRef: "SAG 2", TargetLabel: `W4ABC-9 "Sag 2"`, Reason: ReasonTactical, Strength: 2},
		{RoleID: 23, RoleNumber: "1023", RoleName: "REST 3", TargetKind: KindCheckpoint, TargetRef: "cp3", TargetLabel: "#3 Eakin", Reason: ReasonStop, Strength: 1},
		{RoleID: 30, RoleNumber: "1030", RoleName: "MEDICAL", TargetKind: KindCheckIn, TargetRef: "m", TargetLabel: "KO4MED", Reason: ReasonKind, Strength: 0, Flag: FlagEndsAtCheckout},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestTargetFor(t *testing.T) {
	cases := []struct {
		in                    CheckIn
		kind, ref, flag, labl string
	}{
		{ci("a", "W4ABC-9", "sag-2", "sag"), KindTactical, "SAG 2", "", `W4ABC-9 "sag-2"`},
		{ci("b", "KD4VVC", "", "command"), KindCheckIn, "b", FlagEndsAtCheckout, "KD4VVC"},
		{ci("c", "KD4VVC", "(Maria)", "command"), KindCheckIn, "c", FlagEndsAtCheckout, "KD4VVC"},
	}
	for _, tc := range cases {
		tg := TargetFor(tc.in)
		if tg.Kind != tc.kind || tg.Ref != tc.ref || tg.Flag != tc.flag || tg.Label != tc.labl {
			t.Errorf("TargetFor(%+v) = %+v", tc.in, tg)
		}
	}
}

func TestResolve(t *testing.T) {
	maria := CheckIn{ID: "maria", Callsign: "KD4VVC", TacticalCall: "NET CTRL", CheckedInAt: t0}
	tactical := Assoc{ID: "a", RoleID: 1, TargetKind: KindTactical, TargetRef: "NET CTRL"}

	if got, ok := Resolve(tactical, []CheckIn{maria}); !ok || got.ID != "maria" {
		t.Fatalf("before hand-off: %v %v", got, ok)
	}

	// J6: Maria checks out, Ken checks in with the same tactical call
	// (written differently): the match keeps working.
	mariaOut := maria
	mariaOut.Released = true
	ken := CheckIn{ID: "ken", Callsign: "KF4ABC", TacticalCall: "Net-Ctrl", CheckedInAt: t0.Add(2 * time.Hour)}
	if got, ok := Resolve(tactical, []CheckIn{mariaOut, ken}); !ok || got.ID != "ken" {
		t.Errorf("after hand-off: %v %v", got, ok)
	}

	// Overlap during a hand-off: the most recent active check-in wins.
	if got, ok := Resolve(tactical, []CheckIn{maria, ken}); !ok || got.ID != "ken" {
		t.Errorf("overlap: %v %v", got, ok)
	}

	// Nobody holds the seat right now.
	if got, ok := Resolve(tactical, []CheckIn{mariaOut}); ok {
		t.Errorf("vacant seat resolved to %v", got)
	}

	// A check-in id fallback ends at check-out.
	byID := Assoc{ID: "b", RoleID: 2, TargetKind: KindCheckIn, TargetRef: "maria"}
	if got, ok := Resolve(byID, []CheckIn{maria}); !ok || got.ID != "maria" {
		t.Errorf("check-in id: %v %v", got, ok)
	}
	if _, ok := Resolve(byID, []CheckIn{mariaOut, ken}); ok {
		t.Error("check-in id resolved after check-out")
	}

	// Checkpoints are places, not check-ins.
	if _, ok := Resolve(Assoc{TargetKind: KindCheckpoint, TargetRef: "cp3"}, []CheckIn{maria}); ok {
		t.Error("checkpoint resolved to a check-in")
	}
}

func TestHandOffKeepsSuggestionsQuiet(t *testing.T) {
	// After the hand-off the matched tactical seat is still taken: the new
	// check-in is not offered to another role.
	in := Input{
		Roles: []Role{netCtrl, {ID: 2, Number: "1001", Name: "NCS 2", Kind: "net_control", HolderCallsign: "KF4ABC"}},
		CheckIns: []CheckIn{
			{ID: "maria", Callsign: "KD4VVC", TacticalCall: "NET CTRL", Released: true, CheckedInAt: t0},
			{ID: "ken", Callsign: "KF4ABC", TacticalCall: "Net Ctrl", CheckedInAt: t0.Add(time.Hour)},
		},
		Existing: []Assoc{{ID: "a", RoleID: 1, TargetKind: KindTactical, TargetRef: "NET CTRL"}},
	}
	if got := Suggest(in); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestMatchable(t *testing.T) {
	for kind, want := range map[string]bool{"outside_line": false, "sag": true, "net_control": true, "rest_stop": true, "": true} {
		if got := Matchable(kind); got != want {
			t.Errorf("Matchable(%q) = %v, want %v", kind, got, want)
		}
	}
}
