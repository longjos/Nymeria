package netcontrol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/config"
	"github.com/narvel/nymeria/internal/netprofile"
	"github.com/narvel/nymeria/internal/station"
	"github.com/narvel/nymeria/internal/store"
)

// eventTypesContain drains every pending event and reports whether any of
// them has the given type. logEvent always emits its own
// EventTimelineEntry alongside a caller's more specific event, so tests
// that call it must check membership rather than assume a fixed position.
func eventTypesContain(mgr *Manager, want string) bool {
	found := false
	for {
		select {
		case evt := <-mgr.Events():
			if evt.Type == want {
				found = true
			}
		default:
			return found
		}
	}
}

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	return NewManager(s, tracker)
}

func TestRootCallsign(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"KD7BBC", "KD7BBC"},
		{"KD7BBC-9", "KD7BBC"},
		{"KD7BBC-15", "KD7BBC"},
		{"W1AW", "W1AW"},
		{"W1AW-0", "W1AW"},
		{"N0CALL-1", "N0CALL"},
	}

	for _, tt := range tests {
		got := RootCallsign(tt.input)
		if got != tt.want {
			t.Errorf("RootCallsign(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestNetLifecycle(t *testing.T) {
	mgr := newTestManager(t)

	// Create
	n, err := mgr.CreateNet(store.Net{
		Name:        "Emergency Net",
		Frequency:   "146.520 MHz",
		NCSCallsign: "KD7BBC",
		NCSUserID:   "user-1",
	})
	if err != nil {
		t.Fatalf("CreateNet failed: %v", err)
	}
	if n.ID == "" {
		t.Error("expected non-empty ID")
	}
	if n.Status != StatusDraft {
		t.Errorf("status: got %q, want %q", n.Status, StatusDraft)
	}

	// Open
	if err := mgr.OpenNet(n.ID); err != nil {
		t.Fatalf("OpenNet failed: %v", err)
	}
	opened, ok := mgr.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found after open")
	}
	if opened.Status != StatusOpen {
		t.Errorf("status: got %q, want %q", opened.Status, StatusOpen)
	}
	if opened.OpenedAt == nil {
		t.Error("openedAt should be set")
	}

	// ActiveNet
	active := mgr.ActiveNet()
	if active == nil {
		t.Fatal("expected active net")
	}
	if active.ID != n.ID {
		t.Errorf("active net ID: got %q, want %q", active.ID, n.ID)
	}

	// Close
	closedNet, summary, err := mgr.CloseNet(n.ID)
	if err != nil {
		t.Fatalf("CloseNet failed: %v", err)
	}
	if closedNet.Status != StatusClosed {
		t.Errorf("status: got %q, want %q", closedNet.Status, StatusClosed)
	}
	if closedNet.ClosedAt == nil {
		t.Error("closedAt should be set")
	}
	if summary == nil {
		t.Fatal("expected summary")
	}
	if summary.Name != "Emergency Net" {
		t.Errorf("summary name: got %q, want %q", summary.Name, "Emergency Net")
	}

	// After close, no active net.
	if mgr.ActiveNet() != nil {
		t.Error("expected no active net after close")
	}
}

func TestCreateNetValidation(t *testing.T) {
	mgr := newTestManager(t)

	_, err := mgr.CreateNet(store.Net{Name: ""})
	if err == nil {
		t.Error("expected error for empty name")
	}

	_, err = mgr.CreateNet(store.Net{Name: "   "})
	if err == nil {
		t.Error("expected error for whitespace-only name")
	}
}

// TestCreateNetWxSlicesNeverNil: a create request that (as every real one
// does — the "new net" form has no weather-watch fields) leaves
// WxExtraZones/WxInterruptEvents unset must not hand the caller `null` for
// either. Unlike SetWxWatch (which already normalizes with
// append([]string{}, ...)), CreateNet used to return and cache the raw
// zero-value nil slices verbatim — GetNet/GetNets read straight from that
// same in-memory cache, so every GET /nets and GET /nets/{id} would echo
// `null` for the life of the process, until a restart reloaded from SQLite
// (whose LoadNet/LoadNets already normalize). TS declares both fields
// non-optional string[].
func TestCreateNetWxSlicesNeverNil(t *testing.T) {
	mgr := newTestManager(t)

	n, err := mgr.CreateNet(store.Net{Name: "Test Net"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	if n.WxExtraZones == nil {
		t.Error("CreateNet result: WxExtraZones = nil, want non-nil empty slice")
	}
	if n.WxInterruptEvents == nil {
		t.Error("CreateNet result: WxInterruptEvents = nil, want non-nil empty slice")
	}

	// The bug was specifically that the in-memory cache (read by GetNet/
	// GetNets, not just the create response) kept the nil slices.
	cached, ok := mgr.GetNet(n.ID)
	if !ok {
		t.Fatal("GetNet: not found")
	}
	if cached.WxExtraZones == nil {
		t.Error("GetNet: WxExtraZones = nil, want non-nil empty slice")
	}
	if cached.WxInterruptEvents == nil {
		t.Error("GetNet: WxInterruptEvents = nil, want non-nil empty slice")
	}
}

func TestCheckInBasic(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, err := mgr.CheckIn(n.ID, "KD7BBC", "routine", "")
	if err != nil {
		t.Fatalf("CheckIn failed: %v", err)
	}
	if ci.Callsign != "KD7BBC" {
		t.Errorf("callsign: got %q, want %q", ci.Callsign, "KD7BBC")
	}
	if ci.Traffic != TrafficRoutine {
		t.Errorf("traffic: got %q, want %q", ci.Traffic, TrafficRoutine)
	}
	if ci.Status != OpAvailable {
		t.Errorf("status: got %q, want %q", ci.Status, OpAvailable)
	}

	cis := mgr.GetCheckIns(n.ID)
	if len(cis) != 1 {
		t.Fatalf("expected 1 check-in, got %d", len(cis))
	}
}

func TestCheckInCallsignNormalization(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "  kd7bbc  ", "", "")
	if ci.Callsign != "KD7BBC" {
		t.Errorf("callsign should be uppercased and trimmed: got %q", ci.Callsign)
	}
	if ci.Traffic != TrafficNone {
		t.Errorf("traffic should default to none: got %q", ci.Traffic)
	}
}

func TestCheckInValidation(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	_, err := mgr.CheckIn(n.ID, "", "", "")
	if err == nil {
		t.Error("expected error for empty callsign")
	}

	_, err = mgr.CheckIn("nonexistent", "KD7BBC", "", "")
	if err == nil {
		t.Error("expected error for nonexistent net")
	}
}

func TestCheckInAutoPopulateFromTracker(t *testing.T) {
	mgr := newTestManager(t)

	// Add a station to the tracker.
	mgr.tracker.Update(station.Station{
		Callsign:  "KD7BBC",
		SSID:      0,
		LastHeard: time.Now(),
		Position: &station.Position{
			Lat: 34.0522,
			Lon: -118.2437,
		},
		Comment: "Mobile",
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	if ci.Lat == nil || *ci.Lat != 34.0522 {
		t.Errorf("lat should be auto-populated from tracker: got %v", ci.Lat)
	}
	if ci.Lon == nil || *ci.Lon != -118.2437 {
		t.Errorf("lon should be auto-populated from tracker: got %v", ci.Lon)
	}
}

func TestUpdateCheckIn(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")

	// Update status.
	ci.Status = OpAssigned
	updated, err := mgr.UpdateCheckIn(*ci)
	if err != nil {
		t.Fatalf("UpdateCheckIn failed: %v", err)
	}
	if updated.Status != OpAssigned {
		t.Errorf("status: got %q, want %q", updated.Status, OpAssigned)
	}
}

func TestCheckOut(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")

	if err := mgr.CheckOut(n.ID, ci.ID); err != nil {
		t.Fatalf("CheckOut failed: %v", err)
	}

	cis := mgr.GetCheckIns(n.ID)
	if len(cis) != 1 {
		t.Fatalf("expected 1 check-in, got %d", len(cis))
	}
	if cis[0].Status != OpReleased {
		t.Errorf("status: got %q, want %q", cis[0].Status, OpReleased)
	}
	if cis[0].CheckedOutAt == nil {
		t.Error("checkedOutAt should be set")
	}
}

func TestMissionCRUD(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	// Create
	m, err := mgr.CreateMission(store.NetMission{
		NetID:    n.ID,
		Title:    "Deploy to shelter",
		Priority: "priority",
	})
	if err != nil {
		t.Fatalf("CreateMission failed: %v", err)
	}
	if m.ID == "" {
		t.Error("expected non-empty mission ID")
	}
	if m.Status != "open" {
		t.Errorf("status: got %q, want %q", m.Status, "open")
	}

	// Update
	m.Status = "complete"
	updated, err := mgr.UpdateMission(*m)
	if err != nil {
		t.Fatalf("UpdateMission failed: %v", err)
	}
	if updated.Status != "complete" {
		t.Errorf("status: got %q, want %q", updated.Status, "complete")
	}
	if updated.CompletedAt == nil {
		t.Error("completedAt should be set when status is complete")
	}

	missions := mgr.GetMissions(n.ID)
	if len(missions) != 1 {
		t.Fatalf("expected 1 mission, got %d", len(missions))
	}
}

func TestMissionValidation(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	_, err := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: ""})
	if err == nil {
		t.Error("expected error for empty mission title")
	}
}

func TestAddNote(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	note, err := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Alice",
		Content:    "Good signal from shelter",
	})
	if err != nil {
		t.Fatalf("AddNote failed: %v", err)
	}
	if note.ID == "" {
		t.Error("expected non-empty note ID")
	}

	notes, err := mgr.GetNotes(n.ID)
	if err != nil {
		t.Fatalf("GetNotes failed: %v", err)
	}
	if len(notes) != 1 {
		t.Fatalf("expected 1 note, got %d", len(notes))
	}
}

func TestNoteValidation(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	_, err := mgr.AddNote(store.NetNote{NetID: n.ID, Content: ""})
	if err == nil {
		t.Error("expected error for empty note content")
	}
}

func TestTransferNCS(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{
		Name:        "Test Net",
		NCSCallsign: "KD7BBC",
		NCSUserID:   "user-1",
	})
	mgr.OpenNet(n.ID)

	if err := mgr.TransferNCS(n.ID, "W1AW", "user-2"); err != nil {
		t.Fatalf("TransferNCS failed: %v", err)
	}

	updated, _ := mgr.GetNet(n.ID)
	if updated.NCSCallsign != "W1AW" {
		t.Errorf("NCS callsign: got %q, want %q", updated.NCSCallsign, "W1AW")
	}
	if updated.NCSUserID != "user-2" {
		t.Errorf("NCS user ID: got %q, want %q", updated.NCSUserID, "user-2")
	}
}

func TestSearchOperators(t *testing.T) {
	mgr := newTestManager(t)

	// Add stations.
	mgr.tracker.Update(station.Station{Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now()})
	mgr.tracker.Update(station.Station{Callsign: "KD7BBC", SSID: 9, LastHeard: time.Now()})
	mgr.tracker.Update(station.Station{Callsign: "W1AW", SSID: 0, LastHeard: time.Now()})

	tests := []struct {
		query string
		want  int
	}{
		{"KD7", 1},
		{"YFA", 1}, // Substring match, not just prefix.
		{"W1AW", 1},
		{"", 0},
		{"ZZZZZ", 0},
	}

	for _, tt := range tests {
		results := mgr.SearchOperators(tt.query)
		if len(results) != tt.want {
			t.Errorf("SearchOperators(%q): got %d results, want %d", tt.query, len(results), tt.want)
		}
	}
}

func TestTimelineEvents(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	// Drain events channel.
	drainEvents(mgr)

	mgr.CheckIn(n.ID, "KD7BBC", "routine", "")
	drainEvents(mgr)

	events, err := mgr.GetEvents(n.ID)
	if err != nil {
		t.Fatalf("GetEvents failed: %v", err)
	}

	// Should have: net_opened, checkin
	if len(events) < 2 {
		t.Errorf("expected at least 2 timeline events, got %d", len(events))
	}

	// Verify event types.
	types := make(map[string]bool)
	for _, e := range events {
		types[e.Type] = true
	}
	if !types["net_opened"] {
		t.Error("expected net_opened event")
	}
	if !types["checkin"] {
		t.Error("expected checkin event")
	}
}

func TestLoadPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	// Create and populate.
	mgr1 := NewManager(s, tracker)
	n, _ := mgr1.CreateNet(store.Net{Name: "Persist Test"})
	mgr1.OpenNet(n.ID)
	mgr1.CheckIn(n.ID, "KD7BBC", "routine", "")
	mgr1.CreateMission(store.NetMission{NetID: n.ID, Title: "Test Mission"})

	// Create new manager and load from store.
	mgr2 := NewManager(s, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	net, ok := mgr2.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found after reload")
	}
	if net.Name != "Persist Test" {
		t.Errorf("name: got %q, want %q", net.Name, "Persist Test")
	}

	cis := mgr2.GetCheckIns(n.ID)
	if len(cis) != 1 {
		t.Errorf("expected 1 check-in after reload, got %d", len(cis))
	}

	missions := mgr2.GetMissions(n.ID)
	if len(missions) != 1 {
		t.Errorf("expected 1 mission after reload, got %d", len(missions))
	}

	s.Close()
}

