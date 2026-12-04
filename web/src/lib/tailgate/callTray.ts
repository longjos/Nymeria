// The call tray (#130): one call at a time per user, from the click to
// "Call ended". A pure reducer over what the server says (the 202 answer,
// tailgate_callfrom progress, tailgate_calls); the component only renders
// it. Times are the browser's clock (ms) passed in by the caller.
//
// Screen readers hear `announcement`, which changes only when the state
// does; the timer is drawn from trayTimer() and never announced.
import type { TailgateCall, TailgateCallFrom } from '#lib/types.js';
import { isRinging } from './status.js';

/** The role being called, as the tray names it. */
export interface CallTarget {
	netId: string;
	associationId: string;
	roleName: string;
	roleNumber: string;
	/** Who holds it in Tailgate ("Rosa Diaz"), '' when nobody or unknown. */
	holder: string;
}

export type TrayPhase = 'idle' | 'dialing' | 'ringing' | 'connecting' | 'bridged' | 'on_call' | 'ended' | 'failed';
export type TrayTone = 'info' | 'warn' | 'error';
export type TrayButton = 'retry' | 'change_phone' | null;

export interface TrayState {
	phase: TrayPhase;
	target: CallTarget | null;
	/** The operator's phone, rung first. */
	from: string;
	ref: string | null;
	ringTimeout: number;
	ringSince: number | null;
	callId: string | null;
	/** The call has been seen in `calls` (only then can it end). */
	seenCall: boolean;
	/**
	 * The outcome is not known here, not failed: Tailgate answered too late
	 * (dial_unknown), or its stream reconnected mid-dial (lost). The dial
	 * carries on without the stream, so progress for `ref` may still come.
	 */
	unknown: boolean;
	/** When `bridged` arrived (ms), for the unseen-call safety stop. */
	bridgedSince: number | null;
	onCallSince: number | null;
	durationSec: number | null;
	message: string;
	tone: TrayTone;
	action: TrayButton;
	announcement: string;
	/** +1 per announcement. */
	seq: number;
}

export type TrayAction =
	| { type: 'dial'; target: CallTarget; from: string; at: number }
	| { type: 'accepted'; ref: string; ringTimeout: number; at: number }
	/** `ref` comes with dial_unknown (504): Tailgate may still place that call. */
	| { type: 'refused'; code: string; message: string; ref?: string; at: number }
	/**
	 * `calls` is the mirror's current calls: apps.md §8.2 does not order the
	 * calls frame and the callfrom frame, so `bridged` is checked against them.
	 */
	| { type: 'callfrom'; msg: TailgateCallFrom; calls?: TailgateCall[]; at: number }
	/** The clock moved (the tray's one-second tick). */
	| { type: 'tick'; at: number }
	| { type: 'calls'; calls: TailgateCall[]; at: number }
	| { type: 'dismiss' };

const DEFAULT_RING = 30;

/**
 * A bridged call that never appears in `calls` within this long (it came
 * and went before we looked, or Tailgate dropped it) stops being tracked,
 * so the tray can't stay "Ringing…" forever.
 */
export const BRIDGE_UNSEEN_MS = 15_000;

export function idleTray(): TrayState {
	return {
		phase: 'idle',
		target: null,
		from: '',
		ref: null,
		ringTimeout: DEFAULT_RING,
		ringSince: null,
		callId: null,
		seenCall: false,
		unknown: false,
		bridgedSince: null,
		onCallSince: null,
		durationSec: null,
		message: '',
		tone: 'info',
		action: null,
		announcement: '',
		seq: 0
	};
}

/** A call is being placed or is up: a second Call must ask first. */
export function trayBusy(s: TrayState): boolean {
	return s.phase === 'dialing' || s.phase === 'ringing' || s.phase === 'connecting' || s.phase === 'bridged' || s.phase === 'on_call';
}

function label(t: CallTarget | null): string {
	return t ? `${t.roleName} · ${t.roleNumber}` : 'the station';
}

