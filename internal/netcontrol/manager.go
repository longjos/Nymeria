package netcontrol

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/narvel/nymeria/internal/netprofile"
	"github.com/narvel/nymeria/internal/station"
	"github.com/narvel/nymeria/internal/store"
)

// Sentinel errors for net profile / ride config operations, so handlers can
// pick the right HTTP status with errors.Is.
var (
	ErrInvalidProfile    = errors.New("invalid profile")
	ErrNotDraft          = errors.New("profile can only change while the net is a draft")
	ErrProfileMismatch   = errors.New("net profile has no ride config")
	ErrNetClosed         = errors.New("net is closed")
	ErrInvalidRideConfig = errors.New("invalid ride config")
	ErrNotCheckedOut     = errors.New("station is still checked in")
	ErrAlreadyCheckedIn  = errors.New("station is already checked in again")
	ErrCheckInNotFound   = errors.New("check-in not found")
	ErrRollCallOpen      = errors.New("a roll call is already open")
	ErrNoRollCall        = errors.New("no roll call is open")
	// ErrInvalidMissionStatus: not one of open, active, complete, cancelled
	// (or a closed status on a mission being created).
	ErrInvalidMissionStatus = errors.New("invalid mission status")
	// ErrMissionClosed: a station cannot be put on a Done or Cancelled
	// mission; reopen it first.
	ErrMissionClosed = errors.New("mission is closed")

	// ErrInvalidMission: an edit that would leave the mission without a
	// title, or move it to a priority that is not routine, priority,
	// welfare or emergency.
	ErrInvalidMission = errors.New("invalid mission")

	// ErrMissionNotFound: no such mission (or net) to update.
	ErrMissionNotFound = errors.New("mission not found")
)

// trackedRef maps a tracked station callsign back to its check-in.
type trackedRef struct {
	netID     string
	checkInID string
}

// Manager manages net control operations with persistence and events.
type Manager struct {
	store        store.Store
	tracker      station.Tracker
	mu           sync.RWMutex
	nets         map[string]store.Net
	checkIns     map[string][]store.NetCheckIn // keyed by netID
	missions     map[string][]store.NetMission // keyed by netID
	trackedIndex map[string]trackedRef         // station callsign → check-in reference
	events       chan Event
	rideConfigs  map[string]store.NetRideConfig // keyed by netID; only nets whose profile is/was bike-ride
}

// NewManager creates a new net control Manager.
func NewManager(s store.Store, t station.Tracker) *Manager {
	return &Manager{
		store:        s,
		tracker:      t,
		nets:         make(map[string]store.Net),
		checkIns:     make(map[string][]store.NetCheckIn),
		missions:     make(map[string][]store.NetMission),
		trackedIndex: make(map[string]trackedRef),
		events:       make(chan Event, 64),
		rideConfigs:  make(map[string]store.NetRideConfig),
	}
}

// Load loads non-archived nets and their data from the store.
func (m *Manager) Load() error {
	nets, err := m.store.LoadNets()
	if err != nil {
		return fmt.Errorf("load nets: %w", err)
	}

	cfgs, err := m.store.LoadNetRideConfigs()
	if err != nil {
		return fmt.Errorf("load net ride configs: %w", err)
	}
	cfgByNetID := make(map[string]store.NetRideConfig, len(cfgs))
	for _, c := range cfgs {
		cfgByNetID[c.NetID] = c
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for _, n := range nets {
		if n.Status == StatusArchived {
			continue
		}
		m.nets[n.ID] = n

		cis, err := m.store.LoadNetCheckIns(n.ID)
		if err != nil {
			return fmt.Errorf("load check-ins for net %s: %w", n.ID, err)
		}
		m.checkIns[n.ID] = cis

		missions, err := m.store.LoadNetMissions(n.ID)
		if err != nil {
			return fmt.Errorf("load missions for net %s: %w", n.ID, err)
		}
		m.missions[n.ID] = missions

		if c, ok := cfgByNetID[n.ID]; ok {
			m.rideConfigs[n.ID] = c
		}
	}

	m.rebuildTrackedIndex()

	return nil
}

// Events returns the events channel for WebSocket broadcast.
func (m *Manager) Events() <-chan Event {
	return m.events
}

// CreateNet creates a new net.
func (m *Manager) CreateNet(n store.Net) (*store.Net, error) {
	if strings.TrimSpace(n.Name) == "" {
		return nil, fmt.Errorf("net name is required")
	}

	n.ID = uuid.New().String()
	if n.Type == "" {
		n.Type = "tactical"
	}
	if n.Status == "" {
		n.Status = StatusDraft
	}
	// A fresh net's JSON slice fields must never be nil — a client that
	// omitted them in the create request would otherwise get `null` back on
	// this response and on every GET /nets until the process restarts and
	// reloads from SQLite (whose LoadNet/LoadNets already normalize).
	if n.WxExtraZones == nil {
		n.WxExtraZones = []string{}
	}
	if n.WxInterruptEvents == nil {
		n.WxInterruptEvents = []string{}
	}

	n.Profile = netprofile.Normalize(n.Profile)
	if !netprofile.Valid(n.Profile) {
		return nil, fmt.Errorf("%w %q", ErrInvalidProfile, n.Profile)
	}
	profile, _ := netprofile.Get(n.Profile)

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	var rideCfg *store.NetRideConfig
	if profile.HasRideConfig {
		cfg := netprofile.DefaultRideConfig(n.ID)
		if err := m.store.SaveNetRideConfig(cfg); err != nil {
			return nil, fmt.Errorf("persist ride config: %w", err)
		}
		rideCfg = &cfg
	}

	m.mu.Lock()
	m.nets[n.ID] = n
	m.checkIns[n.ID] = nil
	m.missions[n.ID] = nil
	if rideCfg != nil {
		m.rideConfigs[n.ID] = *rideCfg
	}
	m.mu.Unlock()

	m.emit(Event{Type: EventNetCreated, Data: n})
	if rideCfg != nil {
		m.emit(Event{Type: EventNetRideConfigUpdated, Data: *rideCfg})
	}

	return &n, nil
}

// OpenNet transitions a net from draft to open.
func (m *Manager) OpenNet(id string) error {
	m.mu.Lock()
	n, ok := m.nets[id]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("net %q not found", id)
	}

	n.Status = StatusOpen
	// The first open is the net's start of operations; re-opening must not
	// rewrite it, or the log loses when the net actually began.
	if n.OpenedAt == nil || n.OpenedAt.IsZero() {
		now := time.Now().UTC()
		n.OpenedAt = &now
	}
	// An open net cannot also carry a close time.
	n.ClosedAt = nil
	m.nets[id] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return fmt.Errorf("persist net: %w", err)
	}

	m.logEvent(id, "net_opened", n.NCSCallsign, fmt.Sprintf("Net %q opened by %s", n.Name, n.NCSCallsign))
	m.emit(Event{Type: EventNetUpdated, Data: n})

	return nil
}

// CloseNet closes a net and generates a summary.
func (m *Manager) CloseNet(id string) (*store.Net, *NetSummary, error) {
	m.mu.Lock()
	n, ok := m.nets[id]
	if !ok {
		m.mu.Unlock()
		return nil, nil, fmt.Errorf("net %q not found", id)
	}

	// A roll call still open when the net ends is dropped, not scored:
	// nobody is marked missed or Missing by closing the net.
	var rc rollCallResult
	if n.RollCallOpen() {
		var err error
		if n, rc, err = m.closeRollCallLocked(id, false); err != nil {
			m.mu.Unlock()
			return nil, nil, err
		}
	}

	now := time.Now().UTC()
	n.Status = StatusClosed
	n.ClosedAt = &now
	m.nets[id] = n

	cis := m.checkIns[id]
	missions := m.missions[id]
	m.mu.Unlock()

	for _, ci := range rc.updated {
		m.emit(Event{Type: EventCheckInUpdated, Data: ci})
	}

	if err := m.store.SaveNet(n); err != nil {
		return nil, nil, fmt.Errorf("persist net: %w", err)
	}

	// Generate summary.
	trafficCounts := make(map[string]int)
	for _, ci := range cis {
		if ci.Traffic != TrafficNone {
			trafficCounts[ci.Traffic]++
		}
	}

	var duration string
	if n.OpenedAt != nil {
		d := now.Sub(*n.OpenedAt)
		hours := int(d.Hours())
		mins := int(d.Minutes()) % 60
		if hours > 0 {
			duration = fmt.Sprintf("%dh %dm", hours, mins)
		} else {
			duration = fmt.Sprintf("%dm", mins)
		}
	}

	summary := &NetSummary{
		NetID:         id,
		Name:          n.Name,
		Duration:      duration,
		TotalCheckIns: len(cis),
		TotalMissions: len(missions),
		TrafficCounts: trafficCounts,
	}

	m.logEvent(id, "net_closed", n.NCSCallsign, fmt.Sprintf("Net %q closed — %d check-ins, %s", n.Name, len(cis), duration))
	m.emit(Event{Type: EventNetUpdated, Data: n})

	return &n, summary, nil
}

// TransferNCS transfers net control to a new operator.
func (m *Manager) TransferNCS(netID, newCallsign, newUserID string) error {
	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("net %q not found", netID)
	}

	oldCallsign := n.NCSCallsign
	n.NCSCallsign = newCallsign
	n.NCSUserID = newUserID
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return fmt.Errorf("persist net: %w", err)
	}

	m.logEvent(netID, "ncs_transfer", newCallsign, fmt.Sprintf("NCS transferred from %s to %s", oldCallsign, newCallsign))
	m.emit(Event{Type: EventNetUpdated, Data: n})

	return nil
}

// SetOpsView saves the NCS ops view (map viewport) on the net.
func (m *Manager) SetOpsView(netID string, lat, lon, zoom float64) error {
	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("net %q not found", netID)
	}

	n.OpsViewLat = &lat
	n.OpsViewLon = &lon
	n.OpsViewZoom = &zoom
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return fmt.Errorf("persist net: %w", err)
	}

	m.emit(Event{Type: EventNetUpdated, Data: n})

	return nil
}

// baseCallsign strips an APRS SSID suffix, so KG4YFA-4 and KG4YFA resolve to
// the same operator. Returns "" for input with no callsign part.
func baseCallsign(cs string) string {
	cs = strings.ToUpper(strings.TrimSpace(cs))
	if i := strings.IndexByte(cs, '-'); i >= 0 {
		cs = cs[:i]
	}
	return cs
}

