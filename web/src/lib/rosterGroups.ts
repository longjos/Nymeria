// The roster's sections (design review F25 and §3.1 F): Needs attention,
// Available, Working, Standing by, Checked out. A row's section depends only
// on its status, traffic, staleness and NWS warning; inside a section rows are
// alphabetical by the identity the row leads with. Nothing else orders rows,
// so an APRS position or last-heard update never moves a row, and a status
// change moves it to exactly one predictable place. Pure, with `now` and the
// warning set injected, so the clock and the weather store stay in the caller.
import type { NetCheckIn } from './types';
import { stationIdentity } from './rosterMeta';
import { isStaleCheckIn, staleLevel } from './staleness';
import { ROLL_CALL_ATTENTION_MISSES } from './rollCall';

export type RosterGroupId = 'attention' | 'available' | 'working' | 'standby' | 'out';

export interface RosterGroupMeta {
	id: RosterGroupId;
	/** Heading, sentence case (shown in caps by CSS). */
	label: string;
	/** The header is a toggle that hides the section's rows. */
	collapsible: boolean;
	/** Open when nothing is remembered. */
	defaultOpen: boolean;
}

export const ROSTER_GROUPS: readonly RosterGroupMeta[] = [
	{ id: 'attention', label: 'Needs attention', collapsible: false, defaultOpen: true },
	{ id: 'available', label: 'Available', collapsible: false, defaultOpen: true },
	{ id: 'working', label: 'Working', collapsible: false, defaultOpen: true },
	{ id: 'standby', label: 'Standing by', collapsible: false, defaultOpen: true },
	{ id: 'out', label: 'Checked out', collapsible: true, defaultOpen: false }
];

const META = new Map(ROSTER_GROUPS.map((g) => [g.id, g]));

/**
 * Needs attention holds exactly SitBoard's "Needs attention" stations (and
 * so the Attention metric): Missing, emergency traffic, stale (20 min+),
 * inside an NWS warning, or a completed missed roll call. A station the open
 * roll call is still waiting on stays in its own group (it is awaiting, not
 * missed). A checked-out station is always Checked out.
 */
export function rosterGroupOf(ci: NetCheckIn, now: number, inWarning: boolean): RosterGroupId {
	if (ci.status === 'released') return 'out';
	if (
		ci.status === 'missing' ||
		ci.traffic === 'emergency' ||
		isStaleCheckIn(ci, now) ||
		inWarning ||
		ci.missedRollCalls >= ROLL_CALL_ATTENTION_MISSES
	) return 'attention';
	switch (ci.status) {
		case 'available': return 'available';
		case 'brb': return 'standby';
		default: return 'working'; // assigned, enroute, onscene
	}
}

// Case-insensitive, numbers in numeric order ("SAG 2" before "SAG 10").
const collator = new Intl.Collator('en', { sensitivity: 'base', numeric: true });

/**
 * Alphabetical by the identity the row leads with (callsign, or the tactical
 * call in a bike-ride net), then by the other half, then callsign, then id,
 * so two rows never compare equal and the order is total.
 */
export function compareRosterRows(a: NetCheckIn, b: NetCheckIn, leadTactical: boolean): number {
	const ia = stationIdentity(a, leadTactical);
	const ib = stationIdentity(b, leadTactical);
	return (
		collator.compare(ia.primary, ib.primary) ||
		collator.compare(ia.secondary, ib.secondary) ||
		collator.compare(a.callsign, b.callsign) ||
		(a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
	);
}

export interface RosterGroup extends RosterGroupMeta {
	rows: NetCheckIn[];
	count: number;
}

export interface GroupOptions {
	now: number;
	/** Bike-ride net: rows lead with (and sort by) the tactical call. */
	leadTactical: boolean;
	/** Check-in ids inside an active NWS warning (stores/wxAlerts weatherCheckInIds). */
	warningIds: ReadonlySet<string>;
}

/** The non-empty sections in fixed order, each alphabetical. */
export function groupRoster(list: readonly NetCheckIn[], o: GroupOptions): RosterGroup[] {
	const buckets = new Map<RosterGroupId, NetCheckIn[]>();
	for (const ci of list) {
		const g = rosterGroupOf(ci, o.now, o.warningIds.has(ci.id));
		const rows = buckets.get(g);
		if (rows) rows.push(ci);
		else buckets.set(g, [ci]);
	}
	const out: RosterGroup[] = [];
	for (const meta of ROSTER_GROUPS) {
		const rows = buckets.get(meta.id);
		if (!rows) continue;
		rows.sort((a, b) => compareRosterRows(a, b, o.leadTactical));
		out.push({ ...meta, rows, count: rows.length });
	}
	return out;
}

/**
 * The section count's colour: red only when a row in it is Missing, has
 * emergency traffic or is overdue (review §3.5); amber for anything else
 * that needs attention; neutral when empty. Used for Needs attention.
 */
export function groupTone(rows: readonly NetCheckIn[], now: number): 'alert' | 'caution' | 'neutral' {
	if (rows.length === 0) return 'neutral';
	const alert = rows.some(
		(ci) => ci.status === 'missing' || ci.traffic === 'emergency' || staleLevel(ci.lastHeard, now) === 'overdue'
	);
	return alert ? 'alert' : 'caution';
}

// ---- Remembered open / closed state ----------------------------------------

export const GROUP_OPEN_STORAGE_KEY = 'nymeria.roster.groupsOpen';

export type KV = Pick<Storage, 'getItem' | 'setItem'>;

function readAll(key: string, storage: KV | null): Record<string, boolean> {
	if (!storage) return {};
	try {
		const parsed: unknown = JSON.parse(storage.getItem(key) ?? '{}');
		if (!parsed || typeof parsed !== 'object') return {};
		const out: Record<string, boolean> = {};
		for (const [k, v] of Object.entries(parsed)) if (typeof v === 'boolean') out[k] = v;
		return out;
	} catch {
		return {};
	}
}

/**
 * A section's remembered open state under `key` (one JSON object of
 * id → boolean per list), else `fallback`. Shared by the roster and the
 * Missions tab so both remember their collapsed sections the same way.
 */
export function readOpenState(key: string, id: string, fallback: boolean, storage: KV | null): boolean {
	return readAll(key, storage)[id] ?? fallback;
}

/** Remember a section's open state under `key`; storage failures (private mode, quota) are ignored. */
export function writeOpenState(key: string, id: string, open: boolean, storage: KV | null): void {
	if (!storage) return;
	try {
		storage.setItem(key, JSON.stringify({ ...readAll(key, storage), [id]: open }));
	} catch {
		// Not remembered; the section still toggles for this session.
	}
}

/** Whether a section is open: what the NCS last chose, else its default. */
export function readGroupOpen(id: RosterGroupId, storage: KV | null): boolean {
	return readOpenState(GROUP_OPEN_STORAGE_KEY, id, META.get(id)?.defaultOpen ?? true, storage);
}

/** Remember a section's open state. */
export function writeGroupOpen(id: RosterGroupId, open: boolean, storage: KV | null): void {
	writeOpenState(GROUP_OPEN_STORAGE_KEY, id, open, storage);
}
