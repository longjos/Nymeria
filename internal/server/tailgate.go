package server

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

// Tailgate app link (internal/tailgate): live state for browsers and the
// bridge from the service's events to the WebSocket hub.

// WithTailgate sets the Tailgate service. Without it every Tailgate
// endpoint answers 503.
func WithTailgate(svc *tailgate.Service) Option {
	return func(s *Server) {
		s.tg = svc
	}
}

// writeTailgateError writes {"error": msg, "code": code}: msg is copy to
// show, code is for the frontend to branch on.
func writeTailgateError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}

// tailgateReady answers 503 and returns false when no service is wired.
func (s *Server) tailgateReady(w http.ResponseWriter) bool {
	if s.tg == nil {
		writeTailgateError(w, http.StatusServiceUnavailable, "not_configured", "Tailgate isn't set up on this server.")
		return false
	}
	return true
}

// handleGetTailgateState returns the whole mirror (Observer+). Browsers
// fetch it on load and on every WebSocket reconnect; the hub has no
// on-connect push.
func (s *Server) handleGetTailgateState(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.tg.State())
}

// bridgeTailgateEvents forwards the service's events to WebSocket clients.
// The service never blocks on this loop (bounded, non-blocking emitter).
func (s *Server) bridgeTailgateEvents() {
	for {
		select {
		case ev := <-s.tg.Events():
			s.forwardTailgateEvent(ev)
		case <-s.tg.Done():
			return
		}
	}
}

// forwardTailgateEvent sends one event: per-user events go only to that
// user's clients, internal events are never sent to browsers.
func (s *Server) forwardTailgateEvent(ev tailgate.Event) {
	if ev.Internal() {
		s.handleTailgateInternal(ev) // net-log hooks; never sent to browsers
		return
	}
	data, err := json.Marshal(map[string]any{"type": ev.Type, "data": ev.Data})
	if err != nil {
		log.Printf("[server] marshal tailgate event %s: %v", ev.Type, err)
		return
	}
	if ev.UserID != "" {
		s.hub.SendTo(ev.UserID, data)
		return
	}
	s.hub.Broadcast(data)
}

// --- Net ↔ Tailgate event link (#127) ---

// tailgateNet resolves {id} to a known net, answering 503/404 otherwise.
func (s *Server) tailgateNet(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !s.tailgateReady(w) {
		return "", false
	}
	if s.netMgr == nil {
		writeTailgateError(w, http.StatusServiceUnavailable, "not_configured", "Net control isn't available.")
		return "", false
	}
	id := chi.URLParam(r, "id")
	if _, ok := s.netMgr.GetNet(id); !ok {
		writeTailgateError(w, http.StatusNotFound, "not_found", "Net not found.")
		return "", false
	}
	return id, true
}

// netTailgateView builds GET /api/nets/{id}/tailgate's answer.
func (s *Server) netTailgateView(netID string) (tailgate.NetTailgateView, error) {
	link, err := s.store.LoadTailgateNetLink(netID)
	if err != nil {
		return tailgate.NetTailgateView{}, err
	}
	assocs, err := s.store.LoadTailgateAssociations(netID)
	if err != nil {
		return tailgate.NetTailgateView{}, err
	}
	return tailgate.NetView(s.tg.State(), s.tg.BoardURL(), link, assocs), nil
}

func (s *Server) writeNetTailgateView(w http.ResponseWriter, netID string) {
	v, err := s.netTailgateView(netID)
	if err != nil {
		log.Printf("[server] tailgate net view %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's Tailgate link.")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handleGetNetTailgate is GET /api/nets/{id}/tailgate (Observer+).
func (s *Server) handleGetNetTailgate(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	s.writeNetTailgateView(w, netID)
}

// handlePutNetTailgate is PUT /api/nets/{id}/tailgate {eventId} (Operator+):
// link the net to the event Tailgate has on air. Many nets may link to one
// event; a net links to one event at a time (re-linking replaces).
func (s *Server) handlePutNetTailgate(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	var req struct {
		EventID int64 `json:"eventId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.EventID <= 0 {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Pick the Tailgate event to link.")
		return
	}
	if !s.tg.Linked() {
		writeTailgateError(w, http.StatusConflict, "unlinked", "Tailgate isn't linked to Nymeria.")
		return
	}
	ev := s.tg.State().Event
	if ev == nil || !ev.Active || ev.ID != req.EventID {
		writeTailgateError(w, http.StatusConflict, "not_on_air", "That event isn't on air in Tailgate.")
		return
	}
	by := ""
	if u, ok := UserFromContext(r.Context()); ok {
		by = u.Name
	}
	l := store.TailgateNetLink{
		NetID: netID, EventID: ev.ID, EventName: ev.Name, EventShort: ev.Short,
		LinkedBy: by, LinkedAt: time.Now().UTC(),
	}
	if err := s.store.SaveTailgateNetLink(l); err != nil {
		log.Printf("[server] save tailgate net link %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't save the link.")
		return
	}
	s.broadcastTailgateNetLink(netID, &l)
	s.writeNetTailgateView(w, netID)
}

// handleDeleteNetTailgate is DELETE /api/nets/{id}/tailgate (Operator+).
// Matches are kept for re-linking. Idempotent.
func (s *Server) handleDeleteNetTailgate(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteTailgateNetLink(netID); err != nil {
		log.Printf("[server] delete tailgate net link %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't unlink the net.")
		return
	}
	s.broadcastTailgateNetLink(netID, nil)
	s.writeNetTailgateView(w, netID)
}

// broadcastTailgateNetLink tells every browser about a net's event link.
func (s *Server) broadcastTailgateNetLink(netID string, l *store.TailgateNetLink) {
	data, err := json.Marshal(map[string]any{
		"type": tailgate.EventNetLink,
		"data": tailgate.NetLinkMsg{NetID: netID, EventLink: l},
	})
	if err != nil {
		log.Printf("[server] marshal tailgate_net_link: %v", err)
		return
	}
	s.hub.Broadcast(data)
}