// inheritedCategory returns the category of the most recently checked-out
// check-in in this net sharing callsign's base callsign, or "" if there is
// none. Only released check-ins are considered: a station that is still on
// the roster is a separate live unit, not a returning one. CatGeneral is
// never inherited — it carries no information and would mask nothing.
func (m *Manager) inheritedCategory(netID, callsign string) string {
	base := baseCallsign(callsign)
	if base == "" {
		return ""
	}

	m.mu.RLock()
	defer m.mu.RUnlock()

	var best string
	var bestAt time.Time
	for _, ci := range m.checkIns[netID] {
		if ci.CheckedOutAt == nil {
			continue
		}
		if ci.Category == "" || ci.Category == CatGeneral {
			continue
		}
		if baseCallsign(ci.Callsign) != base {
			continue
		}
		if best == "" || ci.CheckedOutAt.After(bestAt) {
			best, bestAt = ci.Category, *ci.CheckedOutAt
		}
	}
	return best
}

// CheckIn registers an operator in the net.
func (m *Manager) CheckIn(netID, callsign, traffic, category string) (*store.NetCheckIn, error) {
	m.mu.RLock()
	_, ok := m.nets[netID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("net %q not found", netID)
	}

	if strings.TrimSpace(callsign) == "" {
		return nil, fmt.Errorf("callsign is required")
	}

	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	if traffic == "" {
		traffic = TrafficNone
	}

	if category == "" {
		// A station that checked out and is checking back in — often under a
		// different SSID of the same base callsign — keeps the operational
		// role the NCS already gave it. Without this, a SAG vehicle that
		// re-checks in reverts to CatGeneral and silently vanishes from the
		// SAG dispatch picker with no visible cause.
		category = m.inheritedCategory(netID, callsign)
	}
	if category == "" {
		category = CatGeneral
	}
	if !ValidCategories[category] {
		return nil, fmt.Errorf("invalid category %q", category)
	}

	now := time.Now().UTC()
	ci := store.NetCheckIn{
		ID:          uuid.New().String(),
		NetID:       netID,
		Callsign:    callsign,
		Status:      OpAvailable,
		Traffic:     traffic,
		Category:    category,
		Source:      "voice",
		CheckedInAt: now,
		LastHeard:   now,
	}

	// Auto-populate from tracker if known.
	if m.tracker != nil {
		m.autoPopulate(&ci)
		m.discoverDevices(&ci)
	}

	// Auto-populate tactical call from alias table if empty.
	if ci.TacticalCall == "" && m.store != nil {
		if aliases, err := m.store.LoadTacticalAliases(); err == nil {
			for _, a := range aliases {
				if a.Callsign == ci.Callsign {
					ci.TacticalCall = a.Alias
					break
				}
			}
		}
	}

	// Set source based on whether position data was found.
	if ci.Lat != nil && ci.Lon != nil {
		ci.Source = "aprs"
	}

	if err := m.store.SaveNetCheckIn(ci); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.mu.Lock()
	m.checkIns[netID] = append(m.checkIns[netID], ci)
	m.mu.Unlock()

	trafficStr := ""
	if traffic != TrafficNone {
		trafficStr = fmt.Sprintf(" with %s traffic", traffic)
	}
	catStr := ""
	if category != CatGeneral {
		catStr = fmt.Sprintf(" [%s]", category)
	}
	m.logEvent(netID, "checkin", callsign, fmt.Sprintf("%s checked in%s%s", callsign, trafficStr, catStr))
	m.emit(Event{Type: EventCheckInCreated, Data: ci})

	return &ci, nil
}

// UpdateCheckIn updates an operator's check-in.
func (m *Manager) UpdateCheckIn(ci store.NetCheckIn) (*store.NetCheckIn, error) {
	m.mu.Lock()
	cis, ok := m.checkIns[ci.NetID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", ci.NetID)
	}

	found := false
	for i, existing := range cis {
		if existing.ID == ci.ID {
			// Preserve immutable fields.
			ci.CheckedInAt = existing.CheckedInAt
			// Roll-call state is the server's (StartRollCall, CloseRollCall,
			// RecordRollCallResponse): a client's older copy must not undo it.
			ci.RollCallPending = existing.RollCallPending
			ci.RollCallAnsweredAt = existing.RollCallAnsweredAt
			ci.MissedRollCalls = existing.MissedRollCalls
			if ci.Callsign == "" {
				ci.Callsign = existing.Callsign
			}
			if ci.NetID == "" {
				ci.NetID = existing.NetID
			}

			// For voice-only operators, any NCS interaction refreshes LastHeard
			// (they have no APRS to auto-update it). For APRS operators, preserve
			// the APRS-driven timestamp.
			if existing.Source == "voice" {
				ci.LastHeard = time.Now().UTC()
			} else if ci.LastHeard.IsZero() {
				ci.LastHeard = existing.LastHeard
			}

			cis[i] = ci
			found = true
			break
		}
	}

	if !found {
		m.mu.Unlock()
		return nil, fmt.Errorf("check-in %q not found", ci.ID)
	}

	m.checkIns[ci.NetID] = cis
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(ci); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.logEvent(ci.NetID, "status_change", ci.Callsign, fmt.Sprintf("%s status → %s", ci.Callsign, ci.Status))
	m.emit(Event{Type: EventCheckInUpdated, Data: ci})

	return &ci, nil
}

// ReCheckIn checks a checked-out station back in: a new check-in for the
// same callsign that carries its tactical call, operator name and category.
// The old check-in stays released, so the net's history (timeline, ICS-309)
// keeps the gap. Refused while the old one is still active, or once the
// callsign is checked in again (no duplicate rows).
func (m *Manager) ReCheckIn(netID, checkInID string) (*store.NetCheckIn, error) {
	m.mu.RLock()
	cis, ok := m.checkIns[netID]
	if !ok {
		if _, netOK := m.nets[netID]; !netOK {
			m.mu.RUnlock()
			return nil, fmt.Errorf("net %q not found", netID)
		}
	}
	var old *store.NetCheckIn
	for i := range cis {
		if cis[i].ID == checkInID {
			c := cis[i]
			old = &c
			break
		}
	}
	if old == nil {
		m.mu.RUnlock()
		return nil, fmt.Errorf("check-in %q: %w", checkInID, ErrCheckInNotFound)
	}
	if old.Status != OpReleased {
		m.mu.RUnlock()
		return nil, ErrNotCheckedOut
	}
	for _, c := range cis {
		if c.Status != OpReleased && strings.EqualFold(c.Callsign, old.Callsign) {
			m.mu.RUnlock()
			return nil, ErrAlreadyCheckedIn
		}
	}
	m.mu.RUnlock()

	ci, err := m.CheckIn(netID, old.Callsign, "", old.Category)
	if err != nil {
		return nil, err
	}
	if rc := m.carryRollCall(netID, ci.ID, *old); rc != nil {
		ci = rc
	}
	changed := false
	if ci.TacticalCall == "" && old.TacticalCall != "" {
		ci.TacticalCall = old.TacticalCall
		changed = true
	}
	if ci.OperatorName == "" && old.OperatorName != "" {
		ci.OperatorName = old.OperatorName
		changed = true
	}
	if !changed {
		return ci, nil
	}
	return m.UpdateCheckIn(*ci)
}

// carryRollCall gives a station checked back in (ReCheckIn, the check-out
// undo) its place in the roll call still open: its answer if it answered
// this one, otherwise the wait, so it stays in the "N of M" and is scored on
// close. Nil when nothing changed (no roll call open, or it began after the
// old row checked out).
func (m *Manager) carryRollCall(netID, newID string, old store.NetCheckIn) *store.NetCheckIn {
	m.mu.Lock()
	n := m.nets[netID]
	if !n.RollCallOpen() || (old.CheckedOutAt != nil && old.CheckedOutAt.Before(*n.RollCallStartedAt)) {
		m.mu.Unlock()
		return nil
	}
	cis := m.checkIns[netID]
	for i := range cis {
		if cis[i].ID != newID {
			continue
		}
		if old.RollCallAnsweredAt != nil && !old.RollCallAnsweredAt.Before(*n.RollCallStartedAt) {
			cis[i].RollCallAnsweredAt = old.RollCallAnsweredAt
		} else {
			cis[i].RollCallPending = true
		}
		if err := m.store.SaveNetCheckIn(cis[i]); err != nil {
			log.Printf("netcontrol: persist roll call carry for %s: %v", cis[i].Callsign, err)
		}
		c := cis[i]
		m.checkIns[netID] = cis
		m.mu.Unlock()
		m.emit(Event{Type: EventCheckInUpdated, Data: c})
		return &c
	}
	m.mu.Unlock()
	return nil
}

// CheckOut releases an operator from the net.
func (m *Manager) CheckOut(netID, checkInID string) error {
	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("net %q not found", netID)
	}

	found := false
	for i, ci := range cis {
		if ci.ID == checkInID {
			now := time.Now().UTC()
			cis[i].Status = OpReleased
			cis[i].CheckedOutAt = &now
			// A station that leaves is no longer awaited by a roll call.
			cis[i].RollCallPending = false

			// Remove tracked stations from index.
			for _, ts := range cis[i].TrackedStations {
				delete(m.trackedIndex, ts.Callsign)
			}

			if err := m.store.SaveNetCheckIn(cis[i]); err != nil {
				m.mu.Unlock()
				return fmt.Errorf("persist check-in: %w", err)
			}

			// Auto-unpin if the callsign is pinned.
			n := m.nets[netID]
			pinChanged := false
			newPinned := make([]string, 0, len(n.PinnedStations))
			for _, p := range n.PinnedStations {
				if p == ci.Callsign {
					pinChanged = true
				} else {
					newPinned = append(newPinned, p)
				}
			}
			if pinChanged {
				n.PinnedStations = newPinned
				m.nets[netID] = n
				m.store.SaveNet(n)
			}

			m.checkIns[netID] = cis
			out := cis[i]
			// A station that leaves is off its missions' crews: the last one
			// out puts an in-progress mission back to Open.
			moves := m.missionLifecycleLocked(netID, out.MissionIDs, lifecycleSettle)
			m.mu.Unlock()

			m.logEvent(netID, "checkout", ci.Callsign,
				fmt.Sprintf("%s checked out", ci.Callsign)+lifecycleNote(moves, ""))
			m.emit(Event{Type: EventCheckInUpdated, Data: out})
			if pinChanged {
				m.emit(Event{Type: EventNetUpdated, Data: n})
			}
			m.commitMissionLifecycle(moves)
			return nil
		}
	}

	m.mu.Unlock()
	if !found {
		return fmt.Errorf("check-in %q not found", checkInID)
	}
	return nil
}

