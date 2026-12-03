package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/config"
	"github.com/narvel/nymeria/internal/message"
	"github.com/narvel/nymeria/internal/server/ws"
	"github.com/narvel/nymeria/internal/session"
	"github.com/narvel/nymeria/internal/station"
	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
	"github.com/narvel/nymeria/internal/transport"
)

// Admin Tailgate settings API (#123, #124), end to end against the fake
// Tailgate.

var tgSettingsSalt = bytes.Repeat([]byte{0x5A}, 16)

type tgSettingsEnv struct {
	srv   *Server
	db    *store.SQLiteStore
	sess  *session.MemoryManager
	svc   *tailgate.Service
	admin string
}

// newTailgateSettingsServer builds a server with a real store and a started
// Tailgate service on the real (signed, streaming) client. No link yet.
func newTailgateSettingsServer(t *testing.T) *tgSettingsEnv {
	t.Helper()
	tracker := station.NewMemoryTracker(config.StationConfig{Callsign: "N0CALL", TrackMaxPoints: 10, StaleTimeout: time.Hour})
	db := store.NewSQLiteStore(filepath.Join(t.TempDir(), "test.db"))
	if err := db.Init(); err != nil {
		t.Fatalf("store init: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	svc := tailgate.NewService(tailgate.ServiceConfig{
		Store: db, Version: "test", InstallName: "NYMERIA-N0CALL", HTTPTimeout: 3 * time.Second,
		Backoff: func(int) time.Duration { return 20 * time.Millisecond }, RevokedRetry: 50 * time.Millisecond,
	})
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	sessMgr := session.NewMemoryManager(session.MemoryManagerConfig{InactivityTimeout: 30 * time.Minute})
	srv := New(tracker, transport.NewManager(), message.Engine(nil), db, WithSessionManager(sessMgr), WithTailgate(svc))
	_, admin := userWithRole(t, sessMgr, "Maria", session.RoleAdmin)
	return &tgSettingsEnv{srv: srv, db: db, sess: sessMgr, svc: svc, admin: admin}
}

type tgErr struct {
	Error string `json:"error"`
	Code  string `json:"code"`
	Field string `json:"field"`
}

func decodeTG[T any](t *testing.T, body []byte) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("decode %T: %v (%s)", v, err, body)
	}
	return v
}

var tgSettingsRoutes = []struct{ method, path string }{
	{http.MethodGet, "/api/settings/tailgate"},
	{http.MethodPost, "/api/settings/tailgate/preview"},
	{http.MethodPost, "/api/settings/tailgate/preview/abc/confirm"},
	{http.MethodDelete, "/api/settings/tailgate"},
	{http.MethodPost, "/api/settings/tailgate/check"},
	{http.MethodPut, "/api/settings/tailgate/transport"},
}

func TestTailgateSettingsRoleMatrix(t *testing.T) {
	env := newTailgateSettingsServer(t)
	tokens := map[session.Role]string{}
	for _, r := range []session.Role{session.RoleObserver, session.RolePlotter, session.RoleOperator} {
		_, tok := userWithRole(t, env.sess, "U"+string(r), r)
		tokens[r] = tok
	}
	for _, rt := range tgSettingsRoutes {
		if w := doJSON(t, env.srv, rt.method, rt.path, "", map[string]any{}); w.Code != http.StatusUnauthorized {
			t.Errorf("%s %s no session: %d, want 401", rt.method, rt.path, w.Code)
		}
		for role, tok := range tokens {
			if w := doJSON(t, env.srv, rt.method, rt.path, tok, map[string]any{}); w.Code != http.StatusForbidden {
				t.Errorf("%s %s as %s: %d, want 403", rt.method, rt.path, role, w.Code)
			}
		}
		w := doJSON(t, env.srv, rt.method, rt.path, env.admin, map[string]any{})
		if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden || w.Code == http.StatusNotFound && !strings.Contains(w.Body.String(), `"code"`) {
			t.Errorf("%s %s as admin: %d %s", rt.method, rt.path, w.Code, w.Body)
		}
	}
}

func TestTailgateSettingsNotConfigured(t *testing.T) {
	srv, _, sessMgr := newTestNetServer(t)
	_, tok := userWithRole(t, sessMgr, "Admin", session.RoleAdmin)
	for _, rt := range tgSettingsRoutes {
		w := doJSON(t, srv, rt.method, rt.path, tok, map[string]any{})
		if w.Code != http.StatusServiceUnavailable || decodeTG[tgErr](t, w.Body.Bytes()).Code != "not_configured" {
			t.Errorf("%s %s: %d %s", rt.method, rt.path, w.Code, w.Body)
		}
	}
}

