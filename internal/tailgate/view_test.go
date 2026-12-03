package tailgate

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/narvel/nymeria/internal/store"
)

const fullSnapshot = `{"as_of":1764770712,
 "link":{"label":"NYMERIA-NCS","scopes":["read","dial"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false},
 "node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1764740000},
 "event":{"id":3,"name":"Spring Ride 2026","short":"SPRING RIDE","active":true,"day":1,"days":2},
 "roles":[{"id":12,"number":"1012","name":"SAG 2","kind":"sag","lane":"SAG","priority":1,
   "holder":{"kind":"extension","extension":"2109","operator":"Rosa Diaz","callsign":"KF4XYZ","licensed":true,"since":1764760000},
   "next":"NET CTRL 1000"},
  {"id":90,"number":"1090","name":"EOC","kind":"outside_line","lane":"","priority":0,
   "holder":{"kind":"outside","label":"COUNTY EOC","state":"up","since":1764760001},"next":""}],
 "presence":[{"number":"2109","state":"online","last_seen":1764770700,"since":1764760100}],
 "calls":[{"id":"b-1","parties":[{"number":"2101","role":"NET CTRL","role_number":"1000","state":"up"}],"started_at":1764770650}],
 "phones":[{"number":"2101","name":"Maria's desk","operator_callsign":"KD4VVC","enabled":true}]}`

func TestViewFromWireMapsEveryField(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(fullSnapshot), &s); err != nil {
		t.Fatal(err)
	}
	v := ViewFromWire(&s)
	if v.AsOf != 1764770712 {
		t.Errorf("asOf = %d", v.AsOf)
	}
	if v.Node == nil || v.Node.Name != "tg-ride" || v.Node.Prefix != "445" || !v.Node.PbxUp || v.Node.StartedAt != 1764740000 {
		t.Errorf("node = %+v", v.Node)
	}
	if v.Event == nil || v.Event.ID != 3 || v.Event.Name != "Spring Ride 2026" || v.Event.Short != "SPRING RIDE" || !v.Event.Active || v.Event.Day != 1 || v.Event.Days != 2 {
		t.Errorf("event = %+v", v.Event)
	}
	r := v.Roles[0]
	if r.ID != 12 || r.Number != "1012" || r.Name != "SAG 2" || r.Kind != "sag" || r.Lane != "SAG" || r.Priority != 1 || r.Next != "NET CTRL 1000" {
		t.Errorf("role = %+v", r)
	}
	if h := r.Holder; h == nil || h.Kind != "extension" || h.Extension != "2109" || h.Operator != "Rosa Diaz" || h.Callsign != "KF4XYZ" || !h.Licensed || h.Since != 1764760000 {
		t.Errorf("holder = %+v", r.Holder)
	}
	if h := v.Roles[1].Holder; h == nil || h.Kind != "outside" || h.Label != "COUNTY EOC" || h.State != "up" {
		t.Errorf("outside holder = %+v", h)
	}
	if p := v.Presence[0]; p.Number != "2109" || p.State != "online" || p.LastSeen != 1764770700 || p.Since != 1764760100 {
		t.Errorf("presence = %+v", p)
	}
	c := v.Calls[0]
	if c.ID != "b-1" || c.StartedAt != 1764770650 || len(c.Parties) != 1 {
		t.Fatalf("call = %+v", c)
	}
	if p := c.Parties[0]; p.Number != "2101" || p.Role != "NET CTRL" || p.RoleNumber != "1000" || p.State != "up" {
		t.Errorf("party = %+v", p)
	}
	if p := v.Phones[0]; p.Number != "2101" || p.Name != "Maria's desk" || p.OperatorCallsign != "KD4VVC" || !p.Enabled {
		t.Errorf("phone = %+v", p)
	}
}

func TestViewJSONIsCamelCaseWithoutNulls(t *testing.T) {
	var s Snapshot
	if err := json.Unmarshal([]byte(fullSnapshot), &s); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(ViewFromWire(&s))
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	for _, key := range []string{`"pbxUp"`, `"startedAt"`, `"operatorCallsign"`, `"roleNumber"`, `"lastSeen"`, `"asOf"`, `"link"`} {
		if !strings.Contains(js, key) {
			t.Errorf("view JSON lacks %s: %s", key, js)
		}
	}
	for _, snake := range []string{"pbx_up", "operator_callsign", "role_number", "last_seen", "as_of", "started_at"} {
		if strings.Contains(js, snake) {
			t.Errorf("view JSON has snake_case %s", snake)
		}
	}

	// Empty and absent lists marshal as [] (a null freezes derived stores).
	var empty Snapshot
	if err := json.Unmarshal([]byte(`{"as_of":1,"node":null,"event":null,"roles":null,"calls":[{"id":"x","parties":null,"started_at":0}]}`), &empty); err != nil {
		t.Fatal(err)
	}
	b, _ = json.Marshal(ViewFromWire(&empty))
	if nulls := jsonNullArrays(t, b); len(nulls) > 0 {
		t.Errorf("null arrays at %v in %s", nulls, b)
	}
	b, _ = json.Marshal(StateView{}.normalized())
	if nulls := jsonNullArrays(t, b); len(nulls) > 0 {
		t.Errorf("zero StateView null arrays at %v in %s", nulls, b)
	}
}

