import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import {
	OPERATOR_STATUSES,
	ROSTER_STATUSES,
	TRAFFIC_TYPES,
	STALE_LEVELS,
	STATUS_META,
	TRAFFIC_META,
	STALE_META,
	statusMeta,
	trafficMeta,
	statusColor,
	statusLabel,
	trafficColor,
	trafficLabel,
	cssVar,
	stationIdentity,
	noteSeverityTextVar,
	noteCategoryName
} from './rosterMeta';

// Every custom property app.css defines on :root (the token sheet).
const appCss = readFileSync(fileURLToPath(new URL('../app.css', import.meta.url)), 'utf8');
const definedTokens = new Set([...appCss.matchAll(/^\s*(--[a-z0-9-]+)\s*:/gm)].map((m) => m[1]));

const allMeta = [
	...OPERATOR_STATUSES.map((s) => [`status ${s}`, STATUS_META[s]] as const),
	...TRAFFIC_TYPES.map((t) => [`traffic ${t}`, TRAFFIC_META[t]] as const),
	...STALE_LEVELS.map((l) => [`staleness ${l}`, STALE_META[l]] as const)
];

describe('rosterMeta: every value is fully described', () => {
	it.each(allMeta)('%s has a label, a colour token, a text token and a glyph', (_name, meta) => {
		expect(meta.label.trim()).not.toBe('');
		expect(meta.colorVar).toMatch(/^--/);
		expect(meta.textVar).toMatch(/^--/);
		expect(meta.glyph.trim()).not.toBe('');
	});

	it.each(allMeta)('%s only names tokens that app.css defines', (_name, meta) => {
		expect(definedTokens.has(meta.colorVar), meta.colorVar).toBe(true);
		expect(definedTokens.has(meta.textVar), meta.textVar).toBe(true);
	});

	it('covers every OperatorStatus and TrafficType, and nothing else', () => {
		expect(Object.keys(STATUS_META).sort()).toEqual([...OPERATOR_STATUSES].sort());
		expect(Object.keys(TRAFFIC_META).sort()).toEqual([...TRAFFIC_TYPES].sort());
		expect(Object.keys(STALE_META).sort()).toEqual([...STALE_LEVELS].sort());
	});

	it('gives each status and each traffic level its own glyph (never colour alone)', () => {
		const sg = OPERATOR_STATUSES.map((s) => STATUS_META[s].glyph);
		expect(new Set(sg).size).toBe(sg.length);
		const tg = TRAFFIC_TYPES.map((t) => TRAFFIC_META[t].glyph);
		expect(new Set(tg).size).toBe(tg.length);
		const lg = STALE_LEVELS.map((l) => STALE_META[l].glyph);
		expect(new Set(lg).size).toBe(lg.length);
	});

	it('gives each status its own word', () => {
		const labels = OPERATOR_STATUSES.map((s) => STATUS_META[s].label);
		expect(new Set(labels).size).toBe(labels.length);
	});
});

describe('rosterMeta: vocabulary (review §3.5 copy)', () => {
	it.each([
		['available', 'Available'],
		['assigned', 'Assigned'],
		['enroute', 'En route'],
		['onscene', 'On scene'],
		['brb', 'Standing by'],
		['missing', 'Missing'],
		['released', 'Checked out']
	] as const)('%s reads "%s"', (s, label) => {
		expect(statusLabel(s)).toBe(label);
	});

	it('lists the six settable statuses in menu order, without checked out', () => {
		expect(ROSTER_STATUSES).toEqual(['available', 'assigned', 'enroute', 'onscene', 'brb', 'missing']);
	});

	it.each([
		['routine', 'Routine', 'R'],
		['priority', 'Priority', 'P'],
		['welfare', 'Welfare', 'W'],
		['emergency', 'Emergency', 'E']
	] as const)('traffic %s reads "%s" with command-bar code %s', (t, label, code) => {
		expect(trafficLabel(t)).toBe(label);
		expect(TRAFFIC_META[t].code).toBe(code);
	});

	it('has no code for "none" (nothing is shown)', () => {
		expect(TRAFFIC_META.none.code).toBe('');
	});
});

