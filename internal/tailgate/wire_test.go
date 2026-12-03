package tailgate

import (
	"encoding/json"
	"os"
	"testing"
)

type roleStatusCases struct {
	NotUpAfter int `json:"not_up_after"`
	Cases      []struct {
		Name       string          `json:"name"`
		RoleNumber string          `json:"role_number"`
		Snapshot   json.RawMessage `json:"snapshot"`
		Expect     struct {
			Key  string `json:"key"`
			Word string `json:"word"`
		} `json:"expect"`
	} `json:"cases"`
}

func loadRoleStatusCases(t *testing.T) roleStatusCases {
	t.Helper()
	b, err := os.ReadFile("testdata/role_status_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var c roleStatusCases
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Cases) == 0 {
		t.Fatal("no cases")
	}
	return c
}

type signVectorFrames struct {
	Stream struct {
		StreamReqMAC string `json:"stream_req_mac"`
		Frames       []struct {
			Line  string          `json:"line"`
			Topic string          `json:"topic"`
			Seq   int64           `json:"seq"`
			Data  json.RawMessage `json:"data"`
		} `json:"frames"`
	} `json:"stream"`
}

// frameData cuts the topic and data out of a vector frame line.
type vectorFrame struct {
	Seq   int64           `json:"seq"`
	Topic string          `json:"topic"`
	Data  json.RawMessage `json:"data"`
	MAC   string          `json:"mac"`
}

