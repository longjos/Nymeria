import { describe, it, expect } from 'vitest';
import type { NetCheckIn, NetMission } from './types';
import {
	PICKER_SECTIONS, pickerSectionOf, holdPickerSections, pickerSections, pickerOrder, openMissionCounts,
	missionCountLabel, sagLegLabels, ACTIVE_SAG_LEG_STATUSES, type PickerSectionId
} from './stationPicker';
import type { SAGLeg, SAGRequest } from './types';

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
function mission(id: string, status: NetMission['status'] = 'open'): NetMission {
	return {
		id, netId: 'n1', title: id, description: '', status, priority: 'routine', location: '',
		createdAt: ago(10 * MIN), createdBy: 'NCS'
	} as NetMission;
}
const NONE = new Set<string>();
const base = { now: NOW, leadTactical: false, warningIds: NONE };
/** {section: [callsigns…]} for compact assertions. */
function shape(list: NetCheckIn[], o: Parameters<typeof pickerSections>[1] = base) {
	return Object.fromEntries(pickerSections(list, o).map((s) => [s.id, s.rows.map((r) => r.ci.callsign)]));
}

describe('PICKER_SECTIONS', () => {
	it('leads with who is free and ends with who needs attention', () => {
		expect(PICKER_SECTIONS.map((s) => [s.id, s.label])).toEqual([
			['available', 'Available'],
			['working', 'Working'],
			['standby', 'Standing by'],
			['attention', 'Needs attention']
		]);
	});
});

describe('pickerSectionOf', () => {
	const cases: Array<[string, Partial<NetCheckIn>, boolean, PickerSectionId | null]> = [
		['available', {}, false, 'available'],
		['assigned', { status: 'assigned' }, false, 'working'],
		['en route', { status: 'enroute' }, false, 'working'],
		['on scene', { status: 'onscene' }, false, 'working'],
		['standing by', { status: 'brb' }, false, 'standby'],
		['missing', { status: 'missing' }, false, 'attention'],
		['emergency traffic', { traffic: 'emergency' }, false, 'attention'],
		['stale (25 min)', { lastHeard: ago(25 * MIN) }, false, 'attention'],
		['inside an NWS warning', {}, true, 'attention'],
		['checked out is never offered', { status: 'released' }, false, null]
	];
	it.each(cases)('%s', (_name, over, warn, want) => {
		expect(pickerSectionOf(ci('X', over), NOW, warn)).toBe(want);
	});
});

