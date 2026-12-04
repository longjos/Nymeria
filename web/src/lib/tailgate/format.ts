// Pure text for the Tailgate settings section and the link pill (#124,
// #125): code entry, the check number, the lock line, link ages and the
// pill's label and accessible sentence. Copy follows 02-ui.md §2.1; the
// revoked sentence follows apps.md §5.3 (the contract wins).
import { ApiError } from '#lib/api.js';
import type { TailgateEvent, TailgateLinkState, TailgateLinkView, TailgatePeer } from '#lib/types.js';

export type CodeGroups = [string, string, string];

/** Digits only. */
export function codeDigits(text: string): string {
	return text.replace(/\D+/g, '');
}

/** A pasted pairing code ("4821 9133-0672") as three groups, or null unless it has exactly 12 digits. */
export function parseCodePaste(text: string): CodeGroups | null {
	const d = codeDigits(text);
	if (d.length !== 12) return null;
	return [d.slice(0, 4), d.slice(4, 8), d.slice(8, 12)];
}

/**
 * Type or paste `text` into box `index`: a full 12-digit code fills every
 * box wherever it lands; otherwise digits replace that box and run on into
 * the next ones. `focus` is the box that should have focus afterwards.
 */
export function fillCode(groups: CodeGroups, index: number, text: string): { groups: CodeGroups; focus: number } {
	const full = parseCodePaste(text);
	if (full) return { groups: full, focus: 2 };
	const out: CodeGroups = [...groups];
	let d = codeDigits(text);
	let i = index;
	out[i] = d.slice(0, 4);
	d = d.slice(4);
	while (d.length > 0 && i < 2) {
		i++;
		out[i] = d.slice(0, 4);
		d = d.slice(4);
	}
	const focus = out[i].length === 4 && i < 2 ? i + 1 : i;
	return { groups: out, focus };
}

export function codeComplete(groups: CodeGroups): boolean {
	return groups.every((g) => /^\d{4}$/.test(g));
}

/** "849 423" → "Check number 8 4 9, 4 2 3" so screen readers read it digit by digit. */
export function checkNumberAria(check: string): string {
	const d = codeDigits(check);
	const groups = d.length === 6 ? [d.slice(0, 3), d.slice(3)] : check.trim().split(/\s+/);
	return 'Check number ' + groups.map((g) => g.split('').join(' ')).join(', ');
}

/** The lock line: glyph plus word, never the icon alone. Plain is a choice, not a fault. */
export function lockLine(t: { encrypted: boolean; certPin: string }): string {
	if (!t.encrypted) return '🔓 Plain HTTP';
	return t.certPin ? `🔒 Encrypted · certificate ${t.certPin}` : '🔒 Encrypted';
}

/** "8s" / "4m" / "2h". */
export function shortAge(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	if (s < 60) return `${s}s`;
	const m = Math.floor(s / 60);
	if (m < 60) return `${m}m`;
	return `${Math.floor(m / 60)}h`;
}

function plural(n: number, unit: string): string {
	return `${n} ${unit}${n === 1 ? '' : 's'}`;
}

/** "8 seconds" / "4 minutes" / "2 hours". */
export function longAge(ms: number): string {
	const s = Math.max(0, Math.floor(ms / 1000));
	if (s < 60) return plural(s, 'second');
	const m = Math.floor(s / 60);
	if (m < 60) return plural(m, 'minute');
	return plural(Math.floor(m / 60), 'hour');
}

export type PillTone = 'amber' | 'error';

export interface PillView {
	label: string;
	tone: PillTone;
	/** Accessible name: a full sentence. */
	sentence: string;
}

/**
 * The header pill, or null when there is nothing to say: no link, healthy,
 * or still connecting (the server turns connecting into down after 10 s).
 * `actionable` adds the settings hint (admins, who can click through).
 */
export function pillView(link: TailgateLinkView, nowMs: number, actionable: boolean): PillView | null {
	if (!link.linked) return null;
	const hint = actionable ? ' Open Tailgate settings.' : '';
	const last = link.lastFrameAt ? Date.parse(link.lastFrameAt) : NaN;
	const known = !Number.isNaN(last);
	const age = known ? nowMs - last : 0;
	switch (link.state) {
		case 'reconnecting':
			return {
				label: known ? `☎ TAILGATE ${shortAge(age)}` : '☎ TAILGATE',
				tone: 'amber',
				sentence: known
					? `Tailgate link reconnecting: last heard ${longAge(age)} ago.${hint}`
					: `Tailgate link reconnecting.${hint}`
			};
		case 'down':
			return {
				label: known ? `☎ TAILGATE DOWN ${shortAge(age)}` : '☎ TAILGATE DOWN',
				tone: 'error',
				sentence: known
					? `Tailgate link down: last heard ${longAge(age)} ago.${hint}`
					: `Tailgate link down: not heard since Nymeria started.${hint}`
			};
		case 'revoked':
			return {
				label: '☎ TAILGATE STOPPED',
				tone: 'error',
				sentence: `Tailgate link stopped: Tailgate doesn't know this link any more.${hint}`
			};
		case 'stopped':
			return {
				label: '☎ TAILGATE STOPPED',
				tone: 'error',
				sentence:
					link.stopReason === 'cert_changed'
						? `Tailgate link stopped: Tailgate's certificate changed.${hint}`
						: `Tailgate link stopped.${hint}`
			};
		default:
			return null;
	}
}