// CreateMission creates a new mission with no assignees.
func (m *Manager) CreateMission(mission store.NetMission) (*store.NetMission, error) {
	created, _, _, err := m.CreateMissionWithAssignees(mission, nil)
	return created, err
}

// CreateMissionWithAssignees creates a mission and assigns operators to it as
// one operation, so the mission_created event never precedes its assignments.
// assigneeIDs are check-in IDs (a callsign or tactical call also resolves).
// Tokens that do not match the roster are returned in skipped and DO NOT fail
// the create — an NCS under pressure must never lose a mission to a typo.
func (m *Manager) CreateMissionWithAssignees(
	mission store.NetMission, assigneeIDs []string,
) (created *store.NetMission, assigned []store.NetCheckIn, skipped []string, err error) {
	m.mu.RLock()
	_, ok := m.nets[mission.NetID]
	m.mu.RUnlock()
	if !ok {
		return nil, nil, nil, fmt.Errorf("net %q not found", mission.NetID)
	}

	if strings.TrimSpace(mission.Title) == "" {
		return nil, nil, nil, fmt.Errorf("mission title is required")
	}

	// Legacy single-callsign input channel.
	if len(assigneeIDs) == 0 && strings.TrimSpace(mission.AssignedTo) != "" {
		assigneeIDs = []string{strings.TrimSpace(mission.AssignedTo)}
	}
	mission.AssignedTo = "" // deprecated: never persisted

	if mission.Status == "" {
		mission.Status = MissionOpen
	}
	if !ValidMissionStatus(mission.Status) {
		return nil, nil, nil, fmt.Errorf("%w: %q", ErrInvalidMissionStatus, mission.Status)
	}
	if MissionClosed(mission.Status) {
		return nil, nil, nil, fmt.Errorf("%w: a new mission must be open or in progress, not %q",
			ErrInvalidMissionStatus, mission.Status)
	}
	mission.ID = uuid.New().String()
	mission.CompletedAt = nil
	mission.WorkedBy = []string{}
	if mission.Priority == "" {
		mission.Priority = TrafficRoutine
	}
	mission.CreatedAt = time.Now().UTC()
	// Nobody is on it yet: it has been waiting since it was made.
	since := mission.CreatedAt
	mission.UnassignedSince = &since

	if err := m.store.SaveNetMission(mission); err != nil {
		return nil, nil, nil, fmt.Errorf("persist mission: %w", err)
	}

	assigned = []store.NetCheckIn{}
	skipped = []string{}

	// pending assignments, kept with the token that produced them and the
	// status they had before, so a persist failure can be rolled back and
	// reported instead of being claimed as a success.
	type pendingAssign struct {
		token        string
		ci           store.NetCheckIn
		priorStatus  string
		priorMission []string
	}
	var pending []pendingAssign

	// One critical section: append the mission, then resolve and assign every
	// operator against it. All store writes / logEvent / emit happen AFTER the
	// unlock — assignOperatorLocked and resolveAssigneeLocked never re-lock.
	m.mu.Lock()
	m.missions[mission.NetID] = append(m.missions[mission.NetID], mission)
	seen := map[string]bool{}
	for _, token := range assigneeIDs {
		ciID, ok := m.resolveAssigneeLocked(mission.NetID, token)
		if !ok {
			skipped = append(skipped, strings.TrimSpace(token))
			continue
		}
		if seen[ciID] {
			continue
		}
		seen[ciID] = true
		prevStatus, prevMissions := m.checkInStateLocked(mission.NetID, ciID)
		updated, _, aerr := m.assignOperatorLocked(mission.NetID, ciID, mission.ID)
		if aerr != nil {
			skipped = append(skipped, strings.TrimSpace(token))
			continue
		}
		pending = append(pending, pendingAssign{
			token: strings.TrimSpace(token), ci: updated,
			priorStatus: prevStatus, priorMission: prevMissions,
		})
	}
	m.mu.Unlock()

	// Roster misses are everything skipped so far; persist failures are logged
	// separately below as they happen.
	for _, sk := range skipped {
		log.Printf("netcontrol: mission %q assignee %q not in roster for net %s — created unassigned",
			mission.Title, sk, mission.NetID)
	}

	callsigns := make([]string, 0, len(pending))
	for _, p := range pending {
		if err := m.store.SaveNetCheckIn(p.ci); err != nil {
			// The mission row is already committed, so this must not fail the
			// create — but the caller must not be told the operator is attached
			// when only RAM says so. Roll the in-memory append back and report
			// the token as skipped.
			log.Printf("netcontrol: persist assignment for %s: %v — reported as skipped", p.ci.Callsign, err)
			m.mu.Lock()
			m.restoreCheckInStateLocked(mission.NetID, p.ci.ID, p.priorStatus, p.priorMission)
			m.mu.Unlock()
			skipped = append(skipped, p.token)
			continue
		}
		assigned = append(assigned, p.ci)
		m.logEvent(mission.NetID, "assignment", p.ci.Callsign,
			fmt.Sprintf("%s assigned to mission %q", p.ci.Callsign, mission.Title))
		m.emit(Event{Type: EventCheckInUpdated, Data: p.ci})
		callsigns = append(callsigns, p.ci.Callsign)
	}
	// The first station on a mission starts it (owner decision Q1) and
	// ends its wait. Done before mission_created so the one event carries
	// the real status.
	if len(callsigns) > 0 {
		if mission.Status == MissionOpen {
			mission.Status = MissionActive
		}
		mission.UnassignedSince = nil
		m.mu.Lock()
		for i := range m.missions[mission.NetID] {
			if m.missions[mission.NetID][i].ID == mission.ID {
				m.missions[mission.NetID][i].Status = mission.Status
				m.missions[mission.NetID][i].UnassignedSince = nil
			}
		}
		m.mu.Unlock()
		if err := m.store.SaveNetMission(mission); err != nil {
			log.Printf("netcontrol: persist start of mission %q: %v", mission.Title, err)
		}
	}
	assignStr := ""
	if len(callsigns) > 0 {
		assignStr = fmt.Sprintf(" → %s", strings.Join(callsigns, ", "))
	}
	m.logEvent(mission.NetID, "mission_created", "",
		fmt.Sprintf("Mission: %s%s", mission.Title, assignStr))
	m.emit(Event{Type: EventMissionCreated, Data: mission})

	return &mission, assigned, skipped, nil
}

// MissionUpdate is the result of UpdateMissionWithResult: the mission as
// stored, and the stations its closing released (empty unless this update
// closed it).
type MissionUpdate struct {
	Mission  store.NetMission
	Released []ReleasedStation
}

// UpdateMission updates an existing mission. See UpdateMissionWithResult.
func (m *Manager) UpdateMission(mission store.NetMission) (*store.NetMission, error) {
	res, err := m.UpdateMissionWithResult(mission)
	if err != nil {
		return nil, err
	}
	return &res.Mission, nil
}

// UpdateMissionWithResult updates an existing mission and moves it through
// its lifecycle:
//
//   - the status must be one of the four stored values (ErrInvalidMissionStatus);
//   - closing (Done or Cancelled) stamps completedAt, records the callsigns on
//     it in workedBy, and releases every station on it: each one with no other
//     active mission returns to Available, except Standing by and Missing,
//     which keep their status;
//   - reopening clears completedAt and keeps workedBy;
//   - createdAt, completedAt and workedBy are the server's: a client's copy of
//     them is ignored;
//   - an edit keeps a title (ErrInvalidMission), and a priority it changes
//     must be one of the four mission priorities; a legacy priority word
//     already stored survives an edit that leaves it alone.
func (m *Manager) UpdateMissionWithResult(mission store.NetMission) (*MissionUpdate, error) {
	if !ValidMissionStatus(mission.Status) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidMissionStatus, mission.Status)
	}
	mission.Title = strings.TrimSpace(mission.Title)
	if mission.Title == "" {
		return nil, fmt.Errorf("%w: a mission needs a title", ErrInvalidMission)
	}

	m.mu.Lock()
	missions, ok := m.missions[mission.NetID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: net %q not found", ErrMissionNotFound, mission.NetID)
	}
	idx := -1
	for i := range missions {
		if missions[i].ID == mission.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: %q", ErrMissionNotFound, mission.ID)
	}

	existing := missions[idx]
	from := existing.Status
	if mission.Priority == "" {
		mission.Priority = existing.Priority
	}
	if mission.Priority != existing.Priority && !ValidMissionPriority(mission.Priority) {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: unknown priority %q", ErrInvalidMission, mission.Priority)
	}
	mission.CreatedAt = existing.CreatedAt
	mission.WorkedBy = append([]string{}, existing.WorkedBy...)
	mission.UnassignedSince = existing.UnassignedSince
	closing := MissionClosed(mission.Status) && !MissionClosed(from)
	switch {
	case closing:
		now := time.Now().UTC()
		mission.CompletedAt = &now
	case MissionClosed(mission.Status):
		// Done ↔ Cancelled: still closed since the same moment.
		mission.CompletedAt = existing.CompletedAt
		if mission.CompletedAt == nil {
			now := time.Now().UTC()
			mission.CompletedAt = &now
		}
	default:
		mission.CompletedAt = nil
	}

	// Reopening sets the status from the crew, not the request: close
	// released everyone, so a reopen asked as "in progress" with nobody on
	// it comes back Open, as the last station off would have left it.
	// Its wait starts again now, not from creation.
	if MissionClosed(from) && !MissionClosed(mission.Status) {
		if m.missionCrewLocked(mission.NetID, mission.ID) > 0 {
			mission.Status = MissionActive
			mission.UnassignedSince = nil
		} else {
			mission.Status = MissionOpen
			now := time.Now().UTC()
			mission.UnassignedSince = &now
		}
	}
	if MissionClosed(mission.Status) {
		mission.UnassignedSince = nil // a closed mission is not waiting
	}

	var released []ReleasedStation
	var releasedCIs []store.NetCheckIn
	var priorCIs []store.NetCheckIn
	if closing {
		mission.WorkedBy = mergeCallsigns(mission.WorkedBy, m.missionCallsignsLocked(mission.NetID, mission.ID))
		for _, ci := range m.checkIns[mission.NetID] {
			for _, mid := range ci.MissionIDs {
				if mid == mission.ID {
					ci.MissionIDs = append([]string{}, ci.MissionIDs...)
					priorCIs = append(priorCIs, ci)
					break
				}
			}
		}
		released, releasedCIs = m.releaseMissionLocked(mission.NetID, mission.ID)
	}
	missions[idx] = mission
	m.missions[mission.NetID] = missions
	m.mu.Unlock()

	if err := m.store.SaveNetMission(mission); err != nil {
		// Nothing was saved or sent: put the mission and its stations back
		// so memory matches the store and the clients.
		m.mu.Lock()
		for i := range m.missions[mission.NetID] {
			if m.missions[mission.NetID][i].ID == mission.ID {
				m.missions[mission.NetID][i] = existing
				break
			}
		}
		for _, ci := range priorCIs {
			m.restoreCheckInStateLocked(mission.NetID, ci.ID, ci.Status, ci.MissionIDs)
		}
		m.mu.Unlock()
		return nil, fmt.Errorf("persist mission: %w", err)
	}

	summary := missionStatusSummary(mission.Title, from, mission.Status, len(released))
	if from == mission.Status {
		summary = missionEditSummary(existing, mission)
	}
	m.logEvent(mission.NetID, "mission_updated", "", summary)
	m.emit(Event{Type: EventMissionUpdated, Data: mission})

	verb := "completed"
	if mission.Status == MissionCancelled {
		verb = "cancelled"
	}
	for _, ci := range releasedCIs {
		if err := m.store.SaveNetCheckIn(ci); err != nil {
			log.Printf("netcontrol: persist release of %s from mission %q: %v", ci.Callsign, mission.Title, err)
		}
		m.logEvent(mission.NetID, "assignment", ci.Callsign,
			fmt.Sprintf("%s auto-unassigned from %s mission %q", ci.Callsign, verb, mission.Title))
		m.emit(Event{Type: EventCheckInUpdated, Data: ci})
	}

	if released == nil {
		released = []ReleasedStation{}
	}
	return &MissionUpdate{Mission: mission, Released: released}, nil
}