func TestCheckInSourceAprs(t *testing.T) {
	mgr := newTestManager(t)

	// Add station with position to tracker.
	mgr.tracker.Update(station.Station{
		Callsign:  "KD7BBC",
		SSID:      0,
		LastHeard: time.Now(),
		Position: &station.Position{
			Lat: 34.0522,
			Lon: -118.2437,
		},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	if ci.Source != "aprs" {
		t.Errorf("source: got %q, want %q", ci.Source, "aprs")
	}
}

func TestCheckInSourceVoice(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	// Unknown station — no tracker entry.
	ci, _ := mgr.CheckIn(n.ID, "UNKNOWN", "", "")
	if ci.Source != "voice" {
		t.Errorf("source: got %q, want %q", ci.Source, "voice")
	}
}

func TestAssignMission(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	drainEvents(mgr)

	updated, err := mgr.AssignMission(n.ID, ci.ID, m.ID)
	if err != nil {
		t.Fatalf("AssignMission failed: %v", err)
	}
	if len(updated.MissionIDs) != 1 || updated.MissionIDs[0] != m.ID {
		t.Errorf("missionIds: got %v, want [%s]", updated.MissionIDs, m.ID)
	}
	if updated.Status != OpAssigned {
		t.Errorf("status: got %q, want %q", updated.Status, OpAssigned)
	}
}

func TestAssignMultipleMissions(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m1, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission A"})
	m2, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission B"})
	drainEvents(mgr)

	mgr.AssignMission(n.ID, ci.ID, m1.ID)
	updated, err := mgr.AssignMission(n.ID, ci.ID, m2.ID)
	if err != nil {
		t.Fatalf("AssignMission second failed: %v", err)
	}
	if len(updated.MissionIDs) != 2 {
		t.Fatalf("expected 2 mission IDs, got %d", len(updated.MissionIDs))
	}
	if updated.MissionIDs[0] != m1.ID || updated.MissionIDs[1] != m2.ID {
		t.Errorf("missionIds: got %v, want [%s %s]", updated.MissionIDs, m1.ID, m2.ID)
	}
}

func TestAssignMissionRejectDuplicate(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	drainEvents(mgr)

	mgr.AssignMission(n.ID, ci.ID, m.ID)
	_, err := mgr.AssignMission(n.ID, ci.ID, m.ID)
	if err == nil {
		t.Error("expected error for duplicate assignment")
	}
}

func TestUnassignSpecificMission(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m1, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission A"})
	m2, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission B"})
	mgr.AssignMission(n.ID, ci.ID, m1.ID)
	mgr.AssignMission(n.ID, ci.ID, m2.ID)
	drainEvents(mgr)

	updated, err := mgr.UnassignMission(n.ID, ci.ID, m1.ID)
	if err != nil {
		t.Fatalf("UnassignMission failed: %v", err)
	}
	if len(updated.MissionIDs) != 1 || updated.MissionIDs[0] != m2.ID {
		t.Errorf("missionIds: got %v, want [%s]", updated.MissionIDs, m2.ID)
	}
	// Should still be assigned (has one mission left).
	if updated.Status != OpAssigned {
		t.Errorf("status: got %q, want %q", updated.Status, OpAssigned)
	}
}

func TestUnassignLastMissionRestoresAvailable(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	mgr.AssignMission(n.ID, ci.ID, m.ID)
	drainEvents(mgr)

	updated, err := mgr.UnassignMission(n.ID, ci.ID, m.ID)
	if err != nil {
		t.Fatalf("UnassignMission failed: %v", err)
	}
	if len(updated.MissionIDs) != 0 {
		t.Errorf("missionIds should be empty, got %v", updated.MissionIDs)
	}
	if updated.Status != OpAvailable {
		t.Errorf("status: got %q, want %q", updated.Status, OpAvailable)
	}
}

func TestUnassignAllMissions(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m1, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission A"})
	m2, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission B"})
	mgr.AssignMission(n.ID, ci.ID, m1.ID)
	mgr.AssignMission(n.ID, ci.ID, m2.ID)
	drainEvents(mgr)

	updated, err := mgr.UnassignAllMissions(n.ID, ci.ID)
	if err != nil {
		t.Fatalf("UnassignAllMissions failed: %v", err)
	}
	if len(updated.MissionIDs) != 0 {
		t.Errorf("missionIds should be empty, got %v", updated.MissionIDs)
	}
	if updated.Status != OpAvailable {
		t.Errorf("status: got %q, want %q", updated.Status, OpAvailable)
	}
}

func TestExportRosterCSV(t *testing.T) {
	checkIns := []store.NetCheckIn{
		{
			Callsign:     "KD7BBC",
			TacticalCall: "Shelter-1",
			OperatorName: "Bob",
			Status:       "available",
			Traffic:      "routine",
			Source:       "aprs",
			Location:     "Downtown",
			CheckedInAt:  time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			LastHeard:    time.Date(2024, 1, 1, 12, 30, 0, 0, time.UTC),
		},
	}

	var buf bytes.Buffer
	if err := ExportRosterCSV(&buf, checkIns, nil); err != nil {
		t.Fatalf("ExportRosterCSV failed: %v", err)
	}

	csv := buf.String()
	if !strings.Contains(csv, "callsign,tacticalCall,operatorName") {
		t.Error("CSV missing header")
	}
	if !strings.Contains(csv, "KD7BBC") {
		t.Error("CSV missing operator data")
	}
	if !strings.Contains(csv, "Shelter-1") {
		t.Error("CSV missing tacticalCall")
	}
	if !strings.Contains(csv, "aprs") {
		t.Error("CSV missing source field")
	}
}

// --- Tracked Devices Tests ---

func TestDiscoverDevicesSSID(t *testing.T) {
	mgr := newTestManager(t)

	// Add multiple SSID variants.
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 4, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.1, Lon: -118.1},
	})
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 7, LastHeard: time.Now().Add(time.Minute),
		Position: &station.Position{Lat: 34.2, Lon: -118.2},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, err := mgr.CheckIn(n.ID, "KG4YFA", "", "")
	if err != nil {
		t.Fatalf("CheckIn failed: %v", err)
	}

	if len(ci.TrackedStations) != 3 {
		t.Fatalf("expected 3 auto-linked devices, got %d", len(ci.TrackedStations))
	}
	for _, ts := range ci.TrackedStations {
		if !ts.AutoLinked {
			t.Errorf("expected all devices to be auto-linked, got %+v", ts)
		}
	}
}

func TestDiscoverDevicesNone(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, err := mgr.CheckIn(n.ID, "UNKNOWN", "", "")
	if err != nil {
		t.Fatalf("CheckIn failed: %v", err)
	}

	if len(ci.TrackedStations) != 0 {
		t.Errorf("expected 0 tracked stations for unknown callsign, got %d", len(ci.TrackedStations))
	}
}

func TestAddTrackedStationManual(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	drainEvents(mgr)

	updated, err := mgr.AddTrackedStation(n.ID, ci.ID, "A2SV-4")
	if err != nil {
		t.Fatalf("AddTrackedStation failed: %v", err)
	}

	if len(updated.TrackedStations) != 1 {
		t.Fatalf("expected 1 tracked station, got %d", len(updated.TrackedStations))
	}
	ts := updated.TrackedStations[0]
	if ts.Callsign != "A2SV-4" {
		t.Errorf("callsign: got %q, want %q", ts.Callsign, "A2SV-4")
	}
	if ts.AutoLinked {
		t.Error("manually added station should not be auto-linked")
	}
}

func TestAddTrackedStationDuplicate(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	drainEvents(mgr)

	mgr.AddTrackedStation(n.ID, ci.ID, "A2SV-4")
	_, err := mgr.AddTrackedStation(n.ID, ci.ID, "A2SV-4")
	if err == nil {
		t.Error("expected error for duplicate station")
	}
}

func TestRemoveTrackedStation(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	drainEvents(mgr)

	mgr.AddTrackedStation(n.ID, ci.ID, "A2SV-4")
	mgr.AddTrackedStation(n.ID, ci.ID, "KD7BBC-7")
	drainEvents(mgr)

	updated, err := mgr.RemoveTrackedStation(n.ID, ci.ID, "A2SV-4")
	if err != nil {
		t.Fatalf("RemoveTrackedStation failed: %v", err)
	}

	if len(updated.TrackedStations) != 1 {
		t.Fatalf("expected 1 tracked station after removal, got %d", len(updated.TrackedStations))
	}
	if updated.TrackedStations[0].Callsign != "KD7BBC-7" {
		t.Errorf("remaining station: got %q, want %q", updated.TrackedStations[0].Callsign, "KD7BBC-7")
	}

	// Verify index cleanup.
	mgr.mu.RLock()
	_, inIndex := mgr.trackedIndex["A2SV-4"]
	mgr.mu.RUnlock()
	if inIndex {
		t.Error("removed station should not be in trackedIndex")
	}
}

func TestOnStationUpdatePosition(t *testing.T) {
	mgr := newTestManager(t)

	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 4, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KG4YFA", "", "")
	drainEvents(mgr)

	// Update the tracked station in the tracker.
	newTime := time.Now().Add(5 * time.Minute)
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 4, LastHeard: newTime,
		Position: &station.Position{Lat: 35.0, Lon: -119.0},
	})

	mgr.OnStationUpdate("KG4YFA-4", &station.Position{Lat: 35.0, Lon: -119.0}, newTime)
	drainEvents(mgr)

	cis := mgr.GetCheckIns(n.ID)
	found := false
	for _, c := range cis {
		if c.ID == ci.ID {
			found = true
			if c.Lat == nil || *c.Lat != 35.0 {
				t.Errorf("lat should be updated to 35.0, got %v", c.Lat)
			}
			if c.Lon == nil || *c.Lon != -119.0 {
				t.Errorf("lon should be updated to -119.0, got %v", c.Lon)
			}
		}
	}
	if !found {
		t.Fatal("check-in not found after station update")
	}
}

func TestOnStationUpdateBestPosition(t *testing.T) {
	mgr := newTestManager(t)

	older := time.Now()
	newer := time.Now().Add(time.Minute)

	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: older,
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 7, LastHeard: newer,
		Position: &station.Position{Lat: 35.0, Lon: -119.0},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KG4YFA", "", "")
	drainEvents(mgr)

	// The best position should be from the most recently heard device.
	if ci.Lat == nil || *ci.Lat != 35.0 {
		t.Errorf("lat should be 35.0 (most recent), got %v", ci.Lat)
	}
}

func TestOnStationUpdateIgnoresUntracked(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")
	drainEvents(mgr)

	// Call with an untracked station — should be a no-op (no panic).
	mgr.OnStationUpdate("UNKNOWN-5", &station.Position{Lat: 40.0, Lon: -80.0}, time.Now())
}

func TestOnStationUpdateIgnoresReleased(t *testing.T) {
	mgr := newTestManager(t)

	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KG4YFA", "", "")
	drainEvents(mgr)

	mgr.CheckOut(n.ID, ci.ID)
	drainEvents(mgr)

	// Update tracked station after checkout — should be no-op.
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now().Add(10 * time.Minute),
		Position: &station.Position{Lat: 99.0, Lon: -99.0},
	})
	mgr.OnStationUpdate("KG4YFA", &station.Position{Lat: 99.0, Lon: -99.0}, time.Now().Add(10*time.Minute))

	cis := mgr.GetCheckIns(n.ID)
	for _, c := range cis {
		if c.ID == ci.ID && c.Lat != nil && *c.Lat == 99.0 {
			t.Error("position should NOT be updated for released operator")
		}
	}
}

func TestCheckOutCleansIndex(t *testing.T) {
	mgr := newTestManager(t)

	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})
	mgr.tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 4, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.1, Lon: -118.1},
	})

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KG4YFA", "", "")
	drainEvents(mgr)

	// Verify index has entries.
	mgr.mu.RLock()
	preCount := len(mgr.trackedIndex)
	mgr.mu.RUnlock()
	if preCount == 0 {
		t.Fatal("trackedIndex should have entries before checkout")
	}

	mgr.CheckOut(n.ID, ci.ID)
	drainEvents(mgr)

	// Verify index is cleaned.
	mgr.mu.RLock()
	postCount := len(mgr.trackedIndex)
	mgr.mu.RUnlock()
	if postCount != 0 {
		t.Errorf("expected 0 tracked index entries after checkout, got %d", postCount)
	}
}

func TestTrackedStationsRoundtrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer s.Close()

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	// Add tracked station.
	tracker.Update(station.Station{
		Callsign: "KG4YFA", SSID: 0, LastHeard: time.Now(),
		Position: &station.Position{Lat: 34.0, Lon: -118.0},
	})

	// Create and populate.
	mgr1 := NewManager(s, tracker)
	n, _ := mgr1.CreateNet(store.Net{Name: "Roundtrip"})
	mgr1.OpenNet(n.ID)
	ci, _ := mgr1.CheckIn(n.ID, "KG4YFA", "", "")
	mgr1.AddTrackedStation(n.ID, ci.ID, "A2SV-4")

	// Create new manager and load.
	mgr2 := NewManager(s, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	cis := mgr2.GetCheckIns(n.ID)
	if len(cis) != 1 {
		t.Fatalf("expected 1 check-in, got %d", len(cis))
	}
	if len(cis[0].TrackedStations) < 2 {
		t.Fatalf("expected at least 2 tracked stations after reload, got %d", len(cis[0].TrackedStations))
	}

	// Verify index was rebuilt.
	mgr2.mu.RLock()
	_, inIndex := mgr2.trackedIndex["A2SV-4"]
	mgr2.mu.RUnlock()
	if !inIndex {
		t.Error("A2SV-4 should be in trackedIndex after reload")
	}
}

// --- Auto-Unassign on Mission Completion Tests ---

func TestCompleteMissionAutoUnassigns(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci1, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	ci2, _ := mgr.CheckIn(n.ID, "W1AW", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	mgr.AssignMission(n.ID, ci1.ID, m.ID)
	mgr.AssignMission(n.ID, ci2.ID, m.ID)
	drainEvents(mgr)

	// Complete the mission.
	m.Status = "complete"
	_, err := mgr.UpdateMission(*m)
	if err != nil {
		t.Fatalf("UpdateMission failed: %v", err)
	}
	drainEvents(mgr)

	// Both operators should be unassigned and available.
	cis := mgr.GetCheckIns(n.ID)
	for _, ci := range cis {
		if ci.ID == ci1.ID || ci.ID == ci2.ID {
			if len(ci.MissionIDs) != 0 {
				t.Errorf("%s should have no mission IDs, got %v", ci.Callsign, ci.MissionIDs)
			}
			if ci.Status != OpAvailable {
				t.Errorf("%s status should be %q, got %q", ci.Callsign, OpAvailable, ci.Status)
			}
		}
	}
}

func TestCompleteMissionKeepsOtherMissions(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m1, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission A"})
	m2, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Mission B"})
	mgr.AssignMission(n.ID, ci.ID, m1.ID)
	mgr.AssignMission(n.ID, ci.ID, m2.ID)
	drainEvents(mgr)

	// Complete mission A only.
	m1.Status = "complete"
	mgr.UpdateMission(*m1)
	drainEvents(mgr)

	// Operator should still have mission B and remain assigned.
	cis := mgr.GetCheckIns(n.ID)
	for _, c := range cis {
		if c.ID == ci.ID {
			if len(c.MissionIDs) != 1 || c.MissionIDs[0] != m2.ID {
				t.Errorf("expected only mission B (%s), got %v", m2.ID, c.MissionIDs)
			}
			if c.Status != OpAssigned {
				t.Errorf("status should remain %q, got %q", OpAssigned, c.Status)
			}
		}
	}
}

func TestCompleteMissionLogsEvents(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci1, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	ci2, _ := mgr.CheckIn(n.ID, "W1AW", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	mgr.AssignMission(n.ID, ci1.ID, m.ID)
	mgr.AssignMission(n.ID, ci2.ID, m.ID)
	drainEvents(mgr)

	m.Status = "complete"
	mgr.UpdateMission(*m)
	drainEvents(mgr)

	events, err := mgr.GetEvents(n.ID)
	if err != nil {
		t.Fatalf("GetEvents failed: %v", err)
	}

	// Look for auto-unassign events in the timeline.
	autoUnassignCount := 0
	for _, e := range events {
		if e.Type == "assignment" && strings.Contains(e.Summary, "auto-unassigned") {
			autoUnassignCount++
		}
	}
	if autoUnassignCount != 2 {
		t.Errorf("expected 2 auto-unassign events, got %d", autoUnassignCount)
	}
}

func TestCompleteMissionNoOpWhenNoOperators(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Unassigned Mission"})
	drainEvents(mgr)

	// Complete a mission with no operators assigned — should not error.
	m.Status = "complete"
	_, err := mgr.UpdateMission(*m)
	if err != nil {
		t.Fatalf("UpdateMission failed: %v", err)
	}
}

func TestCompleteMissionSkipsReleased(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	mgr.AssignMission(n.ID, ci.ID, m.ID)
	drainEvents(mgr)

	// Check out the operator (releases them).
	mgr.CheckOut(n.ID, ci.ID)
	drainEvents(mgr)

	// Complete the mission — released operator should be untouched.
	m.Status = "complete"
	mgr.UpdateMission(*m)
	drainEvents(mgr)

	cis := mgr.GetCheckIns(n.ID)
	for _, c := range cis {
		if c.ID == ci.ID {
			if c.Status != OpReleased {
				t.Errorf("released operator status should remain %q, got %q", OpReleased, c.Status)
			}
		}
	}
}

// --- Enhanced Notes Tests ---

func TestAddNoteWithCategory(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	note, err := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Alice",
		Content:    "Rider down at mile 32",
		Category:   "medical",
		Severity:   "urgent",
	})
	if err != nil {
		t.Fatalf("AddNote failed: %v", err)
	}
	if note.Category != "medical" {
		t.Errorf("category: got %q, want %q", note.Category, "medical")
	}
	if note.Severity != "urgent" {
		t.Errorf("severity: got %q, want %q", note.Severity, "urgent")
	}

	// Verify it appears in timeline with category prefix.
	events, _ := mgr.GetEvents(n.ID)
	found := false
	for _, e := range events {
		if e.Type == "note" && strings.Contains(e.Summary, "[MEDICAL]") {
			found = true
		}
	}
	if !found {
		t.Error("expected timeline event with [MEDICAL] prefix")
	}
}

