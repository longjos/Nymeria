package server

import (
	"encoding/json"
	"log"
	"net/http"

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
		return // server-side hooks (call logging) land here in a later step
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
