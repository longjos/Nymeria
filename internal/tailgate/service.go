package tailgate

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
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
	// Source overrides the live stream (tests). nil: the signed stream
	// client on the stored link.
	Source Source
	// TickInterval drives the link state machine (default 1 s).
	TickInterval time.Duration
	// Backoff is the wait before reconnect n (default Backoff: 1, 2, 5,
	// 10 s).
	Backoff func(n int) time.Duration
	// RevokedRetry is the slow retry after an unsigned 410 (default 30 s).
	RevokedRetry time.Duration
	// StreamIdle overrides StreamIdleTimeout (tests).
	StreamIdle func(pingMs int) time.Duration
	// Logf writes the service's log lines (default log.Printf).
	Logf func(format string, args ...any)
}

// ErrNotLinked: there is no stored link to use.
var ErrNotLinked = errors.New("tailgate: not linked")

// StopCertChanged is the stop reason for a TLS pin mismatch.
const StopCertChanged = "cert_changed"

// DialRef is what Nymeria remembers about a call it asked Tailgate to
// place, to route callfrom progress to the user who dialled.
type DialRef struct {
	UserID        string
	NetID         string
	AssociationID string
	RoleNumber    string
	RoleName      string
	From          string
	By            string // dialler's display name (for the net log)
	ByCallsign    string // dialler's call sign, "" when unknown
	at            time.Time
	epoch         int  // mirror epoch (stream) that reports the dial
	lost          bool // the dialler was told "lost"; later progress still routes
}

type loopHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// Service owns the Tailgate link lifecycle: the stored link, the signed
// client, the stream goroutine, the mirror and the events channel. All
// network work runs in its own goroutines with timeouts; nothing here
// blocks APRS processing.
type Service struct {
	cfg    ServiceConfig
	mirror *Mirror
	events *emitter

	mu     sync.Mutex
	link   *store.TailgateLink
	client *Client
	refs   map[string]DialRef
	// calls are bridged calls Nymeria placed, by Tailgate call id, waiting
	// to leave the call list so their end can be logged once.
	calls map[string]*trackedCall
	// previews are looked-up pairings waiting for the admin (settings.go).
	previews map[string]*preview
	root     context.Context
	cancel   context.CancelFunc
	loop     *loopHandle
	wg       sync.WaitGroup
	started  bool
	stopped  bool // Stop ran: no new previews or background work
	// revokedLogged: the 410 line was logged and no hello has come since.
	revokedLogged bool
	// removed: Nymeria forgot the link after a signed 410 (Tailgate removed
	// it); the settings say so until a link is stored again.
	removed bool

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
	if cfg.Backoff == nil {
		cfg.Backoff = Backoff
	}
	if cfg.RevokedRetry <= 0 {
		cfg.RevokedRetry = 30 * time.Second
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	s := &Service{cfg: cfg, refs: map[string]DialRef{}, calls: map[string]*trackedCall{}, previews: map[string]*preview{}, done: make(chan struct{})}
	s.events = newEmitter(eventBuffer, func() Event {
		return Event{Type: EventSnapshot, Data: SnapshotMsg{State: s.mirror.State()}}
	})
	s.mirror = NewMirror(cfg.Clock, s.events.send)
	s.mirror.SetCallFromHandler(s.onCallFrom)
	s.mirror.SetLinkFlagsHandler(s.onLinkFlags)
	s.mirror.SetHelloHandler(s.onHello)
	s.mirror.SetCallsHandler(s.onCalls)
	s.mirror.SetRolesHandler(s.onRoles)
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
	s.root, s.cancel = context.WithCancel(ctx)
	root := s.root
	s.mu.Unlock()

	s.wg.Add(1)
	go s.tickLoop(root)
	return s.Reload()
}

// Reload re-reads the stored link and restarts the client and stream (after
// pairing, re-pairing, or clearing a stop reason for "Check now").
func (s *Service) Reload() error {
	s.stopLoop()
	l, err := s.cfg.Store.LoadTailgateLink()
	if err != nil {
		s.cfg.Logf("tailgate: load link: %v", err)
	}
	s.mirror.SetLinkInfo(LinkInfoFromStore(l))
	s.mu.Lock()
	defer s.mu.Unlock()
	s.link, s.client = l, nil
	if l != nil {
		s.removed = false
	}
	if l == nil || s.root == nil || s.root.Err() != nil {
		return err
	}
	c, cerr := s.newClient(l)
	if cerr != nil {
		s.cfg.Logf("tailgate: client: %v", cerr)
		return cerr
	}
	s.client = c
	if l.StopReason == "" {
		s.startLoopLocked(c)
	}
	return err
}

func (s *Service) newClient(l *store.TailgateLink) (*Client, error) {
	id, err := LoadOrCreateIdentity(s.cfg.Store)
	if err != nil {
		return nil, err
	}
	c := NewClient(l, id, s.cfg.Store, NewHTTPClient(l.TLSPin, s.cfg.HTTPTimeout))
	c.Timeout = s.cfg.HTTPTimeout
	c.OnFlags(s.onClientFlags)
	return c, nil
}

func (s *Service) startLoopLocked(c *Client) {
	src := s.cfg.Source
	if src == nil {
		src = &StreamSource{Client: c, Idle: s.cfg.StreamIdle}
	}
	if s.loop != nil {
		s.loop.cancel() // a racing Reload: never two streams
	}
	s.revokedLogged = false // a new loop is a new link run
	lctx, lcancel := context.WithCancel(s.root)
	h := &loopHandle{cancel: lcancel, done: make(chan struct{})}
	s.loop = h
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(h.done)
		s.streamLoop(lctx, src)
	}()
}

