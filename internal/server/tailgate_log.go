package server

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/narvel/nymeria/internal/activity"
	"github.com/narvel/nymeria/internal/ics309"
	"github.com/narvel/nymeria/internal/netcontrol"
	"github.com/narvel/nymeria/internal/tailgate"
)

// --- Net-log cross-logging (#133) ---
//
// A call Nymeria placed through Tailgate is logged once, at its end: a net
// timeline line ("Maria called REST 7 1027 via Tailgate, 2 min") and an
// activity entry the ICS-309 report reads, both carrying Tailgate's call
// id. Dials that never bridged (no_answer, failed), and bridged calls the
// role never answered, are not logged: no call happened. The start and
// length come from Tailgate's started_at and the last time the call was
// known listed, so a link outage is not counted as call time. A hand-off on a role matched in a net linked to the event
// writes a timeline line in that net. The lines carry role names/numbers
// and people's names only: no bib numbers, no medical detail.
//
// These run on the bridge goroutine, never on the stream's.

// tailgateCallPhase is the ClaimTailgateCallLog phase for a call's end.
const tailgateCallPhase = "ended"

// handleTailgateInternal runs the server-side hook for an internal event.
func (s *Server) handleTailgateInternal(ev tailgate.Event) {
	switch d := ev.Data.(type) {
	case tailgate.CallEnded:
		s.logTailgateCall(d)
	case tailgate.HolderChanged:
		s.logTailgateHolderChange(d)
	}
}

// logTailgateCall writes a call's timeline line and ICS-309 activity entry,
// once per call (the claim, keyed by the call id scoped to the Tailgate
// instance, survives reconnects and restarts). If a write fails the claim
// is released, so a later attempt can still log the call.
func (s *Server) logTailgateCall(c tailgate.CallEnded) {
	if c.CallID == "" {
		return
	}
	key := c.LogKey
	if key == "" {
		key = c.CallID
	}
	first, err := s.store.ClaimTailgateCallLog(key, tailgateCallPhase, c.NetID, c.EndedAt.UTC())
	if err != nil {
		log.Printf("[server] tailgate call log claim %s: %v", c.CallID, err)
		return
	}
	if !first {
		return
	}
	if err := s.writeTailgateCallLog(c); err != nil {
		log.Printf("[server] tailgate call log %s: %v", c.CallID, err)
		if err := s.store.ReleaseTailgateCallLog(key, tailgateCallPhase); err != nil {
			log.Printf("[server] tailgate call log release %s: %v", c.CallID, err)
		}
	}
}

// writeTailgateCallLog writes the timeline line, then the activity entry.
// The timeline line is written only when the activity entry is not yet,
// so a retry after a failed activity write does not repeat it.
func (s *Server) writeTailgateCallLog(c tailgate.CallEnded) error {
	if s.actLogger != nil {
		d := ics309.TailgateCallDetails{
			CallID: c.CallID, By: c.By, ByCallsign: c.ByCallsign, RoleName: c.RoleName, RoleNumber: c.RoleNumber,
			DurationSec: int64(c.Duration / time.Second),
		}
		details, _ := json.Marshal(d)
		at := c.StartedAt
		if at.IsZero() {
			at = c.EndedAt
		}
		if err := s.actLogger.Log(activity.Entry{
			Timestamp: at.UTC(), UserID: c.UserID, UserName: c.By, Action: activity.ActionTailgateCall,
			Target: strings.TrimSpace(c.RoleName + " " + c.RoleNumber), Details: string(details),
		}); err != nil {
			return fmt.Errorf("activity: %w", err)
		}
	}
	if s.netMgr != nil && c.NetID != "" {
		if _, ok := s.netMgr.GetNet(c.NetID); ok {
			details, _ := json.Marshal(map[string]any{
				"callId": c.CallID, "ref": c.Ref, "roleNumber": c.RoleNumber, "roleName": c.RoleName,
				"durationSec": int64(c.Duration / time.Second),
			})
			summary := tailgate.CallSummary(c.By, c.RoleName, c.RoleNumber, c.Duration)
			if err := s.netMgr.AddTimelineEventWithDetails(c.NetID, netcontrol.EventTailgateCall, c.ByCallsign, summary, string(details)); err != nil {
				// The activity entry is written: keep the claim (releasing
				// it would log the call twice in the ICS-309).
				log.Printf("[server] tailgate call timeline %s: %v", c.CallID, err)
			}
		}
	}
	return nil
}

// logTailgateHolderChange writes a timeline line in every open net linked
// to the event that has the changed role matched.
func (s *Server) logTailgateHolderChange(h tailgate.HolderChanged) {
	if s.netMgr == nil || h.EventID == 0 || len(h.Changes) == 0 {
		return
	}
	links, err := s.store.LoadTailgateNetLinks()
	if err != nil {
		log.Printf("[server] tailgate net links: %v", err)
		return
	}
	for _, l := range links {
		if l.EventID != h.EventID {
			continue
		}
		n, ok := s.netMgr.GetNet(l.NetID)
		if !ok || n.Status == netcontrol.StatusClosed {
			continue
		}
		assocs, err := s.store.LoadTailgateAssociations(l.NetID)
		if err != nil {
			log.Printf("[server] tailgate associations %s: %v", l.NetID, err)
			continue
		}
		matched := make(map[int64]bool, len(assocs))
		for _, a := range assocs {
			matched[a.RoleID] = true
		}
		for _, c := range h.Changes {
			if !matched[c.RoleID] {
				continue
			}
			details, _ := json.Marshal(map[string]any{
				"roleId": c.RoleID, "roleNumber": c.RoleNumber, "roleName": c.RoleName, "prev": c.Prev, "next": c.Next,
			})
			if err := s.netMgr.AddTimelineEventWithDetails(l.NetID, netcontrol.EventTailgateRole, "", c.Summary, string(details)); err != nil {
				log.Printf("[server] tailgate role timeline %s: %v", l.NetID, err)
			}
		}
	}
}
