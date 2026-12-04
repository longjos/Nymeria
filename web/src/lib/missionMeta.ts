// Mission vocabulary shared by the Missions tab and SitBoard: status words and
// colours, elapsed time, and who is on each mission. A mission's priority is a
// traffic level, so its word and colour come from rosterMeta (trafficMeta).
import type { MissionStatus, NetCheckIn, NetMission } from './types';

export interface MissionStatusMeta {
	/** Sentence-case word ("Open", "Active", "Done"). */
	label: string;
	/** Token for the word. Active is working blue; green means Available only (review §3.5). */
	textVar: string;
}

export const MISSION_STATUSES: readonly MissionStatus[] = ['open', 'active', 'complete'];

export const MISSION_STATUS_META: Record<MissionStatus, MissionStatusMeta> = {
	open: { label: 'Open', textVar: '--color-text-muted' },
	active: { label: 'Active', textVar: '--status-working-text' },
	complete: { label: 'Done', textVar: '--color-text-muted' }
};

export function missionStatusMeta(status: string): MissionStatusMeta {
	if (Object.hasOwn(MISSION_STATUS_META, status)) return MISSION_STATUS_META[status as MissionStatus];
	return { label: status, textVar: '--color-text-muted' };
}

/** "6m" / "6h 41m" since the mission was created, to completion or `now`. */
export function missionElapsed(m: Pick<NetMission, 'createdAt' | 'completedAt'>, now: number): string {
	const start = new Date(m.createdAt).getTime();
	const end = m.completedAt ? new Date(m.completedAt).getTime() : now;
	const ms = Math.max(0, end - start);
	const h = Math.floor(ms / 3_600_000);
	const min = Math.floor((ms % 3_600_000) / 60_000);
	return h > 0 ? `${h}h ${min}m` : `${min}m`;
}

/**
 * Stations on each mission, checked-out stations left off, in roster order.
 * One pass over the roster for every mission card, instead of a filter of the
 * whole roster per card per render (review F29).
 */
export function checkInsByMission(checkIns: readonly NetCheckIn[]): Map<string, NetCheckIn[]> {
	const out = new Map<string, NetCheckIn[]>();
	for (const ci of checkIns) {
		if (ci.status === 'released') continue;
		for (const id of ci.missionIds ?? []) {
			const list = out.get(id);
			if (list) list.push(ci);
			else out.set(id, [ci]);
		}
	}
	return out;
}