func TestTailgateSettingsUnlinkedViews(t *testing.T) {
	env := newTailgateSettingsServer(t)
	w := doJSON(t, env.srv, http.MethodGet, "/api/settings/tailgate", env.admin, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET: %d %s", w.Code, w.Body)
	}
	v := decodeTG[tailgate.SettingsView](t, w.Body.Bytes())
	if v.Linked || v.Link.State != tailgate.LinkUnlinked {
		t.Errorf("view = %s", w.Body)
	}
	nullable := map[string]bool{"pairedAt": true, "event": true, "lastFrameAt": true, "lastHelloAt": true}
	var nulls []string
	var raw any
	json.Unmarshal(w.Body.Bytes(), &raw)
	findNulls(raw, "", &nulls)
	for _, p := range nulls {
		if !nullable[p[strings.LastIndex(p, ".")+1:]] {
			t.Errorf("null at %s: %s", p, w.Body)
		}
	}
	for _, rt := range []struct{ method, path string }{
		{http.MethodPost, "/api/settings/tailgate/check"},
		{http.MethodPut, "/api/settings/tailgate/transport"},
	} {
		w := doJSON(t, env.srv, rt.method, rt.path, env.admin, map[string]any{"usePlain": true})
		if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusConflict || e.Code != "not_linked" || e.Error == "" {
			t.Errorf("%s %s unlinked: %d %s", rt.method, rt.path, w.Code, w.Body)
		}
	}
	w = doJSON(t, env.srv, http.MethodDelete, "/api/settings/tailgate", env.admin, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok":true`) {
		t.Errorf("DELETE unlinked: %d %s", w.Code, w.Body)
	}
	w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview/nope/confirm", env.admin, nil)
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusUnprocessableEntity || e.Code != "code_expired" {
		t.Errorf("confirm unknown preview: %d %s", w.Code, w.Body)
	}
	w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview", env.admin, map[string]any{"address": "x y", "code": "1"})
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusBadRequest || e.Code != "bad_address" || e.Field != "address" {
		t.Errorf("bad address: %d %s", w.Code, w.Body)
	}
	r := doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview", env.admin, nil)
	if r.Code != http.StatusBadRequest {
		t.Errorf("empty body: %d %s", r.Code, r.Body)
	}
}

func TestTailgateSettingsWrongCodeThroughAPI(t *testing.T) {
	env := newTailgateSettingsServer(t)
	f := tailgatetest.New(t, tailgatetest.Options{})
	w := doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview", env.admin, map[string]any{"address": f.Address(), "code": "1111 2222 3333"})
	if w.Code != http.StatusOK {
		t.Fatalf("preview: %d %s", w.Code, w.Body)
	}
	pv := decodeTG[tailgate.PreviewView](t, w.Body.Bytes())
	w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview/"+pv.PreviewID+"/confirm", env.admin, nil)
	e := decodeTG[tgErr](t, w.Body.Bytes())
	if w.Code != http.StatusUnprocessableEntity || e.Code != "wrong_code" || e.Field != "code" ||
		e.Error != "Wrong code (2 tries left). Ask for a new one if it keeps failing." {
		t.Errorf("wrong code: %d %s", w.Code, w.Body)
	}
}

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func b64url(b []byte) string                   { return base64.URLEncoding.EncodeToString(b) }