/** 24-hour "13:05:12" in the browser's zone (or `tz`); '' for nothing. */
export function clockHMS(iso: string | null | undefined, tz?: string): string {
	if (!iso) return '';
	const t = Date.parse(iso);
	if (Number.isNaN(t)) return '';
	return new Intl.DateTimeFormat('en-GB', {
		hour: '2-digit',
		minute: '2-digit',
		second: '2-digit',
		hour12: false,
		timeZone: tz
	}).format(t);
}

export function eventLine(ev: TailgateEvent | null | undefined): string {
	if (!ev || !ev.active) return 'No event on air';
	const days = ev.days > 1 && ev.day > 0 ? ` (day ${ev.day} of ${ev.days})` : '';
	return `Event on air: ${ev.name}${days}`;
}

const SCOPE_WORDS: Record<string, string> = {
	read: 'see roles & phones',
	dial: 'ring phones'
};

export function scopeWords(scopes: string[]): string[] {
	return scopes.map((s) => SCOPE_WORDS[s] ?? s);
}

/** Linked view: "Allowed: see roles & phones, ring phones". */
export function allowedLine(scopes: string[]): string {
	const w = scopeWords(scopes);
	return `Allowed: ${w.length ? w.join(', ') : 'nothing'}`;
}

/** Preview: "It may: See roles & phones · Ring phones". */
export function mayLine(scopes: string[]): string {
	const w = scopeWords(scopes).map((s) => s.charAt(0).toUpperCase() + s.slice(1));
	return `It may: ${w.length ? w.join(' · ') : 'nothing yet'}`;
}

/** "TG-RIDE · prefix 445 · Tailgate 0.9.0 · key 1FAE-2AD7". */
export function peerLine(p: TailgatePeer): string {
	const parts = [p.name.toUpperCase()];
	if (p.prefix) parts.push(`prefix ${p.prefix}`);
	if (p.version) parts.push(`Tailgate ${p.version}`);
	if (p.fingerprint) parts.push(`key ${p.fingerprint}`);
	return parts.join(' · ');
}

export type HeadlineTone = 'ok' | 'muted' | 'amber' | 'error';

/** The linked view's state word and dot colour. */
export function linkHeadline(state: TailgateLinkState): { word: string; tone: HeadlineTone } {
	switch (state) {
		case 'ok':
			return { word: 'Linked', tone: 'ok' };
		case 'reconnecting':
			return { word: 'Reconnecting', tone: 'amber' };
		case 'down':
			return { word: 'Down', tone: 'error' };
		case 'revoked':
		case 'stopped':
			return { word: 'Stopped', tone: 'error' };
		default:
			return { word: 'Connecting…', tone: 'muted' };
	}
}

/** Whole seconds a preview can still be confirmed. */
export function previewSecondsLeft(expiresAt: string, nowMs: number): number {
	const t = Date.parse(expiresAt);
	if (Number.isNaN(t)) return 0;
	return Math.max(0, Math.floor((t - nowMs) / 1000));
}

export interface SettingsErrorView {
	message: string;
	code: string;
	/** Form field the error belongs under ("" for the form as a whole). */
	field: string;
}

/** A failed settings request as copy to show. */
export function settingsErrorFrom(e: unknown): SettingsErrorView {
	if (e instanceof ApiError) {
		const b = e.body;
		const copy = typeof b.error === 'string' && b.error ? b.error : '';
		const code = typeof b.code === 'string' ? b.code : '';
		const field = typeof b.field === 'string' ? b.field : '';
		if (e.status === 503 && !copy) {
			return { message: "Tailgate isn't set up on this server.", code: 'not_configured', field: '' };
		}
		return { message: copy || 'Something went wrong talking to Tailgate.', code: code || `http_${e.status}`, field };
	}
	return { message: "Nymeria's server didn't answer. Check the connection and try again.", code: 'network', field: '' };
}
