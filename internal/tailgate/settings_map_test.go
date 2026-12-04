package tailgate

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/narvel/nymeria/internal/store"
)

// Error copy is exact: it is what the admin reads (02-ui.md §2.1, #124).

func TestPairingErrorCopy(t *testing.T) {
	const addr = "tg-ride.local.mesh:8470"
	tests := []struct {
		name   string
		err    error
		status int
		code   string
		msg    string
		field  string
	}{
		{"wrong code, 2 left", &APIError{Status: 400, Field: "code", Message: "Code didn't match, 2 tries left."},
			http.StatusUnprocessableEntity, "wrong_code", "Wrong code (2 tries left). Ask for a new one if it keeps failing.", "code"},
		{"wrong code, 1 left", &APIError{Status: 400, Field: "code", Message: "Code didn't match, 1 try left."},
			http.StatusUnprocessableEntity, "wrong_code", "Wrong code (1 try left). Ask for a new one if it keeps failing.", "code"},
		// tries_left (ca66b76) is the count; the sentence is only read when
		// it is absent (older Tailgate).
		{"wrong code, tries_left 2", &APIError{Status: 400, Field: "code", Message: "Code didn't match.", TriesLeft: intp(2)},
			http.StatusUnprocessableEntity, "wrong_code", "Wrong code (2 tries left). Ask for a new one if it keeps failing.", "code"},
		{"wrong code, tries_left 1 beats the sentence", &APIError{Status: 400, Field: "code", Message: "Code didn't match, 2 tries left.", TriesLeft: intp(1)},
			http.StatusUnprocessableEntity, "wrong_code", "Wrong code (1 try left). Ask for a new one if it keeps failing.", "code"},
		{"code used up, tries_left 0", &APIError{Status: 400, Field: "code", Message: "Code didn't match.", TriesLeft: intp(0)},
			http.StatusUnprocessableEntity, "code_expired", "That code has expired or was used. Show a new one in Tailgate → Connections → Apps.", "code"},
		{"wrong code, sentence without a count", &APIError{Status: 400, Field: "code", Message: "Code didn't match."},
			http.StatusUnprocessableEntity, "wrong_code", "Wrong code. Ask for a new one if it keeps failing.", "code"},
		{"code used up", &APIError{Status: 400, Field: "code", Message: "Code used up: too many wrong tries. Show a new code."},
			http.StatusUnprocessableEntity, "code_expired", "That code has expired or was used. Show a new one in Tailgate → Connections → Apps.", "code"},
		{"code closed (404)", &APIError{Status: 404, Message: "This node isn't showing an app code.", kind: ErrCodeClosed},
			http.StatusUnprocessableEntity, "code_expired", "That code has expired or was used. Show a new one in Tailgate → Connections → Apps.", "code"},
		{"unreachable", fmt.Errorf("%w: dial tcp: refused", ErrUnreachable),
			http.StatusBadGateway, "unreachable", "Can't reach tg-ride.local.mesh:8470.", "address"},
		{"old tailgate", fmt.Errorf("%w: apps []", ErrOldTailgate),
			http.StatusUnprocessableEntity, "old_tailgate", "This Tailgate can't link apps yet (no `apps` in /.well-known/tailgate).", "address"},
		{"bad code", ErrBadCode, http.StatusBadRequest, "bad_code", "The code is 12 digits.", "code"},
		{"apps full", &APIError{Status: 409, Field: "apps", Message: "This node already has 4 app links. Remove one first."},
			http.StatusConflict, "apps_full", "This node already has 4 app links. Remove one first.", ""},
		{"rate limited", &APIError{Status: 429, Message: "too many pairing attempts; try again shortly", RetryAfter: 42 * time.Second},
			http.StatusTooManyRequests, "rate_limited", "Too many pairing attempts: try again in 42 s.", ""},
		{"rate limited, no Retry-After", &APIError{Status: 429, Message: "too many pairing requests; try again shortly"},
			http.StatusTooManyRequests, "rate_limited", "Too many pairing attempts: try again shortly.", ""},
		{"bad facts", &APIError{Status: 400, Field: "facts", Message: "The app sent a value this node can't use (name).", kind: ErrPairingFailed},
			http.StatusUnprocessableEntity, "bad_facts", "The app sent a value this node can't use (name).", ""},
		{"too large", &APIError{Status: 413, Message: "request too large", kind: ErrRequestTooLarge},
			http.StatusBadGateway, "too_large", "Tailgate refused the request as too large.", ""},
		{"answer failed a check", fmt.Errorf("%w: hello signature does not verify", ErrPairingFailed),
			http.StatusBadGateway, "pairing_failed", "Tailgate's answer didn't check out, so nothing was stored. Look it up again.", ""},
		{"tailgate failed (5xx): look-up kept, try again", &APIError{Status: 500, Message: "boom"},
			http.StatusBadGateway, "tailgate_error", "Tailgate had a problem: boom. Try again.", ""},
		{"tailgate failed (5xx), no message", &APIError{Status: 503},
			http.StatusBadGateway, "tailgate_error", "Tailgate had a problem. Try again.", ""},
		{"other tailgate error", &APIError{Status: 400, Message: "not a pairing request"},
			http.StatusBadGateway, "pairing_failed", "Tailgate refused the pairing: not a pairing request", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := pairingError(tt.err, addr)
			if e.Status != tt.status || e.Code != tt.code || e.Message != tt.msg || e.Field != tt.field {
				t.Errorf("got {%d %s %q %q}, want {%d %s %q %q}", e.Status, e.Code, e.Message, e.Field, tt.status, tt.code, tt.msg, tt.field)
			}
			if !errors.Is(e, tt.err) {
				t.Error("the SettingsError must wrap the cause")
			}
		})
	}
}

