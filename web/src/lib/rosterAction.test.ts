import { describe, it, expect, vi } from 'vitest';
import { createRosterAction, actionErrorMessage, missionKey, missionIdFromKey, type RosterActionHost } from './rosterAction.js';

/** A host that records every call, with a real busy set. */
function fakeHost() {
	const busy = new Set<string>();
	const log: string[] = [];
	const host: RosterActionHost = {
		isBusy: (k) => busy.has(k),
		setBusy: (k, on) => {
			log.push(`busy:${k}:${on}`);
			if (on) busy.add(k);
			else busy.delete(k);
		},
		notify: (msg, kind, duration) => log.push(`toast:${kind}:${msg}${duration ? `:${duration}` : ''}`),
		flash: (k) => log.push(`flash:${k}`),
		announce: (msg) => log.push(`announce:${msg}`)
	};
	return { host, busy, log };
}

class FakeApiError extends Error {
	status = 403;
}

describe('actionErrorMessage', () => {
	it.each([
		['an Error uses its message', new Error('network down'), "Couldn't change N4MED's status: network down"],
		['an API error uses the server text', new FakeApiError('insufficient permissions'), "Couldn't change N4MED's status: insufficient permissions"],
		['a fetch TypeError reads as a connection problem', new TypeError('Failed to fetch'), "Couldn't change N4MED's status: check the connection"],
		['a non-Error falls back', 'boom', "Couldn't change N4MED's status: try again"],
		['an empty message falls back', new Error(''), "Couldn't change N4MED's status: try again"]
	])('%s', (_name, err, want) => {
		expect(actionErrorMessage("change N4MED's status", err)).toBe(want);
	});
});

describe('createRosterAction', () => {
	it('marks the key busy only while the request runs, then flashes and announces', async () => {
		const { host, busy, log } = fakeHost();
		const act = createRosterAction(host);
		let busyDuringRun = false;
		const res = await act({
			key: 'ci1',
			what: "change N4MED's status",
			okAnnounce: 'N4MED: On scene',
			run: async () => {
				busyDuringRun = busy.has('ci1');
				return 42;
			}
		});
		expect(res).toEqual({ status: 'ok', value: 42 });
		expect(busyDuringRun).toBe(true);
		expect(busy.has('ci1')).toBe(false);
		expect(log).toEqual(['busy:ci1:true', 'busy:ci1:false', 'flash:ci1', 'announce:N4MED: On scene']);
	});

	it('shows a success toast when one is asked for', async () => {
		const { host, log } = fakeHost();
		const act = createRosterAction(host);
		await act({ key: 'ci1', what: 'pin N4MED', ok: 'N4MED pinned', run: async () => undefined });
		expect(log).toContain('toast:success:N4MED pinned');
	});

	it('does not flash when told not to', async () => {
		const { host, log } = fakeHost();
		const act = createRosterAction(host);
		await act({ key: 'pins', what: 'reorder the pinned stations', flash: false, run: async () => undefined });
		expect(log.some((l) => l.startsWith('flash:'))).toBe(false);
	});

	it('on failure reverts, shows an error toast, never flashes, and frees the key', async () => {
		const { host, busy, log } = fakeHost();
		const act = createRosterAction(host);
		const revert = vi.fn();
		const err = new Error('API error: 502');
		const res = await act({
			key: 'ci1',
			what: "change N4MED's status",
			revert,
			run: async () => {
				throw err;
			}
		});
		expect(res).toEqual({ status: 'failed', error: err });
		expect(revert).toHaveBeenCalledOnce();
		expect(busy.has('ci1')).toBe(false);
		expect(log).toContain("toast:error:Couldn't change N4MED's status: API error: 502:6000");
		expect(log.some((l) => l.startsWith('flash:') || l.startsWith('announce:'))).toBe(false);
	});

	it('skips a second action on a busy key and reverts that control', async () => {
		const { host, log } = fakeHost();
		const act = createRosterAction(host);
		let release!: () => void;
		const first = act({ key: 'ci1', what: 'a', run: () => new Promise<void>((r) => (release = r)) });
		const run2 = vi.fn(async () => undefined);
		const revert2 = vi.fn();
		const second = await act({ key: 'ci1', what: 'b', run: run2, revert: revert2 });
		expect(second).toEqual({ status: 'skipped' });
		expect(run2).not.toHaveBeenCalled();
		expect(revert2).toHaveBeenCalledOnce();
		release();
		expect(await first).toEqual({ status: 'ok', value: undefined });
		expect(log.filter((l) => l.startsWith('toast:'))).toEqual([]);
	});

	it('lets different keys run at the same time', async () => {
		const { host } = fakeHost();
		const act = createRosterAction(host);
		let release!: () => void;
		const first = act({ key: 'ci1', what: 'a', run: () => new Promise<void>((r) => (release = r)) });
		const second = await act({ key: 'ci2', what: 'b', run: async () => 'x' });
		expect(second).toEqual({ status: 'ok', value: 'x' });
		release();
		await first;
	});

	it('runs onSuccess with the value before the flash', async () => {
		const { host, log } = fakeHost();
		const act = createRosterAction(host);
		await act({
			key: 'ci1',
			what: 'pin N4MED',
			run: async () => 'net',
			onSuccess: (v) => log.push(`onSuccess:${v}`)
		});
		expect(log).toEqual(['busy:ci1:true', 'busy:ci1:false', 'onSuccess:net', 'flash:ci1']);
	});
});

