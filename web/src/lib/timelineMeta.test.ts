import { describe, it, expect } from 'vitest';
import { ROSTER_ICONS } from './rosterIcons';
import { TIMELINE_EVENT_ICONS, timelineIcon, timelineFilters, timelineFilterMatches, timelineSummary, type TimelineFilter } from './timelineMeta';

// Every event type the server writes to a net's timeline (internal/netcontrol
// logEvent, wxalert, tailgate). Emoji used to stand in for these (review F20).
const SERVER_TYPES = [
	'net_opened', 'net_closed', 'checkin', 'checkout', 'status_change', 'assignment',
	'mission_created', 'mission_updated', 'rollcall', 'note', 'note_pin', 'ncs_transfer',
	'wx_alert', 'tailgate_call', 'tailgate_role', 'pin_station', 'unpin_station',
	'device_added', 'device_removed', 'profile_changed', 'ride_config_updated'
];

// Emoji and pictographic symbols (font-dependent; review F20).
const EMOJI = /[\u{1F000}-\u{1FAFF}\u{2600}-\u{27BF}\u{2B00}-\u{2BFF}\u{FE0F}]/u;

describe('timeline icons are SVG names, never emoji', () => {
	it.each(SERVER_TYPES.map((t) => [t]))('%s has its own icon', (type) => {
		expect(TIMELINE_EVENT_ICONS[type]).toBeDefined();
		expect(timelineIcon(type)).not.toBe('dot');
	});

	it('every icon is one RosterIcon draws', () => {
		for (const icon of Object.values(TIMELINE_EVENT_ICONS)) expect(ROSTER_ICONS).toContain(icon);
	});

	it('no icon value is an emoji', () => {
		for (const icon of Object.values(TIMELINE_EVENT_ICONS)) expect(icon).not.toMatch(EMOJI);
	});

	it('an unknown type falls back to a plain dot', () => {
		expect(timelineIcon('something_new')).toBe('dot');
		expect(timelineIcon('')).toBe('dot');
	});

	it('does not read inherited keys as event types', () => {
		expect(timelineIcon('toString')).toBe('dot');
	});

	// A cancelled mission is not done: it must not get the done checkmark.
	it.each([
		['Mission "Water run" done — 2 stations released', 'check'],
		['Mission "Water run" done', 'check'],
		['Mission "Water run" → complete', 'check'],
		['Mission "Water run" cancelled — 1 station released', 'close'],
		['Mission "Water run" cancelled', 'close'],
		['Mission "Water run" → cancelled', 'close'],
		['Mission "Water run" in progress', 'flag'],
		['Mission "Water run" back to open', 'flag'],
		['Mission "Water run" reopened', 'flag'],
		['Mission "Water run" updated', 'flag'],
		['Mission "done cancelled" back to open', 'flag'],
		['Mission "x" done" in progress', 'flag']
	])('mission_updated "%s" → %s', (summary, icon) => {
		expect(timelineIcon('mission_updated', summary)).toBe(icon);
	});

	it('mission_updated with no summary keeps the type icon', () => {
		expect(timelineIcon('mission_updated')).toBe(TIMELINE_EVENT_ICONS.mission_updated);
	});
});

describe('timeline filters', () => {
	it('are sentence case', () => {
		for (const [, label] of timelineFilters(true)) {
			expect(label[0]).toBe(label[0].toUpperCase());
			expect(label.slice(1)).toBe(label.slice(1).toLowerCase());
		}
	});

	it('list "Roll calls", not "Roll Calls"', () => {
		expect(timelineFilters(false).map(([, l]) => l)).toContain('Roll calls');
	});

	it('only offer Phone once Tailgate has logged something', () => {
		expect(timelineFilters(false).map(([v]) => v)).not.toContain('phone');
		expect(timelineFilters(true).map(([v]) => v).at(-1)).toBe('phone');
	});

	const cases: [TimelineFilter, string, boolean][] = [
		['all', 'anything', true],
		['checkins', 'checkin', true],
		['checkins', 'checkout', true],
		['checkins', 'status_change', false],
		['assignments', 'assignment', true],
		['assignments', 'status_change', true],
		['assignments', 'checkin', false],
		['missions', 'mission_created', true],
		['missions', 'mission_updated', true],
		['missions', 'assignment', false],
		['notes', 'note', true],
		['notes', 'note_pin', false],
		['rollcalls', 'rollcall', true],
		['rollcalls', 'note', false],
		['weather', 'wx_alert', true],
		['weather', 'note', false],
		['phone', 'tailgate_call', true],
		['phone', 'tailgate_role', true],
		['phone', 'checkin', false]
	];
	it.each(cases)('%s matches %s: %s', (filter, type, want) => {
		expect(timelineFilterMatches(filter, type)).toBe(want);
	});
});

// The server writes raw stored values into status summaries
// ("W4CMD status → onscene"); the timeline and SitBoard show the roster's
// words instead (review F19: one status vocabulary).
describe('timelineSummary: status values read as roster labels', () => {
	it.each([
		['status_change', 'W4CMD status → onscene', 'W4CMD status → On scene'],
		['status_change', 'KD4VVC-9 status → brb', 'KD4VVC-9 status → Standing by'],
		['status_change', 'N4MED status → available', 'N4MED status → Available'],
		['status_change', 'N4MED status → missing', 'N4MED status → Missing'],
		['status_change', 'N4MED marked missing after 2 missed roll calls', 'N4MED marked missing after 2 missed roll calls'],
		['mission_updated', 'Mission "Water stop" → complete', 'Mission "Water stop" → Done'],
		['mission_updated', 'Mission "A → B" → active', 'Mission "A → B" → In progress'],
		['mission_updated', 'Mission "Water stop" → cancelled', 'Mission "Water stop" → Cancelled'],
		['mission_updated', 'Mission "Water stop" cancelled — 2 stations released', 'Mission "Water stop" cancelled — 2 stations released'],
		['checkin', 'W4CMD checked in', 'W4CMD checked in'],
		['note', '[general] status → onscene', '[general] status → onscene']
	])('%s %j → %j', (type, summary, want) => {
		expect(timelineSummary(type, summary)).toBe(want);
	});

	it('leaves an unknown status value as the server wrote it', () => {
		expect(timelineSummary('status_change', 'W4CMD status → teleported')).toBe('W4CMD status → teleported');
	});
});
