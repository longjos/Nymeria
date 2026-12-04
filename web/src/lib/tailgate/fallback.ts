// APRS message fallback (#134): when a seat's phone is DOWN (incl. "Number
// off") or its holder has No phone, the radio side is one click away. The
// Call button stays (Tailgate routes to the backup); this is an extra.
// Pure: no stores. Observers and Plotters never see it: the caller gates
// on $canOperate, like the Call button.
import type { PhoneStatus } from '#lib/types.js';
import type { Seat } from './resolve.js';

/** The part of a phone chip the rule reads. */
export interface FallbackChip {
	status: PhoneStatus;
	/** "☎ ?": the link or phone system is out, so the status is not known now. */
	degraded: boolean;
}

export interface MessageFallback {
	/** Upper-case call sign MessageCompose is addressed to. */
	to: string;
	/** "Send APRS message to W4ABC-9". */
	label: string;
}

const norm = (cs: string | null | undefined) => (cs ?? '').trim().toUpperCase();

/** Whether a chip says the phone can't be reached: DOWN / Number off / No phone. */
export function phoneUnreachable(chip: FallbackChip | null | undefined): boolean {
	if (!chip || chip.degraded) return false;
	return chip.status.key === 'down' || chip.status.word === 'No phone';
}

/**
 * The APRS message a seat offers when its phone is unreachable: addressed to
 * the matched check-in's first tracked station, else the check-in's own call
 * sign. Null when the phone is fine, the chip is degraded, or the seat has no
 * station to message (a checkpoint seat, nobody checked in).
 */
export function messageFallback(seat: Seat | null | undefined, chip: FallbackChip | null | undefined): MessageFallback | null {
	if (!seat || !phoneUnreachable(chip)) return null;
	if (seat.association.targetKind === 'checkpoint' || !seat.checkIn) return null;
	const tracked = (seat.checkIn.trackedStations ?? []).map((t) => norm(t.callsign)).find((c) => c !== '');
	const to = tracked ?? norm(seat.checkIn.callsign);
	if (!to) return null;
	return { to, label: `Send APRS message to ${to}` };
}
