import { describe, it, expect } from 'vitest';
import { netSummaryLines, popoverLeft, type NetSummaryInput } from './netHeader';

const net = (over: Partial<NetSummaryInput> = {}): NetSummaryInput => ({
	frequency: '',
	missionBrief: '',
	profile: 'general',
	...over
});

describe('netSummaryLines', () => {
	it.each([
		['nothing set', net(), []],
		['blank and whitespace-only values', net({ frequency: '   ', missionBrief: '\n\t' }), []],
		['frequency only', net({ frequency: '146.940 MHz' }), [{ kind: 'frequency', label: 'Frequency', text: '146.940 MHz' }]],
		['brief only', net({ missionBrief: 'Comms support for the ride' }), [{ kind: 'brief', label: 'Brief', text: 'Comms support for the ride' }]],
		['trims values', net({ frequency: '  146.52  ', missionBrief: ' Brief. ' }), [
			{ kind: 'frequency', label: 'Frequency', text: '146.52' },
			{ kind: 'brief', label: 'Brief', text: 'Brief.' }
		]],
		['general profile is not shown', net({ profile: 'general', frequency: 'x' }), [{ kind: 'frequency', label: 'Frequency', text: 'x' }]],
		['empty profile is not shown', net({ profile: '' }), []]
	])('%s', (_name, input, want) => {
		expect(netSummaryLines(input)).toEqual(want);
	});

	it('orders frequency, profile, brief', () => {
		const lines = netSummaryLines(net({ frequency: '146.940 MHz', missionBrief: 'Brief', profile: 'bike-ride' }), 'Bike ride');
		expect(lines.map((l) => l.kind)).toEqual(['frequency', 'profile', 'brief']);
	});

	it('names the profile by its label, falling back to its id', () => {
		expect(netSummaryLines(net({ profile: 'bike-ride' }), 'Bike ride')).toEqual([{ kind: 'profile', label: 'Profile', text: 'Bike ride' }]);
		expect(netSummaryLines(net({ profile: 'bike-ride' }))).toEqual([{ kind: 'profile', label: 'Profile', text: 'bike-ride' }]);
		expect(netSummaryLines(net({ profile: 'bike-ride' }), '  ')).toEqual([{ kind: 'profile', label: 'Profile', text: 'bike-ride' }]);
	});

	it('tolerates missing fields from an older server', () => {
		expect(netSummaryLines({} as NetSummaryInput)).toEqual([]);
	});
});

describe('popoverLeft', () => {
	// The header menus are 240-280 px wide (.pop-menu) and must stay on screen.
	it.each([
		['left-aligned under a chip on a wide panel', { left: 160, right: 264 }, 'left', 1440, 160],
		['right-aligned under ⋯ on a wide panel', { left: 430, right: 474 }, 'right', 1440, 234],
		['left-aligned chip near a phone edge is pulled in', { left: 165, right: 230 }, 'left', 390, 102],
		['right-aligned ⋯ on a phone is pulled in to fit the widest menu', { left: 330, right: 374 }, 'right', 390, 102],
		['never past the left margin', { left: 2, right: 40 }, 'right', 390, 8],
		['a viewport narrower than the menu pins to the margin', { left: 100, right: 140 }, 'left', 250, 8]
	] as const)('%s', (_name, anchor, align, vw, want) => {
		expect(popoverLeft(anchor, align, vw)).toBe(want);
	});
});

describe('popoverLeft with the rendered menu width', () => {
	// Once the menu is on screen its real width replaces the 280 px guess, so a
	// 240 px menu stays against its anchor instead of floating away from it.
	it.each([
		['right-aligned ⋯ on a phone ends at its anchor', { left: 330, right: 374 }, 'right', 390, 240, 134],
		['left-aligned chip on a phone starts at the chip when it fits', { left: 165, right: 230 }, 'left', 390, 200, 165],
		['left-aligned chip is pulled in only as far as the real width needs', { left: 165, right: 230 }, 'left', 390, 240, 142],
		['wide panel unchanged', { left: 430, right: 474 }, 'right', 1440, 240, 234]
	] as const)('%s', (_name, anchor, align, vw, w, want) => {
		expect(popoverLeft(anchor, align, vw, w)).toBe(want);
	});
});
