package tailgate

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Mirror holds Nymeria's copy of Tailgate's live state. A stream applies
// verified frames to it (it implements FrameSink); readers get a StateView.
// Events are collected under the lock and emitted after it is released, so
// emit may call State(). sendMu is taken before mu and held until the
// events are emitted, so events leave in the order their state changes
// happened (a Tick and a frame racing can't swap reconnecting and ok).
// Lock order: sendMu, then mu; emit must not call a method that takes
// sendMu.
//
// After a restart the mirror is empty until the first hello: Nymeria never
// shows stale chips from before it started.
type Mirror struct {
	clock Clock
	emit  func(Event)

	sendMu sync.Mutex

	mu         sync.Mutex
	info       LinkInfo
	ls         *LinkState
	helloSeen  bool
	snap       Snapshot // lists kept non-nil
	receivedAt *time.Time
	epoch      int
	live       bool // a stream's hello arrived and that stream is still open
	rttMs      int
	notice     string
	onCallFrom func(CallFrom)
	onLink     func(SnapLink)
	onHello    func(epoch int)
}

// NewMirror returns an unlinked, empty mirror. emit may be nil.
func NewMirror(clock Clock, emit func(Event)) *Mirror {
	if clock == nil {
		clock = time.Now
	}
	m := &Mirror{clock: clock, emit: emit}
	m.ls = NewLinkState(clock(), false, 1000)
	m.clearLocked()
	return m
}

func (m *Mirror) clearLocked() {
	m.helloSeen = false
	m.live = false
	m.snap = Snapshot{Roles: []SnapRole{}, Presence: []SnapPresence{}, Calls: []SnapCall{}, Phones: []SnapPhone{}}
	m.receivedAt = nil
	m.rttMs = 0 // a round trip belongs to the link it was measured on
}

// SetCallFromHandler routes callfrom frames (they are never broadcast).
func (m *Mirror) SetCallFromHandler(f func(CallFrom)) {
	m.mu.Lock()
	m.onCallFrom = f
	m.mu.Unlock()
}

// SetHelloHandler is told the new epoch after every hello (a fresh stream:
// anything in flight on the old one is not replayed).
func (m *Mirror) SetHelloHandler(f func(epoch int)) {
	m.mu.Lock()
	m.onHello = f
	m.mu.Unlock()
}

// SetLinkFlagsHandler is told the link facts from every hello snapshot and
// link frame (scopes, plain switches), so they can be persisted.
func (m *Mirror) SetLinkFlagsHandler(f func(SnapLink)) {
	m.mu.Lock()
	m.onLink = f
	m.mu.Unlock()
}

func (m *Mirror) defaultPingLocked() int {
	if transportFor(m.info.HostAllowsPlain, m.info.AppAllowsPlain) == TransportPlain {
		return 5000
	}
	return 1000
}

// SetLinkInfo sets the static link facts from the stored row. When the
// link appears, goes away or changes peer, the mirror is emptied and
// restarts (connecting or unlinked); a stored stop reason comes up
// stopped.
func (m *Mirror) SetLinkInfo(info LinkInfo) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	changed := info.Linked != m.info.Linked || info.Fingerprint != m.info.Fingerprint || info.CertPin != m.info.CertPin
	visible := !sameLinkInfo(info, m.info)
	newStop := info.StopReason != "" && info.StopReason != m.info.StopReason
	m.info = info
	m.info.Scopes = append([]string{}, info.Scopes...)
	var evs []Event
	switch {
	case changed:
		m.clearLocked()
		m.ls.Reset(m.clock(), info.Linked, m.defaultPingLocked())
		if info.StopReason != "" {
			m.ls.Stop(m.clock(), info.StopReason)
		}
		evs = append(evs, Event{Type: EventSnapshot, Data: SnapshotMsg{State: m.stateLocked()}})
	case visible:
		// Same peer: keep the mirror, tell browsers what changed.
		if newStop {
			m.ls.Stop(m.clock(), info.StopReason)
		}
		evs = append(evs, m.linkEventLocked())
	}
	m.mu.Unlock()
	m.send(evs)
}

