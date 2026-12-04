// Net ↔ Tailgate event link (#127): which banner a net shows, its copy
// (02-ui.md §2.2), the header chip text, and the per-net, per-browser
// "Not now" memory. Pure: the components only render what this returns.
import type { NetEventLink, TailgateEvent, TailgateLinkState } from '#lib/types.js';

export type BannerState = 'none' | 'offer' | 'off_air' | 'different' | 'linked';

export interface BannerInput {
	/** An app link to a Tailgate exists. */
	appLinked: boolean;
	linkState: TailgateLinkState;
	/** Tailgate has said hello at least once (the mirror holds real state). */
	heard: boolean;
	/** The event Tailgate reports (null: none). */
	onAir: TailgateEvent | null;
	/** This net's event link (null: not linked). */
	netLink: NetEventLink | null;
	/** "Not now" / "Keep" chosen for this event id in this browser. */
	dismissedEventId: number | null;
}

/**
 * The banner for one net. `none` while Tailgate isn't linked, has never
 * been heard, or the link is revoked/stopped: the feature is simply off.
 * `linked` shows no banner (the header chip says it).
 */
export function bannerState(i: BannerInput): BannerState {
	if (!i.appLinked || !i.heard) return 'none';
	if (i.linkState === 'unlinked' || i.linkState === 'revoked' || i.linkState === 'stopped') return 'none';
	const live = i.onAir && i.onAir.active ? i.onAir : null;
	if (!i.netLink) {
		if (!live || i.dismissedEventId === live.id) return 'none';
		return 'offer';
	}
	if (!live) return 'off_air';
	if (live.id === i.netLink.eventId) return 'linked';
	// "Keep <old>" for this on-air event: the net stays on an event that
	// isn't on air, so phone status and calls are off.
	return i.dismissedEventId === live.id ? 'off_air' : 'different';
}

/** An event's display name: the short name, else the full name. */
export function eventLabel(ev: TailgateEvent | NetEventLink): string {
	if ('eventId' in ev) return ev.eventShort || ev.eventName;
	return ev.short || ev.name;
}

function dayText(ev: TailgateEvent): string {
	return ev.days > 1 && ev.day > 0 ? ` (day ${ev.day} of ${ev.days})` : '';
}

export interface BannerView {
	state: Exclude<BannerState, 'none' | 'linked'>;
	text: string;
	/** Link this net to eventId (Operator+). */
	primary: { label: string; eventId: number } | null;
	/** Remember dismissEventId for this net (Operator+). */
	secondary: { label: string; dismissEventId: number } | null;
	/**
	 * Changes only when what the banner says changes: the status region's
	 * text is keyed on it so updates that don't change the meaning are
	 * never re-announced.
	 */
	key: string;
}

/** The banner to render, or null for none. */
export function bannerView(i: BannerInput): BannerView | null {
	const state = bannerState(i);
	switch (state) {
		case 'offer': {
			const ev = i.onAir as TailgateEvent;
			return {
				state,
				text: `☎ Tailgate is on air with ${eventLabel(ev)}${dayText(ev)}.`,
				primary: { label: 'Link this net', eventId: ev.id },
				secondary: { label: 'Not now', dismissEventId: ev.id },
				key: `offer:${ev.id}`
			};
		}
		case 'off_air': {
			const l = i.netLink as NetEventLink;
			return {
				state,
				text: `☎ ${eventLabel(l)} isn't on air in Tailgate. Phone status and calls are off.`,
				primary: null,
				secondary: null,
				key: `off_air:${l.eventId}`
			};
		}
		case 'different': {
			const l = i.netLink as NetEventLink;
			const ev = i.onAir as TailgateEvent;
			return {
				state,
				text: `☎ Tailgate is now on air with ${eventLabel(ev)}, not ${eventLabel(l)}.`,
				primary: { label: `Link to ${eventLabel(ev)}`, eventId: ev.id },
				secondary: { label: `Keep ${eventLabel(l)}`, dismissEventId: ev.id },
				key: `different:${l.eventId}:${ev.id}`
			};
		}
		default:
			return null;
	}
}

/** The header chip for a linked, on-air net. */
export interface ChipView {
	/** Full one-line text. */
	text: string;
	/** Event name part (truncates last). */
	name: string;
	/** "N/M matched", or "" when the event has no roles. */
	count: string;
	/** Screen-reader sentence for a chip without actions. */
	status: string;
	/** Screen-reader label for the chip's menu button. */
	aria: string;
}

export function chipView(l: NetEventLink, matched: number, total: number): ChipView {
	const name = eventLabel(l);
	if (total <= 0) {
		const status = `Tailgate event ${name}.`;
		return { text: name, name, count: '', status, aria: `${status} Tailgate actions.` };
	}
	const count = `${matched}/${total} matched`;
	const status = `Tailgate event ${name}, ${matched} of ${total} roles matched.`;
	return { text: `${name} · ${count}`, name, count, status, aria: `${status} Tailgate actions.` };
}

/**
 * localStorage key holding the "Not now" / "Keep" choice for a net: the
 * on-air event id it was chosen for, and the event the net was linked to
 * at the time ("3@-" unlinked, "3@99" linked to 99). A choice only counts
 * while the net's link is unchanged, so "Not now" made while unlinked never
 * hides a later "on air with X, not Y" banner.
 */
export function notNowKey(netId: string): string {
	return `nymeria.tailgate.notNow.${netId}`;
}

function browserStorage(): Storage | null {
	try {
		return typeof localStorage === 'undefined' ? null : localStorage;
	} catch {
		return null;
	}
}

/** The dismissed on-air event id for this net's current link, or null. */
export function readNotNow(
	netId: string,
	linkedEventId: number | null,
	storage: Storage | null = browserStorage()
): number | null {
	if (!storage) return null;
	try {
		const raw = storage.getItem(notNowKey(netId));
		const m = raw === null ? null : /^(\d+)@(\d+|-)$/.exec(raw);
		if (!m) return null;
		const against = m[2] === '-' ? null : Number(m[2]);
		return against === linkedEventId ? Number(m[1]) : null;
	} catch {
		return null;
	}
}

export function writeNotNow(
	netId: string,
	eventId: number,
	linkedEventId: number | null,
	storage: Storage | null = browserStorage()
): void {
	if (!storage) return;
	try {
		storage.setItem(notNowKey(netId), `${eventId}@${linkedEventId ?? '-'}`);
	} catch {
		// Private mode / quota: the banner simply comes back next load.
	}
}