describe('pickerSections', () => {
	it('puts Available first, alphabetical (numbers in numeric order)', () => {
		const list = [
			ci('W4ENR', { status: 'enroute' }),
			ci('KM4MIS', { status: 'missing' }),
			ci('N4ZED'),
			ci('W4BRB', { status: 'brb' }),
			ci('AB4CD'),
			ci('K4ASG', { status: 'assigned' }),
			ci('KK4OUT', { status: 'released' })
		];
		expect(shape(list)).toEqual({
			available: ['AB4CD', 'N4ZED'],
			working: ['K4ASG', 'W4ENR'],
			standby: ['W4BRB'],
			attention: ['KM4MIS']
		});
		expect(pickerSections(list, base).map((s) => s.id)).toEqual(['available', 'working', 'standby', 'attention']);
	});

	it('leaves out empty sections', () => {
		expect(pickerSections([ci('AB4CD'), ci('W4BRB', { status: 'brb' })], base).map((s) => s.id)).toEqual([
			'available',
			'standby'
		]);
	});

	it('leads with and sorts by the tactical call in a ride net', () => {
		const list = [
			ci('W4ABC', { tacticalCall: 'SAG 10' }),
			ci('K4XYZ', { tacticalCall: 'SAG 2' }),
			ci('AA4AAA', { tacticalCall: '' })
		];
		const ride = pickerSections(list, { ...base, leadTactical: true });
		expect(ride[0].rows.map((r) => r.ci.callsign)).toEqual(['AA4AAA', 'K4XYZ', 'W4ABC']);
		expect(ride[0].rows.map((r) => r.identity.primary)).toEqual(['AA4AAA', 'SAG 2', 'SAG 10']);
		const general = pickerSections(list, base);
		expect(general[0].rows.map((r) => r.identity.primary)).toEqual(['AA4AAA', 'K4XYZ', 'W4ABC']);
	});

	it('carries the open mission count per station', () => {
		const a = ci('AB4CD', { status: 'assigned', missionIds: ['m1', 'm2'] });
		const b = ci('N4ZED');
		const counts = new Map([[a.id, 2]]);
		const rows = pickerSections([a, b], { ...base, missionCounts: counts }).flatMap((s) => s.rows);
		expect(rows.map((r) => [r.ci.callsign, r.missions])).toEqual([
			['N4ZED', 0],
			['AB4CD', 2]
		]);
	});

	it('marks rows that need attention as dimmed, but keeps them pickable', () => {
		const rows = pickerSections([ci('KM4MIS', { status: 'missing' }), ci('AB4CD')], base).flatMap((s) => s.rows);
		expect(rows.map((r) => [r.ci.callsign, r.dimmed])).toEqual([
			['AB4CD', false],
			['KM4MIS', true]
		]);
	});

	it('counts only other missions for stations already on the one being picked for', () => {
		// AB4CD is on this mission and one more; N4ZED is on one other.
		const a = ci('AB4CD', { status: 'assigned', missionIds: ['m1', 'm2'] });
		const b = ci('N4ZED', { status: 'assigned', missionIds: ['m2'] });
		const counts = new Map([[a.id, 2], [b.id, 1]]);
		const rows = pickerSections([a, b], { ...base, missionCounts: counts, onMission: new Set([a.id]) }).flatMap((s) => s.rows);
		expect(rows.map((r) => [r.ci.callsign, r.missions])).toEqual([
			['AB4CD', 1],
			['N4ZED', 1]
		]);
	});

	it('keeps a row in its held section while the picker is open', () => {
		// Picking AB4CD makes it Assigned; it stays under Available (now
		// checked) so the next row is where the NCS left it.
		const a = ci('AB4CD');
		const b = ci('N4ZED');
		const held = holdPickerSections([a, b], base);
		const after = { ...a, status: 'assigned' as const, missionIds: ['m1'] };
		expect(shape([after, b], { ...base, held })).toEqual({ available: ['AB4CD', 'N4ZED'] });
		// Without the hold it moves to Working.
		expect(shape([after, b])).toEqual({ available: ['N4ZED'], working: ['AB4CD'] });
	});

	it('lets a held row move to Needs attention (Missing, stale, in a warning)', () => {
		// The hold is against the picker's own picks, not against trouble.
		const a = ci('AB4CD');
		const b = ci('N4ZED');
		const c = ci('W4WX');
		const held = holdPickerSections([a, b, c], base);
		const missing = { ...a, status: 'missing' as const };
		expect(shape([missing, b, c], { ...base, held, warningIds: new Set([c.id]) })).toEqual({
			available: ['N4ZED'],
			attention: ['AB4CD', 'W4WX']
		});
	});

	it('places a station that checked in after the picker opened by its live status', () => {
		const a = ci('AB4CD');
		const held = holdPickerSections([a], base);
		const late = ci('KK4NEW', { status: 'brb' });
		expect(shape([a, late], { ...base, held })).toEqual({ available: ['AB4CD'], standby: ['KK4NEW'] });
	});

	it('drops a held station once it checks out', () => {
		const a = ci('AB4CD');
		const held = holdPickerSections([a], base);
		expect(shape([{ ...a, status: 'released' }], { ...base, held })).toEqual({});
	});

	it('is stable: the same input gives the same order', () => {
		const list = [ci('B'), ci('A'), ci('C', { status: 'enroute' }), ci('A')];
		const one = pickerOrder(pickerSections(list, base)).map((c) => c.id);
		const two = pickerOrder(pickerSections([...list].reverse(), base)).map((c) => c.id);
		expect(one).toEqual(two);
	});
});

