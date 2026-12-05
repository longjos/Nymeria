import { describe, expect, it } from 'vitest';
import { createLatestWins } from './latestWins.js';

/** A send whose calls settle only when the test says so. */
function controlledSend() {
	const calls: Array<{ key: string; value: string; resolve: (r: string) => void; reject: (e: unknown) => void }> = [];
	const send = (key: string, value: string) =>
		new Promise<string>((resolve, reject) => calls.push({ key, value, resolve, reject }));
	return { calls, send };
}

const flush = () => new Promise((r) => setTimeout(r, 0));

describe('createLatestWins', () => {
	it('sends a single push straight away and resolves with its result', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		const p = w.push('m1', 'priority');
		expect(calls.map((c) => c.value)).toEqual(['priority']);
		expect(w.inFlight('m1')).toBe(true);
		calls[0].resolve('ok:priority');
		await expect(p).resolves.toBe('ok:priority');
		expect(w.inFlight('m1')).toBe(false);
	});

	it('coalesces pushes made while a send is in flight and sends only the latest', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		// Arrow, arrow, arrow: Routine -> Priority -> Welfare -> Emergency.
		const a = w.push('m1', 'priority');
		const b = w.push('m1', 'welfare');
		const c = w.push('m1', 'emergency');
		expect(calls.map((x) => x.value)).toEqual(['priority']);
		expect(w.hasPending('m1')).toBe(true);
		calls[0].resolve('ok:priority');
		await flush();
		expect(calls.map((x) => x.value)).toEqual(['priority', 'emergency']);
		expect(w.hasPending('m1')).toBe(false);
		calls[1].resolve('ok:emergency');
		for (const p of [a, b, c]) await expect(p).resolves.toBe('ok:emergency');
		expect(w.inFlight('m1')).toBe(false);
	});

	it('keeps keys independent', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		w.push('m1', 'priority');
		w.push('m2', 'welfare');
		expect(calls.map((x) => `${x.key}=${x.value}`)).toEqual(['m1=priority', 'm2=welfare']);
	});

	it('still sends the latest value after an earlier send fails', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		const a = w.push('m1', 'priority');
		w.push('m1', 'emergency');
		calls[0].reject(new Error('boom'));
		await flush();
		expect(calls.map((x) => x.value)).toEqual(['priority', 'emergency']);
		calls[1].resolve('ok:emergency');
		await expect(a).resolves.toBe('ok:emergency');
	});

	it('rejects when the final send fails', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		const a = w.push('m1', 'priority');
		calls[0].reject(new Error('boom'));
		await expect(a).rejects.toThrow('boom');
		expect(w.inFlight('m1')).toBe(false);
	});

	it('starts a fresh chain once the last one settled', async () => {
		const { calls, send } = controlledSend();
		const w = createLatestWins(send);
		const a = w.push('m1', 'priority');
		calls[0].resolve('one');
		await a;
		const b = w.push('m1', 'routine');
		expect(calls.map((x) => x.value)).toEqual(['priority', 'routine']);
		calls[1].resolve('two');
		await expect(b).resolves.toBe('two');
	});
});
