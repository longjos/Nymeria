import { describe, it, expect } from 'vitest';
import { idleTray, trayReducer, trayTimer, trayBusy, type TrayState, type TrayAction, type CallTarget } from './callTray.js';
import type { TailgateCall, TailgateCallFrom } from '#lib/types.js';

const target: CallTarget = { netId: 'n1', associationId: 'a-sag2', roleName: 'SAG 2', roleNumber: '1012', holder: 'Rosa Diaz' };
const T0 = 1_000_000;

function run(actions: TrayAction[], s: TrayState = idleTray()): TrayState {
	return actions.reduce(trayReducer, s);
}

function cf(state: TailgateCallFrom['state'], extra: Partial<TailgateCallFrom> = {}): TailgateCallFrom {
	return { ref: 'n-1', state, netId: 'n1', associationId: 'a-sag2', roleNumber: '1012', roleName: 'SAG 2', from: '2101', ...extra };
}

function call(state: string): TailgateCall {
	return {
		id: 'b-9',
		parties: [
			{ number: '2101', role: '', roleNumber: '', state: 'up' },
			{ number: '2109', role: 'SAG 2', roleNumber: '1012', state }
		],
		startedAt: 1
	};
}

const dial: TrayAction = { type: 'dial', target, from: '2101', at: T0 };
const accepted: TrayAction = { type: 'accepted', ref: 'n-1', ringTimeout: 30, at: T0 + 200 };

describe('trayReducer: the happy path', () => {
	it('walks dialing → ringing → connecting → bridged → on call → ended', () => {
		let s = run([dial]);
		expect(s.phase).toBe('dialing');
		expect(s.message).toBe('Asking Tailgate to ring your phone 2101…');
		expect(trayBusy(s)).toBe(true);

		s = run([accepted], s);
		expect(s.phase).toBe('ringing');
		expect(s.message).toBe('Ringing your phone 2101… pick up the handset');
		expect(trayTimer(s, T0 + 200)).toBe('30 s');
		expect(trayTimer(s, T0 + 6_200)).toBe('24 s');
		expect(trayTimer(s, T0 + 60_000)).toBe('0 s');

		s = run([{ type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 300 }], s);
		expect(s.phase).toBe('ringing');

		s = run([{ type: 'callfrom', msg: cf('caller_answered'), at: T0 + 5_000 }], s);
		expect(s.phase).toBe('connecting');
		expect(s.message).toBe('Connecting you to SAG 2 · 1012…');
		expect(trayTimer(s, T0 + 6_000)).toBe('');

		s = run([{ type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), at: T0 + 5_500 }], s);
		expect(s.phase).toBe('bridged');
		expect(s.callId).toBe('b-9');
		expect(s.message).toBe('Ringing SAG 2 · 1012…');

		s = run([{ type: 'calls', calls: [call('ringing')], at: T0 + 6_000 }], s);
		expect(s.phase).toBe('bridged');

		s = run([{ type: 'calls', calls: [call('up')], at: T0 + 10_000 }], s);
		expect(s.phase).toBe('on_call');
		expect(s.message).toBe('On call with SAG 2 · 1012 (Rosa Diaz)');
		expect(trayTimer(s, T0 + 52_000)).toBe('0:42');

		s = run([{ type: 'calls', calls: [], at: T0 + 140_000 }], s);
		expect(s.phase).toBe('ended');
		expect(s.message).toBe('Call ended · 2:10');
		expect(trayBusy(s)).toBe(false);
		expect(trayTimer(s, T0 + 141_000)).toBe('');
	});

	it('takes progress that beats the 202 answer (matched on association and phone)', () => {
		let s = run([dial, { type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 100 }]);
		expect(s.phase).toBe('ringing');
		expect(s.ref).toBe('n-1');
		s = run([accepted], s);
		expect(s.phase).toBe('ringing');
		expect(s.ringTimeout).toBe(30);
	});

	it('ignores other calls’ progress', () => {
		const s0 = run([dial, accepted]);
		expect(trayReducer(s0, { type: 'callfrom', msg: cf('caller_answered', { ref: 'n-other' }), at: T0 + 1 })).toBe(s0);
		const d = run([dial]);
		expect(trayReducer(d, { type: 'callfrom', msg: cf('ringing_caller', { ref: 'n-x', from: '2102' }), at: T0 + 1 })).toBe(d);
		expect(trayReducer(idleTray(), { type: 'callfrom', msg: cf('ringing_caller'), at: T0 })).toEqual(idleTray());
	});

	it('does not end a bridged call before the call has been seen in calls', () => {
		let s = run([dial, accepted, { type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), at: T0 + 1 }]);
		s = run([{ type: 'calls', calls: [], at: T0 + 2 }], s);
		expect(s.phase).toBe('bridged');
		s = run([{ type: 'calls', calls: [call('ringing')], at: T0 + 3 }, { type: 'calls', calls: [], at: T0 + 4 }], s);
		expect(s.phase).toBe('ended');
		expect(s.message).toBe('Call ended');
	});
});

