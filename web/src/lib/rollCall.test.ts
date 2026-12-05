import { describe, it, expect } from 'vitest';
import type { Net, NetCheckIn } from './types';
import {
	rollCallOpen,
	isAwaiting,
	awaitingIds,
	rollCallProgress,
	rollCallProgressText,
	rollCallRestartPrompt,
	rollCallClosedText,
	rollCallStartedText,
	rollCallMetaText
} from './rollCall';

const START = '2026-12-04T15:00:00Z';
const BEFORE = '2026-12-04T14:50:00Z';
const AFTER = '2026-12-04T15:02:00Z';

let seq = 0;
function ci(callsign: string, over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id: `c${++seq}`, netId: 'n1', callsign, tacticalCall: '', operatorName: '',
		status: 'available', traffic: 'none', source: 'voice', category: 'general', location: '',
		missionIds: [], trackedStations: [], checkedInAt: BEFORE, lastHeard: BEFORE,
		missedRollCalls: 0, ...over
	};
}

const open = { rollCallStartedAt: START } as Pick<Net, 'rollCallStartedAt' | 'rollCallClosedAt'>;
const closed = { rollCallStartedAt: START, rollCallClosedAt: AFTER };

describe('rollCallOpen', () => {
	it.each([
		['no net', null, false],
		['never started', {}, false],
		['started', open, true],
		['closed', closed, false]
	])('%s', (_n, net, want) => {
		expect(rollCallOpen(net)).toBe(want);
	});
});

describe('isAwaiting', () => {
	it.each([
		['pending in an open roll call', { rollCallPending: true }, true, true],
		['answered', { rollCallPending: false, rollCallAnsweredAt: AFTER }, true, false],
		['pending but the roll call is closed (stale copy)', { rollCallPending: true }, false, false],
		['checked out', { rollCallPending: true, status: 'released' as const }, true, false],
		['missed earlier, not pending', { missedRollCalls: 1 }, true, false]
	])('%s', (_n, over, isOpen, want) => {
		expect(isAwaiting(ci('A', over), isOpen)).toBe(want);
	});
});

describe('rollCallProgress', () => {
	it('is null with no roll call open', () => {
		expect(rollCallProgress(null, [])).toBeNull();
		expect(rollCallProgress(closed, [ci('A', { rollCallPending: true })])).toBeNull();
	});

	it('counts answered of awaited, ignoring stations outside this roll call', () => {
		const list = [
			ci('A', { rollCallAnsweredAt: AFTER }),
			ci('B', { rollCallPending: true }),
			ci('C', { rollCallPending: true }),
			ci('D', { rollCallAnsweredAt: BEFORE }), // answered only an earlier roll call
			ci('E', { status: 'released', rollCallAnsweredAt: AFTER }), // left
			ci('F', { checkedInAt: AFTER }) // checked in mid roll call
		];
		expect(rollCallProgress(open, list)).toEqual({ answered: 1, total: 3, awaiting: 2, startedAt: START });
	});

	it('counts a station that checked in mid roll call and then answered', () => {
		const list = [ci('A', { rollCallPending: true }), ci('F', { checkedInAt: AFTER, rollCallAnsweredAt: AFTER })];
		expect(rollCallProgress(open, list)).toMatchObject({ answered: 1, total: 2, awaiting: 1 });
	});

	it('awaitingIds lists only the stations still awaited', () => {
		const a = ci('A', { rollCallPending: true });
		const b = ci('B', { rollCallAnsweredAt: AFTER });
		expect([...awaitingIds(open, [a, b])]).toEqual([a.id]);
		expect(awaitingIds(closed, [a, b]).size).toBe(0);
	});
});

describe('copy', () => {
	it('progress line', () => {
		expect(rollCallProgressText({ answered: 9, total: 13, awaiting: 4, startedAt: START })).toBe('Roll call: 9 of 13 answered');
		expect(rollCallProgressText({ answered: 0, total: 0, awaiting: 0, startedAt: START })).toBe('Roll call: no stations to call');
	});

	it.each([
		[4, 'Roll call still open: 9 of 13 answered. Starting a new one closes it, and the 4 stations that have not answered are recorded as missed.'],
		[1, 'Roll call still open: 12 of 13 answered. Starting a new one closes it, and the 1 station that has not answered is recorded as missed.'],
		[0, 'Roll call still open: 13 of 13 answered. Starting a new one closes it.']
	])('restart prompt with %i awaiting', (awaiting, want) => {
		expect(rollCallRestartPrompt({ answered: 13 - awaiting, total: 13, awaiting, startedAt: START })).toBe(want);
	});

	it.each([
		[{ answered: 9, total: 13, awaiting: 4, startedAt: START }, 'Roll call closed: 9 of 13 answered, 4 missed.'],
		[{ answered: 13, total: 13, awaiting: 0, startedAt: START }, 'Roll call closed: all 13 answered.']
	])('closed toast', (p, want) => {
		expect(rollCallClosedText(p)).toBe(want);
	});
});

describe('rollCallStartedText', () => {
	const t0 = Date.parse(START);
	it.each([
		[20_000, 'started just now'],
		[3 * 60_000, 'started 3m ago'],
		[45 * 60_000, 'started 45m ago'],
		[60 * 60_000, 'started 1h ago'],
		[65 * 60_000, 'started 1h 5m ago']
	])('%i ms', (ms, want) => {
		expect(rollCallStartedText(START, t0 + ms)).toBe(want);
	});
});

describe('rollCallMetaText', () => {
	const t0 = Date.parse(START);
	it('names how many are awaited', () => {
		expect(rollCallMetaText({ answered: 9, total: 13, awaiting: 4, startedAt: START }, t0 + 3 * 60_000)).toBe('4 awaiting · started 3m ago');
	});
	it('says when everyone has answered', () => {
		expect(rollCallMetaText({ answered: 13, total: 13, awaiting: 0, startedAt: START }, t0)).toBe('everyone answered · started just now');
	});
});
