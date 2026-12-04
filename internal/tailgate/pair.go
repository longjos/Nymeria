package tailgate

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2"

	"github.com/narvel/nymeria/internal/store"
)

// Pairing, the app side of tailgate-app-v1 (apps.md §3). Round 1 (hello)
// yields Tailgate's facts and the check number for the preview; round 2
// (confirm) proves the code and yields the link key. Both rounds go to the
// plain API port.

// Labels; they differ from node pairing's so nothing verifies across.
const (
	labelCommit     = "tga1-commit"
	labelTranscript = "tailgate-app-v1"
	ctxHello        = "tailgate-app-v1 hello"
	ctxConfirmA     = "tailgate-app-v1 confirm A"
	ctxConfirmB     = "tailgate-app-v1 confirm B"
	infoLinkKey     = "tailgate-app link key v1"
	infoCheck       = "tailgate-app check v1"
)

// argon2id parameters for K (apps.md §3.4).
const (
	argonTime    = 2
	argonMemory  = 19456 // KiB
	argonThreads = 1
	keyLen       = 32
)

// AppName is Nymeria's software id in facts_A.app.
const AppName = "nymeria"

// pairingReadLimit caps a pairing answer (apps.md §1).
const pairingReadLimit = 16 << 10

// maxBody caps any request body (apps.md §1).
const maxBody = 16 << 10