// stopLoop cancels the stream loop and waits for it (bounded). Never call
// it from the loop goroutine.
func (s *Service) stopLoop() {
	s.mu.Lock()
	h := s.loop
	s.loop = nil
	s.mu.Unlock()
	if h == nil {
		return
	}
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(2 * time.Second):
		s.cfg.Logf("tailgate: stream loop did not stop in time")
	}
}

// cancelLoop cancels the stream loop without waiting.
func (s *Service) cancelLoop() {
	s.mu.Lock()
	h := s.loop
	s.loop = nil
	s.mu.Unlock()
	if h != nil {
		h.cancel()
	}
}

// Stop cancels the goroutines and waits for them (bounded), then closes
// Done so the server's event bridge exits.
func (s *Service) Stop() {
	defer s.doneOnce.Do(func() { close(s.done) })
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.stopped = true
	for id, p := range s.previews { // pending pairings hold K and the code
		p.pd.Wipe()
		delete(s.previews, id)
	}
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
		s.cfg.Logf("tailgate: stop timed out waiting for the stream")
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

// BoardURL is Tailgate's web UI for "Open Tailgate board" (discovery's
// web_port and web_path, kept with the link; see BoardURL), or "" when not
// linked.
func (s *Service) BoardURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return BoardURL(s.link)
}

// linkRemoved reports whether Nymeria forgot the link after a signed 410.
func (s *Service) linkRemoved() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.removed && s.link == nil
}

// TrackDial remembers a dial ref so its callfrom progress reaches the user
// who placed the call. A dial placed while the stream is reconnecting
// belongs to the next stream, so that stream's hello doesn't lose it.
func (s *Service) TrackDial(ref string, d DialRef) {
	s.trackDial(ref, d)
}

// trackDial is TrackDial that also reports whether the ref was already
// tracked: an earlier send whose outcome is unknown (or accepted).
func (s *Service) trackDial(ref string, d DialRef) (existed bool) {
	epoch := s.mirror.DialEpoch()
	s.mu.Lock()
	defer s.mu.Unlock()
	_, existed = s.refs[ref]
	d.at = s.cfg.Clock()
	d.epoch = epoch
	s.refs[ref] = d
	return existed
}

func (s *Service) forgetDial(ref string) {
	s.mu.Lock()
	delete(s.refs, ref)
	s.mu.Unlock()
}

