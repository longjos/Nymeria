import { describe, it, expect } from 'vitest';
import {
	codeDigits,
	parseCodePaste,
	fillCode,
	codeComplete,
	checkNumberAria,
	lockLine,
	shortAge,
	pillView,
	clockHMS,
	eventLine,
	scopeWords,
	allowedLine,
	mayLine,
	peerLine,
	linkHeadline,
	previewSecondsLeft,
	settingsErrorFrom
} from './format';
import { ApiError } from '#lib/api.js';
import type { TailgateLinkView } from '#lib/types.js';
import { emptyLinkView } from '#lib/stores/tailgate.js';

function link(over: Partial<TailgateLinkView>): TailgateLinkView {
	return { ...emptyLinkView(), linked: true, name: 'tg-ride', ...over };
}

const NOW = Date.parse('2026-12-03T13:05:12Z');
const ago = (s: number) => new Date(NOW - s * 1000).toISOString();

describe('code entry', () => {
	it.each([
		['4821 9133-0672', ['4821', '9133', '0672']],
		['482191330672', ['4821', '9133', '0672']],
		[' 4821\t9133\n0672 ', ['4821', '9133', '0672']],
		['4821–9133–0672', ['4821', '9133', '0672']]
	])('parseCodePaste(%j) fills all three groups', (input, want) => {
		expect(parseCodePaste(input)).toEqual(want);
	});

	it.each(['4821 9133', '4821 9133 0672 1', 'abcd efgh ijkl', ''])('parseCodePaste(%j) is null unless exactly 12 digits', (input) => {
		expect(parseCodePaste(input)).toBeNull();
	});

	it('codeDigits keeps digits only', () => {
		expect(codeDigits('48a2-1 ')).toBe('4821');
	});

	it.each([
		// groups, index, text → groups, focus
		[['', '', ''], 0, '4821', ['4821', '', ''], 1],
		[['', '', ''], 0, '48', ['48', '', ''], 0],
		[['4821', '', ''], 1, '91330672', ['4821', '9133', '0672'], 2],
		[['', '', ''], 2, '482191330672', ['4821', '9133', '0672'], 2], // a full paste anywhere fills all
		[['4821', '', ''], 1, '9x1', ['4821', '91', ''], 1],
		[['4821', '9133', ''], 2, '06729', ['4821', '9133', '0672'], 2] // overflow past the last box is dropped
	] as const)('fillCode(%j, %i, %j)', (groups, index, text, want, focus) => {
		const got = fillCode([...groups] as [string, string, string], index, text);
		expect(got.groups).toEqual(want);
		expect(got.focus).toBe(focus);
	});

	it('codeComplete needs 12 digits', () => {
		expect(codeComplete(['4821', '9133', '0672'])).toBe(true);
		expect(codeComplete(['4821', '9133', '067'])).toBe(false);
	});
});

describe('checkNumberAria', () => {
	it.each([
		['849 423', 'Check number 8 4 9, 4 2 3'],
		['482 913', 'Check number 4 8 2, 9 1 3'],
		['849423', 'Check number 8 4 9, 4 2 3']
	])('%j → %j', (input, want) => {
		expect(checkNumberAria(input)).toBe(want);
	});
});

describe('lockLine', () => {
	it('encrypted shows the certificate pin', () => {
		expect(lockLine({ encrypted: true, certPin: '7C2E-91AB' })).toBe('🔒 Encrypted · certificate 7C2E-91AB');
	});
	it('encrypted without a pin still says Encrypted', () => {
		expect(lockLine({ encrypted: true, certPin: '' })).toBe('🔒 Encrypted');
	});
	it('plain', () => {
		expect(lockLine({ encrypted: false, certPin: '7C2E-91AB' })).toBe('🔓 Plain HTTP');
	});
});

