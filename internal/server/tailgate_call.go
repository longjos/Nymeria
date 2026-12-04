package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

// --- Click-to-call (#130) ---
//
// Nymeria asks Tailgate to ring the operator's own phone, then the role
// number matched to a net station (apps.md §8). Only role numbers are
// dialled. Progress (callfrom) goes back to the dialler alone through the
// bridge (hub.SendTo).

// tailgateDialTimeout bounds one dial request; the browser going away does
// not cancel it (the outcome would be unknown).
const tailgateDialTimeout = 10 * time.Second

// Copy shown by the browser (02-ui.md §2.5).
const (
	copyLinkDown    = "Tailgate unreachable: use the radio"
	copyRevoked     = "Tailgate doesn't know this link any more. Ask an admin to pair again."
	copyLinkRemoved = "Tailgate removed this link. Ask an admin to pair again."
	copyRefPending  = "Tailgate is still answering this call request: wait a moment before trying again."
	copyCertChanged = "Tailgate's certificate changed, so Nymeria stopped using the link. Ask an admin to check it."
	copyPBXDown     = "Tailgate's phone system is offline: use the radio net."
	copyScope       = "Tailgate doesn't let this app ring phones. Ask the Tailgate admin."
	copyDialFailed  = "Tailgate couldn't place the call."
	copyDialUnknown = "Tailgate didn't answer in time. If your phone rings, pick up; otherwise use the radio."
	copyNoCallsign  = "Sign in with your callsign to remember a phone."
)

// sessionCallsignRe is an amateur call sign with an optional SSID.
var sessionCallsignRe = regexp.MustCompile(`^[A-Z0-9]{1,3}[0-9][A-Z0-9]{0,3}[A-Z](-[0-9]{1,2})?$`)

// sessionCallsign is the signed-in user's base call sign: User.Callsign
// when set, else the login name when it is a call sign (login takes only a
// free-text name). "" when there is none. The SSID is dropped: "my phone"
// belongs to the operator, not to one of their stations.
func sessionCallsign(u *session.User) string {
	if u == nil {
		return ""
	}
	c := u.Name
	if strings.TrimSpace(u.Callsign) != "" {
		c = u.Callsign // explicit wins; never guessed from the name then
	}
	c = strings.ToUpper(strings.TrimSpace(c))
	if !sessionCallsignRe.MatchString(c) {
		return ""
	}
	base, _, _ := strings.Cut(c, "-")
	return base
}

// dialByName is by.name for Tailgate (apps.md §8.1 at ca66b76: 1–64
// Unicode code points, valid UTF-8, each unicode.IsPrint, not all spaces).
// Letters with accents and combining marks are kept. Controls, format
// characters (zero-width) and invalid UTF-8 are dropped. Any run of
// whitespace (tab, NBSP, other Unicode spaces) becomes one ASCII space
// between words, so no NBSP or control ever reaches Tailgate. Cut to 64
// code points; a neutral name when nothing is left.
func dialByName(name string) string {
	var b strings.Builder
	space := false
	for _, r := range name {
		switch {
		case unicode.IsSpace(r):
			space = b.Len() > 0
			continue
		case r == utf8.RuneError || !unicode.IsPrint(r):
			continue
		}
		if space {
			b.WriteByte(' ')
			space = false
		}
		b.WriteRune(r)
	}
	out := []rune(b.String())
	if len(out) > 64 {
		out = []rune(strings.TrimSpace(string(out[:64])))
	}
	if len(out) == 0 {
		return "Nymeria operator"
	}
	return string(out)
}

// tailgateCallRequest is POST /api/nets/{id}/tailgate/call.
type tailgateCallRequest struct {
	AssociationID string `json:"associationId"`
	MyPhone       string `json:"myPhone"`
}

// tailgateCallResponse is the 202 answer: progress follows over the
// WebSocket as tailgate_callfrom with this ref.
type tailgateCallResponse struct {
	Ref         string `json:"ref"`
	RingTimeout int    `json:"ringTimeout"`
}

