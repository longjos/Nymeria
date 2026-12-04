package tailgate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// The signed client (apps.md §5–§9). Every request reserves a fresh seq in
// the store before it is sent, carries the Tailgate-App header and must
// come back with a Tailgate-App-Resp MAC over the exact answer; only an
// unsigned 401, 410, 413 or 429 is believed without one (an unsigned 410
// only ever sets a warning; a signed 410 that verifies means the link is
// gone, ErrLinkRemoved). The link key never leaves this file except into
// HMACs.

// answerReadLimit caps any signed answer (apps.md §1).
const answerReadLimit = 1 << 20

// API paths.
const (
	pathSnapshot  = "/api/v1/app/snapshot"
	pathStream    = "/api/v1/app/stream"
	pathDial      = "/api/v1/app/dial"
	pathTransport = "/api/v1/app/transport"
	pathUnlink    = "/api/v1/app/unlink"
)

// encryptedOnlyCopy is what Nymeria shows when Tailgate refuses plain HTTP
// and the move to TLS did not help.
const encryptedOnlyCopy = "Tailgate keeps this link encrypted."

// ClientStore is the part of store.Store the client needs: the persisted
// seq and the link's transport flags.
type ClientStore interface {
	NextTailgateSeq() (int64, error)
	RaiseTailgateSeq(atLeast int64) error
	UpdateTailgateLinkFlags(scopes []string, hostAllowsPlain, appAllowsPlain bool) error
}

// Client speaks the signed tailgate-app-v1 routes for one stored link.
// Safe for concurrent use.
type Client struct {
	// Timeout bounds each short request (not the stream). Default 10 s.
	Timeout time.Duration

	st    ClientStore
	idPub []byte
	hc    *http.Client

	mu        sync.Mutex
	host      string
	apiPort   int
	tlsPort   int
	linkKey   []byte
	scopes    []string
	hostPlain bool
	appPlain  bool
	onFlags   func(scopes []string, hostAllowsPlain, appAllowsPlain bool)
}

// NewClient builds a client for the stored link. idPriv is the app
// identity (its public half names the link); hc is the pinned client from
// NewHTTPClient(link.TLSPin, …).
func NewClient(link *store.TailgateLink, idPriv ed25519.PrivateKey, st ClientStore, hc *http.Client) *Client {
	c := &Client{
		Timeout: 10 * time.Second,
		st:      st,
		hc:      hc,
		host:    link.Host, apiPort: link.APIPort, tlsPort: link.AppTLSPort,
		linkKey:   append([]byte{}, link.LinkKey...),
		scopes:    append([]string{}, link.Scopes...),
		hostPlain: link.HostAllowsPlain, appPlain: link.AppAllowsPlain,
	}
	if len(idPriv) == ed25519.PrivateKeySize {
		c.idPub = append([]byte{}, idPriv.Public().(ed25519.PublicKey)...)
	}
	return c
}

// OnFlags is told when the client itself changes the stored flags (a 426
// moved it to TLS, or SetTransport answered).
func (c *Client) OnFlags(f func(scopes []string, hostAllowsPlain, appAllowsPlain bool)) {
	c.mu.Lock()
	c.onFlags = f
	c.mu.Unlock()
}

// SetFlags updates the transport flags (Tailgate's link frame said so).
func (c *Client) SetFlags(scopes []string, hostAllowsPlain, appAllowsPlain bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.scopes = append([]string{}, scopes...)
	c.hostPlain, c.appPlain = hostAllowsPlain, appAllowsPlain
}

// Plain reports whether requests go over plain HTTP (both sides allow it).
func (c *Client) Plain() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hostPlain && c.appPlain
}

func (c *Client) key() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.linkKey
}

// baseURL is the base URL for one request and whether it is the plain
// port, read together under one lock so a concurrent flag change (a link
// frame, a 426, SetTransport) cannot split them.
func (c *Client) baseURL(forceTLS bool) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := &store.TailgateLink{Host: c.host, APIPort: c.apiPort, AppTLSPort: c.tlsPort, HostAllowsPlain: c.hostPlain, AppAllowsPlain: c.appPlain}
	if forceTLS {
		return TLSBaseURL(l), false
	}
	return BaseURL(l), UsesPlain(l)
}

// moveToTLS follows a signed 426: the link is not plain on both sides, so
// Nymeria uses the TLS port from now on. The 426 says which switch is off
// (apps.md §4 at ca66b76) and both are stored as Tailgate has them; an
// older Tailgate's 426 without them means Tailgate's own switch is off.
func (c *Client) moveToTLS(e *APIError) {
	c.mu.Lock()
	host, app := false, c.appPlain
	if e.HostAllowsPlain != nil {
		host = *e.HostAllowsPlain
	}
	if e.AppAllowsPlain != nil {
		app = *e.AppAllowsPlain
	}
	if host && app {
		// The 426 contradicts itself (both on): believe the refusal.
		host = false
	}
	c.hostPlain, c.appPlain = host, app
	if e.AppTLSPort > 0 && e.AppTLSPort <= 65535 {
		c.tlsPort = e.AppTLSPort
	}
	scopes, fn := append([]string{}, c.scopes...), c.onFlags
	c.mu.Unlock()
	c.saveFlags(scopes, host, app, fn)
}

