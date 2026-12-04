// Roll call as a pending state (design review F8). The server owns the
// state: a net's roll call is open while rollCallStartedAt is set and
// rollCallClosedAt is not, and each check-in says whether the open roll call
// still awaits it (rollCallPending) and when it last answered. A station
// that has not answered yet is *awaiting* (amber), never *missed*:
// missedRollCalls only grows when a roll call is closed or a new one is
// started over it. Pure, so the roster, its tests and the header agree.
import type { Net, NetCheckIn } from './types';

/**
 * Completed misses that put a station in Needs attention (roster group,
 * SitBoard, Attention metric). Misses are real now (counted only when a roll
 * call closes), so one is enough; the server marks the station Missing at
 * two (netcontrol.MissedRollCallThreshold). Awaiting is never attention.
 */
export const ROLL_CALL_ATTENTION_MISSES = 1;

type RollCallNet = Pick<Net, 'rollCallStartedAt' | 'rollCallClosedAt'>;

export function rollCallOpen(net: Partial<RollCallNet> | null | undefined): boolean {
	return !!net?.rollCallStartedAt && !net.rollCallClosedAt;
}

/** The open roll call is still waiting on this station. */
export function isAwaiting(ci: Pick<NetCheckIn, 'status' | 'rollCallPending'>, open: boolean): boolean {
	return open && !!ci.rollCallPending && ci.status !== 'released';
}

/** Ids of the stations the open roll call still awaits (empty when none is open). */
export function awaitingIds(net: Partial<RollCallNet> | null | undefined, list: readonly NetCheckIn[]): Set<string> {
	const open = rollCallOpen(net);
	const ids = new Set<string>();
	if (!open) return ids;
	for (const ci of list) if (isAwaiting(ci, open)) ids.add(ci.id);
	return ids;
}

export interface RollCallProgress {
	answered: number;
	/** Stations in this roll call: still awaited, or answered since it started. */
	total: number;
	awaiting: number;
	startedAt: string;
}

/**
 * "9 of 13 answered": the stations this roll call covers are the ones still
 * awaited plus the ones that answered since it started (a station that
 * checked in during it counts once it answers). Checked-out stations drop
 * out. Null when no roll call is open.
 */
export function rollCallProgress(net: Partial<RollCallNet> | null | undefined, list: readonly NetCheckIn[]): RollCallProgress | null {
	if (!net || !rollCallOpen(net)) return null;
	const startedAt = net.rollCallStartedAt!;
	const start = Date.parse(startedAt);
	let answered = 0;
	let awaiting = 0;
	for (const ci of list) {
		if (ci.status === 'released') continue;
		if (ci.rollCallPending) awaiting++;
		else if (ci.rollCallAnsweredAt && Date.parse(ci.rollCallAnsweredAt) >= start) answered++;
	}
	return { answered, total: answered + awaiting, awaiting, startedAt };
}

export function rollCallProgressText(p: RollCallProgress): string {
	if (p.total === 0) return 'Roll call: no stations to call';
	return `Roll call: ${p.answered} of ${p.total} answered`;
}

function stations(n: number): string {
	return n === 1 ? '1 station that has not answered is' : `${n} stations that have not answered are`;
}

/** The confirm shown before a new roll call replaces an open one. */
export function rollCallRestartPrompt(p: RollCallProgress): string {
	const head = `Roll call still open: ${p.answered} of ${p.total} answered. Starting a new one closes it`;
	return p.awaiting === 0 ? `${head}.` : `${head}, and the ${stations(p.awaiting)} recorded as missed.`;
}

/** The toast after Close roll call. */
export function rollCallClosedText(p: RollCallProgress): string {
	if (p.awaiting === 0) return `Roll call closed: all ${p.total} answered.`;
	return `Roll call closed: ${p.answered} of ${p.total} answered, ${p.awaiting} missed.`;
}

/** The progress line's second half: "4 awaiting · started 3m ago". */
export function rollCallMetaText(p: RollCallProgress, now: number): string {
	const started = rollCallStartedText(p.startedAt, now);
	return p.awaiting > 0 ? `${p.awaiting} awaiting · ${started}` : `everyone answered · ${started}`;
}

/** "started 3m ago" for the progress line; never "overdue" (a roll call is not a station). */
export function rollCallStartedText(startedAt: string, now: number): string {
	const mins = Math.max(0, Math.floor((now - Date.parse(startedAt)) / 60_000));
	if (!Number.isFinite(mins) || mins < 1) return 'started just now';
	const h = Math.floor(mins / 60);
	const m = mins % 60;
	return `started ${h === 0 ? `${m}m` : m === 0 ? `${h}h` : `${h}h ${m}m`} ago`;
}
