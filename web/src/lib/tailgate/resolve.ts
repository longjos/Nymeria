// Phone chips (#129): from a net's role ↔ station matches to the thing on
// screen. A seat is one association resolved now: the Tailgate role it
// names (null when the role left the event) and the check-in or checkpoint
// it points at. Tactical seats follow the call sign holder across
// check-out/check-in (match.ts resolveCheckIn, a port of match.Resolve).
import type { NetCheckIn, NetEventLink, TailgateAssociation, TailgateEvent, TailgateLinkState, TailgateRole } from '#lib/types.js';
import { baseCall, resolveCheckIn } from './match.js';
import { bannerState } from './banner.js';

export interface Seat {
	association: TailgateAssociation;
	/** The on-air role, or null when it is no longer in the event. */
	role: TailgateRole | null;
	/** The active check-in in the seat now (tactical / check-in targets). */
	checkIn: NetCheckIn | null;
	/** Checkpoint (annotation) id for a checkpoint target. */
	checkpointId: string | null;
	/** Upper-case call signs that are this seat on the air: the check-in and its tracked devices. */
	trackerCalls: string[];
}

export interface SeatsInput {
	associations: TailgateAssociation[];
	roles: TailgateRole[];
	checkIns: NetCheckIn[];
}

const byRoleNumber = (a: Seat, b: Seat) =>
	a.association.roleNumber.localeCompare(b.association.roleNumber, undefined, { numeric: true });

export function seatsForNet(i: SeatsInput): Seat[] {
	const roleById = new Map(i.roles.map((r) => [r.id, r]));
	return i.associations
		.map((a): Seat => {
			const role = roleById.get(a.roleId) ?? null;
			if (a.targetKind === 'checkpoint') {
				return { association: a, role, checkIn: null, checkpointId: a.targetRef, trackerCalls: [] };
			}
			const checkIn = resolveCheckIn(a.targetKind, a.targetRef, i.checkIns);
			const calls: string[] = [];
			if (checkIn) {
				for (const cs of [checkIn.callsign, ...(checkIn.trackedStations ?? []).map((t) => t.callsign)]) {
					const u = (cs ?? '').trim().toUpperCase();
					if (u && !calls.includes(u)) calls.push(u);
				}
			}
			return { association: a, role, checkIn, checkpointId: null, trackerCalls: calls };
		})
		.sort(byRoleNumber);
}

export function seatForCheckIn(seats: Seat[], checkInId: string): Seat | null {
	if (!checkInId) return null;
	return seats.find((s) => s.checkIn?.id === checkInId) ?? null;
}

/**
 * The seat a station call sign belongs to: a check-in's own call or one of
 * its tracked devices, SSID-exact first, then by base call only when exactly
 * one seat shares it (three club trackers on one base call never guess).
 */
export function seatForStation(seats: Seat[], callsign: string): Seat | null {
	const cs = (callsign ?? '').trim().toUpperCase();
	if (!cs) return null;
	const exact = seats.find((s) => s.trackerCalls.includes(cs));
	if (exact) return exact;
	const base = baseCall(cs);
	const hits = seats.filter((s) => s.trackerCalls.some((c) => baseCall(c) === base));
	return hits.length === 1 ? hits[0] : null;
}

export function seatsForCheckpoint(seats: Seat[], checkpointId: string): Seat[] {
	return seats.filter((s) => s.checkpointId === checkpointId);
}

export interface PhonesOnInput {
	appLinked: boolean;
	linkState: TailgateLinkState;
	/** Tailgate has said hello at least once. */
	heard: boolean;
	onAir: TailgateEvent | null;
	netLink: NetEventLink | null;
}

/**
 * Whether a net shows phone chips at all: the app is linked and heard, the
 * net is linked and its event is the one on air. Off (no chip, not
 * "Unknown") otherwise, and when the link is revoked or stopped. A down
 * link keeps chips (they degrade to "☎ ?").
 */
export function phonesOn(i: PhonesOnInput): boolean {
	return (
		bannerState({
			appLinked: i.appLinked,
			linkState: i.linkState,
			heard: i.heard,
			onAir: i.onAir,
			netLink: i.netLink,
			dismissedEventId: null
		}) === 'linked'
	);
}