func TestAddNoteAutoPin(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	// Non-urgent should NOT be pinned.
	note1, _ := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Bob",
		Content:    "Routine update",
		Severity:   "routine",
	})
	if note1.Pinned {
		t.Error("non-urgent note should not be auto-pinned")
	}

	// Urgent SHOULD be auto-pinned.
	note2, _ := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Bob",
		Content:    "Subject located, requesting helicopter",
		Severity:   "urgent",
	})
	if !note2.Pinned {
		t.Error("urgent note should be auto-pinned")
	}

	// Verify pinned flag persists through store.
	notes, _ := mgr.GetNotes(n.ID)
	for _, nn := range notes {
		if nn.ID == note2.ID && !nn.Pinned {
			t.Error("pinned flag should persist in store")
		}
	}
}

func TestAddNoteDefaultCategory(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	// Empty category should default to "general".
	note, _ := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Bob",
		Content:    "General observation",
	})
	if note.Category != "general" {
		t.Errorf("category: got %q, want %q", note.Category, "general")
	}

	// Empty severity should default to "info".
	if note.Severity != "info" {
		t.Errorf("severity: got %q, want %q", note.Severity, "info")
	}
}

func TestAddNoteMissionAttachment(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	drainEvents(mgr)

	note, err := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		MissionID:  m.ID,
		AuthorID:   "user-1",
		AuthorName: "Alice",
		Content:    "Mission update: supplies delivered",
		Category:   "logistical",
	})
	if err != nil {
		t.Fatalf("AddNote with mission failed: %v", err)
	}
	if note.MissionID != m.ID {
		t.Errorf("missionId: got %q, want %q", note.MissionID, m.ID)
	}

	// Verify roundtrip from store.
	notes, _ := mgr.GetNotes(n.ID)
	found := false
	for _, nn := range notes {
		if nn.ID == note.ID && nn.MissionID == m.ID && nn.Category == "logistical" {
			found = true
		}
	}
	if !found {
		t.Error("note with missionId and category should persist")
	}
}

func TestAddNoteInvalidCategory(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	_, err := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Bob",
		Content:    "Test note",
		Category:   "invalid_category",
	})
	if err == nil {
		t.Error("expected error for invalid category")
	}
}

func TestSetOpsView(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Ops View Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	if err := mgr.SetOpsView(n.ID, 34.05, -118.24, 13); err != nil {
		t.Fatalf("SetOpsView failed: %v", err)
	}

	// Verify in-memory.
	updated, ok := mgr.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found after SetOpsView")
	}
	if updated.OpsViewLat == nil || *updated.OpsViewLat != 34.05 {
		t.Errorf("opsViewLat: got %v, want 34.05", updated.OpsViewLat)
	}
	if updated.OpsViewLon == nil || *updated.OpsViewLon != -118.24 {
		t.Errorf("opsViewLon: got %v, want -118.24", updated.OpsViewLon)
	}
	if updated.OpsViewZoom == nil || *updated.OpsViewZoom != 13 {
		t.Errorf("opsViewZoom: got %v, want 13", updated.OpsViewZoom)
	}

	// Verify event emitted.
	select {
	case evt := <-mgr.Events():
		if evt.Type != EventNetUpdated {
			t.Errorf("expected %s event, got %s", EventNetUpdated, evt.Type)
		}
	default:
		t.Error("expected EventNetUpdated to be emitted")
	}
}

func TestSetOpsViewNetNotFound(t *testing.T) {
	mgr := newTestManager(t)

	err := mgr.SetOpsView("nonexistent", 34.05, -118.24, 13)
	if err == nil {
		t.Error("expected error for nonexistent net")
	}
}

func TestSetWxWatch(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Wx Watch Net"})
	drainEvents(mgr)

	updated, err := mgr.SetWxWatch(n.ID, 15, []string{"MIZ056", "MIC081"}, true, true, []string{"Tornado Warning"})
	if err != nil {
		t.Fatalf("SetWxWatch failed: %v", err)
	}
	if updated.WxBufferMiles != 15 {
		t.Errorf("WxBufferMiles = %v, want 15", updated.WxBufferMiles)
	}
	if len(updated.WxExtraZones) != 2 {
		t.Errorf("WxExtraZones = %v, want 2 entries", updated.WxExtraZones)
	}
	if !updated.WxMuteAdvisories || !updated.WxInterruptCustom {
		t.Errorf("wx bools not set: %+v", updated)
	}
	if len(updated.WxInterruptEvents) != 1 || updated.WxInterruptEvents[0] != "Tornado Warning" {
		t.Errorf("WxInterruptEvents = %v", updated.WxInterruptEvents)
	}

	// Reflected via GetNet (the in-memory cache SetWxWatch mutated).
	cached, ok := mgr.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found after SetWxWatch")
	}
	if cached.WxBufferMiles != 15 {
		t.Errorf("GetNet WxBufferMiles = %v, want 15", cached.WxBufferMiles)
	}

	select {
	case evt := <-mgr.Events():
		if evt.Type != EventNetUpdated {
			t.Errorf("expected %s event, got %s", EventNetUpdated, evt.Type)
		}
	default:
		t.Error("expected EventNetUpdated to be emitted")
	}
}

func TestSetWxWatchNetNotFound(t *testing.T) {
	mgr := newTestManager(t)

	if _, err := mgr.SetWxWatch("nonexistent", 10, nil, false, false, nil); err == nil {
		t.Error("expected error for nonexistent net")
	}
}

func TestAddTimelineEvent(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Timeline Net"})
	drainEvents(mgr)

	if err := mgr.AddTimelineEvent(n.ID, EventWxAlert, "W8ABC", "Tornado Warning received IN"); err != nil {
		t.Fatalf("AddTimelineEvent failed: %v", err)
	}

	events, err := mgr.GetEvents(n.ID)
	if err != nil {
		t.Fatalf("GetEvents: %v", err)
	}
	found := false
	for _, e := range events {
		if e.Type == EventWxAlert && e.Callsign == "W8ABC" {
			found = true
		}
	}
	if !found {
		t.Errorf("wx_alert timeline event not persisted: %+v", events)
	}

	select {
	case evt := <-mgr.Events():
		if evt.Type != EventTimelineEntry {
			t.Errorf("expected %s event, got %s", EventTimelineEntry, evt.Type)
		}
	default:
		t.Error("expected EventTimelineEntry to be emitted")
	}
}

func TestAddTimelineEventNetNotFound(t *testing.T) {
	mgr := newTestManager(t)

	if err := mgr.AddTimelineEvent("nonexistent", EventWxAlert, "W8ABC", "should not persist"); err == nil {
		t.Error("expected error for nonexistent net")
	}
}

// TestAddTimelineEventWithDetails covers WP4's addition: same shape as
// AddTimelineEvent, plus a Details payload that must survive to the saved
// NetEvent and the emitted EventTimelineEntry.
func TestAddTimelineEventWithDetails(t *testing.T) {
	mgr := newTestManager(t)

	if err := mgr.AddTimelineEventWithDetails("nonexistent", EventTimelineEntry, "W8ABC", "should not persist", `{"bib":"412"}`); err == nil {
		t.Error("expected error for nonexistent net")
	}

	n, _ := mgr.CreateNet(store.Net{Name: "Timeline Details Net"})
	drainEvents(mgr)

	details := `{"bib":"412","withheld":true}`
	if err := mgr.AddTimelineEventWithDetails(n.ID, "medical_reported", "SAG 2", "MEDICAL from SAG 2", details); err != nil {
		t.Fatalf("AddTimelineEventWithDetails failed: %v", err)
	}

	events, err := mgr.GetEvents(n.ID)
	if err != nil {
		t.Fatalf("GetEvents: %v", err)
	}
	found := false
	for _, e := range events {
		if e.Type == "medical_reported" && e.Callsign == "SAG 2" {
			if e.Details != details {
				t.Errorf("saved NetEvent.Details = %q, want %q", e.Details, details)
			}
			found = true
		}
	}
	if !found {
		t.Errorf("medical_reported timeline event not persisted: %+v", events)
	}

	select {
	case evt := <-mgr.Events():
		if evt.Type != EventTimelineEntry {
			t.Errorf("expected %s event, got %s", EventTimelineEntry, evt.Type)
		}
		ne, ok := evt.Data.(store.NetEvent)
		if !ok {
			t.Fatalf("event Data is %T, want store.NetEvent", evt.Data)
		}
		if ne.Details != details {
			t.Errorf("emitted NetEvent.Details = %q, want %q", ne.Details, details)
		}
	default:
		t.Error("expected EventTimelineEntry to be emitted")
	}
}

func TestToggleNotePin(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	drainEvents(mgr)

	// Create a non-pinned note.
	note, err := mgr.AddNote(store.NetNote{
		NetID:      n.ID,
		AuthorID:   "user-1",
		AuthorName: "Bob",
		Content:    "Routine observation",
		Severity:   "routine",
	})
	if err != nil {
		t.Fatalf("add note: %v", err)
	}
	if note.Pinned {
		t.Fatal("note should not be pinned initially")
	}
	drainEvents(mgr)

	// Pin it.
	updated, err := mgr.ToggleNotePin(n.ID, note.ID)
	if err != nil {
		t.Fatalf("toggle pin: %v", err)
	}
	if !updated.Pinned {
		t.Error("note should be pinned after toggle")
	}

	// Verify event emitted.
	select {
	case ev := <-mgr.Events():
		if ev.Type != EventTimelineEntry {
			t.Errorf("event type: got %q, want %q", ev.Type, EventTimelineEntry)
		}
	default:
		t.Error("expected event after pin toggle")
	}

	// Unpin it.
	updated, err = mgr.ToggleNotePin(n.ID, note.ID)
	if err != nil {
		t.Fatalf("toggle unpin: %v", err)
	}
	if updated.Pinned {
		t.Error("note should be unpinned after second toggle")
	}

	// Verify persistence.
	notes, _ := mgr.GetNotes(n.ID)
	for _, nn := range notes {
		if nn.ID == note.ID && nn.Pinned {
			t.Error("unpinned state should persist")
		}
	}
}

// drainEvents reads all pending events from the channel.
func drainEvents(mgr *Manager) {
	for {
		select {
		case <-mgr.Events():
		default:
			return
		}
	}
}

// --- Station Category Tests ---

func TestCheckInWithCategory(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, err := mgr.CheckIn(n.ID, "KD7BBC", "routine", "medical")
	if err != nil {
		t.Fatalf("CheckIn with category failed: %v", err)
	}
	if ci.Category != CatMedical {
		t.Errorf("category: got %q, want %q", ci.Category, CatMedical)
	}
}

func TestCheckInCategoryDefault(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	ci, err := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	if err != nil {
		t.Fatalf("CheckIn failed: %v", err)
	}
	if ci.Category != CatGeneral {
		t.Errorf("category should default to %q, got %q", CatGeneral, ci.Category)
	}
}

func TestCheckInCategoryInvalid(t *testing.T) {
	mgr := newTestManager(t)

	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)

	_, err := mgr.CheckIn(n.ID, "KD7BBC", "", "bogus")
	if err == nil {
		t.Error("expected error for invalid category")
	}
}

func TestExportRosterCSVCategory(t *testing.T) {
	checkIns := []store.NetCheckIn{
		{
			Callsign:    "KD7BBC",
			Status:      "available",
			Traffic:     "routine",
			Category:    "medical",
			Source:      "aprs",
			CheckedInAt: time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			LastHeard:   time.Date(2024, 1, 1, 12, 30, 0, 0, time.UTC),
		},
		{
			Callsign:    "W1AW",
			Status:      "available",
			Traffic:     "none",
			Category:    "",
			Source:      "voice",
			CheckedInAt: time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			LastHeard:   time.Date(2024, 1, 1, 12, 30, 0, 0, time.UTC),
		},
	}

	var buf bytes.Buffer
	if err := ExportRosterCSV(&buf, checkIns, nil); err != nil {
		t.Fatalf("ExportRosterCSV failed: %v", err)
	}

	csv := buf.String()
	if !strings.Contains(csv, ",category,") {
		t.Error("CSV header missing category column")
	}
	if !strings.Contains(csv, "medical") {
		t.Error("CSV missing medical category value")
	}
	if !strings.Contains(csv, "general") {
		t.Error("CSV should default empty category to general")
	}
}

func TestCheckInCategoryPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	mgr1 := NewManager(s, tracker)
	n, _ := mgr1.CreateNet(store.Net{Name: "Category Persist"})
	mgr1.OpenNet(n.ID)
	mgr1.CheckIn(n.ID, "KD7BBC", "", "sag")

	// Load in new manager.
	mgr2 := NewManager(s, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	cis := mgr2.GetCheckIns(n.ID)
	if len(cis) != 1 {
		t.Fatalf("expected 1 check-in, got %d", len(cis))
	}
	if cis[0].Category != CatSAG {
		t.Errorf("category after reload: got %q, want %q", cis[0].Category, CatSAG)
	}

	s.Close()
}

func TestPinStation(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Pin Test"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")
	mgr.CheckIn(n.ID, "W1AW", "", "")

	updated, err := mgr.PinStation(n.ID, "KD7BBC")
	if err != nil {
		t.Fatalf("PinStation failed: %v", err)
	}
	if len(updated.PinnedStations) != 1 || updated.PinnedStations[0] != "KD7BBC" {
		t.Errorf("expected [KD7BBC], got %v", updated.PinnedStations)
	}

	updated, err = mgr.PinStation(n.ID, "W1AW")
	if err != nil {
		t.Fatalf("PinStation (second) failed: %v", err)
	}
	if len(updated.PinnedStations) != 2 {
		t.Errorf("expected 2 pinned, got %d", len(updated.PinnedStations))
	}
}

func TestPinMax8(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Max Pin Test"})
	mgr.OpenNet(n.ID)

	calls := []string{"AA1A", "BB2B", "CC3C", "DD4D", "EE5E", "FF6F", "GG7G", "HH8H", "II9I"}
	for _, cs := range calls {
		mgr.CheckIn(n.ID, cs, "", "")
	}

	// Pin 8 should succeed.
	for i := 0; i < 8; i++ {
		if _, err := mgr.PinStation(n.ID, calls[i]); err != nil {
			t.Fatalf("PinStation(%s) failed: %v", calls[i], err)
		}
	}

	// Pin 9th should fail.
	_, err := mgr.PinStation(n.ID, calls[8])
	if err == nil {
		t.Error("expected error for 9th pin, got nil")
	}
}