// jsonNullArrays returns the paths of keys whose value is null where a list
// is expected (any key named in listKeys).
func jsonNullArrays(t *testing.T, b []byte) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	listKeys := map[string]bool{"roles": true, "presence": true, "calls": true, "phones": true, "parties": true, "scopes": true}
	var out []string
	var walk func(path string, x any)
	walk = func(path string, x any) {
		switch x := x.(type) {
		case map[string]any:
			for k, val := range x {
				if val == nil && listKeys[k] {
					out = append(out, path+"."+k)
				}
				walk(path+"."+k, val)
			}
		case []any:
			for _, val := range x {
				walk(path+"[]", val)
			}
		}
	}
	walk("", v)
	return out
}

func TestNetView(t *testing.T) {
	onAir := &EventView{ID: 3, Name: "Spring Ride 2026", Short: "SPRING RIDE", Active: true, Day: 1, Days: 2}
	offAir := &EventView{ID: 3, Name: "Spring Ride 2026", Short: "SPRING RIDE", Active: false}
	roles := []RoleView{{ID: 12, Number: "1012", Name: "SAG 2"}, {ID: 13, Number: "1013", Name: "SAG 3"}}
	linkTo := func(id int64) *store.TailgateNetLink {
		return &store.TailgateNetLink{NetID: "n1", EventID: id, EventName: "x", EventShort: "X", LinkedBy: "Maria", LinkedAt: t0}
	}
	matched := []store.TailgateAssociation{{ID: "a1", NetID: "n1", RoleID: 12, RoleNumber: "1012", RoleName: "SAG 2", TargetKind: store.TailgateTargetTactical, TargetRef: "SAG 2"}}
	cases := []struct {
		name          string
		state         StateView
		netLink       *store.TailgateNetLink
		assocs        []store.TailgateAssociation
		wantOnAir     bool
		wantUnmatched []string
	}{
		{"unlinked app", StateView{Link: LinkView{State: LinkUnlinked}}, nil, nil, false, nil},
		{"on air, net not linked", StateView{Link: LinkView{Linked: true, State: LinkOK}, Event: onAir, Roles: roles}, nil, nil, true, nil},
		{"on air, linked, one matched", StateView{Link: LinkView{Linked: true, State: LinkOK}, Event: onAir, Roles: roles}, linkTo(3), matched, true, []string{"1013"}},
		{"on air, linked to another event", StateView{Link: LinkView{Linked: true, State: LinkOK}, Event: onAir, Roles: roles}, linkTo(9), matched, true, nil},
		{"off air", StateView{Link: LinkView{Linked: true, State: LinkOK}, Event: offAir, Roles: roles}, linkTo(3), nil, false, nil},
		{"down keeps what was heard", StateView{Link: LinkView{Linked: true, State: LinkDown}, Event: onAir, Roles: roles}, linkTo(3), nil, true, []string{"1012", "1013"}},
		{"outside lines are never matched to a station", StateView{Link: LinkView{Linked: true, State: LinkOK}, Event: onAir,
			Roles: append([]RoleView{{ID: 50, Number: "1050", Name: "COUNTY", Kind: "outside_line"}}, roles...)}, linkTo(3), matched, true, []string{"1013"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := NetView(tc.state, "http://tg:8470/", tc.netLink, tc.assocs)
			if (v.OnAir != nil) != tc.wantOnAir {
				t.Errorf("onAir = %+v, want on air %v", v.OnAir, tc.wantOnAir)
			}
			if v.Linked != tc.state.Link.Linked || v.LinkState != tc.state.Link.State {
				t.Errorf("linked/state = %v/%q", v.Linked, v.LinkState)
			}
			if v.Associations == nil || v.UnmatchedRoles == nil {
				t.Fatal("nil slices")
			}
			var got []string
			for _, r := range v.UnmatchedRoles {
				got = append(got, r.Number)
			}
			if strings.Join(got, ",") != strings.Join(tc.wantUnmatched, ",") {
				t.Errorf("unmatched = %v, want %v", got, tc.wantUnmatched)
			}
			if !tc.state.Link.Linked && v.BoardURL != "" {
				t.Errorf("boardUrl while unlinked = %q", v.BoardURL)
			}
			if v.EventLink != tc.netLink {
				t.Errorf("eventLink = %+v", v.EventLink)
			}
		})
	}
}
