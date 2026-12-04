// Station matching (#128): pure helpers behind TailgateMatchSheet. The
// normalisation and resolution rules are ports of internal/tailgate/match
// (Normalize, Resolve) so the browser and the server agree on what a seat
// is. Associations anchor on the seat: a tactical call (survives check-out
// and a new check-in under the same call), a checkpoint, or, as a flagged
// fallback, a check-in id that ends at check-out.
import type {
	NetCheckIn,
	TailgateAssociation,
	TailgateRole,
	TailgateSuggestion,
	TailgateTargetKind,
	CheckpointWithPassages,
	TailgateLinkView
} from '#lib/types.js';

export const FLAG_ENDS_AT_CHECKOUT = 'ends_at_checkout';

const isLetter = (c: string) => /\p{L}/u.test(c);
const isDigit = (c: string) => /\p{Nd}/u.test(c);

/**
 * Fold a tactical name for comparison: parenthesised notes dropped, upper
 * case, any other separator one space, letter→digit split
 * ("Sag-2" = "SAG2" = "SAG 2"). Port of match.Normalize.
 */
export function normalizeTactical(s: string): string {
	let out = '';
	let depth = 0;
	let prev = '';
	let space = false;
	for (const raw of s ?? '') {
		if (raw === '(') {
			depth++;
			space = true;
			continue;
		}
		if (raw === ')') {
			if (depth > 0) depth--;
			space = true;
			continue;
		}
		if (depth > 0) continue;
		const r = raw.toUpperCase();
		if (!isLetter(r) && !isDigit(r)) {
			space = true;
			continue;
		}
		if (out.length > 0 && (space || (isLetter(prev) && isDigit(r)))) out += ' ';
		out += r;
		prev = r;
		space = false;
	}
	return out;
}

/** "KD4VVC-9" → "KD4VVC". */
export function baseCall(cs: string): string {
	const s = (cs ?? '').trim().toUpperCase();
	const i = s.indexOf('-');
	return i >= 0 ? s.slice(0, i) : s;
}

export function isActiveCheckIn(ci: NetCheckIn): boolean {
	return !ci.checkedOutAt && ci.status !== 'released';
}

/**
 * The check-in a tactical or check-in target points at right now (most
 * recent active check-in for a tactical seat). Port of match.Resolve.
 */
export function resolveCheckIn(kind: TailgateTargetKind, ref: string, checkIns: NetCheckIn[]): NetCheckIn | null {
	if (kind === 'checkpoint' || !ref) return null;
	let best: NetCheckIn | null = null;
	for (const c of checkIns) {
		if (!isActiveCheckIn(c)) continue;
		if (kind === 'tactical' ? normalizeTactical(c.tacticalCall) !== ref : c.id !== ref) continue;
		if (!best || Date.parse(c.checkedInAt) > Date.parse(best.checkedInAt)) best = c;
	}
	return best;
}

export interface MatchCheckpoint {
	id: string;
	label: string;
	category: string;
	seq: number;
}

export function checkpointsFrom(cps: CheckpointWithPassages[] | null | undefined): MatchCheckpoint[] {
	if (!Array.isArray(cps)) return [];
	return cps.map((c) => ({
		id: c.annotation.id,
		label: c.annotation.label,
		category: c.annotation.category,
		seq: c.meta?.sequenceNumber ?? 0
	}));
}

/** "#3 Eakin", or the label alone without a sequence number. */
export function checkpointLabel(cp: MatchCheckpoint): string {
	return cp.seq > 0 ? `#${cp.seq} ${cp.label}` : cp.label;
}

export interface TargetView {
	label: string; // visible
	speech: string; // for accessible names (no quote marks or glyphs)
	vacant: boolean; // nobody / nothing there right now
	flag: string;
}

/** How a matched target reads now. */
export function targetView(
	kind: TailgateTargetKind,
	ref: string,
	checkIns: NetCheckIn[],
	checkpoints: MatchCheckpoint[]
): TargetView {
	if (kind === 'checkpoint') {
		const cp = checkpoints.find((c) => c.id === ref);
		if (!cp) return { label: '⚑ checkpoint removed', speech: 'a removed checkpoint', vacant: true, flag: '' };
		return { label: `⚑ ${checkpointLabel(cp)}`, speech: `checkpoint ${checkpointLabel(cp)}`, vacant: false, flag: '' };
	}
	const c = resolveCheckIn(kind, ref, checkIns);
	if (kind === 'tactical') {
		if (!c) return { label: `"${ref}" · nobody checked in`, speech: `${ref}, nobody checked in`, vacant: true, flag: '' };
		const tac = c.tacticalCall.trim();
		return { label: `${c.callsign} "${tac}"`, speech: `${c.callsign} ${tac}`, vacant: false, flag: '' };
	}
	if (!c) return { label: 'checked out', speech: 'a check-in that has checked out', vacant: true, flag: FLAG_ENDS_AT_CHECKOUT };
	return { label: c.callsign, speech: c.callsign, vacant: false, flag: FLAG_ENDS_AT_CHECKOUT };
}

