// Package tailgatetest is a fake Tailgate node for tests: the server side
// of tailgate-app-v1 (Tailgate docs/integration/apps.md, pinned at commit
// ca66b76). It serves discovery and pairing on a plain "API port" and the
// signed /api/v1/app/* routes on both that port and a pinned TLS "app TLS
// port", with the seq rule, signed answers, scopes, the SSE stream with
// frame MACs, dial, transport and unlink. Seeded from the vectors its
// pairing answers are byte-identical to Tailgate's (see fake_test.go), so
// it cross-checks itself against Tailgate's own code.
package tailgatetest

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
)

var b64 = base64.RawStdEncoding

// DefaultCode is the app code the fake shows unless Options.Code says
// otherwise (the vectors' code).
const DefaultCode = "048213930672"

// Options seeds the fake. Zero values give a working random node.
type Options struct {
	// Rand is the host randomness for each hello: 16 bytes sid, 32 bytes
	// X25519 private key, 32 bytes n_B (the vectors' host_random order).
	Rand io.Reader
	// Salt is the code's 16-byte argon2 salt (random when nil).
	Salt []byte
	// HostSeed is the node identity ed25519 seed (random when nil).
	HostSeed []byte
	// TLSKey is the app TLS certificate key (random P-256 when nil).
	TLSKey *ecdsa.PrivateKey
	// Code is the 12-digit app code (DefaultCode when "").
	Code string
	// Name, Prefix, Version are the node facts (tg-ride, 445, 0.9.0).
	Name, Prefix, Version string
	// Scopes the next link gets (read, dial when nil).
	Scopes []string
	// HostAllowsPlain is the Tailgate admin's plain-HTTP switch.
	HostAllowsPlain bool
	// FactsAPIPort / FactsTLSPort override the ports written into facts_B
	// (the vectors say 8470/8471). 0: the real listener ports.
	FactsAPIPort, FactsTLSPort int
	// PingEvery overrides the stream ping interval (default: the
	// requested ?ping, clamped 1–30 s).
	PingEvery time.Duration
	// Now is Tailgate's clock for as_of (time.Now when nil).
	Now func() time.Time
	// WebPort / WebPath are discovery's web_port and web_path (the API
	// port and "/" when 0 / ""), apps.md §2 at ca66b76.
	WebPort int
	WebPath string
	// NoWebLocation leaves web_port and web_path out of discovery (a
	// Tailgate older than ca66b76).
	NoWebLocation bool
	// PairingNewline ends the two successful pairing answers in "\n", which
	// real Tailgate does not do (apps.md §1): the app must hash what it got.
	PairingNewline bool
}

// Request is one signed request the fake saw (after the MAC check).
type Request struct {
	Method string
	Target string
	Seq    int64
	TLS    bool
	Status int
}

// DialFunc scripts a dial answer: status and body (marshalled as JSON).
// Return 0 for the default 202 answer.
type DialFunc func(req tailgate.DialRequest) (status int, body any)

type pairSession struct {
	helloReq, helloResp []byte
	commit              []byte
	ephPriv             *ecdh.PrivateKey
	facts               []byte
	confirmReq          []byte
	confirmResp         []byte
}

type link struct {
	idPub     []byte
	label     string
	linkKey   []byte
	seqIn     int64
	scopes    []string
	hostPlain bool
	appPlain  bool
}

type stream struct {
	ch     chan pushed
	done   chan struct{}
	once   sync.Once
	reqMAC []byte
}

func (s *stream) close() { s.once.Do(func() { close(s.done) }) }

type pushed struct {
	topic string
	data  []byte
}

type inFlightDial struct {
	ref   string
	until time.Time
}

type dialAnswer struct {
	status int
	body   []byte
	at     time.Time
}

// Fake is a running fake Tailgate node. Close it with t.Cleanup (New does).
type Fake struct {
	opts    Options
	api     *httptest.Server
	tlsSrv  *httptest.Server
	hostKey ed25519.PrivateKey
	pin     []byte

	mu           sync.Mutex
	code         string
	codeLive     bool
	tries        int
	salt         []byte
	sessions     map[string]*pairSession
	lastSession  *pairSession
	links        map[string]*link
	revokedLinks map[string]*link // what Revoke removed, for Restore
	snap         tailgate.Snapshot
	streams      map[string]*stream
	dialFunc     DialFunc
	dialRefs     map[string]dialAnswer
	dialPending  map[string]bool         // link/ref being answered → a repeat gets 429
	dialRang     map[string][]time.Time  // link → accepted dials (the 6/min rate)
	inFlight     map[string]inFlightDial // from → its dial, until the final callfrom
	dials        []tailgate.DialRequest
	reqs         []Request
	hang         bool
	hangCh       chan struct{}
	muted        bool
	forgeNext    bool
	skipNext     bool
	repeatNext   bool
	rateLimit    time.Duration
	removeNext   bool // the next checked request finds its link removed: signed 410
	onRequest    func(Request)
	streamCount  int
}

// New starts a fake node on two loopback listeners and closes it when the
// test ends.
func New(t testing.TB, opts Options) *Fake {
	t.Helper()
	if opts.Code == "" {
		opts.Code = DefaultCode
	}
	if opts.Name == "" {
		opts.Name = "tg-ride"
	}
	if opts.Prefix == "" {
		opts.Prefix = "445"
	}
	if opts.Version == "" {
		opts.Version = "0.9.0"
	}
	if opts.Scopes == nil {
		opts.Scopes = []string{"read", "dial"}
	}
	if opts.Rand == nil {
		opts.Rand = rand.Reader
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	seed := opts.HostSeed
	if seed == nil {
		seed = make([]byte, ed25519.SeedSize)
		if _, err := rand.Read(seed); err != nil {
			t.Fatal(err)
		}
	}
	key := opts.TLSKey
	if key == nil {
		var err error
		if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			t.Fatal(err)
		}
	}
	f := &Fake{
		opts:        opts,
		hostKey:     ed25519.NewKeyFromSeed(seed),
		code:        opts.Code,
		codeLive:    true,
		salt:        opts.Salt,
		sessions:    map[string]*pairSession{},
		links:       map[string]*link{},
		streams:     map[string]*stream{},
		dialRefs:    map[string]dialAnswer{},
		dialPending: map[string]bool{},
		dialRang:    map[string][]time.Time{},
		inFlight:    map[string]inFlightDial{},
		hangCh:      make(chan struct{}),
		snap:        emptySnapshot(opts.Name, opts.Prefix),
	}
	if f.salt == nil {
		f.salt = randBytes(t, 16)
	}

	cert, pin, err := selfSigned(key)
	if err != nil {
		t.Fatal(err)
	}
	f.pin = pin

	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /.well-known/tailgate", f.discovery)
	apiMux.HandleFunc("POST /api/v1/app/hello", f.hello)
	apiMux.HandleFunc("POST /api/v1/app/confirm", f.confirm)
	apiMux.Handle("/api/v1/app/", f.signed(false))
	quiet := log.New(io.Discard, "", 0) // pin-mismatch tests make handshakes fail on purpose
	f.api = httptest.NewUnstartedServer(apiMux)
	f.api.Config.ErrorLog = quiet
	f.api.Start()

	tlsMux := http.NewServeMux()
	tlsMux.Handle("/api/v1/app/", f.signed(true))
	f.tlsSrv = httptest.NewUnstartedServer(tlsMux)
	f.tlsSrv.Config.ErrorLog = quiet
	f.tlsSrv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	f.tlsSrv.StartTLS()

	t.Cleanup(f.Close)
	return f
}

