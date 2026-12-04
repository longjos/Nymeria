import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import type { NetCheckIn, NetMission } from './types';
import { MISSION_STATUSES, MISSION_STATUS_META, missionStatusMeta, missionElapsed, checkInsByMission } from './missionMeta';

const appCss = readFileSync(fileURLToPath(new URL('../app.css', import.meta.url)), 'utf8');
const definedTokens = new Set([...appCss.matchAll(/^\s*(--[a-z0-9-]+)\s*:/gm)].map((m) => m[1]));

describe('mission status words and colours', () => {
	it.each(MISSION_STATUSES.map((s) => [s]))('%s has a sentence-case label and a defined text token', (s) => {
		const m = MISSION_STATUS_META[s];
		expect(m.label[0]).toBe(m.label[0].toUpperCase());
		expect(m.label.slice(1)).toBe(m.label.slice(1).toLowerCase());
		expect(definedTokens.has(m.textVar)).toBe(true);
	});

	it('an active mission reads as working (blue), never green: green means Available only', () => {
		expect(MISSION_STATUS_META.active.textVar).toBe('--status-working-text');
	});

	it('complete reads "Done", matching the Done filter', () => {
		expect(MISSION_STATUS_META.complete.label).toBe('Done');
	});

	it('no mission status is red', () => {
		for (const s of MISSION_STATUSES) expect(MISSION_STATUS_META[s].textVar).not.toMatch(/error|missing|emergency/);
	});

	it('an unknown status is shown as itself, muted', () => {
		expect(missionStatusMeta('paused')).toEqual({ label: 'paused', textVar: '--color-text-muted' });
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
