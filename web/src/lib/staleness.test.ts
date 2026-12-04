import { describe, it, expect } from 'vitest';
import type { NetCheckIn } from './types';
import {
	AGING_MS,
	STALE_MS,
	OVERDUE_MS,
	staleLevel,
	staleClass,
	minutesSince,
	ageLabel,
	ageShort,
	isStaleCheckIn
} from './staleness';

const NOW = Date.parse('2026-12-04T15:00:00Z');
const MIN = 60_000;
const ago = (ms: number) => new Date(NOW - ms).toISOString();

function ci(over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id: 'c1', netId: 'n1', callsign: 'KD4VVC-9', tacticalCall: '', operatorName: '',
		status: 'available', traffic: 'none', source: 'voice', category: 'general', location: '',
		missionIds: [], trackedStations: [], checkedInAt: ago(60 * MIN), lastHeard: ago(0),
		missedRollCalls: 0, ...over
	};
}

describe('staleness thresholds', () => {
	it('are 10, 20 and 30 minutes', () => {
		expect(AGING_MS).toBe(10 * MIN);
		expect(STALE_MS).toBe(20 * MIN);
		expect(OVERDUE_MS).toBe(30 * MIN);
	});
});

describe('staleLevel at the 9 → 11 → 21 → 31 minute boundaries', () => {
	it.each([
		[0, 'fresh'],
		[9, 'fresh'],
		[11, 'aging'],
		[21, 'stale'],
		[31, 'overdue']
	] as const)('%i min → %s', (mins, level) => {
		expect(staleLevel(ago(mins * MIN), NOW)).toBe(level);
	});

	it('changes level exactly at each threshold', () => {
		expect(staleLevel(ago(AGING_MS - 1), NOW)).toBe('fresh');
		expect(staleLevel(ago(AGING_MS), NOW)).toBe('aging');
		expect(staleLevel(ago(STALE_MS - 1), NOW)).toBe('aging');
		expect(staleLevel(ago(STALE_MS), NOW)).toBe('stale');
		expect(staleLevel(ago(OVERDUE_MS - 1), NOW)).toBe('stale');
		expect(staleLevel(ago(OVERDUE_MS), NOW)).toBe('overdue');
	});

	it('follows the injected clock, not the wall clock', () => {
		const heard = ago(9 * MIN);
		expect(staleLevel(heard, NOW)).toBe('fresh');
		expect(staleLevel(heard, NOW + 2 * MIN)).toBe('aging');
		expect(staleLevel(heard, NOW + 12 * MIN)).toBe('stale');
		expect(staleLevel(heard, NOW + 22 * MIN)).toBe('overdue');
	});

	it('treats a missing or unparseable time as fresh rather than overdue', () => {
		expect(staleLevel('', NOW)).toBe('fresh');
		expect(staleLevel('not a date', NOW)).toBe('fresh');
	});
});

describe('staleClass', () => {
	it.each([
		[9, ''],
		[11, 'stale-yellow'],
		[21, 'stale-amber'],
		[31, 'overdue']
	] as const)('%i min → %j', (mins, cls) => {
		expect(staleClass(ago(mins * MIN), NOW)).toBe(cls);
	});
});

describe('minutesSince / ageLabel', () => {
	it('floors whole minutes and never goes negative', () => {
		expect(minutesSince(ago(9 * MIN + 59_000), NOW)).toBe(9);
		expect(minutesSince(ago(-5 * MIN), NOW)).toBe(0);
	});

	it.each([
		[0, '0m ago'],
		[9, '9m ago'],
		[11, '11m ago'],
		[21, '21m ago'],
		[31, '31m OVERDUE']
	] as const)('%i min → %s', (mins, label) => {
		expect(ageLabel(ago(mins * MIN), NOW)).toBe(label);
	});

	it('ticks forward with the clock', () => {
		const heard = ago(4 * MIN);
		expect(ageLabel(heard, NOW)).toBe('4m ago');
		expect(ageLabel(heard, NOW + 2 * MIN)).toBe('6m ago');
	});
});

describe('isStaleCheckIn', () => {
	it('is stale from 20 minutes', () => {
		expect(isStaleCheckIn(ci({ lastHeard: ago(19 * MIN) }), NOW)).toBe(false);
		expect(isStaleCheckIn(ci({ lastHeard: ago(21 * MIN) }), NOW)).toBe(true);
		expect(isStaleCheckIn(ci({ lastHeard: ago(31 * MIN) }), NOW)).toBe(true);
	});

	it('never counts a checked-out or missing station', () => {
		expect(isStaleCheckIn(ci({ status: 'released', lastHeard: ago(40 * MIN) }), NOW)).toBe(false);
		expect(isStaleCheckIn(ci({ status: 'missing', lastHeard: ago(40 * MIN) }), NOW)).toBe(false);
	});
});

describe('ageShort: the compact age for chips and rows', () => {
	it.each([
		[0, '0m'],
		[9, '9m'],
		[21, '21m'],
		[31, '31m overdue'],
		[59, '59m overdue'],
		[60, '1h overdue'],
		[95, '1h 35m overdue']
	] as const)('%i min → %s', (mins, label) => {
		expect(ageShort(ago(mins * MIN), NOW)).toBe(label);
	});

	it('is empty for a missing time', () => {
		expect(ageShort('', NOW)).toBe('');
	});
});