// missionStatusSummary is the timeline line for a mission update: the move
// in words, "cancelled" never written as done.
func missionStatusSummary(title, from, to string, released int) string {
	head := fmt.Sprintf("Mission %q", title)
	tail := ""
	if released > 0 {
		noun := "stations"
		if released == 1 {
			noun = "station"
		}
		tail = fmt.Sprintf(" — %d %s released", released, noun)
	}
	switch {
	case from == to:
		return head + " updated"
	case to == MissionComplete:
		return head + " done" + tail
	case to == MissionCancelled:
		return head + " cancelled" + tail
	case MissionClosed(from) && to == MissionActive:
		return head + " reopened, in progress"
	case MissionClosed(from):
		return head + " reopened"
	case to == MissionActive:
		return head + " in progress"
	default:
		return head + " back to open"
	}
}

// missionEditSummary is the timeline line for an edit that leaves the status
// alone: what changed, in the order NCS reads a row (title, priority,
// location, the rest), named by the title it had.
func missionEditSummary(from, to store.NetMission) string {
	var parts []string
	if to.Title != from.Title {
		parts = append(parts, fmt.Sprintf("renamed %q", to.Title))
	}
	if to.Priority != from.Priority {
		parts = append(parts, fmt.Sprintf("priority %s → %s", priorityWord(from.Priority), priorityWord(to.Priority)))
	}
	if to.Location != from.Location {
		if strings.TrimSpace(to.Location) == "" {
			parts = append(parts, "location cleared")
		} else {
			parts = append(parts, "location "+to.Location)
		}
	}
	if to.Description != from.Description {
		parts = append(parts, "details edited")
	}
	head := fmt.Sprintf("Mission %q", from.Title)
	if len(parts) == 0 {
		return head + " updated"
	}
	return head + " " + strings.Join(parts, "; ")
}

// priorityWord is a mission priority as the UI says it ("Emergency").
func priorityWord(p string) string {
	if p == "" {
		return "Routine"
	}
	return strings.ToUpper(p[:1]) + p[1:]
}

// mergeCallsigns appends the callsigns in add that are not already in base
// (case-insensitively), keeping base's order. Never returns nil.
func mergeCallsigns(base, add []string) []string {
	out := append([]string{}, base...)
	seen := make(map[string]bool, len(out)+len(add))
	for _, c := range out {
		seen[strings.ToUpper(c)] = true
	}
	for _, c := range add {
		if c == "" || seen[strings.ToUpper(c)] {
			continue
		}
		seen[strings.ToUpper(c)] = true
		out = append(out, c)
	}
	return out
}

// missionCallsignsLocked lists, in roster order, the callsigns of every
// check-in carrying missionID — a checked-out station that worked it
// included. Caller MUST hold m.mu.
func (m *Manager) missionCallsignsLocked(netID, missionID string) []string {
	var out []string
	for _, ci := range m.checkIns[netID] {
		for _, mid := range ci.MissionIDs {
			if mid == missionID {
				out = append(out, ci.Callsign)
				break
			}
		}
	}
	return out
}

// missionStatusLocked returns a mission's status ("" if unknown). Caller
// MUST hold m.mu.
func (m *Manager) missionStatusLocked(netID, missionID string) string {
	for _, ms := range m.missions[netID] {
		if ms.ID == missionID {
			return ms.Status
		}
	}
	return ""
}

// idleStatusLocked is the status a check-in should have after coming off a
// mission (by close or by unassign): a working status (assigned, en route,
// on scene) with no live mission left returns to Available; Standing by,
// Missing and every other status are left alone (owner decision Q4). Pass
// the check-in with the mission already removed. Caller MUST hold m.mu.
func (m *Manager) idleStatusLocked(netID string, ci store.NetCheckIn) string {
	switch ci.Status {
	case OpAssigned, OpEnRoute, OpOnScene:
	default:
		return ci.Status
	}
	for _, mid := range ci.MissionIDs {
		if st := m.missionStatusLocked(netID, mid); st != "" && !MissionClosed(st) {
			return ci.Status
		}
	}
	return OpAvailable
}

// releaseMissionLocked takes a closing mission off every checked-in station
// carrying it. A station left with no active mission and a working status
// (assigned, en route, on scene) returns to Available; Standing by and
// Missing keep theirs (owner decision Q4). Checked-out stations are left as
// they are. Caller MUST hold m.mu; the caller persists and emits.
func (m *Manager) releaseMissionLocked(netID, missionID string) ([]ReleasedStation, []store.NetCheckIn) {
	cis := m.checkIns[netID]
	var released []ReleasedStation
	var updated []store.NetCheckIn
	for i := range cis {
		if cis[i].Status == OpReleased {
			continue
		}
		found := false
		newIDs := make([]string, 0, len(cis[i].MissionIDs))
		for _, mid := range cis[i].MissionIDs {
			if mid == missionID {
				found = true
				continue
			}
			newIDs = append(newIDs, mid)
		}
		if !found {
			continue
		}
		prior := cis[i].Status
		cis[i].MissionIDs = newIDs
		cis[i].Status = m.idleStatusLocked(netID, cis[i])
		released = append(released, ReleasedStation{
			CheckInID: cis[i].ID, Callsign: cis[i].Callsign,
			PriorStatus: prior, Status: cis[i].Status,
		})
		updated = append(updated, cis[i])
	}
	m.checkIns[netID] = cis
	return released, updated
}

// lifecycleDir says which automatic move a change of crew may make. Adding
// a station only ever starts a mission; removing one only ever puts it back
// to Open, so a mission NCS set to Open by hand is not restarted by a
// station coming off it.
type lifecycleDir int

const (
	// lifecycleStart: a station was added — open → in progress.
	lifecycleStart lifecycleDir = iota
	// lifecycleSettle: a station was removed — in progress → open when the
	// last one is off.
	lifecycleSettle
)

// missionCrewLocked counts the checked-in stations carrying missionID.
// Caller MUST hold m.mu.
func (m *Manager) missionCrewLocked(netID, missionID string) int {
	n := 0
	for _, ci := range m.checkIns[netID] {
		if ci.Status == OpReleased {
			continue
		}
		for _, id := range ci.MissionIDs {
			if id == missionID {
				n++
				break
			}
		}
	}
	return n
}

// missionLifecycleLocked applies the automatic open ↔ in-progress move to
// each named mission after its stations changed, in the given direction: on
// lifecycleStart an open mission with a checked-in station on it starts; on
// lifecycleSettle an in-progress one with none goes back to open. Whatever
// the status, the wait clock follows the crew: the first station clears
// UnassignedSince and the last one off stamps it now. Closed missions never
// move. Returns the missions that changed, with the status each had. Caller
// MUST hold m.mu; commit with commitMissionLifecycle after unlocking.
func (m *Manager) missionLifecycleLocked(netID string, missionIDs []string, dir lifecycleDir) []missionMove {
	var moves []missionMove
	for _, mid := range missionIDs {
		n := m.missionCrewLocked(netID, mid)
		ms := m.missions[netID]
		for i := range ms {
			if ms[i].ID != mid {
				continue
			}
			from := ms[i].Status
			if MissionClosed(from) {
				continue
			}
			changed := false
			switch {
			case dir == lifecycleStart && from == MissionOpen && n > 0:
				ms[i].Status = MissionActive
				changed = true
			case dir == lifecycleSettle && from == MissionActive && n == 0:
				ms[i].Status = MissionOpen
				changed = true
			}
			switch {
			case n > 0 && ms[i].UnassignedSince != nil:
				ms[i].UnassignedSince = nil
				changed = true
			case n == 0 && ms[i].UnassignedSince == nil:
				now := time.Now().UTC()
				ms[i].UnassignedSince = &now
				changed = true
			}
			if !changed {
				continue
			}
			moves = append(moves, missionMove{mission: ms[i], from: from})
		}
	}
	return moves
}

// lifecycleNote is the tail added to the timeline line that caused the
// automatic moves, so a start or reopen is not a second line for NCS to
// scan: " — now in progress" / " — back to open" when the line already names
// the one mission (named), otherwise ` — "X" back to open, "Y" …`.
func lifecycleNote(all []missionMove, named string) string {
	// Only status moves are worth a word; a wait-clock change alone is not.
	moves := make([]missionMove, 0, len(all))
	for _, mv := range all {
		if mv.mission.Status != mv.from {
			moves = append(moves, mv)
		}
	}
	if len(moves) == 0 {
		return ""
	}
	word := func(mv missionMove) string {
		if mv.mission.Status == MissionActive {
			return "now in progress"
		}
		return "back to open"
	}
	if len(moves) == 1 && named != "" && moves[0].mission.ID == named {
		return " — " + word(moves[0])
	}
	parts := make([]string, 0, len(moves))
	for _, mv := range moves {
		w := word(mv)
		if w == "now in progress" {
			w = "in progress"
		}
		parts = append(parts, fmt.Sprintf("%q %s", mv.mission.Title, w))
	}
	return " — " + strings.Join(parts, ", ")
}