func randBytes(t testing.TB, n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func emptySnapshot(name, prefix string) tailgate.Snapshot {
	return tailgate.Snapshot{
		Node:     &tailgate.SnapNode{Name: name, Prefix: prefix, PbxUp: true, StartedAt: 1764740000},
		Roles:    []tailgate.SnapRole{},
		Presence: []tailgate.SnapPresence{},
		Calls:    []tailgate.SnapCall{},
		Phones:   []tailgate.SnapPhone{},
	}
}

// selfSigned makes Tailgate's app TLS certificate: self-signed ECDSA P-256,
// no host name, long validity. The pin is SHA-256 of its SPKI.
func selfSigned(key *ecdsa.PrivateKey) (tls.Certificate, []byte, error) {
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "tailgate-app"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, sum[:], nil
}

// Close stops both listeners and every stream.
func (f *Fake) Close() {
	f.mu.Lock()
	for _, s := range f.streams {
		s.close()
	}
	f.streams = map[string]*stream{}
	if f.hang {
		f.hang = false
		close(f.hangCh)
	}
	f.mu.Unlock()
	f.api.CloseClientConnections()
	f.tlsSrv.CloseClientConnections()
	f.api.Close()
	f.tlsSrv.Close()
}

// --- addresses and keys ---

func hostPort(u string) (string, int) {
	h, p, _ := net.SplitHostPort(strings.TrimPrefix(strings.TrimPrefix(u, "http://"), "https://"))
	n, _ := strconv.Atoi(p)
	return h, n
}

// Host is the listeners' host (127.0.0.1).
func (f *Fake) Host() string { h, _ := hostPort(f.api.URL); return h }

// APIPort is the plain API port.
func (f *Fake) APIPort() int { _, p := hostPort(f.api.URL); return p }

// TLSPort is the app TLS port.
func (f *Fake) TLSPort() int { _, p := hostPort(f.tlsSrv.URL); return p }

// APIURL is http://host:api_port.
func (f *Fake) APIURL() string { return f.api.URL }

// Address is host:api_port, as an admin would type it.
func (f *Fake) Address() string { return net.JoinHostPort(f.Host(), strconv.Itoa(f.APIPort())) }

// Pin is the TLS pin (SHA-256 of the certificate's SPKI).
func (f *Fake) Pin() []byte { return append([]byte{}, f.pin...) }

// HostIDPub is the node identity key.
func (f *Fake) HostIDPub() []byte { return append([]byte{}, f.hostKey.Public().(ed25519.PublicKey)...) }

// Code is the app code currently shown.
func (f *Fake) Code() string { f.mu.Lock(); defer f.mu.Unlock(); return f.code }

// ShowCode shows the app code again (a code works once).
func (f *Fake) ShowCode() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.codeLive, f.tries = true, 0
	f.sessions = map[string]*pairSession{}
}

// LastHelloResp / LastConfirmResp are the exact bodies of the last pairing.
func (f *Fake) LastHelloResp() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastSession == nil {
		return nil
	}
	return append([]byte{}, f.lastSession.helloResp...)
}

func (f *Fake) LastConfirmResp() []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastSession == nil {
		return nil
	}
	return append([]byte{}, f.lastSession.confirmResp...)
}

// --- link inspection and controls ---

func (f *Fake) linkFor(idPub []byte) *link { return f.links[hex.EncodeToString(idPub)] }

// LinkKey is the link key Tailgate holds for an app id (nil when none).
func (f *Fake) LinkKey(idPub []byte) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.linkFor(idPub); l != nil {
		return append([]byte{}, l.linkKey...)
	}
	return nil
}

// SeqIn is the last seq Tailgate accepted from an app (-1 when no link).
func (f *Fake) SeqIn(idPub []byte) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.linkFor(idPub); l != nil {
		return l.seqIn
	}
	return -1
}

// SetSeqIn forces seq_in (an app restored from an old backup is behind).
func (f *Fake) SetSeqIn(idPub []byte, seq int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if l := f.linkFor(idPub); l != nil {
		l.seqIn = seq
	}
}

// Linked reports whether Tailgate holds a link for the app id.
func (f *Fake) Linked(idPub []byte) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.linkFor(idPub) != nil
}

// Requests lists the signed requests that passed the MAC check.
func (f *Fake) Requests() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Request{}, f.reqs...)
}

// Dials lists the dial requests that reached the handler (repeats by ref
// included).
func (f *Fake) Dials() []tailgate.DialRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tailgate.DialRequest{}, f.dials...)
}

// Streams counts the streams opened so far.
func (f *Fake) Streams() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streamCount
}

// OnRequest is called for each accepted signed request after its seq is
// stored and before the handler runs.
func (f *Fake) OnRequest(fn func(Request)) { f.mu.Lock(); f.onRequest = fn; f.mu.Unlock() }

// DialFunc scripts dial answers.
func (f *Fake) DialFunc(fn DialFunc) { f.mu.Lock(); f.dialFunc = fn; f.mu.Unlock() }

