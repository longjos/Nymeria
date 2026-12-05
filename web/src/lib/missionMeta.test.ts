import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { NetCheckIn, NetMission } from './types';
import {
	MISSION_STATUSES,
	MISSION_STATUS_META,
	missionStatusMeta,
	missionElapsed,
	checkInsByMission,
	isMissionClosed,
	missionCloseMessage,
	workedByLine
} from './missionMeta';

const appCss = readFileSync(fileURLToPath(new URL('../app.css', import.meta.url)), 'utf8');
const definedTokens = new Set([...appCss.matchAll(/^\s*(--[a-z0-9-]+)\s*:/gm)].map((m) => m[1]));

describe('mission status words and colours', () => {
	it.each(MISSION_STATUSES.map((s) => [s]))('%s has a sentence-case label and a defined text token', (s) => {
		const m = MISSION_STATUS_META[s];
		expect(m.label[0]).toBe(m.label[0].toUpperCase());
		expect(m.label.slice(1)).toBe(m.label.slice(1).toLowerCase());
		expect(definedTokens.has(m.textVar)).toBe(true);
	});

	it('every status has a dot token (the pill and its menu)', () => {
		for (const s of MISSION_STATUSES) expect(definedTokens.has(MISSION_STATUS_META[s].dotVar)).toBe(true);
	});

	it('dots: In progress is working blue, the rest muted (review §3.2 item 4)', () => {
		expect(MISSION_STATUS_META.active.dotVar).toBe('--status-assigned');
		expect(MISSION_STATUS_META.open.dotVar).toBe('--color-text-muted');
		expect(MISSION_STATUS_META.complete.dotVar).toBe('--color-text-muted');
		expect(MISSION_STATUS_META.cancelled.dotVar).toBe('--color-text-muted');
	});

	it('an unknown status still has a muted dot', () => {
		expect(missionStatusMeta('paused').dotVar).toBe('--color-text-muted');
	});

	it('an active mission reads as working (blue), never green: green means Available only', () => {
		expect(MISSION_STATUS_META.active.textVar).toBe('--status-working-text');
	});

	it('the four stored statuses, in lifecycle order', () => {
		expect(MISSION_STATUSES).toEqual(['open', 'active', 'complete', 'cancelled']);
	});

	it.each([
		['open', 'Open'],
		['active', 'In progress'],
		['complete', 'Done'],
		['cancelled', 'Cancelled']
	])('%s reads "%s" (review M25: "Active" collided with the filter)', (s, label) => {
		expect(missionStatusMeta(s).label).toBe(label);
	});

	it('closed statuses are muted: a finished job asks nothing of NCS', () => {
		expect(MISSION_STATUS_META.complete.textVar).toBe('--color-text-muted');
		expect(MISSION_STATUS_META.cancelled.textVar).toBe('--color-text-muted');
	});

	it('no mission status is red', () => {
		for (const s of MISSION_STATUSES) expect(MISSION_STATUS_META[s].textVar).not.toMatch(/error|missing|emergency/);
	});

	it('an unknown status is shown as itself, muted', () => {
		expect(missionStatusMeta('paused')).toEqual({ label: 'paused', textVar: '--color-text-muted', dotVar: '--color-text-muted' });
	});
});

describe('missionElapsed', () => {
	const NOW = Date.parse('2026-12-04T15:00:00Z');
	const m = (createdMinAgo: number, completedMinAgo?: number) =>
		({
			createdAt: new Date(NOW - createdMinAgo * 60_000).toISOString(),
			completedAt: completedMinAgo == null ? undefined : new Date(NOW - completedMinAgo * 60_000).toISOString()
		}) as NetMission;

	it.each([
		[0, undefined, '0m'],
		[6, undefined, '6m'],
		[59, undefined, '59m'],
		[60, undefined, '1h 0m'],
		[401, undefined, '6h 41m'],
		[90, 30, '1h 0m'],
		[10, 4, '6m']
	])('created %i min ago, completed %s → %s', (created, completed, want) => {
		expect(missionElapsed(m(created, completed), NOW)).toBe(want);
	});

	it('ticks with the injected clock, not Date.now()', () => {
		expect(missionElapsed(m(5), NOW + 10 * 60_000)).toBe('15m');
	});
});

describe('checkInsByMission: one pass for every mission card (review F29)', () => {
	let seq = 0;
	const ci = (callsign: string, missionIds: string[], status: NetCheckIn['status'] = 'assigned') =>
		({ id: `c${++seq}`, callsign, missionIds, status }) as NetCheckIn;

	it('groups active stations by mission, in roster order', () => {
		const a = ci('A', ['m1', 'm2']);
		const b = ci('B', ['m1']);
		const c = ci('C', []);
		const map = checkInsByMission([a, b, c]);
		expect(map.get('m1')?.map((x) => x.callsign)).toEqual(['A', 'B']);
		expect(map.get('m2')?.map((x) => x.callsign)).toEqual(['A']);
		expect(map.has('m3')).toBe(false);
	});

	it('leaves checked-out stations off their missions', () => {
		const map = checkInsByMission([ci('OUT', ['m1'], 'released'), ci('IN', ['m1'])]);
		expect(map.get('m1')?.map((x) => x.callsign)).toEqual(['IN']);
	});

	it('copes with a missing missionIds list', () => {
		const odd = { id: 'x', callsign: 'X', status: 'available' } as NetCheckIn;
		expect(checkInsByMission([odd]).size).toBe(0);
	});
});

describe('isMissionClosed: Done and Cancelled are both closed', () => {
	it.each([
		['open', false],
		['active', false],
		['complete', true],
		['cancelled', true],
		['paused', false]
	])('%s → %s', (status, want) => {
		expect(isMissionClosed(status)).toBe(want);
	});
});

describe('missionCloseMessage: the toast when a mission closes (owner decision Q4)', () => {
	it.each([
		['complete', 3, 'Done: Relocate water · 3 stations released'],
		['complete', 1, 'Done: Relocate water · 1 station released'],
		['complete', 0, 'Done: Relocate water'],
		['cancelled', 2, 'Cancelled: Relocate water · 2 stations released'],
		['cancelled', 0, 'Cancelled: Relocate water']
	])('%s with %i released → %j', (status, n, want) => {
		expect(missionCloseMessage('Relocate water', status, n)).toBe(want);
	});
});

describe('workedByLine: who handled a closed mission (owner decision Q3)', () => {
	const roster = [
		{ id: 'a', callsign: 'N4MED', tacticalCall: 'Medic 1', status: 'available' },
		{ id: 'b', callsign: 'W4RST', status: 'released' }
	] as NetCheckIn[];

	it('names the stations by the roster identity, tactical first in ride nets', () => {
		expect(workedByLine(['N4MED', 'W4RST'], roster, true)).toBe('Worked by Medic 1, W4RST');
	});

	it('callsign first in other nets', () => {
		expect(workedByLine(['N4MED'], roster, false)).toBe('Worked by N4MED');
	});

	it('a callsign no longer on the roster is shown as stored', () => {
		expect(workedByLine(['K4GONE'], roster, true)).toBe('Worked by K4GONE');
	});

	it('nothing to say when nobody worked it, or the list is missing', () => {
		expect(workedByLine([], roster, true)).toBe('');
		expect(workedByLine(undefined, roster, true)).toBe('');
	});
});