func intp(n int) *int { return &n }

func TestLinkErrorCopy(t *testing.T) {
	tls := &store.TailgateLink{Name: "tg-ride", Host: "tg-ride.local.mesh", APIPort: 8470, AppTLSPort: 8471,
		TLSPin: []byte{0x7C, 0x2E, 0x91, 0xAB, 1, 2}}
	plain := *tls
	plain.HostAllowsPlain, plain.AppAllowsPlain = true, true
	tests := []struct {
		name   string
		link   *store.TailgateLink
		err    error
		status int
		code   string
		msg    string
	}{
		{"cert changed", tls, fmt.Errorf("%w: got 0000-0000", ErrPinMismatch),
			http.StatusConflict, "cert_changed", "TG-RIDE's certificate changed (was 7C2E-91AB). Nymeria stopped using the link. Pair again if you expected that."},
		{"encrypted only", tls, &APIError{Status: 426, Message: encryptedOnlyCopy, kind: ErrEncryptedOnly},
			http.StatusConflict, "encrypted_only", "Tailgate keeps this link encrypted. Ask its admin to allow plain HTTP, or stay encrypted."},
		{"revoked", tls, &APIError{Status: 410, Message: "unknown link", kind: ErrUnlinked},
			http.StatusGone, "unlinked", "Tailgate doesn't know this link any more."},
		// A signed 410 is authentic (apps.md §5.3 at ca66b76): the link is gone.
		{"removed (signed 410)", tls, &APIError{Status: 410, Signed: true, Message: "unknown link", kind: ErrLinkRemoved},
			http.StatusGone, "removed", "Tailgate removed this link, so Nymeria forgot it. Pair again to use Tailgate."},
		{"unreachable on tls", tls, fmt.Errorf("%w: timeout", ErrUnreachable),
			http.StatusBadGateway, "unreachable", "Can't reach tg-ride.local.mesh:8471."},
		{"unreachable on plain", &plain, fmt.Errorf("%w: timeout", ErrUnreachable),
			http.StatusBadGateway, "unreachable", "Can't reach tg-ride.local.mesh:8470."},
		{"signed rate limit", tls, &APIError{Status: 429, Signed: true, RetryAfter: 7 * time.Second, kind: ErrThrottled},
			http.StatusTooManyRequests, "rate_limited", "Tailgate asked Nymeria to slow down: try again in 7 s."},
		{"scope", tls, &APIError{Status: 403, Signed: true, Field: "scopes", Message: "This app link can't read the board."},
			http.StatusBadGateway, "scope", "This app link can't read the board."},
		{"bad answer mac", tls, ErrBadResponseMAC,
			http.StatusBadGateway, "bad_answer", "Tailgate's answer didn't check out, so Nymeria ignored it."},
		{"not linked", nil, ErrNotLinked,
			http.StatusConflict, "not_linked", "Nymeria isn't linked to a Tailgate."},
		{"other signed error", tls, &APIError{Status: 500, Signed: true, Message: "boom"},
			http.StatusBadGateway, "tailgate_error", "Tailgate answered: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := linkError(tt.err, tt.link)
			if e.Status != tt.status || e.Code != tt.code || e.Message != tt.msg {
				t.Errorf("got {%d %s %q}, want {%d %s %q}", e.Status, e.Code, e.Message, tt.status, tt.code, tt.msg)
			}
		})
	}
}

func TestWrongCodeTries(t *testing.T) {
	tests := []struct {
		msg  string
		n    int
		okay bool
	}{
		{"Code didn't match, 2 tries left.", 2, true},
		{"Code didn't match, 1 try left.", 1, true},
		{"Code didn't match, 10 tries left.", 10, true},
		{"Code didn't match.", 0, false},
		{"", 0, false},
	}
	for _, tt := range tests {
		n, ok := triesLeft(tt.msg)
		if n != tt.n || ok != tt.okay {
			t.Errorf("triesLeft(%q) = %d, %v; want %d, %v", tt.msg, n, ok, tt.n, tt.okay)
		}
	}
}

func TestKeyChangedCopy(t *testing.T) {
	old := &store.TailgateLink{Name: "tg-ride", Address: "10.0.0.5:8080", PeerIDPub: bytes.Repeat([]byte{1}, 32)}
	newPub := bytes.Repeat([]byte{2}, 32)
	was := Fingerprint(old.PeerIDPub)
	want := "TG-RIDE has a new key (was " + was + "). Pair again only if you expected that."
	tests := []struct {
		name, peerName, addr string
		pub                  []byte
		warn                 bool
	}{
		{"same name new key", "TG-Ride", "10.0.0.9:8080", newPub, true},
		{"same address new key", "tg-renamed", "10.0.0.5:8080", newPub, true},
		{"same key", "tg-ride", "10.0.0.5:8080", old.PeerIDPub, false},
		{"different tailgate", "tg-base", "10.0.0.9:8080", newPub, false},
	}
	for _, tt := range tests {
		kc := keyChanged(old, tt.peerName, tt.addr, tt.pub)
		if !tt.warn {
			if kc != nil {
				t.Errorf("%s: warned %+v", tt.name, kc)
			}
			continue
		}
		if kc == nil || kc.Was != was || kc.Message != want {
			t.Errorf("%s: keyChanged = %+v", tt.name, kc)
		}
	}
	if keyChanged(nil, "tg-ride", "10.0.0.5:8080", newPub) != nil {
		t.Error("no stored link must not warn")
	}
}
