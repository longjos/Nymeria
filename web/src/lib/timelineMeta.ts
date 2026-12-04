// Net timeline vocabulary: the icon for each event type and the filter
// chips, shared by the Timeline tab and SitBoard's Recent activity. Icons are
// RosterIcon names (SVG), never emoji (review F20).
import type { RosterIconName } from './rosterIcons';
import { statusLabel } from './rosterMeta';
import { missionStatusMeta } from './missionMeta';

export const TIMELINE_EVENT_ICONS: Record<string, RosterIconName> = {
	net_opened: 'radio',
	net_closed: 'lock',
	checkin: 'checkIn',
	checkout: 'checkOut',
	status_change: 'status',
	assignment: 'assign',
	mission_created: 'flag',
	mission_updated: 'check',
	rollcall: 'megaphone',
	note: 'note',
	note_pin: 'pin',
	ncs_transfer: 'swap',
	wx_alert: 'storm',
	tailgate_call: 'phone',
	tailgate_role: 'phone',
	pin_station: 'pin',
	unpin_station: 'pin',
	device_added: 'device',
	device_removed: 'device',
	profile_changed: 'settings',
	ride_config_updated: 'settings'
};

// How a mission_updated summary ends, as internal/netcontrol
// missionStatusSummary writes it ('Mission "<title>" done — 2 stations
// released') or older rows did ('Mission "<title>" → complete'). Anchored at
// the end so a title that contains "done" cannot match.
const MISSION_DONE = /(?:" done|→ complete)(?: — .*)?$/;
const MISSION_CANCELLED = /(?:" cancelled|→ cancelled)(?: — .*)?$/;

/**
 * The icon for an event type; a plain dot for a type this build does not
 * know. A mission_updated line picks by what happened: done gets the check,
 * cancelled the cross (a cancel is not done), any other move the flag.
 */
export function timelineIcon(type: string, summary?: string): RosterIconName {
	if (type === 'mission_updated' && summary !== undefined) {
		if (MISSION_CANCELLED.test(summary)) return 'close';
		if (MISSION_DONE.test(summary)) return 'check';
		return 'flag';
	}
	return Object.hasOwn(TIMELINE_EVENT_ICONS, type) ? TIMELINE_EVENT_ICONS[type] : 'dot';
}

export type TimelineFilter = 'all' | 'checkins' | 'assignments' | 'missions' | 'notes' | 'rollcalls' | 'weather' | 'phone';

const BASE_FILTERS: readonly [TimelineFilter, string][] = [
	['all', 'All'],
	['checkins', 'Check-ins'],
	['assignments', 'Status'],
	['missions', 'Missions'],
	['notes', 'Notes'],
	['rollcalls', 'Roll calls'],
	['weather', 'Weather']
];

/** The filter chips, sentence case. Phone only once Tailgate has logged something. */
export function timelineFilters(hasPhone: boolean): [TimelineFilter, string][] {
	return hasPhone ? [...BASE_FILTERS, ['phone', 'Phone']] : [...BASE_FILTERS];
}

const FILTER_TYPES: Record<Exclude<TimelineFilter, 'all'>, readonly string[]> = {
	checkins: ['checkin', 'checkout'],
	assignments: ['assignment', 'status_change'],
	missions: ['mission_created', 'mission_updated'],
	notes: ['note'],
	rollcalls: ['rollcall'],
	weather: ['wx_alert'],
	phone: ['tailgate_call', 'tailgate_role']
};

export function timelineFilterMatches(filter: TimelineFilter, type: string): boolean {
	return filter === 'all' || FILTER_TYPES[filter].includes(type);
}

// "<callsign> status → <value>" and 'Mission "<title>" → <value>', as
// internal/netcontrol/manager.go writes them. The value is the last token.
const STATUS_SUMMARY = /^(\S+ status → )(\S+)$/;
const MISSION_SUMMARY = /^(Mission ".*" → )(\S+)$/;

/**
 * An event's summary with stored status values replaced by the roster's
 * labels ("onscene" → "On scene", "brb" → "Standing by"), so the Timeline
 * and SitBoard speak the roster's vocabulary (review F19). Older events in
 * the database carry raw values too, so this is done here, not on the server.
 */
export function timelineSummary(type: string, summary: string): string {
	if (type === 'status_change') {
		const m = STATUS_SUMMARY.exec(summary);
		return m ? m[1] + statusLabel(m[2]) : summary;
	}
	if (type === 'mission_updated') {
		const m = MISSION_SUMMARY.exec(summary);
		return m ? m[1] + missionStatusMeta(m[2]).label : summary;
	}
	return summary;
}
