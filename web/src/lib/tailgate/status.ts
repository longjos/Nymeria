// A role's phone status in Tailgate's own words (apps.md §7.3). A faithful
// port of Tailgate's web/src/lib/rolestatus.ts `roleStatusWith` read
// through web/src/lib/appsnap.ts `statusFromSnapshot` (Tailgate 843e779,
// unchanged at ca66b76), working on Nymeria's camelCase view of the
// snapshot. Rule order and words follow the Tailgate code exactly;
// testdata/role_status_cases.json (ca66b76) proves it. Rule 12 needs both
// clocks: "Not up" only when started_at ≠ 0 and as_of ≠ 0 (apps.md §7.3).
//
// Differences that cannot change {key, word}:
// - the vacancy sentence uses the snapshot's `next` (an app has no ring
//   groups), as appsnap's hops() over snapshot roles would;
// - outside-holder sentences are Nymeria's own (Tailgate's outsideinfo.ts
//   is not part of the contract); the state → {key, word} map is rule 4.
//
// Pure: no stores, no clock. Callers pass Tailgate's clock (tgNow()).
import type {
	PhoneStatus,
	TailgateCall,
	TailgateNode,
	TailgatePhone,
	TailgatePresence,
	TailgateRole
} from '#lib/types.js';

/** Five minutes: a held phone not heard this long after it could have is "Not up". */
export const NOT_UP_AFTER = 300;

/** The parts of the mirror status needs. `asOf` is Tailgate's clock (unix s). */
export interface StatusSource {
	node: TailgateNode | null;
	roles: TailgateRole[];
	presence: TailgatePresence[];
	calls: TailgateCall[];
	phones: TailgatePhone[];
	asOf: number;
}

/** Tailgate's callmap isRinging: a party still ringing; anything else is answered. */
export function isRinging(state: string): boolean {
	return (state ?? '').toLowerCase() === 'ringing';
}

interface Input {
	pbxUp: boolean | null;
	busy: Set<string>;
	ringing: Set<string>;
	presenceOf: (n: string) => TailgatePresence | undefined;
	now: number;
	nodeStartedAt: number | null;
	extOff: (n: string) => boolean;
}

function vacancySentence(r: TailgateRole): string {
	const next = (r.next ?? '').trim();
	if (!next) return 'Nobody holds it, and nothing is set up after it: callers hear "nobody available".';
	return `Nobody holds it: calls go to ${next}.`;
}

/** apps.md §7.3 rule 4: an outside holder's own state. */
function outsideState(state: string, label: string, since: number): PhoneStatus {
	const name = label || 'An outside number';
	switch (state) {
		case 'up':
			return { key: 'outside', word: 'Outside', detail: `Held by an outside number: calls go to ${name}.` };
		case 'down':
			return { key: 'down', word: 'DOWN', detail: `${name}: every line to it is down.`, since: since || undefined };
		case 'not_up':
			return { key: 'not_up', word: 'Not up', detail: `${name}: its line has not come up.`, since: since || undefined };
		case 'off':
			return { key: 'off', word: 'Off', detail: `${name} is turned off: calls ring nobody.` };
		default:
			return { key: 'unknown', word: 'Unknown', detail: `${name}: Tailgate can't tell whether its line is up.` };
	}
}

function statusWith(r: TailgateRole, s: Input): PhoneStatus {
	const h = r.holder;
	// Held by an outside number: its calls and its own state, never presence.
	if (h && h.kind === 'outside') {
		if (s.pbxUp === false) return { key: 'unknown', word: 'Unknown', detail: 'Phone system offline: calls are not ringing.' };
		const label = h.label ?? '';
		if (s.busy.has(r.number)) return { key: 'on_call', word: 'On call', detail: label || 'On a call now.' };
		if (s.ringing.has(r.number)) return { key: 'ringing', word: 'Ringing', detail: label || 'Ringing now.' };
		return outsideState(h.state ?? 'unknown', label, h.since);
	}
	// An outside line with nobody behind it rings nothing: Off, never a gap.
	if (r.kind === 'outside_line') return { key: 'off', word: 'Off', detail: 'Rings no outside number. An admin can pick one.' };
	if (!h) return { key: 'unstaffed', word: 'Needs someone', detail: vacancySentence(r) };
	// appsnap roleFromSnapshot: only an `extension` holder has a number.
	const ext = h.kind === 'extension' ? (h.extension ?? '') : '';
	const startedAt = h.since;
	if (ext && s.extOff(ext)) {
		return {
			key: 'down',
			word: 'Number off',
			detail: `Its number (${ext}) is turned off, so calls ring nobody. Give the role to someone or release it.`
		};
	}
	if (s.pbxUp === false) return { key: 'unknown', word: 'Unknown', detail: 'Phone system offline: calls are not ringing.' };
	if (s.busy.has(r.number) || (ext && s.busy.has(ext))) return { key: 'on_call', word: 'On call', detail: 'On a call now.' };
	if (s.ringing.has(r.number) || (ext && s.ringing.has(ext))) return { key: 'ringing', word: 'Ringing', detail: 'Ringing now.' };
	if (!ext) {
		return { key: 'unknown', word: 'No phone', detail: 'Held by a person with no phone number, so calls have nowhere to ring.' };
	}
	const p = s.presenceOf(ext);
	if (!p || p.state === 'unknown') {
		const from = Math.max(startedAt, s.nodeStartedAt ?? 0);
		// Rule 12 (ca66b76): started_at ≠ 0 and as_of ≠ 0, else Not heard
		// (rolestatus.ts's truthiness guard, which also covers null).
		if (s.pbxUp && s.now && s.nodeStartedAt && s.now - from > NOT_UP_AFTER) {
			return {
				key: 'not_up',
				word: 'Not up',
				detail: `Its phone (${ext}) has not come up since ${s.nodeStartedAt > startedAt ? 'this node started' : 'it took the role'}.`,
				since: from
			};
		}
		return { key: 'unknown', word: 'Not heard', detail: `Waiting for its phone (${ext}) to come up.` };
	}
	if (p.state === 'offline') {
		return { key: 'down', word: 'DOWN', detail: `Its phone (${ext}) is not registered.`, since: p.since || p.lastSeen || undefined };
	}
	return { key: 'ready', word: 'Ready', detail: `Its phone (${ext}) is registered.`, since: p.lastSeen || undefined };
}

function inputFrom(src: StatusSource, now: number): Input {
	const parties = src.calls.flatMap((c) => c.parties ?? []);
	const presence = new Map(src.presence.map((p) => [p.number, p]));
	return {
		pbxUp: src.node ? src.node.pbxUp : null,
		busy: new Set(parties.filter((p) => !isRinging(p.state)).map((p) => p.number)),
		ringing: new Set(parties.filter((p) => isRinging(p.state)).map((p) => p.number)),
		presenceOf: (n) => presence.get(n),
		now,
		nodeStartedAt: src.node ? src.node.startedAt : null,
		extOff: (n) => src.phones.some((p) => p.number === n && !p.enabled)
	};
}

/**
 * Status of one role. `now` is Tailgate's clock (unix s); it defaults to
 * the snapshot's `asOf`, as Tailgate's own fixture runner does.
 */
export function roleStatus(r: TailgateRole, src: StatusSource, now: number = src.asOf): PhoneStatus {
	return statusWith(r, inputFrom(src, now));
}

/** Status of the role numbered `number`, or null when it isn't in the snapshot. */
export function statusFromView(src: StatusSource, number: string, now: number = src.asOf): PhoneStatus | null {
	const r = src.roles.find((x) => x.number === number);
	return r ? roleStatus(r, src, now) : null;
}
