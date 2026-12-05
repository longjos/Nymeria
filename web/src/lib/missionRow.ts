// A mission row's decisions (missions review §3, M1 / M2 / M30), pure so the
// Missions tab, SitBoard and the roster's MissionPicker agree: which group a
// mission is in, the one order missions are listed in, what colour its edge
// is, the "Needs a station" why line, when a waiting mission is late, and
// the short list of who is on it. `now` is always passed in (stores/clock.ts
// ageClock) so a waiting mission turns late on the tick; tests pass a fixed
// clock. Nothing here reorders on a clock tick or a position update: order
// depends only on priority, created time and id.
import type { NetCheckIn, NetMission } from './types';
import { isMissionClosed, missionStatusMeta } from './missionMeta';
import { stationIdentity, trafficLabel } from './rosterMeta';
import { toggleRowOpen } from './rosterRow';
import { readOpenState, writeOpenState, type KV } from './rosterGroups';
import { minutesSince } from './staleness';
import { detectFormat, parsePlusCode, parseMGRS, isGeocodeError, type RefPoint } from './geocodes';

const MIN = 60_000;

// ---- Groups ---------------------------------------------------------------

/** What the mission needs from NCS, in the order the tab lists them. */
export type MissionGroup = 'needs' | 'working' | 'closed';

export const MISSION_GROUPS: readonly MissionGroup[] = ['needs', 'working', 'closed'];

/** The shared wording for "nobody is on this job": Missions tab, SitBoard, group header. */
export const NEEDS_A_STATION = 'Needs a station';

export interface MissionGroupMeta {
	/** Heading, sentence case (shown in caps by CSS). */
	label: string;
	/** The header is a toggle that hides the group's rows. */
	collapsible: boolean;
	/** Open when nothing is remembered. */
	defaultOpen: boolean;
}

/** Closed collapses and starts collapsed, as Checked out does on the roster. */
export const MISSION_GROUP_META: Record<MissionGroup, MissionGroupMeta> = {
	needs: { label: NEEDS_A_STATION, collapsible: false, defaultOpen: true },
	working: { label: 'Working', collapsible: false, defaultOpen: true },
	closed: { label: 'Closed', collapsible: true, defaultOpen: false }
};

/**
 * Closed when Done or Cancelled; otherwise Working once any station is on
 * it, else Needs a station. Status open/active is not consulted: the server
 * moves open <-> in progress with the first / last station, and a manual
 * override to In progress with nobody on it still needs a station.
 */
export function missionGroup(m: Pick<NetMission, 'status'>, stationCount: number): MissionGroup {
	if (isMissionClosed(m.status)) return 'closed';
	return stationCount > 0 ? 'working' : 'needs';
}

// ---- Order ----------------------------------------------------------------

const PRIORITY_RANK: Record<string, number> = { emergency: 0, priority: 1, welfare: 2, routine: 3 };

/** Emergency 0 … Routine 3; anything unknown ranks with Routine. */
export function missionPriorityRank(priority: string | null | undefined): number {
	return (priority && Object.hasOwn(PRIORITY_RANK, priority)) ? PRIORITY_RANK[priority] : PRIORITY_RANK.routine;
}

/** Epoch ms, or +Infinity when missing / unparseable (sorts after dated ones). */
function timeOf(iso: string | null | undefined): number {
	const t = iso ? Date.parse(iso) : NaN;
	return Number.isFinite(t) ? t : Number.POSITIVE_INFINITY;
}

function byId(a: { id: string }, b: { id: string }): number {
	return a.id < b.id ? -1 : a.id > b.id ? 1 : 0;
}

/**
 * The one order for live missions (M30): priority, then oldest first (the
 * job that has waited longest), then id so equal missions never swap. A new
 * array; the input is not touched.
 */
export function sortMissions<T extends Pick<NetMission, 'id' | 'priority' | 'createdAt'>>(missions: readonly T[]): T[] {
	return [...missions].sort((a, b) => {
		const p = missionPriorityRank(a.priority) - missionPriorityRank(b.priority);
		if (p !== 0) return p;
		const ta = timeOf(a.createdAt);
		const tb = timeOf(b.createdAt);
		if (ta !== tb) return ta < tb ? -1 : 1;
		return byId(a, b);
	});
}

