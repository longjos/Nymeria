// The ONE place a roster status, traffic level or "last heard" tier gets its
// word, colour and glyph. The roster (NetControlPanel), the pin strip, the
// mission operator chips, OperatorPicker, MissionPicker and the command
// palette all read it; nothing else defines a status or traffic colour.
//
// Colours are token NAMES (app.css --status-*, --traffic-*, --color-age-*),
// never hex, so a palette change is an app.css edit. Use cssVar() / the
// *Color() helpers for inline styles. Thresholds live in staleness.ts.
//
// Colour semantics (design review §3.5): one meaning per colour.
//   alert   red    Missing, emergency traffic, overdue. Nothing else.
//   caution amber  Standing by, priority traffic, quiet / stale ages
//   ready   green  Available only
//   working blue   Assigned, En route, On scene: the word tells them apart
//   neutral muted  Checked out, routine / no traffic, a fresh age
// The brand accent is never a data colour.
import type { OperatorStatus, TrafficType } from './types';
import type { StaleLevel } from './staleness';

export type RosterTone = 'alert' | 'caution' | 'ready' | 'working' | 'neutral';

export interface RosterMeta {
	/** Sentence-case word shown to the NCS. */
	label: string;
	/** Token for dots, edges, rules and fills (>= 3:1). */
	colorVar: string;
	/** Token for words and numerals in that colour (>= 4.5:1). */
	textVar: string;
	/** Non-colour cue, so a state never relies on hue alone. Text-presentation
	 *  geometric shapes only: no emoji (they ignore the colour around them). */
	glyph: string;
	tone: RosterTone;
}

export interface TrafficMeta extends RosterMeta {
	/** The command-bar shortcut (KD7BBC R). Empty for "none". */
	code: string;
}

/** The six statuses an NCS can set, in menu order. */
export const ROSTER_STATUSES: readonly OperatorStatus[] = [
	'available',
	'assigned',
	'enroute',
	'onscene',
	'brb',
	'missing'
];

/** Every OperatorStatus, including checked out ("released"). */
export const OPERATOR_STATUSES: readonly OperatorStatus[] = [...ROSTER_STATUSES, 'released'];

export const TRAFFIC_TYPES: readonly TrafficType[] = ['none', 'routine', 'priority', 'welfare', 'emergency'];

export const STALE_LEVELS: readonly StaleLevel[] = ['fresh', 'aging', 'stale', 'overdue'];

export const STATUS_META: Record<OperatorStatus, RosterMeta> = {
	available: { label: 'Available', colorVar: '--status-available', textVar: '--status-available-text', glyph: '●', tone: 'ready' },
	assigned: { label: 'Assigned', colorVar: '--status-assigned', textVar: '--status-working-text', glyph: '◆', tone: 'working' },
	enroute: { label: 'En route', colorVar: '--status-enroute', textVar: '--status-working-text', glyph: '►', tone: 'working' },
	onscene: { label: 'On scene', colorVar: '--status-onscene', textVar: '--status-working-text', glyph: '◉', tone: 'working' },
	// Stored value stays "brb"; the command bar still accepts brb.
	brb: { label: 'Standing by', colorVar: '--status-brb', textVar: '--status-brb-text', glyph: '◌', tone: 'caution' },
	missing: { label: 'Missing', colorVar: '--status-missing', textVar: '--status-missing-text', glyph: '▲', tone: 'alert' },
	released: { label: 'Checked out', colorVar: '--status-released', textVar: '--status-released-text', glyph: '○', tone: 'neutral' }
};

export const TRAFFIC_META: Record<TrafficType, TrafficMeta> = {
	none: { label: 'None', code: '', colorVar: '--traffic-none', textVar: '--traffic-none-text', glyph: '–', tone: 'neutral' },
	routine: { label: 'Routine', code: 'R', colorVar: '--traffic-routine', textVar: '--traffic-routine-text', glyph: 'R', tone: 'neutral' },
	priority: { label: 'Priority', code: 'P', colorVar: '--traffic-priority', textVar: '--traffic-priority-text', glyph: 'P', tone: 'caution' },
	welfare: { label: 'Welfare', code: 'W', colorVar: '--traffic-welfare', textVar: '--traffic-welfare-text', glyph: 'W', tone: 'working' },
	emergency: { label: 'Emergency', code: 'E', colorVar: '--traffic-emergency', textVar: '--traffic-emergency-text', glyph: 'E', tone: 'alert' }
};