func TestPinDuplicate(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Dup Pin Test"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")

	mgr.PinStation(n.ID, "KD7BBC")
	_, err := mgr.PinStation(n.ID, "KD7BBC")
	if err == nil {
		t.Error("expected error for duplicate pin, got nil")
	}
}

func TestUnpin(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Unpin Test"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")
	mgr.CheckIn(n.ID, "W1AW", "", "")

	mgr.PinStation(n.ID, "KD7BBC")
	mgr.PinStation(n.ID, "W1AW")

	updated, err := mgr.UnpinStation(n.ID, "KD7BBC")
	if err != nil {
		t.Fatalf("UnpinStation failed: %v", err)
	}
	if len(updated.PinnedStations) != 1 || updated.PinnedStations[0] != "W1AW" {
		t.Errorf("expected [W1AW], got %v", updated.PinnedStations)
	}

	// Unpin non-existent.
	_, err = mgr.UnpinStation(n.ID, "N0CALL")
	if err == nil {
		t.Error("expected error for unpinning non-pinned callsign")
	}
}

func TestReorderPins(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Reorder Test"})
	mgr.OpenNet(n.ID)
	mgr.CheckIn(n.ID, "KD7BBC", "", "")
	mgr.CheckIn(n.ID, "W1AW", "", "")
	mgr.CheckIn(n.ID, "N0CALL", "", "")

	mgr.PinStation(n.ID, "KD7BBC")
	mgr.PinStation(n.ID, "W1AW")
	mgr.PinStation(n.ID, "N0CALL")

	// Reorder.
	updated, err := mgr.ReorderPins(n.ID, []string{"N0CALL", "KD7BBC", "W1AW"})
	if err != nil {
		t.Fatalf("ReorderPins failed: %v", err)
	}
	if updated.PinnedStations[0] != "N0CALL" || updated.PinnedStations[1] != "KD7BBC" || updated.PinnedStations[2] != "W1AW" {
		t.Errorf("reorder mismatch: got %v", updated.PinnedStations)
	}

	// Wrong count.
	_, err = mgr.ReorderPins(n.ID, []string{"N0CALL", "KD7BBC"})
	if err == nil {
		t.Error("expected error for count mismatch")
	}

	// Unknown callsign.
	_, err = mgr.ReorderPins(n.ID, []string{"N0CALL", "KD7BBC", "FAKE"})
	if err == nil {
		t.Error("expected error for unknown callsign")
	}
}

func TestCheckOutAutoUnpins(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "AutoUnpin Test"})
	mgr.OpenNet(n.ID)

	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	mgr.CheckIn(n.ID, "W1AW", "", "")

	mgr.PinStation(n.ID, "KD7BBC")
	mgr.PinStation(n.ID, "W1AW")

	// Check out KD7BBC — should auto-unpin.
	if err := mgr.CheckOut(n.ID, ci.ID); err != nil {
		t.Fatalf("CheckOut failed: %v", err)
	}

	got, ok := mgr.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found")
	}
	if len(got.PinnedStations) != 1 || got.PinnedStations[0] != "W1AW" {
		t.Errorf("expected [W1AW] after checkout, got %v", got.PinnedStations)
	}
}

func TestPinnedPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	mgr1 := NewManager(s, tracker)
	n, _ := mgr1.CreateNet(store.Net{Name: "Persist Pin"})
	mgr1.OpenNet(n.ID)
	mgr1.CheckIn(n.ID, "KD7BBC", "", "")
	mgr1.PinStation(n.ID, "KD7BBC")

	// Load in new manager.
	mgr2 := NewManager(s, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	got, ok := mgr2.GetNet(n.ID)
	if !ok {
		t.Fatal("net not found after reload")
	}
	if len(got.PinnedStations) != 1 || got.PinnedStations[0] != "KD7BBC" {
		t.Errorf("expected [KD7BBC] after reload, got %v", got.PinnedStations)
	}

	s.Close()
}

// --- Mission create-with-assignees tests (#unify-mission-assignment) ---

// newTwoOperatorNet builds an open net with two available check-ins.
func newTwoOperatorNet(t *testing.T, mgr *Manager) (netID string, a, b *store.NetCheckIn) {
	t.Helper()
	n, err := mgr.CreateNet(store.Net{Name: "Test Net"})
	if err != nil {
		t.Fatalf("CreateNet failed: %v", err)
	}
	if err := mgr.OpenNet(n.ID); err != nil {
		t.Fatalf("OpenNet failed: %v", err)
	}
	a, err = mgr.CheckIn(n.ID, "KD7BBC", "", "")
	if err != nil {
		t.Fatalf("CheckIn A failed: %v", err)
	}
	b, err = mgr.CheckIn(n.ID, "W1AW", "", "")
	if err != nil {
		t.Fatalf("CheckIn B failed: %v", err)
	}
	return n.ID, a, b
}

func TestCreateMissionWithAssignees(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, b.ID})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if len(assigned) != 2 {
		t.Fatalf("assigned: got %d, want 2", len(assigned))
	}
	if len(skipped) != 0 {
		t.Errorf("skipped: got %v, want empty", skipped)
	}
	if mission.AssignedTo != "" {
		t.Errorf("assignedTo: got %q, want empty", mission.AssignedTo)
	}
	for _, ci := range assigned {
		if len(ci.MissionIDs) != 1 || ci.MissionIDs[0] != mission.ID {
			t.Errorf("%s missionIds: got %v, want [%s]", ci.Callsign, ci.MissionIDs, mission.ID)
		}
		if ci.Status != OpAssigned {
			t.Errorf("%s status: got %q, want %q", ci.Callsign, ci.Status, OpAssigned)
		}
	}
}

func TestCreateMissionWithAssigneesReflectedInGetCheckIns(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)

	mission, _, _, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, b.ID})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}

	for _, ci := range mgr.GetCheckIns(netID) {
		if len(ci.MissionIDs) != 1 || ci.MissionIDs[0] != mission.ID {
			t.Errorf("%s missionIds in manager state: got %v, want [%s]", ci.Callsign, ci.MissionIDs, mission.ID)
		}
		if ci.Status != OpAssigned {
			t.Errorf("%s status in manager state: got %q, want %q", ci.Callsign, ci.Status, OpAssigned)
		}
	}
}

func TestCreateMissionUnknownAssigneeWarnsAndCreates(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, _ := newTwoOperatorNet(t, mgr)

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, "NOT-A-REAL-ID"})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if len(mgr.GetMissions(netID)) != 1 {
		t.Fatalf("expected the mission to exist, got %d", len(mgr.GetMissions(netID)))
	}
	if len(assigned) != 1 || assigned[0].ID != a.ID {
		t.Errorf("assigned: got %v, want just %s", assigned, a.ID)
	}
	if len(skipped) != 1 || skipped[0] != "NOT-A-REAL-ID" {
		t.Errorf("skipped: got %v, want [NOT-A-REAL-ID]", skipped)
	}
	if mission.ID == "" {
		t.Error("expected mission ID to be set")
	}
}

func TestCreateMissionAllAssigneesUnknownStillCreates(t *testing.T) {
	mgr := newTestManager(t)
	netID, _, _ := newTwoOperatorNet(t, mgr)

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{"nope-1", "nope-2"})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees must not fail on roster mismatch: %v", err)
	}
	if mission == nil || len(mgr.GetMissions(netID)) != 1 {
		t.Fatal("mission should have been created unassigned")
	}
	if len(assigned) != 0 {
		t.Errorf("assigned: got %v, want empty", assigned)
	}
	if len(skipped) != 2 {
		t.Errorf("skipped: got %v, want 2 entries", skipped)
	}
}

func TestCreateMissionAssigneeByCallsign(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, _ := newTwoOperatorNet(t, mgr)

	_, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{"kd7bbc"})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped: got %v, want empty", skipped)
	}
	if len(assigned) != 1 || assigned[0].ID != a.ID {
		t.Errorf("assigned: got %v, want just %s", assigned, a.ID)
	}
}

func TestCreateMissionAssigneesDeduped(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, _ := newTwoOperatorNet(t, mgr)

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, a.ID, "KD7BBC"})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if len(assigned) != 1 {
		t.Fatalf("assigned: got %d, want 1", len(assigned))
	}
	if len(skipped) != 0 {
		t.Errorf("skipped: got %v, want empty", skipped)
	}
	for _, ci := range mgr.GetCheckIns(netID) {
		if ci.ID == a.ID && len(ci.MissionIDs) != 1 {
			t.Errorf("missionIds: got %v, want exactly [%s]", ci.MissionIDs, mission.ID)
		}
	}
}

func TestCreateMissionEmitsAssignmentsBeforeMissionCreated(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)
	drainEvents(mgr)

	if _, _, _, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, b.ID}); err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}

	var types []string
	for {
		select {
		case evt := <-mgr.Events():
			types = append(types, evt.Type)
			continue
		default:
		}
		break
	}

	createdIdx := -1
	created := 0
	for i, ty := range types {
		if ty == EventMissionCreated {
			created++
			createdIdx = i
		}
	}
	if created != 1 {
		t.Fatalf("mission_created count: got %d, want 1 (events: %v)", created, types)
	}
	checkinCount := 0
	for i, ty := range types {
		if ty != EventCheckInUpdated {
			continue
		}
		checkinCount++
		if i > createdIdx {
			t.Errorf("checkin_updated at %d comes after mission_created at %d (events: %v)", i, createdIdx, types)
		}
	}
	if checkinCount != 2 {
		t.Errorf("checkin_updated count: got %d, want 2 (events: %v)", checkinCount, types)
	}
}

func TestCreateMissionLogsAssignedOperators(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)

	if _, _, _, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID, b.ID}); err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}

	events, err := mgr.GetEvents(netID)
	if err != nil {
		t.Fatalf("GetEvents failed: %v", err)
	}
	found := false
	for _, e := range events {
		if e.Type != "mission_created" {
			continue
		}
		found = true
		if !strings.Contains(e.Summary, "Sweep Aid 3") ||
			!strings.Contains(e.Summary, "KD7BBC") ||
			!strings.Contains(e.Summary, "W1AW") {
			t.Errorf("mission_created summary %q should name the title and both operators", e.Summary)
		}
		if e.Callsign != "" {
			t.Errorf("mission_created callsign: got %q, want empty", e.Callsign)
		}
	}
	if !found {
		t.Fatal("no mission_created event logged")
	}
}

func TestCreateMissionNoAssigneesUnchanged(t *testing.T) {
	mgr := newTestManager(t)
	netID, _, _ := newTwoOperatorNet(t, mgr)
	drainEvents(mgr)

	_, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Deploy"}, nil)
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if assigned == nil || len(assigned) != 0 {
		t.Errorf("assigned: got %v, want empty non-nil", assigned)
	}
	if skipped == nil || len(skipped) != 0 {
		t.Errorf("skipped: got %v, want empty non-nil", skipped)
	}

	for {
		select {
		case evt := <-mgr.Events():
			if evt.Type == EventCheckInUpdated {
				t.Errorf("unexpected checkin_updated event with no assignees")
			}
			continue
		default:
		}
		break
	}

	events, err := mgr.GetEvents(netID)
	if err != nil {
		t.Fatalf("GetEvents failed: %v", err)
	}
	for _, e := range events {
		if e.Type == "mission_created" && e.Summary != "Mission: Deploy" {
			t.Errorf("summary: got %q, want %q", e.Summary, "Mission: Deploy")
		}
	}
}

func TestCreateMissionLegacyAssignedToResolves(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, _ := newTwoOperatorNet(t, mgr)

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "X", AssignedTo: "KD7BBC"}, nil)
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	if len(assigned) != 1 || assigned[0].ID != a.ID {
		t.Errorf("assigned: got %v, want just %s", assigned, a.ID)
	}
	if len(skipped) != 0 {
		t.Errorf("skipped: got %v, want empty", skipped)
	}
	if mission.AssignedTo != "" {
		t.Errorf("assignedTo: got %q, want empty", mission.AssignedTo)
	}
}

func TestCreateMissionAssignmentsPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "persist.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})
	mgr := NewManager(s, tracker)

	netID, a, _ := newTwoOperatorNet(t, mgr)
	mission, _, _, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees failed: %v", err)
	}
	s.Close()

	s2 := store.NewSQLiteStore(path)
	if err := s2.Init(); err != nil {
		t.Fatalf("re-Init failed: %v", err)
	}
	defer s2.Close()
	mgr2 := NewManager(s2, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	cis := mgr2.GetCheckIns(netID)
	found := false
	for _, ci := range cis {
		if ci.ID != a.ID {
			continue
		}
		found = true
		if len(ci.MissionIDs) != 1 || ci.MissionIDs[0] != mission.ID {
			t.Errorf("reloaded missionIds: got %v, want [%s]", ci.MissionIDs, mission.ID)
		}
	}
	if !found {
		t.Fatal("check-in did not survive reload")
	}
	ms := mgr2.GetMissions(netID)
	if len(ms) != 1 {
		t.Fatalf("expected 1 reloaded mission, got %d", len(ms))
	}
	if ms[0].AssignedTo != "" {
		t.Errorf("reloaded assignedTo: got %q, want empty", ms[0].AssignedTo)
	}
}

func TestCreateMissionWithAssigneesConcurrent(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)

	timer := time.AfterFunc(10*time.Second, func() { panic("deadlock in CreateMissionWithAssignees") })
	defer timer.Stop()

	// Drain events in the background: the channel is capped, but emit() is
	// non-blocking, so this only keeps the test realistic.
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-mgr.Events():
			case <-done:
				return
			}
		}
	}()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, _, _, err := mgr.CreateMissionWithAssignees(
				store.NetMission{NetID: netID, Title: fmt.Sprintf("Mission %d", i)},
				[]string{a.ID, b.ID},
			); err != nil {
				t.Errorf("concurrent create %d failed: %v", i, err)
			}
		}(i)
	}
	wg.Wait()
	close(done)

	if got := len(mgr.GetMissions(netID)); got != 8 {
		t.Errorf("missions: got %d, want 8", got)
	}
	for _, ci := range mgr.GetCheckIns(netID) {
		if len(ci.MissionIDs) != 8 {
			t.Errorf("%s missionIds: got %d, want 8", ci.Callsign, len(ci.MissionIDs))
		}
	}
}