// sameLinkInfo reports whether two LinkInfo values show the same thing.
func sameLinkInfo(a, b LinkInfo) bool {
	if a.Linked != b.Linked || a.Name != b.Name || a.Prefix != b.Prefix || a.Version != b.Version ||
		a.Fingerprint != b.Fingerprint || a.CertPin != b.CertPin || a.HostAllowsPlain != b.HostAllowsPlain ||
		a.AppAllowsPlain != b.AppAllowsPlain || a.StopReason != b.StopReason || len(a.Scopes) != len(b.Scopes) {
		return false
	}
	for i := range a.Scopes {
		if a.Scopes[i] != b.Scopes[i] {
			return false
		}
	}
	return true
}

// Reset empties the mirror and restarts the link state (a new link, or
// "Check now" after a stop).
func (m *Mirror) Reset() {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	m.clearLocked()
	m.info.StopReason = ""
	m.ls.Reset(m.clock(), m.info.Linked, m.defaultPingLocked())
	evs := []Event{{Type: EventSnapshot, Data: SnapshotMsg{State: m.stateLocked()}}}
	m.mu.Unlock()
	m.send(evs)
}

// Revoke marks an unsigned 410: a warning, nothing is deleted.
func (m *Mirror) Revoke() { m.setState(func(now time.Time) { m.ls.Revoke(now) }) }

// Stop marks that Nymeria stopped using the link (e.g. "cert_changed").
func (m *Mirror) Stop(reason string) {
	m.setState(func(now time.Time) {
		m.ls.Stop(now, reason)
		m.info.StopReason = reason
	})
}

// SetRTT records the last measured round trip (opening the stream, or
// Check now) and tells browsers. It is cleared with the mirror.
func (m *Mirror) SetRTT(ms int) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	m.rttMs = ms
	var evs []Event
	if m.info.Linked {
		evs = append(evs, m.linkEventLocked())
	}
	m.mu.Unlock()
	m.send(evs)
}

// SetSnapLinkFlags applies flags Tailgate answered outside the stream
// (POST /app/transport) to the link as last reported, so the view doesn't
// show the old transport until the next link frame or hello.
func (m *Mirror) SetSnapLinkFlags(scopes []string, hostAllowsPlain, appAllowsPlain bool) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	var evs []Event
	if l := m.snap.Link; l != nil {
		c := *l
		c.Scopes = append([]string{}, scopes...)
		c.HostAllowsPlain, c.AppAllowsPlain = hostAllowsPlain, appAllowsPlain
		c.Transport = transportFor(hostAllowsPlain, appAllowsPlain)
		m.snap.Link = &c
		evs = append(evs, m.linkEventLocked())
	}
	m.mu.Unlock()
	m.send(evs)
}

func (m *Mirror) setState(f func(now time.Time)) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	prev := m.ls.State()
	f(m.clock())
	var evs []Event
	if m.ls.State() != prev {
		evs = append(evs, m.linkEventLocked())
	}
	m.mu.Unlock()
	m.send(evs)
}

// Tick advances the link state machine; a transition emits tailgate_link.
func (m *Mirror) Tick(now time.Time) {
	m.sendMu.Lock()
	defer m.sendMu.Unlock()
	m.mu.Lock()
	var evs []Event
	if m.ls.Tick(now) {
		evs = append(evs, m.linkEventLocked())
	}
	m.mu.Unlock()
	m.send(evs)
}

// StreamOpened is called when a stream's response verified.
func (m *Mirror) StreamOpened(pingMs int) {}

// StreamClosed is called when a stream ends. Liveness is judged by the
// clock (Tick), not by the close, so a quick reconnect shows nothing; the
// close only marks that the next hello starts a new epoch for dials.
func (m *Mirror) StreamClosed(err error) {
	m.mu.Lock()
	m.live = false
	m.mu.Unlock()
}

