// The roster row's decisions (design review §3.2-§3.4), pure so RosterCard
// stays thin: which colour its edge is, the "why" line a row that needs the
// NCS gets, the mission text, the ⋯ menu, the one-expanded-row state, and
// where a popover menu opens. `now` is always passed in (stores/clock.ts
// ageClock) so a row going quiet changes colour on the tick.
import type { NetCheckIn, NetMission, StationCategory } from './types';
import { STATUS_META } from './rosterMeta';
import { minutesSince, staleLevel } from './staleness';
import { stationCategoryMeta } from './stationCategoryMeta';

export interface RowEdge {
	/** 'status': the status colour; 'alert' red; 'caution' amber. */
	tone: 'status' | 'alert' | 'caution';
	/** app.css token for the 6 px edge. */
	colorVar: string;
	/** Emergency traffic: the row gets the emergency tint (the only red fill). */
	tint: boolean;
}

/** Red means only Missing, emergency traffic and overdue (review §3.5). */
function isAlert(ci: NetCheckIn, now: number): boolean {
	return ci.status === 'missing' || ci.traffic === 'emergency' || staleLevel(ci.lastHeard, now) === 'overdue';
}

/**
 * Needs the NCS but is not an alert: stale, any roll call missed (so the
 * edge matches the why line), inside a warning, or awaited by the open roll
 * call (review §3.5: roll call awaiting is caution, never red).
 */
function isCaution(ci: NetCheckIn, now: number, inWarning: boolean, awaiting: boolean): boolean {
	return staleLevel(ci.lastHeard, now) === 'stale' || ci.missedRollCalls > 0 || inWarning || awaiting;
}

/**
 * The row's edge: red for an alert, amber for any other "needs attention"
 * row, otherwise the status colour. A checked-out row is always neutral.
 * `awaiting`: the open roll call still waits on this station (lib/rollCall.ts).
 */
export function rowEdge(ci: NetCheckIn, now: number, inWarning: boolean, awaiting = false): RowEdge {
	const own = { tone: 'status' as const, colorVar: (STATUS_META[ci.status] ?? STATUS_META.released).colorVar, tint: false };
	if (ci.status === 'released') return own;
	if (isAlert(ci, now)) return { tone: 'alert', colorVar: '--color-error', tint: ci.traffic === 'emergency' };
	if (isCaution(ci, now, inWarning, awaiting)) return { tone: 'caution', colorVar: '--color-warning', tint: false };
	return own;
}

export interface RowWhy {
	tone: 'alert' | 'caution';
	/** "Not heard for 47m · missed 2 roll calls · no position". */
	text: string;
	/** The one button that resolves it: Responded, or Show on map. */
	action: 'responded' | 'map' | null;
	/** Why Responded is offered: the open roll call awaits it, or it missed one. */
	rollCall?: 'awaiting' | 'missed';
	/**
	 * `text` in pieces, each in its own tone, for the row to colour: the roll
	 * call wait stays amber even on a red row (red is only for Missing,
	 * emergency and overdue).
	 */
	segments: { text: string; tone: 'alert' | 'caution' }[];
}

function hasPosition(ci: Pick<NetCheckIn, 'lat' | 'lon'>): boolean {
	return ci.lat != null && ci.lon != null;
}

function duration(mins: number): string {
	const h = Math.floor(mins / 60);
	const m = mins % 60;
	return h === 0 ? `${m}m` : m === 0 ? `${h}h` : `${h}h ${m}m`;
}

/**
 * The third line of a row that needs the NCS: every reason, most urgent
 * first, in words. Null for a healthy row (and always for a checked-out one).
 * One missed roll call shows too, so the NCS can clear it. A station the
 * open roll call still awaits says so last, in amber: "Roll call: awaiting".
 */