func (s *syncBuf) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// TestTailgateSettingsEndToEndNeverLeaksKeys walks the whole admin flow
// through the API and asserts that no response body, WebSocket message or
// log line carries the link key, the identity seed, K or the code.
func TestTailgateSettingsEndToEndNeverLeaksKeys(t *testing.T) {
	logs := &syncBuf{}
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	env := newTailgateSettingsServer(t)
	f := tailgatetest.New(t, tailgatetest.Options{Salt: tgSettingsSalt})
	client := &ws.Client{ID: "c1", UserID: "u1", Send: make(chan []byte, 1024)}
	env.srv.hub.Register(client)
	defer env.srv.hub.Unregister(client)

	var bodies [][]byte
	call := func(method, path string, body any, want int) []byte {
		t.Helper()
		w := doJSON(t, env.srv, method, path, env.admin, body)
		bodies = append(bodies, append([]byte{}, w.Body.Bytes()...))
		if w.Code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, want, w.Body)
		}
		return w.Body.Bytes()
	}

	// Look up, then pair.
	pv := decodeTG[tailgate.PreviewView](t, call(http.MethodPost, "/api/settings/tailgate/preview",
		map[string]any{"address": f.Address(), "code": f.Code(), "usePlain": false}, http.StatusOK))
	if pv.PreviewID == "" || len(pv.CheckNumber) != 7 || pv.Peer.Name != "tg-ride" || !pv.Transport.Encrypted || pv.Scopes == nil {
		t.Errorf("preview = %+v", pv)
	}
	v := decodeTG[tailgate.SettingsView](t, call(http.MethodPost, "/api/settings/tailgate/preview/"+pv.PreviewID+"/confirm", nil, http.StatusOK))
	if !v.Linked || v.Name != "tg-ride" || v.PairedBy != "Maria" || v.CheckNumber != pv.CheckNumber || !v.Transport.Encrypted {
		t.Errorf("after confirm = %+v", v)
	}

	// The link streams; the state endpoint shows it.
	deadline := time.Now().Add(5 * time.Second)
	for {
		b := call(http.MethodGet, "/api/tailgate/state", nil, http.StatusOK)
		if strings.Contains(string(b), `"state":"ok"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never ok: %s", b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	v = decodeTG[tailgate.SettingsView](t, call(http.MethodGet, "/api/settings/tailgate", nil, http.StatusOK))
	if v.Link.State != tailgate.LinkOK || v.Fingerprint != tailgate.Fingerprint(f.HostIDPub()) || v.Transport.CertPin != tailgate.PinDisplay(f.Pin()) {
		t.Errorf("GET settings = %+v", v)
	}

	// Check now.
	chk := decodeTG[struct {
		Link tailgate.LinkView `json:"link"`
	}](t, call(http.MethodPost, "/api/settings/tailgate/check", nil, http.StatusOK))
	if chk.Link.RttMs <= 0 || chk.Link.State != tailgate.LinkOK {
		t.Errorf("check = %+v", chk.Link)
	}

	// Plain HTTP: Tailgate keeps the link encrypted → a notice, not an error.
	v = decodeTG[tailgate.SettingsView](t, call(http.MethodPut, "/api/settings/tailgate/transport", map[string]any{"usePlain": true}, http.StatusOK))
	if !v.Transport.Encrypted || !v.Transport.UsePlain || v.Transport.Notice != "Tailgate keeps this link encrypted. Ask its admin to allow plain HTTP, or stay encrypted." {
		t.Errorf("transport = %+v", v.Transport)
	}
	v = decodeTG[tailgate.SettingsView](t, call(http.MethodPut, "/api/settings/tailgate/transport", map[string]any{"usePlain": false}, http.StatusOK))
	if v.Transport.UsePlain || v.Transport.Notice != "" {
		t.Errorf("transport off = %+v", v.Transport)
	}

	// Collect the secrets while the link still exists.
	l, err := env.db.LoadTailgateLink()
	if err != nil || l == nil {
		t.Fatalf("link: %v", err)
	}
	seed, err := env.db.LoadTailgateIdentity()
	if err != nil || len(seed) == 0 {
		t.Fatalf("identity: %v", err)
	}
	secrets := map[string][]byte{
		"link key": l.LinkKey,
		"seed":     seed,
		"K":        tailgate.DeriveK(f.Code(), tgSettingsSalt),
	}
	appPub := ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
	if fk := f.LinkKey(appPub); !bytes.Equal(fk, l.LinkKey) {
		t.Fatal("Nymeria's stored link key differs from Tailgate's")
	}

	// Unlink: Tailgate is told, the link is gone.
	del := call(http.MethodDelete, "/api/settings/tailgate", nil, http.StatusOK)
	d := decodeTG[struct {
		OK           bool `json:"ok"`
		TailgateTold bool `json:"tailgateTold"`
		Linked       bool `json:"linked"`
	}](t, del)
	if !d.OK || !d.TailgateTold || d.Linked {
		t.Errorf("DELETE = %s", del)
	}
	v = decodeTG[tailgate.SettingsView](t, call(http.MethodGet, "/api/settings/tailgate", nil, http.StatusOK))
	if v.Linked || v.Link.State != tailgate.LinkUnlinked {
		t.Errorf("after DELETE = %+v", v)
	}
	if l, _ := env.db.LoadTailgateLink(); l != nil {
		t.Error("link row kept after DELETE")
	}

	// Gather what browsers got over the WebSocket.
	var wsMsgs [][]byte
	sawLink := false
	for done := false; !done; {
		select {
		case m := <-client.Send:
			wsMsgs = append(wsMsgs, m)
			if strings.Contains(string(m), `"type":"tailgate_`) {
				sawLink = true
			}
		case <-time.After(200 * time.Millisecond):
			done = true
		}
	}
	if !sawLink {
		t.Error("no tailgate_* WebSocket message during the flow")
	}

	if !strings.Contains(logs.String(), "tailgate: linked to tg-ride by Maria") {
		t.Errorf("log capture saw nothing of the flow: %q", logs.String())
	}
	all := map[string][][]byte{"response": bodies, "ws": wsMsgs, "log": {[]byte(logs.String())}}
	for name, secret := range secrets {
		if len(secret) == 0 {
			t.Fatalf("%s is empty", name)
		}
		encs := []string{hexString(secret), strings.ToUpper(hexString(secret)), b64std(secret), b64raw(secret),
			strings.TrimRight(b64url(secret), "=")}
		for where, list := range all {
			for _, b := range list {
				for _, enc := range encs {
					if strings.Contains(string(b), enc) {
						t.Errorf("%s leaks the %s", where, name)
					}
				}
			}
		}
	}
	for where, list := range all {
		for _, b := range list {
			if strings.Contains(string(b), f.Code()) {
				t.Errorf("%s leaks the app code", where)
			}
		}
	}
}

