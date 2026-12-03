package tailgate

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 3, 13, 0, 0, 0, time.UTC)

func TestLinkStateThresholds(t *testing.T) {
	tests := []struct {
		name   string
		pingMs int
		steps  func(ls *LinkState) // after a hello at t0
		at     time.Duration       // Tick at t0+at
		want   string
	}{
		{"hello is ok", 1000, nil, 0, LinkOK},
		{"2.9x ping stays ok (1s)", 1000, nil, 2900 * time.Millisecond, LinkOK},
		{"3x ping reconnecting (1s)", 1000, nil, 3 * time.Second, LinkReconnecting},
		{"9.9s reconnecting (1s)", 1000, nil, 9900 * time.Millisecond, LinkReconnecting},
		{"10x ping down (1s)", 1000, nil, 10 * time.Second, LinkDown},
		{"2.9x ping stays ok (5s)", 5000, nil, 14500 * time.Millisecond, LinkOK},
		{"3x ping reconnecting (5s)", 5000, nil, 15 * time.Second, LinkReconnecting},
		{"49s reconnecting (5s)", 5000, nil, 49 * time.Second, LinkReconnecting},
		{"10x ping down (5s)", 5000, nil, 50 * time.Second, LinkDown},
		// Down needs at least 10 s even with a fast ping.
		{"min 10s for down (0.5s ping)", 500, nil, 5 * time.Second, LinkReconnecting},
		{"down at 10s (0.5s ping)", 500, nil, 10 * time.Second, LinkDown},
		{"frame resets silence", 1000, func(ls *LinkState) {
			ls.OnFrame(t0.Add(2 * time.Second))
		}, 4 * time.Second, LinkOK},
		{"frame returns reconnecting to ok", 1000, func(ls *LinkState) {
			ls.Tick(t0.Add(4 * time.Second))
			ls.OnFrame(t0.Add(5 * time.Second))
		}, 5 * time.Second, LinkOK},
		// A stalled stream that resumes on the same connection: the
		// frame seq rule guarantees no gap, so the data is live again.
		{"frame after down returns to ok", 1000, func(ls *LinkState) {
			ls.Tick(t0.Add(11 * time.Second))
			ls.OnFrame(t0.Add(12 * time.Second))
		}, 12 * time.Second, LinkOK},
		{"hello leaves down", 1000, func(ls *LinkState) {
			ls.Tick(t0.Add(11 * time.Second))
			ls.OnHello(t0.Add(12*time.Second), 1000)
		}, 12 * time.Second, LinkOK},
		{"revoked is sticky", 1000, func(ls *LinkState) {
			ls.Revoke(t0.Add(time.Second))
			ls.OnFrame(t0.Add(2 * time.Second))
		}, 30 * time.Second, LinkRevoked},
		{"hello clears revoked", 1000, func(ls *LinkState) {
			ls.Revoke(t0.Add(time.Second))
			ls.OnHello(t0.Add(2*time.Second), 1000)
		}, 2 * time.Second, LinkOK},
		{"stopped is sticky", 1000, func(ls *LinkState) {
			ls.Stop(t0.Add(time.Second), "cert_changed")
		}, time.Minute, LinkStopped},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ls := NewLinkState(t0, true, 1000)
			ls.OnHello(t0, tc.pingMs)
			if tc.steps != nil {
				tc.steps(ls)
			}
			ls.Tick(t0.Add(tc.at))
			if got := ls.State(); got != tc.want {
				t.Errorf("state = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestLinkStateConnecting(t *testing.T) {
	ls := NewLinkState(t0, true, 1000)
	if ls.State() != LinkConnecting {
		t.Fatalf("new linked state = %q, want connecting", ls.State())
	}
	// A frame before any hello can't happen on a real stream; it must not
	// mark the link ok.
	ls.OnFrame(t0.Add(time.Second))
	if changed := ls.Tick(t0.Add(9 * time.Second)); changed || ls.State() != LinkConnecting {
		t.Errorf("9s without hello = %q (changed %v), want connecting", ls.State(), changed)
	}
	if changed := ls.Tick(t0.Add(10 * time.Second)); !changed || ls.State() != LinkDown {
		t.Errorf("10s without hello = %q (changed %v), want down", ls.State(), changed)
	}

	// Plain links default to a 5 s ping before the first hello: 50 s.
	slow := NewLinkState(t0, true, 5000)
	slow.Tick(t0.Add(49 * time.Second))
	if slow.State() != LinkConnecting {
		t.Errorf("plain 49s = %q", slow.State())
	}
	slow.Tick(t0.Add(50 * time.Second))
	if slow.State() != LinkDown {
		t.Errorf("plain 50s = %q", slow.State())
	}

	un := NewLinkState(t0, false, 1000)
	if un.State() != LinkUnlinked {
		t.Fatalf("unlinked = %q", un.State())
	}
	un.OnHello(t0, 1000) // never happens without a link; ignored
	un.Tick(t0.Add(time.Hour))
	if un.State() != LinkUnlinked {
		t.Errorf("unlinked after an hour = %q", un.State())
	}
}

func TestLinkStateTickReportsChangesOnce(t *testing.T) {
	ls := NewLinkState(t0, true, 1000)
	ls.OnHello(t0, 1000)
	if ls.Tick(t0.Add(time.Second)) {
		t.Error("no change reported as change")
	}
	if !ls.Tick(t0.Add(3 * time.Second)) {
		t.Error("ok → reconnecting not reported")
	}
	if ls.Tick(t0.Add(4 * time.Second)) {
		t.Error("reconnecting → reconnecting reported")
	}
	if !ls.Tick(t0.Add(10 * time.Second)) {
		t.Error("reconnecting → down not reported")
	}
	if ls.Tick(t0.Add(time.Hour)) {
		t.Error("down → down reported")
	}
}

func TestLinkStateReset(t *testing.T) {
	ls := NewLinkState(t0, true, 1000)
	ls.OnHello(t0, 1000)
	ls.Stop(t0, "cert_changed")
	if ls.StopReason() != "cert_changed" {
		t.Errorf("stop reason = %q", ls.StopReason())
	}
	ls.Reset(t0.Add(time.Minute), true, 1000)
	if ls.State() != LinkConnecting || ls.StopReason() != "" || ls.PingMs() != 1000 {
		t.Errorf("after reset: %q %q %d", ls.State(), ls.StopReason(), ls.PingMs())
	}
	if ls.LastHelloAt() != nil || ls.LastFrameAt() != nil {
		t.Error("reset kept frame times")
	}
	ls.Reset(t0, false, 1000)
	if ls.State() != LinkUnlinked {
		t.Errorf("reset unlinked = %q", ls.State())
	}
}
