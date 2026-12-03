// Package match suggests which Tailgate role belongs to which net station
// (#128). It is pure: no I/O, no clocks, no locks. Callers adapt their own
// types into Input.
//
// Associations are anchored on the seat, not the person: a check-in with a
// tactical call is matched by that call (normalised), so a check-out and a
// new check-in under the same tactical call keep the match. A check-in with
// no tactical call can only be matched by its id, flagged "ends at
// check-out". Checkpoints are places and may take several roles. Nothing
// here confirms anything: Suggest only proposes.
package match

import (
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Target kinds (the same strings as store.TailgateTarget*).
const (
	KindTactical   = "tactical"
	KindCheckpoint = "checkpoint"
	KindCheckIn    = "checkin"
)

// RoleKindOutsideLine is a Tailgate role that rings an outside number (a
// county dispatch line). It is a phone line, not a seat: never matched to a
// net station.
const RoleKindOutsideLine = "outside_line"

// Matchable reports whether a role of this kind can be matched to a net
// station (every kind except an outside line).
func Matchable(kind string) bool { return kind != RoleKindOutsideLine }

// Reasons, strongest first. Manual is a human pick, never suggested.
const (
	ReasonCallsign = "callsign"
	ReasonTactical = "tactical"
	ReasonStop     = "stop"
	ReasonKind     = "kind"
	ReasonManual   = "manual"
)

// FlagEndsAtCheckout marks a check-in id target: the match ends when that
// check-in checks out.
const FlagEndsAtCheckout = "ends_at_checkout"

// strength per reason (higher wins).
var strength = map[string]int{ReasonCallsign: 3, ReasonTactical: 2, ReasonStop: 1, ReasonKind: 0}

// kindCategory maps a Tailgate role kind to the check-in category that
// hints at it. A hint only: rough, and used only when unique.
var kindCategory = map[string]string{
	"sag":         "sag",
	"medical":     "medical",
	"net_control": "command",
}

// Role is a Tailgate role as matching sees it.
type Role struct {
	ID             int64
	Number         string
	Name           string
	Kind           string
	HolderCallsign string // the current holder's callsign, "" when none
}

// CheckIn is a net check-in as matching sees it.
type CheckIn struct {
	ID           string
	Callsign     string
	TacticalCall string
	Category     string
	Released     bool     // checked out
	Trackers     []string // tracked APRS stations
	CheckedInAt  time.Time
}

// Checkpoint is a checkpoint or aid stop on the net's course.
type Checkpoint struct {
	AnnotationID string
	Label        string
	Category     string
	Seq          int // sequence number along the course, 0 when unset
}

// Assoc is an existing association.
type Assoc struct {
	ID         string
	RoleID     int64
	TargetKind string
	TargetRef  string
}

// Input is everything Suggest looks at.
type Input struct {
	Roles       []Role
	CheckIns    []CheckIn
	Checkpoints []Checkpoint
	Existing    []Assoc
}

// Suggestion proposes one role ↔ target match (served to browsers as is).
type Suggestion struct {
	RoleID      int64  `json:"roleId"`
	RoleNumber  string `json:"roleNumber"`
	RoleName    string `json:"roleName"`
	TargetKind  string `json:"targetKind"`
	TargetRef   string `json:"targetRef"`
	TargetLabel string `json:"targetLabel"`
	Reason      string `json:"reason"`
	Strength    int    `json:"strength"`
	Flag        string `json:"flag"`
}

// Target is what a check-in is matched by.
type Target struct {
	Kind  string
	Ref   string
	Flag  string
	Label string
}

// Normalize folds a tactical name for comparison: parenthesised notes are
// dropped, letters upper-cased, every other separator becomes one space,
// and a letter followed by a digit is split ("Sag-2" = "SAG2" = "SAG 2").
func Normalize(s string) string {
	var b strings.Builder
	depth := 0
	var prev rune
	space := false
	for _, r := range s {
		switch {
		case r == '(':
			depth++
			space = true
			continue
		case r == ')':
			if depth > 0 {
				depth--
			}
			space = true
			continue
		case depth > 0:
			continue
		}
		r = unicode.ToUpper(r)
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			space = true
			continue
		}
		if b.Len() > 0 && (space || (unicode.IsLetter(prev) && unicode.IsDigit(r))) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		prev = r
		space = false
	}
	return b.String()
}

