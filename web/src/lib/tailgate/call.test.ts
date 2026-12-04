import { describe, it, expect } from 'vitest';
import { findCallTargets, myPhoneCandidates, filterPhoneOptions, myPhoneProblem, seatCallLabel, callTargetOf, callBlockedReason } from './call.js';
import type { Seat } from './resolve.js';
import type { NetCheckIn, TailgateLinkView, TailgateAssociation, TailgateHolder, TailgatePhone, TailgatePresence, TailgateRole, TailgateCall } from '#lib/types.js';

function holder(extension: string, operator: string, callsign: string): TailgateHolder {
	return { kind: 'extension', extension, operator, callsign, licensed: !!callsign, label: '', state: '', since: 1 };
}

function role(id: number, number: string, name: string, h: TailgateHolder | null = null): TailgateRole {
	return { id, number, name, kind: 'sag', lane: '', priority: 0, holder: h, next: '' };
}

function assoc(id: string, r: TailgateRole): TailgateAssociation {
	return {
		id,
		netId: 'n1',
		roleId: r.id,
		roleNumber: r.number,
		roleName: r.name,
		targetKind: 'tactical',
		targetRef: r.name,
		reason: 'tactical',
		createdBy: '',
		createdAt: ''
	};
}

function seat(id: string, r: TailgateRole | null, ci: Partial<NetCheckIn> | null, calls: string[] = []): Seat {
	const a = assoc(id, r ?? role(99, '1099', 'GONE'));
	return {
		association: a,
		role: r,
		checkIn: ci ? ({ id: 'ci-' + id, callsign: '', tacticalCall: '', ...ci } as NetCheckIn) : null,
		checkpointId: null,
		trackerCalls: calls
	};
}

const sag2 = role(12, '1012', 'SAG 2', holder('2109', 'Rosa Diaz', 'KF4XYZ'));
const rest3 = role(23, '1023', 'REST 3');
const ncs = role(1, '1000', 'NET CTRL', holder('2104', 'NCS desktop', 'KD4VVC'));
const seats = [
	seat('a-sag2', sag2, { callsign: 'W4ABC-9', tacticalCall: 'Sag-2' }, ['W4ABC-9', 'W4ABC-7']),
	seat('a-rest3', rest3, null),
	seat('a-ncs', ncs, { callsign: 'KD4VVC', tacticalCall: 'NET CTRL' }, ['KD4VVC']),
	seat('a-gone', null, { callsign: 'N0GONE' }, ['N0GONE'])
];
const ids = (s: Seat[]) => s.map((x) => x.association.id);

describe('findCallTargets', () => {
	const cases: [string, string[]][] = [
		['sag 2', ['a-sag2']],
		['SAG2', ['a-sag2']],
		['Sag-2', ['a-sag2']],
		['1012', ['a-sag2']],
		['REST3', ['a-rest3']],
		['rest 3', ['a-rest3']],
		['net ctrl', ['a-ncs']],
		['KD4VVC', ['a-ncs']],
		['kd4vvc-9', ['a-ncs']], // base call when only one seat shares it
		['W4ABC-7', ['a-sag2']], // a tracked device
		['W4ABC', ['a-sag2']],
		['N0GONE', []], // its role left the event: nothing to call
		['10', []], // numbers match whole role numbers only
		['', []],
		['9999', []]
	];
	for (const [target, want] of cases) {
		it(`finds ${JSON.stringify(target)}`, () => {
			expect(ids(findCallTargets(target, seats))).toEqual(want);
		});
	}

	it('prefers an exact role over a looser match', () => {
		const clash = [...seats, seat('a-x', role(77, '1077', 'KD4VVC'), null)];
		expect(ids(findCallTargets('KD4VVC', clash))).toEqual(['a-x']);
	});
});

describe('seat labels', () => {
	it('names the role and number', () => {
		expect(seatCallLabel(seats[0])).toBe('SAG 2 · 1012');
		expect(callTargetOf('n1', seats[0])).toEqual({
			netId: 'n1',
			associationId: 'a-sag2',
			roleName: 'SAG 2',
			roleNumber: '1012',
			holder: 'Rosa Diaz'
		});
		expect(callTargetOf('n1', seats[3])).toBeNull();
	});
});

const phones: TailgatePhone[] = [
	{ number: '2103', name: 'Spare', operatorCallsign: '', enabled: true },
	{ number: '2104', name: 'NCS desktop', operatorCallsign: '', enabled: true },
	{ number: '2101', name: "Maria's desk", operatorCallsign: 'KD4VVC', enabled: true },
	{ number: '2102', name: 'Off phone', operatorCallsign: 'KD4VVC', enabled: false },
	{ number: '2109', name: 'Rosa handheld', operatorCallsign: 'KF4XYZ', enabled: true }
];

