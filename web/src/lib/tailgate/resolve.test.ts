import { describe, it, expect } from 'vitest';
import { seatsForNet, seatForCheckIn, seatForStation, seatsForCheckpoint, phonesOn } from './resolve.js';
import type { NetCheckIn, TailgateAssociation, TailgateRole, TailgateEvent, NetEventLink } from '#lib/types.js';

function ci(over: Partial<NetCheckIn> & { id: string; callsign: string }): NetCheckIn {
	return {
		netId: 'n1',
		tacticalCall: '',
		operatorName: '',
		status: 'available',
		traffic: 'none',
		source: 'aprs',
		category: 'general',
		location: '',
		missionIds: [],
		trackedStations: [],
		checkedInAt: '2026-12-03T12:00:00Z',
		lastHeard: '2026-12-03T12:00:00Z',
		missedRollCalls: 0,
		...over
	} as NetCheckIn;
}

function role(id: number, number: string, name: string): TailgateRole {
	return { id, number, name, kind: 'sag', lane: '', priority: 0, holder: null, next: '' };
}

function assoc(id: string, roleId: number, roleNumber: string, kind: TailgateAssociation['targetKind'], ref: string): TailgateAssociation {
	return {
		id,
		netId: 'n1',
		roleId,
		roleNumber,
		roleName: '',
		targetKind: kind,
		targetRef: ref,
		reason: 'tactical',
		createdBy: '',
		createdAt: ''
	};
}

const roles = [role(12, '1012', 'SAG 2'), role(30, '1030', 'REST 3'), role(31, '1031', 'MED 1'), role(40, '1040', 'W4ABC')];

describe('seatsForNet', () => {
	it('resolves tactical, checkpoint and check-in targets to roles and check-ins', () => {
		const cis = [
			ci({ id: 'c1', callsign: 'W4ABC-9', tacticalCall: 'Sag-2', trackedStations: [{ callsign: 'w4abc-7', autoLinked: false }] }),
			ci({ id: 'c2', callsign: 'KD4VVC' })
		];
		const seats = seatsForNet({
			associations: [
				assoc('a1', 12, '1012', 'tactical', 'SAG 2'),
				assoc('a2', 30, '1030', 'checkpoint', 'cp3'),
				assoc('a3', 40, '1040', 'checkin', 'c2')
			],
			roles,
			checkIns: cis
		});
		expect(seats).toHaveLength(3);
		expect(seats[0]).toMatchObject({ role: { name: 'SAG 2' }, checkIn: { id: 'c1' }, checkpointId: null });
		expect(seats[0].trackerCalls).toEqual(['W4ABC-9', 'W4ABC-7']);
		expect(seats[1]).toMatchObject({ role: { name: 'REST 3' }, checkIn: null, checkpointId: 'cp3', trackerCalls: [] });
		expect(seats[2]).toMatchObject({ checkIn: { id: 'c2' }, trackerCalls: ['KD4VVC'] });
	});

	it('a role no longer in the event keeps the seat with role null', () => {
		const seats = seatsForNet({ associations: [assoc('a1', 99, '1099', 'tactical', 'SAG 2')], roles, checkIns: [] });
		expect(seats[0].role).toBeNull();
	});

	it('tactical hand-off: check-out + new check-in under the same call keeps the seat', () => {
		const cis = [
			ci({ id: 'old', callsign: 'W4ABC-9', tacticalCall: 'SAG 2', checkedOutAt: '2026-12-03T12:30:00Z' }),
			ci({ id: 'new', callsign: 'KF4XYZ', tacticalCall: 'sag2', checkedInAt: '2026-12-03T12:31:00Z' })
		];
		const seats = seatsForNet({ associations: [assoc('a1', 12, '1012', 'tactical', 'SAG 2')], roles, checkIns: cis });
		expect(seats[0].checkIn?.id).toBe('new');
		expect(seatForCheckIn(seats, 'new')?.association.id).toBe('a1');
		expect(seatForCheckIn(seats, 'old')).toBeNull();
	});

	it('released check-in → seat stays, checkIn null', () => {
		const cis = [ci({ id: 'c1', callsign: 'W4ABC-9', tacticalCall: 'SAG 2', status: 'released' })];
		const seats = seatsForNet({ associations: [assoc('a1', 12, '1012', 'tactical', 'SAG 2')], roles, checkIns: cis });
		expect(seats).toHaveLength(1);
		expect(seats[0].checkIn).toBeNull();
		expect(seatForStation(seats, 'W4ABC-9')).toBeNull();
	});
});

