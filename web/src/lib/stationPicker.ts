// The station picker's order (missions review M17, §3.3): who can I send?
// Sections come from the roster's own grouping (rosterGroups), reordered so
// the picker leads with who is free: Available → Working → Standing by →
// Needs attention (shown dimmed, still pickable). Checked-out stations are
// never offered. Inside a section rows are alphabetical by the identity the
// row leads with (the tactical call in a bike-ride net), exactly as on the
// roster, so the same station sits in the same place on both tabs.
//
// While the picker is open the sections are held: picking a station makes it
// Assigned, and without the hold it would jump from Available to Working under
// the pointer (and the next pick would land on a different row). A held row
// keeps its section and shows its live status; a station that appears later
// goes where its status puts it. The hold is against the picker's own picks,
// not against trouble: a station that goes Missing, stale or into a warning
// moves to Needs attention at once. Pure, with the clock and warnings injected.
import type { NetCheckIn, NetMission, SAGRequest } from './types';
import { compareRosterRows, rosterGroupOf } from './rosterGroups';
import { stationIdentity, type StationIdentity } from './rosterMeta';
import { isMissionClosed } from './missionMeta';

export type PickerSectionId = 'available' | 'working' | 'standby' | 'attention';

export const PICKER_SECTIONS: ReadonlyArray<{ id: PickerSectionId; label: string }> = [
	{ id: 'available', label: 'Available' },
	{ id: 'working', label: 'Working' },
	{ id: 'standby', label: 'Standing by' },
	{ id: 'attention', label: 'Needs attention' }
];

/** Where a station goes in the picker; null when it is checked out (not offered). */
export function pickerSectionOf(ci: NetCheckIn, now: number, inWarning: boolean): PickerSectionId | null {
	const g = rosterGroupOf(ci, now, inWarning);
	return g === 'out' ? null : g;
}

export interface PickerOptions {
	now: number;
	/** Bike-ride net: rows lead with (and sort by) the tactical call. */
	leadTactical: boolean;
	/** Check-in ids inside an active NWS warning. */
	warningIds: ReadonlySet<string>;
	/** Open missions per check-in id (openMissionCounts); absent = 0. */
	missionCounts?: ReadonlyMap<string, number>;
	/** Sections captured when the picker opened (holdPickerSections). */
	held?: ReadonlyMap<string, PickerSectionId>;
	/** Stations already on the mission being picked for: its own mission is
	 *  in their count, so the row counts only the others. */
	onMission?: ReadonlySet<string>;
	/** Bike-ride net: vehicles on an active SAG leg (sagLegLabels). */
	sagLegs?: ReadonlyMap<string, string>;
}

export interface PickerRow {
	ci: NetCheckIn;
	identity: StationIdentity;
	/** Open missions it is on, apart from the one being picked for (onMission). */
	missions: number;
	/** "On SAG request 1" for a vehicle on an active leg; '' otherwise. */
	sag: string;
	/** In Needs attention: drawn quieter, still pickable. */
	dimmed: boolean;
}

export interface PickerSection {
	id: PickerSectionId;
	label: string;
	rows: PickerRow[];
}

/** Snapshot of each candidate's section, taken when the picker opens. */
export function holdPickerSections(
	candidates: readonly NetCheckIn[],
	o: Pick<PickerOptions, 'now' | 'warningIds'>
): Map<string, PickerSectionId> {
	const held = new Map<string, PickerSectionId>();
	for (const ci of candidates) {
		const s = pickerSectionOf(ci, o.now, o.warningIds.has(ci.id));
		if (s) held.set(ci.id, s);
	}
	return held;
}

/** The non-empty sections in picker order, each alphabetical. */
export function pickerSections(candidates: readonly NetCheckIn[], o: PickerOptions): PickerSection[] {
	const buckets = new Map<PickerSectionId, NetCheckIn[]>();
	for (const ci of candidates) {
		// Checked out is never offered, held or not.
		const live = pickerSectionOf(ci, o.now, o.warningIds.has(ci.id));
		if (!live) continue;
		const s = live === 'attention' ? live : (o.held?.get(ci.id) ?? live);
		const list = buckets.get(s);
		if (list) list.push(ci);
		else buckets.set(s, [ci]);
	}
	const out: PickerSection[] = [];
	for (const meta of PICKER_SECTIONS) {
		const list = buckets.get(meta.id);
		if (!list) continue;
		list.sort((a, b) => compareRosterRows(a, b, o.leadTactical));
		out.push({
			id: meta.id,
			label: meta.label,
			rows: list.map((ci) => ({
				ci,
				identity: stationIdentity(ci, o.leadTactical),
				missions: Math.max(0, (o.missionCounts?.get(ci.id) ?? 0) - (o.onMission?.has(ci.id) ? 1 : 0)),
				sag: o.sagLegs?.get(ci.id) ?? '',
				dimmed: meta.id === 'attention'
			}))
		});
	}
	return out;
}

/** The rows top to bottom, for keyboard movement across sections. */
export function pickerOrder(sections: readonly PickerSection[]): NetCheckIn[] {
	return sections.flatMap((s) => s.rows.map((r) => r.ci));
}

/** Open (not Done, not Cancelled) missions each check-in is on; zero counts are left out. */
export function openMissionCounts(checkIns: readonly NetCheckIn[], missions: readonly NetMission[]): Map<string, number> {
	const open = new Set(missions.filter((m) => !isMissionClosed(m.status)).map((m) => m.id));
	const out = new Map<string, number>();
	for (const ci of checkIns) {
		let n = 0;
		for (const id of ci.missionIds ?? []) if (open.has(id)) n++;
		if (n > 0) out.set(ci.id, n);
	}
	return out;
}

/** "1 mission", "2 missions" ("1 other mission" with other); empty for none. */
export function missionCountLabel(n: number, other = false): string {
	return n <= 0 ? '' : `${n} ${other ? 'other ' : ''}mission${n === 1 ? '' : 's'}`;
}

/** Leg statuses that commit a vehicle (internal/ride: Capacity's activeLegStatuses). */
export const ACTIVE_SAG_LEG_STATUSES: ReadonlySet<string> = new Set(['dispatched', 'enroute', 'onscene', 'loaded']);

/**
 * Ride nets (review M26): which SAG vehicles are on an active leg, as
 * "On SAG request 1" ("On SAG requests 1, 3"), keyed by the vehicle's
 * check-in id. Read from the requests' legs, the same rule the server's
 * vehicle capacity uses, so the mission picker never offers a committed
 * vehicle as if it were free. Vehicles with no active leg are left out.
 */
export function sagLegLabels(requests: readonly Pick<SAGRequest, 'sequence' | 'legs'>[]): Map<string, string> {
	const seqs = new Map<string, Set<number>>();
	for (const r of requests) {
		for (const leg of r.legs ?? []) {
			if (!ACTIVE_SAG_LEG_STATUSES.has(leg.status)) continue;
			const set = seqs.get(leg.vehicleCheckInId) ?? new Set<number>();
			set.add(r.sequence);
			seqs.set(leg.vehicleCheckInId, set);
		}
	}
	const out = new Map<string, string>();
	for (const [id, set] of seqs) {
		const list = [...set].sort((a, b) => a - b);
		out.set(id, `On SAG request${list.length === 1 ? '' : 's'} ${list.join(', ')}`);
	}
	return out;
}