describe('trayReducer: calls and bridged in either order', () => {
	it('ends a call whose calls frame arrived before the bridged progress', () => {
		// Tailgate sent calls (b-9 present) first; the store passes the mirror's calls with the callfrom.
		let s = run([dial, accepted, { type: 'calls', calls: [call('ringing')], at: T0 + 1_000 }]);
		s = run([{ type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), calls: [call('ringing')], at: T0 + 1_100 }], s);
		expect(s.phase).toBe('bridged');
		expect(s.seenCall).toBe(true);
		s = run([{ type: 'calls', calls: [], at: T0 + 20_000 }], s);
		expect(s.phase).toBe('ended');
		expect(s.message).toBe('Call ended');
		expect(trayBusy(s)).toBe(false);
	});

	it('goes straight on call when the mirror already shows the role answered', () => {
		const s = run([dial, accepted, { type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), calls: [call('up')], at: T0 + 1_100 }]);
		expect(s.phase).toBe('on_call');
	});

	it('stops tracking a bridged call that never shows up in calls', () => {
		let s = run([dial, accepted, { type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), calls: [], at: T0 + 1_000 }]);
		s = run([{ type: 'tick', at: T0 + 5_000 }], s);
		expect(s.phase).toBe('bridged');
		s = run([{ type: 'tick', at: T0 + 1_000 + 15_000 }], s);
		expect(s.phase).toBe('ended');
		expect(trayBusy(s)).toBe(false);
	});

	it('ticks change nothing outside an unseen bridge', () => {
		const s = run([dial, accepted]);
		expect(trayReducer(s, { type: 'tick', at: T0 + 60_000 })).toBe(s);
		const seen = run([{ type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), calls: [call('ringing')], at: T0 + 1_000 }], s);
		expect(trayReducer(seen, { type: 'tick', at: T0 + 600_000 })).toBe(seen);
	});
});

describe('trayReducer: Tailgate answered too late (dial_unknown)', () => {
	const unknown: TrayAction = { type: 'refused', code: 'dial_unknown', ref: 'n-1', message: "Tailgate didn't answer in time. If your phone rings, pick up; otherwise use the radio.", at: T0 + 10_000 };

	it('keeps following the ref, so later progress still shows', () => {
		let s = run([dial, unknown]);
		expect(s.phase).toBe('failed');
		expect(s.ref).toBe('n-1');
		expect(trayBusy(s)).toBe(false);
		s = run([{ type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 11_000 }], s);
		expect(s.phase).toBe('ringing');
		s = run([{ type: 'callfrom', msg: cf('caller_answered'), at: T0 + 12_000 }, { type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), at: T0 + 12_500 }], s);
		expect(s.phase).toBe('bridged');
		expect(s.message).toBe('Ringing SAG 2 · 1012…');
	});

	it('ignores progress for other refs, and a plain failure stays failed', () => {
		const s = run([dial, unknown]);
		expect(trayReducer(s, { type: 'callfrom', msg: cf('ringing_caller', { ref: 'n-2' }), at: T0 + 11_000 })).toBe(s);
		const f = run([dial, accepted, { type: 'callfrom', msg: cf('no_answer'), at: T0 + 30_000 }]);
		expect(run([{ type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 31_000 }], f).phase).toBe('failed');
	});
});

describe('trayReducer: announcements', () => {
	it('announce state changes only, never the timer or repeats', () => {
		const s1 = run([dial, accepted]);
		// The same frame again is the same state: nothing new to say.
		const s2 = trayReducer(s1, { type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 400 });
		expect(s2.announcement).toBe(s1.announcement);
		expect(s2.seq).toBe(s1.seq);
		// Time passing changes the timer text only (the reducer never sees it).
		expect(trayTimer(s1, T0 + 1_000)).not.toBe(trayTimer(s1, T0 + 2_000));
		const s3 = trayReducer(s2, { type: 'callfrom', msg: cf('caller_answered'), at: T0 + 500 });
		expect(s3.seq).toBe(s2.seq + 1);
		expect(s3.announcement).toBe('Connecting you to SAG 2 · 1012…');
		// Calls frames that change nothing don't re-announce.
		const s4 = run([{ type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), at: T0 + 600 }, { type: 'calls', calls: [call('up')], at: T0 + 700 }], s3);
		const s5 = trayReducer(s4, { type: 'calls', calls: [call('up')], at: T0 + 800 });
		expect(s5).toBe(s4);
	});
});

