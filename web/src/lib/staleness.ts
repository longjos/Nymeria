// "How long since we heard this station" — the ONE place the 10 / 20 / 30
// minute thresholds live. The roster ages, the pin strip, the Stale metric and
// filter, the urgency sort, SitBoard's "Needs attention", the dashboard's
// resource summary and the ride/course age chips (rideMeta.ts) all read them
// from here. Pure: no store imports, `now` is always an explicit parameter so
// callers pass a ticking clock (stores/clock.ts `ageClock`) and tests pass a
// fixed one.
import type { NetCheckIn } from './types';

const MIN = 60_000;

/** From 10 min a station is "aging": its age turns amber-yellow. */
export const AGING_MS = 10 * MIN;
/** From 20 min a station is stale: it counts in the Stale metric and sorts up. */
export const STALE_MS = 20 * MIN;
/** From 30 min a station is overdue: its age reads "OVERDUE" in red. */
export const OVERDUE_MS = 30 * MIN;

export type StaleLevel = 'fresh' | 'aging' | 'stale' | 'overdue';

/** Milliseconds since `iso`; NaN when it doesn't parse. */
function elapsed(iso: string, now: number): number {
	return now - Date.parse(iso);
}

/**
 * Each threshold is inclusive: exactly 20 min is stale (the same rule as
 * rideMeta.ageState). An empty or unparseable time is 'fresh' — a missing
 * timestamp is a data problem, not an overdue station.
 */
export function staleLevel(iso: string, now: number): StaleLevel {
	const ms = elapsed(iso, now);
	if (!(ms >= AGING_MS)) return 'fresh';
	if (ms < STALE_MS) return 'aging';
	if (ms < OVERDUE_MS) return 'stale';
	return 'overdue';
}

const LEVEL_CLASS: Record<StaleLevel, string> = {
	fresh: '',
	aging: 'stale-yellow',
	stale: 'stale-amber',
	overdue: 'overdue'
};

/** The roster's CSS class for an age label. */
export function staleClass(iso: string, now: number): string {
	return LEVEL_CLASS[staleLevel(iso, now)];
}

/** Whole minutes since `iso`, floored, never negative (clock skew). */
export function minutesSince(iso: string, now: number): number {
	const ms = elapsed(iso, now);
	return Number.isFinite(ms) ? Math.max(0, Math.floor(ms / MIN)) : 0;
}

/** "9m ago", or "31m OVERDUE" from 30 minutes. */
export function ageLabel(iso: string, now: number): string {
	const mins = minutesSince(iso, now);
	return staleLevel(iso, now) === 'overdue' ? `${mins}m OVERDUE` : `${mins}m ago`;
}

/**
 * The compact age for chips and rows: "9m", "1h 35m overdue". Empty when the
 * time is missing or unparseable (show nothing rather than "0m").
 */
export function ageShort(iso: string, now: number): string {
	if (!Number.isFinite(elapsed(iso, now))) return '';
	const mins = minutesSince(iso, now);
	const h = Math.floor(mins / 60);
	const m = mins % 60;
	const text = h === 0 ? `${m}m` : m === 0 ? `${h}h` : `${h}h ${m}m`;
	return staleLevel(iso, now) === 'overdue' ? `${text} overdue` : text;
}

/**
 * Counts as Stale: heard 20+ min ago, still checked in, and not already
 * Missing (a missing station is counted there instead).
 */
export function isStaleCheckIn(ci: Pick<NetCheckIn, 'status' | 'lastHeard'>, now: number): boolean {
	if (ci.status === 'released' || ci.status === 'missing') return false;
	return elapsed(ci.lastHeard, now) >= STALE_MS;
}
