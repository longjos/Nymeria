// Phone status chips (#129): what a chip says, how it is named for screen
// readers, and the per-net "phone book" every placement reads (roster,
// station detail, map, course, SAG dock, agency summary, palette). The
// status itself always comes from status.ts (Tailgate's own rules); this
// module only presents it. Pure: no stores.
//
// Colour (02-ui.md §2.4), measured on --color-surface #16213e with the
// app.css tokens (the AA test below re-checks them from app.css):
//   DOWN       text --color-error-text #fa7a6a  6.1:1, outline --color-error 4.2:1 (never filled: ride red is one tier)
//   Not up     --color-on-warning #000 on --color-warning #f59e0b fill  9.8:1 (fill on surface 7.4:1)
//   Needs someone  --color-warning text 7.4:1 + warning outline
//   On call / Ringing / Outside  --color-text #eee  13.7:1, solid / dashed / dashed outline
//   Ready      --color-success #4ade80  9.1:1, no frame
//   Unknown / Not heard / No phone / Off / ☎ ?  --color-text-muted #aaa  6.8:1, italic
import type { NetCheckIn, NetEventLink, PhoneStatus, PhoneStatusKey, TailgateAssociation, TailgateHolder, TailgateState } from '#lib/types.js';
import { roleStatus } from './status.js';
import { baseCall } from './match.js';
import { degradedState } from './degraded.js';
import { phonesOn, seatsForNet, seatForCheckIn, seatForStation, seatsForCheckpoint, type Seat } from './resolve.js';

/** A chip's look: a status key, or `stale` ("☎ ?": link down / phone system offline). */
export type ChipKey = PhoneStatusKey | 'stale';

export interface PhoneChipView {
	/** Association id: stable key for lists. */
	id: string;
	roleName: string;
	roleNumber: string;
	key: ChipKey;
	/** "☎✕", "☎!", "☎✓" or "☎". */
	glyph: string;
	/** "DOWN 4m", "Ready", "?" when degraded. */
	word: string;
	status: PhoneStatus;
	degraded: boolean;
	/** Who holds the role in Tailgate: "Rosa Diaz (KF4XYZ)", "COUNTY EOC", "". */
	holder: string;
	/** Visible text with the role: "☎✓ SAG 2 · Ready" / "☎ ?". */
	label: string;
	/** Map tooltip suffix: "☎ SAG 2 · Ready". */
	tip: string;
	/** Accessible name: "Tailgate phone for SAG 2, 1012: Ready, as of 13:05". */
	aria: string;
	/** Problem-only map badge. */
	badge: 'down' | 'not_up' | 'on_call' | null;
}

const GLYPHS: Partial<Record<ChipKey, string>> = { down: '☎✕', not_up: '☎!', ready: '☎✓' };

export function chipGlyph(key: ChipKey): string {
	return GLYPHS[key] ?? '☎';
}

function minutes(sec: number): number {
	return Math.max(0, Math.floor(sec / 60));
}

function shortAge(sec: number): string {
	const m = minutes(sec);
	return m < 60 ? `${m}m` : `${Math.floor(m / 60)}h`;
}

function longAge(sec: number): string {
	const m = minutes(sec);
	if (m < 60) return `${m} minute${m === 1 ? '' : 's'}`;
	const h = Math.floor(m / 60);
	return `${h} hour${h === 1 ? '' : 's'}`;
}

/** Ages only on DOWN and Not up ("DOWN 4m", "Not up 12m"); Tailgate's clock. */
function aged(s: PhoneStatus, nowSec: number): { word: string; spoken: string } {
	const showAge = (s.key === 'down' && s.word === 'DOWN') || s.key === 'not_up';
	if (!showAge || !s.since || !nowSec || nowSec < s.since) return { word: s.word, spoken: s.word };
	const d = nowSec - s.since;
	return { word: `${s.word} ${shortAge(d)}`, spoken: `${s.word} for ${longAge(d)}` };
}

export function holderText(h: TailgateHolder | null | undefined): string {
	if (!h) return '';
	if (h.kind === 'outside') return h.label || 'an outside number';
	const name = (h.operator ?? '').trim();
	const call = (h.callsign ?? '').trim().toUpperCase();
	if (name && call) return `${name} (${call})`;
	return name || call;
}

/**
 * Whether Tailgate's holder is someone other than the check-in's operator
 * (then the roster shows "Phone: Ken Ito (KF4XYZ)"; Nymeria's own names
 * are never changed).
 */
export function holderDiffers(h: TailgateHolder | null | undefined, ci: Pick<NetCheckIn, 'callsign' | 'operatorName'>): boolean {
	if (!h) return false;
	if (h.kind === 'outside') return true;
	const call = (h.callsign ?? '').trim();
	if (call && baseCall(call) === baseCall(ci.callsign)) return false;
	const name = (h.operator ?? '').trim().toLowerCase();
	const ciName = (ci.operatorName ?? '').trim().toLowerCase();
	if (name && ciName && (name === ciName || name.startsWith(ciName + ' ') || ciName.startsWith(name + ' '))) return false;
	return !!(call || name);
}

