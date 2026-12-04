package tailgate

import (
	"strings"
	"sync"

	"github.com/narvel/nymeria/internal/store"
)

// WebSocket message types (envelope {"type","data"}; payloads camelCase).
const (
	EventLink         = "tailgate_link"
	EventSnapshot     = "tailgate_snapshot"
	EventRoles        = "tailgate_roles"
	EventPresence     = "tailgate_presence"
	EventCalls        = "tailgate_calls"
	EventPhones       = "tailgate_phones"
	EventCallFrom     = "tailgate_callfrom"
	EventNetLink      = "tailgate_net_link"
	EventAssociations = "tailgate_associations"

	// Internal events are handed to server-side hooks, never sent to
	// browsers.
	EventCallBridged   = "internal:call_bridged"
	EventCallEnded     = "internal:call_ended"
	EventHolderChanged = "internal:holder_changed"
)

// Event is one thing for the server to tell browsers. UserID != "" means
// only that user's clients (hub.SendTo); otherwise it is broadcast.
type Event struct {
	Type   string
	Data   any
	UserID string
}

// Internal reports whether the event is for server-side hooks only.
func (e Event) Internal() bool { return strings.HasPrefix(e.Type, "internal:") }

// LinkMsg is tailgate_link: link state plus node and event.
type LinkMsg struct {
	Link  LinkView   `json:"link"`
	Node  *NodeView  `json:"node"`
	Event *EventView `json:"event"`
}

// SnapshotMsg is tailgate_snapshot: the whole mirror.
type SnapshotMsg struct {
	State StateView `json:"state"`
}

// RolesMsg is tailgate_roles: the full role list.
type RolesMsg struct {
	Roles []RoleView `json:"roles"`
	AsOf  int64      `json:"asOf"`
}

// PresenceMsg is tailgate_presence: changed entries only; upsert by number.
type PresenceMsg struct {
	Presence []PresenceView `json:"presence"`
	AsOf     int64          `json:"asOf"`
}

// CallsMsg is tailgate_calls: the full call list.
type CallsMsg struct {
	Calls []CallView `json:"calls"`
	AsOf  int64      `json:"asOf"`
}

// PhonesMsg is tailgate_phones: the full phone list.
type PhonesMsg struct {
	Phones []PhoneView `json:"phones"`
	AsOf   int64       `json:"asOf"`
}

// CallFromMsg is tailgate_callfrom, sent only to the user who dialled.
type CallFromMsg struct {
	Ref           string `json:"ref"`
	State         string `json:"state"` // apps.md §8.2 states, plus "lost"
	CallID        string `json:"callId,omitempty"`
	Error         string `json:"error,omitempty"`
	NetID         string `json:"netId"`
	AssociationID string `json:"associationId"`
	RoleNumber    string `json:"roleNumber"`
	RoleName      string `json:"roleName"`
	From          string `json:"from"`
}

// mirrorStateEvent reports whether a full snapshot covers the event.
func mirrorStateEvent(t string) bool {
	switch t {
	case EventLink, EventSnapshot, EventRoles, EventPresence, EventCalls, EventPhones:
		return true
	}
	return false
}

// emitter delivers events on a bounded channel without ever blocking the
// stream. When the channel is full the event is dropped and the next send
// first delivers a full snapshot, which covers any dropped mirror state.
type emitter struct {
	ch       chan Event
	snapshot func() Event

	mu      sync.Mutex
	dropped bool
}

func newEmitter(capacity int, snapshot func() Event) *emitter {
	return &emitter{ch: make(chan Event, capacity), snapshot: snapshot}
}

func (e *emitter) needSnapshot() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.dropped
}

func (e *emitter) send(ev Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.dropped {
		select {
		case e.ch <- e.snapshot():
			e.dropped = false
		default:
			return
		}
		if mirrorStateEvent(ev.Type) {
			return // the snapshot just sent already says it
		}
	}
	select {
	case e.ch <- ev:
	default:
		// Only mirror state can be recovered by a snapshot; a dropped
		// per-user or internal event is simply lost (never blocks).
		if mirrorStateEvent(ev.Type) {
			e.dropped = true
		}
	}
}

// flush delivers a pending resync snapshot when nothing else is being
// sent (a quiet link after an overflow). The service's tick calls it.
func (e *emitter) flush() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.dropped {
		return
	}
	select {
	case e.ch <- e.snapshot():
		e.dropped = false
	default:
	}
}

// NetLinkMsg is tailgate_net_link: a net was linked to (EventLink set) or
// unlinked from (EventLink nil) a Tailgate event.
type NetLinkMsg struct {
	NetID     string                 `json:"netId"`
	EventLink *store.TailgateNetLink `json:"eventLink"`
}

// AssociationsMsg is tailgate_associations: a net's full list of role ↔
// station matches after a change (also PUT .../associations' answer).
type AssociationsMsg struct {
	NetID        string                      `json:"netId"`
	Associations []store.TailgateAssociation `json:"associations"`
}
