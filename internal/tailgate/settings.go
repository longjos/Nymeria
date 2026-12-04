package tailgate

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// Admin settings for the app link (#123, #124): look up a Tailgate and
// show the preview, confirm the pairing, check the link, flip Nymeria's
// plain-HTTP switch, and forget the link. Every error leaves here as a
// *SettingsError carrying the exact copy the admin reads (02-ui.md §2.1).
// Nothing here ever returns or logs the link key, K, the code or the
// identity seed.

// previewTTL is how long a preview stays confirmable. Tailgate keeps a
// hello session 2 minutes; Nymeria gives up a little earlier (C4).
const previewTTL = 110 * time.Second

// maxPreviews bounds the previews kept at once; the oldest goes first.
const maxPreviews = 4

// Copy shown to the admin.
const (
	copyCodeExpired   = "That code has expired or was used. Show a new one in Tailgate → Connections → Apps."
	copyOldTailgate   = "This Tailgate can't link apps yet (no `apps` in /.well-known/tailgate)."
	copyBadCode       = "The code is 12 digits."
	copyBadAddress    = "That isn't an address: use a host name or IP, optionally with :port."
	copyPairingFailed = "Tailgate's answer didn't check out, so nothing was stored. Look it up again."
	copyTooLarge      = "Tailgate refused the request as too large."
	copyRevoked       = "Tailgate doesn't know this link any more."
	// copyLinkRemoved: a signed 410 (apps.md §5.3 at ca66b76) is authentic,
	// so Nymeria forgot its side.
	copyLinkRemoved = "Tailgate removed this link, so Nymeria forgot it. Pair again to use Tailgate."
	copyNotLinked   = "Nymeria isn't linked to a Tailgate."
	copyBadAnswer   = "Tailgate's answer didn't check out, so Nymeria ignored it."
	// CopyPlainRefused is the notice when Nymeria allows plain HTTP but
	// Tailgate keeps the link encrypted (#124).
	CopyPlainRefused = "Tailgate keeps this link encrypted. Ask its admin to allow plain HTTP, or stay encrypted."
)

// SettingsError is a settings failure ready to show: Status is the HTTP
// status Nymeria answers, Code the machine code the browser branches on,
// Message the copy, Field the form field it belongs under ("" for none).
type SettingsError struct {
	Status  int
	Code    string
	Message string
	Field   string
	Err     error
}

func (e *SettingsError) Error() string { return e.Message }
func (e *SettingsError) Unwrap() error { return e.Err }

func settingsErr(status int, code, msg, field string, cause error) *SettingsError {
	return &SettingsError{Status: status, Code: code, Message: msg, Field: field, Err: cause}
}

var reTriesLeft = regexp.MustCompile(`(\d+) tr(?:y|ies) left`)

// codeTriesLeft is a wrong-code answer's tries left: its tries_left
// (apps.md §3.3 at ca66b76), else read from the sentence (older Tailgate).
func codeTriesLeft(ae *APIError) (int, bool) {
	if ae.TriesLeft != nil && *ae.TriesLeft >= 0 {
		return *ae.TriesLeft, true
	}
	return triesLeft(ae.Message)
}

// triesLeft reads the tries count from Tailgate's wrong-code sentence (the
// fallback for a Tailgate older than ca66b76, which sends no tries_left).
func triesLeft(msg string) (int, bool) {
	m := reTriesLeft.FindStringSubmatch(msg)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	return n, true
}

func retryCopy(prefix string, d time.Duration) string {
	if d <= 0 {
		return prefix + "try again shortly."
	}
	secs := int((d + time.Second - 1) / time.Second)
	return fmt.Sprintf("%stry again in %d s.", prefix, secs)
}