const REASON_WORDS: Record<string, string> = {
	callsign: 'callsign',
	tactical: 'tactical name',
	stop: 'stop number',
	kind: 'kind only',
	manual: 'picked'
};

export function reasonWord(reason: string): string {
	return REASON_WORDS[reason] ?? reason;
}

/** Suggestions are pre-checked except the weak kind-only hint. */
export function preChecked(s: TailgateSuggestion): boolean {
	return s.reason !== 'kind';
}

/** One suggestion's identity: a role and the target it would match. */
export function suggestionKey(s: TailgateSuggestion): string {
	return `${s.roleId}|${s.targetKind}|${s.targetRef}`;
}

/**
 * Suggestions nobody has looked at yet, for the event chip's "new" badge.
 * Kind-only hints never count: they are too weak to call for attention.
 */
export function unseenSuggestions(list: TailgateSuggestion[], seen: ReadonlySet<string>): TailgateSuggestion[] {
	return list.filter((s) => preChecked(s) && !seen.has(suggestionKey(s)));
}

export function newMatchesText(n: number): string {
	return n === 1 ? '1 new suggested match' : `${n} new suggested matches`;
}

/** "SAG 2, 1012, matches W4ABC-9 SAG 2, by tactical name". */
export function suggestionLabel(s: TailgateSuggestion): string {
	const target = s.targetLabel.replace(/"/g, '');
	let out = `${s.roleName}, ${s.roleNumber}, matches ${target}, by ${reasonWord(s.reason)}`;
	if (s.reason === 'kind') out += ' (weak)';
	if (s.flag === FLAG_ENDS_AT_CHECKOUT) out += ', ends at check-out';
	return out;
}

export type PickerGroup = 'tactical' | 'checkpoint' | 'checkin';

export interface PickerOption {
	id: string; // DOM id suffix
	group: PickerGroup;
	kind: TailgateTargetKind;
	ref: string;
	label: string;
	detail: string;
	search: string; // normalised text type-ahead matches against
}

const GROUP_ORDER: PickerGroup[] = ['tactical', 'checkpoint', 'checkin'];
const GROUP_HEADINGS: Record<PickerGroup, string> = {
	tactical: 'Tactical calls',
	checkpoint: 'Checkpoints and aid stops',
	checkin: 'Check-ins without a tactical call'
};

function domSafe(s: string): string {
	return s.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
}

/**
 * What a role can be matched to: tactical seats (by their current holder),
 * checkpoints (always: a stop may take several roles) and check-ins with no
 * tactical call ("ends at check-out"). Seats and check-ins already matched
 * to a role are left out.
 */
export function pickerOptions(
	checkIns: NetCheckIn[],
	checkpoints: MatchCheckpoint[],
	associations: TailgateAssociation[]
): PickerOption[] {
	const taken = new Set(associations.filter((a) => a.targetKind !== 'checkpoint').map((a) => `${a.targetKind}:${a.targetRef}`));
	const tactical = new Map<string, NetCheckIn>();
	const loose: NetCheckIn[] = [];
	for (const c of checkIns) {
		if (!isActiveCheckIn(c)) continue;
		const tac = normalizeTactical(c.tacticalCall);
		if (tac) {
			if (taken.has(`tactical:${tac}`)) continue;
			const cur = tactical.get(tac);
			if (!cur || Date.parse(c.checkedInAt) > Date.parse(cur.checkedInAt)) tactical.set(tac, c);
		} else if (!taken.has(`checkin:${c.id}`)) {
			loose.push(c);
		}
	}
	const out: PickerOption[] = [];
	let n = 0;
	const id = (g: PickerGroup, ref: string) => `${g}-${n++}-${domSafe(ref) || 'x'}`;

	for (const [ref, c] of [...tactical.entries()].sort((a, b) => a[0].localeCompare(b[0], undefined, { numeric: true }))) {
		const label = `"${c.tacticalCall.trim()}"`;
		out.push({ id: id('tactical', ref), group: 'tactical', kind: 'tactical', ref, label, detail: c.callsign, search: normalizeTactical(`${ref} ${c.callsign}`) });
	}
	for (const cp of [...checkpoints].sort((a, b) => (a.seq || 1e9) - (b.seq || 1e9) || a.label.localeCompare(b.label))) {
		const holders = associations.filter((a) => a.targetKind === 'checkpoint' && a.targetRef === cp.id).map((a) => a.roleName);
		const label = checkpointLabel(cp);
		out.push({
			id: id('checkpoint', cp.id),
			group: 'checkpoint',
			kind: 'checkpoint',
			ref: cp.id,
			label,
			detail: holders.length ? `also ${holders.join(', ')}` : '',
			search: normalizeTactical(`${label} ${cp.category}`)
		});
	}
	for (const c of [...loose].sort((a, b) => a.callsign.localeCompare(b.callsign))) {
		out.push({
			id: id('checkin', c.id),
			group: 'checkin',
			kind: 'checkin',
			ref: c.id,
			label: c.callsign,
			detail: 'ends at check-out',
			search: normalizeTactical(`${c.callsign} ${c.operatorName ?? ''}`)
		});
	}
	return out;
}

/** Type-ahead: every word of the query must appear in the option. */
export function filterOptions(options: PickerOption[], query: string): PickerOption[] {
	const words = normalizeTactical(query).split(' ').filter(Boolean);
	if (words.length === 0) return options;
	return options.filter((o) => words.every((w) => o.search.includes(w)));
}

export function groupOptions(options: PickerOption[]): { group: PickerGroup; heading: string; options: PickerOption[] }[] {
	return GROUP_ORDER.map((g) => ({ group: g, heading: GROUP_HEADINGS[g], options: options.filter((o) => o.group === g) })).filter(
		(g) => g.options.length > 0
	);
}

export interface MatchedRow {
	assoc: TailgateAssociation;
	roleGone: boolean; // the role is no longer in the event
	target: TargetView;
}

export function matchedRows(
	associations: TailgateAssociation[],
	roles: TailgateRole[],
	checkIns: NetCheckIn[],
	checkpoints: MatchCheckpoint[]
): MatchedRow[] {
	const ids = new Set(roles.map((r) => r.id));
	return [...associations]
		.sort((a, b) => a.roleNumber.localeCompare(b.roleNumber, undefined, { numeric: true }))
		.map((a) => ({ assoc: a, roleGone: !ids.has(a.roleId), target: targetView(a.targetKind, a.targetRef, checkIns, checkpoints) }));
}

/**
 * Whether a role can be matched to a net station. An outside line (a county
 * dispatch number) is a phone line, not a seat.
 */
export function matchable(r: TailgateRole): boolean {
	return r.kind !== 'outside_line';
}

/** On-air roles with no match in this net (outside lines never listed). */
export function unmatchedRoles(roles: TailgateRole[], associations: TailgateAssociation[]): TailgateRole[] {
	const matched = new Set(associations.map((a) => a.roleId));
	return roles.filter((r) => matchable(r) && !matched.has(r.id));
}

/** "N of M matched" for the event chip: matchable on-air roles only. */
export function matchCounts(roles: TailgateRole[], associations: TailgateAssociation[]): { matched: number; total: number } {
	const ids = new Set(roles.filter(matchable).map((r) => r.id));
	const matched = associations.filter((a) => ids.has(a.roleId)).length;
	return { matched, total: ids.size };
}

/** Active check-ins and checkpoints no match points at (info only). */
export function unmatchedInNet(
	checkIns: NetCheckIn[],
	checkpoints: MatchCheckpoint[],
	associations: TailgateAssociation[]
): string[] {
	const reached = new Set<string>();
	const cpTaken = new Set<string>();
	for (const a of associations) {
		if (a.targetKind === 'checkpoint') cpTaken.add(a.targetRef);
		else {
			const c = resolveCheckIn(a.targetKind, a.targetRef, checkIns);
			if (c) reached.add(c.id);
		}
	}
	const out: string[] = [];
	for (const c of checkIns) {
		if (!isActiveCheckIn(c) || reached.has(c.id)) continue;
		// Another active check-in on a matched tactical seat is the same seat.
		const tac = normalizeTactical(c.tacticalCall);
		if (tac && associations.some((a) => a.targetKind === 'tactical' && a.targetRef === tac)) continue;
		out.push(c.callsign);
	}
	for (const cp of [...checkpoints].sort((a, b) => (a.seq || 1e9) - (b.seq || 1e9))) {
		if (!cpTaken.has(cp.id)) out.push(checkpointLabel(cp));
	}
	return out;
}

/** Next active index for arrow keys, wrapping; -1 for an empty list. */
export function moveActive(current: number, delta: number, length: number): number {
	if (length <= 0) return -1;
	if (current < 0) return delta > 0 ? 0 : length - 1;
	return (((current + delta) % length) + length) % length;
}

function clockTime(iso: string): string {
	return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

/**
 * Why matching is read-only right now (link not up), or null. Existing
 * matches stay listed either way.
 */
export function matchingPaused(link: TailgateLinkView, fmt: (iso: string) => string = clockTime): string | null {
	switch (link.state) {
		case 'ok':
		case 'reconnecting':
			return null;
		case 'revoked':
		case 'stopped':
			return 'Tailgate link stopped: matching is paused';
		default:
			return link.lastFrameAt
				? `Tailgate not heard since ${fmt(link.lastFrameAt)}: matching is paused`
				: 'Tailgate not heard yet: matching is paused';
	}
}

/**
 * The toast after linking a net (C12). It never claims anything was
 * matched: suggestions wait for a person. `count` null: suggestions
 * couldn't be read (no review action then).
 */
export function linkedToast(eventName: string, count: number | null): { text: string; review: boolean } {
	const base = `Net linked to ${eventName}.`;
	if (count === null) return { text: base, review: false };
	if (count === 0) return { text: `${base} Match stations to see phone status.`, review: true };
	if (count === 1) return { text: `${base} 1 suggested match: review it.`, review: true };
	return { text: `${base} ${count} suggested matches: review them.`, review: true };
}
