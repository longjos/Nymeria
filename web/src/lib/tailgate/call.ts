// Click-to-call (#130): who can be called and from which phone. Pure: no
// stores, no DOM. Nymeria dials role numbers only; a seat (resolve.ts) is
// the thing a Call button or a typed "call sag 2" names.
import type { TailgateCall, TailgateLinkView, TailgateNode, TailgatePhone, TailgatePresence, TailgateRole } from '#lib/types.js';
import type { Seat } from './resolve.js';
import type { CallTarget } from './callTray.js';
import { baseCall, normalizeTactical } from './match.js';
import { isRinging } from './status.js';

/** "SAG 2 · 1012". */
export function seatCallLabel(seat: Seat): string {
	const r = seat.role;
	return r ? `${r.name} · ${r.number}` : seat.association.roleName;
}

/** Who answers for a role, for "On call with SAG 2 · 1012 (Rosa Diaz)". */
function holderName(r: TailgateRole): string {
	const h = r.holder;
	if (!h) return '';
	if (h.kind === 'outside') return h.label ?? '';
	return (h.operator ?? '').trim() || (h.callsign ?? '').trim().toUpperCase();
}

/** The tray's view of a seat, or null when its role left the event. */
export function callTargetOf(netId: string, seat: Seat): CallTarget | null {
	const r = seat.role;
	if (!r) return null;
	return { netId, associationId: seat.association.id, roleName: r.name, roleNumber: r.number, holder: holderName(r) };
}

/**
 * Seats a typed target names ("sag 2", "1012", "REST3", "KD4VVC"), most
 * exact first: a role number, a role name, a tactical call, a station call
 * sign (device included), then a base call shared by one seat only. Seats
 * whose role left the event can't be called and are never returned.
 */
export function findCallTargets(target: string, seats: Seat[]): Seat[] {
	const raw = (target ?? '').trim();
	if (!raw) return [];
	const live = seats.filter((s) => s.role !== null);
	const norm = normalizeTactical(raw);
	const upper = raw.toUpperCase();
	const base = baseCall(upper);
	const tiers: ((s: Seat) => boolean)[] = [
		(s) => /^\d+$/.test(raw) && s.role!.number === raw,
		(s) => norm !== '' && normalizeTactical(s.role!.name) === norm,
		(s) => norm !== '' && !!s.checkIn && normalizeTactical(s.checkIn.tacticalCall ?? '') === norm,
		(s) => s.trackerCalls.includes(upper)
	];
	for (const t of tiers) {
		const hits = live.filter(t);
		if (hits.length > 0) return hits;
	}
	const byBase = live.filter((s) => s.trackerCalls.some((c) => baseCall(c) === base));
	const distinct = new Set(byBase.map((s) => s.checkIn?.id ?? s.association.id));
	return distinct.size === 1 ? byBase : [];
}

export type PhoneOptionState = 'ok' | 'down' | 'busy';

export interface PhoneOption {
	number: string;
	name: string;
	/** "your callsign", "NET CTRL phone" or "". */
	hint: string;
	state: PhoneOptionState;
}

export interface CandidatesInput {
	phones: TailgatePhone[];
	roles: TailgateRole[];
	presence: TailgatePresence[];
	calls: TailgateCall[];
	/** The signed-in operator's call sign ('' when they have none). */
	callsign: string;
}

function busyNumbers(calls: TailgateCall[]): Set<string> {
	return new Set(calls.flatMap((c) => c.parties ?? []).filter((p) => !isRinging(p.state)).map((p) => p.number));
}

function phoneState(number: string, presence: TailgatePresence[], busy: Set<string>): PhoneOptionState {
	if (busy.has(number)) return 'busy';
	return presence.some((p) => p.number === number && p.state === 'offline') ? 'down' : 'ok';
}

/**
 * Phones the operator might be at, best guess first: a phone Tailgate has
 * under their call sign, then a phone holding a role they hold, then every
 * other phone by number. Turned-off phones can't ring and are left out.
 */
export function myPhoneCandidates(i: CandidatesInput): PhoneOption[] {
	const me = baseCall(i.callsign);
	const busy = busyNumbers(i.calls);
	const roleOf = new Map<string, string>();
	if (me) {
		for (const r of i.roles) {
			const h = r.holder;
			if (h && h.kind === 'extension' && h.extension && baseCall(h.callsign ?? '') === me && !roleOf.has(h.extension)) {
				roleOf.set(h.extension, r.name);
			}
		}
	}
	const rank = (p: TailgatePhone) => {
		if (me && baseCall(p.operatorCallsign ?? '') === me) return 0;
		return roleOf.has(p.number) ? 1 : 2;
	};
	return i.phones
		.filter((p) => p.enabled)
		.map((p) => ({ p, rank: rank(p) }))
		.sort((a, b) => a.rank - b.rank || a.p.number.localeCompare(b.p.number, undefined, { numeric: true }))
		.map(({ p, rank }) => ({
			number: p.number,
			name: p.name,
			hint: rank === 0 ? 'your callsign' : rank === 1 ? `${roleOf.get(p.number)} phone` : '',
			state: phoneState(p.number, i.presence, busy)
		}));
}

/** Search "2xxx or name": number prefix or name substring. */
export function filterPhoneOptions(options: PhoneOption[], query: string): PhoneOption[] {
	const q = (query ?? '').trim().toLowerCase();
	if (!q) return options;
	return options.filter((o) => o.number.startsWith(q) || o.name.toLowerCase().includes(q));
}

export interface MyPhoneProblem {
	key: 'down' | 'off' | 'missing' | 'busy';
	/** Shown in the confirm, in error text: "Your phone 2101 is DOWN: pick another". */
	text: string;
}

/** Why the remembered phone can't take a call now, or null. */
export function myPhoneProblem(
	extension: string,
	src: { phones: TailgatePhone[]; presence: TailgatePresence[]; calls: TailgateCall[] }
): MyPhoneProblem | null {
	const ext = (extension ?? '').trim();
	if (!ext) return null;
	const p = src.phones.find((x) => x.number === ext);
	if (!p) return { key: 'missing', text: `Your phone ${ext} isn't on Tailgate: pick another` };
	if (!p.enabled) return { key: 'off', text: `Your phone ${ext} is turned off in Tailgate: pick another` };
	switch (phoneState(ext, src.presence, busyNumbers(src.calls))) {
		case 'down':
			return { key: 'down', text: `Your phone ${ext} is DOWN: pick another` };
		case 'busy':
			return { key: 'busy', text: `Your phone ${ext} is on another call: pick another` };
		default:
			return null;
	}
}

/**
 * Why Call can't work right now (the disabled button's name suffix and
 * tooltip), or null. A reconnecting link still dials: the request goes
 * out on its own connection.
 */
export function callBlockedReason(link: TailgateLinkView, node: TailgateNode | null): string | null {
	if (!link.linked || (link.state !== 'ok' && link.state !== 'reconnecting')) return 'Tailgate unreachable: use the radio';
	if (!link.scopes.includes('dial')) return "Tailgate doesn't let this app ring phones";
	if (node && node.pbxUp === false) return "Tailgate's phone system is offline: use the radio net";
	return null;
}
