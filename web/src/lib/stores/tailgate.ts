// Tailgate live state (internal/tailgate): the server's mirror of the
// paired Tailgate node, kept current by tailgate_* WebSocket messages and
// refetched over REST on every (re)connect (the hub has no on-connect push).
import { writable, derived, get } from 'svelte/store';
import { api, ApiError } from '#lib/api.js';
import { idleTray, trayReducer, type TrayAction, type CallTarget } from '#lib/tailgate/callTray.js';
import { callBlockedReason } from '#lib/tailgate/call.js';
import type { WSClient } from '#lib/ws.js';
import { wsClient } from './stations';
import { connectionState } from './ui';
import { activeNet, checkIns } from './netcontrol';
import { secondClock, startClock } from './clock';
import { buildPhoneBook, emptyPhoneBook, type PhoneBook } from '#lib/tailgate/chip.js';
import { degradedLine, type DegradedState } from '#lib/tailgate/degraded.js';
import { suggestionKey } from '#lib/tailgate/match.js';
import type {
	TailgateState,
	TailgateLinkView,
	TailgatePresence,
	TailgateCallFrom,
	NetEventLink,
	NetTailgateView,
	TailgateAssociation,
	TailgateAssociationAdd,
	TailgateSuggestion,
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

/**
 * The link went down (or the server's mirror reset) and no fresh snapshot
 * has arrived since (#131). Until one does, every chip stays "☎ ?": state
 * that trickled in meanwhile (or a link that says ok again before its
 * hello) is never shown as current.
 */
export const tailgateAwaitingSnapshot = writable(false);

/** Link states in which nothing Tailgate said can be trusted. */
function linkGone(state: string): boolean {
	return state === 'down' || state === 'connecting';
}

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
			tailgateAwaitingSnapshot.set(linkGone(s.link.state));
			anchor(s.asOf, nowMs);
			dispatchTray({ type: 'calls', calls: s.calls, at: nowMs });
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
				tailgateAwaitingSnapshot.set(false);
				return;
			}
			tailgateState.update((s) => ({ ...s, link, node: d.node ?? null, event: d.event ?? null }));
			if (linkGone(link.state)) {
				tailgateAwaitingSnapshot.set(true);
			} else {
				// Live again without a hello on this socket (a stalled stream
				// that resumed, or a hello this browser missed): fetch the
				// server's mirror; it restores the chips.
				catchUpIfLive();
			}
			break;
		}
		case 'tailgate_roles': {
			const d = data as unknown as TailgateRolesMsg;
			if (!Array.isArray(d.roles)) return;
			tailgateState.update((s) => ({ ...s, roles: d.roles, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			catchUpIfLive();
			break;
		}
		case 'tailgate_presence': {
			const d = data as unknown as TailgatePresenceMsg;
			if (!Array.isArray(d.presence)) return;
			tailgateState.update((s) => ({ ...s, presence: upsertPresence(s.presence, d.presence), asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			catchUpIfLive();
			break;
		}
		case 'tailgate_calls': {
			const d = data as unknown as TailgateCallsMsg;
			if (!Array.isArray(d.calls)) return;
			tailgateState.update((s) => ({ ...s, calls: d.calls, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			dispatchTray({ type: 'calls', calls: d.calls, at: nowMs });
			catchUpIfLive();
			break;
		}
		case 'tailgate_phones': {
			const d = data as unknown as TailgatePhonesMsg;
			if (!Array.isArray(d.phones)) return;
			tailgateState.update((s) => ({ ...s, phones: d.phones, asOf: d.asOf || s.asOf }));
			anchor(d.asOf, nowMs);
			catchUpIfLive();
			break;
		}
		case 'tailgate_callfrom': {
			const d = data as unknown as TailgateCallFrom;
			if (typeof d.ref !== 'string' || typeof d.state !== 'string') return;
			lastCallFrom.set(d);
			dispatchTray({ type: 'callfrom', msg: d, calls: get(tailgateState).calls, at: nowMs });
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

/**
 * While chips wait for a fresh snapshot on a live link, fetch the server's
 * mirror. Called on a link that says live again and on every live frame,
 * so a failed refresh is retried by the next frame (the server sends
 * tailgate_link only when the state changes).
 */
function catchUpIfLive(): void {
	const st = get(tailgateState).link.state;
	if ((st === 'ok' || st === 'reconnecting') && get(tailgateAwaitingSnapshot) && !inFlight) {
		void refreshTailgateState();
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
		const next = normalizeState(s);
		tailgateState.set(next);
		tailgateAwaitingSnapshot.set(linkGone(next.link.state));
		anchor(s.asOf, nowMs);
		dispatchTray({ type: 'calls', calls: next.calls, at: nowMs });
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
 * Match suggestions someone has already been shown, per net (keys from
 * suggestionKey). The event chip badges the rest as new. Kept in
 * localStorage so a reload doesn't re-flag what was already reviewed;
 * loaded per net on first use.
 */
export const tailgateSeenSuggestions = writable<Map<string, Set<string>>>(new Map());

const SEEN_KEY = (netId: string) => `nymeria.tailgate.seenSuggestions.${netId}`;
const SEEN_MAX = 500;

function storage(): Storage | null {
	try {
		return globalThis.localStorage ?? null;
	} catch {
		return null;
	}
}

function loadSeen(netId: string): Set<string> {
	const raw = storage()?.getItem(SEEN_KEY(netId));
	if (!raw) return new Set();
	try {
		const list = JSON.parse(raw);
		return new Set(Array.isArray(list) ? list.filter((k): k is string => typeof k === 'string') : []);
	} catch {
		return new Set();
	}
}

/** The seen set for a net, loading it from storage on first use. */
export function seenSuggestionsFor(netId: string): Set<string> {
	const have = get(tailgateSeenSuggestions).get(netId);
	if (have) return have;
	const loaded = loadSeen(netId);
	if (loaded.size > 0) tailgateSeenSuggestions.update((m) => new Map(m).set(netId, loaded));
	return loaded;
}

/** Record that these suggestions were shown (the match sheet listed them). */
export function markSuggestionsSeen(netId: string, list: TailgateSuggestion[]): void {
	const cur = seenSuggestionsFor(netId);
	const fresh = list.map(suggestionKey).filter((k) => !cur.has(k));
	if (fresh.length === 0) return;
	const next = [...cur, ...fresh].slice(-SEEN_MAX);
	const set = new Set(next);
	tailgateSeenSuggestions.update((m) => new Map(m).set(netId, set));
	try {
		storage()?.setItem(SEEN_KEY(netId), JSON.stringify(next));
	} catch {
		/* storage full or blocked: the badge just comes back after a reload */
	}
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
	[tailgateState, tailgateNetLinks, tailgateAssociations, activeNet, checkIns, tailgateClock, phoneMinute, tailgateAwaitingSnapshot],
	([$s, $links, $assocs, $net, $cis, $clock, , $awaiting]): PhoneBook => {
		if (!$net) return emptyPhoneBook();
		return buildPhoneBook({
			state: $s,
			netLink: $links.get($net.id) ?? null,
			associations: $assocs.get($net.id) ?? [],
			checkIns: $cis,
			nowSec: tgNow($clock),
			fmt: phoneClock,
			awaitingSnapshot: $awaiting
		});
	}
);

/**
 * The one degraded-mode line for the active net (#131), shown above the
 * roster, the course list and the SAG dock; null when phone status can be
 * trusted, or when phones are off for this net altogether.
 */
export const tailgateDegradedLine = derived(
	[tailgateState, tailgateNetLinks, activeNet, phoneBook, tailgateAwaitingSnapshot],
	([$s, $links, $net, $book, $awaiting]): DegradedState | null => {
		if (!$net) return null;
		return degradedLine({
			link: $s.link,
			node: $s.node,
			awaitingSnapshot: $awaiting,
			fmt: phoneClock,
			netLinked: !!$links.get($net.id),
			phonesOn: $book.on
		});
	}
);

/** "13:05" in the browser's zone. */
export function phoneClock(iso: string): string {
	const d = new Date(iso);
	return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

// --- Click-to-call (#130) ---

/** Why Call can't work now (link down, no dial scope, phone system off), or null. */
export const callBlocked = derived(tailgateState, ($s) => callBlockedReason($s.link, $s.node));

/** The call tray: one call at a time for this user (callTray.ts). */
export const callTray = writable(idleTray());

export function dispatchTray(a: TrayAction): void {
	callTray.update((s) => trayReducer(s, a));
}

export interface CallRequestInput {
	netId: string;
	associationId: string;
	/** Open with the phone picker expanded ("Change phone"). */
	pickPhone?: boolean;
	/** The control that asked: the desktop popover anchors to it and focus returns to it. */
	anchor?: HTMLElement | null;
}

export type CallRequest = Required<CallRequestInput>;

/** The open call confirm (one at a time, app-wide), or null. */
export const callRequest = writable<CallRequest | null>(null);

/** A Call is inert this long after a click (the SAG dock's double-advance rule). */
export const CALL_INERT_MS = 1500;

let lastRequest: { key: string; at: number } | null = null;

/**
 * Open the call confirm. A repeat for the same station within CALL_INERT_MS
 * is a double click and is ignored, whichever control asked (roster button,
 * SAG dock menu, palette D). "Change phone" (pickPhone) always opens.
 */
export function requestCall(r: CallRequestInput, nowMs = Date.now()): void {
	const key = `${r.netId}\u0000${r.associationId}`;
	if (!r.pickPhone && lastRequest && lastRequest.key === key && nowMs - lastRequest.at < CALL_INERT_MS) return;
	lastRequest = { key, at: nowMs };
	callRequest.set({ netId: r.netId, associationId: r.associationId, pickPhone: r.pickPhone ?? false, anchor: r.anchor ?? null });
}

export function closeCallRequest(): void {
	callRequest.set(null);
}

/** The "My Tailgate phone" editor (user menu) is open. */
export const myPhoneEditor = writable(false);

/** What the last dial was, for "Try again". */
let lastDial: { target: CallTarget; from: string } | null = null;

/**
 * Ask Tailgate (through Nymeria's server) to ring `from`, then the role.
 * The tray follows: progress arrives as tailgate_callfrom for this user
 * only. Never throws; a refusal shows in the tray with the server's copy.
 */
export async function placeCall(target: CallTarget, from: string): Promise<boolean> {
	lastDial = { target, from };
	dispatchTray({ type: 'dial', target, from, at: Date.now() });
	try {
		const res = await api.tailgateCall(target.netId, target.associationId, from);
		dispatchTray({ type: 'accepted', ref: res.ref, ringTimeout: res.ringTimeout, at: Date.now() });
		return true;
	} catch (e) {
		if (e instanceof ApiError) {
			const code = typeof e.body.code === 'string' ? e.body.code : '';
			const ref = typeof e.body.ref === 'string' ? e.body.ref : undefined; // dial_unknown keeps following it
			dispatchTray({ type: 'refused', code, message: e.message, ref, at: Date.now() });
		} else {
			dispatchTray({ type: 'refused', code: 'offline', message: "Couldn't reach Nymeria's server: use the radio.", at: Date.now() });
		}
		return false;
	}
}

/** "Try again": the last call, same phone. */
export async function retryCall(): Promise<boolean> {
	if (!lastDial) return false;
	return placeCall(lastDial.target, lastDial.from);
}

/** The target and phone of the last dial (for "Change phone"). */
export function lastCallTarget(): CallTarget | null {
	return lastDial?.target ?? null;
}

/** Fetch the remembered phone (Operator+). A refusal keeps what we have. */
export async function loadMyPhone(): Promise<void> {
	try {
		const v = await api.myPhone();
		myPhone.set({ callsign: v.callsign ?? '', extension: v.extension ?? null, canRemember: !!v.canRemember });
	} catch {
		// 403 for Observer/Plotter, or offline.
	}
}

/** Remember a phone for the operator's call sign ('' forgets). Errors propagate. */
export async function rememberMyPhone(extension: string): Promise<void> {
	const v = await api.setMyPhone(extension);
	myPhone.set({ callsign: v.callsign ?? '', extension: v.extension ?? null, canRemember: !!v.canRemember });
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
	tailgateAwaitingSnapshot.set(false);
	tailgateNetLinks.set(new Map());
	tailgateAssociations.set(new Map());
	tailgateBoardUrl.set('');
	tailgateMatchSheet.set(null);
	tailgateSeenSuggestions.set(new Map());
	myPhone.set({ callsign: '', extension: null, canRemember: false });
	lastCallFrom.set(null);
	callTray.set(idleTray());
	callRequest.set(null);
	myPhoneEditor.set(false);
	lastDial = null;
	lastRequest = null;
}