func loadVectorFrames(t *testing.T) []vectorFrame {
	t.Helper()
	b, err := os.ReadFile("testdata/sign_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v signVectorFrames
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	var out []vectorFrame
	for _, f := range v.Stream.Frames {
		var vf vectorFrame
		if err := json.Unmarshal([]byte(f.Line), &vf); err != nil {
			t.Fatalf("frame line %q: %v", f.Line, err)
		}
		out = append(out, vf)
	}
	if len(out) == 0 {
		t.Fatal("no frames")
	}
	return out
}

func TestSnapshotDecodesEveryStatusCase(t *testing.T) {
	c := loadRoleStatusCases(t)
	for _, tc := range c.Cases {
		t.Run(tc.Name, func(t *testing.T) {
			var s Snapshot
			if err := json.Unmarshal(tc.Snapshot, &s); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if s.AsOf == 0 || s.Node == nil {
				t.Errorf("as_of/node missing: %+v", s)
			}
			found := false
			for _, r := range s.Roles {
				if r.Number == tc.RoleNumber {
					found = true
				}
			}
			if !found {
				t.Errorf("role %s not decoded", tc.RoleNumber)
			}
		})
	}
}

func TestHelloFrameDecodes(t *testing.T) {
	frames := loadVectorFrames(t)
	if frames[0].Topic != TopicHello {
		t.Fatalf("first frame topic = %q", frames[0].Topic)
	}
	var h Hello
	if err := json.Unmarshal(frames[0].Data, &h); err != nil {
		t.Fatalf("decode hello: %v", err)
	}
	if h.Node != "tg-ride" || h.PingMs != 5000 || h.Snapshot.AsOf != 1764770712 {
		t.Errorf("hello = %+v", h)
	}
	if h.Snapshot.Node == nil || !h.Snapshot.Node.PbxUp || h.Snapshot.Node.StartedAt != 1764740000 || h.Snapshot.Node.Prefix != "445" {
		t.Errorf("hello node = %+v", h.Snapshot.Node)
	}
	if h.Snapshot.Event != nil {
		t.Errorf("event = %+v, want nil", h.Snapshot.Event)
	}
}

func TestSnapshotHolderKinds(t *testing.T) {
	raw := `{"as_of":5,"unknown_top":{"x":1},
	 "link":{"label":"NYMERIA-NCS","scopes":["read","dial"],"transport":"tls","host_allows_plain":false,"app_allows_plain":true,"later":1},
	 "node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1},
	 "event":{"id":3,"name":"Spring Ride 2026","short":"SPRING RIDE","active":true,"day":1,"days":2},
	 "roles":[
	  {"id":1,"number":"1000","name":"NET CTRL","kind":"net_control","lane":"","priority":1,"holder":null,"next":""},
	  {"id":2,"number":"1012","name":"SAG 2","kind":"sag","lane":"SAG","priority":0,
	   "holder":{"kind":"extension","extension":"2109","operator":"Rosa Diaz","callsign":"KF4XYZ","licensed":true,"since":7},"next":"NET CTRL 1000"},
	  {"id":3,"number":"1013","name":"SAG 3","kind":"sag","lane":"SAG","priority":0,
	   "holder":{"kind":"person","extension":"","operator":"Ken Ito","callsign":"KF4ABC","licensed":true,"since":8},"next":""},
	  {"id":4,"number":"1090","name":"EOC","kind":"outside_line","lane":"","priority":0,
	   "holder":{"kind":"outside","label":"COUNTY EOC","state":"down","since":9},"next":""}],
	 "presence":[{"number":"2109","state":"online","last_seen":4,"since":3}],
	 "calls":[{"id":"b-1","parties":[{"number":"2101","role":"NET CTRL","role_number":"1000","state":"up"}],"started_at":2}],
	 "phones":[{"number":"2101","name":"Maria's desk","operator_callsign":"KD4VVC","enabled":true}]}`
	var s Snapshot
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if s.Link == nil || s.Link.Label != "NYMERIA-NCS" || s.Link.Transport != "tls" || !s.Link.AppAllowsPlain || len(s.Link.Scopes) != 2 {
		t.Errorf("link = %+v", s.Link)
	}
	if s.Event == nil || s.Event.Short != "SPRING RIDE" || s.Event.Day != 1 || s.Event.Days != 2 || !s.Event.Active {
		t.Errorf("event = %+v", s.Event)
	}
	if s.Roles[0].Holder != nil {
		t.Errorf("null holder decoded as %+v", s.Roles[0].Holder)
	}
	if h := s.Roles[1].Holder; h == nil || h.Kind != HolderExtension || h.Extension != "2109" || h.Operator != "Rosa Diaz" || h.Callsign != "KF4XYZ" || !h.Licensed || h.Since != 7 {
		t.Errorf("extension holder = %+v", h)
	}
	if h := s.Roles[2].Holder; h == nil || h.Kind != HolderPerson || h.Extension != "" {
		t.Errorf("person holder = %+v", h)
	}
	if h := s.Roles[3].Holder; h == nil || h.Kind != HolderOutside || h.Label != "COUNTY EOC" || h.State != "down" || h.Since != 9 {
		t.Errorf("outside holder = %+v", h)
	}
	if p := s.Presence[0]; p.Number != "2109" || p.State != "online" || p.LastSeen != 4 || p.Since != 3 {
		t.Errorf("presence = %+v", p)
	}
	if c := s.Calls[0]; c.ID != "b-1" || c.StartedAt != 2 || c.Parties[0].RoleNumber != "1000" || c.Parties[0].Role != "NET CTRL" || c.Parties[0].State != "up" {
		t.Errorf("call = %+v", c)
	}
	if p := s.Phones[0]; p.OperatorCallsign != "KD4VVC" || !p.Enabled || p.Name != "Maria's desk" {
		t.Errorf("phone = %+v", p)
	}
}

func TestCallFromDecodes(t *testing.T) {
	var c CallFrom
	if err := json.Unmarshal([]byte(`{"ref":"n-7f3a","state":"bridged","call_id":"b-9"}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Ref != "n-7f3a" || c.State != "bridged" || c.CallID != "b-9" {
		t.Errorf("callfrom = %+v", c)
	}
	if err := json.Unmarshal([]byte(`{"ref":"n-1","state":"failed","error":"busy"}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.Error != "busy" {
		t.Errorf("error = %q", c.Error)
	}
}