// Revoke removes every link (an admin removed it on Tailgate): streams
// close and later requests get an unsigned 410.
func (f *Fake) Revoke() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revokedLinks == nil {
		f.revokedLinks = map[string]*link{}
	}
	for k, l := range f.links {
		f.revokedLinks[k] = l
	}
	f.links = map[string]*link{}
	f.closeStreamsLocked()
}

// RemoveDuringNextRequest removes the link of the next signed request
// while it is being checked (after the MAC, before the seq is stored), so
// that request gets a signed 410 (apps.md §5.3 row 4 at ca66b76). Later
// requests get the usual unsigned 410.
func (f *Fake) RemoveDuringNextRequest() { f.mu.Lock(); f.removeNext = true; f.mu.Unlock() }

// Restore brings back the links Revoke removed (an admin restored the app
// on Tailgate).
func (f *Fake) Restore() {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, l := range f.revokedLinks {
		f.links[k] = l
	}
	f.revokedLinks = nil
}

// SetHostAllowsPlain flips Tailgate's plain switch on every link; a
// transport change closes the streams.
func (f *Fake) SetHostAllowsPlain(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opts.HostAllowsPlain = v
	for _, l := range f.links {
		l.hostPlain = v
	}
	f.closeStreamsLocked()
}

// SetScopes replaces every link's scopes and pushes a link frame.
func (f *Fake) SetScopes(scopes []string) {
	f.mu.Lock()
	for _, l := range f.links {
		l.scopes = append([]string{}, scopes...)
	}
	f.mu.Unlock()
	f.pushPerLink(tailgate.TopicLink)
}

// Hang makes signed requests block until the client gives up (or the
// fake closes): a node that accepts and never answers.
func (f *Fake) Hang() { f.mu.Lock(); f.hang = true; f.mu.Unlock() }

// Mute keeps open streams open but writes nothing more on them (no pings,
// no updates): a field link that goes silent without dropping.
func (f *Fake) Mute() { f.mu.Lock(); f.muted = true; f.mu.Unlock() }

// RateLimitNext answers the next accepted signed request 429 with
// Retry-After.
func (f *Fake) RateLimitNext(retry time.Duration) { f.mu.Lock(); f.rateLimit = retry; f.mu.Unlock() }

// ForgeNextFrame corrupts the MAC of the next frame written.
func (f *Fake) ForgeNextFrame() { f.mu.Lock(); f.forgeNext = true; f.mu.Unlock() }

// SkipNextSeq leaves a gap before the next frame's seq.
func (f *Fake) SkipNextSeq() { f.mu.Lock(); f.skipNext = true; f.mu.Unlock() }

// RepeatNextSeq replays the last seq on the next frame.
func (f *Fake) RepeatNextSeq() { f.mu.Lock(); f.repeatNext = true; f.mu.Unlock() }

// CloseStreams drops every open stream (the app reconnects).
func (f *Fake) CloseStreams() { f.mu.Lock(); f.closeStreamsLocked(); f.mu.Unlock() }

func (f *Fake) closeStreamsLocked() {
	for k, s := range f.streams {
		s.close()
		delete(f.streams, k)
	}
}

// --- live state ---

// Snapshot is a copy of the node's state.
func (f *Fake) Snapshot() tailgate.Snapshot { f.mu.Lock(); defer f.mu.Unlock(); return f.snap }

// SetSnapshot replaces the state for the next hello (nothing is pushed).
func (f *Fake) SetSnapshot(s tailgate.Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s.Link = nil
	f.snap = normalize(s)
}

func normalize(s tailgate.Snapshot) tailgate.Snapshot {
	if s.Roles == nil {
		s.Roles = []tailgate.SnapRole{}
	}
	if s.Presence == nil {
		s.Presence = []tailgate.SnapPresence{}
	}
	if s.Calls == nil {
		s.Calls = []tailgate.SnapCall{}
	}
	if s.Phones == nil {
		s.Phones = []tailgate.SnapPhone{}
	}
	return s
}

// SetRoles replaces the roles and pushes a roles frame.
func (f *Fake) SetRoles(roles []tailgate.SnapRole) {
	f.mu.Lock()
	f.snap.Roles = append([]tailgate.SnapRole{}, roles...)
	data := frameJSON(map[string]any{"roles": f.snap.Roles})
	f.mu.Unlock()
	f.PushFrame(tailgate.TopicRoles, data)
}

// SetPresence upserts presence entries and pushes them.
func (f *Fake) SetPresence(changed []tailgate.SnapPresence) {
	f.mu.Lock()
	for _, p := range changed {
		found := false
		for i := range f.snap.Presence {
			if f.snap.Presence[i].Number == p.Number {
				f.snap.Presence[i], found = p, true
			}
		}
		if !found {
			f.snap.Presence = append(f.snap.Presence, p)
		}
	}
	f.mu.Unlock()
	f.PushFrame(tailgate.TopicPresence, frameJSON(map[string]any{"presence": changed}))
}

// SetCalls replaces the calls and pushes a calls frame.
func (f *Fake) SetCalls(calls []tailgate.SnapCall) {
	f.mu.Lock()
	f.snap.Calls = append([]tailgate.SnapCall{}, calls...)
	data := frameJSON(map[string]any{"calls": f.snap.Calls})
	f.mu.Unlock()
	f.PushFrame(tailgate.TopicCalls, data)
}

// SetPhones replaces the phones and pushes a phones frame.
func (f *Fake) SetPhones(phones []tailgate.SnapPhone) {
	f.mu.Lock()
	f.snap.Phones = append([]tailgate.SnapPhone{}, phones...)
	data := frameJSON(map[string]any{"phones": f.snap.Phones})
	f.mu.Unlock()
	f.PushFrame(tailgate.TopicPhones, data)
}

// PushCallFrom sends dial progress on the streams. A final state
// (bridged, no_answer, failed) ends the dial: its from may dial again.
func (f *Fake) PushCallFrom(c tailgate.CallFrom) {
	if c.State == tailgate.CallBridged || c.State == tailgate.CallNoAnswer || c.State == tailgate.CallFailed {
		f.mu.Lock()
		for from, fl := range f.inFlight {
			if fl.ref == c.Ref {
				delete(f.inFlight, from)
			}
		}
		f.mu.Unlock()
	}
	f.PushFrame(tailgate.TopicCallFrom, frameJSON(c))
}