// pairingError maps a discovery, hello or confirm failure to copy. addr
// is host:port as Nymeria tried it.
func pairingError(err error, addr string) *SettingsError {
	var se *SettingsError
	if errors.As(err, &se) {
		return se
	}
	var ae *APIError
	isAPI := errors.As(err, &ae)
	switch {
	case errors.Is(err, ErrBadCode):
		return settingsErr(http.StatusBadRequest, "bad_code", copyBadCode, "code", err)
	case errors.Is(err, ErrCodeClosed):
		return settingsErr(http.StatusUnprocessableEntity, "code_expired", copyCodeExpired, "code", err)
	case isAPI && ae.Status == http.StatusBadRequest && ae.Field == "code":
		n, ok := codeTriesLeft(ae)
		switch {
		case ok && n == 0:
			// Used up: Tailgate closed the code.
			return settingsErr(http.StatusUnprocessableEntity, "code_expired", copyCodeExpired, "code", err)
		case ok && n == 1:
			return settingsErr(http.StatusUnprocessableEntity, "wrong_code", "Wrong code (1 try left). Ask for a new one if it keeps failing.", "code", err)
		case ok && n > 1:
			return settingsErr(http.StatusUnprocessableEntity, "wrong_code", fmt.Sprintf("Wrong code (%d tries left). Ask for a new one if it keeps failing.", n), "code", err)
		case strings.Contains(strings.ToLower(ae.Message), "used up"):
			return settingsErr(http.StatusUnprocessableEntity, "code_expired", copyCodeExpired, "code", err)
		}
		return settingsErr(http.StatusUnprocessableEntity, "wrong_code", "Wrong code. Ask for a new one if it keeps failing.", "code", err)
	case isAPI && ae.Status == http.StatusBadRequest && ae.Field == "facts":
		return settingsErr(http.StatusUnprocessableEntity, "bad_facts", ae.Message, "", err)
	case isAPI && ae.Status == http.StatusConflict:
		return settingsErr(http.StatusConflict, "apps_full", ae.Message, "", err)
	case isAPI && ae.Status == http.StatusTooManyRequests:
		return settingsErr(http.StatusTooManyRequests, "rate_limited", retryCopy("Too many pairing attempts: ", ae.RetryAfter), "", err)
	case errors.Is(err, ErrRequestTooLarge):
		return settingsErr(http.StatusBadGateway, "too_large", copyTooLarge, "", err)
	case errors.Is(err, ErrUnreachable):
		return settingsErr(http.StatusBadGateway, "unreachable", "Can't reach "+addr+".", "address", err)
	case errors.Is(err, ErrOldTailgate):
		return settingsErr(http.StatusUnprocessableEntity, "old_tailgate", copyOldTailgate, "address", err)
	case isAPI && ae.Status >= http.StatusInternalServerError:
		// Tailgate failed, it didn't refuse: the look-up is still good
		// (retryableConfirm keeps it), so the admin presses Pair again.
		if ae.Message == "" {
			return settingsErr(http.StatusBadGateway, "tailgate_error", "Tailgate had a problem. Try again.", "", err)
		}
		return settingsErr(http.StatusBadGateway, "tailgate_error", "Tailgate had a problem: "+strings.TrimRight(ae.Message, ". ")+". Try again.", "", err)
	case isAPI:
		return settingsErr(http.StatusBadGateway, "pairing_failed", "Tailgate refused the pairing: "+ae.Message, "", err)
	}
	return settingsErr(http.StatusBadGateway, "pairing_failed", copyPairingFailed, "", err)
}

func upperName(l *store.TailgateLink) string {
	if l == nil || l.Name == "" {
		return "TAILGATE"
	}
	return strings.ToUpper(l.Name)
}

func certChangedCopy(l *store.TailgateLink) string {
	var pin []byte
	if l != nil {
		pin = l.TLSPin
	}
	return fmt.Sprintf("%s's certificate changed (was %s). Nymeria stopped using the link. Pair again if you expected that.", upperName(l), PinDisplay(pin))
}

// linkAddr is host:port of the port the link uses now.
func linkAddr(l *store.TailgateLink) string {
	port := l.AppTLSPort
	if UsesPlain(l) {
		port = l.APIPort
	}
	return net.JoinHostPort(l.Host, strconv.Itoa(port))
}