describe('seatForStation', () => {
	const cis = [
		ci({ id: 'c7', callsign: 'W4ABC-7', tacticalCall: 'SAG 1' }),
		ci({ id: 'c8', callsign: 'W4ABC-8', tacticalCall: 'SAG 2', trackedStations: [{ callsign: 'N0TRK-5', autoLinked: true }] }),
		ci({ id: 'c9', callsign: 'KD4VVC', tacticalCall: 'NET CTRL' })
	];
	const seats = seatsForNet({
		associations: [assoc('a1', 11, '1011', 'tactical', 'SAG 1'), assoc('a2', 12, '1012', 'tactical', 'SAG 2'), assoc('a3', 1, '1000', 'tactical', 'NET CTRL')],
		roles: [role(11, '1011', 'SAG 1'), ...roles, role(1, '1000', 'NET CTRL')],
		checkIns: cis
	});

	it('SSID-exact wins over the base call (club trackers share a base)', () => {
		expect(seatForStation(seats, 'W4ABC-8')?.association.id).toBe('a2');
		expect(seatForStation(seats, 'w4abc-7')?.association.id).toBe('a1');
	});

	it('a tracked device reaches its check-in seat', () => {
		expect(seatForStation(seats, 'N0TRK-5')?.association.id).toBe('a2');
	});

	it('base call only when exactly one seat shares it', () => {
		expect(seatForStation(seats, 'KD4VVC-9')?.association.id).toBe('a3');
		expect(seatForStation(seats, 'W4ABC-9')).toBeNull(); // two seats share W4ABC
		expect(seatForStation(seats, 'N0NE')).toBeNull();
		expect(seatForStation(seats, '')).toBeNull();
	});
});

describe('seatsForCheckpoint', () => {
	it('lists every role matched to the stop, in role-number order', () => {
		const seats = seatsForNet({
			associations: [assoc('a2', 31, '1031', 'checkpoint', 'cp3'), assoc('a1', 30, '1030', 'checkpoint', 'cp3'), assoc('a3', 12, '1012', 'checkpoint', 'cp4')],
			roles,
			checkIns: []
		});
		expect(seatsForCheckpoint(seats, 'cp3').map((s) => s.association.id)).toEqual(['a1', 'a2']);
		expect(seatsForCheckpoint(seats, 'nope')).toEqual([]);
	});
});

describe('phonesOn', () => {
	const ev: TailgateEvent = { id: 3, name: 'Spring Ride', short: 'SPRING RIDE', active: true, day: 1, days: 2 };
	const link: NetEventLink = { netId: 'n1', eventId: 3, eventName: 'Spring Ride', eventShort: 'SPRING RIDE', linkedBy: '', linkedAt: '' };
	const base = { appLinked: true, linkState: 'ok' as const, heard: true, onAir: ev, netLink: link };

	it('on only when the app is linked, heard, the net is linked and its event is on air', () => {
		expect(phonesOn(base)).toBe(true);
		expect(phonesOn({ ...base, appLinked: false })).toBe(false);
		expect(phonesOn({ ...base, heard: false })).toBe(false);
		expect(phonesOn({ ...base, netLink: null })).toBe(false);
		expect(phonesOn({ ...base, onAir: null })).toBe(false);
		expect(phonesOn({ ...base, onAir: { ...ev, active: false } })).toBe(false);
		expect(phonesOn({ ...base, onAir: { ...ev, id: 4 } })).toBe(false);
	});

	it('revoked or stopped links remove chips; a down link keeps them (degraded)', () => {
		expect(phonesOn({ ...base, linkState: 'revoked' })).toBe(false);
		expect(phonesOn({ ...base, linkState: 'stopped' })).toBe(false);
		expect(phonesOn({ ...base, linkState: 'down' })).toBe(true);
		expect(phonesOn({ ...base, linkState: 'reconnecting' })).toBe(true);
	});
});
