package tailgate

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type eventLog struct{ events []Event }

func (l *eventLog) emit(e Event) { l.events = append(l.events, e) }
func (l *eventLog) types() []string {
	var out []string
	for _, e := range l.events {
		out = append(out, e.Type)
	}
	return out
}
func (l *eventLog) reset() { l.events = nil }

func linkedInfo() LinkInfo {
	return LinkInfo{
		Linked: true, Name: "tg-ride", Prefix: "445", Version: "0.9.0",
		Fingerprint: "0B08-0C6F", CertPin: "7C33-F311", Scopes: []string{"read", "dial"},
	}
}

func newTestMirror(t *testing.T) (*Mirror, *fakeClock, *eventLog) {
	t.Helper()
	clk := &fakeClock{now: t0}
	log := &eventLog{}
	m := NewMirror(clk.Now, log.emit)
	m.SetLinkInfo(linkedInfo())
	log.reset()
	return m, clk, log
}

func helloData(t *testing.T, snapshot string, pingMs int) json.RawMessage {
	t.Helper()
	return json.RawMessage(`{"node":"tg-ride","ping_ms":` + itoa(pingMs) + `,"snapshot":` + snapshot + `}`)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func mustApply(t *testing.T, m *Mirror, topic, data string) {
	t.Helper()
	if err := m.ApplyFrame(topic, json.RawMessage(data)); err != nil {
		t.Fatalf("ApplyFrame(%s): %v", topic, err)
	}
}

func TestMirrorStartsEmptyUntilHello(t *testing.T) {
	m, _, _ := newTestMirror(t)
	st := m.State()
	if st.Link.State != LinkConnecting || !st.Link.Linked {
		t.Errorf("link = %+v, want linked connecting", st.Link)
	}
	if st.Node != nil || st.Event != nil || st.Roles == nil || len(st.Roles) != 0 || st.Presence == nil || st.Calls == nil || st.Phones == nil {
		t.Errorf("restart state not empty: %+v", st)
	}
	if st.ReceivedAt != nil || st.Epoch != 0 {
		t.Errorf("receivedAt/epoch = %v/%d", st.ReceivedAt, st.Epoch)
	}
	if st.Link.Name != "tg-ride" || st.Link.Fingerprint != "0B08-0C6F" || st.Link.CertPin != "7C33-F311" || st.Link.Transport != "tls" || !st.Link.Encrypted {
		t.Errorf("static link view = %+v", st.Link)
	}

	un := NewMirror((&fakeClock{now: t0}).Now, nil)
	if s := un.State(); s.Link.Linked || s.Link.State != LinkUnlinked || s.Roles == nil {
		t.Errorf("unlinked mirror = %+v", s)
	}
}

func TestMirrorHelloReplacesAll(t *testing.T) {
	m, clk, log := newTestMirror(t)
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	st := m.State()
	if st.Link.State != LinkOK || st.Epoch != 1 || st.AsOf != 1764770712 || len(st.Roles) != 2 || len(st.Calls) != 1 || len(st.Phones) != 1 {
		t.Fatalf("after hello: %+v", st)
	}
	if st.ReceivedAt == nil || !st.ReceivedAt.Equal(clk.now) || st.Link.LastHelloAt == nil || st.Link.PingMs != 1000 {
		t.Errorf("hello stamps: receivedAt %v lastHello %v ping %d", st.ReceivedAt, st.Link.LastHelloAt, st.Link.PingMs)
	}
	if got := log.types(); len(got) != 1 || got[0] != EventSnapshot {
		t.Errorf("events = %v, want [tailgate_snapshot]", got)
	}
	if msg, ok := log.events[0].Data.(SnapshotMsg); !ok || msg.State.Epoch != 1 || len(msg.State.Roles) != 2 {
		t.Errorf("snapshot payload = %#v", log.events[0].Data)
	}

	// A second hello (reconnect) replaces everything, including lists that
	// are now empty, and bumps the epoch.
	clk.Advance(time.Minute)
	mustApply(t, m, TopicHello, string(helloData(t, `{"as_of":1764770800,"node":{"name":"tg-ride","prefix":"445","pbx_up":false,"started_at":1},"event":null,"roles":[],"presence":[],"calls":[],"phones":[]}`, 5000)))
	st = m.State()
	if st.Epoch != 2 || st.Event != nil || len(st.Roles) != 0 || len(st.Calls) != 0 || st.Node.PbxUp || st.Link.PingMs != 5000 {
		t.Errorf("after second hello: %+v", st)
	}
}

func TestMirrorTopics(t *testing.T) {
	tests := []struct {
		name      string
		topic     string
		data      string
		wantEvent string // "" = no event
		check     func(t *testing.T, st StateView, ev []Event)
	}{
		{"ping updates asOf only", TopicPing, `{"as_of":1764770999}`, "", func(t *testing.T, st StateView, _ []Event) {
			if st.AsOf != 1764770999 || len(st.Roles) != 2 {
				t.Errorf("asOf = %d roles %d", st.AsOf, len(st.Roles))
			}
		}},
		{"node replaces node", TopicNode, `{"node":{"name":"tg-ride","prefix":"445","pbx_up":false,"started_at":5}}`, EventLink, func(t *testing.T, st StateView, ev []Event) {
			if st.Node.PbxUp || st.Node.StartedAt != 5 {
				t.Errorf("node = %+v", st.Node)
			}
			msg := ev[0].Data.(LinkMsg)
			if msg.Node == nil || msg.Node.PbxUp || msg.Event == nil || msg.Link.State != LinkOK {
				t.Errorf("link msg = %+v", msg)
			}
		}},
		{"event null clears event", TopicEvent, `{"event":null}`, EventLink, func(t *testing.T, st StateView, ev []Event) {
			if st.Event != nil {
				t.Errorf("event = %+v", st.Event)
			}
			if ev[0].Data.(LinkMsg).Event != nil {
				t.Error("link msg still has the event")
			}
		}},
		{"event replaces event", TopicEvent, `{"event":{"id":4,"name":"Fall Ride","short":"FALL RIDE","active":true,"day":0,"days":1}}`, EventLink, func(t *testing.T, st StateView, _ []Event) {
			if st.Event == nil || st.Event.ID != 4 || st.Event.Short != "FALL RIDE" {
				t.Errorf("event = %+v", st.Event)
			}
		}},
		{"roles replace roles", TopicRoles, `{"roles":[{"id":13,"number":"1013","name":"SAG 3","kind":"sag","lane":"SAG","priority":0,"holder":null,"next":""}]}`, EventRoles, func(t *testing.T, st StateView, ev []Event) {
			if len(st.Roles) != 1 || st.Roles[0].Number != "1013" || st.Roles[0].Holder != nil {
				t.Errorf("roles = %+v", st.Roles)
			}
			msg := ev[0].Data.(RolesMsg)
			if len(msg.Roles) != 1 || msg.AsOf != 1764770712 {
				t.Errorf("roles msg = %+v", msg)
			}
		}},
		{"roles empty list", TopicRoles, `{"roles":[]}`, EventRoles, func(t *testing.T, st StateView, ev []Event) {
			if st.Roles == nil || len(st.Roles) != 0 || ev[0].Data.(RolesMsg).Roles == nil {
				t.Errorf("roles = %#v", st.Roles)
			}
		}},
		{"presence upserts by number", TopicPresence, `{"presence":[{"number":"2109","state":"offline","last_seen":1764770700,"since":1764770716},{"number":"2001","state":"online","last_seen":5,"since":4}]}`, EventPresence, func(t *testing.T, st StateView, ev []Event) {
			if len(st.Presence) != 2 {
				t.Fatalf("presence = %+v", st.Presence)
			}
			byNum := map[string]PresenceView{}
			for _, p := range st.Presence {
				byNum[p.Number] = p
			}
			if byNum["2109"].State != "offline" || byNum["2109"].Since != 1764770716 || byNum["2001"].State != "online" {
				t.Errorf("presence = %+v", st.Presence)
			}
			if msg := ev[0].Data.(PresenceMsg); len(msg.Presence) != 2 {
				t.Errorf("presence msg carries %d entries, want the 2 changed", len(msg.Presence))
			}
		}},
		{"calls replace calls", TopicCalls, `{"calls":[]}`, EventCalls, func(t *testing.T, st StateView, ev []Event) {
			if st.Calls == nil || len(st.Calls) != 0 {
				t.Errorf("calls = %#v", st.Calls)
			}
			if ev[0].Data.(CallsMsg).Calls == nil {
				t.Error("calls msg has nil list")
			}
		}},
		{"phones replace phones", TopicPhones, `{"phones":[{"number":"2102","name":"Spare","operator_callsign":"","enabled":false},{"number":"2101","name":"Maria's desk","operator_callsign":"KD4VVC","enabled":true}]}`, EventPhones, func(t *testing.T, st StateView, _ []Event) {
			if len(st.Phones) != 2 || st.Phones[0].Number != "2102" || st.Phones[0].Enabled {
				t.Errorf("phones = %+v", st.Phones)
			}
		}},
		{"link replaces link flags", TopicLink, `{"link":{"label":"NYMERIA-NCS","scopes":["read"],"transport":"plain","host_allows_plain":true,"app_allows_plain":true}}`, EventLink, func(t *testing.T, st StateView, _ []Event) {
			if len(st.Link.Scopes) != 1 || st.Link.Transport != "plain" || st.Link.Encrypted || !st.Link.HostAllowsPlain || !st.Link.AppAllowsPlain {
				t.Errorf("link = %+v", st.Link)
			}
		}},
		{"unknown topic ignored", "positions", `{"x":1}`, "", func(t *testing.T, st StateView, _ []Event) {
			if len(st.Roles) != 2 {
				t.Error("unknown topic changed the mirror")
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, clk, log := newTestMirror(t)
			mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
			log.reset()
			clk.Advance(500 * time.Millisecond)
			mustApply(t, m, tc.topic, tc.data)
			got := log.types()
			if tc.wantEvent == "" {
				if len(got) != 0 {
					t.Errorf("events = %v, want none", got)
				}
			} else if len(got) != 1 || got[0] != tc.wantEvent {
				t.Errorf("events = %v, want [%s]", got, tc.wantEvent)
			}
			st := m.State()
			if st.Link.LastFrameAt == nil || !st.Link.LastFrameAt.Equal(clk.now) {
				t.Errorf("lastFrameAt = %v, want %v", st.Link.LastFrameAt, clk.now)
			}
			tc.check(t, st, log.events)
		})
	}
}

func TestMirrorMalformedFrameLeavesStateUnchanged(t *testing.T) {
	for _, tc := range []struct{ topic, data string }{
		{TopicHello, `{"node":"x","ping_ms":"fast"}`},
		{TopicRoles, `{"roles":{"not":"a list"}}`},
		{TopicPresence, `[`},
		{TopicCalls, `{"calls":"x"}`},
		{TopicPing, `{"as_of":"later"}`},
		{TopicCallFrom, `{"ref":5}`},
		{TopicHello, `{"node":"x","ping_ms":1000}`}, // no snapshot
	} {
		m, _, log := newTestMirror(t)
		mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
		before, _ := json.Marshal(m.State())
		log.reset()
		if err := m.ApplyFrame(tc.topic, json.RawMessage(tc.data)); err == nil {
			t.Errorf("%s %s: want error", tc.topic, tc.data)
		}
		after, _ := json.Marshal(m.State())
		if string(before) != string(after) {
			t.Errorf("%s: malformed frame changed the mirror", tc.topic)
		}
		if len(log.events) != 0 {
			t.Errorf("%s: malformed frame emitted %v", tc.topic, log.types())
		}
	}
}

func TestMirrorFramesBeforeHelloAreIgnored(t *testing.T) {
	m, _, log := newTestMirror(t)
	mustApply(t, m, TopicRoles, `{"roles":[{"id":1,"number":"1","name":"A","kind":"sag","lane":"","priority":0,"holder":null,"next":""}]}`)
	if st := m.State(); len(st.Roles) != 0 || st.Link.State != LinkConnecting {
		t.Errorf("frame before hello applied: %+v", st)
	}
	if len(log.events) != 0 {
		t.Errorf("events = %v", log.types())
	}
}

func TestMirrorLinkStateTransitionsEmitLink(t *testing.T) {
	m, clk, log := newTestMirror(t)
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	log.reset()

	clk.Advance(3 * time.Second)
	m.Tick(clk.now)
	if got := log.types(); len(got) != 1 || got[0] != EventLink || log.events[0].Data.(LinkMsg).Link.State != LinkReconnecting {
		t.Fatalf("events after 3s = %v", got)
	}
	m.Tick(clk.now) // no change, no event
	if len(log.events) != 1 {
		t.Errorf("unchanged tick emitted: %v", log.types())
	}
	// A ping returns to ok and says so.
	mustApply(t, m, TopicPing, `{"as_of":1764770720}`)
	if got := log.types(); len(got) != 2 || got[1] != EventLink || log.events[1].Data.(LinkMsg).Link.State != LinkOK {
		t.Errorf("events after ping = %v", got)
	}
	// Down keeps the last data (as-of), it does not empty the mirror.
	clk.Advance(10 * time.Second)
	m.Tick(clk.now)
	st := m.State()
	if st.Link.State != LinkDown || len(st.Roles) != 2 {
		t.Errorf("down state = %q roles %d", st.Link.State, len(st.Roles))
	}
	// The same stream resumes after a stall: the next in-sequence frame
	// brings the link back to ok and says so.
	log.reset()
	clk.Advance(time.Second)
	mustApply(t, m, TopicPing, `{"as_of":1764770760}`)
	if got := log.types(); len(got) != 1 || got[0] != EventLink || log.events[0].Data.(LinkMsg).Link.State != LinkOK {
		t.Errorf("events after frame following down = %v", got)
	}
}

func TestMirrorCallFromGoesToHandler(t *testing.T) {
	m, _, log := newTestMirror(t)
	var got []CallFrom
	m.SetCallFromHandler(func(c CallFrom) { got = append(got, c) })
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	log.reset()
	mustApply(t, m, TopicCallFrom, `{"ref":"n-7f3a","state":"bridged","call_id":"b-9"}`)
	if len(got) != 1 || got[0].Ref != "n-7f3a" || got[0].CallID != "b-9" {
		t.Errorf("callfrom handler got %+v", got)
	}
	if len(log.events) != 0 {
		t.Errorf("callfrom broadcast %v; it must only reach the dialler", log.types())
	}
}

func TestMirrorLinkFlagsHandler(t *testing.T) {
	m, _, _ := newTestMirror(t)
	var got []SnapLink
	m.SetLinkFlagsHandler(func(l SnapLink) { got = append(got, l) })
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	mustApply(t, m, TopicLink, `{"link":{"label":"NYMERIA-NCS","scopes":["read"],"transport":"tls","host_allows_plain":true,"app_allows_plain":false}}`)
	if len(got) != 2 || len(got[1].Scopes) != 1 || !got[1].HostAllowsPlain {
		t.Errorf("link flags = %+v", got)
	}
}

// TestMirrorIgnoresUnknownScopes: a scope word Nymeria doesn't know, in the
// hello snapshot's link or a link frame, is ignored (apps.md §3.2 at
// ca66b76), never an error that drops the stream. What Nymeria shows and
// persists is the scopes it knows.
func TestMirrorIgnoresUnknownScopes(t *testing.T) {
	m, _, _ := newTestMirror(t)
	var got []SnapLink
	m.SetLinkFlagsHandler(func(l SnapLink) { got = append(got, l) })
	snap := `{"as_of":1764770712,"link":{"label":"NYMERIA-NCS","scopes":["read","dial","radio_relay"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false},` +
		`"node":{"name":"tg-ride","prefix":"445","pbx_up":true,"started_at":1764740000},"event":null,"roles":[],"presence":[],"calls":[],"phones":[]}`
	mustApply(t, m, TopicHello, string(helloData(t, snap, 1000)))
	if s := strings.Join(m.State().Link.Scopes, ","); s != "read,dial" {
		t.Errorf("hello: scopes = %s, want read,dial", s)
	}
	for _, frame := range []string{
		`{"link":{"label":"NYMERIA-NCS","scopes":["read","positions","dial","join","future_thing"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false}}`,
		`{"link":{"label":"NYMERIA-NCS","scopes":["read","Not A Scope"],"transport":"tls","host_allows_plain":false,"app_allows_plain":false}}`,
	} {
		if err := m.ApplyFrame(TopicLink, json.RawMessage(frame)); err != nil {
			t.Errorf("link frame %s: %v", frame, err)
		}
	}
	if s := strings.Join(m.State().Link.Scopes, ","); s != "read" {
		t.Errorf("after link frames: scopes = %s, want read", s)
	}
	if len(got) != 3 || strings.Join(got[0].Scopes, ",") != "read,dial" ||
		strings.Join(got[1].Scopes, ",") != "read,positions,dial,join" || strings.Join(got[2].Scopes, ",") != "read" {
		t.Errorf("link flags handler got %+v", got)
	}
}

func TestMirrorResetAndUnlink(t *testing.T) {
	m, _, log := newTestMirror(t)
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	log.reset()
	m.Reset()
	st := m.State()
	if st.Link.State != LinkConnecting || len(st.Roles) != 0 || st.Node != nil || st.ReceivedAt != nil {
		t.Errorf("after reset: %+v", st)
	}
	if got := log.types(); len(got) != 1 || got[0] != EventSnapshot {
		t.Errorf("reset events = %v", got)
	}
	log.reset()
	m.SetLinkInfo(LinkInfo{})
	st = m.State()
	if st.Link.Linked || st.Link.State != LinkUnlinked || st.Link.Name != "" || len(st.Roles) != 0 {
		t.Errorf("after unlink: %+v", st.Link)
	}
	if got := log.types(); len(got) != 1 || got[0] != EventSnapshot {
		t.Errorf("unlink events = %v", got)
	}
}

func TestMirrorRevokeAndStop(t *testing.T) {
	m, _, log := newTestMirror(t)
	mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
	log.reset()
	m.Revoke()
	if st := m.State(); st.Link.State != LinkRevoked {
		t.Errorf("state = %q", st.Link.State)
	}
	m.Stop("cert_changed")
	st := m.State()
	if st.Link.State != LinkStopped || st.Link.StopReason != "cert_changed" {
		t.Errorf("link = %+v", st.Link)
	}
	if got := log.types(); len(got) != 2 || got[0] != EventLink || got[1] != EventLink {
		t.Errorf("events = %v", got)
	}
	// A stored stop reason comes up stopped after a restart.
	m2 := NewMirror((&fakeClock{now: t0}).Now, nil)
	info := linkedInfo()
	info.StopReason = "cert_changed"
	m2.SetLinkInfo(info)
	if st := m2.State(); st.Link.State != LinkStopped || st.Link.StopReason != "cert_changed" {
		t.Errorf("restart with stop reason = %+v", st.Link)
	}
}

func TestMirrorVectorStream(t *testing.T) {
	m, _, log := newTestMirror(t)
	var cf []CallFrom
	m.SetCallFromHandler(func(c CallFrom) { cf = append(cf, c) })
	var flags []SnapLink
	m.SetLinkFlagsHandler(func(l SnapLink) { flags = append(flags, l) })
	for _, f := range loadVectorFrames(t) {
		if err := m.ApplyFrame(f.Topic, f.Data); err != nil {
			t.Fatalf("frame %d %s: %v", f.Seq, f.Topic, err)
		}
	}
	st := m.State()
	if st.AsOf != 1764770717 || st.Link.State != LinkOK || st.Link.PingMs != 5000 {
		t.Errorf("state = asOf %d %q ping %d", st.AsOf, st.Link.State, st.Link.PingMs)
	}
	if len(st.Presence) != 1 || st.Presence[0].State != "offline" {
		t.Errorf("presence = %+v", st.Presence)
	}
	if len(cf) != 1 || cf[0].State != "ringing_caller" {
		t.Errorf("callfrom = %+v", cf)
	}
	if got := log.types(); len(got) != 2 || got[0] != EventSnapshot || got[1] != EventPresence {
		t.Errorf("events = %v", got)
	}
	// The bebb90f hello snapshot carries the link (apps.md §7.1).
	if len(flags) != 1 || flags[0].Label != "NYMERIA-NCS" || flags[0].Transport != TransportTLS ||
		len(flags[0].Scopes) != 2 || flags[0].Scopes[0] != "read" || flags[0].Scopes[1] != "dial" ||
		flags[0].HostAllowsPlain || flags[0].AppAllowsPlain {
		t.Errorf("link flags handler got %+v, want the vector hello's link once", flags)
	}
	if len(st.Link.Scopes) != 2 || st.Link.Scopes[1] != "dial" || st.Link.HostAllowsPlain || st.Link.AppAllowsPlain {
		t.Errorf("link view = %+v", st.Link)
	}
}

func TestMirrorSetLinkInfoSameLink(t *testing.T) {
	tests := []struct {
		name   string
		hello  bool // before a hello the stored flags are what browsers see
		change func(*LinkInfo)
		want   []string
		check  func(t *testing.T, st StateView)
	}{
		{"nothing changed", true, func(*LinkInfo) {}, nil, nil},
		{"name changed", true, func(i *LinkInfo) { i.Name = "tg-ride-2" }, []string{EventLink}, func(t *testing.T, st StateView) {
			if st.Link.Name != "tg-ride-2" {
				t.Errorf("name = %q", st.Link.Name)
			}
		}},
		{"scopes changed", false, func(i *LinkInfo) { i.Scopes = []string{"read"} }, []string{EventLink}, func(t *testing.T, st StateView) {
			if len(st.Link.Scopes) != 1 {
				t.Errorf("scopes = %v", st.Link.Scopes)
			}
		}},
		{"plain flags changed", false, func(i *LinkInfo) { i.AppAllowsPlain = true }, []string{EventLink}, func(t *testing.T, st StateView) {
			if !st.Link.AppAllowsPlain {
				t.Errorf("appAllowsPlain not shown: %+v", st.Link)
			}
		}},
		{"stop reason set", true, func(i *LinkInfo) { i.StopReason = "cert_changed" }, []string{EventLink}, func(t *testing.T, st StateView) {
			if st.Link.State != LinkStopped || st.Link.StopReason != "cert_changed" {
				t.Errorf("link = %+v", st.Link)
			}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m, _, log := newTestMirror(t)
			if tc.hello {
				mustApply(t, m, TopicHello, string(helloData(t, fullSnapshot, 1000)))
			}
			log.reset()
			info := linkedInfo()
			tc.change(&info)
			m.SetLinkInfo(info)
			got := log.types()
			if len(got) != len(tc.want) {
				t.Fatalf("events = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("events = %v, want %v", got, tc.want)
				}
			}
			st := m.State()
			if tc.hello && len(st.Roles) == 0 {
				t.Errorf("same link must keep the mirror")
			}
			if tc.check != nil {
				tc.check(t, st)
			}
		})
	}
}

// A round trip belongs to the link it was measured on: a new peer, an
// unlink or a restart must not show an old one as current.
func TestMirrorRTTClearedWithLink(t *testing.T) {
	other := linkedInfo()
	other.Fingerprint = "FFFF-0000"
	cases := []struct {
		name   string
		change func(m *Mirror)
		want   int
	}{
		{"same link keeps it", func(m *Mirror) { info := linkedInfo(); info.Name = "renamed"; m.SetLinkInfo(info) }, 14},
		{"reset clears it", func(m *Mirror) { m.Reset() }, 0},
		{"unlink clears it", func(m *Mirror) { m.SetLinkInfo(LinkInfo{}) }, 0},
		{"new peer clears it", func(m *Mirror) { m.SetLinkInfo(LinkInfo{}); m.SetLinkInfo(other) }, 0},
		{"changed peer clears it", func(m *Mirror) { m.SetLinkInfo(other) }, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, _, _ := newTestMirror(t)
			m.SetRTT(14)
			if got := m.State().Link.RttMs; got != 14 {
				t.Fatalf("rtt before = %d", got)
			}
			tc.change(m)
			if got := m.State().Link.RttMs; got != tc.want {
				t.Errorf("rtt after = %d, want %d", got, tc.want)
			}
		})
	}
}