/** Closed missions: the most recently closed first, then id. No close time goes last. */
export function sortClosedMissions<T extends Pick<NetMission, 'id' | 'completedAt'>>(missions: readonly T[]): T[] {
	return [...missions].sort((a, b) => {
		const ta = timeOf(a.completedAt);
		const tb = timeOf(b.completedAt);
		if (ta !== tb) {
			if (ta === Number.POSITIVE_INFINITY) return 1;
			if (tb === Number.POSITIVE_INFINITY) return -1;
			return tb - ta;
		}
		return byId(a, b);
	});
}

export type MissionGroups<T> = Record<MissionGroup, T[]>;

/** Missions split by group, each group in its own order (live: sortMissions; closed: newest first). */
export function groupMissions<T extends NetMission>(missions: readonly T[], stationCount: (id: string) => number): MissionGroups<T> {
	const out: MissionGroups<T> = { needs: [], working: [], closed: [] };
	for (const m of missions) out[missionGroup(m, stationCount(m.id))].push(m);
	return {
		needs: sortMissions(out.needs),
		working: sortMissions(out.working),
		closed: sortClosedMissions(out.closed)
	};
}

/** The groups flattened: Needs a station, then Working, then Closed. */
export function orderMissions<T extends NetMission>(missions: readonly T[], stationCount: (id: string) => number): T[] {
	const g = groupMissions(missions, stationCount);
	return [...g.needs, ...g.working, ...g.closed];
}

// ---- Sections on the Missions tab (M1, M25) --------------------------------

export interface MissionGroupView<T> extends MissionGroupMeta {
	id: MissionGroup;
	rows: T[];
	count: number;
}

/**
 * The tab's sections: the non-empty groups in fixed order (Needs a station,
 * Working, Closed), each in its own order, with counts. Rows move between
 * sections only when a station comes or goes or the mission closes; a
 * position update, a last-heard tick or socket arrival order never moves one.
 */
export function missionSections<T extends NetMission>(missions: readonly T[], stationCount: (id: string) => number): MissionGroupView<T>[] {
	const g = groupMissions(missions, stationCount);
	return MISSION_GROUPS.filter((id) => g[id].length > 0).map((id) => ({
		id,
		...MISSION_GROUP_META[id],
		rows: g[id],
		count: g[id].length
	}));
}

/** The rows on screen in order (collapsed sections skipped), for focus neighbours. */
export function visibleMissionOrder<T>(sections: readonly MissionGroupView<T>[], isOpen: (id: MissionGroup) => boolean): T[] {
	return sections.flatMap((s) => (isOpen(s.id) ? s.rows : []));
}

/**
 * The Needs a station count's colour, as the roster colours Needs attention:
 * red when an unassigned emergency is in it, amber when any row is late,
 * neutral otherwise. It counts lateness only, on purpose: a Priority row's
 * edge is amber from the start (missionEdge), but the header warns only once
 * something has waited past its threshold, as Needs attention only counts
 * rows worth alerting on.
 */
export function missionSectionTone(
	rows: readonly (MissionWaitFields & Pick<NetMission, 'id'>)[],
	stationCount: (id: string) => number,
	now: number
): 'alert' | 'caution' | 'neutral' {
	let tone: 'alert' | 'caution' | 'neutral' = 'neutral';
	for (const m of rows) {
		const level = waitLevel(m, stationCount(m.id), now);
		if (level === 'alert') return 'alert';
		if (level === 'late') tone = 'caution';
	}
	return tone;
}

/**
 * The Missions tab's count (M3): how many missions need a station, so an NCS
 * on the Roster or SitBoard sees a job waiting. Its tone is the Needs a
 * station header's (missionSectionTone): red with an unassigned emergency,
 * amber once one is late, neutral otherwise. `label` is the count's
 * accessible name; '' (and no count drawn) when nothing waits.
 */