describe('shortAge', () => {
	it.each([
		[0, '0s'],
		[8_400, '8s'],
		[59_000, '59s'],
		[60_000, '1m'],
		[4 * 60_000 + 20_000, '4m'],
		[59 * 60_000, '59m'],
		[2 * 3600_000 + 5 * 60_000, '2h'],
		[-5_000, '0s']
	])('%i ms → %s', (ms, want) => {
		expect(shortAge(ms)).toBe(want);
	});
});

describe('pillView', () => {
	it.each([
		['unlinked', link({ linked: false, state: 'unlinked' })],
		['ok', link({ state: 'ok', lastFrameAt: ago(1) })],
		['connecting', link({ state: 'connecting' })]
	] as const)('no pill when %s', (_name, l) => {
		expect(pillView(l, NOW, true)).toBeNull();
	});

	it('reconnecting is amber with seconds since the last frame', () => {
		const p = pillView(link({ state: 'reconnecting', lastFrameAt: ago(8) }), NOW, true);
		expect(p).toEqual({
			label: '☎ TAILGATE 8s',
			tone: 'amber',
			sentence: 'Tailgate link reconnecting: last heard 8 seconds ago. Open Tailgate settings.'
		});
	});

	it('down is the error outline with minutes', () => {
		const p = pillView(link({ state: 'down', lastFrameAt: ago(4 * 60 + 10) }), NOW, true);
		expect(p?.label).toBe('☎ TAILGATE DOWN 4m');
		expect(p?.tone).toBe('error');
		expect(p?.sentence).toBe('Tailgate link down: last heard 4 minutes ago. Open Tailgate settings.');
	});

	it('down that was never heard has no age', () => {
		const p = pillView(link({ state: 'down', lastFrameAt: null }), NOW, true);
		expect(p?.label).toBe('☎ TAILGATE DOWN');
		expect(p?.sentence).toBe('Tailgate link down: not heard since Nymeria started. Open Tailgate settings.');
	});

	it('singular units read naturally', () => {
		expect(pillView(link({ state: 'reconnecting', lastFrameAt: ago(1) }), NOW, true)?.sentence).toContain('last heard 1 second ago');
		expect(pillView(link({ state: 'down', lastFrameAt: ago(61) }), NOW, true)?.sentence).toContain('last heard 1 minute ago');
		expect(pillView(link({ state: 'down', lastFrameAt: ago(3 * 3600) }), NOW, true)?.sentence).toContain('last heard 3 hours ago');
	});

	it('revoked and stopped stay visible until an admin acts', () => {
		const r = pillView(link({ state: 'revoked' }), NOW, true);
		expect(r).toEqual({
			label: '☎ TAILGATE STOPPED',
			tone: 'error',
			sentence: "Tailgate link stopped: Tailgate doesn't know this link any more. Open Tailgate settings."
		});
		const s = pillView(link({ state: 'stopped', stopReason: 'cert_changed' }), NOW, true);
		expect(s?.label).toBe('☎ TAILGATE STOPPED');
		expect(s?.sentence).toBe("Tailgate link stopped: Tailgate's certificate changed. Open Tailgate settings.");
	});

	it('non-admins get the sentence without the settings hint', () => {
		const p = pillView(link({ state: 'down', lastFrameAt: ago(120) }), NOW, false);
		expect(p?.sentence).toBe('Tailgate link down: last heard 2 minutes ago.');
	});
});

describe('clockHMS', () => {
	it('24-hour time with seconds in the given zone', () => {
		expect(clockHMS('2026-12-03T13:05:12Z', 'UTC')).toBe('13:05:12');
		expect(clockHMS('2026-12-03T01:02:03Z', 'UTC')).toBe('01:02:03');
	});
	it('empty for nothing or garbage', () => {
		expect(clockHMS(null)).toBe('');
		expect(clockHMS('nope')).toBe('');
	});
});

