package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
)

func TestReCheckInEndpoint(t *testing.T) {
	srv, netMgr, _, sessMgr := newTestRideServer(t)
	n, err := netMgr.CreateNet(store.Net{Name: "Net"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	netMgr.OpenNet(n.ID)
	ci, err := netMgr.CheckIn(n.ID, "KG4YFA", "", "")
	if err != nil {
		t.Fatalf("CheckIn: %v", err)
	}
	_, opToken := userWithRole(t, sessMgr, "OP", session.RoleOperator)
	_, obsToken := userWithRole(t, sessMgr, "OBS", session.RoleObserver)
	path := "/api/nets/" + n.ID + "/checkin/" + ci.ID + "/recheckin"

	if w := doJSON(t, srv, "POST", path, opToken, nil); w.Code != http.StatusConflict {
		t.Errorf("still checked in: %d, want 409 (%s)", w.Code, w.Body.String())
	}
	if w := doJSON(t, srv, "POST", "/api/nets/"+n.ID+"/checkout/"+ci.ID, opToken, nil); w.Code != 200 {
		t.Fatalf("checkout = %d", w.Code)
	}
	if w := doJSON(t, srv, "POST", path, obsToken, nil); w.Code != http.StatusForbidden {
		t.Errorf("observer: %d, want 403", w.Code)
	}
	w := doJSON(t, srv, "POST", path, opToken, nil)
	if w.Code != http.StatusCreated {
		t.Fatalf("recheckin = %d, want 201 (%s)", w.Code, w.Body.String())
	}
	var got store.NetCheckIn
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ID == "" || got.ID == ci.ID || got.Callsign != "KG4YFA" || got.Status != "available" {
		t.Errorf("new check-in: %+v", got)
	}
	if w := doJSON(t, srv, "POST", path, opToken, nil); w.Code != http.StatusConflict {
		t.Errorf("second recheckin: %d, want 409", w.Code)
	}
	if w := doJSON(t, srv, "POST", "/api/nets/"+n.ID+"/checkin/nope/recheckin", opToken, nil); w.Code != http.StatusNotFound {
		t.Errorf("unknown check-in: %d, want 404", w.Code)
	}
}