type missionMove struct {
	mission store.NetMission
	from    string
}

// commitMissionLifecycle persists and broadcasts the moves made by
// missionLifecycleLocked. The timeline gets them through lifecycleNote on
// the line that caused them. Caller MUST NOT hold m.mu.
func (m *Manager) commitMissionLifecycle(moves []missionMove) {
	for _, mv := range moves {
		if err := m.store.SaveNetMission(mv.mission); err != nil {
			log.Printf("netcontrol: persist mission %q status: %v", mv.mission.Title, err)
		}
		m.emit(Event{Type: EventMissionUpdated, Data: mv.mission})
	}
}

// Allowed note categories.
var noteCategories = map[string]bool{
	"general": true, "medical": true, "logistical": true, "tactical": true,
	"weather": true, "resource": true, "hazard": true, "comms": true,
}

// AddNote adds a note to a net.
func (m *Manager) AddNote(note store.NetNote) (*store.NetNote, error) {
	m.mu.RLock()
	_, ok := m.nets[note.NetID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("net %q not found", note.NetID)
	}

	if strings.TrimSpace(note.Content) == "" {
		return nil, fmt.Errorf("note content is required")
	}

	// Default category.
	if note.Category == "" {
		note.Category = "general"
	}
	if !noteCategories[note.Category] {
		return nil, fmt.Errorf("invalid note category %q", note.Category)
	}

	// Default severity.
	if note.Severity == "" {
		note.Severity = "info"
	}

	// Auto-pin urgent notes.
	if note.Severity == "urgent" {
		note.Pinned = true
	}

	note.ID = uuid.New().String()
	note.CreatedAt = time.Now().UTC()

	if err := m.store.SaveNetNote(note); err != nil {
		return nil, fmt.Errorf("persist note: %w", err)
	}

	// Refresh LastHeard for voice operators when a note targets them.
	if note.CheckInID != "" {
		m.mu.Lock()
		cis := m.checkIns[note.NetID]
		for i, ci := range cis {
			if ci.ID == note.CheckInID && ci.Source == "voice" {
				cis[i].LastHeard = time.Now().UTC()
				m.store.SaveNetCheckIn(cis[i])
				m.checkIns[note.NetID] = cis
				// Emit after releasing lock.
				m.mu.Unlock()
				m.emit(Event{Type: EventCheckInUpdated, Data: cis[i]})
				goto noteEmit
			}
		}
		m.mu.Unlock()
	}
noteEmit:
	categoryTag := strings.ToUpper(note.Category)
	m.logEvent(note.NetID, "note", "", fmt.Sprintf("[%s] Note by %s: %s", categoryTag, note.AuthorName, truncate(note.Content, 80)))
	m.emit(Event{Type: EventTimelineEntry, Data: note})

	return &note, nil
}

// StartRollCall opens a roll call: every station on the roster is awaited
// (RollCallPending) until it answers. Starting one never counts a miss and
// never marks anyone Missing; misses are counted only when a roll call is
// closed (CloseRollCall), or when the next one is started over it. While
// one is open, a start is refused with ErrRollCallOpen unless force is set,
// in which case the open one is closed first (its misses counted).
func (m *Manager) StartRollCall(netID string, force bool) (*store.Net, error) {
	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}
	if n.Status != StatusOpen {
		m.mu.Unlock()
		return nil, ErrNetClosed
	}
	if n.RollCallOpen() && !force {
		m.mu.Unlock()
		return nil, ErrRollCallOpen
	}

	var res rollCallResult
	if n.RollCallOpen() {
		var err error
		if n, res, err = m.closeRollCallLocked(netID, true); err != nil {
			m.mu.Unlock()
			return nil, err
		}
	}

	now := time.Now().UTC()
	n.RollCallStartedAt = &now
	n.RollCallClosedAt = nil
	if err := m.store.SaveNet(n); err != nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("persist net: %w", err)
	}
	m.nets[netID] = n

	cis := m.checkIns[netID]
	awaited := 0
	for i := range cis {
		if cis[i].Status == OpReleased {
			continue
		}
		awaited++
		if cis[i].RollCallPending {
			continue
		}
		cis[i].RollCallPending = true
		if err := m.store.SaveNetCheckIn(cis[i]); err != nil {
			log.Printf("netcontrol: persist roll call wait for %s: %v", cis[i].Callsign, err)
		}
		res.updated = upsertCheckIn(res.updated, cis[i])
	}
	m.checkIns[netID] = cis
	m.mu.Unlock()

	m.emitRollCall(netID, n, res)
	m.emit(Event{Type: EventNetUpdated, Data: n})
	m.logEvent(netID, "rollcall", n.NCSCallsign, fmt.Sprintf("Roll call started: %d station%s", awaited, plural(awaited)))
	return &n, nil
}

// CloseRollCall ends the open roll call: each station still awaited counts
// one missed roll call, and a station reaching MissedRollCallThreshold
// consecutive misses is marked Missing. ErrNoRollCall when none is open.
func (m *Manager) CloseRollCall(netID string) (*store.Net, error) {
	m.mu.Lock()
	if _, ok := m.nets[netID]; !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}
	n, res, err := m.closeRollCallLocked(netID, true)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	m.emitRollCall(netID, n, res)
	m.emit(Event{Type: EventNetUpdated, Data: n})
	return &n, nil
}

// rollCallResult is what closing a roll call changed, for events and the log
// once the lock is released.
type rollCallResult struct {
	closed   bool
	answered int
	total    int
	missed   []string // callsigns
	missing  []string // callsigns newly marked Missing
	updated  []store.NetCheckIn
}

// closeRollCallLocked stamps the net's open roll call closed and, when
// countMisses, turns every remaining wait into a miss. Without countMisses
// (the net is closing) the waits are just dropped. Caller holds m.mu.
func (m *Manager) closeRollCallLocked(netID string, countMisses bool) (store.Net, rollCallResult, error) {
	n := m.nets[netID]
	var res rollCallResult
	if !n.RollCallOpen() {
		return n, res, ErrNoRollCall
	}
	started := *n.RollCallStartedAt
	now := time.Now().UTC()
	n.RollCallClosedAt = &now
	if err := m.store.SaveNet(n); err != nil {
		return n, res, fmt.Errorf("persist net: %w", err)
	}
	m.nets[netID] = n
	res.closed = true

	cis := m.checkIns[netID]
	for i := range cis {
		ci := &cis[i]
		if ci.Status != OpReleased && ci.RollCallAnsweredAt != nil && !ci.RollCallAnsweredAt.Before(started) {
			res.total++
			res.answered++
		}
		if !ci.RollCallPending {
			continue
		}
		ci.RollCallPending = false
		if countMisses && ci.Status != OpReleased {
			res.total++
			ci.MissedRollCalls++
			res.missed = append(res.missed, ci.Callsign)
			if ci.MissedRollCalls >= MissedRollCallThreshold && ci.Status != OpMissing {
				ci.Status = OpMissing
				res.missing = append(res.missing, ci.Callsign)
			}
		}
		if err := m.store.SaveNetCheckIn(*ci); err != nil {
			log.Printf("netcontrol: persist roll call close for %s: %v", ci.Callsign, err)
		}
		res.updated = append(res.updated, *ci)
	}
	m.checkIns[netID] = cis
	if !countMisses {
		res.missed, res.missing = nil, nil
	}
	return n, res, nil
}

// emitRollCall broadcasts the check-ins a roll call changed and logs how a
// closed one ended. Called without the lock.
func (m *Manager) emitRollCall(netID string, n store.Net, res rollCallResult) {
	for _, ci := range res.updated {
		m.emit(Event{Type: EventCheckInUpdated, Data: ci})
	}
	if !res.closed {
		return
	}
	summary := fmt.Sprintf("Roll call closed: %d of %d answered", res.answered, res.total)
	if len(res.missed) > 0 {
		summary += "; missed: " + strings.Join(res.missed, ", ")
	}
	m.logEvent(netID, "rollcall", n.NCSCallsign, summary)
	for _, cs := range res.missing {
		m.logEvent(netID, "status_change", cs,
			fmt.Sprintf("%s marked missing after %d missed roll calls", cs, MissedRollCallThreshold))
	}
}

// upsertCheckIn replaces the entry with ci's ID, or appends it.
func upsertCheckIn(list []store.NetCheckIn, ci store.NetCheckIn) []store.NetCheckIn {
	for i := range list {
		if list[i].ID == ci.ID {
			list[i] = ci
			return list
		}
	}
	return append(list, ci)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// RecordRollCallResponse records that a station answered: it is no longer
// awaited, its consecutive-miss count resets, and it counts as heard. It
// works with no roll call open too, to clear misses carried over from
// earlier ones.
func (m *Manager) RecordRollCallResponse(netID, checkInID string) error {
	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("net %q not found", netID)
	}

	for i, ci := range cis {
		if ci.ID == checkInID {
			now := time.Now().UTC()
			cis[i].MissedRollCalls = 0
			cis[i].RollCallPending = false
			cis[i].RollCallAnsweredAt = &now
			cis[i].LastHeard = now

			if err := m.store.SaveNetCheckIn(cis[i]); err != nil {
				m.mu.Unlock()
				return fmt.Errorf("persist check-in: %w", err)
			}

			m.checkIns[netID] = cis
			m.mu.Unlock()

			m.emit(Event{Type: EventCheckInUpdated, Data: cis[i]})
			return nil
		}
	}

	m.mu.Unlock()
	return fmt.Errorf("check-in %q: %w", checkInID, ErrCheckInNotFound)
}

// SearchOperators performs a fuzzy substring match on tracked stations.
func (m *Manager) SearchOperators(query string) []station.Station {
	if m.tracker == nil || query == "" {
		return nil
	}

	upper := strings.ToUpper(query)
	all := m.tracker.All()
	var results []station.Station
	for _, s := range all {
		key := s.Callsign
		if s.SSID > 0 {
			key = fmt.Sprintf("%s-%d", s.Callsign, s.SSID)
		}
		if strings.Contains(strings.ToUpper(key), upper) ||
			strings.Contains(strings.ToUpper(RootCallsign(key)), upper) {
			results = append(results, s)
		}
	}
	return results
}

