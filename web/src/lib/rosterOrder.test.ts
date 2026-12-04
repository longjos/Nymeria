import { describe, it, expect } from 'vitest';
import type { NetCheckIn, NetMission } from './types';
import { rosterPriority, sortRoster, computeNetMetrics, attentionItemsAt, rosterSortNow, mergeAttention, attentionTone, type AttentionItem } from './rosterOrder';

const NOW = Date.parse('2026-12-04T15:00:00Z');
const MIN = 60_000;
const ago = (ms: number) => new Date(NOW - ms).toISOString();

let seq = 0;
function ci(callsign: string, over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id: `c${++seq}`, netId: 'n1', callsign, tacticalCall: '', operatorName: '',
		status: 'available', traffic: 'none', source: 'voice', category: 'general', location: '',
		missionIds: [], trackedStations: [], checkedInAt: ago(60 * MIN), lastHeard: ago(0),
		missedRollCalls: 0, ...over
	};
}
const mission = (status: NetMission['status']) => ({ id: `m${++seq}`, status }) as NetMission;
const calls = (list: NetCheckIn[]) => list.map((c) => c.callsign);

describe('rosterPriority', () => {
	it('orders missing > emergency > stale > available > working > standing by > out', () => {
		const order = [
			ci('MISS', { status: 'missing', lastHeard: ago(40 * MIN) }),
			ci('EMRG', { traffic: 'emergency', status: 'onscene' }),
			ci('STALE', { status: 'onscene', lastHeard: ago(21 * MIN) }),
			ci('AVAIL'),
			ci('ASGN', { status: 'assigned' }),
			ci('SCENE', { status: 'onscene' }),
			ci('BRB', { status: 'brb' }),
			ci('OUT', { status: 'released', lastHeard: ago(90 * MIN) })
		].map((c) => rosterPriority(c, NOW));
		expect(order).toEqual([...order].sort((a, b) => a - b));
		expect(new Set(order).size).toBe(order.length);
	});

	it('a checked-out station never ranks as stale', () => {
		expect(rosterPriority(ci('OUT', { status: 'released', lastHeard: ago(90 * MIN) }), NOW))
			.toBeGreaterThan(rosterPriority(ci('BRB', { status: 'brb' }), NOW));
	});
});

describe('sortRoster with an injected clock', () => {
	// QUIET was last heard 9 min before NOW; the other two are heard again
	// (lastHeard = the clock) at every step, so only QUIET ages.
	const at = (plus: number) => [
		ci('ASGN', { status: 'assigned', lastHeard: ago(-plus * MIN) }),
		ci('FRESH', { lastHeard: ago(-plus * MIN) }),
		ci('QUIET', { lastHeard: ago(9 * MIN) })
	];

	it.each([
		[0, ['FRESH', 'QUIET', 'ASGN']], // 9 min
		[2, ['FRESH', 'QUIET', 'ASGN']], // 11 min: aging, not yet stale
		[12, ['QUIET', 'FRESH', 'ASGN']], // 21 min: stale moves to the top
		[22, ['QUIET', 'FRESH', 'ASGN']] // 31 min: overdue, still in the stale group
	] as const)('+%i min → %j', (plus, expected) => {
		expect(calls(sortRoster(at(plus), NOW + plus * MIN))).toEqual(expected);
	});

	it('re-sorts on the clock alone: same array, no store write', () => {
		const list = [ci('FRESH', { lastHeard: ago(0) }), ci('QUIET', { lastHeard: ago(9 * MIN) })];
		expect(calls(sortRoster(list, NOW))).toEqual(['FRESH', 'QUIET']);
		expect(calls(sortRoster(list, NOW + 12 * MIN))).toEqual(['QUIET', 'FRESH']);
		expect(calls(list)).toEqual(['FRESH', 'QUIET']); // input untouched
	});

	it('keeps the incoming order inside a priority', () => {
		const a = ci('AAA'), b = ci('BBB'), c = ci('CCC');
		expect(calls(sortRoster([c, a, b], NOW))).toEqual(['CCC', 'AAA', 'BBB']);
	});
});

describe('computeNetMetrics', () => {
	it('counts stale at the 9 → 11 → 21 → 31 minute boundaries', () => {
		const list = [ci('QUIET', { lastHeard: ago(9 * MIN) }), ci('BUSY', { status: 'onscene', lastHeard: ago(-30 * MIN) })];
		expect([0, 2, 12, 22].map((m) => computeNetMetrics(list, [], NOW + m * MIN).stale)).toEqual([0, 0, 1, 1]);
	});

	it('never counts missing or checked-out stations as stale', () => {
		const list = [
			ci('MISS', { status: 'missing', lastHeard: ago(40 * MIN) }),
			ci('OUT', { status: 'released', lastHeard: ago(40 * MIN) })
		];
		expect(computeNetMetrics(list, [], NOW).stale).toBe(0);
	});

	it('keeps the other counts as before', () => {
		const list = [
			ci('A'),
			ci('B', { status: 'assigned' }), ci('C', { status: 'enroute' }), ci('D', { status: 'onscene' }),
			ci('E', { status: 'missing' }),
			ci('F', { status: 'onscene', traffic: 'emergency' }),
			ci('G', { status: 'brb' }),
			ci('H', { status: 'released' })
		];
		expect(computeNetMetrics(list, [mission('active'), mission('complete'), mission('open')], NOW)).toEqual({
			totalIn: 7,
			available: 1,
			assigned: 4,
			missing: 2,
			stale: 0,
			missionsActive: 2,
			missionsDone: 1
		});
	});
});

