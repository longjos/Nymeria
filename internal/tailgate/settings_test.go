package tailgate_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
	"github.com/narvel/nymeria/internal/tailgate"
	"github.com/narvel/nymeria/internal/tailgate/tailgatetest"
)

// Admin settings on the service (#123, #124): preview, confirm, check,
// transport and unlink, against the fake Tailgate.

type stepClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *stepClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *stepClock) Add(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// unlinkedService starts a service with no link (as a fresh Nymeria).
func unlinkedService(t *testing.T, mutate func(*tailgate.ServiceConfig)) (*tailgate.Service, *store.SQLiteStore) {
	t.Helper()
	st := newStore(t)
	cfg := tailgate.ServiceConfig{Store: st, Version: "test", InstallName: "NYMERIA-N0CALL", Backoff: fastBackoff,
		RevokedRetry: 50 * time.Millisecond, HTTPTimeout: 3 * time.Second}
	if mutate != nil {
		mutate(&cfg)
	}
	svc := tailgate.NewService(cfg)
	if err := svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Stop)
	return svc, st
}

func settingsErr(t *testing.T, err error) *tailgate.SettingsError {
	t.Helper()
	var se *tailgate.SettingsError
	if !errors.As(err, &se) {
		t.Fatalf("error %v (%T) is not a *SettingsError", err, err)
	}
	return se
}

var reCheckDisplay = regexp.MustCompile(`^[0-9]{3} [0-9]{3}$`)

func TestSettingsPairFlow(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, st := unlinkedService(t, nil)
	ctx := context.Background()

	if v := svc.Settings(); v.Linked || v.Link.State != tailgate.LinkUnlinked || v.Scopes == nil {
		t.Fatalf("fresh settings = %+v", v)
	}

	pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: "0482 1393-0672"})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	if len(pv.PreviewID) != 32 || !reCheckDisplay.MatchString(pv.CheckNumber) {
		t.Errorf("preview id %q check %q", pv.PreviewID, pv.CheckNumber)
	}
	if pv.Peer.Name != "tg-ride" || pv.Peer.Prefix != "445" || pv.Peer.Version != "0.9.0" ||
		pv.Peer.Fingerprint != tailgate.Fingerprint(f.HostIDPub()) || pv.Peer.CertPin != tailgate.PinDisplay(f.Pin()) {
		t.Errorf("peer = %+v", pv.Peer)
	}
	if len(pv.Scopes) != 2 || pv.Scopes[0] != "read" || pv.Scopes[1] != "dial" {
		t.Errorf("scopes = %v", pv.Scopes)
	}
	if !pv.Transport.Encrypted || pv.Transport.UsePlain || pv.Transport.PeerAllowsPlain || pv.KeyChanged != nil {
		t.Errorf("transport %+v keyChanged %+v", pv.Transport, pv.KeyChanged)
	}
	if pv.ExpiresAt.IsZero() {
		t.Error("no expiry")
	}
	if svc.Linked() {
		t.Fatal("a preview must not link")
	}

	v, err := svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
	if err != nil {
		t.Fatalf("confirm: %v", err)
	}
	if !v.Linked || v.Name != "tg-ride" || v.Address != f.Address() || v.PairedBy != "Maria" || v.PairedAt == nil ||
		v.CheckNumber != pv.CheckNumber || v.Fingerprint != pv.Peer.Fingerprint || !v.Transport.Encrypted ||
		v.Transport.CertPin != pv.Peer.CertPin || v.Transport.UsePlain {
		t.Errorf("settings after confirm = %+v", v)
	}
	l, _ := st.LoadTailgateLink()
	if l == nil || l.PairedBy != "Maria" || l.AppTLSPort != f.TLSPort() {
		t.Fatalf("stored link = %+v", l)
	}
	waitFor(t, "stream ok", stateIs(svc, tailgate.LinkOK))
	if v := svc.Settings(); v.Link.State != tailgate.LinkOK || v.Warning != "" {
		t.Errorf("settings once streaming = %+v", v)
	}

	// A preview is single-use.
	_, err = svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
	if se := settingsErr(t, err); se.Code != "code_expired" {
		t.Errorf("second confirm code = %s", se.Code)
	}

	// Check now measures a round trip.
	lv, err := svc.Check(ctx)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	if lv.RttMs <= 0 || lv.State != tailgate.LinkOK {
		t.Errorf("check link = %+v", lv)
	}
}