// ApplyFrame applies one verified frame. A malformed frame returns an error
// (the stream can't be trusted: reconnect) and changes nothing. Frames
// before the stream's hello are ignored.
func (m *Mirror) ApplyFrame(topic string, data json.RawMessage) error {
	m.sendMu.Lock()
	m.mu.Lock()
	evs, after, err := m.applyLocked(topic, data)
	m.mu.Unlock()
	if err != nil {
		m.sendMu.Unlock()
		return err
	}
	m.send(evs)
	m.sendMu.Unlock()
	if after != nil {
		after()
	}
	return nil
}

func decodeFrame(topic string, data json.RawMessage, v any) error {
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("tailgate: bad %s frame: %w", topic, err)
	}
	return nil
}

func (m *Mirror) applyLocked(topic string, data json.RawMessage) ([]Event, func(), error) {
	now := m.clock()
	if !m.info.Linked {
		return nil, nil, nil
	}
	if topic == TopicHello {
		var h Hello
		if err := decodeFrame(topic, data, &h); err != nil {
			return nil, nil, err
		}
		if h.Snapshot == nil {
			return nil, nil, fmt.Errorf("tailgate: hello without a snapshot")
		}
		m.snap = normalizeSnapshot(*h.Snapshot)
		m.helloSeen = true
		t := now
		m.receivedAt = &t
		m.epoch++
		m.live = true
		m.ls.OnHello(now, h.PingMs)
		m.info.StopReason = ""
		var fns []func()
		if m.snap.Link != nil && m.onLink != nil {
			l, f := *m.snap.Link, m.onLink
			fns = append(fns, func() { f(l) })
		}
		if m.onHello != nil {
			e, f := m.epoch, m.onHello
			fns = append(fns, func() { f(e) })
		}
		after := func() {
			for _, f := range fns {
				f()
			}
		}
		return []Event{{Type: EventSnapshot, Data: SnapshotMsg{State: m.stateLocked()}}}, after, nil
	}
	if !m.helloSeen {
		return nil, nil, nil
	}

	var evs []Event
	var after func()
	switch topic {
	case TopicPing:
		var p Ping
		if err := decodeFrame(topic, data, &p); err != nil {
			return nil, nil, err
		}
		m.snap.AsOf = p.AsOf
	case TopicNode:
		var f nodeFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Node = f.Node
		evs = append(evs, m.linkEventLocked())
	case TopicEvent:
		var f eventFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Event = f.Event
		evs = append(evs, m.linkEventLocked())
	case TopicRoles:
		var f rolesFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Roles = nonNil(f.Roles)
		evs = append(evs, Event{Type: EventRoles, Data: RolesMsg{Roles: rolesView(m.snap.Roles), AsOf: m.snap.AsOf}})
	case TopicPresence:
		var f presenceFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Presence = upsertPresence(m.snap.Presence, f.Presence)
		evs = append(evs, Event{Type: EventPresence, Data: PresenceMsg{Presence: presenceView(f.Presence), AsOf: m.snap.AsOf}})
	case TopicCalls:
		var f callsFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Calls = nonNil(f.Calls)
		evs = append(evs, Event{Type: EventCalls, Data: CallsMsg{Calls: callsView(m.snap.Calls), AsOf: m.snap.AsOf}})
	case TopicPhones:
		var f phonesFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		m.snap.Phones = nonNil(f.Phones)
		evs = append(evs, Event{Type: EventPhones, Data: PhonesMsg{Phones: phonesView(m.snap.Phones), AsOf: m.snap.AsOf}})
	case TopicLink:
		var f linkFrame
		if err := decodeFrame(topic, data, &f); err != nil {
			return nil, nil, err
		}
		if f.Link != nil {
			l := *f.Link
			m.snap.Link = &l
			if m.onLink != nil {
				fn := m.onLink
				after = func() { fn(l) }
			}
		}
		evs = append(evs, m.linkEventLocked())
	case TopicCallFrom:
		var c CallFrom
		if err := decodeFrame(topic, data, &c); err != nil {
			return nil, nil, err
		}
		if m.onCallFrom != nil {
			fn := m.onCallFrom
			after = func() { fn(c) }
		}
	default:
		// Unknown topic: verified, so it counts for liveness; ignored.
	}

	prev := m.ls.State()
	m.ls.OnFrame(now)
	if m.ls.State() != prev && !hasLinkEvent(evs) {
		evs = append(evs, m.linkEventLocked())
	}
	return evs, after, nil
}

