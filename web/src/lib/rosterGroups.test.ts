import { describe, it, expect } from 'vitest';
import type { NetCheckIn } from './types';
import {
	ROSTER_GROUPS, rosterGroupOf, groupRoster, compareRosterRows, groupTone, readGroupOpen, writeGroupOpen,
	GROUP_OPEN_STORAGE_KEY, type RosterGroupId
} from './rosterGroups';
import { attentionItemsAt } from './rosterOrder';

const NOW = Date.parse('2026-12-04T15:00:00Z');
const MIN = 60_000;
const ago = (ms: number) => new Date(NOW - ms).toISOString();

let seq = 0;
function ci(callsign: string, over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id: `c${++seq}`, netId: 'n1', callsign, tacticalCall: '', operatorName: '',
		status: 'available', traffic: 'none', source: 'voice', category: 'general', location: '',
		missionIds: [], trackedStations: [], checkedInAt: ago(60 * MIN), lastHeard: ago(MIN),
		missedRollCalls: 0, ...over
	};
}
const NONE = new Set<string>();
const opts = (o: Partial<{ now: number; leadTactical: boolean; warningIds: ReadonlySet<string> }> = {}) => ({
	now: NOW, leadTactical: false, warningIds: NONE, ...o
});
/** {groupId: [lead identities…]} for compact assertions. */
function shape(list: NetCheckIn[], o = opts()) {
	return Object.fromEntries(groupRoster(list, o).map((g) => [g.id, g.rows.map((r) => r.callsign)]));
}

describe('ROSTER_GROUPS', () => {
	it('is the five sections in order with their headings', () => {
		expect(ROSTER_GROUPS.map((g) => [g.id, g.label])).toEqual([
			['attention', 'Needs attention'],
			['available', 'Available'],
			['working', 'Working'],
			['standby', 'Standing by'],
			['out', 'Checked out']
		]);
	});

	it('only Checked out is collapsible, and it starts collapsed', () => {
		expect(ROSTER_GROUPS.filter((g) => g.collapsible).map((g) => g.id)).toEqual(['out']);
		expect(ROSTER_GROUPS.find((g) => g.id === 'out')?.defaultOpen).toBe(false);
	});
});

describe('rosterGroupOf', () => {
	const cases: Array<[string, Partial<NetCheckIn>, boolean, RosterGroupId]> = [
		['available', {}, false, 'available'],
		['assigned', { status: 'assigned' }, false, 'working'],
		['en route', { status: 'enroute' }, false, 'working'],
		['on scene', { status: 'onscene' }, false, 'working'],
		['standing by (brb)', { status: 'brb' }, false, 'standby'],
		['checked out', { status: 'released' }, false, 'out'],
		['checked out long ago is never stale', { status: 'released', lastHeard: ago(90 * MIN) }, false, 'out'],
		['checked out inside a warning stays out', { status: 'released' }, true, 'out'],
		['missing', { status: 'missing' }, false, 'attention'],
		['emergency traffic', { status: 'onscene', traffic: 'emergency' }, false, 'attention'],
		['priority traffic is not attention', { traffic: 'priority' }, false, 'available'],
		['stale at 20 min', { status: 'assigned', lastHeard: ago(20 * MIN) }, false, 'attention'],
		['aging at 19 min stays in its group', { status: 'assigned', lastHeard: ago(19 * MIN) }, false, 'working'],
		['overdue', { status: 'brb', lastHeard: ago(45 * MIN) }, false, 'attention'],
		['inside an NWS warning', {}, true, 'attention'],
		['two missed roll calls', { missedRollCalls: 2 }, false, 'attention'],
		['one completed missed roll call needs attention', { missedRollCalls: 1 }, false, 'attention'],
		['awaiting the open roll call stays in its group', { rollCallPending: true }, false, 'available'],
		['awaiting while working stays in Working', { status: 'enroute', rollCallPending: true }, false, 'working']
	];
	it.each(cases)('%s', (_name, over, inWarning, want) => {
		expect(rosterGroupOf(ci('X', over), NOW, inWarning)).toBe(want);
	});

	it('matches the Attention metric: every SitBoard reason is Needs attention', () => {
		const list = [
			ci('A', { status: 'missing' }), ci('B', { traffic: 'emergency' }), ci('C', { lastHeard: ago(25 * MIN) }),
			ci('D', { missedRollCalls: 2 }), ci('E'), ci('F', { status: 'brb' }),
			ci('G', { missedRollCalls: 1 }), ci('H', { rollCallPending: true })
		];
		const sitboard = new Set(attentionItemsAt(list, NOW).map((i) => i.checkIn.id));
		for (const c of list) expect(rosterGroupOf(c, NOW, false) === 'attention').toBe(sitboard.has(c.id));
	});
});

