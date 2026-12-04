import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
	buildChip,
	buildPhoneBook,
	chipGlyph,
	contrastRatio,
	holderDiffers,
	holderText,
	phoneCounts,
	phoneSummary,
	phoneSpeech,
	CHIP_TOKEN_PAIRS,
	type PhoneChipView
} from './chip.js';
import type { Seat } from './resolve.js';
import type {
	NetCheckIn,
	NetEventLink,
	PhoneStatus,
	PhoneStatusKey,
	TailgateAssociation,
	TailgateHolder,
	TailgateRole,
	TailgateState
} from '#lib/types.js';

function holder(over: Partial<TailgateHolder> = {}): TailgateHolder {
	return { kind: 'extension', extension: '2109', operator: 'Rosa Diaz', callsign: 'KF4XYZ', licensed: true, label: '', state: '', since: 1000, ...over };
}

function role(over: Partial<TailgateRole> = {}): TailgateRole {
	return { id: 12, number: '1012', name: 'SAG 2', kind: 'sag', lane: 'SAG', priority: 0, holder: holder(), next: 'NET CTRL 1000', ...over };
}

function assoc(over: Partial<TailgateAssociation> = {}): TailgateAssociation {
	return {
		id: 'a1',
		netId: 'n1',
		roleId: 12,
		roleNumber: '1012',
		roleName: 'SAG 2',
		targetKind: 'tactical',
		targetRef: 'SAG 2',
		reason: 'tactical',
		createdBy: '',
		createdAt: '',
		...over
	};
}

function seat(r: TailgateRole | null = role()): Seat {
	return { association: assoc(), role: r, checkIn: null, checkpointId: null, trackerCalls: [] };
}

const st = (key: PhoneStatusKey, word: string, since?: number): PhoneStatus => ({ key, word, detail: 'd', since });

describe('chip glyphs: every state has a glyph and a word', () => {
	const keys: PhoneStatusKey[] = ['down', 'not_up', 'on_call', 'ringing', 'ready', 'unknown', 'unstaffed', 'off', 'outside'];
	for (const k of keys) {
		it(k, () => {
			expect(chipGlyph(k).startsWith('☎')).toBe(true);
		});
	}
	it('DOWN, Not up and Ready get a mark after the phone', () => {
		expect(chipGlyph('down')).toBe('☎✕');
		expect(chipGlyph('not_up')).toBe('☎!');
		expect(chipGlyph('ready')).toBe('☎✓');
	});
});

describe('buildChip', () => {
	const opts = { degraded: null, asOf: '13:05', nowSec: 10_000 };

	it('Ready: label, tooltip and the accessible sentence', () => {
		const c = buildChip(seat(), st('ready', 'Ready', 9990), opts)!;
		expect(c.key).toBe('ready');
		expect(c.word).toBe('Ready');
		expect(c.label).toBe('☎✓ SAG 2 · Ready');
		expect(c.tip).toBe('☎ SAG 2 · Ready');
		expect(c.aria).toBe('Tailgate phone for SAG 2, 1012: Ready, as of 13:05');
		expect(c.badge).toBeNull();
		expect(c.holder).toBe('Rosa Diaz (KF4XYZ)');
	});

	it('DOWN and Not up carry an age; problems get a marker badge', () => {
		const d = buildChip(seat(), st('down', 'DOWN', 10_000 - 240), opts)!;
		expect(d.word).toBe('DOWN 4m');
		expect(d.aria).toBe('Tailgate phone for SAG 2, 1012: DOWN for 4 minutes, as of 13:05');
		expect(d.badge).toBe('down');
		const n = buildChip(seat(), st('not_up', 'Not up', 10_000 - 720), opts)!;
		expect(n.word).toBe('Not up 12m');
		expect(n.badge).toBe('not_up');
		expect(buildChip(seat(), st('on_call', 'On call'), opts)!.badge).toBe('on_call');
		expect(buildChip(seat(), st('ringing', 'Ringing'), opts)!.badge).toBeNull();
		expect(buildChip(seat(), st('down', 'Number off'), opts)!.word).toBe('Number off');
	});

	it('Unknown is never Ready, and a degraded link turns every chip into ☎ ?', () => {
		const u = buildChip(seat(), st('unknown', 'Not heard'), opts)!;
		expect(u.key).toBe('unknown');
		expect(u.word).toBe('Not heard');
		const g = buildChip(seat(), st('ready', 'Ready'), { ...opts, degraded: 'Tailgate not heard since 13:02' })!;
		expect(g.key).toBe('stale');
		expect(g.label).toBe('☎ ?');
		expect(g.word).toBe('?');
		expect(g.badge).toBeNull();
		expect(g.aria).toBe('Tailgate phone for SAG 2, 1012: status unknown, Tailgate not heard since 13:02');
		expect(g.aria).not.toContain('Ready');
	});

	it('no role (left the event) → no chip', () => {
		expect(buildChip(seat(null), st('ready', 'Ready'), opts)).toBeNull();
	});

	it('no as-of time leaves the stamp out', () => {
		expect(buildChip(seat(), st('ready', 'Ready'), { ...opts, asOf: '' })!.aria).toBe('Tailgate phone for SAG 2, 1012: Ready');
	});
});

