import { describe, it, expect } from 'vitest';
import {
	assignKeys,
	statusAfterAssign,
	stationRestore,
	closeUndoPlan,
	runCloseUndo,
	closeUndoMessage,
	unassignMessage,
	missionStationLabel,
	missionLandingNeighbour,
	undoBusyMessage,
	type MissionUndoOps
} from './missionActions.js';
import type { NetCheckIn, OperatorStatus, ReleasedStation } from './types.js';

function ci(id: string, status: OperatorStatus, missionIds: string[] = []): NetCheckIn {
	return { id, callsign: id.toUpperCase(), status, missionIds } as unknown as NetCheckIn;
}

function rel(checkInId: string, priorStatus: OperatorStatus, status: OperatorStatus): ReleasedStation {
	return { checkInId, callsign: checkInId.toUpperCase(), priorStatus, status };
}

describe('assignKeys', () => {
	it('keys an assignment by the mission first, then the station', () => {
		expect(assignKeys('m1', 'ci1')).toEqual(['mission:m1', 'ci1']);
	});
});

describe('statusAfterAssign', () => {
	it.each<[OperatorStatus, OperatorStatus]>([
		['available', 'assigned'],
		['assigned', 'assigned'],
		['enroute', 'enroute'],
		['onscene', 'onscene'],
		['brb', 'brb'],
		['missing', 'missing']
	])('%s → %s (the server only lifts Available)', (from, want) => {
		expect(statusAfterAssign(from)).toBe(want);
	});
});

describe('stationRestore', () => {
	it.each<[string, OperatorStatus, OperatorStatus, OperatorStatus, OperatorStatus | null]>([
		['Assigned came back Available: assigning again restores it', 'assigned', 'available', 'available', null],
		['En route came back Available: put En route back', 'enroute', 'available', 'available', 'enroute'],
		['On scene came back Available: put On scene back', 'onscene', 'available', 'available', 'onscene'],
		['Standing by kept its status: nothing to put back', 'brb', 'brb', 'brb', null],
		['Missing kept its status: nothing to put back', 'missing', 'missing', 'missing', null],
		['still on another mission, status kept: nothing to put back', 'enroute', 'enroute', 'enroute', null],
		['moved since by someone else: leave it alone', 'enroute', 'available', 'onscene', null],
		['set Missing since: leave it alone', 'onscene', 'available', 'missing', null]
	])('%s', (_name, prior, left, now, want) => {
		expect(stationRestore(prior, left, now)).toBe(want);
	});
});

describe('closeUndoPlan', () => {
	it('reopens to the prior status, reassigns everyone and restores working statuses', () => {
		const roster = [ci('a', 'available'), ci('b', 'available'), ci('c', 'brb')];
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'assigned', 'available'), rel('b', 'onscene', 'available'), rel('c', 'brb', 'brb')], roster);
		expect(plan).toEqual({
			missionId: 'm1',
			status: 'active',
			assign: ['a', 'b', 'c'],
			restore: [{ checkInId: 'b', status: 'onscene' }],
			settle: null,
			gone: []
		});
	});

	it('leaves out a station checked out or removed since, and names it', () => {
		const roster = [ci('a', 'released'), ci('b', 'available')];
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'enroute', 'available'), rel('b', 'enroute', 'available'), rel('z', 'assigned', 'available')], roster);
		expect(plan.assign).toEqual(['b']);
		expect(plan.restore).toEqual([{ checkInId: 'b', status: 'enroute' }]);
		expect(plan.gone).toEqual(['A', 'Z']);
	});

	it('an Open mission with stations goes back to Open after the reassign starts it', () => {
		const plan = closeUndoPlan('m1', 'open', [rel('a', 'brb', 'brb')], [ci('a', 'brb')]);
		expect(plan.settle).toBe('open');
	});

	it.each([
		['In progress with stations: the reassign settles it', 'active', [rel('a', 'enroute', 'available')], [ci('a', 'available')], null],
		['In progress with nobody on it: set back to In progress last', 'active', [], [], 'active'],
		['In progress whose only station checked out since', 'active', [rel('a', 'enroute', 'available')], [ci('a', 'released')], 'active'],
		['Open with stations: set back to Open last', 'open', [rel('a', 'brb', 'brb')], [ci('a', 'brb')], 'open'],
		['Open with nobody on it: the reopen settles it', 'open', [], [], null]
	] as const)('settle: %s', (_name, prior, released, roster, want) => {
		expect(closeUndoPlan('m1', prior, [...released], [...roster]).settle).toBe(want);
	});

	it('an Open mission with nobody on it just reopens', () => {
		const plan = closeUndoPlan('m1', 'open', [], []);
		expect(plan).toEqual({ missionId: 'm1', status: 'open', assign: [], restore: [], settle: null, gone: [] });
	});
});

/** Fake API that records calls in order and can fail chosen ones. */
function fakeOps(fail: Set<string> = new Set()) {
	const calls: string[] = [];
	const step = (name: string) => {
		calls.push(name);
		if (fail.has(name)) return Promise.reject(new Error(`${name} failed`));
		return Promise.resolve();
	};
	const ops: MissionUndoOps = {
		setMissionStatus: (s) => step(`status:${s}`),
		assign: (id) => step(`assign:${id}`),
		setStationStatus: (id, s) => step(`station:${id}:${s}`)
	};
	return { ops, calls };
}

