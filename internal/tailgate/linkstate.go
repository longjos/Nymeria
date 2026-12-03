package tailgate

import "time"

// Link states, as the browser sees them.
const (
	LinkUnlinked     = "unlinked"
	LinkConnecting   = "connecting"   // linked, no hello yet since start/reset
	LinkOK           = "ok"           // frames arriving
	LinkReconnecting = "reconnecting" // no frame for 3 × ping
	LinkDown         = "down"         // no frame for max(10 × ping, 10 s)
	LinkRevoked      = "revoked"      // unsigned 410: warning only, nothing deleted
	LinkStopped      = "stopped"      // pin mismatch / certificate changed
)

// minDownAfter is the floor for "down" whatever the ping.
const minDownAfter = 10 * time.Second

// Clock is injected so the state machine can be tested without sleeping.
type Clock func() time.Time

// LinkState is the link liveness machine (apps.md §6.2): no frame for
// 3 × ping → reconnecting; for 10 × ping (at least 10 s) → down. Any
// verified frame returns reconnecting or down to ok: frames reach the
// mirror only after the stream's hello and the seq rule (exactly last+1,
// else reconnect) guarantees no gap, so a stream that stalls and resumes
// on the same connection is live again. Not safe for concurrent use: the
// Mirror owns it under its mutex.
type LinkState struct {
	linked      bool
	state       string
	stopReason  string
	pingMs      int
	defaultPing int
	since       time.Time // when connecting started
	lastFrame   *time.Time
	lastHello   *time.Time
}

// NewLinkState starts unlinked, or connecting when linked. defaultPingMs is
// the expected ping before the first hello (1000 TLS, 5000 plain).
func NewLinkState(now time.Time, linked bool, defaultPingMs int) *LinkState {
	ls := &LinkState{}
	ls.Reset(now, linked, defaultPingMs)
	return ls
}

// Reset forgets all liveness: connecting (or unlinked), no stop reason.
func (ls *LinkState) Reset(now time.Time, linked bool, defaultPingMs int) {
	if defaultPingMs <= 0 {
		defaultPingMs = 1000
	}
	*ls = LinkState{linked: linked, defaultPing: defaultPingMs, pingMs: defaultPingMs, since: now}
	if linked {
		ls.state = LinkConnecting
	} else {
		ls.state = LinkUnlinked
	}
}

func (ls *LinkState) State() string           { return ls.state }
func (ls *LinkState) StopReason() string      { return ls.stopReason }
func (ls *LinkState) PingMs() int             { return ls.pingMs }
func (ls *LinkState) LastFrameAt() *time.Time { return ls.lastFrame }
func (ls *LinkState) LastHelloAt() *time.Time { return ls.lastHello }

func (ls *LinkState) ping() time.Duration { return time.Duration(ls.pingMs) * time.Millisecond }

func (ls *LinkState) downAfter() time.Duration {
	d := 10 * ls.ping()
	if d < minDownAfter {
		d = minDownAfter
	}
	return d
}

// OnHello marks a fresh, verified hello: ok from any linked state.
func (ls *LinkState) OnHello(now time.Time, pingMs int) {
	if !ls.linked {
		return
	}
	if pingMs > 0 {
		ls.pingMs = pingMs
	}
	t := now
	ls.lastHello = &t
	ls.lastFrame = &t
	ls.state = LinkOK
	ls.stopReason = ""
}

// OnFrame marks any other verified frame. It returns reconnecting and down
// to ok; it does not leave connecting (that needs a hello), revoked or
// stopped.
func (ls *LinkState) OnFrame(now time.Time) {
	if !ls.linked {
		return
	}
	t := now
	ls.lastFrame = &t
	if ls.state == LinkReconnecting || ls.state == LinkDown {
		ls.state = LinkOK
	}
}

// Revoke records an unsigned 410 (warning only). Sticky until a hello or
// Reset.
func (ls *LinkState) Revoke(_ time.Time) {
	if ls.linked {
		ls.state = LinkRevoked
	}
}

// Stop records that Nymeria stopped using the link (pin mismatch).
func (ls *LinkState) Stop(_ time.Time, reason string) {
	if ls.linked {
		ls.state = LinkStopped
		ls.stopReason = reason
	}
}

// Tick advances the timers; it reports whether the state changed.
func (ls *LinkState) Tick(now time.Time) bool {
	prev := ls.state
	switch ls.state {
	case LinkConnecting:
		if now.Sub(ls.since) >= ls.downAfter() {
			ls.state = LinkDown
		}
	case LinkOK, LinkReconnecting:
		if ls.lastFrame == nil {
			break
		}
		silence := now.Sub(*ls.lastFrame)
		switch {
		case silence >= ls.downAfter():
			ls.state = LinkDown
		case silence >= 3*ls.ping():
			ls.state = LinkReconnecting
		}
	}
	return ls.state != prev
}