var (
	reHostName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,31}$`)
	reAppID    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)
	rePrefix   = regexp.MustCompile(`^([0-9]{2,4})?$`)
	reSID      = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// knownScopes are the scopes Nymeria knows (apps.md §10). Tailgate never
// grants anything admin.
var knownScopes = []string{"read", "dial", "positions", "join"}

// reScopeWord is a well-formed scope (apps.md §3.2 at ca66b76).
var reScopeWord = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)

// KnownScopes keeps the scopes Nymeria knows, in order. A scope word it
// doesn't know is ignored, never refused (apps.md §3.2 at ca66b76:
// forward compatibility), in facts_B, the snapshot's link.scopes and link
// frames. Never nil.
func KnownScopes(scopes []string) []string {
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		if slices.Contains(knownScopes, s) && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// AppFacts is facts_A, marshalled in the contract's field order.
type AppFacts struct {
	Kind       string `json:"kind"`
	App        string `json:"app"`
	Name       string `json:"name"`
	IDPub      string `json:"id_pub"`
	Version    string `json:"version"`
	AllowPlain bool   `json:"allow_plain"`
}

// HostFacts is facts_B. PeerIDPub and PinBytes are the decoded id_pub and
// tls_pin, filled by parseHostFacts.
type HostFacts struct {
	Kind       string   `json:"kind"`
	Name       string   `json:"name"`
	IDPub      string   `json:"id_pub"`
	Prefix     string   `json:"prefix"`
	Version    string   `json:"version"`
	APIPort    int      `json:"api_port"`
	AppTLSPort int      `json:"app_tls_port"`
	TLSPin     string   `json:"tls_pin"`
	Scopes     []string `json:"scopes"`
	AllowPlain bool     `json:"allow_plain"`

	PeerIDPub []byte `json:"-"`
	PinBytes  []byte `json:"-"`
}

func printableASCII(s string, minLen, maxLen int) bool {
	if len(s) < minLen || len(s) > maxLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func validPort(p int) bool { return p >= 1 && p <= 65535 }

// parseHostFacts decodes and validates facts_B (apps.md §3.2 table).
func parseHostFacts(raw []byte) (HostFacts, error) {
	var f HostFacts
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, fmt.Errorf("facts: %w", err)
	}
	switch {
	case f.Kind != "tailgate":
		return f, fmt.Errorf("facts: kind %q", f.Kind)
	case !reHostName.MatchString(f.Name):
		return f, fmt.Errorf("facts: name %q", f.Name)
	case !rePrefix.MatchString(f.Prefix):
		return f, fmt.Errorf("facts: prefix %q", f.Prefix)
	case !printableASCII(f.Version, 0, 32):
		return f, errors.New("facts: version")
	case !validPort(f.APIPort) || !validPort(f.AppTLSPort):
		return f, fmt.Errorf("facts: ports %d/%d", f.APIPort, f.AppTLSPort)
	case !slices.Contains(f.Scopes, "read"):
		return f, errors.New("facts: scopes lack read")
	}
	for _, s := range f.Scopes {
		if !reScopeWord.MatchString(s) {
			return f, fmt.Errorf("facts: scope %q", s)
		}
	}
	f.Scopes = KnownScopes(f.Scopes)
	var err error
	if f.PeerIDPub, err = decodeFixed(f.IDPub, ed25519.PublicKeySize); err != nil {
		return f, fmt.Errorf("facts: id_pub: %w", err)
	}
	if f.PinBytes, err = decodeFixed(f.TLSPin, sha256.Size); err != nil {
		return f, fmt.Errorf("facts: tls_pin: %w", err)
	}
	return f, nil
}

func decodeFixed(s string, n int) ([]byte, error) {
	b, err := b64.Strict().DecodeString(s)
	if err != nil {
		return nil, err
	}
	if len(b) != n {
		return nil, fmt.Errorf("%d bytes, want %d", len(b), n)
	}
	return b, nil
}

// NormalizeCode strips spaces and dashes from a typed app code and requires
// exactly 12 ASCII digits.
func NormalizeCode(s string) (string, error) {
	var b strings.Builder
	for _, r := range s {
		if r == '-' || unicode.IsSpace(r) {
			continue
		}
		if r < '0' || r > '9' {
			return "", ErrBadCode
		}
		b.WriteRune(r)
	}
	if b.Len() != 12 {
		return "", ErrBadCode
	}
	return b.String(), nil
}

// DeriveK stretches the code: argon2id(code, salt, t=2, m=19456 KiB, p=1).
func DeriveK(code string, salt []byte) []byte {
	return argon2.IDKey([]byte(code), salt, argonTime, argonMemory, argonThreads, keyLen)
}

func sha(parts ...[]byte) []byte {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
	}
	return h.Sum(nil)
}

func lp(b []byte) []byte {
	out := make([]byte, 4, 4+len(b))
	binary.BigEndian.PutUint32(out, uint32(len(b)))
	return append(out, b...)
}

// CommitHash is round 1's commit: SHA256("tga1-commit" eph_A n_A facts_A).
func CommitHash(ephA, nA, factsA []byte) []byte {
	return sha([]byte(labelCommit), ephA, nA, factsA)
}

// HelloSigMessage is what Tailgate signs in round 1:
// SHA256(hello_req facts_B eph_B n_B).
func HelloSigMessage(helloReq, factsB, ephB, nB []byte) []byte {
	return sha(helloReq, factsB, ephB, nB)
}

// TranscriptHash is th = SHA256("tailgate-app-v1" lp(hello_req)
// lp(hello_resp) lp(eph_A n_A facts_A)).
func TranscriptHash(helloReq, helloResp, ephA, nA, factsA []byte) []byte {
	a := make([]byte, 0, len(ephA)+len(nA)+len(factsA))
	a = append(append(append(a, ephA...), nA...), factsA...)
	return sha([]byte(labelTranscript), lp(helloReq), lp(helloResp), lp(a))
}

// DeriveLinkKey runs HKDF over the shared secret, salted with K th.
// It returns prk, the link key and the 6-digit check number.
func DeriveLinkKey(k, th, ss []byte) (prk, linkKey []byte, check string, err error) {
	salt := append(append([]byte{}, k...), th...)
	if prk, err = hkdf.Extract(sha256.New, ss, salt); err != nil {
		return nil, nil, "", err
	}
	if linkKey, err = hkdf.Expand(sha256.New, prk, infoLinkKey, keyLen); err != nil {
		return nil, nil, "", err
	}
	c, err := hkdf.Expand(sha256.New, prk, infoCheck, 8)
	if err != nil {
		return nil, nil, "", err
	}
	return prk, linkKey, fmt.Sprintf("%06d", binary.BigEndian.Uint64(c)%1_000_000), nil
}

// ConfirmMACA is HMAC(K, "A" th).
func ConfirmMACA(k, th []byte) []byte { return hmacSum(k, []byte("A"), th) }

// ConfirmMACB is HMAC(K, "B" th SHA256(final_facts_B)).
func ConfirmMACB(k, th, finalFacts []byte) []byte {
	return hmacSum(k, []byte("B"), th, sha(finalFacts))
}

func ed25519Sign(priv ed25519.PrivateKey, context string, msg []byte) []byte {
	sig, err := priv.Sign(nil, msg, &ed25519.Options{Context: context})
	if err != nil {
		panic("tailgate: ed25519ctx sign: " + err.Error()) // only on a bad context length
	}
	return sig
}

func ed25519Verify(pub []byte, context string, msg, sig []byte) bool {
	if len(pub) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.VerifyWithOptions(pub, msg, sig, &ed25519.Options{Context: context}) == nil
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// Pairer runs the app side of pairing. Rand and Identity make it
// deterministic in tests; Rand defaults to crypto/rand.
type Pairer struct {
	HTTP       *http.Client // nil: a plain client with Timeout
	Timeout    time.Duration
	Rand       io.Reader
	Identity   ed25519.PrivateKey // the app identity (LoadOrCreateIdentity)
	App        string             // facts_A.app; default AppName
	Name       string             // facts_A.name: this install's label
	Version    string             // facts_A.version
	AllowPlain bool               // facts_A.allow_plain: committed in round 1
}

func (p *Pairer) appFacts() ([]byte, error) {
	if len(p.Identity) != ed25519.PrivateKeySize {
		return nil, errors.New("tailgate: no app identity key")
	}
	app := p.App
	if app == "" {
		app = AppName
	}
	f := AppFacts{
		Kind: "app", App: app, Name: p.Name,
		IDPub:   b64.EncodeToString(p.Identity.Public().(ed25519.PublicKey)),
		Version: p.Version, AllowPlain: p.AllowPlain,
	}
	switch {
	case !reAppID.MatchString(f.App):
		return nil, fmt.Errorf("tailgate: app id %q", f.App)
	case !printableASCII(f.Name, 1, 32):
		return nil, fmt.Errorf("tailgate: install name %q must be 1-32 printable characters", f.Name)
	case !printableASCII(f.Version, 0, 32):
		return nil, fmt.Errorf("tailgate: version %q must be at most 32 printable characters", f.Version)
	}
	return marshalNoEscape(f)
}

// marshalNoEscape is compact JSON without HTML escaping, so the committed
// bytes read the same as what a human typed.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func (p *Pairer) client() *http.Client {
	c := p.HTTP
	if c == nil {
		t := p.Timeout
		if t <= 0 {
			t = 15 * time.Second
		}
		c = PlainHTTPClient(t)
	}
	cp := *c
	cp.CheckRedirect = noRedirect
	cp.Jar = nil
	return &cp
}

// begin draws the ephemeral key and nonce and builds round 1's body.
func (p *Pairer) begin() (*Pending, error) {
	factsA, err := p.appFacts()
	if err != nil {
		return nil, err
	}
	r := p.Rand
	if r == nil {
		r = rand.Reader
	}
	var seed [64]byte
	if _, err := io.ReadFull(r, seed[:]); err != nil {
		return nil, fmt.Errorf("tailgate: random: %w", err)
	}
	priv, err := ecdh.X25519().NewPrivateKey(seed[:32])
	wipe(seed[:32])
	if err != nil {
		return nil, err
	}
	pd := &Pending{
		pairer:     p,
		ephPriv:    priv,
		ephA:       priv.PublicKey().Bytes(),
		nA:         append([]byte{}, seed[32:]...),
		factsA:     factsA,
		allowPlain: p.AllowPlain,
	}
	pd.helloReq, err = json.Marshal(struct {
		V      int    `json:"v"`
		Commit string `json:"commit"`
	}{1, b64.EncodeToString(CommitHash(pd.ephA, pd.nA, factsA))})
	if err != nil {
		return nil, err
	}
	return pd, nil
}

// Hello runs round 1 against base (http://host:api_port) with the typed
// code. The result is the preview: Tailgate's facts and the check number.
// A wrong code is not detected here (round 1 never checks it); Confirm
// reports it.
func (p *Pairer) Hello(ctx context.Context, base, code string) (*Pending, error) {
	c, err := NormalizeCode(code)
	if err != nil {
		return nil, err
	}
	pd, err := p.begin()
	if err != nil {
		return nil, err
	}
	pd.base = strings.TrimRight(base, "/")
	resp, err := postPairing(ctx, p.client(), pd.base+"/api/v1/app/hello", pd.helloReq)
	if err != nil {
		pd.Wipe()
		return nil, err
	}
	if err := pd.readHello(resp, c); err != nil {
		pd.Wipe()
		return nil, err
	}
	return pd, nil
}

// Pending is a pairing after round 1. Facts and CheckNumber feed the
// preview; everything else is secret and wiped when the pairing ends.
type Pending struct {
	Facts       HostFacts // facts_B from hello
	CheckNumber string    // 6 digits; display with CheckDisplay

	pairer     *Pairer
	allowPlain bool // facts_A.allow_plain as committed in round 1
	base       string
	mu         sync.Mutex
	spent      bool
	ephPriv    *ecdh.PrivateKey
	ephA, nA   []byte
	factsA     []byte
	helloReq   []byte
	sid        string
	ephB, nB   []byte
	factsB     []byte
	code       []byte
	k          []byte
	ss         []byte
	th         []byte
	prk        []byte
	linkKey    []byte
	confirm    []byte // round 2 body, built once so a retry is byte-identical
}

// Fingerprint is Tailgate's node key fingerprint for the preview.
func (pd *Pending) Fingerprint() string { return Fingerprint(pd.Facts.PeerIDPub) }

// PinDisplay is Tailgate's TLS pin for the preview.
func (pd *Pending) PinDisplay() string { return PinDisplay(pd.Facts.PinBytes) }

// AppAllowsPlain is the plain-HTTP choice committed in round 1.
func (pd *Pending) AppAllowsPlain() bool { return pd.allowPlain }

type helloResp struct {
	V     int             `json:"v"`
	SID   string          `json:"sid"`
	Salt  string          `json:"salt"`
	Eph   string          `json:"eph"`
	N     string          `json:"n"`
	Facts json.RawMessage `json:"facts"`
	Sig   string          `json:"sig"`
}

func pairFail(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrPairingFailed, fmt.Sprintf(format, a...))
}

// readHello checks round 1's answer and derives K, ss, th, the link key
// and the check number. code is already normalised.
func (pd *Pending) readHello(resp []byte, code string) error {
	var r helloResp
	if err := json.Unmarshal(resp, &r); err != nil {
		return pairFail("hello answer: %v", err)
	}
	if r.V != 1 {
		return pairFail("hello answer version %d", r.V)
	}
	if !reSID.MatchString(r.SID) {
		return pairFail("hello answer sid")
	}
	salt, err := decodeFixed(r.Salt, 16)
	if err != nil {
		return pairFail("hello salt: %v", err)
	}
	ephB, err := decodeFixed(r.Eph, 32)
	if err != nil {
		return pairFail("hello eph: %v", err)
	}
	nB, err := decodeFixed(r.N, 32)
	if err != nil {
		return pairFail("hello nonce: %v", err)
	}
	sig, err := decodeFixed(r.Sig, ed25519.SignatureSize)
	if err != nil {
		return pairFail("hello sig: %v", err)
	}
	facts, err := parseHostFacts(r.Facts)
	if err != nil {
		return pairFail("%v", err)
	}
	if !ed25519Verify(facts.PeerIDPub, ctxHello, HelloSigMessage(pd.helloReq, r.Facts, ephB, nB), sig) {
		return pairFail("hello signature does not verify")
	}
	peer, err := ecdh.X25519().NewPublicKey(ephB)
	if err != nil {
		return pairFail("hello eph: %v", err)
	}
	ss, err := pd.ephPriv.ECDH(peer)
	if err != nil {
		return pairFail("key exchange: %v", err)
	}
	k := DeriveK(code, salt)
	th := TranscriptHash(pd.helloReq, resp, pd.ephA, pd.nA, pd.factsA)
	prk, linkKey, check, err := DeriveLinkKey(k, th, ss)
	if err != nil {
		wipe(k)
		wipe(ss)
		return pairFail("derive: %v", err)
	}
	pd.sid, pd.ephB, pd.nB, pd.factsB = r.SID, ephB, nB, append([]byte{}, r.Facts...)
	// Only this copy can be wiped: the normalised code also lives in Go
	// strings (Hello, readHello), which cannot be zeroed. It is single-use.
	pd.code = []byte(code)
	pd.k, pd.ss, pd.th, pd.prk, pd.linkKey = k, ss, th, prk, linkKey
	pd.Facts, pd.CheckNumber = facts, check
	return nil
}

// confirmBody builds round 2's request once.
func (pd *Pending) confirmBody() ([]byte, error) {
	if pd.confirm != nil {
		return pd.confirm, nil
	}
	if pd.k == nil {
		return nil, ErrPairingSpent
	}
	// marshalNoEscape: facts_A must go out as the exact committed bytes,
	// and json.Marshal would HTML-escape &, < and > inside the raw facts.
	body, err := marshalNoEscape(struct {
		V     int             `json:"v"`
		SID   string          `json:"sid"`
		Eph   string          `json:"eph"`
		N     string          `json:"n"`
		Facts json.RawMessage `json:"facts"`
		MAC   string          `json:"mac"`
		Sig   string          `json:"sig"`
	}{
		V: 1, SID: pd.sid, Eph: b64.EncodeToString(pd.ephA), N: b64.EncodeToString(pd.nA),
		Facts: pd.factsA,
		MAC:   b64.EncodeToString(ConfirmMACA(pd.k, pd.th)),
		Sig:   b64.EncodeToString(ed25519Sign(pd.pairer.Identity, ctxConfirmA, pd.th)),
	})
	if err != nil {
		return nil, err
	}
	pd.confirm = body
	return body, nil
}

type confirmResp struct {
	V     int             `json:"v"`
	OK    bool            `json:"ok"`
	Facts json.RawMessage `json:"facts"`
	MAC   string          `json:"mac"`
	Sig   string          `json:"sig"`
}

// readConfirm checks round 2's answer in the contract's order: mac with K,
// sig against hello's id_pub, final facts valid, and their id_pub and
// tls_pin equal hello's. The pairing ends either way.
func (pd *Pending) readConfirm(resp []byte) (*Paired, error) {
	defer pd.wipeLocked()
	if pd.k == nil {
		return nil, ErrPairingSpent
	}
	var r confirmResp
	if err := json.Unmarshal(resp, &r); err != nil {
		return nil, pairFail("confirm answer: %v", err)
	}
	if r.V != 1 || !r.OK || len(r.Facts) == 0 {
		return nil, pairFail("confirm answer not ok")
	}
	mac, err := decodeFixed(r.MAC, macLen)
	if err != nil {
		return nil, pairFail("confirm mac: %v", err)
	}
	if !hmac.Equal(mac, ConfirmMACB(pd.k, pd.th, r.Facts)) {
		return nil, pairFail("confirm mac does not verify")
	}
	sig, err := decodeFixed(r.Sig, ed25519.SignatureSize)
	if err != nil {
		return nil, pairFail("confirm sig: %v", err)
	}
	msg := append(append([]byte{}, pd.th...), sha(r.Facts)...)
	if !ed25519Verify(pd.Facts.PeerIDPub, ctxConfirmB, msg, sig) {
		return nil, pairFail("confirm signature does not verify")
	}
	final, err := parseHostFacts(r.Facts)
	if err != nil {
		return nil, pairFail("final %v", err)
	}
	if !bytes.Equal(final.PeerIDPub, pd.Facts.PeerIDPub) {
		return nil, pairFail("Tailgate's key changed between hello and confirm")
	}
	if !bytes.Equal(final.PinBytes, pd.Facts.PinBytes) {
		return nil, pairFail("Tailgate's TLS pin changed between hello and confirm")
	}
	return &Paired{
		Facts:          final,
		LinkKey:        append([]byte{}, pd.linkKey...),
		CheckNumber:    pd.CheckNumber,
		AppAllowsPlain: pd.AppAllowsPlain(),
	}, nil
}

// Confirm runs round 2. On an answer Tailgate acted on the pairing ends (a
// wrong code burns the session on Tailgate too). On a transport error, a
// 429 or a 5xx Tailgate did not run the confirm, so the pairing stays open
// and the identical request can be retried (after RetryAfter on a 429).
func (pd *Pending) Confirm(ctx context.Context) (*Paired, error) {
	pd.mu.Lock()
	defer pd.mu.Unlock()
	if pd.spent {
		return nil, ErrPairingSpent
	}
	body, err := pd.confirmBody()
	if err != nil {
		return nil, err
	}
	resp, err := postPairing(ctx, pd.pairer.client(), pd.base+"/api/v1/app/confirm", body)
	if err != nil {
		if retryableConfirm(err) {
			return nil, err
		}
		pd.wipeLocked()
		return nil, err
	}
	return pd.readConfirm(resp)
}

// retryableConfirm reports whether a confirm failure left Tailgate's hello
// session untouched: nothing reached it, it was rate limited, or it failed.
func retryableConfirm(err error) bool {
	if errors.Is(err, ErrUnreachable) {
		return true
	}
	var ae *APIError
	return errors.As(err, &ae) && (ae.Status == 429 || ae.Status >= 500)
}

// Wipe zeroes the code, K, the ephemeral key, ss and prk and ends the
// pairing. Safe to call more than once.
func (pd *Pending) Wipe() {
	pd.mu.Lock()
	defer pd.mu.Unlock()
	pd.wipeLocked()
}

func (pd *Pending) wipeLocked() {
	pd.spent = true
	for _, b := range [][]byte{pd.code, pd.k, pd.ss, pd.prk, pd.linkKey, pd.confirm} {
		wipe(b)
	}
	pd.code, pd.k, pd.ss, pd.prk, pd.linkKey, pd.confirm = nil, nil, nil, nil, nil, nil
	pd.ephPriv = nil
}

// Paired is a finished pairing: Tailgate's final facts and the link key.
type Paired struct {
	Facts          HostFacts
	LinkKey        []byte
	CheckNumber    string
	AppAllowsPlain bool
}

// Link is the row to store (seq_out 0). address is what the admin typed;
// host is its host part. Ports come from Tailgate's final facts.
func (p *Paired) Link(address, host, pairedBy string, at time.Time) store.TailgateLink {
	scopes := append([]string{}, p.Facts.Scopes...)
	return store.TailgateLink{
		Address: address, Host: host,
		APIPort: p.Facts.APIPort, AppTLSPort: p.Facts.AppTLSPort,
		Name: p.Facts.Name, Prefix: p.Facts.Prefix, Version: p.Facts.Version,
		PeerIDPub:       append([]byte{}, p.Facts.PeerIDPub...),
		TLSPin:          append([]byte{}, p.Facts.PinBytes...),
		LinkKey:         append([]byte{}, p.LinkKey...),
		CheckNumber:     p.CheckNumber,
		Scopes:          scopes,
		HostAllowsPlain: p.Facts.AllowPlain,
		AppAllowsPlain:  p.AppAllowsPlain,
		PairedAt:        at,
		PairedBy:        pairedBy,
	}
}

// postPairing POSTs a pairing body and returns a 200 answer's bytes, or an
// *APIError (404 unwraps to ErrCodeClosed, 413 to ErrRequestTooLarge, 400
// field facts to ErrPairingFailed), ErrUnreachable or ErrTooLarge.
func postPairing(ctx context.Context, hc *http.Client, url string, body []byte) ([]byte, error) {
	if len(body) > maxBody {
		return nil, errors.New("tailgate: request body too large")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("tailgate: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	b, err := readLimited(resp.Body, pairingReadLimit)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusOK {
		return b, nil
	}
	apiErr := decodeAPIError(resp, b)
	switch {
	case resp.StatusCode == http.StatusNotFound:
		apiErr.kind = ErrCodeClosed
	case resp.StatusCode == http.StatusRequestEntityTooLarge:
		apiErr.kind = ErrRequestTooLarge
	case resp.StatusCode == http.StatusBadRequest && apiErr.Field == "facts":
		// Tailgate can't use a value in facts_A: no try is spent but the
		// session is dropped (apps.md §3.3). Message is its sentence.
		apiErr.kind = ErrPairingFailed
	}
	return nil, apiErr
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	if int64(len(b)) > limit {
		return nil, ErrTooLarge
	}
	return b, nil
}

// decodeAPIError reads an error answer; a body that isn't the contract's
// error shape still yields an APIError with the status.
func decodeAPIError(resp *http.Response, body []byte) *APIError {
	e := &APIError{Status: resp.StatusCode}
	var eb ErrorBody
	if json.Unmarshal(body, &eb) == nil {
		e.Message, e.Field, e.Todo, e.SeqIn, e.AppTLSPort = eb.Error, eb.Field, eb.Todo, eb.SeqIn, eb.AppTLSPort
		e.TriesLeft, e.HostAllowsPlain, e.AppAllowsPlain = eb.TriesLeft, eb.HostAllowsPlain, eb.AppAllowsPlain
	}
	e.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	return e
}

func parseRetryAfter(h string) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	var n int
	for i := 0; i < len(h); i++ {
		if h[i] < '0' || h[i] > '9' {
			if t, err := http.ParseTime(h); err == nil {
				if d := time.Until(t); d > 0 {
					return d.Round(time.Second)
				}
			}
			return 0
		}
		n = n*10 + int(h[i]-'0')
		if n > 86400 {
			n = 86400
		}
	}
	return time.Duration(n) * time.Second
}