// ActiveNet returns the currently open net, if any.
func (m *Manager) ActiveNet() *store.Net {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, n := range m.nets {
		if n.Status == StatusOpen {
			return &n
		}
	}
	return nil
}

// GetNet returns a net by ID.
func (m *Manager) GetNet(id string) (*store.Net, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	n, ok := m.nets[id]
	if !ok {
		return nil, false
	}
	return &n, true
}

// GetNets returns all cached nets.
func (m *Manager) GetNets() []store.Net {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]store.Net, 0, len(m.nets))
	for _, n := range m.nets {
		result = append(result, n)
	}
	return result
}

// GetCheckIns returns check-ins for a net.
func (m *Manager) GetCheckIns(netID string) []store.NetCheckIn {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cis := m.checkIns[netID]
	result := make([]store.NetCheckIn, len(cis))
	copy(result, cis)
	return result
}

// GetMissions returns missions for a net.
func (m *Manager) GetMissions(netID string) []store.NetMission {
	m.mu.RLock()
	defer m.mu.RUnlock()
	missions := m.missions[netID]
	result := make([]store.NetMission, len(missions))
	copy(result, missions)
	return result
}

// GetNotes returns notes for a net from the store.
func (m *Manager) GetNotes(netID string) ([]store.NetNote, error) {
	return m.store.LoadNetNotes(netID)
}

// ToggleNotePin toggles the pinned state of a note.
func (m *Manager) ToggleNotePin(netID, noteID string) (*store.NetNote, error) {
	notes, err := m.store.LoadNetNotes(netID)
	if err != nil {
		return nil, fmt.Errorf("load notes: %w", err)
	}

	var target *store.NetNote
	for i := range notes {
		if notes[i].ID == noteID {
			target = &notes[i]
			break
		}
	}
	if target == nil {
		return nil, fmt.Errorf("note %q not found", noteID)
	}

	target.Pinned = !target.Pinned
	if err := m.store.UpdateNotePinned(noteID, target.Pinned); err != nil {
		return nil, fmt.Errorf("update pin: %w", err)
	}

	action := "pinned"
	if !target.Pinned {
		action = "unpinned"
	}
	m.logEvent(netID, "note_pin", "", fmt.Sprintf("Note %s by %s: %s", action, target.AuthorName, truncate(target.Content, 60)))
	m.emit(Event{Type: EventTimelineEntry, Data: *target})

	return target, nil
}

// GetEvents returns timeline events for a net from the store.
func (m *Manager) GetEvents(netID string) ([]store.NetEvent, error) {
	return m.store.LoadNetEvents(netID)
}

// assignOperatorLocked appends missionID to the named check-in's MissionIDs.
// Caller MUST hold m.mu for writing; sync.RWMutex is not reentrant, so this
// never takes the lock itself. Returns the updated copy and the mission title.
func (m *Manager) assignOperatorLocked(netID, checkInID, missionID string) (store.NetCheckIn, string, error) {
	cis, ok := m.checkIns[netID]
	if !ok {
		return store.NetCheckIn{}, "", fmt.Errorf("net %q not found", netID)
	}

	var title string
	found := false
	for i := range m.missions[netID] {
		if m.missions[netID][i].ID == missionID {
			title = m.missions[netID][i].Title
			if MissionClosed(m.missions[netID][i].Status) {
				return store.NetCheckIn{}, title, fmt.Errorf("%w: %q", ErrMissionClosed, title)
			}
			found = true
			break
		}
	}
	if !found {
		return store.NetCheckIn{}, "", fmt.Errorf("mission %q not found", missionID)
	}

	for i := range cis {
		if cis[i].ID != checkInID {
			continue
		}
		for _, mid := range cis[i].MissionIDs {
			if mid == missionID {
				return store.NetCheckIn{}, title, fmt.Errorf("operator already assigned to mission %q", missionID)
			}
		}
		cis[i].MissionIDs = append(cis[i].MissionIDs, missionID)
		if cis[i].Status == OpAvailable {
			cis[i].Status = OpAssigned
		}
		m.checkIns[netID] = cis
		return cis[i], title, nil
	}

	return store.NetCheckIn{}, title, fmt.Errorf("check-in %q not found", checkInID)
}

// checkInStateLocked snapshots the assignment-relevant state of a check-in so
// a failed persist can be undone. Caller MUST hold m.mu.
func (m *Manager) checkInStateLocked(netID, checkInID string) (status string, missionIDs []string) {
	for _, ci := range m.checkIns[netID] {
		if ci.ID == checkInID {
			return ci.Status, append([]string{}, ci.MissionIDs...)
		}
	}
	return "", nil
}

// restoreCheckInStateLocked puts a check-in back to a snapshot taken by
// checkInStateLocked. Caller MUST hold m.mu.
func (m *Manager) restoreCheckInStateLocked(netID, checkInID, status string, missionIDs []string) {
	cis := m.checkIns[netID]
	for i := range cis {
		if cis[i].ID != checkInID {
			continue
		}
		if missionIDs == nil {
			missionIDs = []string{}
		}
		cis[i].MissionIDs = missionIDs
		cis[i].Status = status
		m.checkIns[netID] = cis
		return
	}
}

// resolveAssigneeLocked maps an assignee token to a check-in ID. The token is
// a check-in ID, or (for legacy/palette callers) a callsign or tactical call.
// Caller MUST hold m.mu.
func (m *Manager) resolveAssigneeLocked(netID, token string) (string, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}
	cis := m.checkIns[netID]
	for i := range cis {
		if cis[i].ID == token {
			return cis[i].ID, true
		}
	}
	for i := range cis {
		if cis[i].Status == OpReleased {
			continue
		}
		if strings.EqualFold(cis[i].Callsign, token) || strings.EqualFold(cis[i].TacticalCall, token) {
			return cis[i].ID, true
		}
	}
	return "", false
}

// AssignMission assigns a mission to an operator (appends to MissionIDs).
func (m *Manager) AssignMission(netID, checkInID, missionID string) (*store.NetCheckIn, error) {
	m.mu.Lock()
	prevStatus, prevMissions := m.checkInStateLocked(netID, checkInID)
	updated, title, err := m.assignOperatorLocked(netID, checkInID, missionID)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		m.mu.Lock()
		m.restoreCheckInStateLocked(netID, checkInID, prevStatus, prevMissions)
		m.mu.Unlock()
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.mu.Lock()
	moves := m.missionLifecycleLocked(netID, []string{missionID}, lifecycleStart)
	m.mu.Unlock()

	m.logEvent(netID, "assignment", updated.Callsign,
		fmt.Sprintf("%s assigned to mission %q", updated.Callsign, title)+lifecycleNote(moves, missionID))
	m.emit(Event{Type: EventCheckInUpdated, Data: updated})
	m.commitMissionLifecycle(moves)

	return &updated, nil
}

// UnassignMission removes a specific mission assignment from an operator.
func (m *Manager) UnassignMission(netID, checkInID, missionID string) (*store.NetCheckIn, error) {
	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	found := false
	var updated store.NetCheckIn
	for i, ci := range cis {
		if ci.ID == checkInID {
			// Remove specific mission from the list.
			newIDs := make([]string, 0, len(cis[i].MissionIDs))
			removed := false
			for _, mid := range cis[i].MissionIDs {
				if mid == missionID {
					removed = true
				} else {
					newIDs = append(newIDs, mid)
				}
			}
			if !removed {
				m.mu.Unlock()
				return nil, fmt.Errorf("operator not assigned to mission %q", missionID)
			}
			cis[i].MissionIDs = newIDs
			cis[i].Status = m.idleStatusLocked(netID, cis[i])
			updated = cis[i]
			found = true
			break
		}
	}

	if !found {
		m.mu.Unlock()
		return nil, fmt.Errorf("check-in %q not found", checkInID)
	}

	m.checkIns[netID] = cis
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.mu.Lock()
	moves := m.missionLifecycleLocked(netID, []string{missionID}, lifecycleSettle)
	title := ""
	for _, ms := range m.missions[netID] {
		if ms.ID == missionID {
			title = ms.Title
			break
		}
	}
	m.mu.Unlock()

	summary := fmt.Sprintf("%s unassigned from mission", updated.Callsign)
	if title != "" {
		summary += fmt.Sprintf(" %q", title)
	}
	m.logEvent(netID, "assignment", updated.Callsign, summary+lifecycleNote(moves, missionID))
	m.emit(Event{Type: EventCheckInUpdated, Data: updated})
	m.commitMissionLifecycle(moves)

	return &updated, nil
}

// UnassignAllMissions removes all mission assignments from an operator.
func (m *Manager) UnassignAllMissions(netID, checkInID string) (*store.NetCheckIn, error) {
	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	found := false
	var updated store.NetCheckIn
	var dropped []string
	for i, ci := range cis {
		if ci.ID == checkInID {
			dropped = append(dropped, ci.MissionIDs...)
			cis[i].MissionIDs = nil
			cis[i].Status = m.idleStatusLocked(netID, cis[i])
			updated = cis[i]
			found = true
			break
		}
	}

	if !found {
		m.mu.Unlock()
		return nil, fmt.Errorf("check-in %q not found", checkInID)
	}

	m.checkIns[netID] = cis
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.mu.Lock()
	moves := m.missionLifecycleLocked(netID, dropped, lifecycleSettle)
	m.mu.Unlock()

	m.logEvent(netID, "assignment", updated.Callsign,
		fmt.Sprintf("%s unassigned from all missions", updated.Callsign)+lifecycleNote(moves, ""))
	m.emit(Event{Type: EventCheckInUpdated, Data: updated})
	m.commitMissionLifecycle(moves)

	return &updated, nil
}