// DialableSnapshot is a board a dial can succeed on: an active event with
// roles 1000 (NET CTRL) and 1012 (SAG 2, held on 2109), phones 2101–2103
// enabled and online, the phone system up.
func DialableSnapshot() tailgate.Snapshot {
	return tailgate.Snapshot{
		Node:  &tailgate.SnapNode{Name: "tg-ride", Prefix: "445", PbxUp: true, StartedAt: 1764740000},
		Event: &tailgate.SnapEvent{ID: 3, Name: "Spring Ride 2026", Short: "SPRING RIDE", Active: true, Day: 1, Days: 2},
		Roles: []tailgate.SnapRole{
			{ID: 1, Number: "1000", Name: "NET CTRL", Kind: "net_control"},
			{ID: 12, Number: "1012", Name: "SAG 2", Kind: "sag", Lane: "SAG",
				Holder: &tailgate.SnapHolder{Kind: tailgate.HolderExtension, Extension: "2109", Operator: "Rosa Diaz", Callsign: "KF4XYZ", Licensed: true, Since: 1764760000},
				Next:   "NET CTRL 1000"},
		},
		Presence: []tailgate.SnapPresence{
			{Number: "2101", State: "online", LastSeen: 1764770700, Since: 1764760100},
			{Number: "2102", State: "online", LastSeen: 1764770700, Since: 1764760100},
			{Number: "2103", State: "online", LastSeen: 1764770700, Since: 1764760100},
			{Number: "2109", State: "online", LastSeen: 1764770700, Since: 1764760100},
		},
		Calls: []tailgate.SnapCall{},
		Phones: []tailgate.SnapPhone{
			{Number: "2101", Name: "Maria's desk", OperatorCallsign: "KD4VVC", Enabled: true},
			{Number: "2102", Name: "NCS 2", Enabled: true},
			{Number: "2103", Name: "NCS 3", Enabled: true},
		},
	}
}

// PushFrame queues a frame on every open stream. data is compact JSON.
// A stream whose queue is full (64) is closed, as Tailgate does.
func (f *Fake) PushFrame(topic string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, s := range f.streams {
		select {
		case s.ch <- pushed{topic: topic, data: append([]byte{}, data...)}:
		default:
			s.close()
			delete(f.streams, k)
		}
	}
}

// pushPerLink sends each stream its own link's §7 link object.
func (f *Fake) pushPerLink(topic string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for k, s := range f.streams {
		l := f.links[k]
		if l == nil {
			continue
		}
		data := frameJSON(map[string]any{"link": f.snapLink(l)})
		select {
		case s.ch <- pushed{topic: topic, data: data}:
		default:
			s.close()
			delete(f.streams, k)
		}
	}
}

// frameJSON is compact JSON without a newline: a frame's data (embedded in
// the SSE line) and the hello snapshot.
func frameJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err)
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// answerJSON is an HTTP answer as Tailgate writes it: one JSON value and
// "\n" (apps.md §1). A response MAC covers the newline.
func answerJSON(v any) []byte { return append(frameJSON(v), '\n') }

func (f *Fake) snapLink(l *link) *tailgate.SnapLink {
	tr := tailgate.TransportTLS
	if l.hostPlain && l.appPlain {
		tr = tailgate.TransportPlain
	}
	return &tailgate.SnapLink{Label: l.label, Scopes: append([]string{}, l.scopes...), Transport: tr,
		HostAllowsPlain: l.hostPlain, AppAllowsPlain: l.appPlain}
}

func (f *Fake) snapshotForLocked(l *link) tailgate.Snapshot {
	s := normalize(f.snap)
	s.AsOf = f.opts.Now().Unix()
	s.Link = f.snapLink(l)
	return s
}

// --- plain-port public routes ---