export function rowWhy(ci: NetCheckIn, now: number, inWarning: boolean, awaiting = false): RowWhy | null {
	if (ci.status === 'released') return null;
	const parts: string[] = [];
	const level = staleLevel(ci.lastHeard, now);
	if (ci.traffic === 'emergency') parts.push('Emergency traffic');
	if (level === 'stale' || level === 'overdue') parts.push(`Not heard for ${duration(minutesSince(ci.lastHeard, now))}`);
	if (inWarning) parts.push('Inside an NWS warning');
	const missed = ci.missedRollCalls;
	if (missed > 0 && !awaiting) parts.push(`Missed ${missed} roll call${missed === 1 ? '' : 's'}`);
	if (ci.status === 'missing' && parts.length === 0) parts.push('Marked missing');
	if (ci.status === 'missing' && !hasPosition(ci) && parts.length > 0) parts.push('no position');
	// The wait goes last and keeps its own (amber) tone.
	const wait = awaiting ? (missed > 0 ? `Roll call: awaiting, missed ${missed} before` : 'Roll call: awaiting') : null;
	if (parts.length === 0 && !wait) return null;
	const tone = isAlert(ci, now) ? 'alert' : 'caution';
	const segments: RowWhy['segments'] = parts.map((p) => ({ text: p, tone }));
	if (wait) segments.push({ text: wait, tone: 'caution' });
	segments.forEach((seg, i) => { if (i > 0) seg.text = seg.text[0].toLowerCase() + seg.text.slice(1); });
	const text = segments.map((seg) => seg.text).join(' · ');
	const rollCall = awaiting ? 'awaiting' : missed > 0 ? 'missed' : undefined;
	const action = rollCall ? 'responded' : hasPosition(ci) ? 'map' : null;
	const why: RowWhy = { tone, text, action, segments };
	if (rollCall) why.rollCall = rollCall;
	return why;
}

/** Line 1's amber roll-call tag: short text, and the full wait for its label. */
export interface RollCallTag {
	text: string;
	label: string;
}

/**
 * Where the roll call shows on a row, so it never costs a line of its own.
 * While the open roll call awaits the row, the wait is an amber tag on line
 * 1 (review §3.2 item 4); a missed roll call keeps its words on the why
 * line. Either way Responded sits on line 2 beside Call / Note / ⋯
 * (`responded` says why it is offered) and the why line has no button.
 * Any other reason keeps the why line. A row with no roll-call reason is
 * unchanged.
 */
export function splitRollCall(
	why: RowWhy | null,
	missed: number
): { tag: RollCallTag | null; responded: 'awaiting' | 'missed' | null; why: RowWhy | null } {
	if (!why || !why.rollCall) return { tag: null, responded: null, why };
	if (why.rollCall === 'missed') return { tag: null, responded: 'missed', why: { ...why, action: null } };
	const wait = why.segments[why.segments.length - 1];
	const label = wait.text[0].toUpperCase() + wait.text.slice(1);
	const tag = { text: missed > 0 ? `Roll call · missed ${missed}` : 'Roll call', label };
	const rest = why.segments.slice(0, -1).map((seg, i) => (i === 0 ? { ...seg, text: seg.text[0].toUpperCase() + seg.text.slice(1) } : { ...seg }));
	if (rest.length === 0) return { tag, responded: 'awaiting', why: null };
	return { tag, responded: 'awaiting', why: { tone: why.tone, text: rest.map((seg) => seg.text).join(' · '), action: null, segments: rest } };
}

/** The collapsed row's mission text: the first assigned mission that exists, and how many more. */
export function missionLine(ids: readonly string[], byId: ReadonlyMap<string, NetMission>): { id: string; title: string; more: number } | null {
	const found = ids.map((id) => byId.get(id)).filter((m): m is NetMission => !!m);
	if (found.length === 0) return null;
	return { id: found[0].id, title: found[0].title, more: found.length - 1 };
}

export type RowMenuId = 'assign' | 'traffic' | 'category' | 'devices' | 'pin' | 'map' | 'place' | 'checkout';

export interface RowMenuItem {
	id: RowMenuId;
	label: string;
	danger?: boolean;
	separatorBefore?: boolean;
}

/**
 * The row's ⋯ menu (review §3.4), in this order. "Set position on map" is
 * offered for a voice station, or any station without a position; an APRS
 * station's beacons own its position. Check out is last and dangerous.
 */
