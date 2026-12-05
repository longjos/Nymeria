import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { get } from 'svelte/store';
import { createNowStore, type VisibilitySource } from './clock';

class FakeDoc extends EventTarget implements VisibilitySource {
	visibilityState: DocumentVisibilityState = 'visible';
	setHidden(hidden: boolean) {
		this.visibilityState = hidden ? 'hidden' : 'visible';
		this.dispatchEvent(new Event('visibilitychange'));
	}
}

describe('createNowStore (roster age clock)', () => {
	let doc: FakeDoc;

	beforeEach(() => {
		vi.useFakeTimers();
		vi.setSystemTime(Date.parse('2026-12-04T15:00:00Z'));
		doc = new FakeDoc();
	});
	afterEach(() => vi.useRealTimers());

	const make = () => createNowStore({ intervalMs: 30_000, doc });

	it('reads the current time on first subscribe, not at import', () => {
		const store = make();
		vi.advanceTimersByTime(5 * 60_000);
		expect(get(store)).toBe(Date.now());
	});

	it('ticks every 30 s while subscribed', () => {
		const store = make();
		const seen: number[] = [];
		const stop = store.subscribe((t) => seen.push(t));
		const t0 = Date.now();
		vi.advanceTimersByTime(29_999);
		expect(seen).toEqual([t0]);
		vi.advanceTimersByTime(1);
		expect(seen).toEqual([t0, t0 + 30_000]);
		vi.advanceTimersByTime(60_000);
		expect(seen.length).toBe(4);
		stop();
	});

	it('pauses while the document is hidden and catches up the moment it is shown', () => {
		const store = make();
		const seen: number[] = [];
		const stop = store.subscribe((t) => seen.push(t));
		doc.setHidden(true);
		vi.advanceTimersByTime(10 * 60_000);
		expect(seen.length).toBe(1);
		doc.setHidden(false);
		expect(seen.length).toBe(2);
		expect(seen[1]).toBe(Date.now());
		vi.advanceTimersByTime(30_000);
		expect(seen.length).toBe(3);
		stop();
	});

	it('does not start ticking if subscribed while hidden', () => {
		doc.visibilityState = 'hidden';
		const store = make();
		const seen: number[] = [];
		const stop = store.subscribe((t) => seen.push(t));
		vi.advanceTimersByTime(5 * 60_000);
		expect(seen.length).toBe(1);
		stop();
	});

	it('stops its timer and listener after the last unsubscribe', () => {
		const store = make();
		const stop = store.subscribe(() => {});
		expect(vi.getTimerCount()).toBe(1);
		stop();
		expect(vi.getTimerCount()).toBe(0);
		// A visibility flip after teardown must not restart anything.
		doc.setHidden(true);
		doc.setHidden(false);
		expect(vi.getTimerCount()).toBe(0);
	});
});