// NewDialRef is a fresh dial ref ("n-" + 12 hex), unique per link for far
// longer than Tailgate's 2-minute window.
func NewDialRef() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "n-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return "n-" + hex.EncodeToString(b[:])
}

// Dial asks Tailgate to ring req.From, then the role req.To. meta says who
// asked; callfrom progress for the ref goes to meta.UserID only. An empty
// req.Ref gets a fresh one. The call is not placed when Tailgate answers
// an error; *APIError carries Tailgate's sentence. Any other failure
// (timeout, unreachable, unverifiable answer) leaves the outcome unknown,
// so the ref is kept (until dialRefTTL) for progress that may still come;
// retrying with the same ref is safe (apps.md §8): an error answer to the
// retry leaves the earlier send's tracking in place.
func (s *Service) Dial(ctx context.Context, req DialRequest, meta DialRef) (*DialResponse, error) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return nil, ErrNotLinked
	}
	if req.Ref == "" {
		req.Ref = NewDialRef()
	}
	earlier := s.trackDial(req.Ref, meta) // before sending: progress may beat the answer
	resp, err := c.Dial(ctx, req)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && !earlier && !refStillAnswered(ae) {
			// An error answer: nothing was dialled for this ref. When an
			// earlier send of the ref is still tracked, or Tailgate says it
			// is still answering this ref (429 field ref), the refusal is
			// about this send only; the first may still ring, so its
			// tracking stays.
			s.forgetDial(req.Ref)
		}
		s.noteClientErr(err)
		return nil, err
	}
	return resp, nil
}

// refStillAnswered: Tailgate's 429 for a ref it is still answering
// (apps.md §8.1 at ca66b76: field "ref").
func refStillAnswered(ae *APIError) bool {
	return ae.Status == 429 && ae.Field == "ref"
}

// Unlink tells Tailgate (best effort, bounded by HTTPTimeout) and then
// deletes Nymeria's side whatever the answer. remote is Tailgate's error,
// if any; err is a local failure. The app identity, net links,
// associations and my-phone rows are kept.
func (s *Service) Unlink(ctx context.Context, reason string) (remote, err error) {
	s.mu.Lock()
	c, linked := s.client, s.link != nil
	s.mu.Unlock()
	if !linked {
		return nil, ErrNotLinked
	}
	s.stopLoop()
	if c != nil {
		rctx, cancel := context.WithTimeout(ctx, s.cfg.HTTPTimeout)
		remote = c.Unlink(rctx, reason)
		cancel()
	} else {
		remote = ErrNotLinked
	}
	err = s.cfg.Store.DeleteTailgateLink()
	s.mu.Lock()
	s.link, s.client = nil, nil
	s.refs = map[string]DialRef{}
	s.calls = map[string]*trackedCall{}
	s.mu.Unlock()
	s.mirror.SetLinkInfo(LinkInfo{})
	return remote, err
}

// SetTransport is Nymeria's plain-HTTP switch (apps.md §9.2). The flags
// Tailgate answers are stored; if the transport changed Tailgate closes
// the stream and the loop reconnects on the new base URL.
func (s *Service) SetTransport(ctx context.Context, allowPlain bool) (*TransportResponse, error) {
	s.mu.Lock()
	c := s.client
	s.mu.Unlock()
	if c == nil {
		return nil, ErrNotLinked
	}
	resp, err := c.SetTransport(ctx, allowPlain)
	if err != nil {
		s.noteClientErr(err)
		return nil, err
	}
	return resp, nil
}

// noteClientErr applies what a request learned about the link: an
// unsigned 410 is a warning; a signed one means Tailgate removed the link;
// a pin mismatch stops the link.
func (s *Service) noteClientErr(err error) {
	switch {
	case errors.Is(err, ErrPinMismatch):
		s.stopForPin()
		s.cancelLoop()
	case errors.Is(err, ErrLinkRemoved):
		s.forgetRemoved()
	case errors.Is(err, ErrUnlinked):
		s.mirror.Revoke()
	}
}