export interface ChipOptions {
	/** Why every chip is "☎ ?" right now, or null. */
	degraded: string | null;
	/** "13:05": time of the last thing Tailgate said ('' to leave out). */
	asOf: string;
	/** Tailgate's clock now (unix s) for ages. */
	nowSec: number;
}

export function buildChip(seat: Seat, status: PhoneStatus, o: ChipOptions): PhoneChipView | null {
	const r = seat.role;
	if (!r) return null;
	const who = `Tailgate phone for ${r.name}, ${r.number}`;
	const base = { id: seat.association.id, roleName: r.name, roleNumber: r.number, status, holder: holderText(r.holder) };
	if (o.degraded) {
		return {
			...base,
			key: 'stale',
			glyph: '☎',
			word: '?',
			degraded: true,
			label: '☎ ?',
			tip: `☎ ${r.name} · ?`,
			aria: `${who}: status unknown, ${o.degraded}`,
			badge: null
		};
	}
	const a = aged(status, o.nowSec);
	const glyph = chipGlyph(status.key);
	const badge = status.key === 'down' || status.key === 'not_up' || status.key === 'on_call' ? status.key : null;
	return {
		...base,
		key: status.key,
		glyph,
		word: a.word,
		degraded: false,
		label: `${glyph} ${r.name} · ${a.word}`,
		tip: `☎ ${r.name} · ${a.word}`,
		aria: `${who}: ${a.spoken}${o.asOf ? `, as of ${o.asOf}` : ''}`,
		badge
	};
}

/** Lower is more urgent: the order a check-in's several roles compete in. */
const CHIP_SEVERITY: Record<ChipKey, number> = {
	down: 0,
	not_up: 1,
	unstaffed: 2,
	stale: 3,
	unknown: 4,
	on_call: 5,
	ringing: 6,
	outside: 7,
	ready: 8,
	off: 9
};

export interface PhoneBook {
	/** Chips show for this net at all. */
	on: boolean;
	seats: Seat[];
	chips: PhoneChipView[];
	forCheckIn(checkInId: string): PhoneChipView | null;
	forStation(callsign: string): PhoneChipView | null;
	forCheckpoint(checkpointId: string): PhoneChipView[];
	seatForCheckIn(checkInId: string): Seat | null;
	seatForStation(callsign: string): Seat | null;
}

export function emptyPhoneBook(): PhoneBook {
	return {
		on: false,
		seats: [],
		chips: [],
		forCheckIn: () => null,
		forStation: () => null,
		forCheckpoint: () => [],
		seatForCheckIn: () => null,
		seatForStation: () => null
	};
}

export interface PhoneBookInput {
	state: TailgateState;
	netLink: NetEventLink | null;
	associations: TailgateAssociation[];
	checkIns: NetCheckIn[];
	/** Tailgate's clock now (tgNow()). */
	nowSec: number;
	/** Formats a Nymeria ISO time as "13:05". */
	fmt: (iso: string) => string;
	/**
	 * The link was down (or Nymeria restarted) and no fresh hello snapshot
	 * has come since: every chip stays "☎ ?" until it does (#131).
	 */
	awaitingSnapshot?: boolean;
}