export function missionTabCount(
	missions: readonly NetMission[],
	stationCount: (id: string) => number,
	now: number
): { count: number; tone: 'alert' | 'caution' | 'neutral'; label: string } {
	let count = 0;
	let alert = 0;
	let late = 0;
	for (const m of missions) {
		const level = waitLevel(m, stationCount(m.id), now);
		if (level === 'none') continue;
		count++;
		if (level === 'alert') alert++;
		else if (level === 'late') late++;
	}
	if (count === 0) return { count: 0, tone: 'neutral', label: '' };
	const head = `${count} mission${count === 1 ? ' needs' : 's need'} a station`;
	if (alert > 0) return { count, tone: 'alert', label: `${head}, ${alert === 1 ? '1 an emergency' : `${alert} emergencies`}` };
	if (late > 0) return { count, tone: 'caution', label: `${head}, ${late} late` };
	return { count, tone: 'neutral', label: head };
}

/** Live missions with the waiting ones first (SitBoard, M3): Needs a station, then Working; closed left out. */
export function liveMissionsByNeed<T extends NetMission>(missions: readonly T[], stationCount: (id: string) => number): T[] {
	const g = groupMissions(missions, stationCount);
	return [...g.needs, ...g.working];
}

/** The Missions metric opens Closed when there is nothing open to show and something closed. */
export function metricOpensClosed(missions: readonly Pick<NetMission, 'status'>[]): boolean {
	return missions.length > 0 && missions.every((m) => isMissionClosed(m.status));
}

export const MISSION_GROUP_OPEN_STORAGE_KEY = 'nymeria.missions.groupsOpen';

/** Whether a mission group is open: what the NCS last chose, else its default (Closed: collapsed). */
export function readMissionGroupOpen(id: MissionGroup, storage: KV | null): boolean {
	return readOpenState(MISSION_GROUP_OPEN_STORAGE_KEY, id, MISSION_GROUP_META[id].defaultOpen, storage);
}

/** Remember a mission group's open state, apart from the roster's. */
export function writeMissionGroupOpen(id: MissionGroup, open: boolean, storage: KV | null): void {
	writeOpenState(MISSION_GROUP_OPEN_STORAGE_KEY, id, open, storage);
}

// ---- Waiting and late (owner decision Q5: N minutes *unassigned*) ---------

/**
 * How long a mission may wait with nobody on it before it is late. No due
 * time in the model: an unassigned Emergency is late at once; Priority and
 * Welfare after 5 minutes; Routine (and anything unknown) after 15. Each
 * threshold is inclusive, as in staleness.ts.
 */
export const LATE_AFTER_MS: Readonly<Record<'emergency' | 'priority' | 'welfare' | 'routine', number>> = {
	emergency: 0,
	priority: 5 * MIN,
	welfare: 5 * MIN,
	routine: 15 * MIN
};

function lateAfter(priority: string): number {
	return Object.hasOwn(LATE_AFTER_MS, priority) ? LATE_AFTER_MS[priority as keyof typeof LATE_AFTER_MS] : LATE_AFTER_MS.routine;
}

/** The fields a mission's wait and edge are decided from. */
export type MissionWaitFields = Pick<NetMission, 'status' | 'priority' | 'createdAt' | 'unassignedSince'>;

/**
 * When the mission started waiting for a station: the server's
 * unassignedSince (create, last station off, reopen), else createdAt for a
 * mission from before it existed. '' when neither parses.
 */
export function waitingSince(m: Pick<NetMission, 'createdAt' | 'unassignedSince'>): string {
	if (m.unassignedSince && Number.isFinite(Date.parse(m.unassignedSince))) return m.unassignedSince;
	return Number.isFinite(Date.parse(m.createdAt)) ? m.createdAt : '';
}

/**
 * 'none': not waiting (a station is on it, or it is closed). 'alert': an
 * unassigned Emergency (red). 'late': past its threshold (amber). 'waiting':
 * needs a station but is not late yet. Counted from waitingSince, so a
 * mission that just lost its last station or was reopened gets its full
 * grace period; with no usable time it is never late (except Emergency,
 * which always is).
 */
