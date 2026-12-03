package server

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/narvel/nymeria/internal/netcontrol"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/match"
)

// --- Station matching: Tailgate roles ↔ net stations (#128) ---
//
// Associations anchor on the seat: a tactical call (normalised) or a
// checkpoint; a check-in id is the flagged fallback for a check-in with no
// tactical call. Suggestions never confirm anything; only PUT does.

// matchRoles adapts the mirror's roles for the match package.
func matchRoles(roles []tailgate.RoleView) []match.Role {
	out := make([]match.Role, 0, len(roles))
	for _, r := range roles {
		mr := match.Role{ID: r.ID, Number: r.Number, Name: r.Name, Kind: r.Kind}
		if r.Holder != nil {
			mr.HolderCallsign = r.Holder.Callsign
		}
		out = append(out, mr)
	}
	return out
}

// matchCheckIns adapts a net's check-ins (released ones included, flagged).
func matchCheckIns(cis []store.NetCheckIn) []match.CheckIn {
	out := make([]match.CheckIn, 0, len(cis))
	for _, c := range cis {
		trackers := make([]string, 0, len(c.TrackedStations))
		for _, ts := range c.TrackedStations {
			trackers = append(trackers, ts.Callsign)
		}
		out = append(out, match.CheckIn{
			ID: c.ID, Callsign: c.Callsign, TacticalCall: c.TacticalCall, Category: c.Category,
			Released: c.CheckedOutAt != nil || c.Status == netcontrol.OpReleased,
			Trackers: trackers, CheckedInAt: c.CheckedInAt,
		})
	}
	return out
}

// matchCheckpoints lists the net's checkpoints and aid stops.
func (s *Server) matchCheckpoints(netID string) []match.Checkpoint {
	out := []match.Checkpoint{}
	if s.cpMgr == nil {
		return out
	}
	cps, err := s.cpMgr.GetCheckpointsForNet(netID)
	if err != nil {
		log.Printf("[server] tailgate match checkpoints %s: %v", netID, err)
		return out
	}
	for _, cp := range cps {
		out = append(out, match.Checkpoint{
			AnnotationID: cp.Annotation.ID, Label: cp.Annotation.Label,
			Category: cp.Annotation.Category, Seq: cp.Meta.SequenceNumber,
		})
	}
	return out
}

func matchExisting(assocs []store.TailgateAssociation) []match.Assoc {
	out := make([]match.Assoc, 0, len(assocs))
	for _, a := range assocs {
		out = append(out, match.Assoc{ID: a.ID, RoleID: a.RoleID, TargetKind: a.TargetKind, TargetRef: a.TargetRef})
	}
	return out
}

// tailgateMatchable answers 409 unless the app is linked and the net is
// linked to the event Tailgate has on air (other events' roles don't apply).
func (s *Server) tailgateMatchable(w http.ResponseWriter, netID string) (tailgate.StateView, bool) {
	if !s.tg.Linked() {
		writeTailgateError(w, http.StatusConflict, "unlinked", "Tailgate isn't linked to Nymeria.")
		return tailgate.StateView{}, false
	}
	st := s.tg.State()
	nl, err := s.store.LoadTailgateNetLink(netID)
	if err != nil {
		log.Printf("[server] tailgate net link %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's Tailgate link.")
		return tailgate.StateView{}, false
	}
	if nl == nil || st.Event == nil || !st.Event.Active || st.Event.ID != nl.EventID {
		writeTailgateError(w, http.StatusConflict, "not_on_air", "This net isn't linked to the event on air in Tailgate.")
		return tailgate.StateView{}, false
	}
	return st, true
}

// handleGetTailgateSuggestions is GET /api/nets/{id}/tailgate/suggestions
// (Operator+): proposed matches, strongest first. Never null.
func (s *Server) handleGetTailgateSuggestions(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	st, ok := s.tailgateMatchable(w, netID)
	if !ok {
		return
	}
	assocs, err := s.store.LoadTailgateAssociations(netID)
	if err != nil {
		log.Printf("[server] tailgate associations %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's matches.")
		return
	}
	writeJSON(w, http.StatusOK, match.Suggest(match.Input{
		Roles:       matchRoles(st.Roles),
		CheckIns:    matchCheckIns(s.netMgr.GetCheckIns(netID)),
		Checkpoints: s.matchCheckpoints(netID),
		Existing:    matchExisting(assocs),
	}))
}