describe('eventLine', () => {
	const ev = { id: 7, name: 'SPRING RIDE', short: 'SPRING', active: true, day: 1, days: 2 };
	it.each([
		[ev, 'Event on air: SPRING RIDE (day 1 of 2)'],
		[{ ...ev, days: 1 }, 'Event on air: SPRING RIDE'],
		[{ ...ev, day: 0 }, 'Event on air: SPRING RIDE'],
		[{ ...ev, active: false }, 'No event on air'],
		[null, 'No event on air']
	])('%j → %s', (e, want) => {
		expect(eventLine(e)).toBe(want);
	});
});

describe('scopes', () => {
	it('names scopes in words', () => {
		expect(scopeWords(['read', 'dial'])).toEqual(['see roles & phones', 'ring phones']);
		expect(scopeWords(['read', 'future'])).toEqual(['see roles & phones', 'future']);
	});
	it('allowedLine and mayLine', () => {
		expect(allowedLine(['read', 'dial'])).toBe('Allowed: see roles & phones, ring phones');
		expect(allowedLine([])).toBe('Allowed: nothing');
		expect(mayLine(['read', 'dial'])).toBe('It may: See roles & phones · Ring phones');
		expect(mayLine(['read'])).toBe('It may: See roles & phones');
	});
});

describe('peerLine', () => {
	it('upper-cases the name and joins what is known', () => {
		expect(peerLine({ name: 'tg-ride', prefix: '445', version: '0.9.0', fingerprint: '1FAE-2AD7', certPin: '' })).toBe(
			'TG-RIDE · prefix 445 · Tailgate 0.9.0 · key 1FAE-2AD7'
		);
		expect(peerLine({ name: 'tg-ride', prefix: '', version: '', fingerprint: '1FAE-2AD7', certPin: '' })).toBe('TG-RIDE · key 1FAE-2AD7');
	});
});

describe('linkHeadline', () => {
	it.each([
		['ok', 'Linked', 'ok'],
		['connecting', 'Connecting…', 'muted'],
		['reconnecting', 'Reconnecting', 'amber'],
		['down', 'Down', 'error'],
		['revoked', 'Stopped', 'error'],
		['stopped', 'Stopped', 'error']
	] as const)('%s → %s', (state, word, tone) => {
		expect(linkHeadline(state)).toEqual({ word, tone });
	});
});

describe('previewSecondsLeft', () => {
	it('counts down and floors at zero', () => {
		const exp = new Date(NOW + 90_500).toISOString();
		expect(previewSecondsLeft(exp, NOW)).toBe(90);
		expect(previewSecondsLeft(exp, NOW + 200_000)).toBe(0);
		expect(previewSecondsLeft('bad', NOW)).toBe(0);
	});
});

describe('settingsErrorFrom', () => {
	it('reads copy, code and field from an API error', () => {
		const e = new ApiError(422, 'Wrong code (2 tries left). Ask for a new one if it keeps failing.', {
			error: 'Wrong code (2 tries left). Ask for a new one if it keeps failing.',
			code: 'wrong_code',
			field: 'code'
		});
		expect(settingsErrorFrom(e)).toEqual({
			message: 'Wrong code (2 tries left). Ask for a new one if it keeps failing.',
			code: 'wrong_code',
			field: 'code'
		});
	});
	it('a 503 without a body says Tailgate is not set up', () => {
		expect(settingsErrorFrom(new ApiError(503, 'API error: 503', {}))).toEqual({
			message: "Tailgate isn't set up on this server.",
			code: 'not_configured',
			field: ''
		});
	});
	it('a network failure says the server did not answer', () => {
		expect(settingsErrorFrom(new TypeError('Failed to fetch'))).toEqual({
			message: "Nymeria's server didn't answer. Check the connection and try again.",
			code: 'network',
			field: ''
		});
	});
	it('an error without copy falls back to a sentence', () => {
		expect(settingsErrorFrom(new ApiError(500, 'API error: 500', {})).message).toBe('Something went wrong talking to Tailgate.');
	});
});