describe('holder', () => {
	it('names people by name and call, outside numbers by label', () => {
		expect(holderText(holder())).toBe('Rosa Diaz (KF4XYZ)');
		expect(holderText(holder({ callsign: '' }))).toBe('Rosa Diaz');
		expect(holderText(holder({ operator: '', callsign: 'KF4XYZ' }))).toBe('KF4XYZ');
		expect(holderText(holder({ kind: 'outside', label: 'COUNTY EOC', operator: '' }))).toBe('COUNTY EOC');
		expect(holderText(null)).toBe('');
	});

	it('differs when neither the operator name nor the base call matches the check-in', () => {
		const ci = { callsign: 'KF4XYZ-9', operatorName: 'Rosa' } as NetCheckIn;
		expect(holderDiffers(holder(), ci)).toBe(false); // same base call
		expect(holderDiffers(holder({ callsign: 'KF4ABC', operator: 'Ken Ito' }), ci)).toBe(true);
		expect(holderDiffers(holder({ callsign: '', operator: 'rosa' }), ci)).toBe(false); // same name, case-folded
		expect(holderDiffers(null, ci)).toBe(false);
		expect(holderDiffers(holder({ kind: 'outside', label: 'COUNTY EOC', operator: '', callsign: '' }), ci)).toBe(true);
	});
});

function ci(over: Partial<NetCheckIn> & { id: string; callsign: string }): NetCheckIn {
	return {
		netId: 'n1',
		tacticalCall: '',
		operatorName: '',
		status: 'available',
		traffic: 'none',
		source: 'aprs',
		category: 'general',
		location: '',
		missionIds: [],
		trackedStations: [],
		checkedInAt: '2026-12-03T12:00:00Z',
		lastHeard: '2026-12-03T12:00:00Z',
		missedRollCalls: 0,
		...over
	} as NetCheckIn;
}

function state(over: Partial<TailgateState> = {}): TailgateState {
	return {
		link: {
			linked: true,
			state: 'ok',
			stopReason: '',
			name: 'TG',
			prefix: '445',
			version: '',
			fingerprint: '',
			transport: 'tls',
			encrypted: true,
			certPin: '',
			hostAllowsPlain: false,
			appAllowsPlain: false,
			scopes: ['read'],
			pingMs: 1000,
			lastFrameAt: '2026-12-03T13:05:00Z',
			lastHelloAt: '2026-12-03T13:00:00Z',
			rttMs: 0,
			notice: ''
		},
		node: { name: 'tg', prefix: '445', pbxUp: true, startedAt: 1000 },
		event: { id: 3, name: 'Spring Ride', short: 'SPRING RIDE', active: true, day: 1, days: 1 },
		roles: [role(), role({ id: 30, number: '1030', name: 'REST 3', holder: holder({ extension: '2130', operator: 'Al', callsign: '' }) })],
		presence: [
			{ number: '2109', state: 'online', lastSeen: 9990, since: 5000 },
			{ number: '2130', state: 'offline', lastSeen: 9000, since: 9400 }
		],
		calls: [],
		phones: [],
		asOf: 10_000,
		receivedAt: '2026-12-03T13:00:00Z',
		epoch: 1,
		...over
	};
}

const netLink: NetEventLink = { netId: 'n1', eventId: 3, eventName: 'Spring Ride', eventShort: 'SPRING RIDE', linkedBy: '', linkedAt: '' };
const fmt = () => '13:05';

