// Roster logic that depends on the clock: the held sort clock (the sections
// themselves live in rosterGroups.ts), the metrics bar counts, the metrics
// filter and SitBoard's "Needs attention" list. Pure, with `now` injected, so
// stores/netcontrol.ts can derive them from the ticking `ageClock` and a
// station going quiet changes its section, the Stale count and the filter
// without any check-in being written.
import type { NetCheckIn, NetMission } from './types';
import { isStaleCheckIn, minutesSince, staleLevel } from './staleness';
import { ROLL_CALL_ATTENTION_MISSES } from './rollCall';
import { isMissionClosed } from './missionMeta';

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
		missionsActive: ms.filter((m) => !isMissionClosed(m.status)).length,
		/** Closed: Done and Cancelled. */
		missionsDone: ms.filter((m) => isMissionClosed(m.status)).length
	};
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
		} else if (ci.missedRollCalls >= ROLL_CALL_ATTENTION_MISSES) {
			const n = ci.missedRollCalls;
			items.push({ checkIn: ci, reason: 'rollcall', detail: `${n} missed roll call${n === 1 ? '' : 's'}`, action: 'Call' });
		}
	}
	items.sort((a, b) => ATTENTION_REASON_ORDER[a.reason] - ATTENTION_REASON_ORDER[b.reason]);
	return items;
}

/**
 * SitBoard's "Needs attention" list and the metrics bar's Attention count:
 * the roster items plus stations inside an active NWS warning
 * (stores/wxAlerts.ts wxWeatherAttentionItems), one item per station for its
 * most urgent reason. A stale station inside a warning is one station that
 * needs attention, not two, so the count matches the rows SitBoard lists and
 * the stations the Attention filter shows.
 */
export function mergeAttention(rosterItems: readonly AttentionItem[], weatherItems: readonly AttentionItem[]): AttentionItem[] {
	const best = new Map<string, AttentionItem>();
	for (const item of [...rosterItems, ...weatherItems]) {
		const cur = best.get(item.checkIn.id);
		if (!cur || ATTENTION_REASON_ORDER[item.reason] < ATTENTION_REASON_ORDER[cur.reason]) best.set(item.checkIn.id, item);
	}
	return [...best.values()].sort((a, b) => ATTENTION_REASON_ORDER[a.reason] - ATTENTION_REASON_ORDER[b.reason]);
}

/**
 * The Attention metric's colour: red only when something on the list is
 * Missing, emergency traffic or overdue (review §3.5); amber for anything
 * else on it (stale, roll call, weather); neutral when it is empty.
 */
export function attentionTone(items: readonly AttentionItem[], now: number): 'alert' | 'caution' | 'neutral' {
	if (items.length === 0) return 'neutral';
	return items.some((i) => attentionItemTone(i, now) === 'alert') ? 'alert' : 'caution';
}

/**
 * One "needs attention" row's colour (SitBoard): red when its station is
 * Missing, has emergency traffic or is overdue; amber for every other reason
 * (stale, a missed roll call, inside a weather warning). Same rule as the
 * roster's edge and the Attention metric.
 */
export function attentionItemTone(item: AttentionItem, now: number): 'alert' | 'caution' {
	const c = item.checkIn;
	return c.status === 'missing' || c.traffic === 'emergency' || staleLevel(c.lastHeard, now) === 'overdue'
		? 'alert'
		: 'caution';
}
