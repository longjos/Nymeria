import { describe, it, expect } from 'vitest';
import {
	bannerState,
	bannerView,
	eventLabel,
	chipView,
	notNowKey,
	readNotNow,
	writeNotNow,
	type BannerInput
} from './banner';
import type { NetEventLink, TailgateEvent } from '#lib/types.js';

const spring: TailgateEvent = { id: 3, name: 'Spring Ride 2026', short: 'SPRING RIDE', active: true, day: 1, days: 2 };
const fall: TailgateEvent = { id: 4, name: 'Fall Ride 2026', short: 'FALL RIDE', active: true, day: 1, days: 1 };

function link(ev: TailgateEvent): NetEventLink {
	return {
		netId: 'n1',
		eventId: ev.id,
		eventName: ev.name,
		eventShort: ev.short,
		linkedBy: 'Maria',
		linkedAt: '2026-12-03T13:00:00Z'
	};
}

function input(over: Partial<BannerInput> = {}): BannerInput {
	return {
		appLinked: true,
		linkState: 'ok',
		heard: true,
		onAir: spring,
		netLink: null,
		dismissedEventId: null,
		...over
	};
}

describe('bannerState', () => {
	it.each<[string, Partial<BannerInput>, ReturnType<typeof bannerState>]>([
		['app not linked', { appLinked: false, linkState: 'unlinked' }, 'none'],
		['never heard from Tailgate', { heard: false, linkState: 'connecting' }, 'none'],
		['revoked link', { linkState: 'revoked' }, 'none'],
		['stopped link', { linkState: 'stopped' }, 'none'],
		['unlinked net, event on air', {}, 'offer'],
		['unlinked net, on air, reconnecting', { linkState: 'reconnecting' }, 'offer'],
		['unlinked net, nothing on air', { onAir: null }, 'none'],
		['unlinked net, event not active', { onAir: { ...spring, active: false } }, 'none'],
		['Not now for this event', { dismissedEventId: 3 }, 'none'],
		['Not now returns when the event changes', { dismissedEventId: 3, onAir: fall }, 'offer'],
		['linked, same event on air', { netLink: link(spring) }, 'linked'],
		['linked, nothing on air', { netLink: link(spring), onAir: null }, 'off_air'],
		['linked, event went off air', { netLink: link(spring), onAir: { ...spring, active: false } }, 'off_air'],
		['linked, a different event on air', { netLink: link(spring), onAir: fall }, 'different'],
		['linked, Keep chosen for the other event', { netLink: link(spring), onAir: fall, dismissedEventId: 4 }, 'off_air'],
		['linked, Keep for an older event; new one returns', { netLink: link(spring), onAir: fall, dismissedEventId: 9 }, 'different'],
		['linked, Not now earlier is irrelevant once linked', { netLink: link(spring), dismissedEventId: 3 }, 'linked'],
		['linked net but app unlinked', { appLinked: false, linkState: 'unlinked', netLink: link(spring) }, 'none']
	])('%s', (_name, over, want) => {
		expect(bannerState(input(over))).toBe(want);
	});
});

describe('eventLabel', () => {
	it('prefers the short name, falls back to the name', () => {
		expect(eventLabel(spring)).toBe('SPRING RIDE');
		expect(eventLabel({ ...spring, short: '' })).toBe('Spring Ride 2026');
		expect(eventLabel(link(spring))).toBe('SPRING RIDE');
		expect(eventLabel({ ...link(spring), eventShort: '' })).toBe('Spring Ride 2026');
	});
});