describe('trayReducer: failures', () => {
	const failures: [string, TrayAction, string, string | null][] = [
		['no answer', { type: 'callfrom', msg: cf('no_answer'), at: T0 + 30_000 }, "Your phone 2101 didn't answer.", 'retry'],
		['failed busy', { type: 'callfrom', msg: cf('failed', { error: 'busy' }), at: T0 + 1 }, 'Your phone 2101 is on another call.', 'change_phone'],
		['failed unreachable', { type: 'callfrom', msg: cf('failed', { error: 'unreachable' }), at: T0 + 1 }, "Tailgate couldn't reach SAG 2 · 1012: use the radio.", null],
		['failed pbx', { type: 'callfrom', msg: cf('failed', { error: 'pbx_down' }), at: T0 + 1 }, "Tailgate's phone system is offline: use the radio net.", null],
		['failed internal', { type: 'callfrom', msg: cf('failed', { error: 'internal' }), at: T0 + 1 }, "Tailgate couldn't place the call.", 'retry'],
		['refused unreachable', { type: 'refused', code: 'unreachable_phone', message: "Can't reach 2101 right now: is it switched on?", at: T0 + 1 }, "Can't reach 2101 right now: is it switched on?", 'change_phone'],
		['refused busy', { type: 'refused', code: 'busy', message: 'Your phone 2101 is on another call.', at: T0 + 1 }, 'Your phone 2101 is on another call.', 'change_phone'],
		['refused rate', { type: 'refused', code: 'rate_limited', message: 'Too many calls from Nymeria in a minute: wait 20 s.', at: T0 + 1 }, 'Too many calls from Nymeria in a minute: wait 20 s.', null],
		['refused scope', { type: 'refused', code: 'scope', message: "Tailgate doesn't let this app ring phones. Ask the Tailgate admin.", at: T0 + 1 }, "Tailgate doesn't let this app ring phones. Ask the Tailgate admin.", null]
	];
	for (const [name, action, message, act] of failures) {
		it(name, () => {
			const s = run([dial, ...(action.type === 'refused' ? [] : [accepted]), action]);
			expect(s.phase).toBe('failed');
			expect(s.tone).toBe('error');
			expect(s.message).toBe(message);
			expect(s.action).toBe(act);
			expect(s.announcement).toBe(message);
			expect(trayBusy(s)).toBe(false);
		});
	}

	it('says it lost track of the call when Tailgate reconnected', () => {
		const s = run([dial, accepted, { type: 'callfrom', msg: cf('lost'), at: T0 + 1 }]);
		expect(s.phase).toBe('failed');
		expect(s.tone).toBe('warn');
		expect(s.message).toBe('Lost track of the call to SAG 2 (Tailgate reconnected)');
		// The dial carries on without the stream (apps.md §8.2 at ca66b76):
		// "lost" is about the progress display, never that the call failed,
		// and offers no retry that would ring a second call.
		expect(s.message.toLowerCase()).not.toMatch(/fail|couldn't|could not|ended/);
		expect(s.action).toBeNull();
	});

	it('picks the call up again when a later callfrom for the ref arrives', () => {
		let s = run([dial, accepted, { type: 'callfrom', msg: cf('lost'), at: T0 + 1 }]);
		s = trayReducer(s, { type: 'callfrom', msg: cf('bridged', { callId: 'b-9' }), at: T0 + 2 });
		expect(s.phase).toBe('bridged');
		expect(s.callId).toBe('b-9');
		expect(s.message).toBe('Ringing SAG 2 · 1012…');
		s = trayReducer(s, { type: 'calls', calls: [call('up')], at: T0 + 3 });
		expect(s.phase).toBe('on_call');
	});

	it('a later ringing_caller after lost shows the phone ringing again', () => {
		const s = run([dial, accepted, { type: 'callfrom', msg: cf('lost'), at: T0 + 1 }, { type: 'callfrom', msg: cf('ringing_caller'), at: T0 + 2 }]);
		expect(s.phase).toBe('ringing');
	});

	it('a refusal after progress started is ignored (it was about something else)', () => {
		const s = run([dial, accepted]);
		expect(trayReducer(s, { type: 'refused', code: 'busy', message: 'x', at: T0 + 2 })).toBe(s);
	});

	it('dismiss goes idle', () => {
		expect(run([dial, { type: 'dismiss' }]).phase).toBe('idle');
	});

	it('a new dial replaces whatever the tray showed', () => {
		const s = run([dial, accepted, { type: 'callfrom', msg: cf('no_answer'), at: T0 + 1 }, { ...dial, at: T0 + 5 } as TrayAction]);
		expect(s.phase).toBe('dialing');
		expect(s.ref).toBeNull();
	});
});
