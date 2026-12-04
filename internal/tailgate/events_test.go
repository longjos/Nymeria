package tailgate

import "testing"

func TestEmitterNeverBlocksAndResyncsWithSnapshot(t *testing.T) {
	snaps := 0
	e := newEmitter(2, func() Event {
		snaps++
		return Event{Type: EventSnapshot, Data: SnapshotMsg{}}
	})
	e.send(Event{Type: EventRoles})
	e.send(Event{Type: EventCalls})
	e.send(Event{Type: EventPresence}) // full: dropped, must not block
	if !e.needSnapshot() {
		t.Fatal("overflow did not flag a snapshot")
	}
	// Drain, then the next event is preceded by a snapshot that covers
	// what was dropped.
	<-e.ch
	<-e.ch
	e.send(Event{Type: EventPresence})
	first := <-e.ch
	if first.Type != EventSnapshot || snaps != 1 {
		t.Errorf("first after overflow = %q (snaps %d), want tailgate_snapshot", first.Type, snaps)
	}
	if e.needSnapshot() {
		t.Error("snapshot flag still set after sending one")
	}
	// The mirror-state event is covered by the snapshot and not repeated;
	// per-user events are still delivered.
	select {
	case ev := <-e.ch:
		t.Errorf("unexpected %q after the resync snapshot", ev.Type)
	default:
	}
	e.send(Event{Type: EventCallFrom, UserID: "u1"})
	if ev := <-e.ch; ev.Type != EventCallFrom {
		t.Errorf("got %q, want callfrom", ev.Type)
	}
}

func TestEmitterUserEventAfterOverflowStillSent(t *testing.T) {
	e := newEmitter(1, func() Event { return Event{Type: EventSnapshot} })
	e.send(Event{Type: EventRoles})
	e.send(Event{Type: EventRoles}) // dropped
	<-e.ch
	e.send(Event{Type: EventCallFrom, UserID: "u1"})
	if ev := <-e.ch; ev.Type != EventSnapshot {
		t.Fatalf("got %q, want the resync snapshot first", ev.Type)
	}
	// Channel had room for one only: the user event was dropped this time,
	// but nothing blocked. Room again: it goes through.
	e.send(Event{Type: EventCallFrom, UserID: "u1"})
	if ev := <-e.ch; ev.Type != EventCallFrom {
		t.Errorf("got %q", ev.Type)
	}
}

func TestEventInternal(t *testing.T) {
	if !(Event{Type: EventCallEnded}).Internal() || (Event{Type: EventRoles}).Internal() {
		t.Error("Internal() wrong")
	}
}

func TestEmitterFlushSendsPendingSnapshot(t *testing.T) {
	e := newEmitter(1, func() Event { return Event{Type: EventSnapshot} })
	e.flush() // nothing dropped: nothing sent
	select {
	case ev := <-e.ch:
		t.Fatalf("flush without a drop sent %q", ev.Type)
	default:
	}
	e.send(Event{Type: EventRoles})
	e.send(Event{Type: EventCalls}) // dropped; the link then goes quiet
	<-e.ch
	e.flush()
	if ev := <-e.ch; ev.Type != EventSnapshot {
		t.Fatalf("flush sent %q, want the resync snapshot", ev.Type)
	}
	if e.needSnapshot() {
		t.Error("snapshot flag still set after flush")
	}
	e.flush() // channel full and nothing pending: must not block
}
