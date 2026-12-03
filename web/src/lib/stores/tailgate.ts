// Tailgate live state (internal/tailgate): the server's mirror of the
// paired Tailgate node, kept current by tailgate_* WebSocket messages and
// refetched over REST on every (re)connect (the hub has no on-connect push).
import { writable, derived, get } from 'svelte/store';
import { api } from '#lib/api.js';
import type { WSClient } from '#lib/ws.js';
import { wsClient } from './stations';
import { connectionState } from './ui';
import { activeNet, checkIns } from './netcontrol';
import { secondClock, startClock } from './clock';
import { buildPhoneBook, emptyPhoneBook, type PhoneBook } from '#lib/tailgate/chip.js';
import type {
	TailgateState,
	TailgateLinkView,
	TailgatePresence,
	TailgateCallFrom,
	NetEventLink,
	NetTailgateView,
	TailgateAssociation,
	TailgateAssociationAdd,
	MyPhoneView,
	TailgateLinkMsg,
	TailgateSnapshotMsg,
	TailgateRolesMsg,
	TailgatePresenceMsg,
	TailgateCallsMsg,
	TailgatePhonesMsg,
	TailgateNetLinkMsg,
	TailgateAssociationsMsg
} from '#lib/types.js';

export function emptyLinkView(): TailgateLinkView {
	return {
		linked: false,
		state: 'unlinked',
		stopReason: '',
		name: '',
		prefix: '',
		version: '',
		fingerprint: '',
		transport: '',
		encrypted: false,
		certPin: '',
		hostAllowsPlain: false,
		appAllowsPlain: false,
		scopes: [],
		pingMs: 0,
		lastFrameAt: null,
		lastHelloAt: null,
		rttMs: 0,
		notice: ''
	};
}

export function emptyTailgateState(): TailgateState {
	return {
		link: emptyLinkView(),
		node: null,
		event: null,
		roles: [],
		presence: [],
		calls: [],
		phones: [],
		asOf: 0,
		receivedAt: null,
		epoch: 0
	};
}

/** The whole mirror. */
export const tailgateState = writable<TailgateState>(emptyTailgateState());

/** The link (state, transport, scopes…). */
export const tailgateLink = derived(tailgateState, ($s) => $s.link);

/**
 * Anchor for Tailgate's clock: the last `asOf` and the local time it
 * arrived. Status rules ("Not up" after 5 min) need Tailgate's clock, not
 * the browser's.
 */
export const tailgateClock = writable<{ asOf: number; atMs: number }>({ asOf: 0, atMs: 0 });

/** Net id → its Tailgate event link (null: explicitly unlinked). */
export const tailgateNetLinks = writable<Map<string, NetEventLink | null>>(new Map());

/** Net id → its role ↔ station matches. */
export const tailgateAssociations = writable<Map<string, TailgateAssociation[]>>(new Map());

/** Tailgate's web UI ("Open Tailgate board"); '' until a net view says. */
export const tailgateBoardUrl = writable<string>('');

/** The signed-in operator's own Tailgate phone. */
export const myPhone = writable<MyPhoneView>({ callsign: '', extension: null, canRemember: false });

/** Last call progress for this user (tailgate_callfrom is sent only to the dialler). */
export const lastCallFrom = writable<TailgateCallFrom | null>(null);

/** Tailgate's current time estimate (unix s, fractional); 0 before any state. */
export function tgNow(clock = get(tailgateClock), nowMs = Date.now()): number {
	if (!clock.asOf) return 0;
	return clock.asOf + (nowMs - clock.atMs) / 1000;
}

function list<T>(v: T[] | null | undefined): T[] {
	return Array.isArray(v) ? v : [];
}

function normalizeState(s: TailgateState): TailgateState {
	return {
		...emptyTailgateState(),
		...s,
		link: { ...emptyLinkView(), ...s.link, scopes: list(s.link?.scopes) },
		roles: list(s.roles),
		presence: list(s.presence),
		calls: list(s.calls),
		phones: list(s.phones)
	};
}

function anchor(asOf: number | undefined, nowMs: number): void {
	if (typeof asOf === 'number' && asOf > 0) tailgateClock.set({ asOf, atMs: nowMs });
}

function upsertPresence(cur: TailgatePresence[], changed: TailgatePresence[]): TailgatePresence[] {
	const out = [...cur];
	for (const p of changed) {
		const i = out.findIndex((x) => x.number === p.number);
		if (i >= 0) out[i] = p;
		else out.push(p);
	}
	return out;
}

function isObj(v: unknown): v is Record<string, unknown> {
	return typeof v === 'object' && v !== null;
}

/**
 * Apply one tailgate_* WebSocket payload. Exported for tests; the store's
 * WS handlers are the only other caller.
 */
