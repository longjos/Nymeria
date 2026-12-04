import { describe, it, expect } from 'vitest';
import type { NetCheckIn, NetMission } from './types';
import {
	rowEdge,
	rowWhy,
	splitRollCall,
	missionLine,
	rowMenuItems,
	toggleRowOpen,
	isRowOpen,
	phoneRoleRedundant,
	placeMenu,
	categoryTag,
	sourceLine,
	rovingIndex,
	type RowOpen
} from './rosterRow';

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

describe('rowEdge', () => {
	it.each([
		['available, fresh', {}, false, { tone: 'status', colorVar: '--status-available', tint: false }],
		['on scene', { status: 'onscene' }, false, { tone: 'status', colorVar: '--status-onscene', tint: false }],
		['standing by', { status: 'brb' }, false, { tone: 'status', colorVar: '--status-brb', tint: false }],
		['missing', { status: 'missing' }, false, { tone: 'alert', colorVar: '--color-error', tint: false }],
		['emergency traffic tints the row', { traffic: 'emergency' }, false, { tone: 'alert', colorVar: '--color-error', tint: true }],
		['overdue (31 min)', { lastHeard: ago(31 * MIN) }, false, { tone: 'alert', colorVar: '--color-error', tint: false }],
		['stale (21 min) is caution, not red', { lastHeard: ago(21 * MIN) }, false, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['two missed roll calls is caution', { missedRollCalls: 2 }, false, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['one missed roll call is caution, matching its why line', { missedRollCalls: 1 }, false, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['inside an NWS warning is caution', {}, true, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['priority traffic keeps the status edge', { traffic: 'priority' }, false, { tone: 'status', colorVar: '--status-available', tint: false }],
		['checked out is neutral even when old', { status: 'released', lastHeard: ago(90 * MIN) }, false, { tone: 'status', colorVar: '--status-released', tint: false }]
	] as const)('%s', (_n, over, wx, want) => {
		expect(rowEdge(ci('X', over as Partial<NetCheckIn>), NOW, wx)).toEqual(want);
	});

	it.each([
		['awaiting a roll call answer is amber, never red', {}, { tone: 'caution', colorVar: '--color-warning', tint: false }],
		['awaiting does not soften an alert', { status: 'missing' }, { tone: 'alert', colorVar: '--color-error', tint: false }],
		['a checked-out row ignores the roll call', { status: 'released' }, { tone: 'status', colorVar: '--status-released', tint: false }]
	] as const)('%s', (_n, over, want) => {
		expect(rowEdge(ci('X', over as Partial<NetCheckIn>), NOW, false, true)).toEqual(want);
	});
});

describe('rowWhy', () => {
	it('is null for a healthy row', () => {
		expect(rowWhy(ci('OK'), NOW, false)).toBeNull();
		expect(rowWhy(ci('OK', { traffic: 'priority', status: 'onscene', lastHeard: ago(12 * MIN) }), NOW, false)).toBeNull();
	});

	it('names every reason, most urgent first, with no position for a missing station', () => {
		const w = rowWhy(ci('LOST', { status: 'missing', lastHeard: ago(47 * MIN), missedRollCalls: 2 }), NOW, false)!;
		expect(w.tone).toBe('alert');
		expect(w.text).toBe('Not heard for 47m · missed 2 roll calls · no position');
		expect(w.action).toBe('responded');
	});

	it('a missing station with nothing else on it still says why', () => {
		const w = rowWhy(ci('LOST', { status: 'missing', lat: 35, lon: -82 }), NOW, false)!;
		expect(w.text).toBe('Marked missing');
		expect(w.action).toBe('map');
	});

	it('emergency traffic', () => {
		const w = rowWhy(ci('E', { traffic: 'emergency', lat: 1, lon: 2 }), NOW, false)!;
		expect(w).toMatchObject({ tone: 'alert', text: 'Emergency traffic', action: 'map' });
	});

	it('stale is caution and has no resolving button without a position', () => {
		expect(rowWhy(ci('S', { lastHeard: ago(23 * MIN) }), NOW, false)).toMatchObject({ tone: 'caution', text: 'Not heard for 23m', action: null });
	});

	it('one missed roll call shows, in caution, with Responded', () => {
		expect(rowWhy(ci('R', { missedRollCalls: 1 }), NOW, false)).toMatchObject({ tone: 'caution', text: 'Missed 1 roll call', action: 'responded', rollCall: 'missed' });
	});

	it('awaiting a roll call answer is amber, with Responded', () => {
		expect(rowWhy(ci('A'), NOW, false, true)).toMatchObject({ tone: 'caution', text: 'Roll call: awaiting', action: 'responded', rollCall: 'awaiting' });
	});

	it('awaiting folds in an earlier miss and comes after other reasons', () => {
		expect(rowWhy(ci('A', { missedRollCalls: 1 }), NOW, false, true)!.text).toBe('Roll call: awaiting, missed 1 before');
		const stale = rowWhy(ci('S', { lastHeard: ago(23 * MIN) }), NOW, false, true)!;
		expect(stale).toMatchObject({ tone: 'caution', text: 'Not heard for 23m · roll call: awaiting', action: 'responded', rollCall: 'awaiting' });
	});

	it('the wait stays amber on a red row; the alert reasons stay red', () => {
		const w = rowWhy(ci('LOST', { status: 'missing', lastHeard: ago(47 * MIN), missedRollCalls: 2 }), NOW, false, true)!;
		expect(w.tone).toBe('alert');
		expect(w.segments).toEqual([
			{ text: 'Not heard for 47m', tone: 'alert' },
			{ text: 'no position', tone: 'alert' },
			{ text: 'roll call: awaiting, missed 2 before', tone: 'caution' }
		]);
	});

	it('a station marked missing by hand keeps its red reason while awaited', () => {
		const w = rowWhy(ci('M', { status: 'missing', lat: 1, lon: 1 }), NOW, false, true)!;
		expect(w.segments).toEqual([
			{ text: 'Marked missing', tone: 'alert' },
			{ text: 'roll call: awaiting', tone: 'caution' }
		]);
		expect(w.tone).toBe('alert');
	});

	it('a station marked missing with no position keeps both while awaited', () => {
		const w = rowWhy(ci('M', { status: 'missing', missedRollCalls: 0 }), NOW, false, true)!;
		expect(w.text).toBe('Marked missing · no position · roll call: awaiting');
	});

	it('a missing station with earlier misses folds them into the wait', () => {
		const w = rowWhy(ci('M', { status: 'missing', lat: 1, lon: 1, missedRollCalls: 2 }), NOW, false, true)!;
		expect(w.text).toBe('Marked missing · roll call: awaiting, missed 2 before');
	});

	it('a missed roll call is marked as missed, not awaiting', () => {
		expect(rowWhy(ci('R', { missedRollCalls: 1 }), NOW, false)!.rollCall).toBe('missed');
	});

	it('a checked-out station is never awaited', () => {
		expect(rowWhy(ci('OUT', { status: 'released' }), NOW, false, true)).toBeNull();
	});

	it('weather', () => {
		expect(rowWhy(ci('W', { lat: 1, lon: 1 }), NOW, true)).toMatchObject({ tone: 'caution', text: 'Inside an NWS warning', action: 'map' });
	});

	it('hours read as hours', () => {
		expect(rowWhy(ci('H', { lastHeard: ago(95 * MIN) }), NOW, false)!.text).toBe('Not heard for 1h 35m');
	});

	it('a checked-out station never has a why line', () => {
		expect(rowWhy(ci('OUT', { status: 'released', missedRollCalls: 3, lastHeard: ago(99 * MIN) }), NOW, false)).toBeNull();
	});
});

describe('splitRollCall', () => {
	// During a roll call every row is awaited. The wait moves to a line-1 tag
	// and Responded to line 2, so an awaited row with no other reason stays
	// two lines (review §3.2 item 4) instead of growing a third. A missed
	// roll call keeps its words on the why line, and Responded is on line 2
	// too, so the button is in one place and the row stays at or under 80 px.
	it('a row that is only awaited has no why line, just the tag', () => {
		const why = rowWhy(ci('A'), NOW, false, true);
		expect(splitRollCall(why, 0)).toEqual({ tag: { text: 'Roll call', label: 'Roll call: awaiting' }, responded: 'awaiting', why: null });
	});

	it('an earlier miss shows on the tag', () => {
		const why = rowWhy(ci('A', { missedRollCalls: 2 }), NOW, false, true);
		expect(splitRollCall(why, 2)).toEqual({
			tag: { text: 'Roll call · missed 2', label: 'Roll call: awaiting, missed 2 before' },
			responded: 'awaiting',
			why: null
		});
	});

	it('other reasons keep the why line, without the wait or a button', () => {
		const why = rowWhy(ci('LOST', { status: 'missing', lastHeard: ago(47 * MIN), missedRollCalls: 2 }), NOW, false, true);
		const out = splitRollCall(why, 2);
		expect(out.tag).toEqual({ text: 'Roll call · missed 2', label: 'Roll call: awaiting, missed 2 before' });
		expect(out.responded).toBe('awaiting');
		expect(out.why).toEqual({
			tone: 'alert',
			text: 'Not heard for 47m · no position',
			action: null,
			segments: [
				{ text: 'Not heard for 47m', tone: 'alert' },
				{ text: 'no position', tone: 'alert' }
			]
		});
	});

	it('the remaining first reason is capitalised again', () => {
		const why = rowWhy(ci('S', { lastHeard: ago(23 * MIN) }), NOW, false, true);
		expect(splitRollCall(why, 0).why).toMatchObject({ tone: 'caution', text: 'Not heard for 23m', action: null });
	});

	it('a missed roll call keeps its words; Responded moves to line 2', () => {
		const missed = rowWhy(ci('R', { missedRollCalls: 1 }), NOW, false)!;
		expect(splitRollCall(missed, 1)).toEqual({ tag: null, responded: 'missed', why: { ...missed, action: null } });
	});

	it('leaves a row with no roll-call reason alone', () => {
		const stale = rowWhy(ci('S', { lastHeard: ago(23 * MIN), lat: 1, lon: 1 }), NOW, false);
		expect(splitRollCall(stale, 0)).toEqual({ tag: null, responded: null, why: stale });
		expect(splitRollCall(null, 0)).toEqual({ tag: null, responded: null, why: null });
	});
});

describe('missionLine', () => {
	const ms = new Map<string, NetMission>([
		['m1', { id: 'm1', title: 'Rider down at Rest Stop 3', priority: 'emergency' } as NetMission],
		['m2', { id: 'm2', title: 'Water resupply', priority: 'routine' } as NetMission]
	]);
	it.each([
		[[], null],
		[['gone'], null],
		// `id` is the mission the text opens (M21).
		[['m1'], { id: 'm1', title: 'Rider down at Rest Stop 3', more: 0 }],
		[['m1', 'm2'], { id: 'm1', title: 'Rider down at Rest Stop 3', more: 1 }],
		[['gone', 'm2'], { id: 'm2', title: 'Water resupply', more: 0 }]
	] as const)('%j', (ids, want) => {
		expect(missionLine(ids as unknown as string[], ms)).toEqual(want);
	});
});

describe('rowMenuItems', () => {
	const ids = (items: ReturnType<typeof rowMenuItems>) => items.map((i) => i.id);

	it('a voice station with a position: everything, check out last and dangerous', () => {
		const items = rowMenuItems(ci('V', { lat: 1, lon: 2 }), { pinned: false });
		expect(ids(items)).toEqual(['assign', 'traffic', 'category', 'devices', 'pin', 'map', 'place', 'checkout']);
		expect(items.at(-1)).toMatchObject({ label: 'Check out', danger: true, separatorBefore: true });
		expect(items.find((i) => i.id === 'pin')!.label).toBe('Pin to strip');
	});

	it('an APRS station with a position cannot be placed by hand', () => {
		expect(ids(rowMenuItems(ci('A', { source: 'aprs', lat: 1, lon: 2 }), { pinned: true }))).toEqual(
			['assign', 'traffic', 'category', 'devices', 'pin', 'map', 'checkout']
		);
	});

	it('no position: no Show on map, but Set position', () => {
		const items = rowMenuItems(ci('N', { source: 'aprs' }), { pinned: true });
		expect(ids(items)).toEqual(['assign', 'traffic', 'category', 'devices', 'pin', 'place', 'checkout']);
		expect(items.find((i) => i.id === 'pin')!.label).toBe('Unpin from strip');
	});

	it('one name per action, sentence case', () => {
		for (const i of rowMenuItems(ci('V', { lat: 1, lon: 2 }), { pinned: false })) {
			expect(i.label[0]).toBe(i.label[0].toUpperCase());
			expect(i.label.slice(1)).toBe(i.label.slice(1).replace(/[A-Z]{2,}/g, ''));
		}
	});
});

describe('toggleRowOpen', () => {
	it('opens, switches section, switches row and closes', () => {
		let s: RowOpen | null = null;
		s = toggleRowOpen(s, 'a', 'details');
		expect(s).toEqual({ id: 'a', section: 'details' });
		s = toggleRowOpen(s, 'a', 'note');
		expect(s).toEqual({ id: 'a', section: 'note' });
		// The same editor again goes back to the details, not shut.
		s = toggleRowOpen(s, 'a', 'note');
		expect(s).toEqual({ id: 'a', section: 'details' });
		s = toggleRowOpen(s, 'b', 'assign');
		expect(s).toEqual({ id: 'b', section: 'assign' });
		// Details on an open row closes it.
		s = toggleRowOpen(s, 'b', 'details');
		expect(s).toEqual({ id: 'b', section: 'details' });
		s = toggleRowOpen(s, 'b', 'details');
		expect(s).toBeNull();
	});

	it('isRowOpen', () => {
		expect(isRowOpen(null, 'a')).toBe(false);
		expect(isRowOpen({ id: 'a', section: 'devices' }, 'a')).toBe(true);
		expect(isRowOpen({ id: 'a', section: 'devices' }, 'a', 'devices')).toBe(true);
		expect(isRowOpen({ id: 'a', section: 'devices' }, 'a', 'note')).toBe(false);
	});
});

describe('phoneRoleRedundant', () => {
	it.each([
		['SAG 1', 'SAG 1', true],
		['sag 1', ' SAG 1 ', true],
		['SAG 1', 'Medic 1', false],
		['SAG 1', '', false]
	])('%s vs %s', (role, tac, want) => {
		expect(phoneRoleRedundant(role, tac)).toBe(want);
	});
});

describe('placeMenu', () => {
	const vp = { width: 1440, height: 900 };
	it('opens below, right-aligned to the trigger', () => {
		expect(placeMenu({ top: 100, bottom: 132, left: 1300, right: 1332 }, { width: 200, height: 280 }, vp)).toEqual({ top: 136, left: 1132, above: false });
	});
	it('flips above only when the real menu does not fit below', () => {
		// 200 px free below, a 140 px menu still opens below (the old rule flipped under 260).
		expect(placeMenu({ top: 668, bottom: 700, left: 1300, right: 1332 }, { width: 200, height: 140 }, vp).above).toBe(false);
		const p = placeMenu({ top: 668, bottom: 700, left: 1300, right: 1332 }, { width: 200, height: 280 }, vp);
		expect(p).toEqual({ top: 384, left: 1132, above: true });
	});
	it('left-aligns when asked, and stays inside the viewport', () => {
		expect(placeMenu({ top: 100, bottom: 132, left: 2, right: 120 }, { width: 200, height: 100 }, vp, 'left')).toEqual({ top: 136, left: 8, above: false });
		expect(placeMenu({ top: 100, bottom: 132, left: 1400, right: 1440 }, { width: 200, height: 100 }, vp, 'left').left).toBe(1232);
	});
	it('when it fits neither way it goes where there is more room, clamped', () => {
		const p = placeMenu({ top: 300, bottom: 332, left: 10, right: 40 }, { width: 200, height: 800 }, vp);
		expect(p.above).toBe(false);
		expect(p.top).toBe(92);
	});
});

describe('categoryTag', () => {
	it('none for General or empty, the short tag otherwise', () => {
		expect(categoryTag('general')).toBeNull();
		expect(categoryTag('' as never)).toBeNull();
		expect(categoryTag('medical')).toEqual({ short: 'MED', label: 'Medical' });
	});
});

describe('sourceLine', () => {
	it.each([
		[{ source: 'voice' }, 'Voice check-in · no position'],
		[{ source: 'voice', lat: 1, lon: 2 }, 'Voice check-in · position set by NCS'],
		[{ source: 'aprs', lat: 1, lon: 2 }, 'APRS · position from beacons'],
		[{ source: 'aprs' }, 'APRS · no position yet']
	] as const)('%j', (over, want) => {
		expect(sourceLine(ci('S', over as Partial<NetCheckIn>))).toBe(want);
	});
});

describe('rovingIndex', () => {
	it.each([
		['ArrowRight', 0, 4, 1],
		['ArrowRight', 3, 4, 0],
		['ArrowLeft', 0, 4, 3],
		['Home', 2, 4, 0],
		['End', 0, 4, 3],
		['ArrowDown', 1, 4, null],
		['a', 1, 4, null]
	])('%s from %i of %i', (key, cur, n, want) => {
		expect(rovingIndex(key, cur, n)).toBe(want);
	});
});