// BaseCall strips an APRS SSID and upper-cases ("KD4VVC-9" → "KD4VVC").
func BaseCall(cs string) string {
	cs = strings.ToUpper(strings.TrimSpace(cs))
	if i := strings.IndexByte(cs, '-'); i >= 0 {
		cs = cs[:i]
	}
	return cs
}

// TargetFor is how a check-in is matched: by its tactical call when it has
// one (survives hand-offs), else by its id (flagged: ends at check-out).
func TargetFor(c CheckIn) Target {
	if tac := Normalize(c.TacticalCall); tac != "" {
		return Target{Kind: KindTactical, Ref: tac, Label: c.Callsign + ` "` + strings.TrimSpace(c.TacticalCall) + `"`}
	}
	return Target{Kind: KindCheckIn, Ref: c.ID, Flag: FlagEndsAtCheckout, Label: c.Callsign}
}

// CheckpointLabel is "#3 Eakin" (or the label alone without a sequence).
func CheckpointLabel(cp Checkpoint) string {
	if cp.Seq > 0 {
		return "#" + strconv.Itoa(cp.Seq) + " " + cp.Label
	}
	return cp.Label
}

// Resolve finds the check-in an association points at right now. A
// tactical seat resolves to the most recent active check-in with that
// tactical call (so a check-out and a new check-in keep the match); a
// check-in id resolves only while that check-in is active. Checkpoints
// never resolve to a check-in.
func Resolve(a Assoc, cis []CheckIn) (*CheckIn, bool) {
	var best *CheckIn
	for i := range cis {
		c := &cis[i]
		if c.Released {
			continue
		}
		switch a.TargetKind {
		case KindTactical:
			if Normalize(c.TacticalCall) != a.TargetRef || a.TargetRef == "" {
				continue
			}
		case KindCheckIn:
			if c.ID != a.TargetRef {
				continue
			}
		default:
			return nil, false
		}
		if best == nil || c.CheckedInAt.After(best.CheckedInAt) {
			best = c
		}
	}
	if best == nil {
		return nil, false
	}
	out := *best
	return &out, true
}

func key(kind, ref string) string { return kind + "\x00" + ref }

type candidate struct {
	role   Role
	target Target
	reason string
}