// forgetRemoved follows a signed 410 (apps.md §5.3 at ca66b76): the answer
// is authentic, so the link really is gone on Tailgate's side. Nymeria
// deletes its side as Unlink does (the identity, net links, associations
// and my-phone rows are kept), stops asking, and says why in the settings.
// Safe from the stream loop: it cancels the loop without waiting for it.
func (s *Service) forgetRemoved() {
	s.mu.Lock()
	if s.link == nil {
		s.mu.Unlock()
		return
	}
	h := s.loop
	s.loop = nil
	s.link, s.client = nil, nil
	s.refs = map[string]DialRef{}
	s.calls = map[string]*trackedCall{}
	s.removed = true
	s.mu.Unlock()
	if h != nil {
		h.cancel()
	}
	if err := s.cfg.Store.DeleteTailgateLink(); err != nil {
		s.cfg.Logf("tailgate: delete removed link: %v", err)
	}
	s.mirror.SetLinkInfo(LinkInfo{})
	s.cfg.Logf("tailgate: Tailgate removed this link (signed 410); Nymeria forgot its side")
}

// stopForPin records that Tailgate's certificate changed: the link stops
// (persisted, so no retry across restarts) and never falls back to plain.
func (s *Service) stopForPin() {
	s.mirror.Stop(StopCertChanged)
	if err := s.cfg.Store.SetTailgateLinkStopReason(StopCertChanged); err != nil {
		s.cfg.Logf("tailgate: save stop reason: %v", err)
	}
	s.mu.Lock()
	if s.link != nil {
		s.link.StopReason = StopCertChanged
	}
	s.mu.Unlock()
}

// onHello: a fresh stream. Progress for dials placed on an earlier stream
// is not replayed (apps.md §8.2), so their dialler is told the call was
// lost track of. The first hello since start loses nothing. The ref is
// kept (until dialRefTTL) so that if the dial in fact went out on this
// stream (the old one was already closed server-side when it was
// tracked), its real progress still reaches the dialler.
func (s *Service) onHello(epoch int) {
	var lost []CallFromMsg
	var users []string
	s.mu.Lock()
	if s.revokedLogged {
		s.revokedLogged = false
		s.cfg.Logf("tailgate: link answered again")
	}
	for ref, d := range s.refs {
		if !d.lost && d.epoch >= 1 && d.epoch < epoch {
			lost = append(lost, CallFromMsg{Ref: ref, State: CallLost, NetID: d.NetID, AssociationID: d.AssociationID,
				RoleNumber: d.RoleNumber, RoleName: d.RoleName, From: d.From})
			users = append(users, d.UserID)
			d.lost = true
			s.refs[ref] = d
		}
	}
	s.mu.Unlock()
	for i, m := range lost {
		s.events.send(Event{Type: EventCallFrom, UserID: users[i], Data: m})
	}
}

func (s *Service) onCallFrom(c CallFrom) {
	var now CallsUpdate
	if c.State == CallBridged && c.CallID != "" {
		now = s.mirror.CallsNow()
	}
	s.mu.Lock()
	d, ok := s.refs[c.Ref]
	if ok {
		switch c.State {
		case CallBridged, CallNoAnswer, CallFailed:
			// Final states (apps.md §8.2). A bridged call carries on in
			// calls like any other; nothing more arrives for this ref.
			delete(s.refs, c.Ref)
		}
		if c.State == CallBridged && c.CallID != "" {
			if _, dup := s.calls[c.CallID]; !dup {
				tc := &trackedCall{ref: c.Ref, d: d, bridgedAt: s.cfg.Clock()}
				s.calls[c.CallID] = tc
				for _, sc := range now.Calls {
					if sc.ID == c.CallID {
						tc.observe(sc, now) // already listed before the callfrom frame
					}
				}
			}
		}
	}
	s.mu.Unlock()
	if !ok {
		return // not ours (or forgotten): nobody to tell
	}
	s.events.send(Event{Type: EventCallFrom, UserID: d.UserID, Data: CallFromMsg{
		Ref: c.Ref, State: c.State, CallID: c.CallID, Error: CallFromError(c.State, c.Error),
		NetID: d.NetID, AssociationID: d.AssociationID, RoleNumber: d.RoleNumber, RoleName: d.RoleName, From: d.From,
	}})
}