describe('rosterMeta: colour semantics (review §3.5)', () => {
	// One meaning per colour. Red is only Missing, emergency traffic, overdue.
	it.each([
		['available', 'ready'],
		['assigned', 'working'],
		['enroute', 'working'],
		['onscene', 'working'],
		['brb', 'caution'],
		['missing', 'alert'],
		['released', 'neutral']
	] as const)('status %s is %s', (s, tone) => {
		expect(STATUS_META[s].tone).toBe(tone);
	});

	it.each([
		['none', 'neutral'],
		['routine', 'neutral'],
		['priority', 'caution'],
		['welfare', 'working'],
		['emergency', 'alert']
	] as const)('traffic %s is %s', (t, tone) => {
		expect(TRAFFIC_META[t].tone).toBe(tone);
	});

	it.each([
		['fresh', 'neutral'],
		['aging', 'neutral'],
		['stale', 'caution'],
		['overdue', 'alert']
	] as const)('staleness %s is %s', (l, tone) => {
		expect(STALE_META[l].tone).toBe(tone);
	});

	it('uses the alert tone for exactly Missing, emergency and overdue', () => {
		const alerts = [
			...OPERATOR_STATUSES.filter((s) => STATUS_META[s].tone === 'alert').map((s) => `status:${s}`),
			...TRAFFIC_TYPES.filter((t) => TRAFFIC_META[t].tone === 'alert').map((t) => `traffic:${t}`),
			...STALE_LEVELS.filter((l) => STALE_META[l].tone === 'alert').map((l) => `stale:${l}`)
		];
		expect(alerts).toEqual(['status:missing', 'traffic:emergency', 'stale:overdue']);
	});

	it('never uses the brand accent as a data colour', () => {
		for (const [, meta] of allMeta) {
			expect(meta.colorVar).not.toContain('accent');
			expect(meta.textVar).not.toContain('accent');
		}
	});
});

describe('rosterMeta: lookups', () => {
	it('wraps a token name as a CSS var()', () => {
		expect(cssVar('--status-available')).toBe('var(--status-available)');
	});

	it('returns var() strings for inline styles', () => {
		expect(statusColor('missing')).toBe(`var(${STATUS_META.missing.colorVar})`);
		expect(trafficColor('emergency')).toBe(`var(${TRAFFIC_META.emergency.colorVar})`);
	});

	it('falls back to a neutral entry for an unknown or empty value', () => {
		expect(statusMeta('bogus').tone).toBe('neutral');
		expect(statusMeta('bogus').label).toBe('bogus');
		expect(trafficMeta(undefined)).toBe(TRAFFIC_META.none);
		expect(trafficMeta('')).toBe(TRAFFIC_META.none);
		// Mission priorities share the traffic scale; "urgent" is not a traffic level.
		expect(trafficMeta('urgent').tone).toBe('neutral');
	});
});

describe('stationIdentity: which name leads a row or chip', () => {
	it('leads with the callsign by default', () => {
		expect(stationIdentity({ callsign: 'KD4VVC-9', tacticalCall: 'SAG 1' }, false)).toEqual({ primary: 'KD4VVC-9', secondary: 'SAG 1', primaryIsCallsign: true });
	});

	it('leads with the tactical call in a bike-ride net', () => {
		expect(stationIdentity({ callsign: 'KD4VVC-9', tacticalCall: 'SAG 1' }, true)).toEqual({ primary: 'SAG 1', secondary: 'KD4VVC-9', primaryIsCallsign: false });
	});

	it('falls back to the callsign alone when there is no tactical call', () => {
		expect(stationIdentity({ callsign: 'N4GEN', tacticalCall: '' }, true)).toEqual({ primary: 'N4GEN', secondary: '', primaryIsCallsign: true });
		expect(stationIdentity({ callsign: 'N4GEN', tacticalCall: '   ' }, false)).toEqual({ primary: 'N4GEN', secondary: '', primaryIsCallsign: true });
	});
});

describe('noteSeverityTextVar: one rule for note severity words (roster, missions, timeline)', () => {
	it.each([
		['urgent', '--color-warning'],
		['priority', '--color-warning'],
		['routine', '--color-text-muted'],
		['info', '--color-text-muted'],
		[undefined, '--color-text-muted'],
		['nonsense', '--color-text-muted']
	])('%s → %s (never red: a note is not an alert)', (sev, want) => {
		expect(noteSeverityTextVar(sev)).toBe(want);
		expect(definedTokens.has(want)).toBe(true);
	});
});

describe('noteCategoryName: a note tag spells its category (missions review M10)', () => {
	it.each([
		['general', 'General'],
		['medical', 'Medical'],
		['logistical', 'Logistics'],
		['tactical', 'Tactical'],
		['weather', 'Weather'],
		['resource', 'Resource'],
		['hazard', 'Hazard'],
		['comms', 'Comms']
	])('%s → %s', (cat, want) => {
		expect(noteCategoryName(cat)).toBe(want);
	});
	it('never "Log", which reads as a log entry beside "Log note"', () => {
		expect(noteCategoryName('logistical')).not.toBe('Log');
	});
	it('an unknown category is shown as stored; none is General', () => {
		expect(noteCategoryName('triage')).toBe('triage');
		expect(noteCategoryName(undefined)).toBe('General');
		expect(noteCategoryName('')).toBe('General');
	});
});