// linkError maps a failure of a signed request on the stored link (check,
// transport) to copy.
func linkError(err error, l *store.TailgateLink) *SettingsError {
	var se *SettingsError
	if errors.As(err, &se) {
		return se
	}
	var ae *APIError
	isAPI := errors.As(err, &ae)
	switch {
	case errors.Is(err, ErrNotLinked) || l == nil:
		return settingsErr(http.StatusConflict, "not_linked", copyNotLinked, "", err)
	case errors.Is(err, ErrPinMismatch):
		return settingsErr(http.StatusConflict, "cert_changed", certChangedCopy(l), "", err)
	case errors.Is(err, ErrEncryptedOnly):
		return settingsErr(http.StatusConflict, "encrypted_only", CopyPlainRefused, "", err)
	case errors.Is(err, ErrLinkRemoved):
		return settingsErr(http.StatusGone, "removed", copyLinkRemoved, "", err)
	case errors.Is(err, ErrUnlinked):
		return settingsErr(http.StatusGone, "unlinked", copyRevoked, "", err)
	case errors.Is(err, ErrUnreachable):
		return settingsErr(http.StatusBadGateway, "unreachable", "Can't reach "+linkAddr(l)+".", "", err)
	case isAPI && ae.Status == http.StatusTooManyRequests:
		return settingsErr(http.StatusTooManyRequests, "rate_limited", retryCopy("Tailgate asked Nymeria to slow down: ", ae.RetryAfter), "", err)
	case isAPI && ae.Status == http.StatusForbidden && ae.Field == "scopes":
		return settingsErr(http.StatusBadGateway, "scope", ae.Message, "", err)
	case errors.Is(err, ErrRequestTooLarge):
		return settingsErr(http.StatusBadGateway, "too_large", copyTooLarge, "", err)
	case errors.Is(err, ErrBadResponseMAC):
		return settingsErr(http.StatusBadGateway, "bad_answer", copyBadAnswer, "", err)
	case isAPI && ae.Message != "":
		return settingsErr(http.StatusBadGateway, "tailgate_error", "Tailgate answered: "+ae.Message, "", err)
	}
	return settingsErr(http.StatusBadGateway, "tailgate_error", "Tailgate couldn't be asked: try again.", "", err)
}

// KeyChanged warns that a looked-up Tailgate has a different node key from
// the stored link's.
type KeyChanged struct {
	Was     string `json:"was"` // the stored key's fingerprint
	Message string `json:"message"`
}

// keyChanged warns only when the looked-up node is plausibly the stored
// one (same name or same address); a different Tailgate is a replacement,
// not a key change (see replacesName).
func keyChanged(old *store.TailgateLink, name, addr string, newPub []byte) *KeyChanged {
	if old == nil || len(old.PeerIDPub) == 0 || bytes.Equal(old.PeerIDPub, newPub) || !sameNode(old, name, addr) {
		return nil
	}
	was := Fingerprint(old.PeerIDPub)
	return &KeyChanged{Was: was, Message: fmt.Sprintf("%s has a new key (was %s). Pair again only if you expected that.", upperName(old), was)}
}

func sameNode(old *store.TailgateLink, name, addr string) bool {
	return strings.EqualFold(old.Name, name) || (old.Address != "" && old.Address == addr)
}

// replacesName is the stored link's name when the looked-up Tailgate is a
// different node: confirming replaces that link.
func replacesName(old *store.TailgateLink, name, addr string, newPub []byte) string {
	if old == nil || bytes.Equal(old.PeerIDPub, newPub) || sameNode(old, name, addr) {
		return ""
	}
	return old.Name
}

// PreviewRequest is what the admin typed: Tailgate's address, the code, and
// whether Nymeria allows plain HTTP (committed in round 1, C2).
type PreviewRequest struct {
	Address  string `json:"address"`
	Code     string `json:"code"`
	UsePlain bool   `json:"usePlain"`
}

// PeerView is the looked-up Tailgate in a preview.
type PeerView struct {
	Name        string `json:"name"`
	Prefix      string `json:"prefix"`
	Version     string `json:"version"`
	Fingerprint string `json:"fingerprint"`
	CertPin     string `json:"certPin"`
}

// PreviewTransport is how the link would run.
type PreviewTransport struct {
	Encrypted       bool `json:"encrypted"`
	PeerAllowsPlain bool `json:"peerAllowsPlain"`
	UsePlain        bool `json:"usePlain"`
}

// PreviewView is round 1's result for the admin to compare the check
// number against Tailgate's screen.
type PreviewView struct {
	PreviewID   string           `json:"previewId"`
	ExpiresAt   time.Time        `json:"expiresAt"`
	CheckNumber string           `json:"checkNumber"` // "849 423"
	Peer        PeerView         `json:"peer"`
	Scopes      []string         `json:"scopes"`
	Transport   PreviewTransport `json:"transport"`
	KeyChanged  *KeyChanged      `json:"keyChanged,omitempty"`
	// Replaces names the currently linked Tailgate when this is a different
	// one: confirming replaces that link (and tells it, best effort).
	Replaces string `json:"replaces,omitempty"`
}

// SettingsTransport is the link's transport as the settings show it.
type SettingsTransport struct {
	Encrypted       bool   `json:"encrypted"`
	CertPin         string `json:"certPin"`
	UsePlain        bool   `json:"usePlain"`        // Nymeria's switch
	PeerAllowsPlain bool   `json:"peerAllowsPlain"` // Tailgate's switch
	Notice          string `json:"notice"`
}