func TestExportRosterCSVMissionsColumn(t *testing.T) {
	missions := []store.NetMission{
		{ID: "m-1", Title: "Deploy"},
		{ID: "m-2", Title: "Sweep"},
	}
	checkIns := []store.NetCheckIn{
		{
			Callsign:    "KD7BBC",
			Status:      "assigned",
			Traffic:     "routine",
			Source:      "voice",
			MissionIDs:  []string{"m-1", "m-2"},
			CheckedInAt: time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
			LastHeard:   time.Date(2024, 1, 1, 12, 30, 0, 0, time.UTC),
		},
	}

	var buf bytes.Buffer
	if err := ExportRosterCSV(&buf, checkIns, missions); err != nil {
		t.Fatalf("ExportRosterCSV failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	header := strings.Split(lines[0], ",")
	if len(header) < 9 || header[8] != "missions" {
		t.Fatalf("header column 8: got %v, want \"missions\"", header)
	}
	if !strings.Contains(buf.String(), "Deploy;Sweep") {
		t.Errorf("CSV should join mission titles: %q", buf.String())
	}
}

// failCheckInStore wraps a real store and can be flipped to fail every
// SaveNetCheckIn, standing in for a disk-full / SQLITE_BUSY write failure.
type failCheckInStore struct {
	store.Store
	fail bool
}

func (f *failCheckInStore) SaveNetCheckIn(ci store.NetCheckIn) error {
	if f.fail {
		return fmt.Errorf("simulated persist failure")
	}
	return f.Store.SaveNetCheckIn(ci)
}

func TestCreateMissionAssigneePersistFailureIsReportedAsSkipped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	fs := &failCheckInStore{Store: s}

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})
	mgr := NewManager(fs, tracker)

	netID, a, _ := newTwoOperatorNet(t, mgr)
	fs.fail = true

	mission, assigned, skipped, err := mgr.CreateMissionWithAssignees(
		store.NetMission{NetID: netID, Title: "Sweep Aid 3"}, []string{a.ID})
	if err != nil {
		t.Fatalf("CreateMissionWithAssignees must still create the mission: %v", err)
	}
	if mission == nil {
		t.Fatal("mission is nil")
	}
	if len(assigned) != 0 {
		t.Errorf("assigned: got %v, want empty — the assignment was never persisted", assigned)
	}
	if len(skipped) != 1 || skipped[0] != a.ID {
		t.Errorf("skipped: got %v, want [%s]", skipped, a.ID)
	}

	// In-memory state must be rolled back so it matches the store.
	for _, ci := range mgr.GetCheckIns(netID) {
		if ci.ID != a.ID {
			continue
		}
		if len(ci.MissionIDs) != 0 {
			t.Errorf("missionIds: got %v, want empty after rollback", ci.MissionIDs)
		}
		if ci.Status != OpAvailable {
			t.Errorf("status: got %q, want %q after rollback", ci.Status, OpAvailable)
		}
	}
}

// TestOpenNetTimestamps covers the open-time integrity rules: the original
// OpenedAt survives a re-open, and a re-opened net is never left with a
// ClosedAt stamp (which would make it simultaneously open and closed).
func TestOpenNetTimestamps(t *testing.T) {
	tests := []struct {
		name string
		// prepare drives the net into the state under test before the
		// OpenNet call being asserted.
		prepare func(t *testing.T, mgr *Manager, id string)
	}{
		{
			name:    "first open sets openedAt",
			prepare: func(t *testing.T, mgr *Manager, id string) {},
		},
		{
			name: "re-open preserves original openedAt",
			prepare: func(t *testing.T, mgr *Manager, id string) {
				if err := mgr.OpenNet(id); err != nil {
					t.Fatalf("OpenNet failed: %v", err)
				}
			},
		},
		{
			name: "re-open clears closedAt",
			prepare: func(t *testing.T, mgr *Manager, id string) {
				if err := mgr.OpenNet(id); err != nil {
					t.Fatalf("OpenNet failed: %v", err)
				}
				if _, _, err := mgr.CloseNet(id); err != nil {
					t.Fatalf("CloseNet failed: %v", err)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
			if err != nil {
				t.Fatalf("CreateNet failed: %v", err)
			}

			tt.prepare(t, mgr, n.ID)

			before, _ := mgr.GetNet(n.ID)
			var priorOpenedAt *time.Time
			if before.OpenedAt != nil {
				v := *before.OpenedAt
				priorOpenedAt = &v
			}

			// Real clocks are coarse; force a distinguishable second stamp.
			time.Sleep(2 * time.Millisecond)

			if err := mgr.OpenNet(n.ID); err != nil {
				t.Fatalf("OpenNet failed: %v", err)
			}

			got, ok := mgr.GetNet(n.ID)
			if !ok {
				t.Fatal("net not found after open")
			}
			if got.Status != StatusOpen {
				t.Errorf("status = %q, want %q", got.Status, StatusOpen)
			}
			if got.OpenedAt == nil {
				t.Fatal("openedAt should be set after open")
			}
			if priorOpenedAt != nil && !got.OpenedAt.Equal(*priorOpenedAt) {
				t.Errorf("openedAt = %v, want preserved %v", got.OpenedAt, priorOpenedAt)
			}
			if got.ClosedAt != nil {
				t.Errorf("closedAt = %v, want nil on an open net", got.ClosedAt)
			}
		})
	}
}

// --- Net profile / ride config ---

func TestCreateNetDefaultsProfileGeneral(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Net"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	if n.Profile != netprofile.ProfileGeneral {
		t.Errorf("Profile = %q, want %q", n.Profile, netprofile.ProfileGeneral)
	}
	if _, ok := mgr.GetRideConfig(n.ID); ok {
		t.Error("GetRideConfig = ok, want not found for a general net")
	}

	select {
	case evt := <-mgr.Events():
		if evt.Type != EventNetCreated {
			t.Errorf("event type = %s, want %s", evt.Type, EventNetCreated)
		}
	default:
		t.Fatal("expected net_created event")
	}
	select {
	case evt := <-mgr.Events():
		t.Errorf("unexpected extra event %s; a general net must not get a ride-config event", evt.Type)
	default:
	}
}

func TestCreateNetNormalizesProfile(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Net", Profile: " Bike-Ride "})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	if n.Profile != netprofile.ProfileBikeRide {
		t.Errorf("Profile = %q, want %q", n.Profile, netprofile.ProfileBikeRide)
	}
}

func TestCreateNetRejectsUnknownProfile(t *testing.T) {
	mgr := newTestManager(t)
	before := len(mgr.GetNets())

	_, err := mgr.CreateNet(store.Net{Name: "Net", Profile: "sar"})
	if err == nil {
		t.Fatal("expected error for unknown profile")
	}
	if !errors.Is(err, ErrInvalidProfile) {
		t.Errorf("error = %v, want errors.Is ErrInvalidProfile", err)
	}
	if got := len(mgr.GetNets()); got != before {
		t.Errorf("net count = %d, want unchanged %d", got, before)
	}
}

func TestCreateNetBikeRideSeedsDefaultRideConfig(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Ride", Profile: netprofile.ProfileBikeRide})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}

	cfg, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig = not found, want ok")
	}
	if cfg.NetID != n.ID {
		t.Errorf("NetID = %q, want %q", cfg.NetID, n.ID)
	}
	if len(cfg.Routes) != 0 {
		t.Errorf("Routes = %v, want empty", cfg.Routes)
	}

	stored, ok, err := mgr.store.LoadNetRideConfig(n.ID)
	if err != nil || !ok {
		t.Fatalf("store LoadNetRideConfig: ok=%v err=%v", ok, err)
	}
	if stored.NetID != n.ID {
		t.Errorf("stored NetID = %q, want %q", stored.NetID, n.ID)
	}

	select {
	case evt := <-mgr.Events():
		if evt.Type != EventNetCreated {
			t.Fatalf("first event = %s, want %s", evt.Type, EventNetCreated)
		}
	default:
		t.Fatal("expected net_created event")
	}
	select {
	case evt := <-mgr.Events():
		if evt.Type != EventNetRideConfigUpdated {
			t.Fatalf("second event = %s, want %s", evt.Type, EventNetRideConfigUpdated)
		}
	default:
		t.Fatal("expected net_ride_config_updated event")
	}
}

func TestSetProfileDraftOnly(t *testing.T) {
	tests := []struct {
		name    string
		prepare func(t *testing.T, mgr *Manager, id string)
		wantErr error // nil means expect success
	}{
		{"draft", func(t *testing.T, mgr *Manager, id string) {}, nil},
		{"open", func(t *testing.T, mgr *Manager, id string) {
			if err := mgr.OpenNet(id); err != nil {
				t.Fatalf("OpenNet: %v", err)
			}
		}, ErrNotDraft},
		{"closed", func(t *testing.T, mgr *Manager, id string) {
			if err := mgr.OpenNet(id); err != nil {
				t.Fatalf("OpenNet: %v", err)
			}
			if _, _, err := mgr.CloseNet(id); err != nil {
				t.Fatalf("CloseNet: %v", err)
			}
		}, ErrNotDraft},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
			if err != nil {
				t.Fatalf("CreateNet: %v", err)
			}
			tt.prepare(t, mgr, n.ID)
			drainEvents(mgr)

			updated, err := mgr.SetProfile(n.ID, netprofile.ProfileBikeRide)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("SetProfile: %v", err)
				}
				if updated.Profile != netprofile.ProfileBikeRide {
					t.Errorf("Profile = %q, want %q", updated.Profile, netprofile.ProfileBikeRide)
				}
				events, err := mgr.store.LoadNetEvents(n.ID)
				if err != nil {
					t.Fatalf("LoadNetEvents: %v", err)
				}
				found := false
				for _, e := range events {
					if e.Type == "profile_changed" {
						found = true
					}
				}
				if !found {
					t.Error("expected a profile_changed timeline entry")
				}
				if !eventTypesContain(mgr, EventNetUpdated) {
					t.Error("expected a net_updated event")
				}
			} else {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want errors.Is %v", err, tt.wantErr)
				}
				current, _ := mgr.GetNet(n.ID)
				if current.Profile != netprofile.ProfileGeneral {
					t.Errorf("Profile changed to %q despite error", current.Profile)
				}
				select {
				case evt := <-mgr.Events():
					t.Errorf("unexpected event %s after failed SetProfile", evt.Type)
				default:
				}
			}
		})
	}
}

func TestSetProfileToBikeRideSeedsConfigOnce(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}

	if _, err := mgr.SetProfile(n.ID, netprofile.ProfileBikeRide); err != nil {
		t.Fatalf("SetProfile(bike-ride): %v", err)
	}
	cfg, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig after SetProfile: not found")
	}
	cfg.AgencyName = "Marin Cyclists"
	if _, err := mgr.SetRideConfig(n.ID, *cfg); err != nil {
		t.Fatalf("SetRideConfig: %v", err)
	}

	if _, err := mgr.SetProfile(n.ID, netprofile.ProfileGeneral); err != nil {
		t.Fatalf("SetProfile(general): %v", err)
	}
	if _, err := mgr.SetProfile(n.ID, netprofile.ProfileBikeRide); err != nil {
		t.Fatalf("SetProfile(bike-ride again): %v", err)
	}

	got, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig after flip-flop: not found")
	}
	if got.AgencyName != "Marin Cyclists" {
		t.Errorf("AgencyName = %q, want preserved %q", got.AgencyName, "Marin Cyclists")
	}
}

func TestSetRideConfig(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Ride", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	drainEvents(mgr)

	input := store.NetRideConfig{
		NetID:      "spoofed-net-id",
		AgencyName: "Marin Cyclists",
		Routes: []store.RideRoute{
			{ID: " 100 ", Name: "100 Mile", DistanceMiles: 100},
		},
	}
	got, err := mgr.SetRideConfig(n.ID, input)
	if err != nil {
		t.Fatalf("SetRideConfig: %v", err)
	}
	if got.NetID != n.ID {
		t.Errorf("NetID = %q, want %q (forced from arg)", got.NetID, n.ID)
	}
	if len(got.Routes) != 1 || got.Routes[0].ID != "100" {
		t.Errorf("Routes = %+v, want normalized id 100", got.Routes)
	}
	if got.UpdatedAt.IsZero() {
		t.Error("UpdatedAt is zero, want set")
	}

	cached, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig: not found")
	}
	if cached.AgencyName != "Marin Cyclists" {
		t.Errorf("cached AgencyName = %q, want %q", cached.AgencyName, "Marin Cyclists")
	}

	stored, ok, err := mgr.store.LoadNetRideConfig(n.ID)
	if err != nil || !ok {
		t.Fatalf("store LoadNetRideConfig: ok=%v err=%v", ok, err)
	}
	if stored.AgencyName != "Marin Cyclists" {
		t.Errorf("stored AgencyName = %q, want %q", stored.AgencyName, "Marin Cyclists")
	}

	if !eventTypesContain(mgr, EventNetRideConfigUpdated) {
		t.Error("expected a net_ride_config_updated event")
	}

	events, err := mgr.store.LoadNetEvents(n.ID)
	if err != nil {
		t.Fatalf("LoadNetEvents: %v", err)
	}
	found := false
	for _, e := range events {
		if e.Type == "ride_config_updated" {
			found = true
		}
	}
	if !found {
		t.Error("expected a ride_config_updated timeline entry")
	}
}

func TestSetRideConfigRejectsInvalid(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Ride", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	before, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig before: not found")
	}
	drainEvents(mgr)

	invalid := store.NetRideConfig{
		Routes: []store.RideRoute{{ID: "a", Name: "A", DistanceMiles: 0}},
	}
	_, err = mgr.SetRideConfig(n.ID, invalid)
	if err == nil {
		t.Fatal("expected error")
	}
	if !errors.Is(err, ErrInvalidRideConfig) {
		t.Errorf("error = %v, want errors.Is ErrInvalidRideConfig", err)
	}

	after, ok := mgr.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig after: not found")
	}
	if len(after.Routes) != len(before.Routes) {
		t.Errorf("cached config changed despite invalid input: %+v vs %+v", after, before)
	}

	select {
	case evt := <-mgr.Events():
		t.Errorf("unexpected event %s after rejected SetRideConfig", evt.Type)
	default:
	}
}

func TestSetRideConfigProfileMismatch(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	_, err = mgr.SetRideConfig(n.ID, store.NetRideConfig{})
	if !errors.Is(err, ErrProfileMismatch) {
		t.Errorf("error = %v, want errors.Is ErrProfileMismatch", err)
	}
}

func TestSetRideConfigClosedNet(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Ride", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	if err := mgr.OpenNet(n.ID); err != nil {
		t.Fatalf("OpenNet: %v", err)
	}
	if _, err := mgr.SetRideConfig(n.ID, store.NetRideConfig{AgencyName: "Open Agency"}); err != nil {
		t.Fatalf("SetRideConfig on open net: %v", err)
	}

	if _, _, err := mgr.CloseNet(n.ID); err != nil {
		t.Fatalf("CloseNet: %v", err)
	}
	_, err = mgr.SetRideConfig(n.ID, store.NetRideConfig{AgencyName: "Closed Agency"})
	if !errors.Is(err, ErrNetClosed) {
		t.Errorf("error = %v, want errors.Is ErrNetClosed", err)
	}
}

