import { describe, it, expect } from 'vitest';
import cases from './testdata/role_status_cases.json';
import { fromWire, type WireSnapshot } from './wire.js';
import { NOT_UP_AFTER, roleStatus, statusFromView, isRinging, type StatusSource } from './status.js';
import type { TailgateRole } from '#lib/types.js';

interface Case {
	name: string;
	role_number: string;
	snapshot: WireSnapshot;
	expect: { key: string; word: string };
}

const all = (cases as unknown as { not_up_after: number; cases: Case[] }).cases;

describe('role status: Tailgate fixtures (role_status_cases.json)', () => {
	it('has cases and agrees on NOT_UP_AFTER', () => {
		expect(all.length).toBeGreaterThan(20);
		expect(NOT_UP_AFTER).toBe((cases as unknown as { not_up_after: number }).not_up_after);
	});

	for (const c of all) {
		it(c.name, () => {
			const got = statusFromView(fromWire(c.snapshot), c.role_number);
			expect(got).not.toBeNull();
			expect({ key: got!.key, word: got!.word }).toEqual(c.expect);
			expect(got!.detail.length).toBeGreaterThan(0);
		});
	}
});

function src(over: Partial<StatusSource> = {}): StatusSource {
	return {
		node: { name: 'tg', prefix: '445', pbxUp: true, startedAt: 1000 },
		roles: [],
		presence: [],
		calls: [],
		phones: [],
		asOf: 5000,
		...over
	};
}

function held(ext = '2109', since = 2000): TailgateRole {
	return {
		id: 12,
		number: '1012',
		name: 'SAG 2',
		kind: 'sag',
		lane: 'SAG',
		priority: 0,
		holder: { kind: 'extension', extension: ext, operator: 'Rosa Diaz', callsign: 'KF4XYZ', licensed: true, label: '', state: '', since },
		next: 'NET CTRL 1000'
	};
}

describe('role status: never Ready when unknown', () => {
	it('no node yet (pbx state not known) and no presence → Not heard, not Ready', () => {
		const s = roleStatus(held(), src({ node: null }));
		expect(s.key).toBe('unknown');
		expect(s.word).toBe('Not heard');
	});

	it('presence state unknown → never Ready', () => {
		const s = roleStatus(held(), src({ presence: [{ number: '2109', state: 'unknown', lastSeen: 0, since: 0 }], asOf: 1100 }));
		expect(s.key).not.toBe('ready');
	});

	it('started_at 0 keeps Not heard (rolestatus.ts truthiness guard)', () => {
		const s = roleStatus(held('2109', 0), src({ node: { name: 'tg', prefix: '', pbxUp: true, startedAt: 0 }, asOf: 99999 }));
		expect(s.word).toBe('Not heard');
	});

	it('as_of 0 (snapshot clock unknown) keeps Not heard (rule 12 at ca66b76: as_of ≠ 0)', () => {
		const s = statusFromView(src({ roles: [held('2109', 0)], asOf: 0 }), '1012');
		expect(s?.word).toBe('Not heard');
	});

	it('the fixtures cover started_at 0 (ca66b76)', () => {
		const c = all.find((x) => x.snapshot.node?.started_at === 0);
		expect(c?.expect).toEqual({ key: 'unknown', word: 'Not heard' });
	});

	it('now 0 (Tailgate clock unknown) keeps Not heard', () => {
		const s = roleStatus(held(), src(), 0);
		expect(s.word).toBe('Not heard');
	});
});

describe('role status: clock and details', () => {
	it('an explicit now (tgNow) can cross the NOT_UP_AFTER line', () => {
		const r = held('2109', 4900);
		expect(roleStatus(r, src(), 5000).word).toBe('Not heard');
		const later = roleStatus(r, src(), 4900 + NOT_UP_AFTER + 1);
		expect(later.key).toBe('not_up');
		expect(later.since).toBe(4900);
		expect(later.detail).toBe('Its phone (2109) has not come up since it took the role.');
	});

	it('Not up after a node restart says so', () => {
		const s = roleStatus(held('2109', 500), src({ node: { name: 'tg', prefix: '', pbxUp: true, startedAt: 1000 } }), 2000);
		expect(s.detail).toBe('Its phone (2109) has not come up since this node started.');
		expect(s.since).toBe(1000);
	});

	it('vacancy sentence names where calls go (role.next)', () => {
		const r = { ...held(), holder: null };
		expect(roleStatus(r, src()).detail).toBe('Nobody holds it: calls go to NET CTRL 1000.');
		expect(roleStatus({ ...r, next: '' }, src()).detail).toBe(
			'Nobody holds it, and nothing is set up after it: callers hear "nobody available".'
		);
	});

	it('DOWN carries since (presence since, else last seen)', () => {
		const s = roleStatus(held(), src({ presence: [{ number: '2109', state: 'offline', lastSeen: 4000, since: 4100 }] }));
		expect(s).toMatchObject({ key: 'down', word: 'DOWN', since: 4100 });
		const t = roleStatus(held(), src({ presence: [{ number: '2109', state: 'offline', lastSeen: 4000, since: 0 }] }));
		expect(t.since).toBe(4000);
	});

	it('ringing is case-insensitive', () => {
		expect(isRinging('RINGING')).toBe(true);
		expect(isRinging('Ringing')).toBe(true);
		expect(isRinging('up')).toBe(false);
		const s = roleStatus(
			held(),
			src({
				presence: [{ number: '2109', state: 'online', lastSeen: 4990, since: 3000 }],
				calls: [{ id: 'c', startedAt: 4990, parties: [{ number: '2109', role: '', roleNumber: '', state: 'RINGING' }] }]
			})
		);
		expect(s.key).toBe('ringing');
	});

	it('statusFromView returns null for a role not in the snapshot', () => {
		expect(statusFromView(src({ roles: [held()] }), '9999')).toBeNull();
	});
});
