package netcontrol

import (
	"errors"
	"testing"

	"github.com/narvel/nymeria/internal/store"
)

func TestReCheckIn(t *testing.T) {
	setup := func(t *testing.T) (*Manager, string, *store.NetCheckIn) {
		t.Helper()
		mgr := newTestManager(t)
		n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
		mgr.OpenNet(n.ID)
		ci, err := mgr.CheckIn(n.ID, "KG4YFA", "", CatSAG)
		if err != nil {
			t.Fatalf("CheckIn: %v", err)
		}
		ci.TacticalCall = "SAG 4"
		ci.OperatorName = "Josh"
		if _, err := mgr.UpdateCheckIn(*ci); err != nil {
			t.Fatalf("UpdateCheckIn: %v", err)
		}
		return mgr, n.ID, ci
	}

	t.Run("new check-in carries tactical call, name and category", func(t *testing.T) {
		mgr, netID, old := setup(t)
		if err := mgr.CheckOut(netID, old.ID); err != nil {
			t.Fatalf("CheckOut: %v", err)
		}
		got, err := mgr.ReCheckIn(netID, old.ID)
		if err != nil {
			t.Fatalf("ReCheckIn: %v", err)
		}
		if got.ID == old.ID {
			t.Error("want a new check-in, got the old id back")
		}
		if got.Status != OpAvailable || got.CheckedOutAt != nil {
			t.Errorf("new check-in: status %q, checkedOutAt %v; want available, nil", got.Status, got.CheckedOutAt)
		}
		if got.Callsign != "KG4YFA" || got.TacticalCall != "SAG 4" || got.OperatorName != "Josh" || got.Category != CatSAG {
			t.Errorf("carried fields: %+v", got)
		}
		cis := mgr.GetCheckIns(netID)
		if len(cis) != 2 {
			t.Fatalf("want old + new check-in, got %d", len(cis))
		}
		for _, c := range cis {
			if c.ID == old.ID && c.Status != OpReleased {
				t.Errorf("old check-in status %q, want released (history kept)", c.Status)
			}
		}
	})

	t.Run("refuses a check-in that isn't checked out", func(t *testing.T) {
		mgr, netID, old := setup(t)
		if _, err := mgr.ReCheckIn(netID, old.ID); !errors.Is(err, ErrNotCheckedOut) {
			t.Errorf("err = %v, want ErrNotCheckedOut", err)
		}
	})

	t.Run("refuses when the callsign is already checked in again", func(t *testing.T) {
		mgr, netID, old := setup(t)
		mgr.CheckOut(netID, old.ID)
		if _, err := mgr.ReCheckIn(netID, old.ID); err != nil {
			t.Fatalf("first ReCheckIn: %v", err)
		}
		if _, err := mgr.ReCheckIn(netID, old.ID); !errors.Is(err, ErrAlreadyCheckedIn) {
			t.Errorf("second ReCheckIn err = %v, want ErrAlreadyCheckedIn", err)
		}
		if n := len(mgr.GetCheckIns(netID)); n != 2 {
			t.Errorf("check-ins = %d, want 2 (no duplicate)", n)
		}
	})

	t.Run("unknown check-in and unknown net", func(t *testing.T) {
		mgr, netID, _ := setup(t)
		if _, err := mgr.ReCheckIn(netID, "nope"); err == nil {
			t.Error("unknown check-in: want error")
		}
		if _, err := mgr.ReCheckIn("nope", "nope"); err == nil {
			t.Error("unknown net: want error")
		}
	})
}
