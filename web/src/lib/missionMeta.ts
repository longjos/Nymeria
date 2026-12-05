// Mission vocabulary shared by the Missions tab and SitBoard: status words and
// colours, elapsed time, and who is on each mission. A mission's priority is a
// traffic level, so its word and colour come from rosterMeta (trafficMeta).
import type { MissionStatus, NetCheckIn, NetMission } from './types';
import { stationIdentity } from './rosterMeta';

export interface MissionStatusMeta {
	/** Sentence-case word ("Open", "In progress", "Done", "Cancelled"). */
	label: string;
	/** Token for the word. In progress is working blue; green means Available only (review §3.5). */
	textVar: string;
	/** Token for the pill's dot (>= 3:1): In progress is working blue, every other status muted. */
	dotVar: string;
}

/**
 * The stored statuses, in lifecycle order. The server moves a mission
 * between open and active itself (first station on → active, last off →
 * open); complete and cancelled are closed and release the stations.
 */
export const MISSION_STATUSES: readonly MissionStatus[] = ['open', 'active', 'complete', 'cancelled'];

export const MISSION_STATUS_META: Record<MissionStatus, MissionStatusMeta> = {
	open: { label: 'Open', textVar: '--color-text-muted', dotVar: '--color-text-muted' },
	active: { label: 'In progress', textVar: '--status-working-text', dotVar: '--status-assigned' },
	complete: { label: 'Done', textVar: '--color-text-muted', dotVar: '--color-text-muted' },
	cancelled: { label: 'Cancelled', textVar: '--color-text-muted', dotVar: '--color-text-muted' }
};

/** Done or Cancelled: the job asks nothing more of NCS. Every "is it still live" count uses this. */
export function isMissionClosed(status: string): boolean {
	return status === 'complete' || status === 'cancelled';
}

/** Toast text when a mission closes: "Done: <title> · 3 stations released". */
export function missionCloseMessage(title: string, status: string, released: number): string {
	const head = `${missionStatusMeta(status).label}: ${title}`;
	if (released <= 0) return head;
	return `${head} · ${released} station${released === 1 ? '' : 's'} released`;
}

/**
 * "Worked by Medic 1, W4RST" for a closed mission. The server stores the
 * callsigns at close; each is named as the roster names it (tactical first
 * in ride nets) while the station is still on the roster, else as stored.
 */
export function workedByLine(
	workedBy: readonly string[] | undefined,
	roster: readonly NetCheckIn[],
	leadTactical: boolean
): string {
	if (!workedBy?.length) return '';
	const names = workedBy.map((call) => {
		const key = call.toUpperCase();
		const matches = roster.filter((ci) => ci.callsign.toUpperCase() === key);
		const ci = matches.find((c) => c.status !== 'released') ?? matches[0];
		return ci ? stationIdentity(ci, leadTactical).primary : call;
	});
	return `Worked by ${names.join(', ')}`;
}

export function missionStatusMeta(status: string): MissionStatusMeta {
	if (Object.hasOwn(MISSION_STATUS_META, status)) return MISSION_STATUS_META[status as MissionStatus];
	return { label: status, textVar: '--color-text-muted', dotVar: '--color-text-muted' };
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
