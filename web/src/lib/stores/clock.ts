// The ONE ticking interval app-wide. Promoted out of stores/wxAlerts.ts
// (which used to own a private `setInterval` + `wxClock`/`wxMinute` pair) so
// every age chip, countdown and "Xm ago" label across the app — wx alerts,
// the ride status strip, anything else that ticks — reads the same clock.
// Two independent 1s intervals would let two "6m ago" chips silently drift
// apart over a multi-hour shift; a single shared store makes that
// structurally impossible.
import { writable, derived, readable, type Readable } from 'svelte/store';
import { browser } from '$app/env';

/** 1 s tick, started by startClock(). */
export const secondClock = writable<number>(Date.now());
/** Rows only need to re-render once a minute except under a countdown threshold. */
export const minuteClock = derived(secondClock, ($t) => Math.floor($t / 60000));

let started = false;

/** Idempotent; browser-only. Call from every store that needs a ticking clock
 * (initWxAlertStore(), initRideStore(), …) — the first caller wins, every
 * later call is a no-op. */
export function startClock(): void {
	if (started || !browser) return;
	started = true;
	setInterval(() => secondClock.set(Date.now()), 1000);
}

/** The bit of `document` the age clock needs; injectable for tests. */
export interface VisibilitySource {
	readonly visibilityState: DocumentVisibilityState;
	addEventListener(type: 'visibilitychange', fn: () => void): void;
	removeEventListener(type: 'visibilitychange', fn: () => void): void;
}

/**
 * A `now` (epoch ms) store that ticks every `intervalMs` while it has
 * subscribers and the document is visible. It reads the time on first
 * subscribe and again the moment the document becomes visible, so a tab
 * brought back after an hour shows current ages at once. With no `doc`
 * (SSR, tests without one) it reads the time on subscribe and never ticks.
 */
export function createNowStore(opts: { intervalMs: number; doc?: VisibilitySource | null }): Readable<number> {
	const { intervalMs, doc } = opts;
	return readable<number>(Date.now(), (set) => {
		set(Date.now());
		if (!doc) return;
		let timer: ReturnType<typeof setInterval> | null = null;
		const stopTimer = () => {
			if (timer !== null) clearInterval(timer);
			timer = null;
		};
		const sync = () => {
			if (doc.visibilityState === 'hidden') {
				stopTimer();
			} else if (timer === null) {
				set(Date.now());
				timer = setInterval(() => set(Date.now()), intervalMs);
			}
		};
		if (doc.visibilityState !== 'hidden') timer = setInterval(() => set(Date.now()), intervalMs);
		doc.addEventListener('visibilitychange', sync);
		return () => {
			stopTimer();
			doc.removeEventListener('visibilitychange', sync);
		};
	});
}

/**
 * The roster's clock: "last heard" ages, the pin strip, the Stale metric and
 * filter, the urgency sort, SitBoard's attention list and the dashboard
 * resource summary. A separate, slower clock from `secondClock` on purpose:
 * ages are whole minutes and the thresholds (lib/staleness.ts) are 10/20/30
 * minutes, so 30 s is at most half a minute late while re-sorting the roster
 * 120× less often, and it stops while the tab is hidden.
 */
export const ageClock = createNowStore({ intervalMs: 30_000, doc: browser ? document : null });