// CallFromError is the failure reason Nymeria passes on for a callfrom
// frame: a failed dial's error is one of busy, unreachable, pbx_down or
// internal, and any value Nymeria doesn't know is treated as internal
// (apps.md §8.2). Other states carry no error.
func CallFromError(state, err string) string {
	if state != CallFailed {
		return ""
	}
	switch err {
	case CallErrBusy, CallErrUnreachable, CallErrPBXDown, CallErrInternal:
		return err
	}
	return CallErrInternal
}

// onClientFlags: the client changed the transport flags (426 or
// SetTransport) and stored them; keep the link row and the view in step.
func (s *Service) onClientFlags(scopes []string, hostAllowsPlain, appAllowsPlain bool) {
	s.mu.Lock()
	if s.link == nil {
		s.mu.Unlock()
		return
	}
	s.link.Scopes = append([]string{}, scopes...)
	s.link.HostAllowsPlain, s.link.AppAllowsPlain = hostAllowsPlain, appAllowsPlain
	info := LinkInfoFromStore(s.link)
	s.mu.Unlock()
	s.mirror.SetLinkInfo(info)
	// Tailgate's answer is its word on the flags until the next link frame.
	s.mirror.SetSnapLinkFlags(scopes, hostAllowsPlain, appAllowsPlain)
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
	c := s.client
	s.mu.Unlock()
	if c != nil && cur != nil {
		c.SetFlags(l.Scopes, l.HostAllowsPlain, l.AppAllowsPlain)
	}
	if cur == nil || same {
		return
	}
	if err := s.cfg.Store.UpdateTailgateLinkFlags(l.Scopes, l.HostAllowsPlain, l.AppAllowsPlain); err != nil {
		s.cfg.Logf("tailgate: save link flags: %v", err)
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
	for id, c := range s.calls {
		age := now.Sub(c.bridgedAt)
		if !c.seen && age > dialRefTTL || age > callTrackMax {
			delete(s.calls, id) // never listed, or far past any real call
		}
	}
	s.purgePreviewsLocked(now)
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
// A pin mismatch stops the link (no retries); a signed 410 forgets it; an
// unsigned 410 marks it revoked and retries slowly (logged once until a hello, which onHello logs
// as the link answering again); a 429 waits at least Retry-After.
func (s *Service) streamLoop(ctx context.Context, src Source) {
	attempt := 0
	for {
		started := time.Now()
		err := src.Run(ctx, s.mirror)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > 30*time.Second {
			attempt = 0 // it ran for a while: start the backoff over
		}
		wait := s.cfg.Backoff(attempt)
		attempt++
		switch {
		case errors.Is(err, ErrPinMismatch):
			s.cfg.Logf("tailgate: Tailgate's certificate changed; link stopped")
			s.stopForPin()
			return
		case errors.Is(err, ErrLinkRemoved):
			s.forgetRemoved()
			return
		case errors.Is(err, ErrUnlinked):
			s.mirror.Revoke()
			wait = s.cfg.RevokedRetry
			s.mu.Lock()
			if !s.revokedLogged {
				s.revokedLogged = true
				s.cfg.Logf("tailgate: Tailgate doesn't know this link any more (410); retrying every %s", wait)
			}
			s.mu.Unlock()
		}
		var ae *APIError
		if errors.As(err, &ae) && ae.RetryAfter > wait {
			wait = ae.RetryAfter
		}
		if err != nil && !errors.Is(err, ErrUnlinked) {
			s.cfg.Logf("tailgate: stream ended: %v", err)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// --- Net-log hooks (#133) ---

// callTrackMax bounds how long a bridged call is watched for its end.
const callTrackMax = 12 * time.Hour

// trackedCall is a bridged call Nymeria placed. seen: it has been in the
// call list, so a call list without it means it ended. (A calls frame sent
// before the call was listed must not end it.) answered: a party other
// than the dialler's own phone answered; bridged alone only means the role
// is being rung (apps.md §8.2), so an unanswered call is not logged.
type trackedCall struct {
	ref       string
	d         DialRef
	bridgedAt time.Time // local time the bridged callfrom arrived
	seen      bool
	answered  bool
	start     time.Time // Tailgate's started_at on the local clock
	logKey    string
}

// observe records what a call list says about the call: its start (from
// Tailgate's own started_at, not Nymeria's receipt time), whether someone
// other than the dialler answered, and the key it is logged under.
func (c *trackedCall) observe(sc SnapCall, u CallsUpdate) {
	c.seen = true
	if c.logKey == "" {
		c.logKey = CallLogKey(u.NodeName, u.NodeStartedAt, sc.ID, sc.StartedAt)
	}
	if c.start.IsZero() {
		if t := u.LocalTime(sc.StartedAt); !t.IsZero() {
			if t.After(u.At) {
				t = u.At // the as_of anchor is a ping old at most
			}
			c.start = t
		}
	}
	for _, p := range sc.Parties {
		if p.Number != c.d.From && !strings.EqualFold(p.State, "ringing") {
			c.answered = true
		}
	}
}

// CallLogKey is the once-only key for a call's log entry: Tailgate's call
// id scoped to the Tailgate instance (node name and when tailgated
// started) and the call's own start, since apps.md doesn't promise call
// ids are unique across Tailgate restarts.
func CallLogKey(node string, nodeStartedAt int64, callID string, callStartedAt int64) string {
	return fmt.Sprintf("%s|%d|%s|%d", node, nodeStartedAt, callID, callStartedAt)
}

// onCalls ends tracked calls that left the full call list. A hello's
// snapshot is the whole truth after a reconnect, so a call missing from it
// has ended even if this stream never listed it. Each call ends once: it
// is forgotten as it is reported.
//
// The end is when the call was last known listed: on a calls frame (the
// seq rule leaves no gap within a stream) the frame's arrival; across a
// reconnect, the previous stream's last frame, so a link outage is not
// counted as call time.
func (s *Service) onCalls(u CallsUpdate) {
	live := make(map[string]SnapCall, len(u.Calls))
	for _, c := range u.Calls {
		live[c.ID] = c
	}
	end := u.At
	if u.Hello && !u.PrevLastFrame.IsZero() && u.PrevLastFrame.Before(end) {
		end = u.PrevLastFrame
	}
	var ended []CallEnded
	s.mu.Lock()
	for id, c := range s.calls {
		if sc, ok := live[id]; ok {
			c.observe(sc, u)
			continue
		}
		if !c.seen && !u.Hello {
			continue
		}
		delete(s.calls, id)
		if !c.answered {
			continue // rang but nobody picked up (or never listed): no call happened
		}
		start := c.start
		if start.IsZero() {
			start = c.bridgedAt
		}
		e := end
		if e.Before(start) {
			e = start
		}
		ended = append(ended, CallEnded{
			CallID: id, LogKey: c.logKey, Ref: c.ref, UserID: c.d.UserID, By: c.d.By, ByCallsign: c.d.ByCallsign,
			NetID: c.d.NetID, RoleNumber: c.d.RoleNumber, RoleName: c.d.RoleName, From: c.d.From,
			StartedAt: start, EndedAt: e, Duration: e.Sub(start),
		})
	}
	s.mu.Unlock()
	for _, e := range ended {
		s.events.send(Event{Type: EventCallEnded, Data: e})
	}
}

// onRoles reports role hand-offs for the net log.
func (s *Service) onRoles(eventID int64, prev, next []SnapRole) {
	changes := HolderChanges(prev, next)
	if len(changes) == 0 {
		return
	}
	s.events.send(Event{Type: EventHolderChanged, Data: HolderChanged{EventID: eventID, At: s.cfg.Clock(), Changes: changes}})
}
