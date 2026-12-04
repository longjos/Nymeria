// Package tailgate is Nymeria's side of a tailgate-app-v1 link to a
// Tailgate field PBX: it mirrors Tailgate's live state (roles, presence,
// calls, phones) and, later, asks it to place calls.
//
// The wire contract is Tailgate's docs/integration/apps.md (pinned copies
// of its test vectors are in testdata/). Wire types use the contract's
// snake_case; the views served to Nymeria's browser are camelCase.
//
// Nothing here may block APRS processing: the stream runs in its own
// goroutine, events go out through a bounded, non-blocking channel, and
// every network call has a timeout.
package tailgate