export function handleTailgateMessage(type: string, data: unknown, nowMs = Date.now()): void {
	if (!isObj(data)) return;
	if (inFlight && MIRROR_TYPES.has(type)) inFlight.push({ type, data });
	switch (type) {
		case 'tailgate_snapshot': {
			const d = data as unknown as TailgateSnapshotMsg;
			if (!isObj(d.state)) return;
			const s = normalizeState(d.state);
			tailgateState.set(s);
			anchor(s.asOf, nowMs);
			break;
		}
		case 'tailgate_link': {
			const d = data as unknown as TailgateLinkMsg;
			if (!isObj(d.link)) return;
			const link = { ...emptyLinkView(), ...d.link, scopes: list(d.link.scopes) };
			if (!link.linked) {
				// Unlinked: nothing Tailgate said earlier applies any more.
				tailgateState.set({ ...emptyTailgateState(), link });
				tailgateClock.set({ asOf: 0, atMs: 0 });
				return;
			}
			tailgateState.update((s) => ({ ...s, link, node: d.node ?? null, event: d.event ?? null }));
			break;
		}
		case 'tailgate_roles': {
			const d = data as unknown as TailgateRolesMsg;
			if (!Array.isArray(d.roles)) return;
			tailgateState.update((s) => ({ ...s, roles: d.roles, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			break;
		}
		case 'tailgate_presence': {
			const d = data as unknown as TailgatePresenceMsg;
			if (!Array.isArray(d.presence)) return;
			tailgateState.update((s) => ({ ...s, presence: upsertPresence(s.presence, d.presence), asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			break;
		}
		case 'tailgate_calls': {
			const d = data as unknown as TailgateCallsMsg;
			if (!Array.isArray(d.calls)) return;
			tailgateState.update((s) => ({ ...s, calls: d.calls, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			break;
		}
		case 'tailgate_phones': {
			const d = data as unknown as TailgatePhonesMsg;
			if (!Array.isArray(d.phones)) return;
			tailgateState.update((s) => ({ ...s, phones: d.phones, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			break;
		}
		case 'tailgate_callfrom': {
			const d = data as unknown as TailgateCallFrom;
			if (typeof d.ref !== 'string' || typeof d.state !== 'string') return;
			lastCallFrom.set(d);
			break;
		}
		case 'tailgate_net_link': {
			const d = data as unknown as TailgateNetLinkMsg;
			if (typeof d.netId !== 'string') return;
			tailgateNetLinks.update((m) => new Map(m).set(d.netId, d.eventLink ?? null));
			break;
		}
		case 'tailgate_associations': {
			const d = data as unknown as TailgateAssociationsMsg;
			if (typeof d.netId !== 'string') return;
			tailgateAssociations.update((m) => new Map(m).set(d.netId, list(d.associations)));
			break;
		}
		default:
			break;
	}
}

/** WS messages that change the mirror (replayed over a REST refresh). */
const MIRROR_TYPES = new Set([
	'tailgate_snapshot',
	'tailgate_link',
	'tailgate_roles',
	'tailgate_presence',
	'tailgate_calls',
	'tailgate_phones'
]);

/**
 * Mirror messages received while a REST refresh is in flight. The REST
 * response may predate them (presence is sent as upserts only, so a lost
 * delta would stay wrong until the next hello); they are replayed, in
 * arrival order, on top of the response. Replaying one the response
 * already includes is harmless: each message sets values, it never
 * accumulates.
 */
let inFlight: { type: string; data: unknown }[] | null = null;

/** Buffers of refreshes that have not settled yet. */
const pendingBuffers = new Set<{ type: string; data: unknown }[]>();

/** Fetch the whole mirror over REST (load and every WS reconnect). */
export async function refreshTailgateState(): Promise<void> {
	const buffered: { type: string; data: unknown }[] = [];
	const outer = inFlight;
	inFlight = buffered;
	pendingBuffers.add(buffered);
	try {
		const s = await api.tailgateState();
		if (inFlight !== buffered) return; // a newer refresh owns the store
		const nowMs = Date.now();
		tailgateState.set(normalizeState(s));
		anchor(s.asOf, nowMs);
		inFlight = null;
		for (const m of buffered) handleTailgateMessage(m.type, m.data, nowMs);
	} catch {
		// 503 (not set up) or the server is unreachable: keep what we have.
	} finally {
		pendingBuffers.delete(buffered);
		if (inFlight === buffered) {
			// Failed: an older refresh still in flight inherits what we saw;
			// one that already settled must never collect messages again.
			if (outer && pendingBuffers.has(outer)) {
				outer.push(...buffered);
				inFlight = outer;
			} else {
				inFlight = null;
			}
		}
	}
}

const TYPES = [
	'tailgate_snapshot',
	'tailgate_link',
	'tailgate_roles',
	'tailgate_presence',
	'tailgate_calls',
	'tailgate_phones',
	'tailgate_callfrom',
	'tailgate_net_link',
	'tailgate_associations'
] as const;

const initialized = new WeakSet<WSClient>();

/**
 * Wire a WebSocket client to the store (idempotent per client; the
 * dashboard has its own client).
 */
export function initTailgateStore(client: WSClient = wsClient): void {
	if (initialized.has(client)) return;
	initialized.add(client);
	startClock(); // phone chip ages and "Not up" follow Tailgate's clock
	for (const t of TYPES) {
		client.on(t, (msg) => handleTailgateMessage(t, msg.data));
	}
	let prev = get(connectionState);
	connectionState.subscribe((s) => {
		if (s === 'connected' && prev !== 'connected') void refreshTailgateState();
		prev = s;
	});
	void refreshTailgateState();
}

function applyNetView(netId: string, v: NetTailgateView): void {
	tailgateNetLinks.update((m) => new Map(m).set(netId, v.eventLink ?? null));
	tailgateAssociations.update((m) => new Map(m).set(netId, list(v.associations)));
	tailgateBoardUrl.set(typeof v.boardUrl === 'string' ? v.boardUrl : '');
}

/**
 * Fetch one net's Tailgate event link (on active-net change and every WS
 * reconnect). Failures keep what we have: the banner is never an error.
 */
export async function loadNetTailgate(netId: string): Promise<void> {
	try {
		applyNetView(netId, await api.netTailgate(netId));
	} catch {
		// 503 (Tailgate not set up), 404 (net gone) or offline.
	}
}

/** Link a net to the on-air event (Operator+). Errors propagate (ApiError). */
export async function linkNetToEvent(netId: string, eventId: number): Promise<NetTailgateView> {
	const v = await api.linkNetTailgate(netId, eventId);
	applyNetView(netId, v);
	return v;
}

/** Unlink a net from its event (Operator+); matches are kept. */
export async function unlinkNetFromEvent(netId: string): Promise<NetTailgateView> {
	const v = await api.unlinkNetTailgate(netId);
	applyNetView(netId, v);
	return v;
}

/** Net id whose match sheet is open (one at a time), or null. */
export const tailgateMatchSheet = writable<string | null>(null);

/** Open the station-matching sheet for a net (event chip, post-link toast). */
export function openMatchSheet(netId: string): void {
	tailgateMatchSheet.set(netId);
}

export function closeMatchSheet(): void {
	tailgateMatchSheet.set(null);
}

/**
 * Add and/or remove role ↔ station matches (Operator+). The answer is the
 * net's full list, stored at once (the tailgate_associations echo repeats
 * it). Errors propagate (ApiError) and leave the store alone.
 */
export async function changeAssociations(
	netId: string,
	add: TailgateAssociationAdd[],
	remove: string[]
): Promise<TailgateAssociation[]> {
	const res = await api.tailgateAssociations(netId, add, remove);
	const next = list(res.associations);
	tailgateAssociations.update((m) => new Map(m).set(netId, next));
	return next;
}

/**
 * Tailgate's clock for phone chips, stepped once a minute: "Not up" (5 min)
 * and chip ages ("DOWN 4m") never need finer steps, and a per-second
 * rebuild of every chip would be wasted work.
 */
const phoneMinute = derived(secondClock, ($t) => Math.floor($t / 60000));

/**
 * Phone chips for the active net (#129): empty unless Tailgate is linked
 * and heard, the net is linked and its event is on air. Every placement
 * reads this; none works a status out itself.
 */
export const phoneBook = derived(
	[tailgateState, tailgateNetLinks, tailgateAssociations, activeNet, checkIns, tailgateClock, phoneMinute],
	([$s, $links, $assocs, $net, $cis, $clock]): PhoneBook => {
		if (!$net) return emptyPhoneBook();
		return buildPhoneBook({
			state: $s,
			netLink: $links.get($net.id) ?? null,
			associations: $assocs.get($net.id) ?? [],
			checkIns: $cis,
			nowSec: tgNow($clock),
			fmt: phoneClock
		});
	}
);

/** "13:05" in the browser's zone. */
export function phoneClock(iso: string): string {
	const d = new Date(iso);
	return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

/** Test helper: whether WS mirror messages are being buffered for a refresh. */
export function isRefreshBuffering(): boolean {
	return inFlight !== null;
}

/** Test helper: back to an empty, unlinked store. */
export function resetTailgateStore(): void {
	inFlight = null;
	pendingBuffers.clear();
	tailgateState.set(emptyTailgateState());
	tailgateClock.set({ asOf: 0, atMs: 0 });
	tailgateNetLinks.set(new Map());
	tailgateAssociations.set(new Map());
	tailgateBoardUrl.set('');
	tailgateMatchSheet.set(null);
	myPhone.set({ callsign: '', extension: null, canRemember: false });
	lastCallFrom.set(null);
}