export type WaitLevel = 'none' | 'waiting' | 'late' | 'alert';

export function waitLevel(m: MissionWaitFields, stationCount: number, now: number): WaitLevel {
	if (missionGroup(m, stationCount) !== 'needs') return 'none';
	if (m.priority === 'emergency') return 'alert';
	const since = waitingSince(m);
	if (!since) return 'waiting';
	return now - Date.parse(since) >= lateAfter(m.priority) ? 'late' : 'waiting';
}

// ---- Edge (owner decision Q7: attention, not priority) ---------------------

export interface MissionEdge {
	/** alert red · caution amber · working blue · waiting neutral · closed muted. */
	tone: 'alert' | 'caution' | 'working' | 'waiting' | 'closed';
	/** app.css token for the 6 px edge. */
	colorVar: string;
	/** An open emergency: the row gets the emergency tint (the only red fill). */
	tint: boolean;
}

/**
 * Red for an emergency that is not closed (being worked or not). Amber for a
 * mission that needs a station and is either late or Priority (owner rule
 * Q7, "amber for needs-a-station-and-late or Priority"). Blue once a station
 * is on it, Priority included: amber on a staffed row would say nothing.
 * Neutral while a non-Priority mission waits inside its threshold. Muted
 * once closed: a finished emergency is not red (M7).
 */
export function missionEdge(m: MissionWaitFields, stationCount: number, now: number): MissionEdge {
	const group = missionGroup(m, stationCount);
	if (group === 'closed') return { tone: 'closed', colorVar: '--mission-edge-closed', tint: false };
	if (m.priority === 'emergency') return { tone: 'alert', colorVar: '--color-error', tint: true };
	if (group === 'working') return { tone: 'working', colorVar: '--mission-edge-working', tint: false };
	if (m.priority === 'priority' || waitLevel(m, stationCount, now) === 'late') {
		return { tone: 'caution', colorVar: '--color-warning', tint: false };
	}
	return { tone: 'waiting', colorVar: '--mission-edge-waiting', tint: false };
}

// ---- Why line (M2) ---------------------------------------------------------

export interface MissionWhy {
	/** alert red (Emergency), caution amber (late), neutral muted (waiting, not late). */
	tone: 'alert' | 'caution' | 'neutral';
	/** "Needs a station · waiting 3m". */
	text: string;
	/** The one button that resolves it. */
	action: 'assign';
}

function duration(mins: number): string {
	const h = Math.floor(mins / 60);
	const m = mins % 60;
	return h === 0 ? `${m}m` : m === 0 ? `${h}h` : `${h}h ${m}m`;
}

/** The line a mission with nobody on it gets; null otherwise (and always when closed). */
export function missionWhy(m: MissionWaitFields, stationCount: number, now: number): MissionWhy | null {
	const level = waitLevel(m, stationCount, now);
	if (level === 'none') return null;
	const tone = level === 'alert' ? 'alert' : level === 'late' ? 'caution' : 'neutral';
	const since = waitingSince(m);
	const text = since ? `${NEEDS_A_STATION} · waiting ${duration(minutesSince(since, now))}` : NEEDS_A_STATION;
	return { tone, text, action: 'assign' };
}

/** app.css text token for a why tone (>= 4.5:1 on the panel and the emergency tint). */
export const MISSION_WHY_TEXT_VAR: Record<MissionWhy['tone'], string> = {
	alert: '--color-error-text',
	caution: '--color-warning',
	neutral: '--color-text-muted'
};

// ---- Who is on it ----------------------------------------------------------

export interface StationSummary {
	/** Leading names, by stationIdentity (tactical first in ride nets). */
	names: string[];
	/** How many more past the limit. */
	more: number;
	/** "Medic 1 · Rest Stop 3 · +2"; '' when nobody. */
	text: string;
}