function mmss(sec: number): string {
	const s = Math.max(0, Math.floor(sec));
	return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

/** Move to a phase with its sentence; announces only when something changed. */
function to(s: TrayState, phase: TrayPhase, message: string, extra: Partial<TrayState> = {}): TrayState {
	const tone: TrayTone = extra.tone ?? (phase === 'failed' ? 'error' : 'info');
	const next: TrayState = { ...s, ...extra, phase, message, tone, action: extra.action ?? null };
	if (s.phase === phase && s.message === message) return { ...next, announcement: s.announcement, seq: s.seq };
	return { ...next, announcement: message, seq: s.seq + 1 };
}

function failedCopy(s: TrayState, msg: TailgateCallFrom): { message: string; action: TrayButton } {
	switch (msg.error) {
		case 'busy':
			return { message: `Your phone ${s.from} is on another call.`, action: 'change_phone' };
		case 'unreachable':
			return { message: `Tailgate couldn't reach ${label(s.target)}: use the radio.`, action: null };
		case 'pbx_down':
			return { message: "Tailgate's phone system is offline: use the radio net.", action: null };
		default:
			return { message: "Tailgate couldn't place the call.", action: 'retry' };
	}
}

/** Whether a callfrom frame is about the call the tray is showing. */
function ours(s: TrayState, msg: TailgateCallFrom): boolean {
	if (s.phase === 'idle' || !s.target) return false;
	if (s.ref) return msg.ref === s.ref;
	// Progress can beat the 202 answer: match the pending dial.
	return s.phase === 'dialing' && msg.associationId === s.target.associationId && msg.from === s.from;
}

function onCallFrom(s0: TrayState, msg: TailgateCallFrom, at: number, calls?: TailgateCall[]): TrayState {
	if (!ours(s0, msg)) return s0;
	// dial_unknown or lost: progress for the dial came after all; carry on from dialing.
	const s = s0.phase === 'failed' && s0.unknown ? { ...s0, phase: 'dialing' as const, unknown: false } : s0;
	const withRef = s.ref ? s : { ...s, ref: msg.ref };
	switch (msg.state) {
		case 'ringing_caller':
			if (s.phase !== 'dialing' && s.phase !== 'ringing') return s0;
			return to(withRef, 'ringing', `Ringing your phone ${s.from}… pick up the handset`, { ringSince: s.ringSince ?? at });
		case 'caller_answered':
			if (s.phase !== 'dialing' && s.phase !== 'ringing') return s0;
			return to(withRef, 'connecting', `Connecting you to ${label(s.target)}…`);
		case 'bridged': {
			if (s.phase === 'bridged' || s.phase === 'on_call' || s.phase === 'ended') return s0;
			const b = to(withRef, 'bridged', `Ringing ${label(s.target)}…`, { callId: msg.callId ?? null, bridgedSince: at });
			// The calls frame may already have come: only a present call counts.
			return calls && b.callId && calls.some((c) => c.id === b.callId) ? onCalls(b, calls, at) : b;
		}
		case 'no_answer':
			return to(withRef, 'failed', `Your phone ${s.from} didn't answer.`, { action: 'retry' });
		case 'failed': {
			const c = failedCopy(s, msg);
			return to(withRef, 'failed', c.message, { action: c.action });
		}
		case 'lost':
			// Only the progress display is lost (apps.md §8.2 at ca66b76): the
			// dial goes on, so never say it failed, offer no retry, and pick
			// it up again if a later callfrom for the ref arrives.
			if (s.phase === 'bridged' || s.phase === 'on_call') return s0; // calls keeps telling us
			return to(withRef, 'failed', `Lost track of the call to ${s.target?.roleName ?? 'the station'} (Tailgate reconnected)`, {
				tone: 'warn',
				unknown: true
			});
		default:
			return s0;
	}
}

function onCalls(s: TrayState, calls: TailgateCall[], at: number): TrayState {
	if (!s.callId || (s.phase !== 'connecting' && s.phase !== 'bridged' && s.phase !== 'on_call')) return s;
	const c = calls.find((x) => x.id === s.callId);
	if (!c) {
		if (!s.seenCall) return unseenTimeout(s, at); // the calls frame may predate the bridge
		if (s.phase === 'on_call' && s.onCallSince !== null) {
			const d = (at - s.onCallSince) / 1000;
			return to(s, 'ended', `Call ended · ${mmss(d)}`, { durationSec: Math.floor(d) });
		}
		return to(s, 'ended', 'Call ended');
	}
	const seen = s.seenCall ? s : { ...s, seenCall: true };
	if (s.phase === 'on_call') return seen;
	const answered = (c.parties ?? []).some((p) => p.number !== s.from && !isRinging(p.state));
	if (!answered) return seen;
	const who = s.target?.holder ? ` (${s.target.holder})` : '';
	return to(seen, 'on_call', `On call with ${label(s.target)}${who}`, { onCallSince: at });
}

/** End a bridge that never showed up in `calls` after BRIDGE_UNSEEN_MS. */
function unseenTimeout(s: TrayState, at: number): TrayState {
	if (s.phase !== 'bridged' || s.seenCall || s.bridgedSince === null) return s;
	if (at - s.bridgedSince < BRIDGE_UNSEEN_MS) return s;
	return to(s, 'ended', 'Call ended');
}

export function trayReducer(s: TrayState, a: TrayAction): TrayState {
	switch (a.type) {
		case 'dial':
			return to({ ...idleTray(), seq: s.seq, announcement: s.announcement }, 'dialing', `Asking Tailgate to ring your phone ${a.from}…`, {
				target: a.target,
				from: a.from
			});
		case 'accepted': {
			if (s.phase === 'idle' || (s.ref && s.ref !== a.ref)) return s;
			const ring = a.ringTimeout > 0 ? a.ringTimeout : DEFAULT_RING;
			const base = { ...s, ref: a.ref, ringTimeout: ring };
			if (s.phase !== 'dialing') return base;
			return to(base, 'ringing', `Ringing your phone ${s.from}… pick up the handset`, { ringSince: a.at });
		}
		case 'refused':
			if (s.phase !== 'dialing') return s;
			return to(s, 'failed', a.message, {
				...(a.code === 'dial_unknown' && a.ref ? { ref: a.ref, unknown: true, tone: 'warn' as const } : {}),
				action: a.code === 'busy' || a.code === 'unreachable_phone' || a.code === 'bad_from' ? 'change_phone' : null
			});
		case 'callfrom':
			return onCallFrom(s, a.msg, a.at, a.calls);
		case 'tick':
			return unseenTimeout(s, a.at);
		case 'calls':
			return onCalls(s, a.calls, a.at);
		case 'dismiss':
			return { ...idleTray(), seq: s.seq, announcement: '' };
	}
}

/** The visible clock: ring countdown ("24 s") or call length ("0:42"). */
export function trayTimer(s: TrayState, nowMs: number): string {
	if (s.phase === 'ringing' && s.ringSince !== null) {
		return `${Math.max(0, Math.ceil(s.ringTimeout - (nowMs - s.ringSince) / 1000))} s`;
	}
	if (s.phase === 'on_call' && s.onCallSince !== null) return mmss((nowMs - s.onCallSince) / 1000);
	return '';
}
