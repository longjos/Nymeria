// The net's standing facts (frequency, profile, brief). On a wide panel the
// header shows frequency and brief under the title; on a phone the header is
// one row and these move into the lifecycle chip's menu (review F27, §3.6).
// One list, so both places say the same thing in the same order.
import type { Net } from './types';

export type NetSummaryInput = Pick<Net, 'frequency' | 'missionBrief'> & { profile?: string };

export interface NetSummaryLine {
	kind: 'frequency' | 'profile' | 'brief';
	label: string;
	text: string;
}

/** Frequency, profile (unless general), brief: trimmed, blanks omitted. */
export function netSummaryLines(net: NetSummaryInput, profileLabel?: string): NetSummaryLine[] {
	const lines: NetSummaryLine[] = [];
	const frequency = (net.frequency ?? '').trim();
	if (frequency) lines.push({ kind: 'frequency', label: 'Frequency', text: frequency });
	const profile = (net.profile ?? '').trim();
	if (profile && profile !== 'general') {
		lines.push({ kind: 'profile', label: 'Profile', text: profileLabel?.trim() || profile });
	}
	const brief = (net.missionBrief ?? '').trim();
	if (brief) lines.push({ kind: 'brief', label: 'Brief', text: brief });
	return lines;
}

/** The header menus' widths (.pop-menu min-width / max-width) and their gap
 *  to the viewport edge. */
export const POP_MENU_MIN_W = 240;
export const POP_MENU_MAX_W = 280;
export const POP_MENU_MARGIN = 8;

/** Left edge for a header menu under `anchor`: its left edge ('left') or its
 *  right edge less the menu's width ('right'), then pulled in so the menu
 *  stays on screen — on a phone the status chip sits mid-row and a
 *  left-aligned menu ran off the right edge. Before the menu renders its
 *  width is unknown: right alignment assumes the narrowest menu and the
 *  clamp the widest. Pass `menuWidth` once it is measured so the menu sits
 *  against its anchor. */
export function popoverLeft(
	anchor: { left: number; right: number },
	align: 'left' | 'right',
	viewportWidth: number,
	menuWidth?: number
): number {
	const want = align === 'left' ? anchor.left : anchor.right - (menuWidth ?? POP_MENU_MIN_W);
	const maxLeft = viewportWidth - (menuWidth ?? POP_MENU_MAX_W) - POP_MENU_MARGIN;
	return Math.max(POP_MENU_MARGIN, Math.min(want, maxLeft));
}
