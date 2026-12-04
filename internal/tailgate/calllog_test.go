package tailgate

import (
	"strings"
	"testing"
	"time"
)

func TestCallSummary(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		by, role, number string
		d                time.Duration
		want             string
	}{
		{"design example", "Maria Lopez", "REST 7", "1027", 2*time.Minute + 5*time.Second, "Maria called REST 7 1027 via Tailgate, 2 min"},
		{"rounds to nearest minute", "Maria Lopez", "SAG 2", "1012", 2*time.Minute + 40*time.Second, "Maria called SAG 2 1012 via Tailgate, 3 min"},
		{"one minute", "Ken", "NET CTRL", "1000", 65 * time.Second, "Ken called NET CTRL 1000 via Tailgate, 1 min"},
		{"under a minute", "Ken Ito", "SAG 2", "1012", 59 * time.Second, "Ken called SAG 2 1012 via Tailgate, under a minute"},
		{"zero", "Ken Ito", "SAG 2", "1012", 0, "Ken called SAG 2 1012 via Tailgate, under a minute"},
		{"call sign as name", "KD4VVC", "SAG 2", "1012", 3 * time.Minute, "KD4VVC called SAG 2 1012 via Tailgate, 3 min"},
		{"no name", "  ", "SAG 2", "1012", 3 * time.Minute, "An operator called SAG 2 1012 via Tailgate, 3 min"},
		{"long call", "Maria Lopez", "MED 1", "1050", 75 * time.Minute, "Maria called MED 1 1050 via Tailgate, 75 min"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CallSummary(tc.by, tc.role, tc.number, tc.d); got != tc.want {
				t.Errorf("CallSummary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCallDurationText(t *testing.T) {
	t.Parallel()
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "under a minute"},
		{29 * time.Second, "under a minute"},
		{59 * time.Second, "under a minute"},
		{60 * time.Second, "1 min"},
		{89 * time.Second, "1 min"},
		{90 * time.Second, "2 min"},
	}
	for _, tc := range cases {
		if got := CallDurationText(tc.d); got != tc.want {
			t.Errorf("CallDurationText(%v) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestHolderSummary(t *testing.T) {
	t.Parallel()
	pat := &SnapHolder{Kind: HolderExtension, Extension: "2109", Operator: "Pat Rios", Callsign: "KF4XYZ"}
	omar := &SnapHolder{Kind: HolderPerson, Operator: "Omar Haddad", Callsign: "KF4ABC"}
	eoc := &SnapHolder{Kind: HolderOutside, Label: "COUNTY EOC", State: "up"}
	cases := []struct {
		name       string
		prev, next *SnapHolder
		want       string
	}{
		{"design example", pat, omar, "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)"},
		{"taken", nil, omar, "SAG 3 1013: nobody → Omar Haddad (Tailgate)"},
		{"left", pat, nil, "SAG 3 1013: Pat Rios → nobody (Tailgate)"},
		{"outside line", pat, eoc, "SAG 3 1013: Pat Rios → COUNTY EOC (Tailgate)"},
		{"call sign only", &SnapHolder{Kind: HolderExtension, Extension: "2110", Callsign: "KF4QQQ"}, omar, "SAG 3 1013: KF4QQQ → Omar Haddad (Tailgate)"},
		{"extension only", &SnapHolder{Kind: HolderExtension, Extension: "2110"}, omar, "SAG 3 1013: ext 2110 → Omar Haddad (Tailgate)"},
		{"outside without label", &SnapHolder{Kind: HolderOutside}, nil, "SAG 3 1013: outside line → nobody (Tailgate)"},
	}
	role := SnapRole{ID: 13, Number: "1013", Name: "SAG 3"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := HolderSummary(role, tc.prev, tc.next); got != tc.want {
				t.Errorf("HolderSummary = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestHolderChanges(t *testing.T) {
	t.Parallel()
	pat := &SnapHolder{Kind: HolderExtension, Extension: "2109", Operator: "Pat Rios", Callsign: "KF4XYZ", Since: 100}
	patOtherPhone := &SnapHolder{Kind: HolderExtension, Extension: "2111", Operator: "Pat Rios", Callsign: "KF4XYZ", Since: 200}
	omar := &SnapHolder{Kind: HolderPerson, Operator: "Omar Haddad", Callsign: "KF4ABC", Since: 300}
	eocUp := &SnapHolder{Kind: HolderOutside, Label: "COUNTY EOC", State: "up"}
	eocDown := &SnapHolder{Kind: HolderOutside, Label: "COUNTY EOC", State: "down"}
	prev := []SnapRole{
		{ID: 13, Number: "1013", Name: "SAG 3", Holder: pat},
		{ID: 14, Number: "1014", Name: "SAG 4", Holder: nil},
		{ID: 15, Number: "1015", Name: "SAG 5", Holder: pat},
		{ID: 90, Number: "1090", Name: "EOC", Holder: eocUp},
		{ID: 99, Number: "1099", Name: "GONE", Holder: pat},
	}
	next := []SnapRole{
		{ID: 13, Number: "1013", Name: "SAG 3", Holder: omar},          // changed
		{ID: 14, Number: "1014", Name: "SAG 4", Holder: nil},           // still empty
		{ID: 15, Number: "1015", Name: "SAG 5", Holder: patOtherPhone}, // same person: not a change
		{ID: 90, Number: "1090", Name: "EOC", Holder: eocDown},         // link state only: not a change
		{ID: 50, Number: "1050", Name: "NEW", Holder: omar},            // new role: not a holder change
	}
	got := HolderChanges(prev, next)
	if len(got) != 1 {
		t.Fatalf("changes = %+v, want one", got)
	}
	c := got[0]
	if c.RoleID != 13 || c.RoleNumber != "1013" || c.RoleName != "SAG 3" || c.Prev != "Pat Rios" || c.Next != "Omar Haddad" ||
		c.Summary != "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)" || c.NextCallsign != "KF4ABC" {
		t.Errorf("change = %+v", c)
	}
	if len(HolderChanges(next, next)) != 0 {
		t.Error("identical role lists produced changes")
	}
	if len(HolderChanges(nil, next)) != 0 {
		t.Error("no previous list (first hello) produced changes")
	}
}

// The log lines carry only role name/number and holder names: never a
// bib number, a phone extension of a named person, or anything else.
func TestCallLogTextHasNoExtraDetail(t *testing.T) {
	t.Parallel()
	role := SnapRole{ID: 13, Number: "1013", Name: "SAG 3", Kind: "sag", Lane: "SAG", Next: "NET CTRL 1000"}
	s := HolderSummary(role, &SnapHolder{Kind: HolderExtension, Extension: "2109", Operator: "Pat Rios", Callsign: "KF4XYZ"}, nil)
	for _, bad := range []string{"2109", "KF4XYZ", "NET CTRL", "sag"} {
		if strings.Contains(s, bad) {
			t.Errorf("%q leaks %q", s, bad)
		}
	}
}

func TestCallsUpdateLocalTime(t *testing.T) {
	at := time.Date(2026, 12, 4, 14, 0, 0, 0, time.UTC)
	u := CallsUpdate{AsOf: 1764770712, AsOfAt: at}
	cases := []struct {
		name string
		u    CallsUpdate
		tg   int64
		want time.Time
	}{
		{"as_of itself", u, 1764770712, at},
		{"90 s earlier", u, 1764770622, at.Add(-90 * time.Second)},
		{"unknown time", u, 0, time.Time{}},
		{"no as_of yet", CallsUpdate{AsOfAt: at}, 1764770712, time.Time{}},
		{"no anchor", CallsUpdate{AsOf: 1764770712}, 1764770712, time.Time{}},
	}
	for _, tc := range cases {
		if got := tc.u.LocalTime(tc.tg); !got.Equal(tc.want) {
			t.Errorf("%s: LocalTime(%d) = %v, want %v", tc.name, tc.tg, got, tc.want)
		}
	}
}

func TestCallLogKey(t *testing.T) {
	a := CallLogKey("tg-ride", 1764740000, "b-1", 1764770650)
	cases := []struct {
		name string
		key  string
	}{
		{"tailgate restarted", CallLogKey("tg-ride", 1764790000, "b-1", 1764770650)},
		{"another node", CallLogKey("tg-sag", 1764740000, "b-1", 1764770650)},
		{"another call", CallLogKey("tg-ride", 1764740000, "b-2", 1764770650)},
		{"same id, later call", CallLogKey("tg-ride", 1764740000, "b-1", 1764771000)},
	}
	for _, tc := range cases {
		if tc.key == a {
			t.Errorf("%s: key %q equals the first call's", tc.name, tc.key)
		}
	}
	if a != CallLogKey("tg-ride", 1764740000, "b-1", 1764770650) {
		t.Error("the same call gave different keys")
	}
}