describe('myPhoneCandidates', () => {
	it('puts your callsign phone first, then a phone holding a role you hold, then the rest; never disabled ones', () => {
		const opts = myPhoneCandidates({ phones, roles: [sag2, rest3, ncs], presence: [], calls: [], callsign: 'KD4VVC-9' });
		expect(opts.map((o) => [o.number, o.hint])).toEqual([
			['2101', 'your callsign'],
			['2104', 'NET CTRL phone'],
			['2103', ''],
			['2109', '']
		]);
	});

	it('without a callsign lists every enabled phone by number', () => {
		const opts = myPhoneCandidates({ phones, roles: [ncs], presence: [], calls: [], callsign: '' });
		expect(opts.map((o) => o.number)).toEqual(['2101', '2103', '2104', '2109']);
		expect(opts.every((o) => o.hint === '')).toBe(true);
	});

	it('marks phones that are DOWN or on a call', () => {
		const presence: TailgatePresence[] = [{ number: '2103', state: 'offline', lastSeen: 1, since: 1 }];
		const calls: TailgateCall[] = [{ id: 'c', parties: [{ number: '2109', role: '', roleNumber: '', state: 'up' }], startedAt: 1 }];
		const opts = myPhoneCandidates({ phones, roles: [], presence, calls, callsign: '' });
		expect(opts.find((o) => o.number === '2103')?.state).toBe('down');
		expect(opts.find((o) => o.number === '2109')?.state).toBe('busy');
		expect(opts.find((o) => o.number === '2101')?.state).toBe('ok');
	});
});

describe('filterPhoneOptions', () => {
	const opts = myPhoneCandidates({ phones, roles: [], presence: [], calls: [], callsign: '' });
	it('matches number prefixes and names', () => {
		expect(filterPhoneOptions(opts, '210').map((o) => o.number)).toEqual(['2101', '2103', '2104', '2109']);
		expect(filterPhoneOptions(opts, '2104').map((o) => o.number)).toEqual(['2104']);
		expect(filterPhoneOptions(opts, 'rosa').map((o) => o.number)).toEqual(['2109']);
		expect(filterPhoneOptions(opts, '  ').length).toBe(4);
		expect(filterPhoneOptions(opts, '04').length).toBe(0);
	});
});

describe('myPhoneProblem', () => {
	const src = { phones, presence: [{ number: '2103', state: 'offline', lastSeen: 1, since: 1 }] as TailgatePresence[], calls: [] as TailgateCall[] };
	it('says when the remembered phone cannot ring', () => {
		expect(myPhoneProblem('2101', src)).toBeNull();
		expect(myPhoneProblem('2103', src)).toEqual({ key: 'down', text: 'Your phone 2103 is DOWN: pick another' });
		expect(myPhoneProblem('2102', src)).toEqual({ key: 'off', text: 'Your phone 2102 is turned off in Tailgate: pick another' });
		expect(myPhoneProblem('2999', src)).toEqual({ key: 'missing', text: "Your phone 2999 isn't on Tailgate: pick another" });
		expect(myPhoneProblem('2101', { ...src, calls: [{ id: 'c', parties: [{ number: '2101', role: '', roleNumber: '', state: 'up' }], startedAt: 1 }] })).toEqual({
			key: 'busy',
			text: 'Your phone 2101 is on another call: pick another'
		});
		expect(myPhoneProblem('', src)).toBeNull();
	});
});

describe('callBlockedReason', () => {
	const link = (over: Partial<TailgateLinkView> = {}): TailgateLinkView => ({
		linked: true, state: 'ok', stopReason: '', name: 'tg', prefix: '', version: '', fingerprint: '', transport: 'tls', encrypted: true,
		certPin: '', hostAllowsPlain: false, appAllowsPlain: false, scopes: ['read', 'dial'], pingMs: 1000, lastFrameAt: null, lastHelloAt: null,
		rttMs: 0, notice: '', ...over
	});
	const node = { name: 'tg', prefix: '', pbxUp: true, startedAt: 1 };
	it('says why Call cannot work, or null', () => {
		expect(callBlockedReason(link(), node)).toBeNull();
		expect(callBlockedReason(link({ state: 'reconnecting' }), node)).toBeNull();
		expect(callBlockedReason(link({ state: 'down' }), node)).toBe('Tailgate unreachable: use the radio');
		expect(callBlockedReason(link({ state: 'connecting' }), node)).toBe('Tailgate unreachable: use the radio');
		expect(callBlockedReason(link({ state: 'revoked' }), node)).toBe('Tailgate unreachable: use the radio');
		expect(callBlockedReason(link({ scopes: ['read'] }), node)).toBe("Tailgate doesn't let this app ring phones");
		expect(callBlockedReason(link(), { ...node, pbxUp: false })).toBe("Tailgate's phone system is offline: use the radio net");
		expect(callBlockedReason(link({ linked: false, state: 'unlinked' }), null)).toBe('Tailgate unreachable: use the radio');
	});
});