/** Names only, for a collapsed row: up to `max`, then "+N". */
export function stationSummary(
	stations: readonly Pick<NetCheckIn, 'callsign' | 'tacticalCall'>[],
	leadTactical: boolean,
	max = 3
): StationSummary {
	const names = stations.slice(0, max).map((s) => stationIdentity(s, leadTactical).primary);
	const more = Math.max(0, stations.length - names.length);
	const text = [...names, ...(more > 0 ? [`+${more}`] : [])].join(' · ');
	return { names, more, text };
}

// ---- The collapsed row (missions review §3.2, M8 / M9 / M29) --------------

export interface MissionLocationSummary {
	/** mission: its own location text; coords: its own coordinates only; link: the first linked location. */
	source: 'mission' | 'coords' | 'link';
	/** The text to show ('' for coords: the row formats them). */
	text: string;
	/** Further linked locations, shown as "+N". */
	more: number;
}

const sameLabel = (a: string, b: string) => a.trim().toLowerCase() === b.trim().toLowerCase();

/**
 * One location for a collapsed row (M8): the mission's own (its text, else
 * its coordinates), else the first linked location; the rest as "+N". A link
 * that only repeats the mission's location is not counted twice.
 */
export function missionLocationSummary(
	m: Pick<NetMission, 'location' | 'lat' | 'lon'>,
	linked: readonly string[]
): MissionLocationSummary | null {
	const own = (m.location ?? '').trim();
	if (own) return { source: 'mission', text: own, more: linked.filter((l) => !sameLabel(l, own)).length };
	if (m.lat != null && m.lon != null) return { source: 'coords', text: '', more: linked.length };
	if (linked.length) return { source: 'link', text: linked[0], more: linked.length - 1 };
	return null;
}

function localTime(iso: string): string {
	return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' });
}

/**
 * The row's age and what it means (M9). Live: time since created ("3h 8m"),
 * titled with the created time. Done: how long it took ("took 45m"),
 * titled "Done 14:02 · took 45m"; Cancelled: "cancelled after 1h 14m".
 * Closed with no close time: nothing (the pill already names the status). `fmt` formats a clock time (tests pass a
 * fixed one; the default is local HH:MM).
 */
export function missionAge(
	m: Pick<NetMission, 'status' | 'createdAt' | 'completedAt'>,
	now: number,
	fmt: (iso: string) => string = localTime
): { text: string; title: string } {
	const start = Date.parse(m.createdAt);
	if (isMissionClosed(m.status)) {
		// The status pill already names the state, so with no close time
		// there is nothing more to say (a legacy cancel never stamped one).
		const end = m.completedAt ? Date.parse(m.completedAt) : NaN;
		if (!Number.isFinite(end) || !Number.isFinite(start)) return { text: '', title: '' };
		const word = missionStatusMeta(m.status).label;
		const span = duration(Math.max(0, Math.floor((end - start) / MIN)));
		const at = `${word} ${fmt(m.completedAt!)}`;
		// A cancelled job was not done, so it did not "take" anything.
		if (m.status === 'cancelled') return { text: `cancelled after ${span}`, title: `${at} · after ${span}` };
		return { text: `took ${span}`, title: `${at} · took ${span}` };
	}
	if (!Number.isFinite(start)) return { text: '', title: '' };
	return { text: duration(minutesSince(m.createdAt, now)), title: `Created ${fmt(m.createdAt)}` };
}

export type MissionMenuId = 'assign' | 'note' | 'link' | 'priority' | 'edit' | 'map' | 'cancel';

/** The four mission priorities, least urgent first (the create form, the
 *  expanded row's select and the ⋯ menu list them in this order). */
export const MISSION_PRIORITIES = ['routine', 'priority', 'welfare', 'emergency'] as const;
export type MissionPriority = (typeof MISSION_PRIORITIES)[number];

export interface MissionMenuItem {
	id: MissionMenuId;
	label: string;
	danger?: boolean;
	separatorBefore?: boolean;
	/** 'priority' items: a menuitemradio for this priority. */
	priority?: MissionPriority;
	checked?: boolean;
	/** Heading shown above the first item of a radio group. */
	groupLabel?: string;
}