// SettingsView is GET /api/settings/tailgate. No key material.
type SettingsView struct {
	Linked      bool              `json:"linked"`
	Name        string            `json:"name"`
	Address     string            `json:"address"`
	BaseURL     string            `json:"baseUrl"`
	Fingerprint string            `json:"fingerprint"`
	Scopes      []string          `json:"scopes"`
	CheckNumber string            `json:"checkNumber"`
	PairedAt    *time.Time        `json:"pairedAt"`
	PairedBy    string            `json:"pairedBy"`
	Transport   SettingsTransport `json:"transport"`
	Link        LinkView          `json:"link"`
	Event       *EventView        `json:"event"`
	Warning     string            `json:"warning"`
}

type preview struct {
	pd      *Pending
	address string // host:port as looked up
	host    string
	webPort int    // discovery web_port (0: not said)
	webPath string // discovery web_path ("": not said)
	expires time.Time
	created time.Time
}

func newPreviewID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// purgePreviewsLocked drops (and wipes) expired previews. s.mu held.
func (s *Service) purgePreviewsLocked(now time.Time) {
	for id, p := range s.previews {
		if !now.Before(p.expires) {
			p.pd.Wipe()
			delete(s.previews, id)
		}
	}
}

// installName is facts_A.name: printable ASCII only (apps.md §8.1 at
// ca66b76), so anything else falls back to "NYMERIA".
func (s *Service) installName() string {
	if printableASCII(s.cfg.InstallName, 1, 32) {
		return s.cfg.InstallName
	}
	return "NYMERIA"
}

func (s *Service) pairer(usePlain bool) (*Pairer, error) {
	id, err := LoadOrCreateIdentity(s.cfg.Store)
	if err != nil {
		return nil, err
	}
	version := s.cfg.Version
	if !printableASCII(version, 0, 32) {
		version = ""
	}
	return &Pairer{
		HTTP:       PlainHTTPClient(s.cfg.HTTPTimeout),
		Timeout:    s.cfg.HTTPTimeout,
		Identity:   id,
		Name:       s.installName(),
		Version:    version,
		AllowPlain: usePlain,
	}, nil
}