func (c *Client) saveFlags(scopes []string, host, app bool, fn func([]string, bool, bool)) {
	if err := c.st.UpdateTailgateLinkFlags(scopes, host, app); err != nil {
		// The in-memory switch still applies; the next hello re-persists.
		log.Printf("tailgate: save link flags: %v", err)
	}
	if fn != nil {
		fn(scopes, host, app)
	}
}

// sent is one signed request on the wire.
type sent struct {
	resp   *http.Response
	reqMAC []byte
	plain  bool
}

// send signs and sends one request. The seq is reserved (persisted) first,
// so a seq is never reused even if Nymeria dies mid-request.
func (c *Client) send(ctx context.Context, method, path string, body []byte, forceTLS bool) (*sent, error) {
	if len(c.idPub) != ed25519.PublicKeySize {
		return nil, errors.New("tailgate: no app identity")
	}
	if len(body) > maxBody {
		return nil, errors.New("tailgate: request body too large")
	}
	base, plain := c.baseURL(forceTLS)
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		return nil, fmt.Errorf("tailgate: %w", err)
	}
	seq, err := c.st.NextTailgateSeq()
	if err != nil {
		return nil, fmt.Errorf("tailgate: reserve seq: %w", err)
	}
	mac := RequestMAC(c.key(), method, req.URL.RequestURI(), seq, body)
	req.Header.Set(HeaderRequest, HeaderValue(c.idPub, seq, mac))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		if errors.Is(err, ErrPinMismatch) {
			return nil, fmt.Errorf("%w: %v", ErrPinMismatch, err)
		}
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err) // both: callers tell a timeout (outcome unknown) from a refusal
	}
	return &sent{resp: resp, reqMAC: mac, plain: plain}, nil
}

// exchange runs one logical request: send, verify, and the two automatic
// retries the contract asks for (a signed 409 stale seq → resync and retry
// once; a signed 426 on the plain port → move to TLS and retry once). With
// stream set, a verified 200 is returned with its body unread.
//
// Tailgate's ladder (apps.md §5.3, ca66b76): header 401 → unknown key 410
// → MAC 401 / body 413 / bad-signature 429 (all unsigned) → seq 409 stale
// (signed; a 410 instead, signed, when the link was removed meanwhile) →
// seq stored → transport 426 (signed; the seq is used up) → link rate 429
// → scope 403. Every resend goes through send, which
// reserves a fresh seq, so the TLS resend after a 426 never replays the
// seq the 426 consumed.
func (c *Client) exchange(ctx context.Context, method, path string, body []byte, stream, forceTLS bool) (*http.Response, []byte, []byte, error) {
	retriedSeq, retriedTLS := false, false
	for {
		s, err := c.send(ctx, method, path, body, forceTLS)
		if err != nil {
			return nil, nil, nil, err
		}
		resp := s.resp
		hdr := resp.Header.Get(HeaderResponse)
		if stream && resp.StatusCode == http.StatusOK {
			if err := VerifyResponse(c.key(), resp.StatusCode, s.reqMAC, nil, hdr); err != nil {
				resp.Body.Close()
				return nil, nil, nil, err
			}
			return resp, s.reqMAC, nil, nil
		}
		b, err := readLimited(resp.Body, answerReadLimit)
		resp.Body.Close()
		if err != nil {
			return nil, nil, nil, err
		}
		status := resp.StatusCode

		// Only 401, 410, 413 and 429 may come unsigned (Tailgate answers
		// them before or at the MAC check). Never act on anything else that
		// isn't signed, and let an unsigned 429 only make Nymeria wait
		// (capped).
		if hdr == "" && (status == http.StatusUnauthorized || status == http.StatusGone ||
			status == http.StatusRequestEntityTooLarge || status == http.StatusTooManyRequests) {
			e := decodeAPIError(resp, b)
			switch status {
			case http.StatusGone:
				e.kind = ErrUnlinked
			case http.StatusRequestEntityTooLarge:
				e.kind = ErrRequestTooLarge
			case http.StatusTooManyRequests:
				e.kind = ErrThrottled
				e.Message = ""
				e.RetryAfter = min(e.RetryAfter, MaxUnsignedRetryAfter)
			default:
				e.kind = ErrUnauthorized
			}
			return nil, nil, nil, e
		}
		if err := VerifyResponse(c.key(), status, s.reqMAC, b, hdr); err != nil {
			return nil, nil, nil, err
		}
		if status >= 200 && status < 300 {
			return resp, s.reqMAC, b, nil
		}
		e := decodeAPIError(resp, b)
		e.Signed = true
		switch status {
		case http.StatusConflict:
			// Only the seq rule's 409 is a stale seq; a dial's 409 names
			// field "from" (the phone is busy) and is never retried.
			if e.Field == "" && (e.Message == "stale seq" || e.SeqIn > 0) {
				if retriedSeq {
					return nil, nil, nil, e
				}
				retriedSeq = true
				if err := c.st.RaiseTailgateSeq(e.SeqIn); err != nil {
					return nil, nil, nil, fmt.Errorf("tailgate: resync seq: %w", err)
				}
				continue
			}
		case http.StatusUpgradeRequired:
			if s.plain && !retriedTLS {
				retriedTLS = true
				c.moveToTLS(e)
				forceTLS = true
				continue
			}
			e.kind = ErrEncryptedOnly
			e.Message = encryptedOnlyCopy
		case http.StatusGone:
			// Signed and verified: Tailgate removed the link while checking
			// the request (§5.3 row 4). Authentic, so the link is gone.
			e.kind = ErrLinkRemoved
		case http.StatusRequestEntityTooLarge:
			e.kind = ErrRequestTooLarge
		case http.StatusUnauthorized:
			e.kind = ErrUnauthorized
		case http.StatusTooManyRequests:
			e.kind = ErrThrottled
		}
		return nil, nil, nil, e
	}
}