// ExportRosterCSV writes the roster as CSV.
func ExportRosterCSV(w io.Writer, checkIns []store.NetCheckIn, missions []store.NetMission) error {
	cw := csv.NewWriter(w)
	defer cw.Flush()

	titles := make(map[string]string, len(missions))
	for _, ms := range missions {
		titles[ms.ID] = ms.Title
	}

	header := []string{
		"callsign", "tacticalCall", "operatorName", "status", "traffic",
		"category", "source", "location", "missions", "trackedDevices", "checkedInAt", "checkedOutAt",
		"lastHeard", "missedRollCalls",
	}
	if err := cw.Write(header); err != nil {
		return err
	}

	for _, ci := range checkIns {
		checkedOut := ""
		if ci.CheckedOutAt != nil {
			checkedOut = ci.CheckedOutAt.Format(time.RFC3339)
		}
		var deviceNames []string
		for _, ts := range ci.TrackedStations {
			deviceNames = append(deviceNames, ts.Callsign)
		}
		category := ci.Category
		if category == "" {
			category = CatGeneral
		}
		var missionTitles []string
		for _, mid := range ci.MissionIDs {
			if t, ok := titles[mid]; ok {
				missionTitles = append(missionTitles, t)
			}
		}
		row := []string{
			ci.Callsign,
			ci.TacticalCall,
			ci.OperatorName,
			ci.Status,
			ci.Traffic,
			category,
			ci.Source,
			ci.Location,
			strings.Join(missionTitles, ";"),
			strings.Join(deviceNames, ","),
			ci.CheckedInAt.Format(time.RFC3339),
			checkedOut,
			ci.LastHeard.Format(time.RFC3339),
			fmt.Sprintf("%d", ci.MissedRollCalls),
		}
		if err := cw.Write(row); err != nil {
			return err
		}
	}

	return nil
}

// RootCallsign strips the "-N" SSID suffix from a callsign.
func RootCallsign(callsign string) string {
	if idx := strings.LastIndex(callsign, "-"); idx > 0 {
		return callsign[:idx]
	}
	return callsign
}

// autoPopulate fills in check-in fields from the tracker.
func (m *Manager) autoPopulate(ci *store.NetCheckIn) {
	// Try exact match first.
	st, ok := m.tracker.Get(ci.Callsign)
	if !ok {
		// Try root callsign.
		root := RootCallsign(ci.Callsign)
		if root != ci.Callsign {
			st, ok = m.tracker.Get(root)
		}
	}
	if !ok {
		// Search all stations for substring match.
		results := m.tracker.Search(RootCallsign(ci.Callsign))
		if len(results) > 0 {
			st = results[0]
			ok = true
		}
	}
	if ok && st.Position != nil {
		ci.Lat = &st.Position.Lat
		ci.Lon = &st.Position.Lon
		ci.LastHeard = st.LastHeard
		if ci.OperatorName == "" && st.Comment != "" {
			ci.OperatorName = st.Comment
		}
	}
}

// PinStation adds a callsign to the net's pinned stations strip.
func (m *Manager) PinStation(netID, callsign string) (*store.Net, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	// Validate callsign is checked in and active.
	cis := m.checkIns[netID]
	found := false
	for _, ci := range cis {
		if ci.Callsign == callsign && ci.Status != OpReleased {
			found = true
			break
		}
	}
	if !found {
		m.mu.Unlock()
		return nil, fmt.Errorf("callsign %q is not checked in", callsign)
	}

	// Reject duplicates.
	for _, p := range n.PinnedStations {
		if p == callsign {
			m.mu.Unlock()
			return nil, fmt.Errorf("callsign %q is already pinned", callsign)
		}
	}

	// Enforce max 8.
	if len(n.PinnedStations) >= 8 {
		m.mu.Unlock()
		return nil, fmt.Errorf("maximum 8 pinned stations reached")
	}

	n.PinnedStations = append(n.PinnedStations, callsign)
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	m.logEvent(netID, "pin_station", callsign, fmt.Sprintf("Pinned %s to strip", callsign))
	m.emit(Event{Type: EventNetUpdated, Data: n})

	return &n, nil
}

// UnpinStation removes a callsign from the net's pinned stations strip.
func (m *Manager) UnpinStation(netID, callsign string) (*store.Net, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	newPinned := make([]string, 0, len(n.PinnedStations))
	removed := false
	for _, p := range n.PinnedStations {
		if p == callsign {
			removed = true
		} else {
			newPinned = append(newPinned, p)
		}
	}
	if !removed {
		m.mu.Unlock()
		return nil, fmt.Errorf("callsign %q is not pinned", callsign)
	}

	n.PinnedStations = newPinned
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	m.logEvent(netID, "unpin_station", callsign, fmt.Sprintf("Unpinned %s from strip", callsign))
	m.emit(Event{Type: EventNetUpdated, Data: n})

	return &n, nil
}

// ReorderPins replaces the pinned stations order with the given callsigns.
// The new list must contain exactly the same callsigns as the current list.
func (m *Manager) ReorderPins(netID string, callsigns []string) (*store.Net, error) {
	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	// Validate same set.
	if len(callsigns) != len(n.PinnedStations) {
		m.mu.Unlock()
		return nil, fmt.Errorf("callsign count mismatch: got %d, expected %d", len(callsigns), len(n.PinnedStations))
	}

	existing := make(map[string]bool, len(n.PinnedStations))
	for _, p := range n.PinnedStations {
		existing[p] = true
	}
	for _, cs := range callsigns {
		cs = strings.ToUpper(strings.TrimSpace(cs))
		if !existing[cs] {
			m.mu.Unlock()
			return nil, fmt.Errorf("callsign %q is not in current pinned set", cs)
		}
	}

	// Normalize.
	normalized := make([]string, len(callsigns))
	for i, cs := range callsigns {
		normalized[i] = strings.ToUpper(strings.TrimSpace(cs))
	}

	n.PinnedStations = normalized
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	m.emit(Event{Type: EventNetUpdated, Data: n})

	return &n, nil
}

// AddTimelineEvent is the exported form of logEvent for other packages
// (internal/server's wx alert handlers and manager bridge) that need to add
// a net timeline entry without owning the rest of net control. Unlike the
// internal logEvent call sites, which always run right after confirming the
// net exists as part of some other mutation, this validates netID itself.
func (m *Manager) AddTimelineEvent(netID, eventType, callsign, summary string) error {
	m.mu.RLock()
	_, ok := m.nets[netID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("net %q not found", netID)
	}
	m.logEvent(netID, eventType, callsign, summary)
	return nil
}

// AddTimelineEventWithDetails is AddTimelineEvent plus a JSON Details
// string, for callers (internal/ride's TrafficManager, WP4) that need a
// privacy-scoped detail payload on the timeline row rather than the fixed
// "{}" logEvent always writes. An empty details defaults to "{}", same as
// logEvent.
func (m *Manager) AddTimelineEventWithDetails(netID, eventType, callsign, summary, details string) error {
	m.mu.RLock()
	_, ok := m.nets[netID]
	m.mu.RUnlock()
	if !ok {
		return fmt.Errorf("net %q not found", netID)
	}
	if details == "" {
		details = "{}"
	}
	evt := store.NetEvent{
		ID:        uuid.New().String(),
		NetID:     netID,
		Type:      eventType,
		Callsign:  callsign,
		Summary:   summary,
		Details:   details,
		CreatedAt: time.Now().UTC(),
	}
	if err := m.store.SaveNetEvent(evt); err != nil {
		return fmt.Errorf("save timeline event: %w", err)
	}
	m.emit(Event{Type: EventTimelineEntry, Data: evt})
	return nil
}

// SetWxWatch persists a net's NWS weather-watch settings (buffer, extra
// zones, mute-advisories, and the custom interrupt allowlist) — see
// store.Net's five Wx* fields and internal/wxalert. Mirrors SetOpsView:
// mutate the cached copy under lock, persist, then emit for the WS bridge.
func (m *Manager) SetWxWatch(netID string, bufferMiles float64, extraZones []string, muteAdvisories, interruptCustom bool, interruptEvents []string) (*store.Net, error) {
	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	n.WxBufferMiles = bufferMiles
	n.WxExtraZones = append([]string{}, extraZones...)
	n.WxMuteAdvisories = muteAdvisories
	n.WxInterruptCustom = interruptCustom
	n.WxInterruptEvents = append([]string{}, interruptEvents...)
	m.nets[netID] = n
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	m.emit(Event{Type: EventNetUpdated, Data: n})

	return &n, nil
}

// SetProfile changes a net's vocabulary profile (internal/netprofile).
// Restricted to draft nets: WP2+ records reference tier/route ids that only
// exist under one profile, so changing vocabulary mid-net would orphan them.
// Switching into a profile that HasRideConfig seeds a default ride config
// the first time only — flipping back and forth never deletes it, so a
// draft flip-flop cannot lose agency data already entered.
func (m *Manager) SetProfile(netID, profile string) (*store.Net, error) {
	normalized := netprofile.Normalize(profile)
	if !netprofile.Valid(normalized) {
		return nil, fmt.Errorf("%w %q", ErrInvalidProfile, normalized)
	}

	m.mu.Lock()
	n, ok := m.nets[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}
	if n.Status != StatusDraft {
		m.mu.Unlock()
		return nil, ErrNotDraft
	}
	n.Profile = normalized
	m.nets[netID] = n
	_, hasCfg := m.rideConfigs[netID]
	m.mu.Unlock()

	if err := m.store.SaveNet(n); err != nil {
		return nil, fmt.Errorf("persist net: %w", err)
	}

	profileInfo, _ := netprofile.Get(normalized)
	var seededCfg *store.NetRideConfig
	if profileInfo.HasRideConfig && !hasCfg {
		cfg := netprofile.DefaultRideConfig(netID)
		if err := m.store.SaveNetRideConfig(cfg); err != nil {
			return nil, fmt.Errorf("persist ride config: %w", err)
		}
		m.mu.Lock()
		m.rideConfigs[netID] = cfg
		m.mu.Unlock()
		seededCfg = &cfg
	}

	m.logEvent(netID, "profile_changed", n.NCSCallsign, fmt.Sprintf("Profile → %s", normalized))
	m.emit(Event{Type: EventNetUpdated, Data: n})
	if seededCfg != nil {
		m.emit(Event{Type: EventNetRideConfigUpdated, Data: *seededCfg})
	}

	return &n, nil
}

// GetRideConfig returns a copy of a net's ride-event config, if one exists
// (only nets whose profile is or was "bike-ride" have one).
func (m *Manager) GetRideConfig(netID string) (*store.NetRideConfig, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	c, ok := m.rideConfigs[netID]
	if !ok {
		return nil, false
	}
	cp := copyRideConfig(c)
	return &cp, true
}