func TestProfileView(t *testing.T) {
	t.Run("general", func(t *testing.T) {
		mgr := newTestManager(t)
		n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
		if err != nil {
			t.Fatalf("CreateNet: %v", err)
		}
		view, err := mgr.ProfileView(n.ID)
		if err != nil {
			t.Fatalf("ProfileView: %v", err)
		}
		if view.RideConfig != nil {
			t.Error("RideConfig != nil for general net")
		}
		if len(view.EffectivePriorityTiers) != 4 {
			t.Errorf("EffectivePriorityTiers len = %d, want 4", len(view.EffectivePriorityTiers))
		}
	})

	t.Run("bike-ride default", func(t *testing.T) {
		mgr := newTestManager(t)
		n, err := mgr.CreateNet(store.Net{Name: "Ride", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
		if err != nil {
			t.Fatalf("CreateNet: %v", err)
		}
		view, err := mgr.ProfileView(n.ID)
		if err != nil {
			t.Fatalf("ProfileView: %v", err)
		}
		if view.RideConfig == nil {
			t.Fatal("RideConfig = nil, want non-nil for bike-ride net")
		}
		if len(view.EffectivePriorityTiers) != 5 {
			t.Errorf("EffectivePriorityTiers len = %d, want 5", len(view.EffectivePriorityTiers))
		}
	})

	t.Run("bike-ride custom tiers", func(t *testing.T) {
		mgr := newTestManager(t)
		n, err := mgr.CreateNet(store.Net{Name: "Ride", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
		if err != nil {
			t.Fatalf("CreateNet: %v", err)
		}
		custom := []store.PriorityTier{
			{ID: "a", Label: "A", Rank: 1},
			{ID: "b", Label: "B", Rank: 2},
			{ID: "c", Label: "C", Rank: 3},
		}
		if _, err := mgr.SetRideConfig(n.ID, store.NetRideConfig{PriorityTiers: custom}); err != nil {
			t.Fatalf("SetRideConfig: %v", err)
		}
		view, err := mgr.ProfileView(n.ID)
		if err != nil {
			t.Fatalf("ProfileView: %v", err)
		}
		if len(view.EffectivePriorityTiers) != 3 {
			t.Errorf("EffectivePriorityTiers len = %d, want 3", len(view.EffectivePriorityTiers))
		}
	})

	t.Run("unknown net", func(t *testing.T) {
		mgr := newTestManager(t)
		if _, err := mgr.ProfileView("nonexistent"); err == nil {
			t.Error("expected error for unknown net")
		}
	})
}

func TestLoadRestoresRideConfigs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	defer s.Close()

	tracker := station.NewMemoryTracker(config.StationConfig{
		StaleTimeout:   time.Hour,
		TrackMaxPoints: 10,
		DedupWindow:    30 * time.Second,
	})

	mgr := NewManager(s, tracker)
	n, err := mgr.CreateNet(store.Net{Name: "Ride Net", NCSCallsign: "KD7BBC", Profile: netprofile.ProfileBikeRide})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}
	edited := netprofile.DefaultRideConfig(n.ID)
	edited.AgencyName = "Marin Cyclists"
	if _, err := mgr.SetRideConfig(n.ID, edited); err != nil {
		t.Fatalf("SetRideConfig: %v", err)
	}

	// An archived net's ride config exists in the store but must not be
	// loaded into the cache — archived nets are skipped entirely, same as
	// their check-ins and missions.
	archivedNet := store.Net{ID: "archived-net", Name: "Old Ride", Status: StatusArchived, Profile: netprofile.ProfileBikeRide, PinnedStations: []string{}}
	if err := s.SaveNet(archivedNet); err != nil {
		t.Fatalf("SaveNet(archived): %v", err)
	}
	if err := s.SaveNetRideConfig(netprofile.DefaultRideConfig(archivedNet.ID)); err != nil {
		t.Fatalf("SaveNetRideConfig(archived): %v", err)
	}

	mgr2 := NewManager(s, tracker)
	if err := mgr2.Load(); err != nil {
		t.Fatalf("Load: %v", err)
	}

	got, ok := mgr2.GetRideConfig(n.ID)
	if !ok {
		t.Fatal("GetRideConfig after Load: not found")
	}
	if got.AgencyName != "Marin Cyclists" {
		t.Errorf("AgencyName = %q, want %q", got.AgencyName, "Marin Cyclists")
	}

	if _, ok := mgr2.GetRideConfig(archivedNet.ID); ok {
		t.Error("GetRideConfig for archived net = ok, want not found")
	}
}

func TestGeneralNetJSONUnchangedExceptProfile(t *testing.T) {
	mgr := newTestManager(t)
	n, err := mgr.CreateNet(store.Net{Name: "Net", NCSCallsign: "KD7BBC"})
	if err != nil {
		t.Fatalf("CreateNet: %v", err)
	}

	b, err := json.Marshal(n)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	want := []string{
		"id", "name", "type", "frequency", "ncsCallsign", "ncsUserId", "status",
		"notes", "missionBrief", "pinnedStations",
		"wxBufferMiles", "wxExtraZones", "wxMuteAdvisories", "wxInterruptCustom", "wxInterruptEvents",
		"profile",
	}
	for _, key := range want {
		if _, ok := got[key]; !ok {
			t.Errorf("missing key %q in %s", key, b)
		}
	}
	for _, key := range []string{"openedAt", "closedAt", "opsViewLat", "opsViewLon", "opsViewZoom"} {
		if _, ok := got[key]; ok {
			t.Errorf("unexpected key %q present on a fresh draft net: %s", key, b)
		}
	}
	if len(got) != len(want) {
		keys := make([]string, 0, len(got))
		for k := range got {
			keys = append(keys, k)
		}
		t.Errorf("key count = %d, want %d (got keys: %v)", len(got), len(want), keys)
	}
}

// A station that checked out and checks back in — commonly under a different
// SSID of the same base callsign, e.g. KG4YFA then KG4YFA-4 — used to come
// back as CatGeneral, silently losing an operational role the NCS had already
// assigned. A SAG vehicle that reverts to "general" disappears from the SAG
// dispatch picker with no visible cause, which is exactly how this was found.
func TestCheckInInheritsCategoryFromReleasedSameBaseCallsign(t *testing.T) {
	tests := []struct {
		name         string
		firstCall    string
		firstCat     string
		secondCall   string
		secondCat    string
		wantCategory string
		wantInherit  bool
	}{
		{"same callsign, bare re-checkin", "KG4YFA", CatSAG, "KG4YFA", "", CatSAG, true},
		{"ssid added", "KG4YFA", CatSAG, "KG4YFA-4", "", CatSAG, true},
		{"ssid removed", "KG4YFA-4", CatSAG, "KG4YFA", "", CatSAG, true},
		{"ssid changed", "KG4YFA-4", CatMedical, "KG4YFA-9", "", CatMedical, true},
		{"explicit category wins over inheritance", "KG4YFA", CatSAG, "KG4YFA-4", CatMarshal, CatMarshal, false},
		{"different base callsign does not inherit", "KG4YFA", CatSAG, "KD7BBC", "", CatGeneral, false},
		{"general is not worth inheriting", "KG4YFA", CatGeneral, "KG4YFA-4", "", CatGeneral, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Ride Net"})
			mgr.OpenNet(n.ID)

			first, err := mgr.CheckIn(n.ID, tt.firstCall, "", tt.firstCat)
			if err != nil {
				t.Fatalf("first CheckIn: %v", err)
			}
			if err := mgr.CheckOut(n.ID, first.ID); err != nil {
				t.Fatalf("CheckOut: %v", err)
			}

			second, err := mgr.CheckIn(n.ID, tt.secondCall, "", tt.secondCat)
			if err != nil {
				t.Fatalf("second CheckIn: %v", err)
			}
			if second.Category != tt.wantCategory {
				t.Errorf("category: got %q, want %q", second.Category, tt.wantCategory)
			}
		})
	}
}

// Inheritance must only ever look at check-ins that are actually gone. An
// active station keeps its own category and must not donate it to an
// unrelated new check-in of the same base callsign.
func TestCheckInDoesNotInheritFromActiveCheckIn(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Ride Net"})
	mgr.OpenNet(n.ID)

	if _, err := mgr.CheckIn(n.ID, "KG4YFA", "", CatSAG); err != nil {
		t.Fatalf("first CheckIn: %v", err)
	}

	// Still checked in — a second SSID is a separate unit, not a return.
	second, err := mgr.CheckIn(n.ID, "KG4YFA-4", "", "")
	if err != nil {
		t.Fatalf("second CheckIn: %v", err)
	}
	if second.Category != CatGeneral {
		t.Errorf("category: got %q, want %q (must not inherit from a live check-in)", second.Category, CatGeneral)
	}
}

// With several prior releases of the same base callsign, the most recent one
// wins — an NCS who corrects a role expects the correction to stick.
func TestCheckInInheritsMostRecentReleasedCategory(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Ride Net"})
	mgr.OpenNet(n.ID)

	older, _ := mgr.CheckIn(n.ID, "KG4YFA", "", CatMedical)
	if err := mgr.CheckOut(n.ID, older.ID); err != nil {
		t.Fatalf("CheckOut older: %v", err)
	}
	newer, _ := mgr.CheckIn(n.ID, "KG4YFA-4", "", CatSAG)
	if err := mgr.CheckOut(n.ID, newer.ID); err != nil {
		t.Fatalf("CheckOut newer: %v", err)
	}

	got, err := mgr.CheckIn(n.ID, "KG4YFA-7", "", "")
	if err != nil {
		t.Fatalf("CheckIn: %v", err)
	}
	if got.Category != CatSAG {
		t.Errorf("category: got %q, want %q (most recent release wins)", got.Category, CatSAG)
	}
}

func TestBaseCallsign(t *testing.T) {
	tests := []struct{ in, want string }{
		{"KG4YFA", "KG4YFA"},
		{"KG4YFA-4", "KG4YFA"},
		{"KG4YFA-15", "KG4YFA"},
		{"kg4yfa-4", "KG4YFA"},
		{"  KG4YFA-4  ", "KG4YFA"},
		{"-4", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := baseCallsign(tt.in); got != tt.want {
			t.Errorf("baseCallsign(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// --- Mission status model and lifecycle (missions review M11, M13–M15) ---

func missionByID(t *testing.T, mgr *Manager, netID, id string) store.NetMission {
	t.Helper()
	for _, ms := range mgr.GetMissions(netID) {
		if ms.ID == id {
			return ms
		}
	}
	t.Fatalf("mission %s not found", id)
	return store.NetMission{}
}

func checkInByID(t *testing.T, mgr *Manager, netID, id string) store.NetCheckIn {
	t.Helper()
	for _, ci := range mgr.GetCheckIns(netID) {
		if ci.ID == id {
			return ci
		}
	}
	t.Fatalf("check-in %s not found", id)
	return store.NetCheckIn{}
}

func TestMissionStatusVocabulary(t *testing.T) {
	tests := []struct {
		status string
		valid  bool
		closed bool
	}{
		{MissionOpen, true, false},
		{MissionActive, true, false},
		{MissionComplete, true, true},
		{MissionCancelled, true, true},
		{"", false, false},
		{"paused", false, false},
		{"done", false, false},
		{"Complete", false, false},
		{"canceled", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.status, func(t *testing.T) {
			if got := ValidMissionStatus(tt.status); got != tt.valid {
				t.Errorf("ValidMissionStatus(%q) = %v, want %v", tt.status, got, tt.valid)
			}
			if got := MissionClosed(tt.status); got != tt.closed {
				t.Errorf("MissionClosed(%q) = %v, want %v", tt.status, got, tt.closed)
			}
		})
	}
}

func TestCreateMissionStatus(t *testing.T) {
	tests := []struct {
		name    string
		status  string
		want    string
		wantErr bool
	}{
		{"defaults to open", "", MissionOpen, false},
		{"open", MissionOpen, MissionOpen, false},
		{"in progress", MissionActive, MissionActive, false},
		{"unknown rejected", "paused", "", true},
		{"cannot be born done", MissionComplete, "", true},
		{"cannot be born cancelled", MissionCancelled, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			m, err := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy", Status: tt.status})
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidMissionStatus) {
					t.Fatalf("err = %v, want ErrInvalidMissionStatus", err)
				}
				if len(mgr.GetMissions(n.ID)) != 0 {
					t.Error("a rejected mission must not be stored")
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateMission: %v", err)
			}
			if m.Status != tt.want {
				t.Errorf("status = %q, want %q", m.Status, tt.want)
			}
			if m.WorkedBy == nil {
				t.Error("workedBy must be an empty list, never nil (JSON null)")
			}
		})
	}
}

func TestUpdateMissionRejectsUnknownStatus(t *testing.T) {
	for _, status := range []string{"", "paused", "done", "COMPLETE"} {
		t.Run(status, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
			bad := *m
			bad.Status = status
			bad.Title = "Renamed"
			if _, err := mgr.UpdateMission(bad); !errors.Is(err, ErrInvalidMissionStatus) {
				t.Fatalf("err = %v, want ErrInvalidMissionStatus", err)
			}
			got := missionByID(t, mgr, n.ID, m.ID)
			if got.Status != MissionOpen || got.Title != "Deploy" {
				t.Errorf("rejected update changed the mission: %+v", got)
			}
		})
	}
}

// The first station on a mission starts it; the last one off puts it back
// to Open (owner decision Q1). A closed mission is never moved.
func TestMissionLifecycleFollowsAssignments(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	b, _ := mgr.CheckIn(n.ID, "W1AW", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})

	steps := []struct {
		name string
		do   func() error
		want string
	}{
		{"first station starts it", func() error { _, err := mgr.AssignMission(n.ID, a.ID, m.ID); return err }, MissionActive},
		{"second station keeps it going", func() error { _, err := mgr.AssignMission(n.ID, b.ID, m.ID); return err }, MissionActive},
		{"one of two off keeps it going", func() error { _, err := mgr.UnassignMission(n.ID, a.ID, m.ID); return err }, MissionActive},
		{"last station off reopens it", func() error { _, err := mgr.UnassignMission(n.ID, b.ID, m.ID); return err }, MissionOpen},
		{"assign again", func() error { _, err := mgr.AssignMission(n.ID, a.ID, m.ID); return err }, MissionActive},
		{"unassign-all from the roster reopens it", func() error { _, err := mgr.UnassignAllMissions(n.ID, a.ID); return err }, MissionOpen},
		{"assign again", func() error { _, err := mgr.AssignMission(n.ID, b.ID, m.ID); return err }, MissionActive},
		{"checking out the last station reopens it", func() error { return mgr.CheckOut(n.ID, b.ID) }, MissionOpen},
	}
	for _, s := range steps {
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if got := missionByID(t, mgr, n.ID, m.ID).Status; got != s.want {
			t.Errorf("%s: status = %q, want %q", s.name, got, s.want)
		}
	}
}

func TestMissionLifecycleEmitsAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tracker := station.NewMemoryTracker(config.StationConfig{StaleTimeout: time.Hour, TrackMaxPoints: 10})
	mgr := NewManager(s, tracker)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	drainEvents(mgr)

	if _, err := mgr.AssignMission(n.ID, ci.ID, m.ID); err != nil {
		t.Fatal(err)
	}
	var sawStart bool
	for {
		select {
		case evt := <-mgr.Events():
			if evt.Type == EventMissionUpdated {
				if ms, ok := evt.Data.(store.NetMission); ok && ms.ID == m.ID && ms.Status == MissionActive {
					sawStart = true
				}
			}
			continue
		default:
		}
		break
	}
	if !sawStart {
		t.Error("the automatic start must be broadcast as mission_updated")
	}
	stored, _ := s.LoadNetMissions(n.ID)
	if len(stored) != 1 || stored[0].Status != MissionActive {
		t.Errorf("stored mission = %+v, want status active", stored)
	}
	events, _ := mgr.GetEvents(n.ID)
	found := false
	for _, e := range events {
		if e.Type == "assignment" && strings.Contains(e.Summary, `"Deploy" — now in progress`) {
			found = true
		}
	}
	if !found {
		t.Error("the automatic start must be in the timeline")
	}
}

func TestCreateMissionWithAssigneesStartsIt(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	drainEvents(mgr)

	m, _, _, err := mgr.CreateMissionWithAssignees(store.NetMission{NetID: n.ID, Title: "Deploy"}, []string{ci.ID})
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != MissionActive {
		t.Errorf("returned status = %q, want active", m.Status)
	}
	if got := missionByID(t, mgr, n.ID, m.ID).Status; got != MissionActive {
		t.Errorf("stored status = %q, want active", got)
	}
	var created *store.NetMission
	for {
		select {
		case evt := <-mgr.Events():
			if evt.Type == EventMissionCreated {
				ms := evt.Data.(store.NetMission)
				created = &ms
			}
			continue
		default:
		}
		break
	}
	if created == nil || created.Status != MissionActive {
		t.Errorf("mission_created must carry the started status, got %+v", created)
	}

	// Nobody resolved: it stays Open.
	m2, _, _, _ := mgr.CreateMissionWithAssignees(store.NetMission{NetID: n.ID, Title: "Nobody"}, []string{"NOSUCH"})
	if m2.Status != MissionOpen {
		t.Errorf("unassigned create status = %q, want open", m2.Status)
	}
}

func TestAssignToClosedMissionRefused(t *testing.T) {
	for _, closed := range []string{MissionComplete, MissionCancelled} {
		t.Run(closed, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
			m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
			m.Status = closed
			if _, err := mgr.UpdateMission(*m); err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.AssignMission(n.ID, ci.ID, m.ID); !errors.Is(err, ErrMissionClosed) {
				t.Fatalf("err = %v, want ErrMissionClosed", err)
			}
			if got := checkInByID(t, mgr, n.ID, ci.ID); len(got.MissionIDs) != 0 || got.Status != OpAvailable {
				t.Errorf("refused assignment changed the station: %+v", got)
			}
		})
	}
}

