package tailgate

import (
	"errors"
	"fmt"
	"time"
)

// Sentinel errors. Callers map them to user copy; test with errors.Is.
var (
	// ErrBadMAC: a request's MAC does not verify (Tailgate side; the fake).
	ErrBadMAC = errors.New("tailgate: request signature does not verify")
	// ErrBadResponseMAC: an answer's Tailgate-App-Resp MAC is missing or
	// wrong. The answer is a transport error and its content is never shown.
	ErrBadResponseMAC = errors.New("tailgate: answer signature does not verify")
	// ErrBadFrameMAC: a stream frame's MAC does not verify.
	ErrBadFrameMAC = errors.New("tailgate: stream frame signature does not verify")
	// ErrPinMismatch: the TLS certificate is not the pinned one. The link
	// stops; it never falls back to plain HTTP.
	ErrPinMismatch = errors.New("tailgate: TLS certificate does not match the pin")
	// ErrUnreachable: no answer (refused, timed out, DNS).
	ErrUnreachable = errors.New("tailgate: unreachable")
	// ErrOldTailgate: the node answers but does not speak tailgate-app-v1.
	ErrOldTailgate = errors.New("tailgate: this node can't link apps")
	// ErrCodeClosed: 404 from hello/confirm: no code showing, expired, used
	// or burned, or the hello session is gone.
	ErrCodeClosed = errors.New("tailgate: no app code showing")
	// ErrBadCode: the typed code is not 12 digits.
	ErrBadCode = errors.New("tailgate: the code is 12 digits")
	// ErrPairingFailed: an answer failed a pairing check (signature, MAC,
	// facts, key or pin changed between rounds). Nothing is stored.
	ErrPairingFailed = errors.New("tailgate: pairing failed")
	// ErrPairingSpent: Confirm was called on a pending pairing that already
	// ended (answered or wiped).
	ErrPairingSpent = errors.New("tailgate: this pairing has ended; look the node up again")
	// ErrUnlinked: a 410 "unknown link". Unsigned it is a warning only (it
	// may be forged); a signed one is also ErrLinkRemoved.
	ErrUnlinked = errors.New("tailgate: Tailgate doesn't know this link any more")
	// ErrLinkRemoved: a signed 410 that verified (apps.md §5.3 at ca66b76):
	// Tailgate removed the link while checking the request, and the answer
	// is authentic, so the link really is gone. It wraps ErrUnlinked.
	ErrLinkRemoved = fmt.Errorf("tailgate: Tailgate removed this link: %w", ErrUnlinked)
	// ErrUnauthorized: unsigned 401 (the client is wrong).
	ErrUnauthorized = errors.New("tailgate: request not accepted (401)")
	// ErrEncryptedOnly: 426 when no move to TLS is possible.
	ErrEncryptedOnly = errors.New("tailgate: this link is encrypted")
	// ErrThrottled: a 429. Signed ones come from the link's rate limits;
	// unsigned ones (bad-signature limit, apps.md §5.3 step 3) may be
	// forged, so they only ever slow Nymeria down.
	ErrThrottled = errors.New("tailgate: too many requests; waiting before trying again")
	// ErrTooLarge: an answer exceeded the read limit.
	ErrTooLarge = errors.New("tailgate: answer too large")
	// ErrRequestTooLarge: Tailgate refused a request body over 16 KiB
	// (413, unsigned when refused before the MAC check, apps.md §5.3 step
	// 3). Nymeria never sends one; it is typed so it isn't mistaken for a
	// bad answer MAC.
	ErrRequestTooLarge = errors.New("tailgate: request too large")
)

// MaxUnsignedRetryAfter caps the wait an unsigned 429 can impose: it may
// be forged on a plain link, so it can delay Nymeria but not park it.
const MaxUnsignedRetryAfter = 2 * time.Minute

// APIError is a Tailgate error answer ({"error","field","todo"}). Message
// is the sentence Tailgate wrote, safe to show verbatim. Unwrap yields a
// sentinel for the statuses that have one (404 at pairing → ErrCodeClosed).
type APIError struct {
	Status     int
	Message    string
	Field      string
	Todo       string
	SeqIn      int64
	AppTLSPort int
	// TriesLeft is a wrong-code 400's tries_left (nil from an older
	// Tailgate that only says it in the sentence).
	TriesLeft *int
	// HostAllowsPlain / AppAllowsPlain are a 426's switches (nil from an
	// older Tailgate).
	HostAllowsPlain *bool
	AppAllowsPlain  *bool
	RetryAfter      time.Duration
	Signed          bool
	kind            error
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = "no message"
	}
	if e.Field != "" {
		return fmt.Sprintf("tailgate: %d %s (field %s)", e.Status, msg, e.Field)
	}
	return fmt.Sprintf("tailgate: %d %s", e.Status, msg)
}

func (e *APIError) Unwrap() error { return e.kind }