// SetRideConfig validates and persists a net's ride-event config. NetID is
// always taken from netID, never from cfg, so a client cannot retarget the
// write by spoofing the body.
func (m *Manager) SetRideConfig(netID string, cfg store.NetRideConfig) (*store.NetRideConfig, error) {
	m.mu.RLock()
	n, ok := m.nets[netID]
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("net %q not found", netID)
	}

	profileInfo, profOk := netprofile.Get(n.Profile)
	if !profOk || !profileInfo.HasRideConfig {
		return nil, ErrProfileMismatch
	}
	if n.Status == StatusClosed || n.Status == StatusArchived {
		return nil, ErrNetClosed
	}

	cfg.NetID = netID
	if err := netprofile.ValidateRideConfig(&cfg); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalidRideConfig, err.Error())
	}
	cfg.UpdatedAt = time.Now().UTC()

	if err := m.store.SaveNetRideConfig(cfg); err != nil {
		return nil, fmt.Errorf("persist ride config: %w", err)
	}

	m.mu.Lock()
	m.rideConfigs[netID] = cfg
	m.mu.Unlock()

	m.logEvent(netID, "ride_config_updated", n.NCSCallsign, rideConfigSummary(cfg))
	m.emit(Event{Type: EventNetRideConfigUpdated, Data: cfg})

	out := copyRideConfig(cfg)
	return &out, nil
}

// ProfileView assembles everything the frontend needs to mount a net in one
// round trip: the registry entry for its profile, its ride config (nil for
// general), and the priority ladder actually in force.
func (m *Manager) ProfileView(netID string) (*netprofile.NetProfileView, error) {
	m.mu.RLock()
	n, ok := m.nets[netID]
	var rideCfg *store.NetRideConfig
	if c, hasCfg := m.rideConfigs[netID]; hasCfg {
		cp := copyRideConfig(c)
		rideCfg = &cp
	}
	m.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("net %q not found", netID)
	}

	profileInfo, profOk := netprofile.Get(n.Profile)
	if !profOk {
		profileInfo, _ = netprofile.Get(netprofile.ProfileGeneral)
	}

	var override []store.PriorityTier
	if rideCfg != nil {
		override = rideCfg.PriorityTiers
	}

	view := &netprofile.NetProfileView{
		NetID:                  netID,
		Profile:                profileInfo,
		EffectivePriorityTiers: netprofile.EffectiveTiers(n.Profile, override),
	}
	if profileInfo.HasRideConfig {
		view.RideConfig = rideCfg
	}
	return view, nil
}

// copyRideConfig deep-copies the two slice fields so callers holding the
// manager's lock never hand out aliases into cached state.
func copyRideConfig(c store.NetRideConfig) store.NetRideConfig {
	cp := c
	cp.Routes = append([]store.RideRoute{}, c.Routes...)
	cp.PriorityTiers = append([]store.PriorityTier{}, c.PriorityTiers...)
	return cp
}

// rideConfigSummary is a coarse, human-readable description of a ride config
// for the net timeline — not a full diff, just enough to say what changed at
// a glance.
func rideConfigSummary(cfg store.NetRideConfig) string {
	parts := []string{fmt.Sprintf("%d routes", len(cfg.Routes))}
	if cfg.Cutoff.CourseClosesAt != nil {
		parts = append(parts, fmt.Sprintf("course closes %s", cfg.Cutoff.CourseClosesAt.UTC().Format("15:04")))
	}
	if len(cfg.PriorityTiers) > 0 {
		parts = append(parts, fmt.Sprintf("%d tiers (custom)", len(cfg.PriorityTiers)))
	} else {
		parts = append(parts, "default tiers")
	}
	return "Ride config updated: " + strings.Join(parts, ", ")
}

// logEvent creates a timeline event and persists it.
func (m *Manager) logEvent(netID, eventType, callsign, summary string) {
	evt := store.NetEvent{
		ID:        uuid.New().String(),
		NetID:     netID,
		Type:      eventType,
		Callsign:  callsign,
		Summary:   summary,
		Details:   "{}",
		CreatedAt: time.Now().UTC(),
	}

	m.store.SaveNetEvent(evt)
	m.emit(Event{Type: EventTimelineEntry, Data: evt})
}

func (m *Manager) emit(evt Event) {
	select {
	case m.events <- evt:
	default:
	}
}

// discoverDevices auto-links SSID variants of the operator's callsign.
func (m *Manager) discoverDevices(ci *store.NetCheckIn) {
	root := RootCallsign(ci.Callsign)
	results := m.tracker.Search(root)
	if len(results) == 0 {
		return
	}

	seen := make(map[string]bool)
	for _, st := range results {
		key := st.Callsign
		if st.SSID > 0 {
			key = fmt.Sprintf("%s-%d", st.Callsign, st.SSID)
		}
		// Only link SSID variants of the same root callsign.
		if RootCallsign(key) != root {
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		ci.TrackedStations = append(ci.TrackedStations, store.TrackedStation{
			Callsign:   key,
			AutoLinked: true,
		})
		m.trackedIndex[key] = trackedRef{netID: ci.NetID, checkInID: ci.ID}
	}

	m.resolveTrackedPosition(ci)
}

// resolveTrackedPosition picks the best position from all tracked devices.
func (m *Manager) resolveTrackedPosition(ci *store.NetCheckIn) {
	if m.tracker == nil || len(ci.TrackedStations) == 0 {
		return
	}

	var bestLat, bestLon float64
	var bestTime time.Time
	found := false

	for _, ts := range ci.TrackedStations {
		st, ok := m.tracker.Get(ts.Callsign)
		if !ok || st.Position == nil {
			continue
		}
		if !found || st.LastHeard.After(bestTime) {
			bestLat = st.Position.Lat
			bestLon = st.Position.Lon
			bestTime = st.LastHeard
			found = true
		}
	}

	if found {
		ci.Lat = &bestLat
		ci.Lon = &bestLon
		ci.LastHeard = bestTime
		ci.Source = "aprs"
	}
}

// AddTrackedStation manually associates a station with a check-in.
func (m *Manager) AddTrackedStation(netID, checkInID, callsign string) (*store.NetCheckIn, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))
	if callsign == "" {
		return nil, fmt.Errorf("callsign is required")
	}

	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	var ci *store.NetCheckIn
	var idx int
	for i := range cis {
		if cis[i].ID == checkInID {
			ci = &cis[i]
			idx = i
			break
		}
	}
	if ci == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("check-in %q not found", checkInID)
	}

	// Reject duplicates.
	for _, ts := range ci.TrackedStations {
		if ts.Callsign == callsign {
			m.mu.Unlock()
			return nil, fmt.Errorf("station %q already tracked", callsign)
		}
	}

	ci.TrackedStations = append(ci.TrackedStations, store.TrackedStation{
		Callsign:   callsign,
		AutoLinked: false,
	})
	m.trackedIndex[callsign] = trackedRef{netID: netID, checkInID: checkInID}

	m.resolveTrackedPosition(ci)
	cis[idx] = *ci
	m.checkIns[netID] = cis
	updated := *ci
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.logEvent(netID, "device_added", ci.Callsign, fmt.Sprintf("Added tracked device %s for %s", callsign, ci.Callsign))
	m.emit(Event{Type: EventCheckInUpdated, Data: updated})

	return &updated, nil
}

// RemoveTrackedStation removes a station association from a check-in.
func (m *Manager) RemoveTrackedStation(netID, checkInID, callsign string) (*store.NetCheckIn, error) {
	callsign = strings.ToUpper(strings.TrimSpace(callsign))

	m.mu.Lock()
	cis, ok := m.checkIns[netID]
	if !ok {
		m.mu.Unlock()
		return nil, fmt.Errorf("net %q not found", netID)
	}

	var ci *store.NetCheckIn
	var idx int
	for i := range cis {
		if cis[i].ID == checkInID {
			ci = &cis[i]
			idx = i
			break
		}
	}
	if ci == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("check-in %q not found", checkInID)
	}

	found := false
	filtered := ci.TrackedStations[:0]
	for _, ts := range ci.TrackedStations {
		if ts.Callsign == callsign {
			found = true
			continue
		}
		filtered = append(filtered, ts)
	}
	if !found {
		m.mu.Unlock()
		return nil, fmt.Errorf("station %q not tracked", callsign)
	}

	ci.TrackedStations = filtered
	delete(m.trackedIndex, callsign)

	m.resolveTrackedPosition(ci)
	cis[idx] = *ci
	m.checkIns[netID] = cis
	updated := *ci
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		return nil, fmt.Errorf("persist check-in: %w", err)
	}

	m.logEvent(netID, "device_removed", ci.Callsign, fmt.Sprintf("Removed tracked device %s from %s", callsign, ci.Callsign))
	m.emit(Event{Type: EventCheckInUpdated, Data: updated})

	return &updated, nil
}

// OnStationUpdate is called from the server's bridgeTrackerEvents when any
// station is heard. If the station is tracked by a net operator, the operator's
// position is re-resolved and updated.
func (m *Manager) OnStationUpdate(callsign string, pos *station.Position, lastHeard time.Time) {
	m.mu.Lock()
	ref, ok := m.trackedIndex[callsign]
	if !ok {
		m.mu.Unlock()
		return
	}

	cis, ok := m.checkIns[ref.netID]
	if !ok {
		m.mu.Unlock()
		return
	}

	var ci *store.NetCheckIn
	var idx int
	for i := range cis {
		if cis[i].ID == ref.checkInID {
			ci = &cis[i]
			idx = i
			break
		}
	}
	if ci == nil || ci.Status == OpReleased {
		m.mu.Unlock()
		return
	}

	oldLat := ci.Lat
	oldLon := ci.Lon

	m.resolveTrackedPosition(ci)

	// Check if position actually changed.
	changed := false
	if oldLat == nil && ci.Lat != nil {
		changed = true
	} else if oldLat != nil && ci.Lat != nil && (*oldLat != *ci.Lat || *oldLon != *ci.Lon) {
		changed = true
	}

	if !changed {
		m.mu.Unlock()
		return
	}

	cis[idx] = *ci
	m.checkIns[ref.netID] = cis
	updated := *ci
	m.mu.Unlock()

	if err := m.store.SaveNetCheckIn(updated); err != nil {
		return
	}

	m.emit(Event{Type: EventCheckInUpdated, Data: updated})
}

// rebuildTrackedIndex populates trackedIndex from loaded check-ins.
func (m *Manager) rebuildTrackedIndex() {
	m.trackedIndex = make(map[string]trackedRef)
	for netID, cis := range m.checkIns {
		for _, ci := range cis {
			if ci.Status == OpReleased {
				continue
			}
			for _, ts := range ci.TrackedStations {
				m.trackedIndex[ts.Callsign] = trackedRef{netID: netID, checkInID: ci.ID}
			}
		}
	}
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max-3] + "..."
}
