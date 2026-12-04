import { describe, it, expect } from 'vitest';
import { rosterVisible, canCheckBackIn, checkedOutLabel } from './rosterCheckIns';
import type { NetCheckIn } from './types';

const ci = (id: string, callsign: string, status: string, checkedInAt: string, checkedOutAt: string | null = null) =>
	({ id, callsign, status, checkedInAt, checkedOutAt }) as unknown as NetCheckIn;

describe('rosterVisible', () => {
	it('keeps active check-ins and a lone checked-out one, in order', () => {
		const list = [ci('a', 'KG4YFA', 'available', '2026-12-04T02:00:00Z'), ci('b', 'N0RTH', 'released', '2026-12-04T01:00:00Z', '2026-12-04T01:30:00Z')];
		expect(rosterVisible(list).map((c) => c.id)).toEqual(['a', 'b']);
	});
	it('hides a checked-out row once that callsign is checked back in', () => {
		const list = [
			ci('old', 'KG4YFA', 'released', '2026-12-04T01:00:00Z', '2026-12-04T01:30:00Z'),
			ci('new', 'kg4yfa', 'available', '2026-12-04T02:00:00Z')
		];
		expect(rosterVisible(list).map((c) => c.id)).toEqual(['new']);
	});
	it('shows only the latest of several checked-out rows for one callsign', () => {
		const list = [
			ci('first', 'KG4YFA', 'released', '2026-12-04T01:00:00Z', '2026-12-04T01:10:00Z'),
			ci('second', 'KG4YFA', 'released', '2026-12-04T01:20:00Z', '2026-12-04T01:40:00Z')
		];
		expect(rosterVisible(list).map((c) => c.id)).toEqual(['second']);
	});
});

describe('canCheckBackIn', () => {
	const old = ci('old', 'KG4YFA', 'released', '2026-12-04T01:00:00Z', '2026-12-04T01:30:00Z');
	it('only for a checked-out station that is not back already', () => {
		expect(canCheckBackIn(old, [old])).toBe(true);
		expect(canCheckBackIn(old, [old, ci('new', 'KG4YFA', 'available', '2026-12-04T02:00:00Z')])).toBe(false);
		const active = ci('x', 'N0RTH', 'available', '2026-12-04T02:00:00Z');
		expect(canCheckBackIn(active, [active])).toBe(false);
	});
});

describe('checkedOutLabel', () => {
	it('says when, in local 24 h time', () => {
		const at = new Date(2026, 11, 4, 13, 2);
		expect(checkedOutLabel(ci('o', 'K', 'released', at.toISOString(), at.toISOString()))).toBe('Checked out 13:02');
		expect(checkedOutLabel(ci('o', 'K', 'released', at.toISOString(), null))).toBe('Checked out');
	});
});