/**
 * The row's ⋯ menu (§3.4), in this order: Assign station · Add note · Link
 * location · Priority (four radios, the current one checked; M16) · Edit
 * title and details · Show on map · Cancel mission. A closed mission takes
 * notes and a fix to its title and details, and can be shown on the map; its
 * priority is history, and reopening it is the status pill's job. Cancel
 * mission is last and the only dangerous item.
 */
export function missionMenuItems(m: Pick<NetMission, 'status' | 'priority'>, o: { canShowOnMap: boolean }): MissionMenuItem[] {
	const closed = isMissionClosed(m.status);
	const items: MissionMenuItem[] = [];
	if (!closed) items.push({ id: 'assign', label: 'Assign station' });
	items.push({ id: 'note', label: 'Add note' });
	if (!closed) {
		items.push({ id: 'link', label: 'Link location' });
		MISSION_PRIORITIES.forEach((p, i) =>
			items.push({
				id: 'priority',
				label: trafficLabel(p),
				priority: p,
				checked: m.priority === p,
				...(i === 0 ? { separatorBefore: true, groupLabel: 'Priority' } : {})
			})
		);
	}
	items.push({ id: 'edit', label: 'Edit title and details', ...(closed ? {} : { separatorBefore: true }) });
	if (o.canShowOnMap) items.push({ id: 'map', label: 'Show on map' });
	if (!closed) items.push({ id: 'cancel', label: 'Cancel mission', danger: true, separatorBefore: true });
	return items;
}

/** The title button's name (M29): title, status, priority unless Routine, stations or need. */
export function missionRowLabel(m: Pick<NetMission, 'title' | 'status' | 'priority'>, stationCount: number, expanded: boolean): string {
	const parts = [m.title, missionStatusMeta(m.status).label];
	if (m.priority && m.priority !== 'routine') parts.push(trafficLabel(m.priority));
	if (!isMissionClosed(m.status)) {
		parts.push(stationCount === 0 ? NEEDS_A_STATION.toLowerCase() : `${stationCount} station${stationCount === 1 ? '' : 's'}`);
	}
	return `${parts.join(', ')}. ${expanded ? 'Hide' : 'Show'} details`;
}

// ---- One expanded mission (M18) --------------------------------------------

/** What the one expanded mission shows: its details, or one editor in place. */
export type MissionSection = 'details' | 'assign' | 'link' | 'note' | 'edit';

export interface MissionOpen {
	id: string;
	section: MissionSection;
}

/** The roster's one-expanded-row rule (rosterRow.toggleRowOpen), for missions. */
export function toggleMissionOpen(cur: MissionOpen | null, id: string, section: MissionSection): MissionOpen | null {
	return toggleRowOpen(cur, id, section);
}

/**
 * Open a mission from elsewhere (its name on a roster row, a SitBoard row;
 * review M21): the group it sits in, that group if it has to be opened
 * (Closed is collapsed), and the expanded state. A mission the NCS already
 * has open keeps its editor; any other is expanded at its details.
 * `hasDraft`: the note composer holds unsent text (keepDraftOf names the
 * mission whose draft must be kept).
 */
export function missionJump(
	m: Pick<NetMission, 'id' | 'status'>,
	stationCount: number,
	cur: MissionOpen | null,
	isOpen: (g: MissionGroup) => boolean,
	hasDraft = false
): { group: MissionGroup; openGroup: MissionGroup | null; open: MissionOpen; keepDraftOf: string | null } {
	const group = missionGroup(m, stationCount);
	return {
		group,
		openGroup: isOpen(group) ? null : group,
		open: cur?.id === m.id ? cur : { id: m.id, section: 'details' },
		// A note being written on another mission folds away with it; its
		// unsent text is kept for when that note is reopened, not thrown away.
		keepDraftOf: cur && cur.id !== m.id && cur.section === 'note' && hasDraft ? cur.id : null
	};
}

// ---- Editing in place (M16) ------------------------------------------------

/** A net location an edited mission location can name: its label and the
 *  point it puts the mission at (null for a location with no point). */
export interface EditPlace {
	label: string;
	point: { lat: number; lon: number } | null;
}

