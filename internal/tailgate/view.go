package tailgate

import (
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// View types: what Nymeria serves its browser (camelCase). Field for field
// the camelCase of the wire, so the TypeScript status port can run
// Tailgate's fixtures through a trivial adapter. No view ever carries the
// link key, the identity seed, raw pins or peer key bytes.

// StateView is the whole mirror (GET /api/tailgate/state,
// tailgate_snapshot).
type StateView struct {
	Link       LinkView       `json:"link"`
	Node       *NodeView      `json:"node"`
	Event      *EventView     `json:"event"`
	Roles      []RoleView     `json:"roles"`
	Presence   []PresenceView `json:"presence"`
	Calls      []CallView     `json:"calls"`
	Phones     []PhoneView    `json:"phones"`
	AsOf       int64          `json:"asOf"`       // Tailgate's clock, unix s
	ReceivedAt *time.Time     `json:"receivedAt"` // Nymeria's clock when the last hello arrived
	Epoch      int            `json:"epoch"`      // +1 per hello
}

// normalized returns v with every list non-nil (a JSON null freezes the
// browser's derived stores).
func (v StateView) normalized() StateView {
	if v.Roles == nil {
		v.Roles = []RoleView{}
	}
	if v.Presence == nil {
		v.Presence = []PresenceView{}
	}
	if v.Calls == nil {
		v.Calls = []CallView{}
	}
	if v.Phones == nil {
		v.Phones = []PhoneView{}
	}
	if v.Link.Scopes == nil {
		v.Link.Scopes = []string{}
	}
	return v
}

// LinkView is the link: static facts from the stored row merged with the
// mirror's live state.
type LinkView struct {
	Linked          bool       `json:"linked"`
	State           string     `json:"state"`
	StopReason      string     `json:"stopReason"`
	Name            string     `json:"name"`
	Prefix          string     `json:"prefix"`
	Version         string     `json:"version"`
	Fingerprint     string     `json:"fingerprint"` // Tailgate's key, XXXX-XXXX
	Transport       string     `json:"transport"`   // "tls" | "plain" ("" when unlinked)
	Encrypted       bool       `json:"encrypted"`
	CertPin         string     `json:"certPin"` // display XXXX-XXXX
	HostAllowsPlain bool       `json:"hostAllowsPlain"`
	AppAllowsPlain  bool       `json:"appAllowsPlain"`
	Scopes          []string   `json:"scopes"`
	PingMs          int        `json:"pingMs"`
	LastFrameAt     *time.Time `json:"lastFrameAt"`
	LastHelloAt     *time.Time `json:"lastHelloAt"`
	RttMs           int        `json:"rttMs"`
	Notice          string     `json:"notice"`
}

type NodeView struct {
	Name      string `json:"name"`
	Prefix    string `json:"prefix"`
	PbxUp     bool   `json:"pbxUp"`
	StartedAt int64  `json:"startedAt"`
}

type EventView struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Short  string `json:"short"`
	Active bool   `json:"active"`
	Day    int    `json:"day"`
	Days   int    `json:"days"`
}

type RoleView struct {
	ID       int64       `json:"id"`
	Number   string      `json:"number"`
	Name     string      `json:"name"`
	Kind     string      `json:"kind"`
	Lane     string      `json:"lane"`
	Priority int         `json:"priority"`
	Holder   *HolderView `json:"holder"`
	Next     string      `json:"next"`
}

type HolderView struct {
	Kind      string `json:"kind"` // extension | person | outside
	Extension string `json:"extension"`
	Operator  string `json:"operator"`
	Callsign  string `json:"callsign"`
	Licensed  bool   `json:"licensed"`
	Label     string `json:"label"` // outside
	State     string `json:"state"` // outside
	Since     int64  `json:"since"`
}

type PresenceView struct {
	Number   string `json:"number"`
	State    string `json:"state"`
	LastSeen int64  `json:"lastSeen"`
	Since    int64  `json:"since"`
}

type CallView struct {
	ID        string      `json:"id"`
	Parties   []PartyView `json:"parties"`
	StartedAt int64       `json:"startedAt"`
}

type PartyView struct {
	Number     string `json:"number"`
	Role       string `json:"role"`
	RoleNumber string `json:"roleNumber"`
	State      string `json:"state"`
}

type PhoneView struct {
	Number           string `json:"number"`
	Name             string `json:"name"`
	OperatorCallsign string `json:"operatorCallsign"`
	Enabled          bool   `json:"enabled"`
}

// ViewFromWire maps a snapshot to a StateView (node, event, lists, asOf).
// The caller fills Link, ReceivedAt and Epoch.
func ViewFromWire(s *Snapshot) StateView {
	v := StateView{AsOf: s.AsOf, Node: nodeView(s.Node), Event: eventView(s.Event)}
	v.Roles = rolesView(s.Roles)
	v.Presence = presenceView(s.Presence)
	v.Calls = callsView(s.Calls)
	v.Phones = phonesView(s.Phones)
	return v.normalized()
}

func nodeView(n *SnapNode) *NodeView {
	if n == nil {
		return nil
	}
	return &NodeView{Name: n.Name, Prefix: n.Prefix, PbxUp: n.PbxUp, StartedAt: n.StartedAt}
}