describe('pickerOrder', () => {
	it('is the rows top to bottom across sections', () => {
		const list = [ci('W4BRB', { status: 'brb' }), ci('K4ASG', { status: 'assigned' }), ci('AB4CD')];
		expect(pickerOrder(pickerSections(list, base)).map((c) => c.callsign)).toEqual(['AB4CD', 'K4ASG', 'W4BRB']);
	});
});

describe('openMissionCounts', () => {
	it('counts only missions that are still open or in progress', () => {
		const ms = [mission('m1'), mission('m2', 'active'), mission('m3', 'complete'), mission('m4', 'cancelled')];
		const a = ci('A', { missionIds: ['m1', 'm2', 'm3'] });
		const b = ci('B', { missionIds: ['m4'] });
		const c = ci('C', { missionIds: ['gone'] });
		const counts = openMissionCounts([a, b, c], ms);
		expect(counts.get(a.id)).toBe(2);
		expect(counts.has(b.id)).toBe(false);
		expect(counts.has(c.id)).toBe(false);
	});

	it('tolerates a missing missionIds', () => {
		const a = { ...ci('A'), missionIds: undefined as unknown as string[] };
		expect(openMissionCounts([a], [mission('m1')]).size).toBe(0);
	});
});

describe('missionCountLabel', () => {
	it.each([
		[0, ''],
		[1, '1 mission'],
		[2, '2 missions']
	])('%i → %j', (n, want) => {
		expect(missionCountLabel(n)).toBe(want);
	});

	it.each([
		[0, ''],
		[1, '1 other mission'],
		[3, '3 other missions']
	])('%i other → %j', (n, want) => {
		expect(missionCountLabel(n, true)).toBe(want);
	});
});

describe('sagLegLabels (M26: a SAG vehicle on a leg is not free for a mission)', () => {
	function leg(vehicleCheckInId: string, status: string): SAGLeg {
		return { id: `${vehicleCheckInId}-${status}`, vehicleCheckInId, vehicleLabel: vehicleCheckInId, slotIds: [], status, overcommitted: false, dispatchedAt: ago(MIN) };
	}
	function req(sequence: number, legs: SAGLeg[]): Pick<SAGRequest, 'sequence' | 'legs'> {
		return { sequence, legs };
	}

	it('active legs are dispatched, en route, on scene and loaded', () => {
		expect([...ACTIVE_SAG_LEG_STATUSES].sort()).toEqual(['dispatched', 'enroute', 'loaded', 'onscene']);
	});

	it('names the request a vehicle is working, by its number', () => {
		const m = sagLegLabels([req(1, [leg('sag1', 'dispatched')]), req(2, [leg('sag2', 'onscene')])]);
		expect(m.get('sag1')).toBe('On SAG request 1');
		expect(m.get('sag2')).toBe('On SAG request 2');
	});

	it('lists every request in number order when a vehicle is on more than one', () => {
		const m = sagLegLabels([req(3, [leg('sag1', 'loaded')]), req(1, [leg('sag1', 'enroute')])]);
		expect(m.get('sag1')).toBe('On SAG requests 1, 3');
	});

	it('a delivered or released leg frees the vehicle; a vehicle with none is left out', () => {
		const m = sagLegLabels([req(1, [leg('sag1', 'delivered'), leg('sag2', 'released')]), req(2, [])]);
		expect(m.size).toBe(0);
	});

	it('counts a request once for a vehicle with two legs on it', () => {
		expect(sagLegLabels([req(4, [leg('sag1', 'dispatched'), leg('sag1', 'enroute')])]).get('sag1')).toBe('On SAG request 4');
	});

	it('the picker row carries the label; other rows carry none', () => {
		const a = ci('W4SAG', { tacticalCall: 'SAG 1' });
		const b = ci('K4FREE');
		const rows = pickerSections([a, b], { ...base, sagLegs: new Map([[a.id, 'On SAG request 1']]) }).flatMap((s) => s.rows);
		expect(rows.find((r) => r.ci.id === a.id)?.sag).toBe('On SAG request 1');
		expect(rows.find((r) => r.ci.id === b.id)?.sag).toBe('');
	});
});