export interface ResolvedPlace {
	lat: number;
	lon: number;
	/** What the text was read as, for the hint under the field. */
	source: 'location' | 'coords' | 'pluscode' | 'mgrs';
}

const COORDS_RE = /^\s*(-?\d{1,3}(?:\.\d+)?)\s*(?:,\s*|\s+)(-?\d{1,3}(?:\.\d+)?)\s*$/;

/**
 * Where an edited location puts the mission on the map: a net location named
 * by its label (case and outer spaces ignored), decimal "lat, lon", or a Plus
 * Code / MGRS reference. Anything else is text only (null), and the edit
 * clears the old point rather than leave the mission pinned somewhere its
 * words no longer say. `ref` recovers a short Plus Code.
 */
export function resolveEditedLocation(text: string, places: readonly EditPlace[], ref: RefPoint | null): ResolvedPlace | null {
	const t = text.trim();
	if (!t) return null;
	const key = t.toLowerCase();
	const named = places.find((p) => p.label.trim().toLowerCase() === key);
	if (named) return named.point ? { ...named.point, source: 'location' } : null;
	const c = COORDS_RE.exec(t);
	if (c) {
		const lat = Number(c[1]);
		const lon = Number(c[2]);
		return Math.abs(lat) <= 90 && Math.abs(lon) <= 180 ? { lat, lon, source: 'coords' } : null;
	}
	const format = detectFormat(t);
	if (format === 'pluscode' || format === 'mgrs') {
		const r = format === 'pluscode' ? parsePlusCode(t, ref) : parseMGRS(t);
		if (!isGeocodeError(r)) return { lat: r.lat, lon: r.lon, source: format };
	}
	return null;
}

/** What an edit sends: only the fields that changed. Never status or
 *  completedAt, so an edit can't move a mission through its lifecycle. */
export interface MissionEditPatch {
	title?: string;
	description?: string;
	location?: string;
	lat?: number | null;
	lon?: number | null;
}

export interface MissionEditDraft {
	title: string;
	description: string;
	location: string;
	/**
	 * The values the editor opened on. A field is sent only if the draft
	 * differs from these, so a field another operator changed while the
	 * editor was open, and this NCS never touched, is not written back.
	 */
	base?: { title: string; description: string; location: string };
}

/**
 * The PUT body for an in-place edit. Fields are trimmed and compared trimmed;
 * an unchanged field is left out, and an empty patch means nothing to write.
 * A changed location takes the point `resolve` finds for it, or clears the
 * old point (null) when it has none.
 */
export function missionEditPatch(
	m: Pick<NetMission, 'title' | 'description' | 'location'>,
	draft: MissionEditDraft,
	resolve: (location: string) => ResolvedPlace | null
): { ok: true; patch: MissionEditPatch } | { ok: false; error: string } {
	const title = draft.title.trim();
	if (!title) return { ok: false, error: 'A mission needs a title' };
	const was = draft.base ?? { title: m.title, description: m.description ?? '', location: m.location ?? '' };
	const patch: MissionEditPatch = {};
	if (title !== was.title.trim()) patch.title = title;
	const description = draft.description.trim();
	if (description !== was.description.trim()) patch.description = description;
	const location = draft.location.trim();
	if (location !== was.location.trim()) {
		const at = location ? resolve(location) : null;
		patch.location = location;
		patch.lat = at ? at.lat : null;
		patch.lon = at ? at.lon : null;
	}
	return { ok: true, patch };
}

// ---- Quick create (M20) ------------------------------------------------------

/**
 * How many things the folded "More" form holds beyond the title: a priority
 * other than Routine, a location, a description, each station and each
 * linked location. The More button shows it, so a fold never hides what
 * Enter will send; 0 means Enter makes a plain Routine mission.
 */
export function missionDraftExtras(d: { priority: string; location: string; description: string; assignees: number; links: number }): number {
	return (
		(d.priority && d.priority !== 'routine' ? 1 : 0) +
		(d.location.trim() ? 1 : 0) +
		(d.description.trim() ? 1 : 0) +
		d.assignees +
		d.links
	);
}