describe('compareRosterRows', () => {
	it('sorts by the displayed lead identity, case-insensitively and with numbers in order', () => {
		const list = [ci('kd4b'), ci('KD4A'), ci('W10X'), ci('W2X')];
		expect([...list].sort((a, b) => compareRosterRows(a, b, false)).map((c) => c.callsign))
			.toEqual(['KD4A', 'kd4b', 'W2X', 'W10X']);
	});

	it('callsign leads by default, so tactical calls do not decide the order', () => {
		const list = [ci('W9Z', { tacticalCall: 'Alpha' }), ci('K1A', { tacticalCall: 'Zulu' })];
		expect([...list].sort((a, b) => compareRosterRows(a, b, false)).map((c) => c.callsign)).toEqual(['K1A', 'W9Z']);
	});

	it('in a bike-ride net the tactical call leads (SAG 2 before SAG 10), callsign-only rows by callsign', () => {
		const list = [
			ci('KD4VVC-9', { tacticalCall: 'SAG 10' }),
			ci('AA1AA', { tacticalCall: 'SAG 2' }),
			ci('N4GEN'),
			ci('ZZ9ZZ', { tacticalCall: 'Medic 1' })
		];
		expect([...list].sort((a, b) => compareRosterRows(a, b, true)).map((c) => c.callsign))
			.toEqual(['ZZ9ZZ', 'N4GEN', 'AA1AA', 'KD4VVC-9']);
	});

	it('breaks ties by callsign, then id, so equal names keep one fixed order', () => {
		const a = ci('K1B', { tacticalCall: 'SAG 1' });
		const b = ci('K1A', { tacticalCall: 'SAG 1' });
		expect([a, b].sort((x, y) => compareRosterRows(x, y, true)).map((c) => c.callsign)).toEqual(['K1A', 'K1B']);
		const c1 = { ...ci('DUP'), id: 'b' };
		const c2 = { ...ci('DUP'), id: 'a' };
		expect([c1, c2].sort((x, y) => compareRosterRows(x, y, false)).map((c) => c.id)).toEqual(['a', 'b']);
	});
});

describe('groupRoster', () => {
	it('puts every row in exactly one section, sections in fixed order, empty sections omitted', () => {
		const list = [
			ci('W4CMD'), ci('N4MED', { status: 'onscene', traffic: 'emergency' }), ci('KI4OUT', { status: 'released' }),
			ci('AB1C', { status: 'enroute' }), ci('N4GEN', { status: 'brb' }), ci('KM4LOST', { status: 'missing' }),
			ci('AA4AV')
		];
		const groups = groupRoster(list, opts());
		expect(groups.map((g) => g.id)).toEqual(['attention', 'available', 'working', 'standby', 'out']);
		expect(shape(list)).toEqual({
			attention: ['KM4LOST', 'N4MED'],
			available: ['AA4AV', 'W4CMD'],
			working: ['AB1C'],
			standby: ['N4GEN'],
			out: ['KI4OUT']
		});
		expect(groups.reduce((n, g) => n + g.rows.length, 0)).toBe(list.length);
		expect(groups.every((g) => g.count === g.rows.length)).toBe(true);
	});

	it('omits a section with no rows', () => {
		expect(groupRoster([ci('A')], opts()).map((g) => g.id)).toEqual(['available']);
		expect(groupRoster([], opts())).toEqual([]);
	});

	it('is alphabetical inside a section whatever the incoming order', () => {
		const list = [ci('W4C'), ci('K4B'), ci('A4A')];
		expect(shape(list).available).toEqual(['A4A', 'K4B', 'W4C']);
		expect(shape([...list].reverse()).available).toEqual(['A4A', 'K4B', 'W4C']);
	});

	it('uses the warning set for the weather reason', () => {
		const inside = ci('WX1');
		expect(shape([inside, ci('OK1')], opts({ warningIds: new Set([inside.id]) }))).toEqual({
			attention: ['WX1'], available: ['OK1']
		});
	});

	it('leads with the tactical call in a bike-ride net', () => {
		const list = [ci('K1A', { tacticalCall: 'SAG 3' }), ci('W9Z', { tacticalCall: 'SAG 1' })];
		expect(shape(list, opts({ leadTactical: true })).available).toEqual(['W9Z', 'K1A']);
		expect(shape(list, opts({ leadTactical: false })).available).toEqual(['K1A', 'W9Z']);
	});

	describe('stability: only status and group move a row', () => {
		const base = () => [
			ci('W4CMD', { lat: 35.1, lon: -82.1 }),
			ci('AA4AV', { lat: 35.2, lon: -82.2 }),
			ci('KD4VVC-9', { status: 'enroute', lat: 35.3, lon: -82.3, source: 'aprs' }),
			ci('AB1C', { status: 'assigned' }),
			ci('N4MED', { status: 'onscene', lastHeard: ago(5 * MIN) })
		];
		const ids = (gs: ReturnType<typeof groupRoster>) => gs.map((g) => [g.id, g.rows.map((r) => r.id)]);

		it('an APRS position and last-heard update never reorders a section', () => {
			const before = base();
			const after = before.map((c) =>
				c.callsign === 'KD4VVC-9' ? { ...c, lat: 35.9, lon: -82.9, lastHeard: ago(0) } : c
			);
			// The update also arrives at the end of the list (the store replaced the row).
			const moved = [...after.filter((c) => c.callsign !== 'KD4VVC-9'), after.find((c) => c.callsign === 'KD4VVC-9')!];
			expect(ids(groupRoster(moved, opts()))).toEqual(ids(groupRoster(before, opts())));
		});

		it('the clock ticking (ages growing, under 20 min) never reorders a section', () => {
			const list = base();
			expect(ids(groupRoster(list, opts({ now: NOW + 12 * MIN })))).toEqual(ids(groupRoster(list, opts())));
		});

		it('a status change moves the row to its new section, in its alphabetical place', () => {
			const list = base();
			const changed = list.map((c) => (c.callsign === 'W4CMD' ? { ...c, status: 'onscene' as const } : c));
			expect(shape(list).working).toEqual(['AB1C', 'KD4VVC-9', 'N4MED']);
			expect(shape(changed)).toEqual({
				available: ['AA4AV'],
				working: ['AB1C', 'KD4VVC-9', 'N4MED', 'W4CMD']
			});
		});

		it('a change between working states keeps the row where it is', () => {
			const list = base();
			const changed = list.map((c) => (c.callsign === 'AB1C' ? { ...c, status: 'onscene' as const } : c));
			expect(ids(groupRoster(changed, opts()))).toEqual(ids(groupRoster(list, opts())));
		});

		it('a stale station heard again leaves Needs attention for its status section', () => {
			const stale = base().map((c) => (c.callsign === 'N4MED' ? { ...c, lastHeard: ago(25 * MIN) } : c));
			expect(shape(stale).attention).toEqual(['N4MED']);
			const heard = stale.map((c) => (c.callsign === 'N4MED' ? { ...c, lastHeard: ago(0) } : c));
			expect(shape(heard).attention).toBeUndefined();
			expect(shape(heard).working).toContain('N4MED');
		});
	});
});