function hhmm(iso: string): string {
	const d = new Date(iso);
	return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

/** Every chip for one net. Empty (on: false) unless phonesOn(). */
export function buildPhoneBook(i: PhoneBookInput): PhoneBook {
	const s = i.state;
	const on = phonesOn({
		appLinked: s.link.linked,
		linkState: s.link.state,
		heard: s.receivedAt !== null || s.link.lastHelloAt !== null,
		onAir: s.event,
		netLink: i.netLink
	});
	if (!on) return emptyPhoneBook();
	const fmt = i.fmt ?? hhmm;
	const asOf = s.link.lastFrameAt ? fmt(s.link.lastFrameAt) : '';
	// System-wide states (link down, connecting, catching up, phone system
	// offline) are said once, in a line above the list (degraded.ts); every
	// chip collapses to "☎ ?" so rows keep their layout.
	const degraded = degradedState({ link: s.link, node: s.node, awaitingSnapshot: i.awaitingSnapshot, fmt })?.chipReason ?? null;

	const seats = seatsForNet({ associations: i.associations, roles: s.roles, checkIns: i.checkIns });
	const bySeat = new Map<string, PhoneChipView>();
	const chips: PhoneChipView[] = [];
	for (const seat of seats) {
		if (!seat.role) continue;
		const status = roleStatus(seat.role, s, i.nowSec);
		const chip = buildChip(seat, status, { degraded, asOf, nowSec: i.nowSec });
		if (!chip) continue;
		bySeat.set(seat.association.id, chip);
		chips.push(chip);
	}
	const chipOf = (seat: Seat | null) => (seat ? (bySeat.get(seat.association.id) ?? null) : null);
	// One chip per check-in / station: when it holds several roles, the most
	// severe one (a DOWN on a second role is never hidden behind a Ready).
	const worstOf = (match: (seat: Seat) => boolean): PhoneChipView | null => {
		let best: PhoneChipView | null = null;
		for (const seat of seats) {
			if (!match(seat)) continue;
			const c = chipOf(seat);
			if (c && (!best || CHIP_SEVERITY[c.key] < CHIP_SEVERITY[best.key])) best = c;
		}
		return best;
	};
	return {
		on,
		seats,
		chips,
		forCheckIn: (id) => (id ? worstOf((x) => x.checkIn?.id === id) : null),
		forStation: (cs) => {
			const seat = seatForStation(seats, cs);
			const id = seat?.checkIn?.id;
			return id ? worstOf((x) => x.checkIn?.id === id) : chipOf(seat);
		},
		forCheckpoint: (id) => seatsForCheckpoint(seats, id).map((x) => chipOf(x)).filter((c): c is PhoneChipView => c !== null),
		seatForCheckIn: (id) => seatForCheckIn(seats, id),
		seatForStation: (cs) => seatForStation(seats, cs)
	};
}

/** Suffix for an accessible name that already names the place: ", phone Ready". */
export function phoneSpeech(chips: Pick<PhoneChipView, 'roleName' | 'word' | 'degraded'>[]): string {
	const word = (c: Pick<PhoneChipView, 'word' | 'degraded'>) => (c.degraded ? 'status unknown' : c.word);
	if (chips.length === 0) return '';
	if (chips.length === 1) return `, phone ${word(chips[0])}`;
	return `, phones ${chips.map((c) => `${c.roleName} ${word(c)}`).join(', ')}`;
}

export interface PhoneCounts {
	ready: number;
	onCall: number;
	ringing: number;
	down: number;
	notUp: number;
	unstaffed: number;
	unknown: number;
	outside: number;
	off: number;
}

export function phoneCounts(chips: Pick<PhoneChipView, 'key'>[]): PhoneCounts {
	const c: PhoneCounts = { ready: 0, onCall: 0, ringing: 0, down: 0, notUp: 0, unstaffed: 0, unknown: 0, outside: 0, off: 0 };
	for (const x of chips) {
		switch (x.key) {
			case 'ready': c.ready++; break;
			case 'on_call': c.onCall++; break;
			case 'ringing': c.ringing++; break;
			case 'down': c.down++; break;
			case 'not_up': c.notUp++; break;
			case 'unstaffed': c.unstaffed++; break;
			case 'outside': c.outside++; break;
			case 'off': c.off++; break;
			default: c.unknown++;
		}
	}
	return c;
}

/** "Phones: 11 ready · 1 on call · 1 DOWN"; '' when there are no chips. */
export function phoneSummary(c: PhoneCounts): string {
	const parts: string[] = [];
	if (c.ready) parts.push(`${c.ready} ready`);
	if (c.onCall) parts.push(`${c.onCall} on call`);
	if (c.ringing) parts.push(`${c.ringing} ringing`);
	if (c.down) parts.push(`${c.down} DOWN`);
	if (c.notUp) parts.push(`${c.notUp} not up`);
	if (c.unstaffed) parts.push(`${c.unstaffed} ${c.unstaffed === 1 ? 'needs' : 'need'} someone`);
	if (c.unknown) parts.push(`${c.unknown} unknown`);
	if (c.outside) parts.push(`${c.outside} outside`);
	if (c.off) parts.push(`${c.off} off`);
	return parts.length ? `Phones: ${parts.join(' · ')}` : '';
}

// --- contrast (WCAG 2.x) -------------------------------------------------

function lum(hex: string): number {
	let h = hex.replace('#', '');
	if (h.length === 3) h = h.split('').map((c) => c + c).join('');
	const ch = [0, 2, 4].map((i) => parseInt(h.slice(i, i + 2), 16) / 255).map((v) => (v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4));
	return 0.2126 * ch[0] + 0.7152 * ch[1] + 0.0722 * ch[2];
}

export function contrastRatio(a: string, b: string): number {
	const [x, y] = [lum(a), lum(b)].sort((m, n) => n - m);
	return (x + 0.05) / (y + 0.05);
}

/** Token pairs PhoneChip.svelte uses; text needs 4.5:1, outlines and fills 3:1. */
export const CHIP_TOKEN_PAIRS: { what: string; fg: string; bg: string; min: number }[] = [
	{ what: 'DOWN text', fg: '--color-error-text', bg: '--color-surface', min: 4.5 },
	{ what: 'DOWN outline', fg: '--color-error', bg: '--color-surface', min: 3 },
	{ what: 'Not up text on fill', fg: '--color-on-warning', bg: '--color-warning', min: 4.5 },
	{ what: 'Not up fill', fg: '--color-warning', bg: '--color-surface', min: 3 },
	{ what: 'Needs someone', fg: '--color-warning', bg: '--color-surface', min: 4.5 },
	{ what: 'On call / Ringing / Outside', fg: '--color-text', bg: '--color-surface', min: 4.5 },
	{ what: 'Ready', fg: '--color-success', bg: '--color-surface', min: 4.5 },
	{ what: 'Unknown / Not heard / ☎ ?', fg: '--color-text-muted', bg: '--color-surface', min: 4.5 }
];