describe('bannerView', () => {
	it('offer: on-air sentence with the day and both actions', () => {
		const v = bannerView(input());
		expect(v).toEqual({
			state: 'offer',
			text: '☎ Tailgate is on air with SPRING RIDE (day 1 of 2).',
			primary: { label: 'Link this net', eventId: 3 },
			secondary: { label: 'Not now', dismissEventId: 3 },
			key: 'offer:3'
		});
	});

	it('offer: single-day event has no day text', () => {
		expect(bannerView(input({ onAir: fall }))?.text).toBe('☎ Tailgate is on air with FALL RIDE.');
	});

	it('off air: one line, no link action', () => {
		const v = bannerView(input({ netLink: link(spring), onAir: null }));
		expect(v?.state).toBe('off_air');
		expect(v?.text).toBe("☎ SPRING RIDE isn't on air in Tailgate. Phone status and calls are off.");
		expect(v?.primary).toBeNull();
		expect(v?.secondary).toBeNull();
		expect(v?.key).toBe('off_air:3');
	});

	it('different event: link to the new one or keep the old', () => {
		const v = bannerView(input({ netLink: link(spring), onAir: fall }));
		expect(v).toEqual({
			state: 'different',
			text: '☎ Tailgate is now on air with FALL RIDE, not SPRING RIDE.',
			primary: { label: 'Link to FALL RIDE', eventId: 4 },
			secondary: { label: 'Keep SPRING RIDE', dismissEventId: 4 },
			key: 'different:3:4'
		});
	});

	it('none and linked render no banner', () => {
		expect(bannerView(input({ appLinked: false }))).toBeNull();
		expect(bannerView(input({ netLink: link(spring) }))).toBeNull();
	});

	it('the key is stable across unrelated updates', () => {
		const a = bannerView(input({ linkState: 'ok' }));
		const b = bannerView(input({ linkState: 'reconnecting' }));
		expect(a?.key).toBe(b?.key);
		expect(a?.text).toBe(b?.text);
	});
});

describe('chipView', () => {
	it('shows the event and matched count', () => {
		expect(chipView(link(spring), 11, 13)).toEqual({
			text: 'SPRING RIDE · 11/13 matched',
			name: 'SPRING RIDE',
			count: '11/13 matched',
			status: 'Tailgate event SPRING RIDE, 11 of 13 roles matched.',
			aria: 'Tailgate event SPRING RIDE, 11 of 13 roles matched. Tailgate actions.'
		});
	});
	it('omits the count when the event has no roles', () => {
		expect(chipView(link(spring), 0, 0)).toEqual({
			text: 'SPRING RIDE',
			name: 'SPRING RIDE',
			count: '',
			status: 'Tailgate event SPRING RIDE.',
			aria: 'Tailgate event SPRING RIDE. Tailgate actions.'
		});
	});
});

describe('Not now storage', () => {
	function mem(): Storage {
		const m = new Map<string, string>();
		return {
			get length() {
				return m.size;
			},
			clear: () => m.clear(),
			getItem: (k) => m.get(k) ?? null,
			key: (i) => [...m.keys()][i] ?? null,
			removeItem: (k) => void m.delete(k),
			setItem: (k, v) => void m.set(k, String(v))
		};
	}

	it('is per net', () => {
		const s = mem();
		expect(notNowKey('n1')).toBe('nymeria.tailgate.notNow.n1');
		writeNotNow('n1', 3, null, s);
		expect(readNotNow('n1', null, s)).toBe(3);
		expect(readNotNow('n2', null, s)).toBeNull();
	});

	it('applies only to the net link it was chosen against', () => {
		const s = mem();
		// "Not now" for event 3 while the net was unlinked...
		writeNotNow('n1', 3, null, s);
		// ...does not hide the "different" banner once the net links to 99.
		expect(readNotNow('n1', 99, s)).toBeNull();
		// "Keep 99" for event 3 while linked to 99 holds only for that link.
		writeNotNow('n1', 3, 99, s);
		expect(readNotNow('n1', 99, s)).toBe(3);
		expect(readNotNow('n1', null, s)).toBeNull();
		expect(readNotNow('n1', 7, s)).toBeNull();
	});

	it('ignores junk and missing storage', () => {
		const s = mem();
		s.setItem(notNowKey('n1'), 'abc');
		expect(readNotNow('n1', null, s)).toBeNull();
		s.setItem(notNowKey('n1'), '3@x');
		expect(readNotNow('n1', null, s)).toBeNull();
		expect(readNotNow('n1', null, null)).toBeNull();
		expect(() => writeNotNow('n1', 3, null, null)).not.toThrow();
	});

	it('survives a storage that throws', () => {
		const bad = {
			getItem() {
				throw new Error('denied');
			},
			setItem() {
				throw new Error('quota');
			}
		} as unknown as Storage;
		expect(readNotNow('n1', null, bad)).toBeNull();
		expect(() => writeNotNow('n1', 3, null, bad)).not.toThrow();
	});
});