func writeJSON(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

// withNewline ends a signed JSON answer with "\n" as real Tailgate does
// (apps.md §1; sign_vectors.json bodies); the response MAC covers that
// newline. Pairing answers keep the bytes pair_vectors.json pins.
func withNewline(b []byte) []byte {
	if len(b) == 0 || b[len(b)-1] == '\n' {
		return b
	}
	return append(append([]byte{}, b...), '\n')
}

func errBody(msg string, extra ...any) []byte {
	m := map[string]any{"error": msg}
	for i := 0; i+1 < len(extra); i += 2 {
		m[extra[i].(string)] = extra[i+1]
	}
	return answerJSON(m)
}

func (f *Fake) factsPorts() (int, int) {
	api, tlsPort := f.opts.FactsAPIPort, f.opts.FactsTLSPort
	if api == 0 {
		api = f.APIPort()
	}
	if tlsPort == 0 {
		tlsPort = f.TLSPort()
	}
	return api, tlsPort
}

func (f *Fake) discovery(w http.ResponseWriter, r *http.Request) {
	api, tlsPort := f.factsPorts()
	f.mu.Lock()
	open := f.codeLive
	f.mu.Unlock()
	d := map[string]any{
		"name": f.opts.Name, "prefix": f.opts.Prefix, "sip_port": 5062, "iax_port": 4579, "api_port": api,
		"version": f.opts.Version, "fingerprint": tailgate.Fingerprint(f.HostIDPub()),
		"pairing": []int{1}, "pairing_open": false, "apps": []int{1}, "app_tls_port": tlsPort, "apps_open": open,
	}
	if !f.opts.NoWebLocation {
		// The Board: today always the API port at "/" (apps.md §2 at ca66b76).
		webPort, webPath := f.opts.WebPort, f.opts.WebPath
		if webPort == 0 {
			webPort = f.APIPort()
		}
		if webPath == "" {
			webPath = "/"
		}
		d["web_port"], d["web_path"] = webPort, webPath
	}
	writeJSON(w, 200, answerJSON(d))
}

// pairingAnswer is a successful hello or confirm body: the bare JSON value
// with no trailing "\n" (apps.md §1 at ca66b76), unless PairingNewline.
func (f *Fake) pairingAnswer(b []byte) []byte {
	if f.opts.PairingNewline {
		return append(b, '\n')
	}
	return b
}

// hostFacts is facts_B in the contract's field order.
func (f *Fake) hostFacts() []byte {
	api, tlsPort := f.factsPorts()
	f.mu.Lock()
	scopes := append([]string{}, f.opts.Scopes...)
	plain := f.opts.HostAllowsPlain
	f.mu.Unlock()
	return frameJSON(struct {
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
	}{"tailgate", f.opts.Name, b64.EncodeToString(f.HostIDPub()), f.opts.Prefix, f.opts.Version,
		api, tlsPort, b64.EncodeToString(f.pin), scopes, plain})
}

func signCtx(key ed25519.PrivateKey, ctx string, msg []byte) []byte {
	sig, err := key.Sign(nil, msg, &ed25519.Options{Context: ctx})
	if err != nil {
		panic(err)
	}
	return sig
}

var closedCode = errBody("This node isn't showing an app code.")

func (f *Fake) hello(w http.ResponseWriter, r *http.Request) {
	req, err := io.ReadAll(io.LimitReader(r.Body, 16<<10+1))
	if err != nil || len(req) > 16<<10 {
		writeJSON(w, 413, errBody("request too large"))
		return
	}
	f.mu.Lock()
	live := f.codeLive
	f.mu.Unlock()
	if !live {
		writeJSON(w, 404, closedCode)
		return
	}
	var h struct {
		V      int    `json:"v"`
		Commit string `json:"commit"`
	}
	if json.Unmarshal(req, &h) != nil || h.V != 1 {
		writeJSON(w, 400, errBody("not a pairing request"))
		return
	}
	commit, err := b64.DecodeString(h.Commit)
	if err != nil || len(commit) != 32 {
		writeJSON(w, 400, errBody("not a pairing request"))
		return
	}
	var rnd [80]byte
	f.mu.Lock()
	_, err = io.ReadFull(f.opts.Rand, rnd[:])
	f.mu.Unlock()
	if err != nil {
		writeJSON(w, 500, errBody("no randomness"))
		return
	}
	sid := hex.EncodeToString(rnd[:16])
	priv, err := ecdh.X25519().NewPrivateKey(rnd[16:48])
	if err != nil {
		writeJSON(w, 500, errBody("bad key"))
		return
	}
	ephB, nB := priv.PublicKey().Bytes(), append([]byte{}, rnd[48:80]...)
	facts := f.hostFacts()
	sig := signCtx(f.hostKey, "tailgate-app-v1 hello", tailgate.HelloSigMessage(req, facts, ephB, nB))
	f.mu.Lock()
	salt := f.salt
	f.mu.Unlock()
	var b bytes.Buffer
	fmt.Fprintf(&b, `{"v":1,"sid":"%s","salt":"%s","eph":"%s","n":"%s","facts":`, sid, b64.EncodeToString(salt), b64.EncodeToString(ephB), b64.EncodeToString(nB))
	b.Write(facts)
	fmt.Fprintf(&b, `,"sig":"%s"}`, b64.EncodeToString(sig))
	resp := f.pairingAnswer(b.Bytes())

	f.mu.Lock()
	sess := &pairSession{helloReq: req, helloResp: resp, commit: commit, ephPriv: priv, facts: facts}
	f.sessions[sid] = sess
	f.lastSession = sess
	f.mu.Unlock()
	writeJSON(w, 200, resp)
}

func (f *Fake) confirm(w http.ResponseWriter, r *http.Request) {
	req, err := io.ReadAll(io.LimitReader(r.Body, 16<<10+1))
	if err != nil || len(req) > 16<<10 {
		writeJSON(w, 413, errBody("request too large"))
		return
	}
	var c struct {
		V     int             `json:"v"`
		SID   string          `json:"sid"`
		Eph   string          `json:"eph"`
		N     string          `json:"n"`
		Facts json.RawMessage `json:"facts"`
		MAC   string          `json:"mac"`
		Sig   string          `json:"sig"`
	}
	if json.Unmarshal(req, &c) != nil || c.V != 1 {
		writeJSON(w, 400, errBody("not a pairing message"))
		return
	}
	f.mu.Lock()
	sess := f.sessions[c.SID]
	live := f.codeLive
	if sess != nil && sess.confirmReq != nil && bytes.Equal(sess.confirmReq, req) {
		// A byte-identical retry of a successful confirm.
		resp := sess.confirmResp
		f.mu.Unlock()
		writeJSON(w, 200, resp)
		return
	}
	f.mu.Unlock()
	if !live || sess == nil {
		writeJSON(w, 404, closedCode)
		return
	}
	ephA, err1 := b64.DecodeString(c.Eph)
	nA, err2 := b64.DecodeString(c.N)
	mac, err3 := b64.DecodeString(c.MAC)
	sig, err4 := b64.DecodeString(c.Sig)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || len(ephA) != 32 || len(nA) != 32 || len(c.Facts) == 0 {
		writeJSON(w, 400, errBody("not a pairing message"))
		return
	}
	var fa struct {
		IDPub      string `json:"id_pub"`
		Name       string `json:"name"`
		AllowPlain bool   `json:"allow_plain"`
	}
	_ = json.Unmarshal(c.Facts, &fa)
	idPub, _ := b64.DecodeString(fa.IDPub)

	f.mu.Lock()
	code, salt := f.code, f.salt
	f.mu.Unlock()
	k := tailgate.DeriveK(code, salt)
	th := tailgate.TranscriptHash(sess.helloReq, sess.helloResp, ephA, nA, c.Facts)
	ok := hmac.Equal(tailgate.CommitHash(ephA, nA, c.Facts), sess.commit) &&
		hmac.Equal(mac, tailgate.ConfirmMACA(k, th)) &&
		len(idPub) == ed25519.PublicKeySize &&
		ed25519.VerifyWithOptions(idPub, th, sig, &ed25519.Options{Context: "tailgate-app-v1 confirm A"}) == nil
	if !ok {
		f.mu.Lock()
		delete(f.sessions, c.SID)
		f.tries++
		left := 3 - f.tries
		if left <= 0 {
			f.codeLive = false
		}
		f.mu.Unlock()
		if left <= 0 {
			writeJSON(w, 400, errBody("Code used up: too many wrong tries. Show a new code.", "field", "code", "tries_left", 0))
			return
		}
		tries := "tries"
		if left == 1 {
			tries = "try"
		}
		writeJSON(w, 400, errBody(fmt.Sprintf("Code didn't match, %d %s left.", left, tries), "field", "code", "tries_left", left))
		return
	}
	peer, err := ecdh.X25519().NewPublicKey(ephA)
	if err != nil {
		writeJSON(w, 400, errBody("not a pairing message"))
		return
	}
	ss, err := sess.ephPriv.ECDH(peer)
	if err != nil {
		writeJSON(w, 400, errBody("not a pairing message"))
		return
	}
	_, linkKey, _, err := tailgate.DeriveLinkKey(k, th, ss)
	if err != nil {
		writeJSON(w, 500, errBody("derive"))
		return
	}
	final := f.hostFacts()
	sum := sha256.Sum256(final)
	respMAC := tailgate.ConfirmMACB(k, th, final)
	respSig := signCtx(f.hostKey, "tailgate-app-v1 confirm B", append(append([]byte{}, th...), sum[:]...))
	var b bytes.Buffer
	b.WriteString(`{"v":1,"ok":true,"facts":`)
	b.Write(final)
	fmt.Fprintf(&b, `,"mac":"%s","sig":"%s"}`, b64.EncodeToString(respMAC), b64.EncodeToString(respSig))
	resp := f.pairingAnswer(b.Bytes())

	f.mu.Lock()
	f.links[hex.EncodeToString(idPub)] = &link{
		idPub: idPub, label: fa.Name, linkKey: linkKey,
		scopes: append([]string{}, f.opts.Scopes...), hostPlain: f.opts.HostAllowsPlain, appPlain: fa.AllowPlain,
	}
	// A new pairing replaces the link: its old stream ends.
	if s := f.streams[hex.EncodeToString(idPub)]; s != nil {
		s.close()
		delete(f.streams, hex.EncodeToString(idPub))
	}
	sess.confirmReq, sess.confirmResp = req, resp
	f.codeLive = false
	f.mu.Unlock()
	writeJSON(w, 200, resp)
}

// --- signed routes ---

type signedCall struct {
	w      http.ResponseWriter
	r      *http.Request
	l      *link
	reqMAC []byte
	body   []byte
	isTLS  bool
}

func (sc *signedCall) answer(status int, body []byte, contentType string) {
	sc.w.Header().Set(tailgate.HeaderResponse, tailgate.RespHeaderValue(tailgate.ResponseMAC(sc.l.linkKey, status, sc.reqMAC, body)))
	if len(body) > 0 && contentType != "" {
		sc.w.Header().Set("Content-Type", contentType)
	}
	sc.w.WriteHeader(status)
	sc.w.Write(body)
}

func (sc *signedCall) json(status int, body []byte) {
	sc.answer(status, withNewline(body), "application/json")
}

func (f *Fake) signed(isTLS bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(io.LimitReader(r.Body, 16<<10+1))
		tooLarge := err != nil || len(body) > 16<<10
		// 0. cross-origin POSTs: the client never sends Origin (not modelled).
		// 1. header present and parses.
		hdr := r.Header.Get(tailgate.HeaderRequest)
		h, err := tailgate.ParseRequestHeader(hdr)
		if hdr == "" || err != nil {
			writeJSON(w, 401, errBody("sign this request"))
			return
		}
		f.mu.Lock()
		l := f.linkFor(h.Key)
		f.mu.Unlock()
		// 2. key names a link.
		if l == nil {
			writeJSON(w, 410, errBody("unknown link"))
			return
		}
		// 3. a body over 16 KiB, then the mac (both unsigned).
		if tooLarge {
			writeJSON(w, 413, errBody("request too large"))
			return
		}
		if _, err := tailgate.VerifyRequest(l.linkKey, r.Method, r.URL.RequestURI(), body, hdr); err != nil {
			writeJSON(w, 401, errBody("bad signature"))
			return
		}
		sc := &signedCall{w: w, r: r, l: l, reqMAC: h.MAC, body: body, isTLS: isTLS}
		f.mu.Lock()
		// The link was removed while this request was checked (between
		// steps 2 and 4): Tailgate still has the key, so the 410 is signed.
		if f.removeNext {
			f.removeNext = false
			k := hex.EncodeToString(l.idPub)
			delete(f.links, k)
			if s := f.streams[k]; s != nil {
				s.close()
				delete(f.streams, k)
			}
			f.reqs = append(f.reqs, Request{r.Method, r.URL.RequestURI(), h.Seq, isTLS, 410})
			f.mu.Unlock()
			sc.json(410, errBody("unknown link"))
			return
		}
		// 4. seq > seq_in (before the transport: a replay is stale on
		// either port).
		if h.Seq <= l.seqIn {
			seqIn := l.seqIn
			f.reqs = append(f.reqs, Request{r.Method, r.URL.RequestURI(), h.Seq, isTLS, 409})
			f.mu.Unlock()
			sc.json(409, errBody("stale seq", "seq_in", seqIn))
			return
		}
		// 5. seq accepted and stored (a 426 below uses it up too).
		l.seqIn = h.Seq
		// 6. the transport is allowed. The 426 is signed and its seq is
		// used up: the app resends on TLS with a fresh one.
		if !isTLS && !(l.hostPlain && l.appPlain) {
			f.reqs = append(f.reqs, Request{r.Method, r.URL.RequestURI(), h.Seq, isTLS, 426})
			f.mu.Unlock()
			_, tlsPort := f.factsPorts()
			sc.json(426, errBody("this link is encrypted", "app_tls_port", tlsPort,
				"host_allows_plain", l.hostPlain, "app_allows_plain", l.appPlain))
			return
		}
		req := Request{r.Method, r.URL.RequestURI(), h.Seq, isTLS, 0}
		f.reqs = append(f.reqs, req) // recorded now: a stream answers for its whole life
		idx := len(f.reqs) - 1
		hook := f.onRequest
		hang := f.hang
		hangCh := f.hangCh
		retry := f.rateLimit
		f.rateLimit = 0
		f.mu.Unlock()
		if hook != nil {
			hook(req)
		}
		if hang {
			select {
			case <-r.Context().Done():
			case <-hangCh:
			}
			return
		}
		status := f.route(sc, retry)
		f.mu.Lock()
		if idx < len(f.reqs) {
			f.reqs[idx].Status = status
		}
		f.mu.Unlock()
	})
}