// Closing (Done or Cancelled) releases every station on the mission. A
// station with no other active mission returns to Available; Standing by
// and Missing keep their status (owner decision Q4).
func TestCloseMissionReleasesStations(t *testing.T) {
	type stn struct {
		call       string
		status     string
		otherOpen  bool // also on another, still-active mission
		otherDone  bool // also on another mission that is already closed
		wantStatus string
	}
	stations := []stn{
		{"N4ASG", OpAssigned, false, false, OpAvailable},
		{"N4ENR", OpEnRoute, false, false, OpAvailable},
		{"N4ONS", OpOnScene, false, false, OpAvailable},
		{"N4BRB", OpBRB, false, false, OpBRB},
		{"N4MIS", OpMissing, false, false, OpMissing},
		{"N4BSY", OpEnRoute, true, false, OpEnRoute},
		{"N4ASB", OpAssigned, true, false, OpAssigned},
		{"N4OLD", OpOnScene, false, true, OpAvailable},
	}
	for _, closeTo := range []string{MissionComplete, MissionCancelled} {
		t.Run(closeTo, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Rider down"})
			other, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Water run"})
			old, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Old job"})
			ids := map[string]string{}
			for _, st := range stations {
				ci, _ := mgr.CheckIn(n.ID, st.call, "", "")
				ids[st.call] = ci.ID
				if st.otherDone {
					if _, err := mgr.AssignMission(n.ID, ci.ID, old.ID); err != nil {
						t.Fatal(err)
					}
				}
				if _, err := mgr.AssignMission(n.ID, ci.ID, m.ID); err != nil {
					t.Fatal(err)
				}
				if st.otherOpen {
					if _, err := mgr.AssignMission(n.ID, ci.ID, other.ID); err != nil {
						t.Fatal(err)
					}
				}
				cur := checkInByID(t, mgr, n.ID, ci.ID)
				cur.Status = st.status
				if _, err := mgr.UpdateCheckIn(cur); err != nil {
					t.Fatal(err)
				}
			}
			// A legacy row: "Old job" closed before close-time release
			// existed, so N4OLD still carries it. It is not an active mission.
			mgr.mu.Lock()
			for i := range mgr.missions[n.ID] {
				if mgr.missions[n.ID][i].ID == old.ID {
					mgr.missions[n.ID][i].Status = MissionComplete
				}
			}
			mgr.mu.Unlock()
			drainEvents(mgr)

			cur := missionByID(t, mgr, n.ID, m.ID)
			cur.Status = closeTo
			res, err := mgr.UpdateMissionWithResult(cur)
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Released) != len(stations) {
				t.Errorf("released %d stations, want %d", len(res.Released), len(stations))
			}
			byCI := map[string]ReleasedStation{}
			for _, r := range res.Released {
				byCI[r.CheckInID] = r
			}
			for _, st := range stations {
				ci := checkInByID(t, mgr, n.ID, ids[st.call])
				if ci.Status != st.wantStatus {
					t.Errorf("%s: status %q → %q, want %q", st.call, st.status, ci.Status, st.wantStatus)
				}
				for _, mid := range ci.MissionIDs {
					if mid == m.ID {
						t.Errorf("%s still carries the closed mission", st.call)
					}
				}
				r, ok := byCI[ids[st.call]]
				if !ok {
					t.Errorf("%s missing from the released list", st.call)
					continue
				}
				if r.Callsign != st.call || r.PriorStatus != st.status || r.Status != st.wantStatus {
					t.Errorf("%s released entry = %+v, want prior %q now %q", st.call, r, st.status, st.wantStatus)
				}
			}
			if got := missionByID(t, mgr, n.ID, other.ID).Status; got != MissionActive {
				t.Errorf("the other mission's status = %q, want active (its stations stayed)", got)
			}
			if res.Mission.Status != closeTo || res.Mission.CompletedAt == nil {
				t.Errorf("closed mission = %+v", res.Mission)
			}
		})
	}
}

