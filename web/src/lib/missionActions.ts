// What the Missions and Roster tabs do when a station goes on or off a
// mission, or a mission closes, and how each of those is undone (missions
// review M19, owner decisions on lifecycle and release). The writes run
// through rosterAction in NetControlPanel; this file holds the decisions so
// they can be table-tested without a component.
import type { MissionStatus, NetCheckIn, OperatorStatus, ReleasedStation } from './types';
import { missionKey } from './rosterAction';
import { stationIdentity } from './rosterMeta';
import { isMissionClosed } from './missionMeta';

/** Busy keys for an assignment: the mission row and the station row, held together. */
export function assignKeys(missionId: string, checkInId: string): string[] {
	return [missionKey(missionId), checkInId];
}

/** The status a station has after the server assigns it: only Available is lifted (to Assigned). */
export function statusAfterAssign(status: OperatorStatus): OperatorStatus {
	return status === 'available' ? 'assigned' : status;
}

/**
 * The status to put back on a station after it is assigned again, to undo an
 * unassign or a close: `prior` is what it had, `left` what the server left it
 * with, `now` what it has at undo time. Null when assigning alone restores
 * it, or when someone has changed the station since (their change wins).
 */
export function stationRestore(prior: OperatorStatus, left: OperatorStatus, now: OperatorStatus): OperatorStatus | null {
	if (now !== left) return null;
	return statusAfterAssign(now) === prior ? null : prior;
}

export interface CloseUndoPlan {
	missionId: string;
	/** The status the mission had before it closed. */
	status: MissionStatus;
	/** Check-in ids to put back on the mission, in release order. */
	assign: string[];
	/** Working statuses to restore after the reassign. */
	restore: { checkInId: string; status: OperatorStatus }[];
	/**
	 * The status to set last, after the reassign, when the stations alone
	 * would leave the mission in the wrong one: an Open mission with stations
	 * on it (a manual override; the reassign starts it) goes back to Open, and
	 * an In progress mission with nobody on it (the reopen makes it Open)
	 * goes back to In progress. Null when the reassign settles it.
	 */
	settle: MissionStatus | null;
	/** Callsigns of released stations no longer on the roster (checked out since). */
	gone: string[];
}

/** How to undo a Done or Cancel from the PUT response's `released` list. */
export function closeUndoPlan(
	missionId: string,
	prior: MissionStatus,
	released: readonly ReleasedStation[],
	roster: readonly NetCheckIn[]
): CloseUndoPlan {
	const byId = new Map(roster.map((c) => [c.id, c]));
	const assign: string[] = [];
	const restore: CloseUndoPlan['restore'] = [];
	const gone: string[] = [];
	for (const r of released) {
		const ci = byId.get(r.checkInId);
		if (!ci || ci.status === 'released') {
			gone.push(r.callsign);
			continue;
		}
		assign.push(r.checkInId);
		const back = stationRestore(r.priorStatus, r.status, ci.status);
		if (back) restore.push({ checkInId: r.checkInId, status: back });
	}
	let settle: MissionStatus | null = null;
	if (prior === 'open' && assign.length > 0) settle = 'open';
	else if (prior === 'active' && assign.length === 0) settle = 'active';
	return { missionId, status: prior, assign, restore, settle, gone };
}

/** The three writes an undo needs; NetControlPanel binds them to the API. */
export interface MissionUndoOps {
	setMissionStatus(status: MissionStatus): Promise<unknown>;
	assign(checkInId: string): Promise<unknown>;
	setStationStatus(checkInId: string, status: OperatorStatus): Promise<unknown>;
}

/**
 * Undo a close: reopen first (a closed mission refuses assignments), then
 * put each station back and restore its status. A failed reopen throws, so
 * rosterAction shows the error; a failed station is reported, not fatal.
 */
export async function runCloseUndo(
	plan: CloseUndoPlan,
	ops: MissionUndoOps
): Promise<{ restored: number; failed: string[] }> {
	await ops.setMissionStatus(plan.status);
	const restoreFor = new Map(plan.restore.map((r) => [r.checkInId, r.status]));
	let restored = 0;
	const failed: string[] = [];
	for (const id of plan.assign) {
		try {
			await ops.assign(id);
		} catch {
			failed.push(id);
			continue;
		}
		restored++;
		const back = restoreFor.get(id);
		if (!back) continue;
		try {
			await ops.setStationStatus(id, back);
		} catch {
			failed.push(id);
		}
	}
	if (plan.settle) {
		try {
			await ops.setMissionStatus(plan.settle);
		} catch {
			// The mission is open again and the stations are back; only the
			// Open / In progress label is off. Not worth a failure.
		}
	}
	return { restored, failed };
}

function stations(n: number): string {
	return `${n} station${n === 1 ? '' : 's'}`;
}

/** "Reopened: Rider down · 3 stations back on it", with what couldn't be put back. */
export function closeUndoMessage(title: string, restored: number, failed: number, gone: number): string {
	let msg = `Reopened: ${title}`;
	if (restored > 0) msg += ` · ${stations(restored)} back on it`;
	if (failed > 0) msg += ` · couldn't put back ${failed}`;
	if (gone > 0) msg += ` · ${stations(gone)} checked out since`;
	return msg;
}

/**
 * A station as mission toasts and announcements name it: the roster's lead
 * name first, the other in brackets. "N4MED (Medic 1)"; in a ride net
 * "SAG 2 (W4ABC-7)", because the tactical call leads there.
 */
export function missionStationLabel(ci: { callsign: string; tacticalCall?: string | null }, leadTactical: boolean): string {
	const who = stationIdentity(ci, leadTactical);
	return who.secondary ? `${who.primary} (${who.secondary})` : who.primary;
}

/**
 * Where focus goes when a mission card leaves its place (it closed, or its
 * group is collapsed): the nearest card after it that is still open work, else
 * the nearest before it, else any neighbour. Never the card itself. `order`
 * is the list as shown before the move. Focus lands on the card, never on a
 * button in it, so a repeated Enter can't close a second mission.
 */
export function missionLandingNeighbour(
	order: readonly { id: string; status: string }[],
	id: string
): string | null {
	const at = order.findIndex((m) => m.id === id);
	if (at < 0) return null;
	const open = (m: { status: string }) => !isMissionClosed(m.status);
	for (let i = at + 1; i < order.length; i++) if (open(order[i])) return order[i].id;
	for (let i = at - 1; i >= 0; i--) if (open(order[i])) return order[i].id;
	return (order[at + 1] ?? order[at - 1])?.id ?? null;
}

/** "Couldn't undo: Rider down is busy, try again" when an Undo meets a write in flight. */
export function undoBusyMessage(title: string): string {
	return `Couldn't undo: ${title} is busy. Try again.`;
}

/** The unassign toast, the same from either tab. */
export function unassignMessage(stationLabel: string, missionTitle: string): string {
	return `${stationLabel} unassigned from ${missionTitle}.`;
}