func TestSettingsPreviewErrors(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"name":"tg-old","api_port":8470,"pairing":[1]}` + "\n"))
	}))
	t.Cleanup(old.Close)
	dead := httptest.NewServer(http.NotFoundHandler())
	deadAddr := dead.Listener.Addr().String()
	dead.Close()
	closed := tailgatetest.New(t, tailgatetest.Options{})
	closed.Pair(t, newStore(t), appKey(9), false) // uses the code up

	svc, _ := unlinkedService(t, nil)
	tests := []struct {
		name, addr, code, want, msg string
	}{
		{"junk address", "http://x/y", f.Code(), "bad_address", ""},
		{"short code", f.Address(), "1234", "bad_code", "The code is 12 digits."},
		{"unreachable", deadAddr, f.Code(), "unreachable", "Can't reach " + deadAddr + "."},
		{"old tailgate", old.Listener.Addr().String(), f.Code(), "old_tailgate", "This Tailgate can't link apps yet (no `apps` in /.well-known/tailgate)."},
		{"code closed", closed.Address(), closed.Code(), "code_expired", "That code has expired or was used. Show a new one in Tailgate → Connections → Apps."},
	}
	for _, tt := range tests {
		_, err := svc.Preview(context.Background(), tailgate.PreviewRequest{Address: tt.addr, Code: tt.code})
		se := settingsErr(t, err)
		if se.Code != tt.want || (tt.msg != "" && se.Message != tt.msg) {
			t.Errorf("%s: got %s %q", tt.name, se.Code, se.Message)
		}
	}
}

// TestSettingsStoresBoardLocation: the "Open Tailgate board" URL comes from
// discovery's web_port and web_path (apps.md §2 at ca66b76), read at
// look-up and kept with the link; an older Tailgate without them gets
// api_port and "/".
func TestSettingsStoresBoardLocation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		opts tailgatetest.Options
		want func(f *tailgatetest.Fake) string
	}{
		{"own web port and path", tailgatetest.Options{WebPort: 8480, WebPath: "/board/"},
			func(f *tailgatetest.Fake) string { return "http://" + f.Host() + ":8480/board/" }},
		{"today's default", tailgatetest.Options{},
			func(f *tailgatetest.Fake) string { return "http://" + f.Address() + "/" }},
		{"older tailgate", tailgatetest.Options{NoWebLocation: true},
			func(f *tailgatetest.Fake) string { return "http://" + f.Address() + "/" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := tailgatetest.New(t, tc.opts)
			svc, _ := unlinkedService(t, nil)
			ctx := context.Background()
			pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: tailgatetest.DefaultCode})
			if err != nil {
				t.Fatalf("preview: %v", err)
			}
			if _, err := svc.ConfirmPreview(ctx, pv.PreviewID, "Maria"); err != nil {
				t.Fatalf("confirm: %v", err)
			}
			if got, want := svc.BoardURL(), tc.want(f); got != want {
				t.Errorf("BoardURL = %q, want %q", got, want)
			}
		})
	}
}

func TestSettingsWrongCode(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, _ := unlinkedService(t, nil)
	ctx := context.Background()
	want := []struct{ code, msg string }{
		{"wrong_code", "Wrong code (2 tries left). Ask for a new one if it keeps failing."},
		{"wrong_code", "Wrong code (1 try left). Ask for a new one if it keeps failing."},
		{"code_expired", "That code has expired or was used. Show a new one in Tailgate → Connections → Apps."},
	}
	for i, w := range want {
		pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: "111122223333"})
		if err != nil {
			t.Fatalf("try %d preview: %v", i, err)
		}
		_, err = svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
		se := settingsErr(t, err)
		if se.Code != w.code || se.Message != w.msg || se.Field != "code" {
			t.Errorf("try %d: %s %q field %q", i, se.Code, se.Message, se.Field)
		}
		// Tailgate burnt that session: the preview is gone.
		_, err = svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
		if se := settingsErr(t, err); se.Code != "code_expired" {
			t.Errorf("try %d: preview kept after a wrong code (%s)", i, se.Code)
		}
	}
	if svc.Linked() {
		t.Error("linked after wrong codes")
	}
}

func TestSettingsPreviewExpiryAndCap(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	clk := &stepClock{now: time.Unix(1764770000, 0)}
	svc, _ := unlinkedService(t, func(c *tailgate.ServiceConfig) { c.Clock = clk.Now; c.TickInterval = time.Hour })
	ctx := context.Background()

	pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: f.Code()})
	if err != nil {
		t.Fatal(err)
	}
	if got := pv.ExpiresAt.Sub(clk.Now()); got != 110*time.Second {
		t.Errorf("expires in %v, want 110s", got)
	}
	clk.Add(111 * time.Second)
	_, err = svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
	if se := settingsErr(t, err); se.Code != "code_expired" {
		t.Errorf("expired preview: %s", se.Code)
	}

	// At most 4 kept: the oldest goes first.
	var ids []string
	for range 5 {
		p, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: f.Code()})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.PreviewID)
		clk.Add(time.Second)
	}
	_, err = svc.ConfirmPreview(ctx, ids[0], "Maria")
	if se := settingsErr(t, err); se.Code != "code_expired" {
		t.Errorf("evicted preview: %s", se.Code)
	}
	if _, err := svc.ConfirmPreview(ctx, ids[4], "Maria"); err != nil {
		t.Errorf("newest preview: %v", err)
	}
}

func TestSettingsPreviewKeyChanged(t *testing.T) {
	t.Parallel()
	a := tailgatetest.New(t, tailgatetest.Options{})
	b := tailgatetest.New(t, tailgatetest.Options{})
	svc, _, _ := linkedService(t, a, false, nil)
	ctx := context.Background()

	a.ShowCode()
	same, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: a.Address(), Code: a.Code()})
	if err != nil {
		t.Fatal(err)
	}
	if same.KeyChanged != nil {
		t.Errorf("same node warned: %+v", same.KeyChanged)
	}
	other, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: b.Address(), Code: b.Code()})
	if err != nil {
		t.Fatal(err)
	}
	was := tailgate.Fingerprint(a.HostIDPub())
	if other.KeyChanged == nil || other.KeyChanged.Was != was ||
		other.KeyChanged.Message != "TG-RIDE has a new key (was "+was+"). Pair again only if you expected that." {
		t.Errorf("keyChanged = %+v", other.KeyChanged)
	}
	if same.Replaces != "" || other.Replaces != "" {
		t.Errorf("replaces for the same node: %q, %q", same.Replaces, other.Replaces)
	}

	// A different Tailgate (other name, other address) is not a key change:
	// the preview says the link to the old one will be replaced.
	c := tailgatetest.New(t, tailgatetest.Options{Name: "tg-base"})
	diff, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: c.Address(), Code: c.Code()})
	if err != nil {
		t.Fatal(err)
	}
	if diff.KeyChanged != nil || diff.Replaces != "tg-ride" {
		t.Errorf("different node: keyChanged %+v replaces %q", diff.KeyChanged, diff.Replaces)
	}
}

// Pairing a different Tailgate tells the old one (best effort) so it does
// not keep a dead app link in one of its slots.
func TestSettingsRepairUnlinksOldTailgate(t *testing.T) {
	t.Parallel()
	a := tailgatetest.New(t, tailgatetest.Options{})
	b := tailgatetest.New(t, tailgatetest.Options{Name: "tg-base"})
	svc, _, id := linkedService(t, a, false, nil)
	waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
	ctx := context.Background()

	pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: b.Address(), Code: b.Code()})
	if err != nil {
		t.Fatal(err)
	}
	v, err := svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
	if err != nil || v.Name != "tg-base" {
		t.Fatalf("confirm: %+v %v", v, err)
	}
	waitFor(t, "old tailgate unlinked", func() bool { return !a.Linked(pubOf(id)) })
	if !b.Linked(pubOf(id)) {
		t.Error("new tailgate not linked")
	}
	waitFor(t, "stream ok", stateIs(svc, tailgate.LinkOK))
}

// A confirm that failed retryably after Stop must not keep the preview
// (it holds K and the code).
func TestSettingsConfirmAfterStop(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, _ := unlinkedService(t, nil)
	ctx := context.Background()
	pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: f.Code()})
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	svc.Stop()
	if _, err := svc.ConfirmPreview(ctx, pv.PreviewID, "Maria"); err == nil {
		t.Fatal("confirm against a closed Tailgate succeeded")
	}
	if n := svc.PreviewCount(); n != 0 {
		t.Errorf("%d previews kept after Stop", n)
	}
}

func TestSettingsUsePlainPreview(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
	svc, st := unlinkedService(t, nil)
	ctx := context.Background()
	pv, err := svc.Preview(ctx, tailgate.PreviewRequest{Address: f.Address(), Code: f.Code(), UsePlain: true})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Transport.Encrypted || !pv.Transport.UsePlain || !pv.Transport.PeerAllowsPlain {
		t.Errorf("transport = %+v", pv.Transport)
	}
	v, err := svc.ConfirmPreview(ctx, pv.PreviewID, "Maria")
	if err != nil {
		t.Fatal(err)
	}
	if v.Transport.Encrypted || !v.Transport.UsePlain {
		t.Errorf("settings transport = %+v", v.Transport)
	}
	if l, _ := st.LoadTailgateLink(); l == nil || !l.AppAllowsPlain || !l.HostAllowsPlain {
		t.Errorf("stored = %+v", l)
	}
}

func TestSettingsSetUsePlain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("tailgate refuses plain", func(t *testing.T) {
		t.Parallel()
		f := tailgatetest.New(t, tailgatetest.Options{})
		svc, st, _ := linkedService(t, f, false, nil)
		waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
		v, err := svc.SetUsePlain(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		if !v.Transport.Encrypted || !v.Transport.UsePlain || v.Transport.PeerAllowsPlain ||
			v.Transport.Notice != "Tailgate keeps this link encrypted. Ask its admin to allow plain HTTP, or stay encrypted." {
			t.Errorf("transport = %+v", v.Transport)
		}
		if l, _ := st.LoadTailgateLink(); !l.AppAllowsPlain || l.HostAllowsPlain {
			t.Errorf("stored = %+v", l)
		}
		v, err = svc.SetUsePlain(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		if v.Transport.UsePlain || v.Transport.Notice != "" {
			t.Errorf("off: %+v", v.Transport)
		}
	})

	t.Run("both allow plain", func(t *testing.T) {
		t.Parallel()
		f := tailgatetest.New(t, tailgatetest.Options{HostAllowsPlain: true})
		svc, _, _ := linkedService(t, f, false, nil)
		waitFor(t, "ok on tls", stateIs(svc, tailgate.LinkOK))
		v, err := svc.SetUsePlain(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		if v.Transport.Encrypted || !v.Transport.UsePlain || !v.Transport.PeerAllowsPlain || v.Transport.Notice != "" {
			t.Errorf("transport = %+v", v.Transport)
		}
		// Tailgate closed the stream; Nymeria reconnects on plain HTTP.
		waitFor(t, "plain stream", func() bool {
			for _, r := range f.Requests() {
				if r.Target == "/api/v1/app/stream?ping=5" && !r.TLS {
					return true
				}
			}
			return false
		})
		waitFor(t, "ok on plain", func() bool { s := svc.State(); return s.Link.State == tailgate.LinkOK && !s.Link.Encrypted })
		v, err = svc.SetUsePlain(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		if !v.Transport.Encrypted || v.Transport.UsePlain {
			t.Errorf("back to tls: %+v", v.Transport)
		}
	})
}

func TestSettingsCertChangedAndRecovery(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, st, _ := linkedService(t, f, false, nil)
	waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
	ctx := context.Background()

	l, _ := st.LoadTailgateLink()
	good := append([]byte{}, l.TLSPin...)
	l.TLSPin = append([]byte{0x7C, 0x2E, 0x91, 0xAB}, good[4:]...)
	if err := st.CreateTailgateLink(*l); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reload(); err != nil {
		t.Fatal(err)
	}
	_, err := svc.Check(ctx)
	se := settingsErr(t, err)
	if se.Code != "cert_changed" || se.Message != "TG-RIDE's certificate changed (was 7C2E-91AB). Nymeria stopped using the link. Pair again if you expected that." {
		t.Errorf("check: %s %q", se.Code, se.Message)
	}
	v := svc.Settings()
	if v.Link.State != tailgate.LinkStopped || v.Warning != se.Message {
		t.Errorf("settings while stopped = %+v", v)
	}
	if l2, _ := st.LoadTailgateLink(); l2.StopReason != tailgate.StopCertChanged {
		t.Errorf("stop reason not stored: %q", l2.StopReason)
	}

	// Tailgate's certificate matches again: Check now clears the stop.
	l2, _ := st.LoadTailgateLink()
	l2.TLSPin = good
	if err := st.CreateTailgateLink(*l2); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reload(); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Check(ctx); err != nil {
		t.Fatalf("check after the pin matches: %v", err)
	}
	if l3, _ := st.LoadTailgateLink(); l3.StopReason != "" {
		t.Errorf("stop reason kept: %q", l3.StopReason)
	}
	waitFor(t, "ok again", stateIs(svc, tailgate.LinkOK))
	if v := svc.Settings(); v.Warning != "" {
		t.Errorf("warning kept: %q", v.Warning)
	}
}

func TestSettingsForget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("tells tailgate", func(t *testing.T) {
		t.Parallel()
		f := tailgatetest.New(t, tailgatetest.Options{})
		svc, st, id := linkedService(t, f, false, nil)
		waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
		told, v, err := svc.Forget(ctx)
		if err != nil || !told || v.Linked || v.Link.State != tailgate.LinkUnlinked {
			t.Errorf("forget: told %v view %+v err %v", told, v, err)
		}
		if f.Linked(pubOf(id)) {
			t.Error("Tailgate still has the link")
		}
		if l, _ := st.LoadTailgateLink(); l != nil {
			t.Error("link row kept")
		}
	})

	t.Run("tailgate down still forgets", func(t *testing.T) {
		t.Parallel()
		f := tailgatetest.New(t, tailgatetest.Options{})
		svc, st, _ := linkedService(t, f, false, nil)
		waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
		f.Close()
		told, v, err := svc.Forget(ctx)
		if err != nil || told || v.Linked {
			t.Errorf("forget: told %v view %+v err %v", told, v, err)
		}
		if l, _ := st.LoadTailgateLink(); l != nil {
			t.Error("link row kept")
		}
	})

	t.Run("not linked is fine", func(t *testing.T) {
		t.Parallel()
		svc, _ := unlinkedService(t, nil)
		told, v, err := svc.Forget(ctx)
		if err != nil || told || v.Linked {
			t.Errorf("forget unlinked: told %v view %+v err %v", told, v, err)
		}
	})
}

func TestSettingsRevokedWarning(t *testing.T) {
	t.Parallel()
	f := tailgatetest.New(t, tailgatetest.Options{})
	svc, _, _ := linkedService(t, f, false, nil)
	waitFor(t, "ok", stateIs(svc, tailgate.LinkOK))
	f.Revoke()
	_, err := svc.Check(context.Background())
	if se := settingsErr(t, err); se.Code != "unlinked" {
		t.Errorf("check after revoke: %s", se.Code)
	}
	waitFor(t, "revoked", stateIs(svc, tailgate.LinkRevoked))
	if v := svc.Settings(); v.Warning != "Tailgate doesn't know this link any more." || !v.Linked {
		t.Errorf("settings = %+v", v)
	}
}

func TestSettingsCheckNotLinked(t *testing.T) {
	t.Parallel()
	svc, _ := unlinkedService(t, nil)
	_, err := svc.Check(context.Background())
	if se := settingsErr(t, err); se.Code != "not_linked" {
		t.Errorf("check: %s", se.Code)
	}
	_, err = svc.SetUsePlain(context.Background(), true)
	if se := settingsErr(t, err); se.Code != "not_linked" {
		t.Errorf("transport: %s", se.Code)
	}
}
