import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { NetCheckIn, NetMission } from './types';
import {
	MISSION_GROUPS,
	MISSION_GROUP_META,
	NEEDS_A_STATION,
	LATE_AFTER_MS,
	missionGroup,
	missionPriorityRank,
	sortMissions,
	sortClosedMissions,
	groupMissions,
	orderMissions,
	waitLevel,
	missionEdge,
	missionWhy,
	stationSummary,
	missionLocationSummary,
	missionAge,
	missionMenuItems,
	missionRowLabel,
	toggleMissionOpen,
	missionJump,
	type MissionOpen,
	MISSION_WHY_TEXT_VAR,
	missionSections,
	visibleMissionOrder,
	missionSectionTone,
	metricOpensClosed,
	readMissionGroupOpen,
	writeMissionGroupOpen,
	MISSION_GROUP_OPEN_STORAGE_KEY,
	MISSION_PRIORITIES,
	missionEditPatch,
	resolveEditedLocation,
	type EditPlace,
	missionDraftExtras,
	missionTabCount,
	liveMissionsByNeed
} from './missionRow';
import { checkInsByMission } from './missionMeta';
import { GROUP_OPEN_STORAGE_KEY } from './rosterGroups';

const NOW = Date.parse('2026-12-04T15:00:00Z');
const MIN = 60_000;
const ago = (ms: number) => new Date(NOW - ms).toISOString();

const appCss = readFileSync(fileURLToPath(new URL('../app.css', import.meta.url)), 'utf8');
const definedTokens = new Set([...appCss.matchAll(/^\s*(--[a-z0-9-]+)\s*:/gm)].map((m) => m[1]));

function mission(id: string, over: Partial<NetMission> = {}): NetMission {
	return {
		id, netId: 'n1', title: `Mission ${id}`, description: '', priority: 'routine', status: 'open',
		location: '', createdAt: ago(0), ...over
	};
}

let seq = 0;
function ci(callsign: string, over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id: `c${++seq}`, netId: 'n1', callsign, tacticalCall: '', operatorName: '',
		status: 'assigned', traffic: 'none', source: 'voice', category: 'general', location: '',
		missionIds: [], trackedStations: [], checkedInAt: ago(60 * MIN), lastHeard: ago(0),
		missedRollCalls: 0, ...over
	};
}

describe('missionGroup', () => {
	it.each([
		['open, nobody on it', 'open', 0, 'needs'],
		['in progress but the last station came off (manual override)', 'active', 0, 'needs'],
		['open with a station (before the server starts it)', 'open', 1, 'working'],
		['in progress with stations', 'active', 3, 'working'],
		['done', 'complete', 0, 'closed'],
		['done, stations not yet released', 'complete', 2, 'closed'],
		['cancelled', 'cancelled', 0, 'closed']
	] as const)('%s → %s', (_n, status, count, want) => {
		expect(missionGroup({ status }, count)).toBe(want);
	});

	it('an unknown stored status is treated as live, not closed', () => {
		expect(missionGroup({ status: 'weird' as NetMission['status'] }, 0)).toBe('needs');
	});

	it('group words are sentence case and "Needs a station" is the shared wording', () => {
		expect(MISSION_GROUPS).toEqual(['needs', 'working', 'closed']);
		expect(MISSION_GROUP_META.needs.label).toBe(NEEDS_A_STATION);
		expect(NEEDS_A_STATION).toBe('Needs a station');
		expect(MISSION_GROUP_META.working.label).toBe('Working');
		expect(MISSION_GROUP_META.closed.label).toBe('Closed');
	});
});

describe('missionPriorityRank', () => {
	it.each([
		['emergency', 0],
		['priority', 1],
		['welfare', 2],
		['routine', 3],
		['', 3],
		['bogus', 3]
	])('%s → %i', (p, want) => {
		expect(missionPriorityRank(p)).toBe(want);
	});
});

describe('sortMissions', () => {
	it('priority first, then oldest first, then id', () => {
		const ms = [
			mission('r-new', { priority: 'routine', createdAt: ago(1 * MIN) }),
			mission('w', { priority: 'welfare', createdAt: ago(5 * MIN) }),
			mission('e-new', { priority: 'emergency', createdAt: ago(2 * MIN) }),
			mission('r-old', { priority: 'routine', createdAt: ago(90 * MIN) }),
			mission('p', { priority: 'priority', createdAt: ago(3 * MIN) }),
			mission('e-old', { priority: 'emergency', createdAt: ago(30 * MIN) }),
			mission('b-tie', { priority: 'routine', createdAt: ago(1 * MIN) }),
			mission('a-tie', { priority: 'routine', createdAt: ago(1 * MIN) })
		];
		expect(sortMissions(ms).map((m) => m.id)).toEqual(['e-old', 'e-new', 'p', 'w', 'r-old', 'a-tie', 'b-tie', 'r-new']);
	});

	it('is a total order: the input order never shows through', () => {
		const ms = [
			mission('c', { createdAt: ago(1 * MIN) }),
			mission('a', { createdAt: ago(1 * MIN) }),
			mission('b', { createdAt: ago(1 * MIN) })
		];
		const want = ['a', 'b', 'c'];
		expect(sortMissions(ms).map((m) => m.id)).toEqual(want);
		expect(sortMissions([...ms].reverse()).map((m) => m.id)).toEqual(want);
	});

	it('does not mutate its input', () => {
		const ms = [mission('b'), mission('a')];
		sortMissions(ms);
		expect(ms.map((m) => m.id)).toEqual(['b', 'a']);
	});

	it('an unparseable created time sorts after dated missions of its priority', () => {
		const ms = [mission('bad', { createdAt: 'nope' }), mission('ok', { createdAt: ago(1 * MIN) })];
		expect(sortMissions(ms).map((m) => m.id)).toEqual(['ok', 'bad']);
	});

	it('a status or position change does not move a mission: only priority, age and id count', () => {
		const ms = [mission('a', { createdAt: ago(9 * MIN) }), mission('b', { createdAt: ago(3 * MIN) })];
		const moved = [{ ...ms[1], status: 'active' as const, lat: 35.1, lon: -82.5 }, ms[0]];
		expect(sortMissions(moved).map((m) => m.id)).toEqual(['a', 'b']);
	});
});