// Suggest proposes at most one target per unmatched role. Reasons, strongest
// first: the holder's callsign equals a check-in's base call (only when
// exactly one check-in has it: club trackers share a base); the normalised
// tactical name; the stop number of a rest_stop role ↔ the checkpoint
// sequence (or a checkpoint label containing the role name); the role kind
// ↔ check-in category, only when unique. A check-in target goes to one role
// at most; a checkpoint may take several. Released check-ins and roles or
// targets already matched are skipped. The result is never nil, strongest
// first, then by role number.
func Suggest(in Input) []Suggestion {
	matchedRoles := map[int64]bool{}
	used := map[string]bool{}
	for _, a := range in.Existing {
		matchedRoles[a.RoleID] = true
		if a.TargetKind != KindCheckpoint {
			used[key(a.TargetKind, a.TargetRef)] = true
		}
	}

	// Active, unmatched check-in targets, one per target key (check-ins
	// sharing a tactical call are one seat; the most recent labels it).
	type ciTarget struct {
		target Target
		cis    []CheckIn
		latest time.Time
	}
	var targets []*ciTarget
	byKey := map[string]*ciTarget{}
	for _, c := range in.CheckIns {
		if c.Released {
			continue
		}
		tg := TargetFor(c)
		k := key(tg.Kind, tg.Ref)
		if used[k] {
			continue
		}
		t := byKey[k]
		if t == nil {
			t = &ciTarget{target: tg, latest: c.CheckedInAt}
			byKey[k] = t
			targets = append(targets, t)
		} else if c.CheckedInAt.After(t.latest) {
			t.target.Label, t.latest = tg.Label, c.CheckedInAt
		}
		t.cis = append(t.cis, c)
	}

	var cands []candidate
	for _, r := range in.Roles {
		if matchedRoles[r.ID] || !Matchable(r.Kind) {
			continue
		}

		// 1. Holder callsign = base call of exactly one check-in target.
		if hb := BaseCall(r.HolderCallsign); hb != "" {
			var hit []*ciTarget
			for _, t := range targets {
				if targetHasBase(t.cis, hb) {
					hit = append(hit, t)
				}
			}
			if len(hit) == 1 {
				cands = append(cands, candidate{r, hit[0].target, ReasonCallsign})
			}
		}

		// 2. Normalised tactical name.
		if rn := Normalize(r.Name); rn != "" {
			if t := byKey[key(KindTactical, rn)]; t != nil {
				cands = append(cands, candidate{r, t.target, ReasonTactical})
			}
		}

		// 3. Stop number: rest_stop roles ↔ checkpoints.
		if r.Kind == "rest_stop" {
			n, hasNum := trailingNumber(r.Name)
			rn := Normalize(r.Name)
			for _, cp := range in.Checkpoints {
				if (hasNum && cp.Seq > 0 && cp.Seq == n) || containsWords(Normalize(cp.Label), rn) {
					cands = append(cands, candidate{r, Target{Kind: KindCheckpoint, Ref: cp.AnnotationID, Label: CheckpointLabel(cp)}, ReasonStop})
					break
				}
			}
		}

		// 4. Kind ↔ category, a hint only when exactly one target fits.
		if cat, ok := kindCategory[r.Kind]; ok {
			var hit []*ciTarget
			for _, t := range targets {
				for _, c := range t.cis {
					if c.Category == cat {
						hit = append(hit, t)
						break
					}
				}
			}
			if len(hit) == 1 {
				cands = append(cands, candidate{r, hit[0].target, ReasonKind})
			}
		}
	}

	// Strongest claims first; ties by role number, so the result is stable.
	sort.SliceStable(cands, func(i, j int) bool {
		si, sj := strength[cands[i].reason], strength[cands[j].reason]
		if si != sj {
			return si > sj
		}
		return roleLess(cands[i].role, cands[j].role)
	})

	out := []Suggestion{}
	gotRole := map[int64]bool{}
	taken := map[string]bool{}
	for _, c := range cands {
		if gotRole[c.role.ID] {
			continue
		}
		k := key(c.target.Kind, c.target.Ref)
		if c.target.Kind != KindCheckpoint && taken[k] {
			continue
		}
		gotRole[c.role.ID] = true
		taken[k] = true
		out = append(out, Suggestion{
			RoleID: c.role.ID, RoleNumber: c.role.Number, RoleName: c.role.Name,
			TargetKind: c.target.Kind, TargetRef: c.target.Ref, TargetLabel: c.target.Label,
			Reason: c.reason, Strength: strength[c.reason], Flag: c.target.Flag,
		})
	}
	return out
}

func roleLess(a, b Role) bool {
	if a.Number != b.Number {
		return a.Number < b.Number
	}
	return a.ID < b.ID
}

// targetHasBase reports whether any check-in of a target has base call hb,
// on its own callsign or a tracked station.
func targetHasBase(cis []CheckIn, hb string) bool {
	for _, c := range cis {
		if BaseCall(c.Callsign) == hb {
			return true
		}
		for _, tr := range c.Trackers {
			if BaseCall(tr) == hb {
				return true
			}
		}
	}
	return false
}

// trailingNumber is the last word of a name when it is a number ("REST 3").
func trailingNumber(name string) (int, bool) {
	words := strings.Fields(Normalize(name))
	if len(words) == 0 {
		return 0, false
	}
	n, err := strconv.Atoi(words[len(words)-1])
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// containsWords reports whether needle appears in hay as whole words (both
// normalised).
func containsWords(hay, needle string) bool {
	if needle == "" || hay == "" {
		return false
	}
	return strings.Contains(" "+hay+" ", " "+needle+" ")
}