export function rowMenuItems(ci: NetCheckIn, o: { pinned: boolean }): RowMenuItem[] {
	const items: RowMenuItem[] = [
		{ id: 'assign', label: 'Assign mission' },
		{ id: 'traffic', label: 'Traffic' },
		{ id: 'category', label: 'Category' },
		{ id: 'devices', label: 'Tracked devices' },
		{ id: 'pin', label: o.pinned ? 'Unpin from strip' : 'Pin to strip' }
	];
	if (hasPosition(ci)) items.push({ id: 'map', label: 'Show on map' });
	if (ci.source === 'voice' || !hasPosition(ci)) items.push({ id: 'place', label: 'Set position on map' });
	items.push({ id: 'checkout', label: 'Check out', danger: true, separatorBefore: true });
	return items;
}

/** What the one expanded row shows: details only, or one in-place editor. */
export type RowSection = 'details' | 'assign' | 'note' | 'devices';

export interface RowOpen {
	id: string;
	section: RowSection;
}

/**
 * One expanded row per roster. Opening an editor on another row moves the
 * expansion there; asking for the open editor again folds back to the
 * details; asking for the details of an open details row closes it.
 */
export function toggleRowOpen<S extends string = RowSection>(
	cur: { id: string; section: S | 'details' } | null,
	id: string,
	section: S | 'details'
): { id: string; section: S | 'details' } | null {
	if (!cur || cur.id !== id) return { id, section };
	if (cur.section === section) return section === 'details' ? null : { id, section: 'details' };
	return { id, section };
}

export function isRowOpen(cur: RowOpen | null, id: string, section?: RowSection): boolean {
	return !!cur && cur.id === id && (section === undefined || cur.section === section);
}

/** The phone chip drops its role when it only repeats the tactical call. */
export function phoneRoleRedundant(roleName: string, tacticalCall: string | null | undefined): boolean {
	const t = (tacticalCall ?? '').trim().toLowerCase();
	return t !== '' && roleName.trim().toLowerCase() === t;
}

export interface Rect { top: number; bottom: number; left: number; right: number }

const EDGE = 8;
const GAP = 4;

/**
 * Where a popover menu opens: below its trigger, aligned to its right edge
 * (or left), flipped above only when the menu's real height does not fit
 * below and fits better above (review F28), always inside the viewport.
 */
export function placeMenu(
	trigger: Rect,
	menu: { width: number; height: number },
	vp: { width: number; height: number },
	align: 'left' | 'right' = 'right'
): { top: number; left: number; above: boolean } {
	const below = vp.height - trigger.bottom - GAP;
	const aboveRoom = trigger.top - GAP;
	const above = menu.height > below && aboveRoom > below;
	let top = above ? trigger.top - GAP - menu.height : trigger.bottom + GAP;
	top = Math.max(EDGE, Math.min(top, vp.height - EDGE - menu.height));
	let left = align === 'right' ? trigger.right - menu.width : trigger.left;
	left = Math.max(EDGE, Math.min(left, vp.width - EDGE - menu.width));
	return { top, left, above };
}

/** Category is identity, not state: a neutral tag, and none for General. */
export function categoryTag(category: StationCategory | null | undefined): { short: string; label: string } | null {
	if (!category || category === 'general') return null;
	const meta = stationCategoryMeta[category];
	return meta ? { short: meta.short, label: meta.label } : { short: category.toUpperCase(), label: category };
}

/** The expanded row's source line: how the station is heard and where its position comes from. */
export function sourceLine(ci: Pick<NetCheckIn, 'source' | 'lat' | 'lon'>): string {
	if (ci.source === 'aprs') return hasPosition(ci) ? 'APRS · position from beacons' : 'APRS · no position yet';
	return hasPosition(ci) ? 'Voice check-in · position set by NCS' : 'Voice check-in · no position';
}

/** Roving focus inside a row's toolbar: the next index for a key, or null to let it through. */
export function rovingIndex(key: string, cur: number, n: number): number | null {
	if (n === 0) return null;
	switch (key) {
		case 'ArrowRight': return (cur + 1) % n;
		case 'ArrowLeft': return (cur - 1 + n) % n;
		case 'Home': return 0;
		case 'End': return n - 1;
		default: return null;
	}
}
