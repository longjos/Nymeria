import { describe, it, expect } from 'vitest';
import { parseCommand } from './commandParser';
import { ROSTER_COMMAND_HELP, ROSTER_COMMAND_KEYS, commandHelpRows } from './rosterCommandHelp';

describe('roster command help', () => {
	it.each(ROSTER_COMMAND_HELP.map((r) => [r.example, r] as const))('"%s" parses as documented', (_ex, row) => {
		// Examples address KD7BBC; status rows need it checked in, check-in rows must not.
		const checkedIn = row.checkedIn ? ['KD7BBC'] : [];
		expect(parseCommand(row.example, checkedIn).type).toBe(row.type);
	});

	it('documents every traffic code and the Standing by alias', () => {
		const text = ROSTER_COMMAND_HELP.map((r) => `${r.example} ${r.meaning}`).join(' ');
		for (const word of ['R', 'P', 'W', 'E', 'brb', 'Standing by']) expect(text).toContain(word);
	});

	it('hides ride-only rows outside a bike-ride net', () => {
		const ride = commandHelpRows(true);
		const plain = commandHelpRows(false);
		expect(plain.every((r) => !r.rideOnly)).toBe(true);
		expect(ride.length).toBeGreaterThan(plain.length);
		expect(ride.some((r) => r.type === 'lead_passage')).toBe(true);
	});

	it('names the keyboard keys', () => {
		expect(ROSTER_COMMAND_KEYS.map(([k]) => k)).toEqual(['Enter', 'Tab', '↑ ↓', 'Esc']);
	});
});