describe('buildPhoneBook', () => {
	const associations = [
		assoc(),
		assoc({ id: 'a2', roleId: 30, roleNumber: '1030', roleName: 'REST 3', targetKind: 'checkpoint', targetRef: 'cp3' })
	];
	const checkIns = [ci({ id: 'c1', callsign: 'W4ABC-9', tacticalCall: 'SAG 2', trackedStations: [{ callsign: 'W4ABC-7', autoLinked: false }] })];

	it('chips by check-in, station and checkpoint', () => {
		const b = buildPhoneBook({ state: state(), netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(b.on).toBe(true);
		expect(b.forCheckIn('c1')?.word).toBe('Ready');
		expect(b.forStation('W4ABC-7')?.roleName).toBe('SAG 2');
		expect(b.forCheckpoint('cp3').map((c) => c.word)).toEqual(['DOWN 10m']);
		expect(b.seatForCheckIn('c1')?.association.id).toBe('a1');
		expect(b.chips).toHaveLength(2);
	});

	it('a check-in in two roles shows the more severe chip (a DOWN is never hidden)', () => {
		// a1: SAG 2 (1012, Ready) by tactical; a3: REST 3 (1030, DOWN) by check-in id.
		const two = [assoc(), assoc({ id: 'a3', roleId: 30, roleNumber: '1030', roleName: 'REST 3', targetKind: 'checkin', targetRef: 'c1' })];
		const b = buildPhoneBook({ state: state(), netLink, associations: two, checkIns, nowSec: 10_000, fmt });
		expect(b.forCheckIn('c1')?.roleName).toBe('REST 3');
		expect(b.forCheckIn('c1')?.key).toBe('down');
		expect(b.forStation('W4ABC-9')?.key).toBe('down');
		expect(b.forStation('W4ABC-7')?.key).toBe('down');
		// Equal severity keeps role-number order.
		const s = state();
		s.presence = [{ number: '2109', state: 'online', lastSeen: 9990, since: 5000 }, { number: '2130', state: 'online', lastSeen: 9990, since: 5000 }];
		expect(buildPhoneBook({ state: s, netLink, associations: two, checkIns, nowSec: 10_000, fmt }).forCheckIn('c1')?.roleName).toBe('SAG 2');
	});

	it('no chips when the net is unlinked, the event is off air or the station unmatched', () => {
		expect(buildPhoneBook({ state: state(), netLink: null, associations, checkIns, nowSec: 10_000, fmt }).chips).toEqual([]);
		const off = buildPhoneBook({ state: state({ event: null }), netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(off.on).toBe(false);
		expect(off.forCheckIn('c1')).toBeNull();
		const b = buildPhoneBook({ state: state(), netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(b.forStation('N0NE')).toBeNull();
		expect(b.forCheckIn('nobody')).toBeNull();
	});

	it('revoked link: chips are removed, not unknown', () => {
		const s = state();
		s.link = { ...s.link, state: 'revoked' };
		expect(buildPhoneBook({ state: s, netLink, associations, checkIns, nowSec: 10_000, fmt }).chips).toEqual([]);
	});

	it('down link: chips stay, degraded to ☎ ?', () => {
		const s = state();
		s.link = { ...s.link, state: 'down' };
		const b = buildPhoneBook({ state: s, netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(b.forCheckIn('c1')?.key).toBe('stale');
		expect(b.forCheckIn('c1')?.aria).toContain('Tailgate not heard since 13:05');
	});

	it('phone system offline: every chip collapses to ☎ ? (#131: the line above says why, once)', () => {
		const s = state({ node: { name: 'tg', prefix: '', pbxUp: false, startedAt: 1000 } });
		s.roles = [s.roles[0], { ...s.roles[1], holder: null }];
		const b = buildPhoneBook({ state: s, netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(b.forCheckIn('c1')?.key).toBe('stale');
		expect(b.forCheckIn('c1')?.aria).toContain("Tailgate's phone system is offline");
		expect(b.forCheckpoint('cp3')[0].label).toBe('☎ ?');
		expect(b.chips.every((c) => c.degraded)).toBe(true);
	});

	it('connecting (after a restart) never shows stale chips', () => {
		const s = state();
		s.link = { ...s.link, state: 'connecting' };
		const b = buildPhoneBook({ state: s, netLink, associations, checkIns, nowSec: 10_000, fmt });
		expect(b.chips.length).toBeGreaterThan(0);
		expect(b.chips.every((c) => c.label === '☎ ?')).toBe(true);
		expect(b.forCheckIn('c1')?.aria).toContain('connecting to Tailgate');
	});

	it('waiting for a fresh snapshot: chips stay ☎ ? even though the link says ok', () => {
		const b = buildPhoneBook({ state: state(), netLink, associations, checkIns, nowSec: 10_000, fmt, awaitingSnapshot: true });
		expect(b.chips.every((c) => c.key === 'stale')).toBe(true);
		expect(b.forCheckIn('c1')?.aria).toContain('Tailgate is back, catching up');
		const fresh = buildPhoneBook({ state: state(), netLink, associations, checkIns, nowSec: 10_000, fmt, awaitingSnapshot: false });
		expect(fresh.forCheckIn('c1')?.word).toBe('Ready');
	});

	it('reconnecting is not degraded: chips keep their last state', () => {
		const s = state();
		s.link = { ...s.link, state: 'reconnecting' };
		expect(buildPhoneBook({ state: s, netLink, associations, checkIns, nowSec: 10_000, fmt }).forCheckIn('c1')?.word).toBe('Ready');
	});

	it('uses the given Tailgate clock for Not up', () => {
		const s = state({ presence: [] });
		s.roles = [role({ holder: holder({ since: 9_900 }) })];
		const early = buildPhoneBook({ state: s, netLink, associations: [assoc()], checkIns, nowSec: 10_000, fmt });
		expect(early.forCheckIn('c1')?.word).toBe('Not heard');
		const late = buildPhoneBook({ state: s, netLink, associations: [assoc()], checkIns, nowSec: 10_300, fmt });
		expect(late.forCheckIn('c1')?.word).toBe('Not up 6m');
	});
});

describe('phone counts (agency summary line)', () => {
	const chip = (key: PhoneChipView['key']) => ({ key }) as PhoneChipView;
	it('one quiet line, problems in Tailgate words', () => {
		const c = phoneCounts([...Array(11)].map(() => chip('ready')).concat([chip('on_call'), chip('down')]));
		expect(phoneSummary(c)).toBe('Phones: 11 ready · 1 on call · 1 DOWN');
	});
	it('every bucket, zeroes left out', () => {
		const c = phoneCounts([chip('ringing'), chip('not_up'), chip('unstaffed'), chip('unknown'), chip('stale'), chip('outside'), chip('off')]);
		expect(phoneSummary(c)).toBe('Phones: 1 ringing · 1 not up · 1 needs someone · 2 unknown · 1 outside · 1 off');
	});
	it('nothing matched → empty', () => {
		expect(phoneSummary(phoneCounts([]))).toBe('');
	});
});

describe('AA contrast on --color-surface (app.css tokens)', () => {
	const css = readFileSync(fileURLToPath(new URL('../../app.css', import.meta.url)), 'utf8');
	const root = css.slice(css.indexOf(':root'), css.indexOf('}', css.indexOf(':root')));
	const token = (name: string): string => {
		const m = root.match(new RegExp(`${name}:\\s*(#[0-9a-fA-F]{3,6})`));
		if (!m) throw new Error(`token ${name} not found`);
		return m[1];
	};
	for (const p of CHIP_TOKEN_PAIRS) {
		it(`${p.what}: ${p.fg} on ${p.bg} ≥ ${p.min}`, () => {
			expect(contrastRatio(token(p.fg), token(p.bg))).toBeGreaterThanOrEqual(p.min);
		});
	}
	it('contrastRatio sanity', () => {
		expect(contrastRatio('#000', '#fff')).toBeCloseTo(21, 0);
	});
});

describe('phoneSpeech (rail accessible names)', () => {
	const c = (roleName: string, word: string, degraded = false) => ({ roleName, word, degraded }) as PhoneChipView;
	it('one chip: ", phone Ready"', () => {
		expect(phoneSpeech([c('REST 3', 'Ready')])).toBe(', phone Ready');
	});
	it('several chips name their roles', () => {
		expect(phoneSpeech([c('REST 3', 'Ready'), c('MED 1', 'DOWN 4m')])).toBe(', phones REST 3 Ready, MED 1 DOWN 4m');
	});
	it('degraded: status unknown; none: empty', () => {
		expect(phoneSpeech([c('REST 3', '?', true)])).toBe(', phone status unknown');
		expect(phoneSpeech([])).toBe('');
	});
});