// A closed mission remembers who worked it (owner decision Q3).
func TestCloseMissionRecordsWorkedBy(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	a, _ := mgr.CheckIn(n.ID, "N4MED", "", "")
	b, _ := mgr.CheckIn(n.ID, "W4RST", "", "")
	c, _ := mgr.CheckIn(n.ID, "K4SAG", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Rider down"})
	mgr.AssignMission(n.ID, a.ID, m.ID)
	mgr.AssignMission(n.ID, b.ID, m.ID)

	closeAs := func(status string) store.NetMission {
		t.Helper()
		cur := missionByID(t, mgr, n.ID, m.ID)
		cur.Status = status
		cur.WorkedBy = []string{"FORGED"} // server-owned: a client's copy is ignored
		got, err := mgr.UpdateMission(cur)
		if err != nil {
			t.Fatal(err)
		}
		return *got
	}

	done := closeAs(MissionComplete)
	if strings.Join(done.WorkedBy, ",") != "N4MED,W4RST" {
		t.Errorf("workedBy at close = %v, want [N4MED W4RST]", done.WorkedBy)
	}

	// Reopen keeps the record; a second close adds the new station once.
	reopened := closeAs(MissionOpen)
	if strings.Join(reopened.WorkedBy, ",") != "N4MED,W4RST" {
		t.Errorf("workedBy after reopen = %v", reopened.WorkedBy)
	}
	mgr.AssignMission(n.ID, c.ID, m.ID)
	mgr.AssignMission(n.ID, a.ID, m.ID)
	again := closeAs(MissionCancelled)
	if strings.Join(again.WorkedBy, ",") != "N4MED,W4RST,K4SAG" {
		t.Errorf("workedBy after second close = %v, want [N4MED W4RST K4SAG]", again.WorkedBy)
	}

	// Persisted, so it survives a restart.
	reloaded, _ := mgr.store.LoadNetMissions(n.ID)
	if len(reloaded) != 1 || strings.Join(reloaded[0].WorkedBy, ",") != "N4MED,W4RST,K4SAG" {
		t.Errorf("stored workedBy = %+v", reloaded)
	}
}

func TestMissionCompletedAtFollowsStatus(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	set := func(status string, completedAt *time.Time) store.NetMission {
		t.Helper()
		cur := missionByID(t, mgr, n.ID, m.ID)
		cur.Status = status
		cur.CompletedAt = completedAt
		got, err := mgr.UpdateMission(cur)
		if err != nil {
			t.Fatal(err)
		}
		return *got
	}
	forged := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

	if got := set(MissionActive, &forged); got.CompletedAt != nil {
		t.Errorf("an open mission has no completedAt, got %v", got.CompletedAt)
	}
	done := set(MissionComplete, &forged)
	if done.CompletedAt == nil || done.CompletedAt.Equal(forged) {
		t.Fatalf("closing stamps the server's time, got %v", done.CompletedAt)
	}
	stamp := *done.CompletedAt
	if got := set(MissionCancelled, nil); got.CompletedAt == nil || !got.CompletedAt.Equal(stamp) {
		t.Errorf("Done → Cancelled keeps the close time, got %v want %v", got.CompletedAt, stamp)
	}
	if got := set(MissionOpen, &forged); got.CompletedAt != nil {
		t.Errorf("reopen clears completedAt, got %v", got.CompletedAt)
	}
	if got := missionByID(t, mgr, n.ID, m.ID); got.CompletedAt != nil || got.Status != MissionOpen {
		t.Errorf("stored after reopen = %+v", got)
	}
}

func TestMissionStatusSummary(t *testing.T) {
	tests := []struct {
		from, to string
		released int
		want     string
	}{
		{MissionOpen, MissionActive, 0, `Mission "Water" in progress`},
		{MissionActive, MissionOpen, 0, `Mission "Water" back to open`},
		{MissionActive, MissionComplete, 3, `Mission "Water" done — 3 stations released`},
		{MissionActive, MissionComplete, 1, `Mission "Water" done — 1 station released`},
		{MissionOpen, MissionComplete, 0, `Mission "Water" done`},
		{MissionActive, MissionCancelled, 2, `Mission "Water" cancelled — 2 stations released`},
		{MissionComplete, MissionCancelled, 0, `Mission "Water" cancelled`},
		{MissionCancelled, MissionComplete, 0, `Mission "Water" done`},
		{MissionComplete, MissionOpen, 0, `Mission "Water" reopened`},
		{MissionCancelled, MissionActive, 0, `Mission "Water" reopened, in progress`},
		{MissionActive, MissionActive, 0, `Mission "Water" updated`},
	}
	for _, tt := range tests {
		t.Run(tt.from+"→"+tt.to, func(t *testing.T) {
			if got := missionStatusSummary("Water", tt.from, tt.to, tt.released); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCancelMissionTimelineSaysCancelled(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	ci, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Second ambulance"})
	mgr.AssignMission(n.ID, ci.ID, m.ID)
	cur := missionByID(t, mgr, n.ID, m.ID)
	cur.Status = MissionCancelled
	if _, err := mgr.UpdateMission(cur); err != nil {
		t.Fatal(err)
	}
	events, _ := mgr.GetEvents(n.ID)
	var summaries []string
	for _, e := range events {
		summaries = append(summaries, e.Summary)
	}
	all := strings.Join(summaries, "\n")
	if !strings.Contains(all, `Mission "Second ambulance" cancelled — 1 station released`) {
		t.Errorf("timeline lacks the cancel line:\n%s", all)
	}
	if !strings.Contains(all, `KD7BBC auto-unassigned from cancelled mission "Second ambulance"`) {
		t.Errorf("timeline lacks the release line:\n%s", all)
	}
	if strings.Contains(all, "done") || strings.Contains(all, "completed") {
		t.Errorf("a cancelled mission must not be logged as done:\n%s", all)
	}
}

// Removing a station never starts a mission: a mission NCS set back to Open
// by hand stays Open while stations come off it (review of C1). Only an
// assignment starts one.
func TestMissionLifecycleKeepsManualOpenOnRemoval(t *testing.T) {
	steps := []struct {
		name   string
		remove func(mgr *Manager, netID, ciID, missionID string) error
	}{
		{"unassign", func(mgr *Manager, netID, ciID, mid string) error {
			_, err := mgr.UnassignMission(netID, ciID, mid)
			return err
		}},
		{"unassign all", func(mgr *Manager, netID, ciID, _ string) error {
			_, err := mgr.UnassignAllMissions(netID, ciID)
			return err
		}},
		{"check out", func(mgr *Manager, netID, ciID, _ string) error {
			return mgr.CheckOut(netID, ciID)
		}},
	}
	for _, s := range steps {
		t.Run(s.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
			b, _ := mgr.CheckIn(n.ID, "W1AW", "", "")
			m := createWith(t, mgr, n.ID, "Deploy", a.ID, b.ID)
			m.Status = MissionOpen // manual override
			if _, err := mgr.UpdateMission(m); err != nil {
				t.Fatal(err)
			}
			drainEvents(mgr)
			if err := s.remove(mgr, n.ID, a.ID, m.ID); err != nil {
				t.Fatal(err)
			}
			if got := missionByID(t, mgr, n.ID, m.ID).Status; got != MissionOpen {
				t.Errorf("status = %q, want the manual open kept", got)
			}
			for _, e := range mustEvents(t, mgr, n.ID) {
				if strings.Contains(e.Summary, "in progress") {
					t.Errorf("removing a station logged a start: %q", e.Summary)
				}
			}
			// Assigning still starts it.
			c, _ := mgr.CheckIn(n.ID, "N0CALL", "", "")
			if _, err := mgr.AssignMission(n.ID, c.ID, m.ID); err != nil {
				t.Fatal(err)
			}
			if got := missionByID(t, mgr, n.ID, m.ID).Status; got != MissionActive {
				t.Errorf("after assign status = %q, want active", got)
			}
		})
	}
}

// createWith is a test shorthand: create a mission with the given check-ins
// on it.
func createWith(t *testing.T, mgr *Manager, netID, title string, ids ...string) store.NetMission {
	t.Helper()
	ms, _, _, err := mgr.CreateMissionWithAssignees(store.NetMission{NetID: netID, Title: title}, ids)
	if err != nil {
		t.Fatal(err)
	}
	return *ms
}

func mustEvents(t *testing.T, mgr *Manager, netID string) []store.NetEvent {
	t.Helper()
	events, err := mgr.GetEvents(netID)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// Reopening a closed mission sets its status from its crew: close released
// everyone, so a reopen asked as "in progress" comes back Open (nobody is on
// it), keeping the "no station → Open" invariant.
func TestReopenMissionFollowsCrew(t *testing.T) {
	for _, closed := range []string{MissionComplete, MissionCancelled} {
		for _, reopenTo := range []string{MissionOpen, MissionActive} {
			t.Run(closed+"→"+reopenTo, func(t *testing.T) {
				mgr := newTestManager(t)
				n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
				mgr.OpenNet(n.ID)
				a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
				m := createWith(t, mgr, n.ID, "Deploy", a.ID)
				m.Status = closed
				if _, err := mgr.UpdateMission(m); err != nil {
					t.Fatal(err)
				}
				m.Status = reopenTo
				got, err := mgr.UpdateMission(m)
				if err != nil {
					t.Fatal(err)
				}
				if got.Status != MissionOpen {
					t.Errorf("reopened status = %q, want open (no crew)", got.Status)
				}
				if st := missionByID(t, mgr, n.ID, m.ID).Status; st != MissionOpen {
					t.Errorf("stored status = %q, want open", st)
				}
				// Assigning starts it again.
				if _, err := mgr.AssignMission(n.ID, a.ID, m.ID); err != nil {
					t.Fatal(err)
				}
				if st := missionByID(t, mgr, n.ID, m.ID).Status; st != MissionActive {
					t.Errorf("after assign status = %q, want active", st)
				}
			})
		}
	}
}

// A manual Start (open → in progress with nobody on it) is an override and
// is kept: only a reopen is normalised.
func TestManualStartKept(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})
	m.Status = MissionActive
	got, err := mgr.UpdateMission(*m)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != MissionActive {
		t.Errorf("manual start status = %q, want active", got.Status)
	}
}

// failMissionStore fails every SaveNetMission once flipped.
type failMissionStore struct {
	store.Store
	fail bool
}

func (f *failMissionStore) SaveNetMission(ms store.NetMission) error {
	if f.fail {
		return fmt.Errorf("simulated persist failure")
	}
	return f.Store.SaveNetMission(ms)
}

// A close whose mission row cannot be saved changes nothing: the mission
// stays as it was and its stations keep their status and assignment.
func TestCloseMissionPersistFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s := store.NewSQLiteStore(path)
	if err := s.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	fs := &failMissionStore{Store: s}
	tracker := station.NewMemoryTracker(config.StationConfig{StaleTimeout: time.Hour, TrackMaxPoints: 10})
	mgr := NewManager(fs, tracker)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m := createWith(t, mgr, n.ID, "Deploy", a.ID)
	cur := checkInByID(t, mgr, n.ID, a.ID)
	cur.Status = OpEnRoute
	if _, err := mgr.UpdateCheckIn(cur); err != nil {
		t.Fatal(err)
	}
	drainEvents(mgr)

	fs.fail = true
	m.Status = MissionComplete
	if _, err := mgr.UpdateMissionWithResult(m); err == nil {
		t.Fatal("want the persist error")
	}
	got := missionByID(t, mgr, n.ID, m.ID)
	if got.Status != MissionActive || got.CompletedAt != nil || len(got.WorkedBy) != 0 {
		t.Errorf("mission changed after a failed save: %+v", got)
	}
	ci := checkInByID(t, mgr, n.ID, a.ID)
	if ci.Status != OpEnRoute || len(ci.MissionIDs) != 1 || ci.MissionIDs[0] != m.ID {
		t.Errorf("station changed after a failed save: status %q missions %v", ci.Status, ci.MissionIDs)
	}
	select {
	case evt := <-mgr.Events():
		t.Errorf("a failed save emitted %s", evt.Type)
	default:
	}
}

// Unassigning a station from its last live mission releases it the way a
// close does: a working status (assigned, en route, on scene) returns to
// Available; Standing by and Missing keep theirs; a station still on another
// live mission keeps its status.
func TestUnassignReleasesLikeClose(t *testing.T) {
	cases := []struct {
		status    string
		otherLive bool
		want      string
	}{
		{OpAssigned, false, OpAvailable},
		{OpEnRoute, false, OpAvailable},
		{OpOnScene, false, OpAvailable},
		{OpBRB, false, OpBRB},
		{OpMissing, false, OpMissing},
		{OpEnRoute, true, OpEnRoute},
	}
	for _, all := range []bool{false, true} {
		for _, c := range cases {
			name := fmt.Sprintf("%s other=%v all=%v", c.status, c.otherLive, all)
			t.Run(name, func(t *testing.T) {
				if all && c.otherLive {
					t.Skip("unassign-all leaves no other mission")
				}
				mgr := newTestManager(t)
				n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
				mgr.OpenNet(n.ID)
				a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
				m := createWith(t, mgr, n.ID, "Deploy", a.ID)
				if c.otherLive {
					createWith(t, mgr, n.ID, "Other", a.ID)
				}
				cur := checkInByID(t, mgr, n.ID, a.ID)
				cur.Status = c.status
				if _, err := mgr.UpdateCheckIn(cur); err != nil {
					t.Fatal(err)
				}
				var err error
				if all {
					_, err = mgr.UnassignAllMissions(n.ID, a.ID)
				} else {
					_, err = mgr.UnassignMission(n.ID, a.ID, m.ID)
				}
				if err != nil {
					t.Fatal(err)
				}
				if got := checkInByID(t, mgr, n.ID, a.ID).Status; got != c.want {
					t.Errorf("status = %q, want %q", got, c.want)
				}
			})
		}
	}
}

// An automatic start or reopen is folded into the line that caused it, not
// logged as a second timeline entry.
func TestMissionLifecycleFoldsIntoAssignmentLine(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	a, _ := mgr.CheckIn(n.ID, "KD7BBC", "", "")
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Deploy"})

	steps := []struct {
		name string
		do   func() error
		want string
	}{
		{"assign", func() error { _, err := mgr.AssignMission(n.ID, a.ID, m.ID); return err },
			`KD7BBC assigned to mission "Deploy" — now in progress`},
		{"unassign", func() error { _, err := mgr.UnassignMission(n.ID, a.ID, m.ID); return err },
			`KD7BBC unassigned from mission "Deploy" — back to open`},
		{"assign again", func() error { _, err := mgr.AssignMission(n.ID, a.ID, m.ID); return err },
			`KD7BBC assigned to mission "Deploy" — now in progress`},
		{"unassign all", func() error { _, err := mgr.UnassignAllMissions(n.ID, a.ID); return err },
			`KD7BBC unassigned from all missions — "Deploy" back to open`},
		{"assign for checkout", func() error { _, err := mgr.AssignMission(n.ID, a.ID, m.ID); return err },
			`KD7BBC assigned to mission "Deploy" — now in progress`},
		{"check out", func() error { return mgr.CheckOut(n.ID, a.ID) },
			`KD7BBC checked out — "Deploy" back to open`},
	}
	for _, s := range steps {
		before := len(mustEvents(t, mgr, n.ID))
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		events := mustEvents(t, mgr, n.ID)
		added := events[before:]
		if len(added) != 1 {
			var sums []string
			for _, e := range added {
				sums = append(sums, e.Type+": "+e.Summary)
			}
			t.Errorf("%s: %d timeline lines %v, want 1", s.name, len(added), sums)
			continue
		}
		if added[0].Summary != s.want {
			t.Errorf("%s: summary = %q, want %q", s.name, added[0].Summary, s.want)
		}
	}
}

func TestUpdateMissionNotFoundIsTyped(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	cases := []store.NetMission{
		{NetID: n.ID, ID: "nope", Title: "X", Status: MissionOpen},
		{NetID: "no-net", ID: "nope", Title: "X", Status: MissionOpen},
	}
	for _, c := range cases {
		if _, err := mgr.UpdateMissionWithResult(c); !errors.Is(err, ErrMissionNotFound) {
			t.Errorf("net %q: err = %v, want ErrMissionNotFound", c.NetID, err)
		}
	}
}

// TestMissionUnassignedSince: the wait clock behind "Needs a station ·
// waiting 3m" (owner decision Q5: late after N minutes *unassigned*) starts
// when the mission last had nobody on it, not when it was created. Set on
// create, cleared by the first station, stamped again when the last one
// leaves (unassign, unassign-all, check out), cleared on close and stamped
// again on reopen. A client's copy is ignored.
func TestMissionUnassignedSince(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, b := newTwoOperatorNet(t, mgr)
	m, err := mgr.CreateMission(store.NetMission{NetID: netID, Title: "Deploy"})
	if err != nil {
		t.Fatal(err)
	}
	if m.UnassignedSince == nil || !m.UnassignedSince.Equal(m.CreatedAt) {
		t.Fatalf("new unassigned mission: unassignedSince = %v, want createdAt %v", m.UnassignedSince, m.CreatedAt)
	}

	update := func(status string) error {
		cur := missionByID(t, mgr, netID, m.ID)
		cur.Status = status
		forged := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
		cur.UnassignedSince = &forged
		_, err := mgr.UpdateMission(cur)
		return err
	}
	steps := []struct {
		name    string
		do      func() error
		wantSet bool // nil vs stamped
		fresh   bool // stamped during this step (not carried over)
	}{
		{"first station clears it", func() error { _, err := mgr.AssignMission(netID, a.ID, m.ID); return err }, false, false},
		{"second station keeps it clear", func() error { _, err := mgr.AssignMission(netID, b.ID, m.ID); return err }, false, false},
		{"one of two off keeps it clear", func() error { _, err := mgr.UnassignMission(netID, a.ID, m.ID); return err }, false, false},
		{"last station off stamps it", func() error { _, err := mgr.UnassignMission(netID, b.ID, m.ID); return err }, true, true},
		{"manual In progress with nobody keeps the stamp, ignores the client's", func() error { return update(MissionActive) }, true, false},
		{"assign clears it", func() error { _, err := mgr.AssignMission(netID, a.ID, m.ID); return err }, false, false},
		{"unassign-all stamps it", func() error { _, err := mgr.UnassignAllMissions(netID, a.ID); return err }, true, true},
		{"assign clears it again", func() error { _, err := mgr.AssignMission(netID, b.ID, m.ID); return err }, false, false},
		{"close clears it", func() error { return update(MissionComplete) }, false, false},
		{"reopen stamps it", func() error { return update(MissionOpen) }, true, true},
		{"assign clears it once more", func() error { _, err := mgr.AssignMission(netID, a.ID, m.ID); return err }, false, false},
		{"checking out the last station stamps it", func() error { return mgr.CheckOut(netID, a.ID) }, true, true},
	}
	var prev *time.Time
	for _, s := range steps {
		before := time.Now().UTC().Add(-time.Second)
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		got := missionByID(t, mgr, netID, m.ID).UnassignedSince
		switch {
		case !s.wantSet && got != nil:
			t.Errorf("%s: unassignedSince = %v, want nil", s.name, got)
		case s.wantSet && got == nil:
			t.Errorf("%s: unassignedSince = nil, want a time", s.name)
		case s.wantSet && s.fresh && got.Before(before):
			t.Errorf("%s: unassignedSince = %v, want stamped now (after %v)", s.name, got, before)
		case s.wantSet && !s.fresh && (prev == nil || !got.Equal(*prev)):
			t.Errorf("%s: unassignedSince = %v, want the earlier stamp %v", s.name, got, prev)
		}
		prev = got
	}
}

// TestCreateMissionWithAssigneesHasNoUnassignedSince: a mission created with
// a station on it never waited.
func TestCreateMissionWithAssigneesHasNoUnassignedSince(t *testing.T) {
	mgr := newTestManager(t)
	netID, a, _ := newTwoOperatorNet(t, mgr)
	m, _, _, err := mgr.CreateMissionWithAssignees(store.NetMission{NetID: netID, Title: "Deploy"}, []string{a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if m.UnassignedSince != nil {
		t.Errorf("returned unassignedSince = %v, want nil", m.UnassignedSince)
	}
	if got := missionByID(t, mgr, netID, m.ID).UnassignedSince; got != nil {
		t.Errorf("stored unassignedSince = %v, want nil", got)
	}
}

// An edit (title, description, location, priority) is a partial update: it
// keeps the status, completedAt and the crew record, and the timeline says
// what changed rather than "updated" (review M16).
func TestMissionEditSummary(t *testing.T) {
	base := store.NetMission{Title: "Flat tire", Priority: TrafficRoutine, Description: "mile 41", Location: "Rest Stop 2"}
	with := func(f func(*store.NetMission)) store.NetMission {
		m := base
		f(&m)
		return m
	}
	tests := []struct {
		name string
		to   store.NetMission
		want string
	}{
		{"nothing changed", base, `Mission "Flat tire" updated`},
		{"escalated", with(func(m *store.NetMission) { m.Priority = TrafficEmergency }), `Mission "Flat tire" priority Routine → Emergency`},
		{"lowered", with(func(m *store.NetMission) { m.Priority = TrafficWelfare }), `Mission "Flat tire" priority Routine → Welfare`},
		{"renamed", with(func(m *store.NetMission) { m.Title = "Rider injured" }), `Mission "Flat tire" renamed "Rider injured"`},
		{"description", with(func(m *store.NetMission) { m.Description = "mile 42" }), `Mission "Flat tire" details edited`},
		{"location", with(func(m *store.NetMission) { m.Location = "Rest Stop 3" }), `Mission "Flat tire" location Rest Stop 3`},
		{"location cleared", with(func(m *store.NetMission) { m.Location = "" }), `Mission "Flat tire" location cleared`},
		{"renamed and escalated", with(func(m *store.NetMission) {
			m.Title = "Rider injured"
			m.Priority = TrafficEmergency
		}), `Mission "Flat tire" renamed "Rider injured"; priority Routine → Emergency`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := missionEditSummary(base, tt.to); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestUpdateMissionEditValidation(t *testing.T) {
	tests := []struct {
		name    string
		edit    func(*store.NetMission)
		wantErr bool
	}{
		{"rename", func(m *store.NetMission) { m.Title = "Rider injured" }, false},
		{"escalate", func(m *store.NetMission) { m.Priority = TrafficEmergency }, false},
		{"every priority", func(m *store.NetMission) { m.Priority = TrafficWelfare }, false},
		{"empty title", func(m *store.NetMission) { m.Title = "" }, true},
		{"blank title", func(m *store.NetMission) { m.Title = "   " }, true},
		{"unknown priority", func(m *store.NetMission) { m.Priority = "urgent" }, true},
		{"none is a station's traffic, not a priority", func(m *store.NetMission) { m.Priority = TrafficNone }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mgr := newTestManager(t)
			n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
			mgr.OpenNet(n.ID)
			m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Flat tire"})
			ed := *m
			tt.edit(&ed)
			_, err := mgr.UpdateMission(ed)
			if !tt.wantErr {
				if err != nil {
					t.Fatalf("UpdateMission: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidMission) {
				t.Fatalf("err = %v, want ErrInvalidMission", err)
			}
			if got := missionByID(t, mgr, n.ID, m.ID); got.Title != "Flat tire" || got.Priority != TrafficRoutine {
				t.Errorf("rejected edit changed the mission: %+v", got)
			}
		})
	}
}

// A mission stored with a legacy priority word keeps it through an edit
// that does not touch the priority.
func TestUpdateMissionKeepsLegacyPriority(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Old", Priority: "high"})
	ed := *m
	ed.Title = "Renamed"
	if _, err := mgr.UpdateMission(ed); err != nil {
		t.Fatalf("UpdateMission: %v", err)
	}
	if got := missionByID(t, mgr, n.ID, m.ID); got.Priority != "high" || got.Title != "Renamed" {
		t.Errorf("got %+v", got)
	}
}

func TestEditMissionTimelineSaysWhatChanged(t *testing.T) {
	mgr := newTestManager(t)
	n, _ := mgr.CreateNet(store.Net{Name: "Test Net"})
	mgr.OpenNet(n.ID)
	m, _ := mgr.CreateMission(store.NetMission{NetID: n.ID, Title: "Flat tire"})
	ed := *m
	ed.Priority = TrafficEmergency
	if _, err := mgr.UpdateMission(ed); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range mustEvents(t, mgr, n.ID) {
		if e.Type == "mission_updated" && e.Summary == `Mission "Flat tire" priority Routine → Emergency` {
			found = true
		}
	}
	if !found {
		t.Errorf("no escalation line in the timeline: %+v", mustEvents(t, mgr, n.ID))
	}
}