// Preview looks Tailgate up (discovery, then pairing round 1) and keeps the
// pending pairing for ConfirmPreview. Nothing is stored.
func (s *Service) Preview(ctx context.Context, req PreviewRequest) (*PreviewView, error) {
	host, port, err := ParseAddress(req.Address)
	if err != nil {
		return nil, settingsErr(http.StatusBadRequest, "bad_address", copyBadAddress, "address", err)
	}
	if _, err := NormalizeCode(req.Code); err != nil {
		return nil, pairingError(err, "")
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	disc, err := Discover(ctx, PlainHTTPClient(s.cfg.HTTPTimeout), host, port)
	if err != nil {
		return nil, pairingError(err, addr)
	}
	p, err := s.pairer(req.UsePlain)
	if err != nil {
		log.Printf("tailgate: app identity: %v", err)
		return nil, settingsErr(http.StatusInternalServerError, "internal", "Nymeria couldn't load its app identity.", "", err)
	}
	pd, err := p.Hello(ctx, APIBaseURL(host, port), req.Code)
	if err != nil {
		return nil, pairingError(err, addr)
	}
	id, err := newPreviewID()
	if err != nil {
		pd.Wipe()
		return nil, settingsErr(http.StatusInternalServerError, "internal", "Nymeria couldn't start the pairing.", "", err)
	}
	now := s.cfg.Clock()
	pv := &preview{pd: pd, address: addr, host: host, webPort: disc.WebPort, webPath: disc.WebPath, expires: now.Add(previewTTL), created: now}

	s.mu.Lock()
	s.purgePreviewsLocked(now)
	kept := s.addPreviewLocked(id, pv)
	stored := s.link
	s.mu.Unlock()
	if !kept {
		return nil, settingsErr(http.StatusServiceUnavailable, "internal", "Nymeria is shutting down.", "", nil)
	}

	plain := pd.Facts.AllowPlain && pd.AppAllowsPlain()
	return &PreviewView{
		PreviewID:   id,
		ExpiresAt:   pv.expires,
		CheckNumber: CheckDisplay(pd.CheckNumber),
		Peer: PeerView{Name: pd.Facts.Name, Prefix: pd.Facts.Prefix, Version: pd.Facts.Version,
			Fingerprint: pd.Fingerprint(), CertPin: pd.PinDisplay()},
		Scopes:     append([]string{}, pd.Facts.Scopes...),
		Transport:  PreviewTransport{Encrypted: !plain, PeerAllowsPlain: pd.Facts.AllowPlain, UsePlain: pd.AppAllowsPlain()},
		KeyChanged: keyChanged(stored, pd.Facts.Name, addr, pd.Facts.PeerIDPub),
		Replaces:   replacesName(stored, pd.Facts.Name, addr, pd.Facts.PeerIDPub),
	}, nil
}

// addPreviewLocked keeps a preview, evicting the oldest at the cap. After
// Stop it wipes the preview instead and reports false. s.mu held.
func (s *Service) addPreviewLocked(id string, pv *preview) bool {
	if s.stopped {
		pv.pd.Wipe()
		return false
	}
	for len(s.previews) >= maxPreviews {
		oldest := ""
		for k, v := range s.previews {
			if oldest == "" || v.created.Before(s.previews[oldest].created) {
				oldest = k
			}
		}
		s.previews[oldest].pd.Wipe()
		delete(s.previews, oldest)
	}
	s.previews[id] = pv
	return true
}

// ConfirmPreview runs pairing round 2 for a preview, stores the link
// (replacing any earlier one) and starts using it. A preview is used once:
// after any answer Tailgate acted on it is gone; after a failure Tailgate
// did not act on (unreachable, rate limited) it can be confirmed again.
func (s *Service) ConfirmPreview(ctx context.Context, id, pairedBy string) (SettingsView, error) {
	now := s.cfg.Clock()
	s.mu.Lock()
	s.purgePreviewsLocked(now)
	pv := s.previews[id]
	delete(s.previews, id)
	s.mu.Unlock()
	if pv == nil {
		return SettingsView{}, settingsErr(http.StatusUnprocessableEntity, "code_expired", copyCodeExpired, "code", nil)
	}
	paired, err := pv.pd.Confirm(ctx)
	if err != nil {
		if retryableConfirm(err) {
			s.mu.Lock()
			s.addPreviewLocked(id, pv)
			s.mu.Unlock()
		} else {
			pv.pd.Wipe()
		}
		return SettingsView{}, pairingError(err, pv.address)
	}
	l := paired.Link(pv.address, pv.host, pairedBy, now)
	l.WebPort, l.WebPath = pv.webPort, pv.webPath // BoardURL checks them
	wipe(paired.LinkKey)
	oldClient, oldLink := s.current()
	err = s.cfg.Store.CreateTailgateLink(l)
	newPub := l.PeerIDPub
	wipe(l.LinkKey)
	if err != nil {
		log.Printf("tailgate: save link: %v", err)
		return SettingsView{}, settingsErr(http.StatusInternalServerError, "internal", "Nymeria couldn't save the link.", "", err)
	}
	s.restart()
	if oldClient != nil && oldLink != nil && !bytes.Equal(oldLink.PeerIDPub, newPub) {
		s.unlinkReplaced(oldClient, oldLink.Name)
	}
	return s.Settings(), nil
}

// unlinkReplaced tells a Tailgate whose link was replaced by pairing
// another one (best effort, in the background, bounded by HTTPTimeout) so
// it doesn't keep a dead app link in one of its slots.
func (s *Service) unlinkReplaced(c *Client, name string) {
	s.mu.Lock()
	root := s.root
	if s.stopped || root == nil {
		s.mu.Unlock()
		return
	}
	s.wg.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		ctx, cancel := context.WithTimeout(root, s.cfg.HTTPTimeout)
		defer cancel()
		if err := c.Unlink(ctx, "replaced in Nymeria"); err != nil {
			log.Printf("tailgate: unlink replaced link to %s not confirmed: %v", name, err)
		}
	}()
}

// restart drops in-flight dial refs, empties the mirror and runs the
// stored link afresh (new pairing, or a cleared stop).
func (s *Service) restart() {
	s.stopLoop()
	s.mu.Lock()
	s.refs = map[string]DialRef{}
	s.mu.Unlock()
	l, err := s.cfg.Store.LoadTailgateLink()
	if err != nil {
		log.Printf("tailgate: load link: %v", err)
	}
	s.mirror.SetLinkInfo(LinkInfoFromStore(l))
	s.mirror.Reset()
	if err := s.Reload(); err != nil {
		log.Printf("tailgate: reload: %v", err)
	}
}

