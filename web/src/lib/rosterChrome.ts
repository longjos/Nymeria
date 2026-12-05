// The roster's chrome above the rows: ONE filter model shared by the metrics
// bar (status half) and the category row (category half), its "N of M · Clear"
// summary, and the pinned-notes line. Pure; `now` and the Attention set are
// passed in (stores/clock.ts ageClock, rosterOrder.ts mergeAttention) so the
// Stale and Attention filters follow the clock without a store write.
import type { NetCheckIn, StationCategory } from './types';
import { isStaleCheckIn, staleLevel } from './staleness';
import { stationCategoryMeta } from './stationCategoryMeta';
import type { RosterGroupId } from './rosterGroups';

/** The metrics bar's filters. `attention` is SitBoard's "Needs attention". */
export type StatusFilter = 'available' | 'tasked' | 'attention' | 'stale';

export interface RosterFilter {
	status: StatusFilter | null;
	category: StationCategory | null;
}

export const NO_FILTER: RosterFilter = Object.freeze({ status: null, category: null });

/** Metric and filter names, full words (review §3.1). */
export const STATUS_FILTER_LABEL: Record<StatusFilter, string> = {
	available: 'Available',
	tasked: 'Tasked',
	attention: 'Attention',
	stale: 'Stale'
};

export function isFiltered(f: RosterFilter): boolean {
	return f.status !== null || f.category !== null;
}

/** Choosing the active status again turns it off; the category is kept. */
export function toggleStatusFilter(f: RosterFilter, status: StatusFilter): RosterFilter {
	return { ...f, status: f.status === status ? null : status };
}

/** Choosing the active category (or null, "All") clears it; the status is kept. */
export function toggleCategoryFilter(f: RosterFilter, category: StationCategory | null): RosterFilter {
	return { ...f, category: category === null || f.category === category ? null : category };
}

/** SitBoard's links ("missing" for Locate / Respond, "stale" for Check). */
export function statusFilterFromSitBoard(filter: string | undefined): StatusFilter | null {
	if (filter === 'missing') return 'attention';
	if (filter === 'stale') return 'stale';
	return null;
}

function matchesStatus(ci: NetCheckIn, status: StatusFilter | null, now: number, attention: ReadonlySet<string>): boolean {
	switch (status) {
		case null: return true;
		case 'available': return ci.status === 'available';
		case 'tasked': return ci.status === 'assigned' || ci.status === 'enroute' || ci.status === 'onscene';
		case 'attention': return attention.has(ci.id);
		case 'stale': return isStaleCheckIn(ci, now);
	}
}

/**
 * Status AND category. `attention` holds the check-in ids on the merged
 * "Needs attention" list, so the filter shows exactly the stations the
 * Attention count counts.
 */
export function matchesRosterFilter(ci: NetCheckIn, f: RosterFilter, now: number, attention: ReadonlySet<string>): boolean {
	if (f.category && (ci.category || 'general') !== f.category) return false;
	return matchesStatus(ci, f.status, now, attention);
}

/** The filtered rows in their incoming order; the same array when unfiltered. */
export function applyRosterFilter(list: NetCheckIn[], f: RosterFilter, now: number, attention: ReadonlySet<string>): NetCheckIn[] {
	if (!isFiltered(f)) return list;
	return list.filter((ci) => matchesRosterFilter(ci, f, now, attention));
}

/** "2 of 13": checked-in stations shown, of all checked in. */
export function filterCount(shown: readonly NetCheckIn[], totalIn: number): string {
	return `${shown.filter((c) => c.status !== 'released').length} of ${totalIn}`;
}

/** "Attention · Medical", for the empty state and screen readers. */
export function filterDescription(f: RosterFilter): string {
	const parts: string[] = [];
	if (f.status) parts.push(STATUS_FILTER_LABEL[f.status]);
	if (f.category) parts.push(stationCategoryMeta[f.category]?.label ?? f.category);
	return parts.join(' · ');
}

export interface CategoryChip {
	category: StationCategory;
	label: string;
	short: string;
	count: number;
}

/** One chip per category in use, alphabetical by the tag the NCS reads. */
export function categoryChips(counts: ReadonlyMap<StationCategory, number>): CategoryChip[] {
	return [...counts.entries()]
		.map(([category, count]) => {
			const meta = stationCategoryMeta[category];
			return { category, label: meta?.label ?? category, short: meta?.short ?? category.toUpperCase(), count };
		})
		.sort((a, b) => a.short.localeCompare(b.short));
}

/**
 * The category row shows when categories tell stations apart (anything but
 * an all-General net), and whenever a filter is on, because it holds the one
 * "N of M · Clear" control.
 */
export function showCategoryRow(counts: ReadonlyMap<StationCategory, number>, f: RosterFilter): boolean {
	if (isFiltered(f)) return true;
	return counts.size > 1 || (counts.size === 1 && !counts.has('general'));
}

/** Going to this station (pin chip, "Find") must clear the filter first. */
export function needsUnfilterToShow(ci: NetCheckIn, f: RosterFilter, now: number, attention: ReadonlySet<string>): boolean {
	return isFiltered(f) && !matchesRosterFilter(ci, f, now, attention);
}

/**
 * What it takes to bring a station's row on screen (a station name in a
 * mission, a pin chip, the command bar's Find; review M21): clear the filter
 * if it hides the row, and open the row's section if it is collapsed.
 * `group` is rosterGroupOf(ci); `groupOpen` whether that section is open.
 */
export function stationJump(
	ci: NetCheckIn,
	f: RosterFilter,
	now: number,
	attention: ReadonlySet<string>,
	group: RosterGroupId,
	groupOpen: boolean
): { clearFilter: boolean; openGroup: RosterGroupId | null } {
	return { clearFilter: needsUnfilterToShow(ci, f, now, attention), openGroup: groupOpen ? null : group };
}

export function pinnedNotesLabel(n: number): string {
	return `${n} pinned note${n === 1 ? '' : 's'}`;
}

/**
 * Pin strip display order: stations that need the NCS now (missing, emergency
 * traffic, overdue) first, then stale ones, so the urgent chip is never the
 * one behind the fade on a narrow panel. The NCS's own pin order holds inside
 * each tier, and the stored order is untouched.
 */
export function pinStripOrder<T extends Pick<NetCheckIn, 'status' | 'traffic' | 'lastHeard'>>(pins: readonly T[], now: number): T[] {
	const tier = (c: T): number => {
		if (c.status === 'missing' || c.traffic === 'emergency') return 0;
		if (c.status !== 'released' && staleLevel(c.lastHeard, now) === 'overdue') return 0;
		return isStaleCheckIn(c, now) ? 1 : 2;
	};
	return pins
		.map((c, i) => ({ c, i, t: tier(c) }))
		.sort((a, b) => a.t - b.t || a.i - b.i)
		.map((x) => x.c);
}