func TestTailgateSettingsDeleteWhenTailgateDown(t *testing.T) {
	env := newTailgateSettingsServer(t)
	f := tailgatetest.New(t, tailgatetest.Options{})
	w := doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview", env.admin, map[string]any{"address": f.Address(), "code": f.Code()})
	pv := decodeTG[tailgate.PreviewView](t, w.Body.Bytes())
	if w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview/"+pv.PreviewID+"/confirm", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", w.Code, w.Body)
	}
	f.Close()
	start := time.Now()
	w = doJSON(t, env.srv, http.MethodDelete, "/api/settings/tailgate", env.admin, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tailgateTold":false`) || !strings.Contains(w.Body.String(), `"linked":false`) {
		t.Errorf("DELETE: %d %s", w.Code, w.Body)
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("DELETE took %v", time.Since(start))
	}
	if l, _ := env.db.LoadTailgateLink(); l != nil {
		t.Error("link kept")
	}
}

func TestTailgateSettingsCertChangedThroughAPI(t *testing.T) {
	env := newTailgateSettingsServer(t)
	f := tailgatetest.New(t, tailgatetest.Options{})
	w := doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview", env.admin, map[string]any{"address": f.Address(), "code": f.Code()})
	pv := decodeTG[tailgate.PreviewView](t, w.Body.Bytes())
	if w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/preview/"+pv.PreviewID+"/confirm", env.admin, nil); w.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", w.Code, w.Body)
	}
	l, _ := env.db.LoadTailgateLink()
	l.TLSPin = append([]byte{0x7C, 0x2E, 0x91, 0xAB}, l.TLSPin[4:]...)
	if err := env.db.CreateTailgateLink(*l); err != nil {
		t.Fatal(err)
	}
	env.svc.Reload()
	const copy = "TG-RIDE's certificate changed (was 7C2E-91AB). Nymeria stopped using the link. Pair again if you expected that."
	w = doJSON(t, env.srv, http.MethodPost, "/api/settings/tailgate/check", env.admin, nil)
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusConflict || e.Code != "cert_changed" || e.Error != copy {
		t.Errorf("check: %d %s", w.Code, w.Body)
	}
	w = doJSON(t, env.srv, http.MethodPut, "/api/settings/tailgate/transport", env.admin, map[string]any{"usePlain": true})
	if e := decodeTG[tgErr](t, w.Body.Bytes()); w.Code != http.StatusConflict || e.Code != "cert_changed" {
		t.Errorf("transport: %d %s", w.Code, w.Body)
	}
	v := decodeTG[tailgate.SettingsView](t, doJSON(t, env.srv, http.MethodGet, "/api/settings/tailgate", env.admin, nil).Body.Bytes())
	if v.Link.State != tailgate.LinkStopped || v.Warning != copy {
		t.Errorf("settings = %+v", v)
	}
}
