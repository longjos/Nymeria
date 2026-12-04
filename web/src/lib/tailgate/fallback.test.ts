import { describe, it, expect } from 'vitest';
import { messageFallback, type FallbackChip } from './fallback.js';
import type { Seat } from './resolve.js';
import type { NetCheckIn, PhoneStatus, TailgateAssociation, TailgateRole } from '#lib/types.js';

function assoc(kind: TailgateAssociation['targetKind'], ref: string): TailgateAssociation {
	return {
		id: 'a1',
		netId: 'n1',
		roleId: 7,
		roleNumber: '1012',
		roleName: 'SAG 2',
		targetKind: kind,
		targetRef: ref,
		reason: 'manual',
		createdBy: 'ncs',
		createdAt: ''
	};
}

function checkIn(callsign: string, tracked: string[]): NetCheckIn {
	return {
		id: 'ci-1',
		callsign,
		trackedStations: tracked.map((c) => ({ callsign: c, autoLinked: false }))
	} as unknown as NetCheckIn;
}

const role = { id: 7, name: 'SAG 2', number: '1012' } as TailgateRole;

function seat(ci: NetCheckIn | null, kind: TailgateAssociation['targetKind'] = 'tactical'): Seat {
	if (kind === 'checkpoint') {
		return { association: assoc('checkpoint', 'cp-3'), role, checkIn: null, checkpointId: 'cp-3', trackerCalls: [] };
	}
	return { association: assoc(kind, 'SAG2'), role, checkIn: ci, checkpointId: null, trackerCalls: [] };
}

function chip(status: PhoneStatus, degraded = false): FallbackChip {
	return { status, degraded };
}

const DOWN: PhoneStatus = { key: 'down', word: 'DOWN', detail: '', since: 100 };
const NUMBER_OFF: PhoneStatus = { key: 'down', word: 'Number off', detail: '' };
const NO_PHONE: PhoneStatus = { key: 'unknown', word: 'No phone', detail: '' };
const NOT_HEARD: PhoneStatus = { key: 'unknown', word: 'Not heard', detail: '' };
const UNKNOWN: PhoneStatus = { key: 'unknown', word: 'Unknown', detail: '' };

describe('messageFallback: visibility', () => {
	const s = seat(checkIn('KD4VVC', ['W4ABC-9']));
	const cases: [string, PhoneStatus, boolean][] = [
		['DOWN', DOWN, true],
		['Number off (a DOWN key)', NUMBER_OFF, true],
		['No phone', NO_PHONE, true],
		['Ready', { key: 'ready', word: 'Ready', detail: '' }, false],
		['On call', { key: 'on_call', word: 'On call', detail: '' }, false],
		['Ringing', { key: 'ringing', word: 'Ringing', detail: '' }, false],
		['Not up', { key: 'not_up', word: 'Not up', detail: '' }, false],
		['Needs someone', { key: 'unstaffed', word: 'Needs someone', detail: '' }, false],
		['Outside', { key: 'outside', word: 'Outside', detail: '' }, false],
		['Off', { key: 'off', word: 'Off', detail: '' }, false],
		['Not heard', NOT_HEARD, false],
		['Unknown', UNKNOWN, false]
	];
	for (const [name, status, shown] of cases) {
		it(`${shown ? 'shows' : 'hides'} for ${name}`, () => {
			expect(messageFallback(s, chip(status)) !== null).toBe(shown);
		});
	}

	it('hides while the chip is degraded ("☎ ?"), even over a DOWN status', () => {
		expect(messageFallback(s, chip(DOWN, true))).toBeNull();
		expect(messageFallback(s, chip(NO_PHONE, true))).toBeNull();
	});

	it('hides without a seat or a chip', () => {
		expect(messageFallback(null, chip(DOWN))).toBeNull();
		expect(messageFallback(s, null)).toBeNull();
	});
});

describe('messageFallback: pre-addressing', () => {
	it('addresses the first tracked station of the matched check-in', () => {
		expect(messageFallback(seat(checkIn('KD4VVC', ['W4ABC-9', 'W4ABC-7'])), chip(DOWN))).toEqual({
			to: 'W4ABC-9',
			label: 'Send APRS message to W4ABC-9'
		});
	});

	it('normalises the tracker call (trim, upper case) and skips blank ones', () => {
		expect(messageFallback(seat(checkIn('KD4VVC', ['  ', ' w4abc-9 '])), chip(NO_PHONE))?.to).toBe('W4ABC-9');
	});

	it('falls back to the check-in call sign with no tracked station', () => {
		expect(messageFallback(seat(checkIn('kd4vvc-7', [])), chip(DOWN))).toEqual({
			to: 'KD4VVC-7',
			label: 'Send APRS message to KD4VVC-7'
		});
	});

	it('tolerates a missing trackedStations list', () => {
		const ci = { id: 'ci-1', callsign: 'KD4VVC' } as unknown as NetCheckIn;
		expect(messageFallback(seat(ci), chip(DOWN))?.to).toBe('KD4VVC');
	});

	it('works for a check-in target too', () => {
		expect(messageFallback(seat(checkIn('KD4VVC', ['W4ABC-9']), 'checkin'), chip(DOWN))?.to).toBe('W4ABC-9');
	});

	it('is null for a checkpoint seat (no tracker to message)', () => {
		expect(messageFallback(seat(null, 'checkpoint'), chip(DOWN))).toBeNull();
	});

	it('is null when nobody is checked in to the seat', () => {
		expect(messageFallback(seat(null), chip(DOWN))).toBeNull();
	});

	it('is null when the check-in has no usable call sign', () => {
		expect(messageFallback(seat(checkIn('  ', [])), chip(DOWN))).toBeNull();
	});
});