func eventView(e *SnapEvent) *EventView {
	if e == nil {
		return nil
	}
	return &EventView{ID: e.ID, Name: e.Name, Short: e.Short, Active: e.Active, Day: e.Day, Days: e.Days}
}

func rolesView(in []SnapRole) []RoleView {
	out := make([]RoleView, 0, len(in))
	for _, r := range in {
		rv := RoleView{ID: r.ID, Number: r.Number, Name: r.Name, Kind: r.Kind, Lane: r.Lane, Priority: r.Priority, Next: r.Next}
		if h := r.Holder; h != nil {
			rv.Holder = &HolderView{Kind: h.Kind, Extension: h.Extension, Operator: h.Operator, Callsign: h.Callsign,
				Licensed: h.Licensed, Label: h.Label, State: h.State, Since: h.Since}
		}
		out = append(out, rv)
	}
	return out
}

func presenceView(in []SnapPresence) []PresenceView {
	out := make([]PresenceView, 0, len(in))
	for _, p := range in {
		out = append(out, PresenceView{Number: p.Number, State: p.State, LastSeen: p.LastSeen, Since: p.Since})
	}
	return out
}

func callsView(in []SnapCall) []CallView {
	out := make([]CallView, 0, len(in))
	for _, c := range in {
		parties := make([]PartyView, 0, len(c.Parties))
		for _, p := range c.Parties {
			parties = append(parties, PartyView{Number: p.Number, Role: p.Role, RoleNumber: p.RoleNumber, State: p.State})
		}
		out = append(out, CallView{ID: c.ID, Parties: parties, StartedAt: c.StartedAt})
	}
	return out
}

func phonesView(in []SnapPhone) []PhoneView {
	out := make([]PhoneView, 0, len(in))
	for _, p := range in {
		out = append(out, PhoneView{Number: p.Number, Name: p.Name, OperatorCallsign: p.OperatorCallsign, Enabled: p.Enabled})
	}
	return out
}

// LinkInfo is the static part of the link view, from the stored link row.
type LinkInfo struct {
	Linked          bool
	Name            string
	Prefix          string
	Version         string
	Fingerprint     string
	CertPin         string
	Scopes          []string
	HostAllowsPlain bool
	AppAllowsPlain  bool
	StopReason      string
}

// LinkInfoFromStore builds LinkInfo from the stored row (nil → unlinked).
// Only display forms of keys and pins leave this function.
func LinkInfoFromStore(l *store.TailgateLink) LinkInfo {
	if l == nil {
		return LinkInfo{}
	}
	scopes := append([]string{}, l.Scopes...)
	return LinkInfo{
		Linked: true, Name: l.Name, Prefix: l.Prefix, Version: l.Version,
		Fingerprint: Fingerprint(l.PeerIDPub), CertPin: PinDisplay(l.TLSPin), Scopes: scopes,
		HostAllowsPlain: l.HostAllowsPlain, AppAllowsPlain: l.AppAllowsPlain, StopReason: l.StopReason,
	}
}

// transportFor is the link transport: plain only when both sides allow it.
func transportFor(hostAllowsPlain, appAllowsPlain bool) string {
	if hostAllowsPlain && appAllowsPlain {
		return TransportPlain
	}
	return TransportTLS
}

// NetTailgateView is GET /api/nets/{id}/tailgate: one net's link to a
// Tailgate event, as browsers see it. Lists are never nil.
type NetTailgateView struct {
	Linked         bool                        `json:"linked"`    // an app link to a Tailgate exists
	LinkState      string                      `json:"linkState"` // LinkView.State
	EventLink      *store.TailgateNetLink      `json:"eventLink"` // nil: this net isn't linked
	OnAir          *EventView                  `json:"onAir"`     // nil: no event on air (or not linked)
	BoardURL       string                      `json:"boardUrl"`  // Tailgate's web UI; "" when not linked
	Associations   []store.TailgateAssociation `json:"associations"`
	UnmatchedRoles []RoleView                  `json:"unmatchedRoles"` // on-air roles not matched in this net
}

// NetView builds a net's Tailgate view from the mirror, the net's event
// link and its role matches. Unmatched roles are listed only when the net
// is linked to the event that is on air (other events' roles don't apply).
func NetView(st StateView, boardURL string, netLink *store.TailgateNetLink, assocs []store.TailgateAssociation) NetTailgateView {
	v := NetTailgateView{
		Linked:         st.Link.Linked,
		LinkState:      st.Link.State,
		EventLink:      netLink,
		Associations:   []store.TailgateAssociation{},
		UnmatchedRoles: []RoleView{},
	}
	if v.LinkState == "" {
		v.LinkState = LinkUnlinked
	}
	if !st.Link.Linked {
		return v
	}
	v.BoardURL = boardURL
	v.Associations = append(v.Associations, assocs...)
	if st.Event != nil && st.Event.Active {
		ev := *st.Event
		v.OnAir = &ev
	}
	if v.OnAir == nil || netLink == nil || netLink.EventID != v.OnAir.ID {
		return v
	}
	matched := make(map[int64]bool, len(assocs))
	for _, a := range assocs {
		matched[a.RoleID] = true
	}
	for _, r := range st.Roles {
		// Outside lines are phone lines, never matched to a station.
		if !matched[r.ID] && r.Kind != "outside_line" {
			v.UnmatchedRoles = append(v.UnmatchedRoles, r)
		}
	}
	return v
}