// Settings is the settings view: the stored link merged with the live
// link state.
func (s *Service) Settings() SettingsView {
	st := s.mirror.State()
	s.mu.Lock()
	l := s.link
	var cp store.TailgateLink
	if l != nil {
		cp = *l
	}
	s.mu.Unlock()
	v := SettingsView{Scopes: []string{}, Link: st.Link, Event: st.Event}
	if l == nil {
		v.Link = LinkView{State: LinkUnlinked, Scopes: []string{}}
		v.Event = nil
		if s.linkRemoved() {
			v.Warning = copyLinkRemoved
		}
		return v
	}
	paired := cp.PairedAt
	v.Linked = true
	v.Name = cp.Name
	v.Address = cp.Address
	v.BaseURL = BaseURL(&cp)
	v.Fingerprint = Fingerprint(cp.PeerIDPub)
	v.Scopes = append([]string{}, st.Link.Scopes...)
	v.CheckNumber = CheckDisplay(cp.CheckNumber)
	v.PairedAt = &paired
	v.PairedBy = cp.PairedBy
	v.Transport = SettingsTransport{
		Encrypted:       st.Link.Encrypted,
		CertPin:         PinDisplay(cp.TLSPin),
		UsePlain:        cp.AppAllowsPlain,
		PeerAllowsPlain: cp.HostAllowsPlain,
	}
	if cp.AppAllowsPlain && !cp.HostAllowsPlain {
		v.Transport.Notice = CopyPlainRefused
	}
	switch {
	case st.Link.State == LinkRevoked:
		v.Warning = copyRevoked
	case st.Link.State == LinkStopped && st.Link.StopReason == StopCertChanged:
		v.Warning = certChangedCopy(&cp)
	}
	return v
}

func (s *Service) current() (*Client, *store.TailgateLink) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == nil {
		return s.client, nil
	}
	cp := *s.link
	return s.client, &cp
}

// Check is "Check now": one signed snapshot request, timed. A link stopped
// for a changed certificate starts again when the pin matches; a link
// that isn't streaming reconnects at once.
func (s *Service) Check(ctx context.Context) (LinkView, error) {
	c, l := s.current()
	if l == nil || c == nil {
		return LinkView{}, linkError(ErrNotLinked, l)
	}
	start := time.Now()
	_, err := c.Snapshot(ctx)
	if err != nil {
		s.noteClientErr(err)
		return LinkView{}, linkError(err, l)
	}
	rtt := int((time.Since(start) + time.Millisecond - 1) / time.Millisecond)
	s.mirror.SetRTT(max(rtt, 1))
	switch {
	case l.StopReason != "":
		if err := s.cfg.Store.SetTailgateLinkStopReason(""); err != nil {
			log.Printf("tailgate: clear stop reason: %v", err)
		}
		s.restart()
		s.mirror.SetRTT(max(rtt, 1))
	case s.mirror.State().Link.State != LinkOK:
		if err := s.Reload(); err != nil {
			log.Printf("tailgate: reload: %v", err)
		}
	}
	return s.mirror.State().Link, nil
}

// SetUsePlain is Nymeria's plain-HTTP switch for the stored link (signed
// POST /app/transport). When Tailgate keeps the link encrypted the view
// carries the notice; that is not an error.
func (s *Service) SetUsePlain(ctx context.Context, usePlain bool) (SettingsView, error) {
	c, l := s.current()
	if l == nil || c == nil {
		return SettingsView{}, linkError(ErrNotLinked, l)
	}
	if _, err := s.SetTransport(ctx, usePlain); err != nil {
		return SettingsView{}, linkError(err, l)
	}
	return s.Settings(), nil
}

// Forget unlinks: Tailgate is told (best effort, bounded by ctx and
// HTTPTimeout), and Nymeria's side is deleted whatever the answer. told
// reports whether Tailgate confirmed. Not being linked is not an error.
func (s *Service) Forget(ctx context.Context) (told bool, v SettingsView, err error) {
	remote, err := s.Unlink(ctx, "removed in Nymeria")
	switch {
	case errors.Is(err, ErrNotLinked):
		return false, s.Settings(), nil
	case err != nil:
		log.Printf("tailgate: forget link: %v", err)
		return false, s.Settings(), settingsErr(http.StatusInternalServerError, "internal", "Nymeria couldn't delete the link.", "", err)
	}
	if remote != nil {
		log.Printf("tailgate: unlink not confirmed by Tailgate (forgotten anyway): %v", remote)
	}
	return remote == nil, s.Settings(), nil
}