func hasLinkEvent(evs []Event) bool {
	for _, e := range evs {
		if e.Type == EventLink {
			return true
		}
	}
	return false
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func normalizeSnapshot(s Snapshot) Snapshot {
	s.Roles = nonNil(s.Roles)
	s.Presence = nonNil(s.Presence)
	s.Calls = nonNil(s.Calls)
	s.Phones = nonNil(s.Phones)
	return s
}

// upsertPresence replaces entries by number and keeps the list sorted.
func upsertPresence(cur, changed []SnapPresence) []SnapPresence {
	byNum := make(map[string]int, len(cur))
	out := make([]SnapPresence, len(cur), len(cur)+len(changed))
	copy(out, cur)
	for i, p := range out {
		byNum[p.Number] = i
	}
	for _, p := range changed {
		if i, ok := byNum[p.Number]; ok {
			out[i] = p
			continue
		}
		byNum[p.Number] = len(out)
		out = append(out, p)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Number < out[j].Number })
	return out
}

func (m *Mirror) send(evs []Event) {
	if m.emit == nil {
		return
	}
	for _, e := range evs {
		m.emit(e)
	}
}

// State returns a copy of the whole mirror.
func (m *Mirror) State() StateView {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked()
}

func (m *Mirror) linkEventLocked() Event {
	return Event{Type: EventLink, Data: LinkMsg{Link: m.linkViewLocked(), Node: nodeView(m.snap.Node), Event: eventView(m.snap.Event)}}
}

func (m *Mirror) linkViewLocked() LinkView {
	if !m.info.Linked {
		return LinkView{State: LinkUnlinked, Scopes: []string{}}
	}
	v := LinkView{
		Linked: true, State: m.ls.State(), StopReason: m.ls.StopReason(),
		Name: m.info.Name, Prefix: m.info.Prefix, Version: m.info.Version,
		Fingerprint: m.info.Fingerprint, CertPin: m.info.CertPin,
		HostAllowsPlain: m.info.HostAllowsPlain, AppAllowsPlain: m.info.AppAllowsPlain,
		Scopes: append([]string{}, m.info.Scopes...), PingMs: m.ls.PingMs(),
		LastFrameAt: copyTime(m.ls.LastFrameAt()), LastHelloAt: copyTime(m.ls.LastHelloAt()),
		RttMs: m.rttMs, Notice: m.notice,
	}
	v.Transport = transportFor(v.HostAllowsPlain, v.AppAllowsPlain)
	if l := m.snap.Link; l != nil {
		// Tailgate's word wins once it has spoken.
		v.Scopes = append([]string{}, l.Scopes...)
		v.HostAllowsPlain, v.AppAllowsPlain = l.HostAllowsPlain, l.AppAllowsPlain
		if l.Transport != "" {
			v.Transport = l.Transport
		}
	}
	v.Encrypted = v.Transport == TransportTLS
	if v.Scopes == nil {
		v.Scopes = []string{}
	}
	return v
}

func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

func (m *Mirror) stateLocked() StateView {
	v := ViewFromWire(&m.snap)
	v.Link = m.linkViewLocked()
	v.ReceivedAt = copyTime(m.receivedAt)
	v.Epoch = m.epoch
	return v.normalized()
}

// DialEpoch is the epoch whose stream will report a dial placed now: the
// open stream's, or, while none is open (reconnecting), the next hello's.
func (m *Mirror) DialEpoch() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.live {
		return m.epoch
	}
	return m.epoch + 1
}

// Epoch counts hellos since the mirror was made (0 before the first).
func (m *Mirror) Epoch() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.epoch
}