describe('runCloseUndo', () => {
	it('reopens first, then each station is assigned before its status is restored', async () => {
		const { ops, calls } = fakeOps();
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'enroute', 'available'), rel('b', 'assigned', 'available')], [ci('a', 'available'), ci('b', 'available')]);
		const res = await runCloseUndo(plan, ops);
		expect(calls).toEqual(['status:active', 'assign:a', 'station:a:enroute', 'assign:b']);
		expect(res).toEqual({ restored: 2, failed: [] });
	});

	it('settles an Open mission back to Open last', async () => {
		const { ops, calls } = fakeOps();
		await runCloseUndo(closeUndoPlan('m1', 'open', [rel('a', 'brb', 'brb')], [ci('a', 'brb')]), ops);
		expect(calls).toEqual(['status:open', 'assign:a', 'status:open']);
	});

	it('settles an In progress mission with nobody on it back to In progress', async () => {
		const { ops, calls } = fakeOps();
		await runCloseUndo(closeUndoPlan('m1', 'active', [], []), ops);
		expect(calls).toEqual(['status:active', 'status:active']);
	});

	it('throws when the reopen fails, before touching any station', async () => {
		const { ops, calls } = fakeOps(new Set(['status:active']));
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'assigned', 'available')], [ci('a', 'available')]);
		await expect(runCloseUndo(plan, ops)).rejects.toThrow('status:active failed');
		expect(calls).toEqual(['status:active']);
	});

	it('keeps going past a station that fails and reports it', async () => {
		const { ops, calls } = fakeOps(new Set(['assign:a']));
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'enroute', 'available'), rel('b', 'assigned', 'available')], [ci('a', 'available'), ci('b', 'available')]);
		const res = await runCloseUndo(plan, ops);
		// No status restore for a station that never got back on.
		expect(calls).toEqual(['status:active', 'assign:a', 'assign:b']);
		expect(res).toEqual({ restored: 1, failed: ['a'] });
	});

	it('a failed status restore still counts the station as back on, but reports it', async () => {
		const { ops } = fakeOps(new Set(['station:a:enroute']));
		const plan = closeUndoPlan('m1', 'active', [rel('a', 'enroute', 'available')], [ci('a', 'available')]);
		expect(await runCloseUndo(plan, ops)).toEqual({ restored: 1, failed: ['a'] });
	});
});

describe('closeUndoMessage', () => {
	it.each([
		['nobody to put back', 0, 0, 0, 'Reopened: Rider down'],
		['one station', 1, 0, 0, 'Reopened: Rider down · 1 station back on it'],
		['three stations', 3, 0, 0, 'Reopened: Rider down · 3 stations back on it'],
		['a station failed', 2, 1, 0, "Reopened: Rider down · 2 stations back on it · couldn't put back 1"],
		['a station checked out since', 0, 0, 1, 'Reopened: Rider down · 1 station checked out since'],
		['mixed', 1, 2, 1, "Reopened: Rider down · 1 station back on it · couldn't put back 2 · 1 station checked out since"]
	])('%s', (_name, restored, failed, gone, want) => {
		expect(closeUndoMessage('Rider down', restored, failed, gone)).toBe(want);
	});
});

describe('unassignMessage', () => {
	it('names the station and the mission', () => {
		expect(unassignMessage('N4MED (Medic 1)', 'Rider down')).toBe('N4MED (Medic 1) unassigned from Rider down.');
	});
});

describe('missionStationLabel', () => {
	it.each([
		['no tactical call', { callsign: 'N4MED' }, false, 'N4MED'],
		['no tactical call, ride net', { callsign: 'N4MED', tacticalCall: '' }, true, 'N4MED'],
		['general net: callsign leads', { callsign: 'W4ABC-7', tacticalCall: 'SAG 2' }, false, 'W4ABC-7 (SAG 2)'],
		['ride net: tactical call leads', { callsign: 'W4ABC-7', tacticalCall: 'SAG 2' }, true, 'SAG 2 (W4ABC-7)']
	])('%s', (_name, who, lead, want) => {
		expect(missionStationLabel(who, lead)).toBe(want);
	});
});

describe('missionLandingNeighbour', () => {
	const m = (id: string, status: string) => ({ id, status });
	it.each([
		['the next open card', [m('a', 'active'), m('b', 'open'), m('c', 'active')], 'b', 'c'],
		['skips closed cards after it', [m('a', 'active'), m('b', 'active'), m('c', 'complete'), m('d', 'open')], 'b', 'd'],
		['the open card before it when none follow', [m('a', 'open'), m('b', 'active'), m('c', 'cancelled')], 'b', 'a'],
		['any neighbour when nothing is open', [m('a', 'complete'), m('b', 'active'), m('c', 'cancelled')], 'b', 'c'],
		['the card before when it is last', [m('a', 'complete'), m('b', 'active')], 'b', 'a'],
		['nobody when it is alone', [m('b', 'active')], 'b', null],
		['nobody when it is not in the list', [m('a', 'open')], 'z', null]
	])('%s', (_name, order, id, want) => {
		expect(missionLandingNeighbour(order, id)).toBe(want);
	});
});

describe('undoBusyMessage', () => {
	it('names the row and says to try again', () => {
		expect(undoBusyMessage('Rider down')).toBe("Couldn't undo: Rider down is busy. Try again.");
	});
});
