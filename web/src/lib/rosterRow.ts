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

/** Needs the NCS but is not an alert: stale, any roll call missed (so the edge matches the why line), inside a warning. */
function isCaution(ci: NetCheckIn, now: number, inWarning: boolean): boolean {
	return staleLevel(ci.lastHeard, now) === 'stale' || ci.missedRollCalls > 0 || inWarning;
}

/**
 * The row's edge: red for an alert, amber for any other "needs attention"
 * row, otherwise the status colour. A checked-out row is always neutral.
 */
export function rowEdge(ci: NetCheckIn, now: number, inWarning: boolean): RowEdge {
	const own = { tone: 'status' as const, colorVar: (STATUS_META[ci.status] ?? STATUS_META.released).colorVar, tint: false };
	if (ci.status === 'released') return own;
	if (isAlert(ci, now)) return { tone: 'alert', colorVar: '--color-error', tint: ci.traffic === 'emergency' };
	if (isCaution(ci, now, inWarning)) return { tone: 'caution', colorVar: '--color-warning', tint: false };
	return own;
}

export interface RowWhy {
	tone: 'alert' | 'caution';
	/** "Not heard for 47m · missed 2 roll calls · no position". */
	text: string;
	/** The one button that resolves it: Responded, or Show on map. */
	action: 'responded' | 'map' | null;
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
 * One missed roll call shows too, so the NCS can clear it.
 */
export function rowWhy(ci: NetCheckIn, now: number, inWarning: boolean): RowWhy | null {
	if (ci.status === 'released') return null;
	const parts: string[] = [];
	const level = staleLevel(ci.lastHeard, now);
	if (ci.traffic === 'emergency') parts.push('Emergency traffic');
	if (level === 'stale' || level === 'overdue') parts.push(`Not heard for ${duration(minutesSince(ci.lastHeard, now))}`);
	if (inWarning) parts.push('Inside an NWS warning');
	if (ci.missedRollCalls > 0) parts.push(`Missed ${ci.missedRollCalls} roll call${ci.missedRollCalls === 1 ? '' : 's'}`);
	if (ci.status === 'missing' && parts.length === 0) parts.push('Marked missing');
	if (parts.length === 0) return null;
	if (ci.status === 'missing' && !hasPosition(ci)) parts.push('no position');
	const text = parts.map((p, i) => (i === 0 ? p : p[0].toLowerCase() + p.slice(1))).join(' · ');
	const action = ci.missedRollCalls > 0 ? 'responded' : hasPosition(ci) ? 'map' : null;
	return { tone: isAlert(ci, now) ? 'alert' : 'caution', text, action };
}

/** The collapsed row's mission text: the first assigned mission that exists, and how many more. */
export function missionLine(ids: readonly string[], byId: ReadonlyMap<string, NetMission>): { title: string; more: number } | null {
	const found = ids.map((id) => byId.get(id)).filter((m): m is NetMission => !!m);
	if (found.length === 0) return null;
	return { title: found[0].title, more: found.length - 1 };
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
export function toggleRowOpen(cur: RowOpen | null, id: string, section: RowSection): RowOpen | null {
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
