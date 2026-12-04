// Degraded mode (#131): when Tailgate can't be trusted for phone status,
// say it once. One line above the roster, the course list and the SAG
// dock; every chip collapses to a muted "☎ ?" (rows keep their layout);
// Call stays in place, disabled, with the reason as its name and tooltip.
// No toasts (owner decision): a green chip on a dead link is worse than no
// chip, and a toast per row is worse than one line.
//
// Not degraded: `reconnecting` (chips keep their last state with as-of),
// and the "off" states (unlinked, revoked, stopped), where chips and Call
// are removed altogether. Pure: no stores.
import type { TailgateLinkView, TailgateNode } from '#lib/types.js';

export type DegradedKind = 'connecting' | 'link_down' | 'catching_up' | 'pbx_off';

export interface DegradedState {
	kind: DegradedKind;
	/** The one line: "Phone status unknown: Tailgate not heard since 13:02". */
	line: string;
	/** Ends each "☎ ?" chip's accessible name: "Tailgate not heard since 13:02". */
	chipReason: string;
	/** Why Call is disabled, or null when calls still work (catching up). */
	callReason: string | null;
	/**
	 * Changes only when what the line means changes: the polite status
	 * region is keyed on it, so it is announced once, not on every tick.
	 */
	key: string;
}

export const LINK_DOWN_CALL_REASON = 'Tailgate unreachable: use the radio';
export const PBX_OFF_LINE = "Tailgate's phone system is offline: use the radio net";

export interface DegradedInput {
	link: TailgateLinkView;
	node: TailgateNode | null;
	/**
	 * The link went down (or Nymeria restarted) and no fresh hello snapshot
	 * has arrived since: nothing Tailgate said before can be trusted yet.
	 */
	awaitingSnapshot?: boolean;
	/** Formats a Nymeria ISO time as "13:02". */
	fmt?: (iso: string) => string;
}

function hhmm(iso: string): string {
	const d = new Date(iso);
	return Number.isNaN(d.getTime()) ? '' : d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false });
}

/** The system-wide phone state, or null when chips can be trusted (or are off). */
export function degradedState(i: DegradedInput): DegradedState | null {
	const l = i.link;
	if (!l.linked) return null;
	switch (l.state) {
		case 'unlinked':
		case 'revoked':
		case 'stopped':
			return null;
		case 'connecting': {
			const reason = 'connecting to Tailgate';
			return {
				kind: 'connecting',
				line: `Phone status unknown: ${reason}…`,
				chipReason: reason,
				callReason: LINK_DOWN_CALL_REASON,
				key: 'connecting'
			};
		}
		case 'down': {
			const at = l.lastFrameAt ? (i.fmt ?? hhmm)(l.lastFrameAt) : '';
			const reason = `Tailgate not heard since ${at || 'Nymeria started'}`;
			return {
				kind: 'link_down',
				line: `Phone status unknown: ${reason}`,
				chipReason: reason,
				callReason: LINK_DOWN_CALL_REASON,
				key: `link_down:${at}`
			};
		}
		default:
			break;
	}
	if (i.awaitingSnapshot) {
		const reason = 'Tailgate is back, catching up';
		return { kind: 'catching_up', line: `Phone status unknown: ${reason}…`, chipReason: reason, callReason: null, key: 'catching_up' };
	}
	if (i.node && i.node.pbxUp === false) {
		return {
			kind: 'pbx_off',
			line: PBX_OFF_LINE,
			chipReason: "Tailgate's phone system is offline",
			callReason: PBX_OFF_LINE,
			key: 'pbx_off'
		};
	}
	return null;
}

export interface DegradedLineInput extends DegradedInput {
	/** The net is linked to a Tailgate event (chips belong here at all). */
	netLinked: boolean;
	/** The net shows phone chips right now (phoneBook.on). */
	phonesOn: boolean;
}

/**
 * The line for one net's lists, or null. A link problem shows for any net
 * linked to an event, even before chips exist (after a restart the line is
 * the only sign phones are being looked after). "Phone system offline"
 * needs chips: when the net's event is off air its banner already says
 * phone status is off.
 */
export function degradedLine(i: DegradedLineInput): DegradedState | null {
	if (!i.netLinked) return null;
	const d = degradedState(i);
	if (!d) return null;
	if ((d.kind === 'pbx_off' || d.kind === 'catching_up') && !i.phonesOn) return null;
	return d;
}