// handleTailgateCall is POST /api/nets/{id}/tailgate/call (Operator+).
func (s *Server) handleTailgateCall(w http.ResponseWriter, r *http.Request) {
	netID, ok := s.tailgateNet(w, r)
	if !ok {
		return
	}
	var req tailgateCallRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Pick a station to call and your phone.")
		return
	}
	req.AssociationID = strings.TrimSpace(req.AssociationID)
	req.MyPhone = strings.TrimSpace(req.MyPhone)
	if req.AssociationID == "" {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Pick a station to call.")
		return
	}
	if req.MyPhone == "" {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Pick the phone you're at.")
		return
	}
	if !s.tg.Linked() {
		writeTailgateError(w, http.StatusConflict, "unlinked", "Tailgate isn't linked to Nymeria.")
		return
	}
	st := s.tg.State()
	switch st.Link.State {
	case tailgate.LinkOK, tailgate.LinkReconnecting:
	case tailgate.LinkRevoked:
		writeTailgateError(w, http.StatusServiceUnavailable, "revoked", copyRevoked)
		return
	case tailgate.LinkStopped:
		writeTailgateError(w, http.StatusServiceUnavailable, "cert_changed", copyCertChanged)
		return
	default:
		writeTailgateError(w, http.StatusServiceUnavailable, "link_down", copyLinkDown)
		return
	}
	nl, err := s.store.LoadTailgateNetLink(netID)
	if err != nil {
		log.Printf("[server] tailgate net link %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's Tailgate link.")
		return
	}
	if nl == nil || st.Event == nil || !st.Event.Active || st.Event.ID != nl.EventID {
		writeTailgateError(w, http.StatusConflict, "not_on_air", "This net isn't linked to the event on air in Tailgate.")
		return
	}
	assocs, err := s.store.LoadTailgateAssociations(netID)
	if err != nil {
		log.Printf("[server] tailgate associations %s: %v", netID, err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read this net's matches.")
		return
	}
	var assoc *store.TailgateAssociation
	for i := range assocs {
		if assocs[i].ID == req.AssociationID {
			assoc = &assocs[i]
		}
	}
	if assoc == nil {
		writeTailgateError(w, http.StatusNotFound, "not_found", "That station isn't matched to a Tailgate role any more.")
		return
	}
	var role *tailgate.RoleView
	for i := range st.Roles {
		if st.Roles[i].ID == assoc.RoleID {
			role = &st.Roles[i]
		}
	}
	if role == nil {
		writeTailgateError(w, http.StatusConflict, "role_gone",
			fmt.Sprintf("%s is no longer in %s.", assoc.RoleName, eventLabel(st.Event)))
		return
	}
	phoneOK := false
	for _, p := range st.Phones {
		if p.Number == req.MyPhone && p.Enabled {
			phoneOK = true
		}
	}
	if !phoneOK {
		writeTailgateError(w, http.StatusBadRequest, "bad_from", req.MyPhone+" isn't a phone on Tailgate. Pick another.")
		return
	}

	u, _ := UserFromContext(r.Context())
	var userID, name string
	if u != nil {
		userID, name = u.ID, u.Name
	}
	call := sessionCallsign(u)
	dial := tailgate.DialRequest{
		From: req.MyPhone,
		To:   role.Number,
		By:   tailgate.DialBy{Name: dialByName(name), Callsign: call, Licensed: call != ""},
		Ref:  tailgate.NewDialRef(), // a fresh ref per click: a refused one is never reused
	}
	meta := tailgate.DialRef{UserID: userID, NetID: netID, AssociationID: assoc.ID, RoleNumber: role.Number, RoleName: role.Name, From: req.MyPhone,
		By: dial.By.Name, ByCallsign: call}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), tailgateDialTimeout)
	defer cancel()
	resp, err := s.tg.Dial(ctx, dial, meta)
	if err != nil {
		s.writeDialError(w, req.MyPhone, dial.Ref, err)
		return
	}
	writeJSON(w, http.StatusAccepted, tailgateCallResponse{Ref: resp.Ref, RingTimeout: resp.RingTimeout})
}

func eventLabel(ev *tailgate.EventView) string {
	if ev == nil {
		return "the event"
	}
	if ev.Short != "" {
		return ev.Short
	}
	return ev.Name
}

// writeDialError maps a failed dial to the copy the browser shows
// (02-ui.md §2.5). Tailgate's own sentence is used where Nymeria has no
// better one.
func (s *Server) writeDialError(w http.ResponseWriter, from, ref string, err error) {
	var ae *tailgate.APIError
	switch {
	case errors.Is(err, tailgate.ErrLinkRemoved):
		// A signed 410: Tailgate removed the link and Nymeria forgot it.
		writeTailgateError(w, http.StatusConflict, "unlinked", copyLinkRemoved)
	case errors.Is(err, tailgate.ErrUnlinked):
		// An unsigned 410: a warning only, the link is kept.
		writeTailgateError(w, http.StatusServiceUnavailable, "revoked", copyRevoked)
	case errors.As(err, &ae):
		s.writeDialAPIError(w, from, ae)
	case errors.Is(err, tailgate.ErrNotLinked):
		writeTailgateError(w, http.StatusConflict, "unlinked", "Tailgate isn't linked to Nymeria.")
	case errors.Is(err, tailgate.ErrPinMismatch):
		writeTailgateError(w, http.StatusServiceUnavailable, "cert_changed", copyCertChanged)
	case isTimeout(err):
		// The request may have reached Tailgate: its progress, if any, still
		// reaches the dialler (the service keeps tracking the ref), and the
		// browser keeps following that ref.
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": copyDialUnknown, "code": "dial_unknown", "ref": ref})
	default:
		log.Printf("[server] tailgate dial: %v", err)
		writeTailgateError(w, http.StatusServiceUnavailable, "link_down", copyLinkDown)
	}
}

