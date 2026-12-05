// The roster command bar's grammar, shown by its "?" button. Every example is
// parsed in rosterCommandHelp.test.ts, so the help can't drift from
// commandParser.ts.
import type { ParsedCommand } from './commandParser';

export interface CommandHelpRow {
	example: string;
	meaning: string;
	type: ParsedCommand['type'];
	/** The example only parses this way when KD7BBC is already checked in. */
	checkedIn?: boolean;
	/** Bike-ride nets only. */
	rideOnly?: boolean;
}

export const ROSTER_COMMAND_HELP: readonly CommandHelpRow[] = [
	{ example: 'KD7BBC', meaning: 'Check in, or find the station if it is already in the net', type: 'checkin' },
	{ example: 'KD7BBC R medical', meaning: 'Check in with traffic (R routine, P priority, W welfare, E emergency) and a category', type: 'checkin' },
	{ example: 'KD7BBC enroute', meaning: 'Set status: available, assigned, enroute, onscene, brb (Standing by), missing', type: 'status', checkedIn: true },
	{ example: 'KD7BBC note At the gate', meaning: 'Add a note to the station (n works too)', type: 'note', checkedIn: true },
	{ example: 'KD7BBC assign Search Grid A', meaning: 'Assign the station to a mission', type: 'mission_assign', checkedIn: true },
	{ example: 'KD7BBC loc Aid Station 2', meaning: 'Set position from a location name, or loc <lat> <lon>', type: 'location', checkedIn: true },
	{ example: 'KD7BBC out', meaning: 'Check the station out', type: 'checkout', checkedIn: true },
	{ example: 'mission Search Grid A', meaning: 'Create a mission', type: 'mission_create' },
	{ example: 'call SAG 2', meaning: 'Phone a Tailgate role, number or station', type: 'call' },
	{ example: 'cp3 lead', meaning: 'Record a passage at checkpoint 3', type: 'checkpoint_passage' },
	{ example: 'lead cp3', meaning: 'The lead rider passed checkpoint 3', type: 'lead_passage', rideOnly: true },
	{ example: 'sweep cp3', meaning: 'The sweep passed checkpoint 3', type: 'sweep_passage', rideOnly: true }
];

export const ROSTER_COMMAND_KEYS: readonly (readonly [string, string])[] = [
	['Enter', 'Run the command'],
	['Tab', 'Complete the suggestion'],
	['↑ ↓', 'Command history'],
	['Esc', 'Clear the command bar']
];

export function commandHelpRows(rideMode: boolean): CommandHelpRow[] {
	return ROSTER_COMMAND_HELP.filter((r) => rideMode || !r.rideOnly);
}
