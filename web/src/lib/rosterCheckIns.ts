// Roster rules for checked-out stations: a checked-out row stays visible
// (dimmed, with "Check back in") until the station is back, and a station
// checked out several times shows once. Re-checking in makes a new
// check-in, so the old released rows are history, not roster entries.
import type { NetCheckIn } from './types';

const key = (c: NetCheckIn) => c.callsign.toUpperCase();
const isOut = (c: NetCheckIn) => c.status === 'released';
const outAt = (c: NetCheckIn) => Date.parse(c.checkedOutAt ?? c.checkedInAt) || 0;

/** The rows the roster shows, in the given order. */
export function rosterVisible(list: NetCheckIn[]): NetCheckIn[] {
	const active = new Set(list.filter((c) => !isOut(c)).map(key));
	const latestOut = new Map<string, NetCheckIn>();
	for (const c of list) {
		if (!isOut(c) || active.has(key(c))) continue;
		const cur = latestOut.get(key(c));
		if (!cur || outAt(c) > outAt(cur)) latestOut.set(key(c), c);
	}
	return list.filter((c) => !isOut(c) || latestOut.get(key(c)) === c);
}

/** A checked-out station that hasn't been checked in again. */
export function canCheckBackIn(c: NetCheckIn, list: NetCheckIn[]): boolean {
	return isOut(c) && !list.some((o) => !isOut(o) && key(o) === key(c));
}

/** "Checked out 13:02" (local time), or just "Checked out". */
export function checkedOutLabel(c: NetCheckIn): string {
	if (!c.checkedOutAt) return 'Checked out';
	const d = new Date(c.checkedOutAt);
	if (Number.isNaN(d.getTime())) return 'Checked out';
	return `Checked out ${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
}