// associationAdd is one requested match. Role number and name come from
// the mirror, never the client.
type associationAdd struct {
	RoleID     int64  `json:"roleId"`
	TargetKind string `json:"targetKind"`
	TargetRef  string `json:"targetRef"`
	Reason     string `json:"reason"`
	// Undo re-adds an association an Unlink just removed. The seat may be
	// vacant by now (its holder checked out), so the target need only be
	// known to the net, not active.
	Undo bool `json:"undo"`
}

var validAssocReasons = map[string]bool{
	"": true, match.ReasonCallsign: true, match.ReasonTactical: true,
	match.ReasonStop: true, match.ReasonKind: true, match.ReasonManual: true,
}

// targetName is how a target reads in a conflict sentence ("W4ABC-9").
func targetName(kind, ref string, cis []match.CheckIn, cps []match.Checkpoint) string {
	switch kind {
	case match.KindCheckpoint:
		for _, cp := range cps {
			if cp.AnnotationID == ref {
				return match.CheckpointLabel(cp)
			}
		}
	default:
		if c, ok := match.Resolve(match.Assoc{TargetKind: kind, TargetRef: ref}, cis); ok {
			return c.Callsign
		}
	}
	return ref
}

// handlePutTailgateAssociations is PUT /api/nets/{id}/tailgate/associations
// {add, remove} (Operator+). Removes run first, so a role can be re-targeted
// in one call. One role → one target; a check-in or tactical seat → one
// role; a checkpoint may take several roles. All or nothing. Adds need the
// net linked to the on-air event; removes always work.
func (s *Server) handlePutTailgateAssociations(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	var req struct {
		Add    []associationAdd `json:"add"`
		Remove []string         `json:"remove"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Couldn't read the matches to change.")
		return
	}

	current, err := s.store.LoadTailgateAssociations(netID)
	if err != nil {
		log.Printf("[server] tailgate associations %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's matches.")
		return
	}
	removing := make(map[string]bool, len(req.Remove))
	for _, id := range req.Remove {
		removing[id] = true
	}

	var adds []store.TailgateAssociation
	if len(req.Add) > 0 {
		st, ok := s.tailgateMatchable(w, netID)
		if !ok {
			return
		}
		roles := make(map[int64]tailgate.RoleView, len(st.Roles))
		for _, rv := range st.Roles {
			roles[rv.ID] = rv
		}
		cis := matchCheckIns(s.netMgr.GetCheckIns(netID))
		cps := s.matchCheckpoints(netID)

		roleTaken := map[int64]string{}    // role id → role name
		targetTaken := map[string]string{} // non-checkpoint target → role name
		for _, a := range current {
			if removing[a.ID] {
				continue
			}
			roleTaken[a.RoleID] = a.RoleName
			if a.TargetKind != match.KindCheckpoint {
				targetTaken[a.TargetKind+"\x00"+a.TargetRef] = a.RoleName
			}
		}

		by := ""
		if u, ok := UserFromContext(r.Context()); ok {
			by = u.Name
		}
		now := time.Now().UTC()
		for _, in := range req.Add {
			if !validAssocReasons[in.Reason] {
				writeTailgateError(w, http.StatusBadRequest, "bad_request", "Unknown match reason.")
				return
			}
			ref := in.TargetRef
			switch in.TargetKind {
			case match.KindTactical:
				ref = match.Normalize(ref)
			case match.KindCheckIn, match.KindCheckpoint:
			default:
				writeTailgateError(w, http.StatusBadRequest, "bad_request", "Pick a tactical call, a checkpoint or a check-in.")
				return
			}
			role, ok := roles[in.RoleID]
			if !ok {
				writeTailgateError(w, http.StatusUnprocessableEntity, "unknown_role", "That role isn't in the Tailgate event any more.")
				return
			}
			if !match.Matchable(role.Kind) {
				writeTailgateError(w, http.StatusUnprocessableEntity, "not_matchable", role.Name+" is an outside line: it isn't matched to a station.")
				return
			}
			if !targetExists(in.TargetKind, ref, cis, cps) && !(in.Undo && targetKnown(in.TargetKind, ref, cis)) {
				writeTailgateError(w, http.StatusUnprocessableEntity, "unknown_target", "That station isn't in this net any more.")
				return
			}
			if _, dup := roleTaken[role.ID]; dup {
				writeTailgateError(w, http.StatusConflict, "role_matched", role.Name+" is already matched in this net.")
				return
			}
			tk := in.TargetKind + "\x00" + ref
			if other, dup := targetTaken[tk]; dup && in.TargetKind != match.KindCheckpoint {
				writeTailgateError(w, http.StatusConflict, "target_matched", targetName(in.TargetKind, ref, cis, cps)+" is already matched to "+other+".")
				return
			}
			roleTaken[role.ID] = role.Name
			if in.TargetKind != match.KindCheckpoint {
				targetTaken[tk] = role.Name
			}
			reason := in.Reason
			if reason == "" {
				reason = match.ReasonManual
			}
			adds = append(adds, store.TailgateAssociation{
				ID: uuid.New().String(), NetID: netID, RoleID: role.ID, RoleNumber: role.Number, RoleName: role.Name,
				TargetKind: in.TargetKind, TargetRef: ref, Reason: reason, CreatedBy: by, CreatedAt: now,
			})
		}
	}

	list, err := s.store.ApplyTailgateAssociations(netID, adds, req.Remove)
	if errors.Is(err, store.ErrTailgateRoleMatched) {
		// Lost a race with another operator.
		writeTailgateError(w, http.StatusConflict, "role_matched", "That role was just matched by someone else.")
		return
	}
	if errors.Is(err, store.ErrTailgateTargetMatched) {
		writeTailgateError(w, http.StatusConflict, "target_matched", "That station was just matched by someone else.")
		return
	}
	if err != nil {
		log.Printf("[server] apply tailgate associations %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't save the matches.")
		return
	}
	msg := tailgate.AssociationsMsg{NetID: netID, Associations: list}
	if msg.Associations == nil {
		msg.Associations = []store.TailgateAssociation{}
	}
	s.broadcastTailgate(tailgate.EventAssociations, msg)
	writeJSON(w, http.StatusOK, msg)
}

// targetExists checks a target against the net right now: a tactical call
// some active check-in carries, an active check-in, or a checkpoint.
func targetExists(kind, ref string, cis []match.CheckIn, cps []match.Checkpoint) bool {
	if ref == "" {
		return false
	}
	if kind == match.KindCheckpoint {
		for _, cp := range cps {
			if cp.AnnotationID == ref {
				return true
			}
		}
		return false
	}
	_, ok := match.Resolve(match.Assoc{TargetKind: kind, TargetRef: ref}, cis)
	return ok
}

// targetKnown is the Undo check for seats that may be vacant now: a tactical
// call any check-in of this net ever carried, or any check-in of this net
// (checked out included). Checkpoints must still exist (targetExists).
func targetKnown(kind, ref string, cis []match.CheckIn) bool {
	if ref == "" {
		return false
	}
	for _, c := range cis {
		switch kind {
		case match.KindTactical:
			if match.Normalize(c.TacticalCall) == ref {
				return true
			}
		case match.KindCheckIn:
			if c.ID == ref {
				return true
			}
		}
	}
	return false
}

// broadcastTailgate sends one Tailgate message to every browser.
func (s *Server) broadcastTailgate(typ string, data any) {
	raw, err := json.Marshal(map[string]any{"type": typ, "data": data})
	if err != nil {
		log.Printf("[server] marshal %s: %v", typ, err)
		return
	}
	s.hub.Broadcast(raw)
}
