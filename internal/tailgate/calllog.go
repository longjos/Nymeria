package tailgate

import (
	"fmt"
	"strings"
	"time"
)

// Net-log text for Tailgate calls and role hand-offs (#133). The lines
// carry only role names/numbers and people's names: never a bib number,
// medical detail, or a person's phone extension.

// CallEnded is the internal event (EventCallEnded) for a call Nymeria
// placed that has left Tailgate's call list: it is logged once, at its end.
type CallEnded struct {
	CallID     string
	LogKey     string // once-only key (CallLogKey)
	Ref        string
	UserID     string
	By         string // dialler's display name
	ByCallsign string // dialler's call sign, "" when unknown
	NetID      string
	RoleNumber string
	RoleName   string
	From       string // the dialler's own phone
	StartedAt  time.Time
	EndedAt    time.Time
	Duration   time.Duration
}

// HolderChange is one role whose holder changed between two role lists.
type HolderChange struct {
	RoleID       int64
	RoleNumber   string
	RoleName     string
	Prev, Next   string // display names ("nobody" when vacant)
	NextCallsign string // the new holder's call sign, "" when none
	Summary      string
}

// HolderChanged is the internal event (EventHolderChanged) for a roles
// update on the event EventID.
type HolderChanged struct {
	EventID int64
	At      time.Time
	Changes []HolderChange
}

// CallDurationText is a call's length for the log: whole minutes rounded
// to the nearest, "under a minute" below one minute.
func CallDurationText(d time.Duration) string {
	if d < time.Minute {
		return "under a minute"
	}
	return fmt.Sprintf("%d min", int((d+30*time.Second)/time.Minute))
}

// CallSummary is the timeline line for a call placed through Tailgate:
// "Maria called REST 7 1027 via Tailgate, 2 min" (the dialler's first
// name).
func CallSummary(by, roleName, roleNumber string, d time.Duration) string {
	first := "An operator"
	if f := strings.Fields(by); len(f) > 0 {
		first = f[0]
	}
	return fmt.Sprintf("%s called %s via Tailgate, %s", first, roleLabel(roleName, roleNumber), CallDurationText(d))
}

func roleLabel(name, number string) string {
	return strings.TrimSpace(name + " " + number)
}

// HolderName is how the log names a role holder.
func HolderName(h *SnapHolder) string {
	if h == nil {
		return "nobody"
	}
	if h.Kind == HolderOutside {
		if l := strings.TrimSpace(h.Label); l != "" {
			return l
		}
		return "outside line"
	}
	if o := strings.TrimSpace(h.Operator); o != "" {
		return o
	}
	if c := strings.TrimSpace(h.Callsign); c != "" {
		return c
	}
	if h.Extension != "" {
		return "ext " + h.Extension
	}
	return "someone"
}

// HolderSummary is the timeline line for a hand-off:
// "SAG 3 1013: Pat Rios → Omar Haddad (Tailgate)".
func HolderSummary(r SnapRole, prev, next *SnapHolder) string {
	return fmt.Sprintf("%s: %s → %s (Tailgate)", roleLabel(r.Name, r.Number), HolderName(prev), HolderName(next))
}

// HolderChanges lists the roles present in both lists whose holder, as the
// log names it, changed. The same person moving to another phone, or an
// outside line's link state, is not a hand-off. With no previous list
// (the first hello after a start) there is nothing to compare.
func HolderChanges(prev, next []SnapRole) []HolderChange {
	if len(prev) == 0 {
		return nil
	}
	before := make(map[int64]*SnapHolder, len(prev))
	for _, r := range prev {
		before[r.ID] = r.Holder
	}
	var out []HolderChange
	for _, r := range next {
		old, ok := before[r.ID]
		if !ok {
			continue
		}
		p, n := HolderName(old), HolderName(r.Holder)
		if p == n {
			continue
		}
		c := HolderChange{RoleID: r.ID, RoleNumber: r.Number, RoleName: r.Name, Prev: p, Next: n, Summary: HolderSummary(r, old, r.Holder)}
		if r.Holder != nil && r.Holder.Kind != HolderOutside {
			c.NextCallsign = r.Holder.Callsign
		}
		out = append(out, c)
	}
	return out
}
