import { describe, it, expect } from 'vitest';
import type { NetCheckIn, StationCategory } from './types';
import {
	NO_FILTER,
	isFiltered,
	toggleStatusFilter,
	toggleCategoryFilter,
	statusFilterFromSitBoard,
	matchesRosterFilter,
	applyRosterFilter,
	filterCount,
	filterDescription,
	categoryChips,
	showCategoryRow,
	needsUnfilterToShow,
	stationJump,
	pinnedNotesLabel,
	pinStripOrder,
	STATUS_FILTER_LABEL,
	type RosterFilter
} from './rosterChrome';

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
const f = (status: RosterFilter['status'], category: StationCategory | null = null): RosterFilter => ({ status, category });

describe('filter model', () => {
	it('starts unfiltered', () => {
		expect(isFiltered(NO_FILTER)).toBe(false);
		expect(isFiltered(f('stale'))).toBe(true);
		expect(isFiltered(f(null, 'sag'))).toBe(true);
	});

	it('a status or category toggles off when chosen again and keeps the other half', () => {
		const a = toggleStatusFilter(f(null, 'sag'), 'available');
		expect(a).toEqual(f('available', 'sag'));
		expect(toggleStatusFilter(a, 'available')).toEqual(f(null, 'sag'));
		expect(toggleStatusFilter(a, 'tasked')).toEqual(f('tasked', 'sag'));
		const b = toggleCategoryFilter(a, 'medical');
		expect(b).toEqual(f('available', 'medical'));
		expect(toggleCategoryFilter(b, 'medical')).toEqual(f('available', null));
		expect(toggleCategoryFilter(b, null)).toEqual(f('available', null));
	});

	it('maps SitBoard links onto the status filter', () => {
		expect(statusFilterFromSitBoard('missing')).toBe('attention');
		expect(statusFilterFromSitBoard('stale')).toBe('stale');
		expect(statusFilterFromSitBoard(undefined)).toBe(null);
		expect(statusFilterFromSitBoard('nonsense')).toBe(null);
	});

	it('labels every status filter in full words', () => {
		expect(STATUS_FILTER_LABEL).toEqual({ available: 'Available', tasked: 'Tasked', attention: 'Attention', stale: 'Stale' });
	});
});

describe('matchesRosterFilter', () => {
	const attention = new Set<string>();
	const quiet = ci('QUIET', { lastHeard: ago(25 * MIN), category: 'sag' });
	const missing = ci('MISS', { status: 'missing', category: 'sag' });
	const emerg = ci('EMRG', { status: 'onscene', traffic: 'emergency', category: 'medical' });
	const enroute = ci('ENR', { status: 'enroute', category: 'sag' });
	const avail = ci('AVL', { category: 'marshal' });
	const out = ci('OUT', { status: 'released', category: 'sag' });
	attention.add(quiet.id).add(missing.id).add(emerg.id);

	it.each([
		['available', avail, true],
		['available', quiet, true],
		['available', enroute, false],
		['tasked', enroute, true],
		['tasked', emerg, true],
		['tasked', avail, false],
		['attention', missing, true],
		['attention', emerg, true],
		['attention', quiet, true],
		['attention', avail, false],
		['stale', quiet, true],
		['stale', missing, false],
		['available', out, false],
		[null, out, true]
	] as const)('%s on %#', (status, station, want) => {
		expect(matchesRosterFilter(station, f(status), NOW, attention)).toBe(want);
	});

	it('ANDs the category with the status', () => {
		expect(matchesRosterFilter(quiet, f('attention', 'sag'), NOW, attention)).toBe(true);
		expect(matchesRosterFilter(emerg, f('attention', 'sag'), NOW, attention)).toBe(false);
		expect(matchesRosterFilter(avail, f(null, 'marshal'), NOW, attention)).toBe(true);
		expect(matchesRosterFilter(ci('GEN', { category: undefined as unknown as StationCategory }), f(null, 'general'), NOW, attention)).toBe(true);
	});

	it('the stale filter follows the clock', () => {
		const s = ci('S', { lastHeard: ago(9 * MIN) });
		expect([0, 12].map((m) => matchesRosterFilter(s, f('stale'), NOW + m * MIN, attention))).toEqual([false, true]);
	});

	it('applyRosterFilter keeps order and returns the list itself when unfiltered', () => {
		const list = [avail, enroute, quiet, out];
		expect(applyRosterFilter(list, NO_FILTER, NOW, attention)).toBe(list);
		expect(applyRosterFilter(list, f(null, 'sag'), NOW, attention).map((c) => c.callsign)).toEqual(['ENR', 'QUIET', 'OUT']);
	});
});

