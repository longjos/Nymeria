// Roster logic that depends on the clock: the urgency sort, the metrics bar
// counts, the metrics filter and SitBoard's "Needs attention" list. Pure, with
// `now` injected, so stores/netcontrol.ts can derive them from the ticking
// `ageClock` and a station going quiet changes its group, the Stale count and
// the filter without any check-in being written.
import type { NetCheckIn, NetMission } from './types';
import { isStaleCheckIn, minutesSince } from './staleness';

/** Smart sort: missing > emergency > stale > available > working > standing by > out. */
export function rosterPriority(ci: NetCheckIn, now: number): number {
	if (ci.status === 'missing') return 0;
	if (ci.traffic === 'emergency') return 1;
	if (isStaleCheckIn(ci, now)) return 2;
	if (ci.status === 'available') return 3;
	if (ci.status === 'assigned' || ci.status === 'enroute') return 4;
	if (ci.status === 'onscene') return 5;
	if (ci.status === 'brb') return 6;
	if (ci.status === 'released') return 10;
	return 7;
}

/** A sorted copy; stable, so rows keep their incoming order inside a priority. */
export function sortRoster(list: readonly NetCheckIn[], now: number): NetCheckIn[] {
	return list
		.map((ci) => ({ ci, p: rosterPriority(ci, now) }))
		.sort((a, b) => a.p - b.p)
		.map((x) => x.ci);
}

/**
 * The `now` the roster sorts by. While the operator is working inside the
 * roster (focus in a card), the caller holds the time focus entered, so a
 * clock tick alone never moves the row under them and drops their focus;
 * ages, stale classes and counts keep using the live clock, and any data
 * change still re-sorts. Pass `heldAt = null` once focus leaves the roster
 * and the deferred moves happen at once.
 */
export function rosterSortNow(liveNow: number, heldAt: number | null): number {
	return heldAt ?? liveNow;
}

export interface NetMetrics {
	totalIn: number;
	available: number;
	assigned: number; // assigned + enroute + onscene
	missing: number; // missing, plus emergency traffic not already missing
	stale: number; // see isStaleCheckIn
	missionsActive: number;
	missionsDone: number;
}

export function computeNetMetrics(cis: readonly NetCheckIn[], ms: readonly NetMission[], now: number): NetMetrics {
	let totalIn = 0, available = 0, assigned = 0, missing = 0, stale = 0;
	for (const ci of cis) {
		if (ci.status === 'released') continue;
		totalIn++;
		switch (ci.status) {
			case 'available': available++; break;
			case 'assigned':
			case 'enroute':
			case 'onscene': assigned++; break;
			case 'missing': missing++; break;
		}
		if (ci.traffic === 'emergency' && ci.status !== 'missing') missing++;
		if (isStaleCheckIn(ci, now)) stale++;
	}
	return {
		totalIn,
		available,
		assigned,
		missing,
		stale,
		missionsActive: ms.filter((m) => m.status !== 'complete').length,
		missionsDone: ms.filter((m) => m.status === 'complete').length
	};
}

export type MetricsFilter = null | 'available' | 'assigned' | 'missing' | 'stale';

/** The metrics bar as a roster filter. */
export function matchesMetricsFilter(ci: NetCheckIn, filter: MetricsFilter, now: number): boolean {
	switch (filter) {
		case 'available': return ci.status === 'available';
		case 'assigned': return ci.status === 'assigned' || ci.status === 'enroute' || ci.status === 'onscene';
		case 'missing': return ci.status === 'missing' || ci.traffic === 'emergency';
		case 'stale': return isStaleCheckIn(ci, now);
		default: return true;
	}
}

// 'weather' items are produced by stores/wxAlerts.ts and merged by callers
// (SituationBoard.svelte) using ATTENTION_REASON_ORDER.
export type AttentionReason = 'missing' | 'emergency' | 'weather' | 'stale' | 'rollcall';

export interface AttentionItem {
	checkIn: NetCheckIn;
	reason: AttentionReason;
	detail: string; // human-readable explanation
	action: string; // primary action label
}

export const ATTENTION_REASON_ORDER: Record<AttentionReason, number> = {
	missing: 0, emergency: 1, weather: 2, stale: 3, rollcall: 4
};

/** One item per station, for its most urgent reason; sorted by reason. */
export function attentionItemsAt(cis: readonly NetCheckIn[], now: number): AttentionItem[] {
	const items: AttentionItem[] = [];
	for (const ci of cis) {
		if (ci.status === 'released') continue;
		if (ci.status === 'missing') {
			items.push({ checkIn: ci, reason: 'missing', detail: `Last heard ${minutesSince(ci.lastHeard, now)}m ago`, action: 'Locate' });
		} else if (ci.traffic === 'emergency') {
			items.push({ checkIn: ci, reason: 'emergency', detail: 'Emergency traffic', action: 'Respond' });
		} else if (isStaleCheckIn(ci, now)) {
			items.push({ checkIn: ci, reason: 'stale', detail: `Stale position (${minutesSince(ci.lastHeard, now)}m)`, action: 'Check' });
		} else if (ci.missedRollCalls >= 2) {
			items.push({ checkIn: ci, reason: 'rollcall', detail: `${ci.missedRollCalls} missed roll calls`, action: 'Call' });
		}
	}
	items.sort((a, b) => ATTENTION_REASON_ORDER[a.reason] - ATTENTION_REASON_ORDER[b.reason]);
	return items;
}
