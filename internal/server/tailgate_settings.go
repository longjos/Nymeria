package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/narvel/nymeria/internal/tailgate"
)

// Admin Tailgate settings (#123, #124): pairing, link check, Nymeria's
// plain-HTTP switch and unlink. All routes are in the Admin group. No
// response or log line ever carries the link key, the code or K.

// Time budgets. Look up runs discovery and pairing round 1 (with the
// argon2 stretch); unlink is best-effort and must not hold the admin up.
const (
	tgPreviewTimeout = 30 * time.Second
	tgConfirmTimeout = 20 * time.Second
	tgLinkTimeout    = 15 * time.Second
	tgUnlinkTimeout  = 3 * time.Second
)

// writeTailgateSettingsError writes a settings failure as {error, code,
// field?}. Anything that isn't a *SettingsError is a server fault.
func writeTailgateSettingsError(w http.ResponseWriter, err error) {
	var se *tailgate.SettingsError
	if !errors.As(err, &se) {
		log.Printf("[server] tailgate settings: %v", err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Something went wrong talking to Tailgate.")
		return
	}
	body := map[string]string{"error": se.Message, "code": se.Code}
	if se.Field != "" {
		body["field"] = se.Field
	}
	writeJSON(w, se.Status, body)
}

// handleGetTailgateSettings returns the link as the settings show it.
func (s *Server) handleGetTailgateSettings(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	writeJSON(w, http.StatusOK, s.tg.Settings())
}

// handleTailgatePreview looks Tailgate up: {address, code, usePlain} →
// the preview with the check number. Nothing is stored.
func (s *Server) handleTailgatePreview(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	var req tailgate.PreviewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Send the address and the code.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tgPreviewTimeout)
	defer cancel()
	pv, err := s.tg.Preview(ctx, req)
	if err != nil {
		writeTailgateSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pv)
}

// handleTailgateConfirm pairs (round 2) and stores the link; the answer is
// the settings view.
func (s *Server) handleTailgateConfirm(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	by := ""
	if u, ok := UserFromContext(r.Context()); ok {
		by = u.Name
	}
	ctx, cancel := context.WithTimeout(r.Context(), tgConfirmTimeout)
	defer cancel()
	v, err := s.tg.ConfirmPreview(ctx, chi.URLParam(r, "id"), by)
	if err != nil {
		writeTailgateSettingsError(w, err)
		return
	}
	log.Printf("[server] tailgate: linked to %s by %s", v.Name, by)
	writeJSON(w, http.StatusOK, v)
}

// handleTailgateUnlink tells Tailgate (best effort) and always forgets the
// link locally. Answers {ok, tailgateTold, ...settings}.
func (s *Server) handleTailgateUnlink(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tgUnlinkTimeout)
	defer cancel()
	told, v, err := s.tg.Forget(ctx)
	if err != nil {
		writeTailgateSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		OK           bool `json:"ok"`
		TailgateTold bool `json:"tailgateTold"`
		tailgate.SettingsView
	}{true, told, v})
}

// handleTailgateCheck is "Check now": → {link}.
func (s *Server) handleTailgateCheck(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tgLinkTimeout)
	defer cancel()
	lv, err := s.tg.Check(ctx)
	if err != nil {
		writeTailgateSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]tailgate.LinkView{"link": lv})
}

// handleTailgateTransport is Nymeria's plain-HTTP switch: {usePlain} → the
// settings view (with a notice when Tailgate keeps the link encrypted).
func (s *Server) handleTailgateTransport(w http.ResponseWriter, r *http.Request) {
	if !s.tailgateReady(w) {
		return
	}
	var req struct {
		UsePlain *bool `json:"usePlain"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&req); err != nil || req.UsePlain == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Say whether to use plain HTTP.", "code": "bad_request", "field": "usePlain"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), tgLinkTimeout)
	defer cancel()
	v, err := s.tg.SetUsePlain(ctx, *req.UsePlain)
	if err != nil {
		writeTailgateSettingsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}
