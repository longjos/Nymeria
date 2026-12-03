package tailgate

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// eventBuffer bounds the events channel; a slow consumer loses events
// (and gets a resync snapshot), it never blocks the stream.
const eventBuffer = 256

// dialRefTTL is how long a dial ref is remembered for routing callfrom.
const dialRefTTL = 10 * time.Minute

// ServiceConfig configures the Tailgate service.
type ServiceConfig struct {
	Store       store.Store
	Version     string // Nymeria build version (facts_A.version)
	InstallName string // facts_A.name
	Clock       Clock
	HTTPTimeout time.Duration
	// Source is the live stream. nil until the signed stream client is
	// wired: a linked service then stays connecting → down.
	Source Source
	// TickInterval drives the link state machine (default 1 s).
	TickInterval time.Duration
}

// DialRef is what Nymeria remembers about a call it asked Tailgate to
// place, to route callfrom progress to the user who dialled.
type DialRef struct {
	UserID        string
	NetID         string
	AssociationID string
	RoleNumber    string
	RoleName      string
	From          string
	at            time.Time
}

// Service owns the Tailgate link lifecycle: the stored link, the stream
// goroutine, the mirror and the events channel.
type Service struct {
	cfg    ServiceConfig
	mirror *Mirror
	events *emitter

	mu      sync.Mutex
	link    *store.TailgateLink
	refs    map[string]DialRef
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started bool

	done     chan struct{}
	doneOnce sync.Once
}

// NewService builds an idle service; Start loads the link and runs it.
func NewService(cfg ServiceConfig) *Service {
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.HTTPTimeout <= 0 {
		cfg.HTTPTimeout = 10 * time.Second
	}
	if cfg.TickInterval <= 0 {
		cfg.TickInterval = time.Second
	}
	s := &Service{cfg: cfg, refs: map[string]DialRef{}, done: make(chan struct{})}
	s.events = newEmitter(eventBuffer, func() Event {
		return Event{Type: EventSnapshot, Data: SnapshotMsg{State: s.mirror.State()}}
	})
	s.mirror = NewMirror(cfg.Clock, s.events.send)
	s.mirror.SetCallFromHandler(s.onCallFrom)
	s.mirror.SetLinkFlagsHandler(s.onLinkFlags)
	return s
}

// Start loads the stored link and starts the ticker and, when linked and
// not stopped, the stream loop. With no link the service only ticks.
func (s *Service) Start(ctx context.Context) error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = true
	ctx, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	s.mu.Unlock()

	l, err := s.cfg.Store.LoadTailgateLink()
	if err != nil {
		log.Printf("tailgate: load link: %v", err)
	}
	s.mu.Lock()
	s.link = l
	s.mu.Unlock()
	s.mirror.SetLinkInfo(LinkInfoFromStore(l))

	s.wg.Add(1)
	go s.tickLoop(ctx)
	if l != nil && l.StopReason == "" && s.cfg.Source != nil {
		s.wg.Add(1)
		go s.streamLoop(ctx, s.cfg.Source)
	}
	return nil
}

// Stop cancels the goroutines and waits for them (bounded), then closes
// Done so the server's event bridge exits.
func (s *Service) Stop() {
	defer s.doneOnce.Do(func() { close(s.done) })
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		log.Printf("tailgate: stop timed out waiting for the stream")
	}
}

// Events is the bounded channel the server bridges to WebSocket clients.
// It is never closed (late sends must not panic); select on Done too.
func (s *Service) Events() <-chan Event { return s.events.ch }

// Done is closed when the service stops.
func (s *Service) Done() <-chan struct{} { return s.done }

// State is the current mirror.
func (s *Service) State() StateView { return s.mirror.State() }

// Linked reports whether a link is stored.
func (s *Service) Linked() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.link != nil
}

// TrackDial remembers a dial ref so its callfrom progress reaches the user
// who placed the call.
func (s *Service) TrackDial(ref string, d DialRef) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.at = s.cfg.Clock()
	s.refs[ref] = d
}

func (s *Service) onCallFrom(c CallFrom) {
	s.mu.Lock()
	d, ok := s.refs[c.Ref]
	if ok {
		switch c.State {
		case CallBridged, CallNoAnswer, CallFailed:
			// Final states (apps.md §8.2). A bridged call carries on in
			// calls like any other; nothing more arrives for this ref.
			delete(s.refs, c.Ref)
		}
	}
	s.mu.Unlock()
	if !ok {
		return // not ours (or forgotten): nobody to tell
	}
	s.events.send(Event{Type: EventCallFrom, UserID: d.UserID, Data: CallFromMsg{
		Ref: c.Ref, State: c.State, CallID: c.CallID, Error: c.Error,
		NetID: d.NetID, AssociationID: d.AssociationID, RoleNumber: d.RoleNumber, RoleName: d.RoleName, From: d.From,
	}})
}

// onLinkFlags persists scopes and plain switches when Tailgate reports a
// change.
func (s *Service) onLinkFlags(l SnapLink) {
	s.mu.Lock()
	cur := s.link
	same := cur != nil && cur.HostAllowsPlain == l.HostAllowsPlain && cur.AppAllowsPlain == l.AppAllowsPlain && equalStrings(cur.Scopes, l.Scopes)
	if cur != nil && !same {
		cur.Scopes = append([]string{}, l.Scopes...)
		cur.HostAllowsPlain, cur.AppAllowsPlain = l.HostAllowsPlain, l.AppAllowsPlain
	}
	s.mu.Unlock()
	if cur == nil || same {
		return
	}
	if err := s.cfg.Store.UpdateTailgateLinkFlags(l.Scopes, l.HostAllowsPlain, l.AppAllowsPlain); err != nil {
		log.Printf("tailgate: save link flags: %v", err)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Service) tick() {
	now := s.cfg.Clock()
	s.mirror.Tick(now)
	s.events.flush() // a resync snapshot dropped on a now-quiet link
	s.mu.Lock()
	for ref, d := range s.refs {
		if now.Sub(d.at) > dialRefTTL {
			delete(s.refs, ref)
		}
	}
	s.mu.Unlock()
}

func (s *Service) tickLoop(ctx context.Context) {
	defer s.wg.Done()
	t := time.NewTicker(s.cfg.TickInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tick()
		}
	}
}

// streamLoop runs the source until ctx ends, reconnecting with backoff.
func (s *Service) streamLoop(ctx context.Context, src Source) {
	defer s.wg.Done()
	for attempt := 0; ; attempt++ {
		started := time.Now()
		err := src.Run(ctx, s.mirror)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 30*time.Second {
			attempt = 0 // it ran for a while: start the backoff over
		}
		if err != nil {
			log.Printf("tailgate: stream ended: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(Backoff(attempt)):
		}
	}
}