describe('sortClosedMissions', () => {
	it('newest close first, then id; a closed mission without a time goes last', () => {
		const ms = [
			mission('old', { status: 'complete', completedAt: ago(60 * MIN) }),
			mission('none', { status: 'cancelled' }),
			mission('b', { status: 'complete', completedAt: ago(5 * MIN) }),
			mission('a', { status: 'cancelled', completedAt: ago(5 * MIN) })
		];
		expect(sortClosedMissions(ms).map((m) => m.id)).toEqual(['a', 'b', 'old', 'none']);
	});
});

describe('groupMissions / orderMissions', () => {
	const counts = new Map([['w-routine', 1], ['w-emerg', 2], ['done', 1]]);
	const ms = [
		mission('w-routine', { status: 'active', createdAt: ago(40 * MIN) }),
		mission('done', { status: 'complete', priority: 'emergency', completedAt: ago(2 * MIN) }),
		mission('n-routine', { createdAt: ago(20 * MIN) }),
		mission('w-emerg', { status: 'active', priority: 'emergency', createdAt: ago(10 * MIN) }),
		mission('n-emerg', { priority: 'emergency', createdAt: ago(1 * MIN) }),
		mission('cx', { status: 'cancelled', completedAt: ago(1 * MIN) })
	];
	const count = (id: string) => counts.get(id) ?? 0;

	it('groups by what the mission needs, each group in its own order', () => {
		const g = groupMissions(ms, count);
		expect(g.needs.map((m) => m.id)).toEqual(['n-emerg', 'n-routine']);
		expect(g.working.map((m) => m.id)).toEqual(['w-emerg', 'w-routine']);
		expect(g.closed.map((m) => m.id)).toEqual(['cx', 'done']);
	});

	it('the unassigned emergency comes first in the flat order', () => {
		expect(orderMissions(ms, count).map((m) => m.id)).toEqual(['n-emerg', 'n-routine', 'w-emerg', 'w-routine', 'cx', 'done']);
	});
});

describe('the late-rule table (owner decision Q5)', () => {
	it('Emergency at once; Priority and Welfare after 5 min; Routine after 15', () => {
		expect(LATE_AFTER_MS).toEqual({ emergency: 0, priority: 5 * MIN, welfare: 5 * MIN, routine: 15 * MIN });
	});

	it.each([
		['emergency, just created', 'emergency', 0, 0, 'alert'],
		['emergency, with a station', 'emergency', 0, 1, 'none'],
		['priority, 4m59s', 'priority', 5 * MIN - 1000, 0, 'waiting'],
		['priority, exactly 5m (inclusive)', 'priority', 5 * MIN, 0, 'late'],
		['welfare, 4m', 'welfare', 4 * MIN, 0, 'waiting'],
		['welfare, 6m', 'welfare', 6 * MIN, 0, 'late'],
		['routine, 14m', 'routine', 14 * MIN, 0, 'waiting'],
		['routine, exactly 15m', 'routine', 15 * MIN, 0, 'late'],
		['routine, 3h', 'routine', 180 * MIN, 0, 'late'],
		['unknown priority follows Routine', 'bogus', 14 * MIN, 0, 'waiting'],
		['routine, 3h, with a station', 'routine', 180 * MIN, 2, 'none']
	])('%s → %s', (_n, priority, age, count, want) => {
		expect(waitLevel(mission('m', { priority, createdAt: ago(age) }), count, NOW)).toBe(want);
	});

	it('a closed mission is never waiting or late', () => {
		expect(waitLevel(mission('m', { priority: 'emergency', status: 'complete', createdAt: ago(60 * MIN) }), 0, NOW)).toBe('none');
		expect(waitLevel(mission('m', { status: 'cancelled', createdAt: ago(60 * MIN) }), 0, NOW)).toBe('none');
	});

	it('an unparseable created time is waiting, never late (a data problem, not an overdue job)', () => {
		expect(waitLevel(mission('m', { priority: 'routine', createdAt: '' }), 0, NOW)).toBe('waiting');
		expect(waitLevel(mission('m', { priority: 'emergency', createdAt: '' }), 0, NOW)).toBe('alert');
	});

	it.each([
		['worked for 2h, unassigned 1m ago: not late', 'routine', 120 * MIN, 1 * MIN, 'waiting'],
		['reopened 30s ago: not late', 'priority', 300 * MIN, 30_000, 'waiting'],
		['unassigned 6m ago: priority is late', 'priority', 300 * MIN, 6 * MIN, 'late'],
		['unassigned 16m ago: routine is late', 'routine', 20 * MIN, 16 * MIN, 'late'],
		['reopened emergency: red at once', 'emergency', 300 * MIN, 0, 'alert']
	])('waits from unassignedSince: %s', (_n, priority, created, since, want) => {
		expect(waitLevel(mission('m', { priority, createdAt: ago(created), unassignedSince: ago(since) }), 0, NOW)).toBe(want);
	});

	it('an unparseable unassignedSince falls back to createdAt', () => {
		expect(waitLevel(mission('m', { createdAt: ago(20 * MIN), unassignedSince: 'nope' }), 0, NOW)).toBe('late');
	});

	it('the clock is injected: the same mission turns late as now moves on', () => {
		const m = mission('m', { priority: 'priority', createdAt: ago(0) });
		expect(waitLevel(m, 0, NOW + 4 * MIN)).toBe('waiting');
		expect(waitLevel(m, 0, NOW + 5 * MIN)).toBe('late');
	});
});