describe('attentionItemsAt', () => {
	it('a quiet station becomes a stale attention item at 20 minutes, with a live age', () => {
		const list = [ci('QUIET', { lastHeard: ago(9 * MIN) })];
		expect(attentionItemsAt(list, NOW + 2 * MIN)).toEqual([]);
		const items = attentionItemsAt(list, NOW + 12 * MIN);
		expect(items.map((i) => i.reason)).toEqual(['stale']);
		expect(items[0].detail).toBe('Stale position (21m)');
		expect(attentionItemsAt(list, NOW + 22 * MIN)[0].detail).toBe('Stale position (31m)');
	});

	it('sorts missing, emergency, stale, roll call and skips checked-out stations', () => {
		const items = attentionItemsAt([
			ci('RC', { missedRollCalls: 2 }),
			ci('STALE', { lastHeard: ago(25 * MIN) }),
			ci('EMRG', { traffic: 'emergency' }),
			ci('MISS', { status: 'missing', lastHeard: ago(5 * MIN) }),
			ci('OUT', { status: 'released', lastHeard: ago(90 * MIN) })
		], NOW);
		expect(items.map((i) => i.checkIn.callsign)).toEqual(['MISS', 'EMRG', 'STALE', 'RC']);
		expect(items[0].detail).toBe('Last heard 5m ago');
	});
});

describe('rosterSortNow: a clock tick never moves the row the operator is working on', () => {
	// QUIET is 19 min quiet when the operator focuses a card (held = NOW).
	const list = [
		ci('ASGN', { status: 'assigned' }),
		ci('FRESH'),
		ci('QUIET', { lastHeard: ago(19 * MIN) })
	];
	const later = NOW + 2 * MIN; // QUIET is now 21 min: stale

	it('with nothing held, sorts by the live clock', () => {
		expect(rosterSortNow(later, null)).toBe(later);
		expect(calls(sortRoster(list, rosterSortNow(later, null)))).toEqual(['QUIET', 'FRESH', 'ASGN']);
	});

	it('while held, a station crossing 20 min keeps its place', () => {
		expect(rosterSortNow(later, NOW)).toBe(NOW);
		expect(calls(sortRoster(list, rosterSortNow(later, NOW)))).toEqual(['FRESH', 'QUIET', 'ASGN']);
	});

	it('while held, a data change still re-sorts', () => {
		const changed = list.map((c) => (c.callsign === 'FRESH' ? { ...c, status: 'onscene' as const } : c));
		expect(calls(sortRoster(changed, rosterSortNow(later, NOW)))).toEqual(['QUIET', 'ASGN', 'FRESH']);
	});
});

describe('mergeAttention: the one "needs attention" list (SitBoard and the Attention metric)', () => {
	const wx = (c: NetCheckIn): AttentionItem => ({ checkIn: c, reason: 'weather', detail: 'Inside Tornado Warning', action: 'Contact' });

	it('one item per station, for its most urgent reason, in reason order', () => {
		const stale = ci('STALE', { lastHeard: ago(25 * MIN) });
		const rc = ci('RC', { missedRollCalls: 2 });
		const miss = ci('MISS', { status: 'missing' });
		const roster = attentionItemsAt([stale, rc, miss], NOW);
		// STALE and RC are also inside a warning: weather outranks stale and roll call.
		const merged = mergeAttention(roster, [wx(stale), wx(rc)]);
		expect(merged.map((i) => `${i.checkIn.callsign}:${i.reason}`)).toEqual(['MISS:missing', 'STALE:weather', 'RC:weather']);
	});

	it('keeps a roster reason that outranks weather', () => {
		const miss = ci('MISS', { status: 'missing' });
		const merged = mergeAttention(attentionItemsAt([miss], NOW), [wx(miss)]);
		expect(merged.map((i) => i.reason)).toEqual(['missing']);
	});
});

describe('attentionTone: red only for missing, emergency and overdue', () => {
	it.each([
		['nothing', [], 'neutral'],
		['roll call only', [ci('RC', { missedRollCalls: 2 })], 'caution'],
		['stale 25 min', [ci('S', { lastHeard: ago(25 * MIN) })], 'caution'],
		['overdue 31 min', [ci('O', { lastHeard: ago(31 * MIN) })], 'alert'],
		['missing', [ci('M', { status: 'missing' })], 'alert'],
		['emergency', [ci('E', { traffic: 'emergency' })], 'alert']
	] as const)('%s', (_name, list, want) => {
		expect(attentionTone(attentionItemsAt([...list], NOW), NOW)).toBe(want);
	});

	it('a weather item alone is caution', () => {
		const c = ci('W');
		expect(attentionTone([{ checkIn: c, reason: 'weather', detail: '', action: '' }], NOW)).toBe('caution');
	});
});
