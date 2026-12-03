package tailgate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// TestLiveTailgateDial drives a real Tailgate through a link Nymeria
// already stored. Skipped unless NYMERIA_TAILGATE_LIVE_DB names that
// Nymeria database. The test works on a copy, so the real database's
// seq_out is not advanced (the owning server, if running, resyncs once on a
// 409 "stale seq"). It only dials when Tailgate's PBX is down, so it never
// places a real call. Never runs in CI.
func TestLiveTailgateDial(t *testing.T) {
	src := os.Getenv("NYMERIA_TAILGATE_LIVE_DB")
	if src == "" {
		t.Skip("NYMERIA_TAILGATE_LIVE_DB not set")
	}
	path := filepath.Join(t.TempDir(), "nymeria.db")
	for _, suffix := range []string{"", "-wal"} {
		b, err := os.ReadFile(src + suffix)
		if suffix != "" && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+suffix, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st := store.NewSQLiteStore(path)
	if err := st.Init(); err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	link, err := st.LoadTailgateLink()
	if err != nil || link == nil {
		t.Fatalf("no stored link: %v", err)
	}
	id, err := LoadOrCreateIdentity(st)
	if err != nil {
		t.Fatal(err)
	}
	c := NewClient(link, id, st, NewHTTPClient(link.TLSPin, 10*time.Second))
	ctx := context.Background()

	snap, err := c.Snapshot(ctx)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	var from, to string
	for _, p := range snap.Phones {
		if p.Enabled {
			from = p.Number
			break
		}
	}
	if len(snap.Roles) > 0 {
		to = snap.Roles[0].Number
	}
	t.Logf("snapshot: %d roles, %d phones, pbx_up=%v; dial %s -> %s", len(snap.Roles), len(snap.Phones), snap.Node.PbxUp, from, to)
	if snap.Node.PbxUp {
		t.Skip("Tailgate's PBX is up: this test would place a real call")
	}

	seqBefore := mustSeq(t, st)
	by := DialBy{Name: "Live Test", Callsign: "N0CALL", Licensed: true}
	ref := NewDialRef()
	for i := range 2 { // the same refused ref may be sent again: 503 again, not a replay
		_, err = c.Dial(ctx, DialRequest{From: from, To: to, By: by, Ref: ref})
		var ae *APIError
		if !errors.As(err, &ae) {
			t.Fatalf("dial %d: want *APIError, got %v", i, err)
		}
		t.Logf("dial %d: status=%d signed=%v field=%q message=%q", i, ae.Status, ae.Signed, ae.Field, ae.Message)
		if ae.Status != 503 || !ae.Signed || ae.Message != "The phone system is offline: use the radio net." {
			t.Errorf("dial %d: got %+v", i, ae)
		}
	}
	if got := mustSeq(t, st); got != seqBefore+2 {
		t.Errorf("seq_out %d -> %d, want +2 (no 409 loop)", seqBefore, got)
	}

	_, err = c.Dial(ctx, DialRequest{From: "9999", To: to, By: by, Ref: NewDialRef()})
	var ae *APIError
	if !errors.As(err, &ae) {
		t.Fatalf("bad from: want *APIError, got %v", err)
	}
	t.Logf("bad from: status=%d signed=%v field=%q message=%q", ae.Status, ae.Signed, ae.Field, ae.Message)
	if ae.Status != 400 || ae.Field != "from" {
		t.Errorf("bad from: got %+v", ae)
	}
}

func mustSeq(t *testing.T, st *store.SQLiteStore) int64 {
	t.Helper()
	l, err := st.LoadTailgateLink()
	if err != nil || l == nil {
		t.Fatalf("load link: %v", err)
	}
	return l.SeqOut
}