describe('missionEdge (attention, not priority: owner decision Q7)', () => {
	it.each([
		['open emergency, nobody on it', { priority: 'emergency' }, 0, 0, { tone: 'alert', colorVar: '--color-error', tint: true }],
		['emergency being worked: still red until closed', { priority: 'emergency', status: 'active' }, 2, 0, { tone: 'alert', colorVar: '--color-error', tint: true }],
		['routine needs a station, late', {}, 0, 20 * MIN, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['routine needs a station, not yet late', {}, 0, 3 * MIN, { tone: 'waiting', colorVar: '--mission-edge-waiting', tint: false }],
		['welfare needs a station, 6m', { priority: 'welfare' }, 0, 6 * MIN, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['priority, even fresh and unassigned', { priority: 'priority' }, 0, 0, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['priority being worked: blue like any staffed row', { priority: 'priority', status: 'active' }, 1, 0, { tone: 'working', colorVar: '--mission-edge-working', tint: false }],
		['welfare being worked', { priority: 'welfare', status: 'active' }, 1, 30 * MIN, { tone: 'working', colorVar: '--mission-edge-working', tint: false }],
		['routine being worked', { status: 'active' }, 1, 90 * MIN, { tone: 'working', colorVar: '--mission-edge-working', tint: false }],
		['done emergency: muted, no tint', { priority: 'emergency', status: 'complete' }, 0, 0, { tone: 'closed', colorVar: '--mission-edge-closed', tint: false }],
		['cancelled priority', { priority: 'priority', status: 'cancelled' }, 0, 0, { tone: 'closed', colorVar: '--mission-edge-closed', tint: false }]
	] as const)('%s', (_n, over, count, age, want) => {
		expect(missionEdge(mission('m', { ...over, createdAt: ago(age) }), count, NOW)).toEqual(want);
	});

	it('the edge follows the wait clock, not creation: worked 2h, unassigned 1m ago is not late', () => {
		const m = mission('m', { createdAt: ago(120 * MIN), unassignedSince: ago(1 * MIN) });
		expect(missionEdge(m, 0, NOW).tone).toBe('waiting');
	});

	it('every edge colour is a defined token', () => {
		const tones = [
			missionEdge(mission('a', { priority: 'emergency' }), 0, NOW),
			missionEdge(mission('b', { priority: 'priority' }), 0, NOW),
			missionEdge(mission('c'), 0, NOW),
			missionEdge(mission('d', { status: 'active' }), 1, NOW),
			missionEdge(mission('e', { status: 'complete' }), 0, NOW)
		];
		for (const e of tones) expect(definedTokens.has(e.colorVar), e.colorVar).toBe(true);
	});
});

describe('missionWhy', () => {
	it.each([
		['emergency, 3m', 'emergency', 3 * MIN, { tone: 'alert', text: 'Needs a station · waiting 3m', action: 'assign' }],
		['routine, 2m: neutral until late', 'routine', 2 * MIN, { tone: 'neutral', text: 'Needs a station · waiting 2m', action: 'assign' }],
		['routine, 3h 8m: late', 'routine', 188 * MIN, { tone: 'caution', text: 'Needs a station · waiting 3h 8m', action: 'assign' }],
		['priority, 2h exactly', 'priority', 120 * MIN, { tone: 'caution', text: 'Needs a station · waiting 2h', action: 'assign' }],
		['priority, under a minute', 'priority', 20_000, { tone: 'neutral', text: 'Needs a station · waiting 0m', action: 'assign' }]
	])('%s', (_n, priority, age, want) => {
		expect(missionWhy(mission('m', { priority, createdAt: ago(age) }), 0, NOW)).toEqual(want);
	});

	it('no why line when a station is on it or the mission is closed', () => {
		expect(missionWhy(mission('m', { status: 'active' }), 1, NOW)).toBeNull();
		expect(missionWhy(mission('m', { status: 'complete' }), 0, NOW)).toBeNull();
		expect(missionWhy(mission('m', { status: 'cancelled', priority: 'emergency' }), 0, NOW)).toBeNull();
	});

	it('every why tone has a defined text token; red only for Emergency', () => {
		for (const v of Object.values(MISSION_WHY_TEXT_VAR)) expect(definedTokens.has(v), v).toBe(true);
		expect(MISSION_WHY_TEXT_VAR.alert).toBe('--color-error-text');
		expect(MISSION_WHY_TEXT_VAR.caution).toBe('--color-warning');
	});

	it('counts the wait from unassignedSince when the server sent one', () => {
		expect(missionWhy(mission('m', { createdAt: ago(188 * MIN), unassignedSince: ago(2 * MIN) }), 0, NOW)).toEqual({
			tone: 'neutral', text: 'Needs a station · waiting 2m', action: 'assign'
		});
	});

	it('an unparseable created time says only "Needs a station"', () => {
		expect(missionWhy(mission('m', { createdAt: 'x' }), 0, NOW)?.text).toBe('Needs a station');
	});
});

describe('stationSummary', () => {
	const medic = ci('N4MED', { tacticalCall: 'Medic 1' });
	const rest = ci('W4RST', { tacticalCall: 'Rest Stop 3' });
	const plain = ci('KK4MOB-9');
	const sag = ci('W4ABC-7', { tacticalCall: 'SAG 2' });

	it('nobody: empty', () => {
		expect(stationSummary([], false)).toEqual({ names: [], more: 0, text: '' });
	});

	it('general net: callsigns lead', () => {
		expect(stationSummary([medic, plain], false)).toEqual({ names: ['N4MED', 'KK4MOB-9'], more: 0, text: 'N4MED · KK4MOB-9' });
	});

	it('ride net: the tactical call leads', () => {
		expect(stationSummary([medic, plain], true).text).toBe('Medic 1 · KK4MOB-9');
	});

	it('past the limit the rest is "+N"', () => {
		expect(stationSummary([medic, rest, plain, sag], true, 2)).toEqual({
			names: ['Medic 1', 'Rest Stop 3'], more: 2, text: 'Medic 1 · Rest Stop 3 · +2'
		});
	});

	it('default limit is three names', () => {
		expect(stationSummary([medic, rest, plain, sag], true).text).toBe('Medic 1 · Rest Stop 3 · KK4MOB-9 · +1');
	});
});

describe('missionLocationSummary (M8: one location, then "+N")', () => {
	it('nothing: null', () => {
		expect(missionLocationSummary({ location: '' }, [])).toBeNull();
	});

	it("the mission's own location leads; every link is counted", () => {
		expect(missionLocationSummary({ location: 'Hwy 9 at Bat Cave Rd' }, ['Rest Stop 2', 'SAG staging'])).toEqual({
			source: 'mission', text: 'Hwy 9 at Bat Cave Rd', more: 2
		});
	});

	it('a link that only repeats the location is not counted again', () => {
		expect(missionLocationSummary({ location: 'Rest Stop 2 – Mills River' }, ['rest stop 2 – mills river ', 'Rest Stop 3'])).toEqual({
			source: 'mission', text: 'Rest Stop 2 – Mills River', more: 1
		});
	});

	it('coordinates only: the coordinates are the location', () => {
		expect(missionLocationSummary({ location: '', lat: 35.1, lon: -82.4 }, ['Rest Stop 3'])).toEqual({
			source: 'coords', text: '', more: 1
		});
	});

	it('no own location: the first link, then the rest', () => {
		expect(missionLocationSummary({ location: '  ' }, ['Rest Stop 3', 'SAG staging', 'Marshal 4'])).toEqual({
			source: 'link', text: 'Rest Stop 3', more: 2
		});
	});
});

describe('missionAge (M9: the age says what it measures)', () => {
	const hhmm = (iso: string) => iso.slice(11, 16);

	it('open: time since created, roster style, with the created time as its title', () => {
		expect(missionAge(mission('a', { createdAt: ago(188 * MIN) }), NOW, hhmm)).toEqual({
			text: '3h 8m', title: `Created ${hhmm(ago(188 * MIN))}`
		});
	});

	it('under an hour: minutes', () => {
		expect(missionAge(mission('a', { createdAt: ago(3 * MIN) }), NOW, hhmm).text).toBe('3m');
	});

	it('done: how long it took, and when it closed', () => {
		const m = mission('a', { status: 'complete', createdAt: ago(60 * MIN), completedAt: ago(15 * MIN) });
		expect(missionAge(m, NOW, hhmm)).toEqual({ text: 'took 45m', title: `Done ${hhmm(ago(15 * MIN))} · took 45m` });
	});

	it('cancelled: how long until it was called off, never "took"', () => {
		const m = mission('a', { status: 'cancelled', createdAt: ago(84 * MIN), completedAt: ago(10 * MIN) });
		expect(missionAge(m, NOW, hhmm)).toEqual({
			text: 'cancelled after 1h 14m', title: `Cancelled ${hhmm(ago(10 * MIN))} · after 1h 14m`
		});
	});

	it.each(['complete', 'cancelled'] as const)(
		'%s with no close time: nothing, so the row does not repeat the status pill',
		(status) => {
			const m = mission('a', { status, createdAt: ago(60 * MIN) });
			expect(missionAge(m, NOW, hhmm)).toEqual({ text: '', title: '' });
		}
	);

	it('an unparseable created time shows nothing rather than "0m"', () => {
		expect(missionAge(mission('a', { createdAt: 'nope' }), NOW, hhmm)).toEqual({ text: '', title: '' });
	});

	it('the default clock formats a local time', () => {
		expect(missionAge(mission('a', { createdAt: ago(5 * MIN) }), NOW).title).toMatch(/^Created \d{1,2}:\d{2}/);
	});
});

describe('missionMenuItems (§3.4 ⋯ menu)', () => {
	const ids = (items: { id: string }[]) => items.map((i) => i.id);
	const prios = (items: { id: string; priority?: string; checked?: boolean }[]) =>
		items.filter((i) => i.id === 'priority').map((i) => `${i.priority}${i.checked ? '*' : ''}`);

	it('a live mission: assign, note, link, the four priorities, edit, map, then Cancel mission last and dangerous', () => {
		const items = missionMenuItems(mission('a'), { canShowOnMap: true });
		expect(ids(items)).toEqual(['assign', 'note', 'link', 'priority', 'priority', 'priority', 'priority', 'edit', 'map', 'cancel']);
		const cancel = items.at(-1)!;
		expect(cancel).toMatchObject({ label: 'Cancel mission', danger: true, separatorBefore: true });
		expect(items.filter((i) => i.danger)).toHaveLength(1);
	});

	it('priority is a radio group in the menu, the current one checked, headed once', () => {
		const items = missionMenuItems(mission('a', { priority: 'welfare' }), { canShowOnMap: false });
		expect(prios(items)).toEqual(['routine', 'priority', 'welfare*', 'emergency']);
		const radios = items.filter((i) => i.id === 'priority');
		expect(radios[0]).toMatchObject({ separatorBefore: true, groupLabel: 'Priority' });
		expect(radios.slice(1).every((r) => !r.groupLabel)).toBe(true);
		expect(radios.map((r) => r.label)).toEqual(['Routine', 'Priority', 'Welfare', 'Emergency']);
		// The item after the group starts a new block.
		expect(items[items.indexOf(radios[3]) + 1]).toMatchObject({ id: 'edit', separatorBefore: true });
	});

	it('a legacy priority word checks nothing but is still offered the four', () => {
		expect(prios(missionMenuItems(mission('a', { priority: 'high' }), { canShowOnMap: false }))).toEqual(['routine', 'priority', 'welfare', 'emergency']);
	});

	it('nothing to show on the map: no Show on map', () => {
		expect(ids(missionMenuItems(mission('a', { status: 'active' }), { canShowOnMap: false }))).toEqual(['assign', 'note', 'link', 'priority', 'priority', 'priority', 'priority', 'edit', 'cancel']);
	});

	it('a closed mission: a note, a fix to its title and details, and the map; its priority is history', () => {
		expect(ids(missionMenuItems(mission('a', { status: 'complete' }), { canShowOnMap: true }))).toEqual(['note', 'edit', 'map']);
		expect(ids(missionMenuItems(mission('a', { status: 'cancelled' }), { canShowOnMap: false }))).toEqual(['note', 'edit']);
	});

	it('one noun: location, and labels in sentence case', () => {
		for (const it of missionMenuItems(mission('a'), { canShowOnMap: true })) {
			expect(it.label).not.toMatch(/annotation/i);
			expect(it.label.slice(1)).toBe(it.label.slice(1).toLowerCase());
		}
	});
});

describe('MISSION_PRIORITIES', () => {
	it('the four, least urgent first (the create form and the select list them in this order)', () => {
		expect(MISSION_PRIORITIES).toEqual(['routine', 'priority', 'welfare', 'emergency']);
	});
});

describe('escalation (M16): Routine → Emergency moves the row up its group', () => {
	it('to the top when no older emergency waits', () => {
		const ms = [
			mission('p', { priority: 'priority', createdAt: ago(30 * MIN) }),
			mission('w', { priority: 'welfare', createdAt: ago(20 * MIN) }),
			mission('r', { priority: 'routine', createdAt: ago(5 * MIN) })
		];
		expect(sortMissions(ms).map((m) => m.id)).toEqual(['p', 'w', 'r']);
		const up = ms.map((m) => (m.id === 'r' ? { ...m, priority: 'emergency' as const } : m));
		expect(sortMissions(up).map((m) => m.id)).toEqual(['r', 'p', 'w']);
		// Same group: escalation never moves a mission between groups.
		expect(missionGroup(up[2], 0)).toBe(missionGroup(ms[2], 0));
	});

	it('below an older emergency (oldest first inside a priority)', () => {
		const ms = [mission('e', { priority: 'emergency', createdAt: ago(40 * MIN) }), mission('r', { createdAt: ago(5 * MIN) })];
		const up = ms.map((m) => (m.id === 'r' ? { ...m, priority: 'emergency' as const } : m));
		expect(sortMissions(up).map((m) => m.id)).toEqual(['e', 'r']);
	});
});

describe('resolveEditedLocation (M16: where an edited location puts the mission on the map)', () => {
	const places: EditPlace[] = [
		{ label: 'Rest Stop 3 – Hooker Falls lot', point: { lat: 35.2, lon: -82.6 } },
		{ label: 'Course route', point: null }
	];
	const ref = { lat: 35.3, lon: -82.4 };
	it.each([
		['a net location, by its label', 'Rest Stop 3 – Hooker Falls lot', { lat: 35.2, lon: -82.6, source: 'location' }],
		['label match ignores case and spaces', '  rest stop 3 – hooker falls LOT ', { lat: 35.2, lon: -82.6, source: 'location' }],
		['decimal coordinates', '35.25, -82.51', { lat: 35.25, lon: -82.51, source: 'coords' }],
		['coordinates without a comma', '35.25 -82.51', { lat: 35.25, lon: -82.51, source: 'coords' }]
	])('%s', (_, text, want) => {
		const got = resolveEditedLocation(text, places, ref);
		expect(got).not.toBeNull();
		expect(got!.source).toBe(want.source);
		expect(got!.lat).toBeCloseTo(want.lat as number, 5);
		expect(got!.lon).toBeCloseTo(want.lon as number, 5);
	});

	it('a full Plus Code resolves to its cell', () => {
		const got = resolveEditedLocation('867V6C22+22', places, ref);
		expect(got?.source).toBe('pluscode');
		expect(got!.lat).toBeGreaterThan(35);
		expect(got!.lat).toBeLessThan(36);
	});

	it.each([
		['free text', 'behind the fire station'],
		['empty', '   '],
		['a location with no point', 'Course route'],
		['coordinates out of range', '135.2, -82.5']
	])('%s: no map point', (_, text) => {
		expect(resolveEditedLocation(text, places, ref)).toBeNull();
	});
});

describe('missionEditPatch (M16: Edit sends only what changed)', () => {
	const m = mission('a', { title: 'Flat tire', description: 'mile 41', location: 'Rest Stop 2', lat: 35.1, lon: -82.4, status: 'complete', completedAt: ago(MIN) });
	const none = () => null;

	it('nothing changed: an empty patch (no write)', () => {
		expect(missionEditPatch(m, { title: 'Flat tire ', description: 'mile 41', location: 'Rest Stop 2' }, none)).toEqual({ ok: true, patch: {} });
	});

	it('a rename sends the title alone, never status or completedAt', () => {
		const r = missionEditPatch(m, { title: 'Rider injured', description: 'mile 41', location: 'Rest Stop 2' }, none);
		expect(r).toEqual({ ok: true, patch: { title: 'Rider injured' } });
	});

	it('a blank title is refused', () => {
		expect(missionEditPatch(m, { title: '  ', description: '', location: '' }, none)).toEqual({ ok: false, error: 'A mission needs a title' });
	});

	it('a new location takes its point, or clears the old one when it has none', () => {
		const at = () => ({ lat: 35.2, lon: -82.6, source: 'location' as const });
		expect(missionEditPatch(m, { title: 'Flat tire', description: 'mile 41', location: 'Rest Stop 3' }, at)).toEqual({
			ok: true, patch: { location: 'Rest Stop 3', lat: 35.2, lon: -82.6 }
		});
		expect(missionEditPatch(m, { title: 'Flat tire', description: 'mile 41', location: 'behind the barn' }, none)).toEqual({
			ok: true, patch: { location: 'behind the barn', lat: null, lon: null }
		});
		expect(missionEditPatch(m, { title: 'Flat tire', description: 'mile 41', location: '' }, none)).toEqual({
			ok: true, patch: { location: '', lat: null, lon: null }
		});
	});

	it('description is trimmed and compared trimmed', () => {
		expect(missionEditPatch(m, { title: 'Flat tire', description: '  mile 42 \n', location: 'Rest Stop 2' }, none)).toEqual({
			ok: true, patch: { description: 'mile 42' }
		});
	});

	it('compares with the values the editor opened on, so a concurrent change to an untouched field is kept', () => {
		// Opened on Rest Stop 2; another operator moved it to Rest Stop 3 meanwhile.
		const moved = { ...m, location: 'Rest Stop 3', lat: 35.2, lon: -82.6 };
		const base = { title: 'Flat tire', description: 'mile 41', location: 'Rest Stop 2' };
		expect(missionEditPatch(moved, { title: 'Rider injured', description: 'mile 41', location: 'Rest Stop 2', base }, none)).toEqual({
			ok: true, patch: { title: 'Rider injured' }
		});
		// A field the NCS did change is still sent.
		expect(missionEditPatch(moved, { title: 'Flat tire', description: 'mile 41', location: 'Rest Stop 4', base }, none)).toEqual({
			ok: true, patch: { location: 'Rest Stop 4', lat: null, lon: null }
		});
	});
});

describe('missionRowLabel (M29: the title button says the row’s state)', () => {
	it('live: title, status, priority (not Routine), who or what it needs', () => {
		expect(missionRowLabel(mission('a', { title: 'Vehicle vs cyclist', priority: 'emergency' }), 0, false)).toBe(
			'Vehicle vs cyclist, Open, Emergency, needs a station. Show details'
		);
		expect(missionRowLabel(mission('a', { title: 'Shuttle wheels', status: 'active' }), 2, true)).toBe(
			'Shuttle wheels, In progress, 2 stations. Hide details'
		);
		expect(missionRowLabel(mission('a', { title: 'Re-post arrows', status: 'active', priority: 'welfare' }), 1, false)).toBe(
			'Re-post arrows, In progress, Welfare, 1 station. Show details'
		);
	});

	it('closed: no station count', () => {
		expect(missionRowLabel(mission('a', { title: 'Heat exhaustion', status: 'complete', priority: 'emergency' }), 0, false)).toBe(
			'Heat exhaustion, Done, Emergency. Show details'
		);
	});
});

describe('toggleMissionOpen (M18: one expanded mission, one editor)', () => {
	it('the roster rule, with the mission editors', () => {
		let s: MissionOpen | null = null;
		s = toggleMissionOpen(s, 'm1', 'assign');
		expect(s).toEqual({ id: 'm1', section: 'assign' });
		// Opening the link editor replaces the station picker: never two lists at once.
		s = toggleMissionOpen(s, 'm1', 'link');
		expect(s).toEqual({ id: 'm1', section: 'link' });
		s = toggleMissionOpen(s, 'm1', 'link');
		expect(s).toEqual({ id: 'm1', section: 'details' });
		// Another mission's note moves the one expanded row there.
		s = toggleMissionOpen(s, 'm2', 'note');
		expect(s).toEqual({ id: 'm2', section: 'note' });
		s = toggleMissionOpen(s, 'm2', 'details');
		expect(s).toEqual({ id: 'm2', section: 'details' });
		s = toggleMissionOpen(s, 'm2', 'details');
		expect(s).toBeNull();
	});
});

describe('missionJump (M21: a roster row or SitBoard opens its mission)', () => {
	const allOpen = () => true;
	const closedShut = (g: string) => g !== 'closed';
	it.each([
		['needs a station: no group to open', mission('a'), 0, null, allOpen, 'needs', null],
		['working', mission('b', { status: 'active' }), 2, null, allOpen, 'working', null],
		['closed and collapsed: opens Closed', mission('c', { status: 'complete' }), 0, null, closedShut, 'closed', 'closed'],
		['cancelled and collapsed: opens Closed', mission('d', { status: 'cancelled' }), 0, null, closedShut, 'closed', 'closed'],
		['closed and already open', mission('e', { status: 'complete' }), 0, null, allOpen, 'closed', null]
	] as const)('%s', (_n, m, count, cur, isOpen, group, openGroup) => {
		const j = missionJump(m, count, cur, isOpen);
		expect(j.group).toBe(group);
		expect(j.openGroup).toBe(openGroup);
	});

	it('expands the mission at its details, replacing another open mission', () => {
		expect(missionJump(mission('a'), 0, null, allOpen).open).toEqual({ id: 'a', section: 'details' });
		expect(missionJump(mission('a'), 0, { id: 'z', section: 'assign' }, allOpen).open).toEqual({ id: 'a', section: 'details' });
	});

	it('leaves an editor the NCS already has open on that mission alone', () => {
		const cur: MissionOpen = { id: 'a', section: 'note' };
		expect(missionJump(mission('a'), 0, cur, allOpen).open).toBe(cur);
	});

	it.each([
		['a note with a draft on another mission is kept', { id: 'z', section: 'note' }, true, 'z'],
		['an empty note on another mission is simply closed', { id: 'z', section: 'note' }, false, null],
		['a draft on the same mission stays where it is', { id: 'a', section: 'note' }, true, null],
		['another mission open at its details: nothing to keep', { id: 'z', section: 'details' }, true, null],
		['nothing open', null, false, null]
	] as const)('note drafts: %s', (_n, cur, hasDraft, keep) => {
		expect(missionJump(mission('a'), 0, cur as MissionOpen | null, allOpen, hasDraft).keepDraftOf).toBe(keep);
	});
});

describe('missionSections (M1: grouped by what the mission needs)', () => {
	const counts = (m: Record<string, number>) => (id: string) => m[id] ?? 0;

	it('Needs a station, Working, Closed, in that order, only the non-empty ones, with counts', () => {
		const list = [
			mission('done', { status: 'complete', completedAt: ago(5 * MIN) }),
			mission('busy', { status: 'active' }),
			mission('wait', { priority: 'welfare' }),
			mission('crash', { priority: 'emergency' })
		];
		const s = missionSections(list, counts({ busy: 2 }));
		expect(s.map((g) => [g.id, g.label, g.count, g.rows.map((r) => r.id)])).toEqual([
			['needs', 'Needs a station', 2, ['crash', 'wait']],
			['working', 'Working', 1, ['busy']],
			['closed', 'Closed', 1, ['done']]
		]);
		expect(missionSections(list.slice(1, 2), counts({ busy: 1 })).map((g) => g.id)).toEqual(['working']);
		expect(missionSections([], counts({}))).toEqual([]);
	});

	it('only Closed collapses, and it starts collapsed (as Checked out on the roster)', () => {
		expect(MISSION_GROUPS.map((id) => [id, MISSION_GROUP_META[id].collapsible, MISSION_GROUP_META[id].defaultOpen])).toEqual([
			['needs', false, true],
			['working', false, true],
			['closed', true, false]
		]);
	});

	it('the unassigned emergency is the first row, ahead of older and staffed work', () => {
		const list = [
			mission('old-routine', { createdAt: ago(300 * MIN) }),
			mission('staffed-emergency', { priority: 'emergency', status: 'active', createdAt: ago(60 * MIN) }),
			mission('priority', { priority: 'priority', createdAt: ago(120 * MIN) }),
			mission('crash', { priority: 'emergency', createdAt: ago(3 * MIN) })
		];
		const s = missionSections(list, counts({ 'staffed-emergency': 1 }));
		expect(s[0].rows[0].id).toBe('crash');
	});

	it('a position update does not reorder rows: same ids, same order, same groups', () => {
		const list = [
			mission('a', { priority: 'priority', createdAt: ago(10 * MIN) }),
			mission('b', { priority: 'priority', createdAt: ago(10 * MIN) }),
			mission('c', { createdAt: ago(40 * MIN), lat: 35.1, lon: -82.1 }),
			mission('d', { priority: 'welfare', status: 'active', createdAt: ago(20 * MIN) }),
			mission('e', { status: 'active', createdAt: ago(5 * MIN) })
		];
		const stations = [
			ci('N4MED', { missionIds: ['d'], lat: 35.2, lon: -82.4 }),
			ci('W4ABC', { missionIds: ['e'], lat: 35.3, lon: -82.5 }),
			ci('K4SAG', { missionIds: ['d', 'e'], lat: 35.4, lon: -82.6 })
		];
		const shape = (ms: NetMission[], cis: NetCheckIn[]) => {
			const by = checkInsByMission(cis);
			return missionSections(ms, (id) => by.get(id)?.length ?? 0).map((g) => [g.id, g.rows.map((r) => r.id)]);
		};
		const before = shape(list, stations);
		// Every station moves and is heard again; a mission's own point moves too.
		const moved = stations.map((s, i) => ({ ...s, lat: s.lat! + 0.01 * (i + 1), lon: s.lon! - 0.02, lastHeard: ago(0) }));
		const movedMissions = list.map((m) => (m.id === 'c' ? { ...m, lat: 35.9, lon: -82.9 } : m));
		expect(shape(movedMissions, moved)).toEqual(before);
		// Arrival order on the socket does not matter either.
		expect(shape([...movedMissions].reverse(), [...moved].reverse())).toEqual(before);
	});

	it('a mission changes group only when a station comes or goes, or it closes', () => {
		const m = mission('x', { createdAt: ago(10 * MIN) });
		expect(missionSections([m], counts({}))[0].id).toBe('needs');
		expect(missionSections([{ ...m, status: 'active' }], counts({ x: 1 }))[0].id).toBe('working');
		expect(missionSections([{ ...m, status: 'cancelled', completedAt: ago(0) }], counts({}))[0].id).toBe('closed');
	});
});

describe('visibleMissionOrder (the rows on screen, for focus neighbours)', () => {
	it('flattens the open groups and skips a collapsed one', () => {
		const list = [
			mission('n1'),
			mission('w1', { status: 'active' }),
			mission('c1', { status: 'complete', completedAt: ago(0) })
		];
		const s = missionSections(list, (id) => (id === 'w1' ? 1 : 0));
		expect(visibleMissionOrder(s, () => true).map((m) => m.id)).toEqual(['n1', 'w1', 'c1']);
		expect(visibleMissionOrder(s, (id) => id !== 'closed').map((m) => m.id)).toEqual(['n1', 'w1']);
	});
});

describe('missionSectionTone (the Needs a station count, as the roster colours Needs attention)', () => {
	const g = (rows: NetMission[]) => missionSectionTone(rows, () => 0, NOW);
	it('red with an unassigned emergency, amber when one is late, else neutral', () => {
		expect(g([])).toBe('neutral');
		expect(g([mission('a', { createdAt: ago(1 * MIN) })])).toBe('neutral');
		expect(g([mission('a', { createdAt: ago(20 * MIN) })])).toBe('caution');
		expect(g([mission('a', { priority: 'priority', createdAt: ago(1 * MIN) })])).toBe('neutral');
		expect(g([mission('a', { createdAt: ago(20 * MIN) }), mission('b', { priority: 'emergency' })])).toBe('alert');
	});
});

describe('metricOpensClosed (the Missions metric opens the tab on what there is)', () => {
	it('Closed is expanded only when nothing is open and something is closed', () => {
		const done = mission('d', { status: 'complete', completedAt: ago(0) });
		expect(metricOpensClosed([done])).toBe(true);
		expect(metricOpensClosed([done, mission('o')])).toBe(false);
		expect(metricOpensClosed([done, mission('w', { status: 'active' })])).toBe(false);
		expect(metricOpensClosed([])).toBe(false);
	});
});

describe('readMissionGroupOpen / writeMissionGroupOpen (Closed remembers its state)', () => {
	function mem(init: Record<string, string> = {}) {
		const m = new Map(Object.entries(init));
		return {
			getItem: (k: string) => m.get(k) ?? null,
			setItem: (k: string, v: string) => void m.set(k, v),
			dump: () => Object.fromEntries(m)
		};
	}

	it('defaults: live groups open, Closed collapsed', () => {
		expect(readMissionGroupOpen('closed', null)).toBe(false);
		expect(readMissionGroupOpen('closed', mem())).toBe(false);
		expect(readMissionGroupOpen('needs', mem())).toBe(true);
	});

	it('remembers Closed under its own key, apart from the roster', () => {
		const s = mem({ [GROUP_OPEN_STORAGE_KEY]: '{"out":true}' });
		writeMissionGroupOpen('closed', true, s);
		expect(readMissionGroupOpen('closed', s)).toBe(true);
		expect(JSON.parse(s.dump()[GROUP_OPEN_STORAGE_KEY])).toEqual({ out: true });
		expect(JSON.parse(s.dump()[MISSION_GROUP_OPEN_STORAGE_KEY])).toEqual({ closed: true });
		writeMissionGroupOpen('closed', false, s);
		expect(readMissionGroupOpen('closed', s)).toBe(false);
	});

	it('ignores junk in storage and storage that throws', () => {
		expect(readMissionGroupOpen('closed', mem({ [MISSION_GROUP_OPEN_STORAGE_KEY]: '{nope' }))).toBe(false);
		const throwing = { getItem: () => { throw new Error('denied'); }, setItem: () => { throw new Error('denied'); } };
		expect(readMissionGroupOpen('closed', throwing)).toBe(false);
		expect(() => writeMissionGroupOpen('closed', true, throwing)).not.toThrow();
	});
});

describe('missionDraftExtras (M20: what More holds beyond the title)', () => {
	const empty = { priority: 'routine', location: '', description: '', assignees: 0, links: 0 };
	it.each([
		['nothing: Enter makes a plain Routine mission', empty, 0],
		['a priority other than Routine', { ...empty, priority: 'emergency' }, 1],
		['a location', { ...empty, location: 'Rest Stop 3' }, 1],
		['blank text does not count', { ...empty, location: '  ', description: ' ' }, 0],
		['a description', { ...empty, description: 'collarbone' }, 1],
		['each station and each linked location', { ...empty, assignees: 2, links: 1 }, 3],
		['all of it', { priority: 'welfare', location: 'x', description: 'y', assignees: 1, links: 2 }, 6]
	])('%s', (_, d, n) => {
		expect(missionDraftExtras(d)).toBe(n);
	});
});

describe('missionTabCount (M3: the Missions tab counts what is waiting for a station)', () => {
	const counts = new Map([['w', 1], ['w-emerg', 2]]);
	const count = (id: string) => counts.get(id) ?? 0;
	const tab = (ms: NetMission[], now = NOW) => missionTabCount(ms, count, now);

	it('counts only the missions that need a station', () => {
		const t = tab([
			mission('n1', { createdAt: ago(1 * MIN) }),
			mission('n2', { priority: 'welfare', createdAt: ago(1 * MIN) }),
			mission('w', { status: 'active' }),
			mission('done', { status: 'complete', completedAt: ago(MIN) }),
			mission('cx', { status: 'cancelled', completedAt: ago(MIN) })
		]);
		expect(t.count).toBe(2);
		expect(t.tone).toBe('neutral');
		expect(t.label).toBe('2 missions need a station');
	});

	it('is empty when everything has a station or is closed', () => {
		expect(tab([mission('w', { status: 'active' }), mission('done', { status: 'complete' })])).toEqual({ count: 0, tone: 'neutral', label: '' });
		expect(tab([])).toEqual({ count: 0, tone: 'neutral', label: '' });
	});

	it('a working emergency does not raise the alert: someone is on it', () => {
		expect(tab([mission('w-emerg', { status: 'active', priority: 'emergency' }), mission('n', { createdAt: ago(MIN) })]).tone).toBe('neutral');
	});

	// The tone follows the late rule (LATE_AFTER_MS), inclusive at each threshold.
	const cases: Array<[string, string, number, 'alert' | 'caution' | 'neutral']> = [
		['emergency, just created', 'emergency', 0, 'alert'],
		['priority, 4m59s', 'priority', 5 * MIN - 1000, 'neutral'],
		['priority, exactly 5m', 'priority', 5 * MIN, 'caution'],
		['welfare, 4m59s', 'welfare', 5 * MIN - 1000, 'neutral'],
		['welfare, exactly 5m', 'welfare', 5 * MIN, 'caution'],
		['routine, 14m59s', 'routine', 15 * MIN - 1000, 'neutral'],
		['routine, exactly 15m', 'routine', 15 * MIN, 'caution']
	];
	it.each(cases)('%s', (_name, priority, waited, tone) => {
		expect(tab([mission('n', { priority, createdAt: ago(waited) })]).tone).toBe(tone);
	});

	it('an emergency outranks a late row, and the label names it', () => {
		const t = tab([mission('late', { createdAt: ago(30 * MIN) }), mission('e', { priority: 'emergency' })]);
		expect(t).toEqual({ count: 2, tone: 'alert', label: '2 missions need a station, 1 an emergency' });
		expect(tab([mission('late', { createdAt: ago(30 * MIN) })]).label).toBe('1 mission needs a station, 1 late');
	});

	it('waits from unassignedSince, so a mission that just lost its station gets its grace period', () => {
		const m = mission('n', { createdAt: ago(60 * MIN), unassignedSince: ago(2 * MIN) });
		expect(tab([m]).tone).toBe('neutral');
		expect(tab([m], NOW + 13 * MIN).tone).toBe('caution');
	});
});

describe('liveMissionsByNeed (M3: SitBoard lists the waiting missions first)', () => {
	it('Needs a station first, then Working, each in the one mission order; closed left out', () => {
		const counts = new Map([['w-emerg', 1], ['w-prio', 2]]);
		const ms = [
			mission('w-prio', { status: 'active', priority: 'priority', createdAt: ago(50 * MIN) }),
			mission('n-routine', { createdAt: ago(30 * MIN) }),
			mission('w-emerg', { status: 'active', priority: 'emergency', createdAt: ago(5 * MIN) }),
			mission('done', { status: 'complete', completedAt: ago(MIN) }),
			mission('n-welfare', { priority: 'welfare', createdAt: ago(1 * MIN) })
		];
		expect(liveMissionsByNeed(ms, (id) => counts.get(id) ?? 0).map((m) => m.id)).toEqual(['n-welfare', 'n-routine', 'w-emerg', 'w-prio']);
	});
});