describe('mission keys', () => {
	it('names a mission row so it never collides with a check-in id', () => {
		expect(missionKey('m1')).toBe('mission:m1');
		expect(missionIdFromKey('mission:m1')).toBe('m1');
		expect(missionIdFromKey('ci1')).toBeNull();
		expect(missionIdFromKey('mission:')).toBeNull();
	});
});

describe('createRosterAction with mission keys (assign and unassign)', () => {
	it('marks the mission and the station busy together, then flashes both', async () => {
		const { host, busy, log } = fakeHost();
		const act = createRosterAction(host);
		let busyDuringRun: string[] = [];
		await act({
			key: [missionKey('m1'), 'ci1'],
			what: 'assign N4MED to Rider down',
			okAnnounce: 'N4MED assigned to Rider down',
			run: async () => {
				busyDuringRun = [...busy].sort();
			}
		});
		expect(busyDuringRun).toEqual(['ci1', 'mission:m1']);
		expect(busy.size).toBe(0);
		expect(log).toEqual([
			'busy:mission:m1:true',
			'busy:ci1:true',
			'busy:mission:m1:false',
			'busy:ci1:false',
			'flash:mission:m1',
			'flash:ci1',
			'announce:N4MED assigned to Rider down'
		]);
	});

	it('skips an assign while the mission is busy with another station', async () => {
		const { host } = fakeHost();
		const act = createRosterAction(host);
		let release!: () => void;
		const first = act({ key: [missionKey('m1'), 'ci1'], what: 'a', run: () => new Promise<void>((r) => (release = r)) });
		const run2 = vi.fn(async () => undefined);
		const second = await act({ key: [missionKey('m1'), 'ci2'], what: 'b', run: run2 });
		expect(second).toEqual({ status: 'skipped' });
		expect(run2).not.toHaveBeenCalled();
		release();
		await first;
	});

	it('skips a mission write while one of its stations is busy, and leaves that station busy', async () => {
		const { host, busy } = fakeHost();
		const act = createRosterAction(host);
		let release!: () => void;
		const first = act({ key: 'ci1', what: 'status', run: () => new Promise<void>((r) => (release = r)) });
		const second = await act({ key: [missionKey('m1'), 'ci1'], what: 'unassign', run: async () => undefined });
		expect(second).toEqual({ status: 'skipped' });
		// The skip must not free the station the first write still holds.
		expect(busy.has('ci1')).toBe(true);
		expect(busy.has('mission:m1')).toBe(false);
		release();
		await first;
		expect(busy.size).toBe(0);
	});

	it('lets two missions change at the same time', async () => {
		const { host } = fakeHost();
		const act = createRosterAction(host);
		let release!: () => void;
		const first = act({ key: missionKey('m1'), what: 'a', run: () => new Promise<void>((r) => (release = r)) });
		const second = await act({ key: missionKey('m2'), what: 'b', run: async () => 'ok' });
		expect(second).toEqual({ status: 'ok', value: 'ok' });
		release();
		await first;
	});

	it('on failure frees every key, reverts once and toasts once', async () => {
		const { host, busy, log } = fakeHost();
		const act = createRosterAction(host);
		const revert = vi.fn();
		await act({
			key: [missionKey('m1'), 'ci1'],
			what: 'unassign N4MED from Rider down',
			revert,
			run: async () => {
				throw new TypeError('Failed to fetch');
			}
		});
		expect(busy.size).toBe(0);
		expect(revert).toHaveBeenCalledOnce();
		expect(log.filter((l) => l.startsWith('toast:'))).toEqual([
			"toast:error:Couldn't unassign N4MED from Rider down: check the connection:6000"
		]);
		expect(log.some((l) => l.startsWith('flash:'))).toBe(false);
	});

	it('a status change keyed by mission flashes nothing when told not to and still toasts', async () => {
		const { host, log } = fakeHost();
		const act = createRosterAction(host);
		await act({ key: missionKey('m1'), what: 'close', flash: false, ok: 'Done: Rider down · 2 stations released', run: async () => undefined });
		expect(log).toEqual([
			'busy:mission:m1:true',
			'busy:mission:m1:false',
			'toast:success:Done: Rider down · 2 stations released'
		]);
	});
});