func (s *Server) writeDialAPIError(w http.ResponseWriter, from string, ae *tailgate.APIError) {
	msg := strings.TrimSpace(ae.Message)
	switch ae.Status {
	case http.StatusBadRequest:
		code := "bad_request"
		switch ae.Field {
		case "from":
			code = "bad_from"
		case "to":
			code = "bad_to"
		}
		if msg == "" {
			msg = "Tailgate refused the call request."
		}
		writeTailgateError(w, http.StatusBadRequest, code, msg)
	case http.StatusForbidden:
		writeTailgateError(w, http.StatusForbidden, "scope", copyScope)
	case http.StatusConflict:
		writeTailgateError(w, http.StatusConflict, "busy", fmt.Sprintf("Your phone %s is on another call.", from))
	case http.StatusUnprocessableEntity:
		writeTailgateError(w, http.StatusUnprocessableEntity, "unreachable_phone", fmt.Sprintf("Can't reach %s right now: is it switched on?", from))
	case http.StatusTooManyRequests:
		// Tailgate says which 429 it is (apps.md §8.1 at ca66b76): field
		// "ref" (this request is still being answered), field "from" (a
		// dial from that phone, by any app, is still in progress), or no
		// field (the per-link dial rate, or the link's request rate).
		switch ae.Field {
		case "ref":
			writeTailgateError(w, http.StatusTooManyRequests, "ref_pending", copyRefPending)
			return
		case "from":
			writeTailgateError(w, http.StatusTooManyRequests, "from_in_flight",
				fmt.Sprintf("A call from your phone %s is still in progress: try again when it ends.", from))
			return
		}
		secs := int(math.Ceil(ae.RetryAfter.Seconds()))
		if secs < 1 {
			secs = 60
		}
		writeTailgateError(w, http.StatusTooManyRequests, "rate_limited",
			fmt.Sprintf("Too many calls from Nymeria in a minute: wait %d s.", secs))
	case http.StatusServiceUnavailable:
		writeTailgateError(w, http.StatusServiceUnavailable, "pbx_down", copyPBXDown)
	default:
		if ae.Status >= 500 {
			if msg == "" {
				msg = copyDialFailed
			}
			writeTailgateError(w, http.StatusBadGateway, "dial_failed", msg)
			return
		}
		log.Printf("[server] tailgate dial: %d %s", ae.Status, msg)
		writeTailgateError(w, http.StatusServiceUnavailable, "link_down", copyLinkDown)
	}
}

// isTimeout reports a timeout whose dial request may have reached Tailgate.
// A timeout while still connecting is not one: nothing was sent, so
// Tailgate cannot ring and the link is simply down.
func isTimeout(err error) bool {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// --- My phone (GET|PUT /api/users/me/phone) ---

// myPhoneView is the signed-in operator's own Tailgate phone. Sessions live
// in memory, so it is kept by call sign; without one it can't be kept.
type myPhoneView struct {
	Callsign    string  `json:"callsign"`
	Extension   *string `json:"extension"`
	CanRemember bool    `json:"canRemember"`
}

var extensionRe = regexp.MustCompile(`^[0-9]{1,16}$`)

func (s *Server) myPhone(u *session.User) (myPhoneView, error) {
	v := myPhoneView{Callsign: sessionCallsign(u)}
	v.CanRemember = v.Callsign != ""
	if !v.CanRemember {
		return v, nil
	}
	p, err := s.store.LoadTailgateMyPhone(v.Callsign)
	if err != nil {
		return v, err
	}
	if p != nil && p.Extension != "" {
		ext := p.Extension
		v.Extension = &ext
	}
	return v, nil
}

// handleGetMyPhone is GET /api/users/me/phone (Operator+).
func (s *Server) handleGetMyPhone(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	v, err := s.myPhone(u)
	if err != nil {
		log.Printf("[server] load my phone: %v", err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't read your phone.")
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// handlePutMyPhone is PUT /api/users/me/phone {extension} (Operator+):
// remember the phone for the user's call sign; "" or null forgets it.
func (s *Server) handlePutMyPhone(w http.ResponseWriter, r *http.Request) {
	u, _ := UserFromContext(r.Context())
	var req struct {
		Extension *string `json:"extension"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil {
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "Send the phone number to remember.")
		return
	}
	call := sessionCallsign(u)
	if call == "" {
		writeTailgateError(w, http.StatusUnprocessableEntity, "no_callsign", copyNoCallsign)
		return
	}
	ext := ""
	if req.Extension != nil {
		ext = strings.TrimSpace(*req.Extension)
	}
	var err error
	switch {
	case ext == "":
		err = s.store.DeleteTailgateMyPhone(call)
	case !extensionRe.MatchString(ext):
		writeTailgateError(w, http.StatusBadRequest, "bad_request", "A phone number is digits only, like 2101.")
		return
	default:
		err = s.store.SaveTailgateMyPhone(store.TailgateMyPhone{Callsign: call, Extension: ext, UpdatedAt: time.Now().UTC()})
	}
	if err != nil {
		log.Printf("[server] save my phone: %v", err)
		writeTailgateError(w, http.StatusInternalServerError, "internal", "Couldn't save your phone.")
		return
	}
	s.handleGetMyPhone(w, r)
}
