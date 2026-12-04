package netcontrol

// Net statuses.
const (
	StatusDraft    = "draft"
	StatusOpen     = "open"
	StatusClosed   = "closed"
	StatusArchived = "archived"
)

// Operator statuses.
const (
	OpAvailable = "available"
	OpAssigned  = "assigned"
	OpEnRoute   = "enroute"
	OpOnScene   = "onscene"
	OpBRB       = "brb"
	OpMissing   = "missing"
	OpReleased  = "released"
)

// Mission statuses. Open and active (shown as "In progress") are live;
// complete ("Done") and cancelled are closed. The server owns the moves
// between open and active: the first station assigned starts a mission and
// the last one removed puts it back to open. Closing releases its stations.
const (
	MissionOpen      = "open"
	MissionActive    = "active"
	MissionComplete  = "complete"
	MissionCancelled = "cancelled"
)

var validMissionStatuses = map[string]bool{
	MissionOpen: true, MissionActive: true, MissionComplete: true, MissionCancelled: true,
}

// ValidMissionStatus reports whether s is one of the four stored mission
// statuses. Matching is exact: the frontend sends the stored values.
func ValidMissionStatus(s string) bool { return validMissionStatuses[s] }

// ValidMissionPriority reports whether p is one of the four mission
// priorities (the traffic words without "none").
func ValidMissionPriority(p string) bool {
	switch p {
	case TrafficRoutine, TrafficPriority, TrafficWelfare, TrafficEmergency:
		return true
	}
	return false
}

// MissionClosed reports whether a mission status is terminal (Done or
// Cancelled): its stations are released and it no longer needs anyone.
func MissionClosed(s string) bool { return s == MissionComplete || s == MissionCancelled }

// ReleasedStation is one station taken off a mission when it closed: the
// status it had and the one it was left with, so a client can say "3
// stations released" and undo the close exactly.
type ReleasedStation struct {
	CheckInID   string `json:"checkInId"`
	Callsign    string `json:"callsign"`
	PriorStatus string `json:"priorStatus"`
	Status      string `json:"status"`
}

// Traffic precedence.
const (
	TrafficNone      = "none"
	TrafficRoutine   = "routine"
	TrafficPriority  = "priority"
	TrafficWelfare   = "welfare"
	TrafficEmergency = "emergency"
)

// Station categories / resource types.
const (
	CatGeneral  = "general"
	CatCommand  = "command"
	CatMedical  = "medical"
	CatSAG      = "sag"
	CatMarshal  = "marshal"
	CatFixed    = "fixed"
	CatMobile   = "mobile"
	CatTactical = "tactical"
)

// ValidCategories is the set of allowed station categories.
var ValidCategories = map[string]bool{
	CatGeneral: true, CatCommand: true, CatMedical: true,
	CatSAG: true, CatMarshal: true, CatFixed: true,
	CatMobile: true, CatTactical: true,
}

// MissedRollCallThreshold is the number of missed roll calls before auto-marking missing.
const MissedRollCallThreshold = 2

// Event types for WebSocket broadcast.
const (
	EventNetCreated     = "net_created"
	EventNetUpdated     = "net_updated"
	EventCheckInCreated = "checkin_created"
	EventCheckInUpdated = "checkin_updated"
	EventMissionCreated = "mission_created"
	EventMissionUpdated = "mission_updated"
	EventTimelineEntry  = "net_timeline_entry"
)

// EventWxAlert is the timeline entry type for NWS weather alert activity
// (received in-area, acknowledged for the net, relayed, ended) — logged via
// AddTimelineEvent by internal/server's wx alert handlers and manager bridge.
const EventWxAlert = "wx_alert"

// Timeline entry types for Tailgate (#133): a call placed through Tailgate
// (logged once at its end, with Tailgate's call id in the details) and a
// role hand-off on a seat matched to this net.
const (
	EventTailgateCall = "tailgate_call"
	EventTailgateRole = "tailgate_role"
)

// EventNetRideConfigUpdated broadcasts a net's ride-event config (data:
// store.NetRideConfig) after a change. Profile changes themselves ride on
// the existing EventNetUpdated (Net.Profile is part of Net).
const EventNetRideConfigUpdated = "net_ride_config_updated"

// Event represents a net control event for WebSocket broadcast.
type Event struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// NetSummary is returned when a net is closed, summarizing its activity.
type NetSummary struct {
	NetID         string         `json:"netId"`
	Name          string         `json:"name"`
	Duration      string         `json:"duration"`
	TotalCheckIns int            `json:"totalCheckIns"`
	TotalMissions int            `json:"totalMissions"`
	TrafficCounts map[string]int `json:"trafficCounts"`
}