func hasScope(l *link, s string) bool {
	for _, x := range l.scopes {
		if x == s {
			return true
		}
	}
	return false
}

func (f *Fake) route(sc *signedCall, retry time.Duration) int {
	r := sc.r
	// 7. link rate.
	if retry > 0 {
		sc.w.Header().Set("Retry-After", strconv.Itoa(int(retry/time.Second)))
		sc.json(429, errBody("too many requests from this app link; try again shortly"))
		return 429
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodGet && path == "/api/v1/app/snapshot":
		if !hasScope(sc.l, "read") {
			sc.json(403, errBody("This app link can't read the board.", "field", "scopes"))
			return 403
		}
		f.mu.Lock()
		snap := f.snapshotForLocked(sc.l)
		f.mu.Unlock()
		sc.json(200, answerJSON(snap))
		return 200
	case r.Method == http.MethodGet && path == "/api/v1/app/stream":
		if !hasScope(sc.l, "read") {
			sc.json(403, errBody("This app link can't read the board.", "field", "scopes"))
			return 403
		}
		f.serveStream(sc)
		return 200
	case r.Method == http.MethodPost && path == "/api/v1/app/dial":
		return f.serveDial(sc)
	case r.Method == http.MethodPost && path == "/api/v1/app/transport":
		var tr tailgate.TransportRequest
		if json.Unmarshal(sc.body, &tr) != nil {
			sc.json(400, errBody("not a transport request", "field", "allow_plain"))
			return 400
		}
		f.mu.Lock()
		before := sc.l.hostPlain && sc.l.appPlain
		sc.l.appPlain = tr.AllowPlain
		after := sc.l.hostPlain && sc.l.appPlain
		sl := f.snapLink(sc.l)
		if before != after {
			if s := f.streams[hex.EncodeToString(sc.l.idPub)]; s != nil {
				s.close()
				delete(f.streams, hex.EncodeToString(sc.l.idPub))
			}
		}
		f.mu.Unlock()
		sc.json(200, answerJSON(tailgate.TransportResponse{Transport: sl.Transport, HostAllowsPlain: sl.HostAllowsPlain, AppAllowsPlain: sl.AppAllowsPlain}))
		return 200
	case r.Method == http.MethodPost && path == "/api/v1/app/unlink":
		f.mu.Lock()
		k := hex.EncodeToString(sc.l.idPub)
		delete(f.links, k)
		if s := f.streams[k]; s != nil {
			s.close()
			delete(f.streams, k)
		}
		f.mu.Unlock()
		sc.answer(204, nil, "")
		return 204
	}
	sc.json(404, errBody("no such route"))
	return 404
}