describe('filter count and description', () => {
	it('counts shown stations without checked-out rows', () => {
		const shown = [ci('A'), ci('B'), ci('C', { status: 'released' })];
		expect(filterCount(shown, 13)).toBe('2 of 13');
	});

	it('describes the filter in words for the empty state and screen readers', () => {
		expect(filterDescription(f('available'))).toBe('Available');
		expect(filterDescription(f(null, 'sag'))).toBe('SAG');
		expect(filterDescription(f('attention', 'medical'))).toBe('Attention · Medical');
		expect(filterDescription(NO_FILTER)).toBe('');
	});
});

describe('category row', () => {
	it('lists categories alphabetically by their short tag', () => {
		const counts = new Map<StationCategory, number>([['sag', 3], ['command', 1], ['fixed', 2], ['general', 2]]);
		expect(categoryChips(counts).map((c) => `${c.short} ${c.count}`)).toEqual(['CMD 1', 'FIX 2', 'GEN 2', 'SAG 3']);
		expect(categoryChips(counts)[0]).toMatchObject({ category: 'command', label: 'Command' });
	});

	it('shows only when categories tell stations apart, or a filter is on', () => {
		expect(showCategoryRow(new Map(), NO_FILTER)).toBe(false);
		expect(showCategoryRow(new Map([['general', 4]]), NO_FILTER)).toBe(false);
		expect(showCategoryRow(new Map([['sag', 4]]), NO_FILTER)).toBe(true);
		expect(showCategoryRow(new Map([['general', 3], ['sag', 1]]), NO_FILTER)).toBe(true);
		// The "N of M · Clear" control lives in this row, so a status filter shows it.
		expect(showCategoryRow(new Map([['general', 4]]), f('stale'))).toBe(true);
	});
});

describe('needsUnfilterToShow', () => {
	it('is true only when a filter hides the station', () => {
		const a = ci('A', { category: 'sag' });
		const att = new Set<string>();
		expect(needsUnfilterToShow(a, NO_FILTER, NOW, att)).toBe(false);
		expect(needsUnfilterToShow(a, f(null, 'sag'), NOW, att)).toBe(false);
		expect(needsUnfilterToShow(a, f(null, 'medical'), NOW, att)).toBe(true);
		expect(needsUnfilterToShow(a, f('tasked'), NOW, att)).toBe(true);
	});
});

describe('stationJump (M21: a station name in a mission opens its roster row)', () => {
	const att = new Set<string>();
	it.each([
		['no filter, open group', ci('A', { status: 'assigned' }), NO_FILTER, 'working', true, false, null],
		['a filter that shows it stays', ci('A', { status: 'assigned' }), f('tasked'), 'working', true, false, null],
		['a filter that hides it is cleared', ci('A', { status: 'assigned' }), f('available'), 'working', true, true, null],
		['a category filter that hides it is cleared', ci('A', { status: 'assigned', category: 'sag' }), f(null, 'medical'), 'working', true, true, null],
		['a collapsed group is opened', ci('A', { status: 'released' }), NO_FILTER, 'out', false, false, 'out'],
		['both at once', ci('A', { status: 'released', category: 'sag' }), f(null, 'medical'), 'out', false, true, 'out']
	] as const)('%s', (_n, station, filter, group, groupOpen, clearFilter, openGroup) => {
		expect(stationJump(station, filter, NOW, att, group, groupOpen)).toEqual({ clearFilter, openGroup });
	});
});

describe('pinnedNotesLabel', () => {
	it.each([
		[1, '1 pinned note'],
		[2, '2 pinned notes']
	])('%i', (n, want) => expect(pinnedNotesLabel(n)).toBe(want));
});

describe('pinStripOrder', () => {
	it('puts urgent pins first, then stale, keeping the NCS order inside each tier', () => {
		const calm1 = ci('CALM1');
		const stale = ci('STALE', { lastHeard: ago(22 * MIN) });
		const calm2 = ci('CALM2');
		const missing = ci('LOST', { status: 'missing', lastHeard: ago(2 * MIN) });
		const emerg = ci('EMRG', { traffic: 'emergency' });
		const overdue = ci('OVER', { lastHeard: ago(35 * MIN) });
		const got = pinStripOrder([calm1, stale, calm2, missing, emerg, overdue], NOW).map((c) => c.callsign);
		expect(got).toEqual(['LOST', 'EMRG', 'OVER', 'STALE', 'CALM1', 'CALM2']);
	});

	it('leaves an all-calm strip in the order it was pinned', () => {
		const list = [ci('B'), ci('A'), ci('C')];
		expect(pinStripOrder(list, NOW).map((c) => c.callsign)).toEqual(['B', 'A', 'C']);
	});

	it('does not mutate its input', () => {
		const list = [ci('A'), ci('B', { status: 'missing' })];
		pinStripOrder(list, NOW);
		expect(list.map((c) => c.callsign)).toEqual(['A', 'B']);
	});
});