describe('groupTone', () => {
	it('red only when the section holds a Missing, emergency or overdue row', () => {
		expect(groupTone([ci('A', { status: 'missing' })], NOW)).toBe('alert');
		expect(groupTone([ci('A', { traffic: 'emergency' })], NOW)).toBe('alert');
		expect(groupTone([ci('A', { lastHeard: ago(31 * MIN) })], NOW)).toBe('alert');
		expect(groupTone([ci('A', { lastHeard: ago(21 * MIN) })], NOW)).toBe('caution');
		expect(groupTone([ci('A', { missedRollCalls: 2 })], NOW)).toBe('caution');
		expect(groupTone([], NOW)).toBe('neutral');
	});
});

describe('readGroupOpen / writeGroupOpen', () => {
	function mem(init: Record<string, string> = {}) {
		const m = new Map(Object.entries(init));
		return {
			getItem: (k: string) => m.get(k) ?? null,
			setItem: (k: string, v: string) => { m.set(k, v); },
			dump: () => Object.fromEntries(m)
		};
	}

	it('defaults to the section default with no storage or nothing stored', () => {
		expect(readGroupOpen('out', null)).toBe(false);
		expect(readGroupOpen('out', mem())).toBe(false);
		expect(readGroupOpen('available', mem())).toBe(true);
	});

	it('remembers an opened Checked out section', () => {
		const s = mem();
		writeGroupOpen('out', true, s);
		expect(readGroupOpen('out', s)).toBe(true);
		writeGroupOpen('out', false, s);
		expect(readGroupOpen('out', s)).toBe(false);
		expect(Object.keys(s.dump())).toEqual([GROUP_OPEN_STORAGE_KEY]);
	});

	it('ignores junk in storage and storage that throws', () => {
		expect(readGroupOpen('out', mem({ [GROUP_OPEN_STORAGE_KEY]: '{not json' }))).toBe(false);
		expect(readGroupOpen('out', mem({ [GROUP_OPEN_STORAGE_KEY]: '{"out":"yes"}' }))).toBe(false);
		const throwing = { getItem: () => { throw new Error('denied'); }, setItem: () => { throw new Error('denied'); } };
		expect(readGroupOpen('out', throwing)).toBe(false);
		expect(() => writeGroupOpen('out', true, throwing)).not.toThrow();
	});
});