func validRef(s string) bool {
	if len(s) < 1 || len(s) > 32 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

// validBy is Tailgate's by check (apps.md §8.1 at ca66b76): name is 1–64
// Unicode code points of valid UTF-8, each unicode.IsPrint (so no controls
// and no spaces but the ASCII one), not all spaces.
func validBy(b tailgate.DialBy) (msg string, ok bool) {
	const badName = "by.name: 1 to 64 printable characters"
	if !utf8.ValidString(b.Name) || strings.TrimSpace(b.Name) == "" {
		return badName, false
	}
	n := 0
	for _, c := range b.Name {
		if !unicode.IsPrint(c) {
			return badName, false
		}
		n++
	}
	if n < 1 || n > 64 {
		return badName, false
	}
	if len(b.Callsign) > 12 {
		return "by.callsign: up to 12 of A-Z 0-9 /", false
	}
	for _, c := range b.Callsign {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '/') {
			return "by.callsign: up to 12 of A-Z 0-9 /", false
		}
	}
	return "", true
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// dialLimit is Tailgate's per-link dial rate: dials that rang, per minute.
const dialLimit = 6

const tooManyCalls = "Too many calls from this app; try again in a minute."

// retryAfterSecs is a Retry-After value of at least 1 s.
func retryAfterSecs(d time.Duration) string {
	n := int((d + time.Second - 1) / time.Second)
	if n < 1 {
		n = 1
	}
	return strconv.Itoa(n)
}

// serveDial is POST /api/v1/app/dial in Tailgate's check order (apps.md
// §8.1): ref, a repeated ref, by, from, to, the phone system, from's
// presence, the per-link rate, a dial in progress from from, then the
// dial itself (from busy → 409, else DialFunc, else 202).
func (f *Fake) serveDial(sc *signedCall) int {
	if !hasScope(sc.l, "dial") {
		sc.json(403, errBody("This app link can't place calls.", "field", "scopes"))
		return 403
	}
	refuse := func(status int, msg string, extra ...any) int {
		sc.json(status, errBody(msg, extra...))
		return status
	}
	var req tailgate.DialRequest
	if json.Unmarshal(sc.body, &req) != nil {
		return refuse(400, "invalid JSON")
	}
	if !validRef(req.Ref) {
		return refuse(400, "ref: 1 to 32 of A-Z a-z 0-9 _ -", "field", "ref")
	}
	linkID := hex.EncodeToString(sc.l.idPub)
	key := linkID + "/" + req.Ref
	now := f.opts.Now()

	f.mu.Lock()
	if a, ok := f.dialRefs[key]; ok && now.Sub(a.at) < 2*time.Minute {
		f.mu.Unlock()
		sc.json(a.status, a.body) // an accepted ref: the first answer again; dials nothing
		return a.status
	}
	if f.dialPending[key] {
		f.mu.Unlock()
		sc.w.Header().Set("Retry-After", "1")
		return refuse(429, "This request is still being answered; try again shortly.", "field", "ref")
	}
	f.dialPending[key] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		delete(f.dialPending, key)
		f.mu.Unlock()
	}()

	if msg, ok := validBy(req.By); !ok {
		return refuse(400, msg, "field", "by")
	}

	f.mu.Lock()
	snap := f.snap
	phoneOK := false
	for _, p := range snap.Phones {
		if p.Number == req.From && p.Enabled {
			phoneOK = true
		}
	}
	roleOK := false
	if snap.Event != nil && snap.Event.Active {
		for _, r := range snap.Roles {
			if r.Number == req.To {
				roleOK = true
			}
		}
	}
	pbxUp := snap.Node != nil && snap.Node.PbxUp
	offline := false
	for _, p := range snap.Presence {
		if p.Number == req.From && p.State == "offline" {
			offline = true
		}
	}
	busy := false
	for _, c := range snap.Calls {
		for _, p := range c.Parties {
			if p.Number == req.From {
				busy = true
			}
		}
	}
	// Dials that rang in the last minute on this link.
	var rang []time.Time
	for _, at := range f.dialRang[linkID] {
		if now.Sub(at) < time.Minute {
			rang = append(rang, at)
		}
	}
	f.dialRang[linkID] = rang
	fl, inFlight := f.inFlight[req.From]
	if inFlight && !now.Before(fl.until) {
		delete(f.inFlight, req.From) // Tailgate gave up on it: no_answer
		inFlight = false
	}
	f.mu.Unlock()

	switch {
	case !allDigits(req.From):
		return refuse(400, "That isn't a phone on this node.", "field", "from")
	case !phoneOK:
		return refuse(400, req.From+" isn't a phone on this node.", "field", "from")
	case !roleOK:
		return refuse(400, "Only role numbers can be called from an app.", "field", "to")
	case !pbxUp:
		return refuse(503, "The phone system is offline: use the radio net.")
	case offline:
		return refuse(422, req.From+" isn't registered: its phone is off or out of range.", "field", "from")
	case len(rang) >= dialLimit:
		sc.w.Header().Set("Retry-After", retryAfterSecs(rang[0].Add(time.Minute).Sub(now)))
		return refuse(429, tooManyCalls)
	case inFlight:
		sc.w.Header().Set("Retry-After", retryAfterSecs(fl.until.Sub(now)))
		return refuse(429, "A call from "+req.From+" is still in progress; try again when it ends.", "field", "from")
	}

	// The dial itself: a phone on a call is busy; DialFunc scripts the
	// rest (Dials records what reached the phone system).
	if busy {
		return refuse(409, req.From+" is on a call.", "field", "from")
	}
	f.mu.Lock()
	f.dials = append(f.dials, req)
	fn := f.dialFunc
	f.mu.Unlock()
	status, body := 0, any(nil)
	if fn != nil {
		status, body = fn(req)
	}
	if status == 0 {
		status, body = 202, tailgate.DialResponse{Ref: req.Ref, RingTimeout: 30}
	}
	b := answerJSON(body)
	if status == 202 {
		// Only an accepted ref is kept (2 min) and counts toward the rate;
		// from stays in flight until its final callfrom, or until Tailgate
		// gives up 15 s after ring_timeout.
		ring := 30
		if dr, ok := body.(tailgate.DialResponse); ok && dr.RingTimeout > 0 {
			ring = dr.RingTimeout
		}
		f.mu.Lock()
		f.dialRefs[key] = dialAnswer{status: status, body: b, at: now}
		f.dialRang[linkID] = append(f.dialRang[linkID], now)
		f.inFlight[req.From] = inFlightDial{ref: req.Ref, until: now.Add(time.Duration(ring)*time.Second + 15*time.Second)}
		f.mu.Unlock()
	}
	sc.json(status, b)
	return status
}