/** "Last heard" tiers (thresholds in staleness.ts). The glyph fills like a clock face. */
export const STALE_META: Record<StaleLevel, RosterMeta> = {
	fresh: { label: 'Recent', colorVar: '--color-text-muted', textVar: '--color-text-muted', glyph: '○', tone: 'neutral' },
	aging: { label: 'Quiet', colorVar: '--color-age-quiet', textVar: '--color-age-quiet', glyph: '◔', tone: 'neutral' },
	stale: { label: 'Stale', colorVar: '--color-age-stale', textVar: '--color-age-stale', glyph: '◑', tone: 'caution' },
	overdue: { label: 'Overdue', colorVar: '--color-error', textVar: '--color-age-overdue', glyph: '◕', tone: 'alert' }
};

/** `var(--name)`, for inline styles and component colour props. */
export function cssVar(name: string): string {
	return `var(${name})`;
}

/** Meta for a status; an unknown value is shown as itself in the neutral tone. */
export function statusMeta(status: string | null | undefined): RosterMeta {
	if (status && Object.hasOwn(STATUS_META, status)) return STATUS_META[status as OperatorStatus];
	return { ...STATUS_META.released, label: status || 'Unknown', glyph: '?' };
}

/** Meta for a traffic level (also a mission's priority); empty / unknown is neutral. */
export function trafficMeta(traffic: string | null | undefined): TrafficMeta {
	if (!traffic) return TRAFFIC_META.none;
	if (Object.hasOwn(TRAFFIC_META, traffic)) return TRAFFIC_META[traffic as TrafficType];
	return { ...TRAFFIC_META.none, label: traffic, glyph: '?' };
}

export function statusLabel(status: string | null | undefined): string {
	return statusMeta(status).label;
}

export function statusColor(status: string | null | undefined): string {
	return cssVar(statusMeta(status).colorVar);
}

export function statusTextColor(status: string | null | undefined): string {
	return cssVar(statusMeta(status).textVar);
}

export function trafficLabel(traffic: string | null | undefined): string {
	return trafficMeta(traffic).label;
}

export function trafficColor(traffic: string | null | undefined): string {
	return cssVar(trafficMeta(traffic).colorVar);
}

export function trafficTextColor(traffic: string | null | undefined): string {
	return cssVar(trafficMeta(traffic).textVar);
}

export interface StationIdentity {
	/** The name that leads (bold, monospace when it is the callsign). */
	primary: string;
	/** The other name, or '' when the station has no tactical call. */
	secondary: string;
	primaryIsCallsign: boolean;
}

/**
 * Which name leads a roster row or pin chip. Callsign first ("KD4VVC-9  SAG 1"),
 * because the command bar is callsign-driven; in a bike-ride net the tactical
 * call leads when there is one ("SAG 1 · KD4VVC-9"), because riders and SAG
 * crews are called by role on the air.
 */
export function stationIdentity(ci: { callsign: string; tacticalCall?: string | null }, leadTactical: boolean): StationIdentity {
	const tactical = (ci.tacticalCall ?? '').trim();
	if (!tactical) return { primary: ci.callsign, secondary: '', primaryIsCallsign: true };
	return leadTactical
		? { primary: tactical, secondary: ci.callsign, primaryIsCallsign: false }
		: { primary: ci.callsign, secondary: tactical, primaryIsCallsign: true };
}

/**
 * The colour token for a note's severity word, wherever a note is shown
 * (roster row, mission card, timeline). Urgent and priority are amber;
 * routine and info are muted. Never red: a note is not an alert.
 */
export function noteSeverityTextVar(severity: string | null | undefined): string {
	return severity === 'urgent' || severity === 'priority' ? '--color-warning' : '--color-text-muted';
}

const NOTE_CATEGORY_NAMES: Record<string, string> = {
	general: 'General',
	medical: 'Medical',
	logistical: 'Logistics',
	tactical: 'Tactical',
	weather: 'Weather',
	resource: 'Resource',
	hazard: 'Hazard',
	comms: 'Comms'
};

/**
 * A note's category as a word, on the note tags in a roster or mission row
 * and in the note composer (missions review M10): "Logistics", not "Log",
 * which reads as a log entry beside the Log note button.
 */
export function noteCategoryName(category: string | null | undefined): string {
	if (!category) return 'General';
	return Object.hasOwn(NOTE_CATEGORY_NAMES, category) ? NOTE_CATEGORY_NAMES[category] : category;
}