func (c *Client) short(ctx context.Context) (context.Context, context.CancelFunc) {
	t := c.Timeout
	if t <= 0 {
		t = 10 * time.Second
	}
	return context.WithTimeout(ctx, t)
}

func (c *Client) call(ctx context.Context, method, path string, body []byte, forceTLS bool, out any) (int, error) {
	ctx, cancel := c.short(ctx)
	defer cancel()
	resp, _, b, err := c.exchange(ctx, method, path, body, false, forceTLS)
	if err != nil {
		return 0, err
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return resp.StatusCode, fmt.Errorf("tailgate: bad answer from %s: %w", path, err)
		}
	}
	return resp.StatusCode, nil
}

// Snapshot is GET /api/v1/app/snapshot (scope read).
func (c *Client) Snapshot(ctx context.Context) (*Snapshot, error) {
	var s Snapshot
	if _, err := c.call(ctx, http.MethodGet, pathSnapshot, nil, false, &s); err != nil {
		return nil, err
	}
	n := normalizeSnapshot(s)
	return &n, nil
}

// Dial is POST /api/v1/app/dial (scope dial): ring req.From, then the role
// req.To. Tailgate replays only an accepted (202) Ref, for 2 minutes:
// retrying an accepted Ref is safe (the first answer again, nothing
// dialled). A refused Ref is not kept, so sending it again dials for real;
// a repeat while the first is still being answered gets 429 (apps.md §8.1).
func (c *Client) Dial(ctx context.Context, req DialRequest) (*DialResponse, error) {
	body, err := marshalNoEscape(req)
	if err != nil {
		return nil, err
	}
	var out DialResponse
	if _, err := c.call(ctx, http.MethodPost, pathDial, body, false, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Unlink is POST /api/v1/app/unlink: Tailgate removes the link (204).
func (c *Client) Unlink(ctx context.Context, reason string) error {
	if !printableASCII(reason, 0, 200) {
		reason = "removed in Nymeria"
	}
	body, err := marshalNoEscape(UnlinkRequest{Reason: reason})
	if err != nil {
		return err
	}
	_, err = c.call(ctx, http.MethodPost, pathUnlink, body, false, nil)
	return err
}

// SetTransport is POST /api/v1/app/transport: Nymeria's own plain-HTTP
// switch. Turning plain on always goes over TLS (apps.md §9.2). The
// answer's flags are stored and applied.
func (c *Client) SetTransport(ctx context.Context, allowPlain bool) (*TransportResponse, error) {
	body, err := marshalNoEscape(TransportRequest{AllowPlain: allowPlain})
	if err != nil {
		return nil, err
	}
	var out TransportResponse
	if _, err := c.call(ctx, http.MethodPost, pathTransport, body, allowPlain, &out); err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.hostPlain, c.appPlain = out.HostAllowsPlain, out.AppAllowsPlain
	scopes, fn := append([]string{}, c.scopes...), c.onFlags
	c.mu.Unlock()
	c.saveFlags(scopes, out.HostAllowsPlain, out.AppAllowsPlain, fn)
	return &out, nil
}

// StreamConn is an open, verified stream: read SSE from Body; frame MACs
// use ReqMAC.
type StreamConn struct {
	Body   io.ReadCloser
	ReqMAC []byte
	Plain  bool
}

// StreamPing is the ?ping the client asks for: 1 s on TLS, 5 s on plain.
func StreamPing(plain bool) int {
	if plain {
		return 5
	}
	return 1
}

// OpenStream is GET /api/v1/app/stream?ping=N. The answer's header MAC is
// verified (over an empty body); frames are verified by the reader. ctx
// governs the whole stream.
func (c *Client) OpenStream(ctx context.Context, pingSec int) (*StreamConn, error) {
	resp, mac, _, err := c.exchange(ctx, http.MethodGet, pathStream+"?ping="+strconv.Itoa(pingSec), nil, true, false)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("tailgate: stream answered %d", resp.StatusCode)
	}
	return &StreamConn{Body: resp.Body, ReqMAC: mac, Plain: c.Plain()}, nil
}