func (f *Fake) serveStream(sc *signedCall) {
	ping := 1
	if l := sc.l; l.hostPlain && l.appPlain {
		ping = 5
	}
	if p := sc.r.URL.Query().Get("ping"); p != "" {
		if n, err := strconv.Atoi(p); err == nil {
			ping = min(max(n, 1), 30)
		}
	}
	every := f.opts.PingEvery
	if every <= 0 {
		every = time.Duration(ping) * time.Second
	}
	k := hex.EncodeToString(sc.l.idPub)
	st := &stream{ch: make(chan pushed, 64), done: make(chan struct{}), reqMAC: sc.reqMAC}

	f.mu.Lock()
	if old := f.streams[k]; old != nil {
		old.close() // one stream per link
	}
	f.streams[k] = st
	f.streamCount++
	snap := f.snapshotForLocked(sc.l)
	f.mu.Unlock()

	sc.w.Header().Set("Content-Type", "text/event-stream")
	sc.w.Header().Set("Cache-Control", "no-store")
	sc.answer(200, nil, "")
	flusher, _ := sc.w.(http.Flusher)
	var seq int64
	write := func(topic string, data []byte) bool {
		f.mu.Lock()
		if f.muted {
			f.mu.Unlock()
			return true // silent, still connected
		}
		seq++
		if f.skipNext {
			seq++
			f.skipNext = false
		}
		if f.repeatNext && seq > 1 {
			seq--
			f.repeatNext = false
		}
		forge := f.forgeNext
		f.forgeNext = false
		f.mu.Unlock()
		line := tailgate.FrameLine(sc.l.linkKey, st.reqMAC, seq, topic, data)
		if forge {
			line = forgeMAC(line)
		}
		if _, err := fmt.Fprintf(sc.w, "event: %s\ndata: %s\n\n", topic, line); err != nil {
			return false
		}
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	hello := frameJSON(struct {
		Node     string            `json:"node"`
		PingMs   int               `json:"ping_ms"`
		Snapshot tailgate.Snapshot `json:"snapshot"`
	}{f.opts.Name, ping * 1000, snap})
	if !write(tailgate.TopicHello, hello) {
		return
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-sc.r.Context().Done():
			return
		case <-st.done:
			return
		case p := <-st.ch:
			if !write(p.topic, p.data) {
				return
			}
		case <-tick.C:
			if !write(tailgate.TopicPing, frameJSON(tailgate.Ping{AsOf: f.opts.Now().Unix()})) {
				return
			}
		}
	}
}

// forgeMAC flips one bit of the frame MAC (keeps it valid base64).
func forgeMAC(line []byte) []byte {
	i := bytes.LastIndex(line, []byte(`"mac":"`))
	if i < 0 {
		return line
	}
	out := append([]byte{}, line...)
	j := i + len(`"mac":"`)
	mac, err := b64.DecodeString(string(out[j : len(out)-2]))
	if err != nil {
		return line
	}
	mac[0] ^= 1
	return append(out[:j], []byte(b64.EncodeToString(mac)+`"}`)...)
}

// --- pairing helper for tests ---

// Pair links an app to the fake with tailgate.Pairer (the real client
// pairing code) and stores the link in st. allowPlain is the app's own
// plain switch.
func (f *Fake) Pair(t testing.TB, st store.Store, id ed25519.PrivateKey, allowPlain bool) store.TailgateLink {
	t.Helper()
	f.ShowCode()
	p := &tailgate.Pairer{Identity: id, Name: "NYMERIA-TEST", Version: "test", AllowPlain: allowPlain}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pd, err := p.Hello(ctx, f.APIURL(), f.Code())
	if err != nil {
		t.Fatalf("pair hello: %v", err)
	}
	paired, err := pd.Confirm(ctx)
	if err != nil {
		t.Fatalf("pair confirm: %v", err)
	}
	l := paired.Link(f.Address(), f.Host(), "test", time.Now())
	if err := st.CreateTailgateLink(l); err != nil {
		t.Fatal(err)
	}
	return l
}
