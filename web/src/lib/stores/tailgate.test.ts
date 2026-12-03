import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest';
import { get } from 'svelte/store';
import {
	tailgateState,
	tailgateLink,
	tailgateClock,
	tailgateNetLinks,
	tailgateAssociations,
	lastCallFrom,
	handleTailgateMessage,
	refreshTailgateState,
	resetTailgateStore,
	isRefreshBuffering,
	tgNow,
	emptyTailgateState,
	tailgateBoardUrl,
	loadNetTailgate,
	linkNetToEvent,
	unlinkNetFromEvent,
	changeAssociations,
	tailgateMatchSheet,
	openMatchSheet,
	closeMatchSheet,
	phoneBook,
	callTray,
	callRequest,
	requestCall,
	closeCallRequest,
	placeCall,
	retryCall,
	myPhone,
	loadMyPhone,
	rememberMyPhone,
	callBlocked,
	tailgateAwaitingSnapshot,
	tailgateDegradedLine
} from './tailgate';
import { activeNet, checkIns } from './netcontrol';
import type { TailgateState, TailgateRole, NetTailgateView } from '#lib/types.js';
import { api, ApiError } from '#lib/api.js';

const ROLE: TailgateRole = {
	id: 12,
	number: '1012',
	name: 'SAG 2',
	kind: 'sag',
	lane: 'SAG',
	priority: 0,
	holder: { kind: 'extension', extension: '2109', operator: 'Rosa Diaz', callsign: 'KF4XYZ', licensed: true, label: '', state: '', since: 1764760000 },
	next: 'NET CTRL 1000'
};

function linkedState(): TailgateState {
	const s = emptyTailgateState();
	return {
		...s,
		link: { ...s.link, linked: true, state: 'ok', name: 'tg-ride', transport: 'tls', encrypted: true, pingMs: 1000 },
		node: { name: 'tg-ride', prefix: '445', pbxUp: true, startedAt: 1764740000 },
		event: { id: 3, name: 'Spring Ride 2026', short: 'SPRING RIDE', active: true, day: 1, days: 2 },
		roles: [ROLE],
		presence: [
			{ number: '2001', state: 'online', lastSeen: 1, since: 1 },
			{ number: '2109', state: 'online', lastSeen: 1764770700, since: 1764760100 }
		],
		calls: [{ id: 'b-1', parties: [{ number: '2101', role: '', roleNumber: '', state: 'up' }], startedAt: 1764770650 }],
		phones: [{ number: '2101', name: "Maria's desk", operatorCallsign: 'KD4VVC', enabled: true }],
		asOf: 1764770712,
		receivedAt: '2026-12-03T13:05:12Z',
		epoch: 1
	};
}

beforeEach(() => {
	resetTailgateStore();
});

describe('handleTailgateMessage', () => {
	it('starts empty and unlinked', () => {
		const s = get(tailgateState);
		expect(s.link.linked).toBe(false);
		expect(s.link.state).toBe('unlinked');
		expect(s.roles).toEqual([]);
	});

	it('snapshot replaces the whole state', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 1000);
		const s = get(tailgateState);
		expect(s.roles).toHaveLength(1);
		expect(s.epoch).toBe(1);
		expect(get(tailgateLink).state).toBe('ok');

		const next = { ...linkedState(), roles: [], calls: [], epoch: 2 };
		handleTailgateMessage('tailgate_snapshot', { state: next }, 2000);
		expect(get(tailgateState).roles).toEqual([]);
		expect(get(tailgateState).calls).toEqual([]);
		expect(get(tailgateState).epoch).toBe(2);
	});

	it('normalises null lists from a snapshot', () => {
		const s = { ...linkedState(), roles: null, calls: null } as unknown as TailgateState;
		handleTailgateMessage('tailgate_snapshot', { state: s }, 0);
		expect(get(tailgateState).roles).toEqual([]);
		expect(get(tailgateState).calls).toEqual([]);
	});

	it('roles, calls and phones replace their lists', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		handleTailgateMessage('tailgate_roles', { roles: [{ ...ROLE, number: '1013', name: 'SAG 3' }], asOf: 1764770720 }, 0);
		expect(get(tailgateState).roles.map((r) => r.number)).toEqual(['1013']);
		expect(get(tailgateState).asOf).toBe(1764770720);

		handleTailgateMessage('tailgate_calls', { calls: [], asOf: 1764770721 }, 0);
		expect(get(tailgateState).calls).toEqual([]);

		handleTailgateMessage('tailgate_phones', { phones: [], asOf: 1764770722 }, 0);
		expect(get(tailgateState).phones).toEqual([]);
		expect(get(tailgateState).asOf).toBe(1764770722);
	});

	it('presence upserts by number', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		handleTailgateMessage(
			'tailgate_presence',
			{
				presence: [
					{ number: '2109', state: 'offline', lastSeen: 1764770700, since: 1764770716 },
					{ number: '2300', state: 'online', lastSeen: 5, since: 5 }
				],
				asOf: 1764770716
			},
			0
		);
		const p = get(tailgateState).presence;
		expect(p).toHaveLength(3);
		expect(p.find((x) => x.number === '2109')?.state).toBe('offline');
		expect(p.find((x) => x.number === '2001')?.state).toBe('online');
		expect(p.find((x) => x.number === '2300')).toBeTruthy();
	});

	it('link merges link, node and event', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		const link = { ...linkedState().link, state: 'reconnecting' as const };
		handleTailgateMessage('tailgate_link', { link, node: { name: 'tg-ride', prefix: '445', pbxUp: false, startedAt: 1 }, event: null }, 0);
		const s = get(tailgateState);
		expect(s.link.state).toBe('reconnecting');
		expect(s.node?.pbxUp).toBe(false);
		expect(s.event).toBeNull();
		expect(s.roles).toHaveLength(1); // a link change keeps the last data
	});

	it('an unlinked link clears everything Tailgate said', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		handleTailgateMessage('tailgate_link', { link: emptyTailgateState().link, node: null, event: null }, 0);
		const s = get(tailgateState);
		expect(s.link.linked).toBe(false);
		expect(s.roles).toEqual([]);
		expect(s.presence).toEqual([]);
		expect(s.calls).toEqual([]);
		expect(s.phones).toEqual([]);
	});

	it('keeps callfrom, net links and associations', () => {
		handleTailgateMessage(
			'tailgate_callfrom',
			{ ref: 'n-7f3a', state: 'bridged', callId: 'b-9', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' },
			0
		);
		expect(get(lastCallFrom)?.callId).toBe('b-9');

		const link = { netId: 'net-1', eventId: 3, eventName: 'Spring Ride 2026', eventShort: 'SPRING RIDE', linkedBy: 'Maria', linkedAt: '2026-12-03T13:00:00Z' };
		handleTailgateMessage('tailgate_net_link', { netId: 'net-1', eventLink: link }, 0);
		expect(get(tailgateNetLinks).get('net-1')?.eventId).toBe(3);
		handleTailgateMessage('tailgate_net_link', { netId: 'net-1', eventLink: null }, 0);
		expect(get(tailgateNetLinks).get('net-1')).toBeNull();

		handleTailgateMessage('tailgate_associations', { netId: 'net-1', associations: null }, 0);
		expect(get(tailgateAssociations).get('net-1')).toEqual([]);
	});

	it('ignores malformed and unknown messages', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		handleTailgateMessage('tailgate_roles', null, 0);
		handleTailgateMessage('tailgate_snapshot', {}, 0);
		handleTailgateMessage('tailgate_mystery', { x: 1 }, 0);
		expect(get(tailgateState).roles).toHaveLength(1);
	});
});

describe('tgNow', () => {
	it('estimates Tailgate time from the last asOf and local elapsed time', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 10_000);
		expect(get(tailgateClock)).toEqual({ asOf: 1764770712, atMs: 10_000 });
		expect(tgNow(get(tailgateClock), 10_000)).toBe(1764770712);
		expect(tgNow(get(tailgateClock), 25_500)).toBe(1764770727.5);
	});

	it('re-anchors on every message that carries asOf', () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, 0);
		handleTailgateMessage('tailgate_calls', { calls: [], asOf: 1764770800 }, 50_000);
		expect(tgNow(get(tailgateClock), 52_000)).toBe(1764770802);
	});

	it('is 0 before Tailgate has said anything', () => {
		expect(tgNow(get(tailgateClock), 99_000)).toBe(0);
	});
});

describe('refreshTailgateState', () => {
	afterEach(() => {
		vi.restoreAllMocks();
	});

	it('replaces the store with the REST mirror', async () => {
		vi.spyOn(api, 'tailgateState').mockResolvedValue(linkedState());
		await refreshTailgateState();
		expect(get(tailgateState).roles).toHaveLength(1);
		expect(get(tailgateState).link.state).toBe('ok');
	});

	it('re-applies WS deltas that arrive while the fetch is in flight', async () => {
		let resolve!: (s: TailgateState) => void;
		vi.spyOn(api, 'tailgateState').mockReturnValue(new Promise<TailgateState>((r) => (resolve = r)));
		const p = refreshTailgateState();
		// Presence for 2109 goes offline over WS after the server built the
		// REST response (which still says online).
		handleTailgateMessage('tailgate_presence', {
			presence: [{ number: '2109', state: 'offline', lastSeen: 1764770720, since: 1764770720 }],
			asOf: 1764770720
		});
		resolve(linkedState());
		await p;
		const p2109 = get(tailgateState).presence.find((x) => x.number === '2109');
		expect(p2109?.state).toBe('offline');
		expect(get(tailgateState).roles).toHaveLength(1);
	});

	it('stops buffering when a newer refresh fails after an older one settled', async () => {
		let resolveA!: (s: TailgateState) => void;
		let rejectB!: (e: Error) => void;
		vi.spyOn(api, 'tailgateState')
			.mockReturnValueOnce(new Promise<TailgateState>((r) => (resolveA = r)))
			.mockReturnValueOnce(new Promise<TailgateState>((_, j) => (rejectB = j)));
		const a = refreshTailgateState();
		const b = refreshTailgateState();
		resolveA(linkedState());
		await a;
		rejectB(new Error('offline'));
		await b;
		expect(isRefreshBuffering()).toBe(false);
	});

	it('hands buffered messages to an older refresh that is still in flight', async () => {
		let resolveA!: (s: TailgateState) => void;
		let rejectB!: (e: Error) => void;
		vi.spyOn(api, 'tailgateState')
			.mockReturnValueOnce(new Promise<TailgateState>((r) => (resolveA = r)))
			.mockReturnValueOnce(new Promise<TailgateState>((_, j) => (rejectB = j)));
		const a = refreshTailgateState();
		const b = refreshTailgateState();
		handleTailgateMessage('tailgate_presence', {
			presence: [{ number: '2109', state: 'offline', lastSeen: 1764770720, since: 1764770720 }],
			asOf: 1764770720
		});
		rejectB(new Error('offline'));
		await b;
		expect(isRefreshBuffering()).toBe(true);
		resolveA(linkedState());
		await a;
		expect(isRefreshBuffering()).toBe(false);
		expect(get(tailgateState).presence.find((x) => x.number === '2109')?.state).toBe('offline');
	});

	it('keeps the current state when the fetch fails', async () => {
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() });
		vi.spyOn(api, 'tailgateState').mockRejectedValue(new Error('503'));
		await refreshTailgateState();
		expect(get(tailgateState).link.state).toBe('ok');
	});
});

describe('net ↔ event link', () => {
	const link = { netId: 'net-1', eventId: 3, eventName: 'Spring Ride 2026', eventShort: 'SPRING RIDE', linkedBy: 'Maria', linkedAt: '2026-12-03T13:00:00Z' };
	function view(over: Partial<NetTailgateView> = {}): NetTailgateView {
		return {
			linked: true,
			linkState: 'ok',
			eventLink: link,
			onAir: { id: 3, name: 'Spring Ride 2026', short: 'SPRING RIDE', active: true, day: 1, days: 2 },
			boardUrl: 'http://tg-ride:8470/',
			associations: [],
			unmatchedRoles: [],
			...over
		};
	}

	afterEach(() => vi.restoreAllMocks());

	it('loadNetTailgate fills the net link, matches and board URL', async () => {
		vi.spyOn(api, 'netTailgate').mockResolvedValue(view({ associations: null as unknown as [] }));
		await loadNetTailgate('net-1');
		expect(get(tailgateNetLinks).get('net-1')?.eventId).toBe(3);
		expect(get(tailgateAssociations).get('net-1')).toEqual([]);
		expect(get(tailgateBoardUrl)).toBe('http://tg-ride:8470/');
	});

	it('loadNetTailgate records an unlinked net as null and keeps state on failure', async () => {
		vi.spyOn(api, 'netTailgate').mockResolvedValueOnce(view({ eventLink: null })).mockRejectedValueOnce(new Error('503'));
		await loadNetTailgate('net-1');
		expect(get(tailgateNetLinks).has('net-1')).toBe(true);
		expect(get(tailgateNetLinks).get('net-1')).toBeNull();
		await loadNetTailgate('net-1');
		expect(get(tailgateNetLinks).get('net-1')).toBeNull();
	});

	it('linkNetToEvent stores the answer at once (before the WS echo)', async () => {
		const spy = vi.spyOn(api, 'linkNetTailgate').mockResolvedValue(view());
		const v = await linkNetToEvent('net-1', 3);
		expect(spy).toHaveBeenCalledWith('net-1', 3);
		expect(v.eventLink?.eventId).toBe(3);
		expect(get(tailgateNetLinks).get('net-1')?.eventShort).toBe('SPRING RIDE');
	});

	it('unlinkNetFromEvent clears the link', async () => {
		handleTailgateMessage('tailgate_net_link', { netId: 'net-1', eventLink: link }, 0);
		vi.spyOn(api, 'unlinkNetTailgate').mockResolvedValue(view({ eventLink: null }));
		await unlinkNetFromEvent('net-1');
		expect(get(tailgateNetLinks).get('net-1')).toBeNull();
	});

	it('link errors propagate and leave the store alone', async () => {
		vi.spyOn(api, 'linkNetTailgate').mockRejectedValue(new Error('409'));
		await expect(linkNetToEvent('net-1', 3)).rejects.toThrow('409');
		expect(get(tailgateNetLinks).has('net-1')).toBe(false);
	});
});

describe('station matching', () => {
	const a1 = {
		id: 'a1',
		netId: 'net-1',
		roleId: 12,
		roleNumber: '1012',
		roleName: 'SAG 2',
		targetKind: 'tactical' as const,
		targetRef: 'SAG 2',
		reason: 'tactical',
		createdBy: 'Priya',
		createdAt: '2026-12-03T13:00:00Z'
	};

	afterEach(() => vi.restoreAllMocks());

	it('changeAssociations sends add/remove and stores the answer at once', async () => {
		const spy = vi.spyOn(api, 'tailgateAssociations').mockResolvedValue({ netId: 'net-1', associations: [a1] });
		const add = [{ roleId: 12, targetKind: 'tactical' as const, targetRef: 'SAG 2', reason: 'tactical' as const }];
		const out = await changeAssociations('net-1', add, ['old']);
		expect(spy).toHaveBeenCalledWith('net-1', add, ['old']);
		expect(out).toEqual([a1]);
		expect(get(tailgateAssociations).get('net-1')).toEqual([a1]);
	});

	it('a null list from the server is stored as []', async () => {
		vi.spyOn(api, 'tailgateAssociations').mockResolvedValue({ netId: 'net-1', associations: null as unknown as [] });
		await changeAssociations('net-1', [], ['a1']);
		expect(get(tailgateAssociations).get('net-1')).toEqual([]);
	});

	it('errors propagate and leave the store alone', async () => {
		handleTailgateMessage('tailgate_associations', { netId: 'net-1', associations: [a1] }, 0);
		vi.spyOn(api, 'tailgateAssociations').mockRejectedValue(new Error('409'));
		await expect(changeAssociations('net-1', [], ['a1'])).rejects.toThrow('409');
		expect(get(tailgateAssociations).get('net-1')).toEqual([a1]);
	});

	it('the match sheet opens for one net at a time', () => {
		expect(get(tailgateMatchSheet)).toBeNull();
		openMatchSheet('net-1');
		expect(get(tailgateMatchSheet)).toBe('net-1');
		openMatchSheet('net-2');
		expect(get(tailgateMatchSheet)).toBe('net-2');
		closeMatchSheet();
		expect(get(tailgateMatchSheet)).toBeNull();
		openMatchSheet('net-1');
		resetTailgateStore();
		expect(get(tailgateMatchSheet)).toBeNull();
	});
});

describe('phoneBook (active net)', () => {
	const assoc = {
		id: 'a1',
		netId: 'net-1',
		roleId: 12,
		roleNumber: '1012',
		roleName: 'SAG 2',
		targetKind: 'tactical' as const,
		targetRef: 'SAG 2',
		reason: 'tactical',
		createdBy: '',
		createdAt: ''
	};
	const ci = {
		id: 'c1',
		netId: 'net-1',
		callsign: 'W4ABC-9',
		tacticalCall: 'Sag-2',
		operatorName: 'Rosa',
		status: 'available',
		traffic: 'none',
		source: 'aprs',
		category: 'sag',
		location: '',
		missionIds: [],
		trackedStations: [],
		checkedInAt: '2026-12-03T12:00:00Z',
		lastHeard: '2026-12-03T12:00:00Z',
		missedRollCalls: 0
	} as unknown as import('#lib/types.js').NetCheckIn;

	afterEach(() => {
		activeNet.set(null);
		checkIns.set([]);
	});

	function setup() {
		activeNet.set({ id: 'net-1' } as unknown as import('#lib/types.js').Net);
		checkIns.set([ci]);
		handleTailgateMessage('tailgate_snapshot', { state: linkedState() }, Date.now());
		handleTailgateMessage('tailgate_associations', { netId: 'net-1', associations: [assoc] }, 0);
	}

	it('is empty until the active net is linked to the on-air event', () => {
		setup();
		expect(get(phoneBook).on).toBe(false);
		expect(get(phoneBook).forCheckIn('c1')).toBeNull();
		handleTailgateMessage(
			'tailgate_net_link',
			{ netId: 'net-1', eventLink: { netId: 'net-1', eventId: 3, eventName: 'Spring Ride 2026', eventShort: 'SPRING RIDE', linkedBy: '', linkedAt: '' } },
			0
		);
		const b = get(phoneBook);
		expect(b.on).toBe(true);
		expect(b.forCheckIn('c1')?.word).toBe('Ready');
		expect(b.forStation('W4ABC-9')?.roleName).toBe('SAG 2');
	});

	it('goes away when the app link is removed', () => {
		setup();
		handleTailgateMessage(
			'tailgate_net_link',
			{ netId: 'net-1', eventLink: { netId: 'net-1', eventId: 3, eventName: '', eventShort: '', linkedBy: '', linkedAt: '' } },
			0
		);
		expect(get(phoneBook).chips).toHaveLength(1);
		handleTailgateMessage('tailgate_link', { link: { ...linkedState().link, linked: false, state: 'unlinked' }, node: null, event: null }, 0);
		expect(get(phoneBook).chips).toEqual([]);
	});
});

describe('click-to-call (#130)', () => {
	const target = { netId: 'net-1', associationId: 'a1', roleName: 'SAG 2', roleNumber: '1012', holder: 'Rosa Diaz' };
	beforeEach(() => resetTailgateStore());
	afterEach(() => vi.restoreAllMocks());

	it('placeCall dials through the server and follows progress for this user only', async () => {
		const spy = vi.spyOn(api, 'tailgateCall').mockResolvedValue({ ref: 'n-1', ringTimeout: 25 });
		const done = placeCall(target, '2101');
		expect(get(callTray).phase).toBe('dialing');
		await done;
		expect(spy).toHaveBeenCalledWith('net-1', 'a1', '2101');
		expect(get(callTray)).toMatchObject({ phase: 'ringing', ref: 'n-1', ringTimeout: 25 });

		handleTailgateMessage('tailgate_callfrom', { ref: 'n-1', state: 'caller_answered', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' });
		expect(get(callTray).phase).toBe('connecting');
		handleTailgateMessage('tailgate_callfrom', { ref: 'n-1', state: 'bridged', callId: 'b-9', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' });
		const parties = [
			{ number: '2101', role: '', roleNumber: '', state: 'up' },
			{ number: '2109', role: 'SAG 2', roleNumber: '1012', state: 'up' }
		];
		handleTailgateMessage('tailgate_calls', { calls: [{ id: 'b-9', parties, startedAt: 1 }], asOf: 2 });
		expect(get(callTray).phase).toBe('on_call');
		// A hello snapshot without the call ends it.
		handleTailgateMessage('tailgate_snapshot', { state: { ...linkedState(), calls: [] } });
		expect(get(callTray).phase).toBe('ended');
	});

	it('placeCall shows the server copy on refusal', async () => {
		vi.spyOn(api, 'tailgateCall').mockRejectedValue(
			new ApiError(422, "Can't reach 2101 right now: is it switched on?", { error: "Can't reach 2101 right now: is it switched on?", code: 'unreachable_phone' })
		);
		await placeCall(target, '2101');
		expect(get(callTray)).toMatchObject({ phase: 'failed', message: "Can't reach 2101 right now: is it switched on?", action: 'change_phone' });
	});

	it('placeCall says Tailgate is unreachable when the server is', async () => {
		vi.spyOn(api, 'tailgateCall').mockRejectedValue(new TypeError('Failed to fetch'));
		await placeCall(target, '2101');
		expect(get(callTray)).toMatchObject({ phase: 'failed', message: "Couldn't reach Nymeria's server: use the radio." });
	});

	it('retryCall dials the same target from the same phone', async () => {
		const spy = vi.spyOn(api, 'tailgateCall').mockResolvedValue({ ref: 'n-1', ringTimeout: 30 });
		await placeCall(target, '2101');
		handleTailgateMessage('tailgate_callfrom', { ref: 'n-1', state: 'no_answer', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' });
		expect(get(callTray).action).toBe('retry');
		spy.mockResolvedValue({ ref: 'n-2', ringTimeout: 30 });
		await retryCall();
		expect(spy).toHaveBeenLastCalledWith('net-1', 'a1', '2101');
		expect(get(callTray).ref).toBe('n-2');
	});

	it('a dial Tailgate answered too late keeps following its ref', async () => {
		vi.spyOn(api, 'tailgateCall').mockRejectedValue(
			new ApiError(504, "Tailgate didn't answer in time. If your phone rings, pick up; otherwise use the radio.", { code: 'dial_unknown', ref: 'n-7' })
		);
		const target = { netId: 'net-1', associationId: 'a1', roleName: 'SAG 2', roleNumber: '1012', holder: '' };
		expect(await placeCall(target, '2101')).toBe(false);
		expect(get(callTray)).toMatchObject({ phase: 'failed', ref: 'n-7' });
		handleTailgateMessage('tailgate_callfrom', { ref: 'n-7', state: 'ringing_caller', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' });
		expect(get(callTray).phase).toBe('ringing');
	});

	it('requestCall opens one confirm at a time', () => {
		requestCall({ netId: 'net-1', associationId: 'a1' });
		expect(get(callRequest)).toMatchObject({ netId: 'net-1', associationId: 'a1', pickPhone: false });
		requestCall({ netId: 'net-1', associationId: 'a2', pickPhone: true });
		expect(get(callRequest)?.associationId).toBe('a2');
		closeCallRequest();
		expect(get(callRequest)).toBeNull();
	});

	it('requestCall ignores a repeat for the same station within 1.5 s (every Call entry point)', () => {
		requestCall({ netId: 'net-1', associationId: 'a1' }, 10_000);
		closeCallRequest();
		requestCall({ netId: 'net-1', associationId: 'a1' }, 11_000);
		expect(get(callRequest)).toBeNull();
		requestCall({ netId: 'net-1', associationId: 'a1' }, 11_600);
		expect(get(callRequest)?.associationId).toBe('a1');
		closeCallRequest();
		// "Change phone" from the tray is never a double click.
		requestCall({ netId: 'net-1', associationId: 'a1', pickPhone: true }, 11_700);
		expect(get(callRequest)?.pickPhone).toBe(true);
	});

	it('my phone loads and remembers by callsign', async () => {
		vi.spyOn(api, 'myPhone').mockResolvedValue({ callsign: 'KD4VVC', extension: null, canRemember: true });
		await loadMyPhone();
		expect(get(myPhone)).toEqual({ callsign: 'KD4VVC', extension: null, canRemember: true });
		const put = vi.spyOn(api, 'setMyPhone').mockResolvedValue({ callsign: 'KD4VVC', extension: '2101', canRemember: true });
		await rememberMyPhone('2101');
		expect(put).toHaveBeenCalledWith('2101');
		expect(get(myPhone).extension).toBe('2101');
	});

	it('loadMyPhone keeps what it had when the server refuses (Observer, Plotter)', async () => {
		myPhone.set({ callsign: 'KD4VVC', extension: '2101', canRemember: true });
		vi.spyOn(api, 'myPhone').mockRejectedValue(new ApiError(403, 'forbidden', {}));
		await loadMyPhone();
		expect(get(myPhone).extension).toBe('2101');
	});
});

describe('degraded mode (#131)', () => {
	const assoc = (id: string, roleId: number, roleNumber: string, roleName: string, targetRef: string) => ({
		id,
		netId: 'net-1',
		roleId,
		roleNumber,
		roleName,
		targetKind: 'tactical' as const,
		targetRef,
		reason: 'tactical',
		createdBy: '',
		createdAt: ''
	});
	const ci = (id: string, callsign: string, tacticalCall: string) =>
		({
			id,
			netId: 'net-1',
			callsign,
			tacticalCall,
			operatorName: '',
			status: 'available',
			traffic: 'none',
			source: 'aprs',
			category: 'sag',
			location: '',
			missionIds: [],
			trackedStations: [],
			checkedInAt: '2026-12-03T12:00:00Z',
			lastHeard: '2026-12-03T12:00:00Z',
			missedRollCalls: 0
		}) as unknown as import('#lib/types.js').NetCheckIn;
	const ROLE2: TailgateRole = { ...ROLE, id: 30, number: '1030', name: 'REST 3', holder: { ...ROLE.holder!, extension: '2130' } };
	const netLink = { netId: 'net-1', eventId: 3, eventName: 'Spring Ride 2026', eventShort: 'SPRING RIDE', linkedBy: '', linkedAt: '' };

	function twoSeats(): TailgateState {
		const s = linkedState();
		return {
			...s,
			link: { ...s.link, scopes: ['read', 'dial'], lastFrameAt: '2026-12-03T13:02:00Z' },
			roles: [ROLE, ROLE2],
			presence: [...s.presence, { number: '2130', state: 'online', lastSeen: 1764770700, since: 1764760100 }]
		};
	}

	function setup() {
		activeNet.set({ id: 'net-1' } as unknown as import('#lib/types.js').Net);
		checkIns.set([ci('c1', 'W4ABC-9', 'SAG 2'), ci('c2', 'KF4XYZ', 'REST 3')]);
		handleTailgateMessage('tailgate_snapshot', { state: twoSeats() }, Date.now());
		handleTailgateMessage('tailgate_net_link', { netId: 'net-1', eventLink: netLink }, 0);
		handleTailgateMessage(
			'tailgate_associations',
			{ netId: 'net-1', associations: [assoc('a1', 12, '1012', 'SAG 2', 'SAG 2'), assoc('a2', 30, '1030', 'REST 3', 'REST 3')] },
			0
		);
	}

	function goDown() {
		const s = twoSeats();
		handleTailgateMessage('tailgate_link', { link: { ...s.link, state: 'down' }, node: s.node, event: s.event }, 0);
	}

	afterEach(() => {
		activeNet.set(null);
		checkIns.set([]);
		vi.restoreAllMocks();
	});

	it('link down: every chip is ☎ ? and Call is disabled with the reason', () => {
		setup();
		expect(get(phoneBook).chips.map((c) => c.word)).toEqual(['Ready', 'Ready']);
		expect(get(callBlocked)).toBeNull();
		expect(get(tailgateDegradedLine)).toBeNull();

		goDown();
		const b = get(phoneBook);
		expect(b.on).toBe(true);
		expect(b.chips).toHaveLength(2);
		for (const c of b.chips) {
			expect(c.label).toBe('☎ ?');
			expect(c.degraded).toBe(true);
		}
		expect(b.forCheckIn('c1')?.aria).toMatch(/^Tailgate phone for SAG 2, 1012: status unknown, Tailgate not heard since \d\d:\d\d$/);
		expect(get(callBlocked)).toBe('Tailgate unreachable: use the radio');
		expect(get(tailgateDegradedLine)?.line).toMatch(/^Phone status unknown: Tailgate not heard since \d\d:\d\d$/);
	});

	it("phone system offline: chips ☎ ?, one line, Call disabled", () => {
		setup();
		const s = twoSeats();
		handleTailgateMessage('tailgate_link', { link: s.link, node: { ...s.node!, pbxUp: false }, event: s.event }, 0);
		expect(get(phoneBook).chips.every((c) => c.label === '☎ ?')).toBe(true);
		expect(get(callBlocked)).toBe("Tailgate's phone system is offline: use the radio net");
		expect(get(tailgateDegradedLine)?.line).toBe("Tailgate's phone system is offline: use the radio net");
	});

	it('updates that arrive while down do not restore chips', () => {
		setup();
		goDown();
		handleTailgateMessage('tailgate_roles', { roles: [ROLE, ROLE2], asOf: 1764770800 }, 0);
		handleTailgateMessage('tailgate_presence', { presence: [{ number: '2109', state: 'online', lastSeen: 1764770800, since: 1 }], asOf: 1764770800 }, 0);
		expect(get(phoneBook).chips.every((c) => c.label === '☎ ?')).toBe(true);
	});

	it('reconnect restores chips only after a fresh hello snapshot', async () => {
		setup();
		goDown();
		expect(get(tailgateAwaitingSnapshot)).toBe(true);
		// The link says ok again before any snapshot: chips wait, and the
		// browser asks the server for its (fresh) mirror.
		let resolve!: (s: TailgateState) => void;
		const refresh = vi.spyOn(api, 'tailgateState').mockReturnValue(new Promise<TailgateState>((r) => (resolve = r)));
		const s = twoSeats();
		handleTailgateMessage('tailgate_link', { link: { ...s.link, state: 'ok' }, node: s.node, event: s.event }, 0);
		expect(refresh).toHaveBeenCalledTimes(1);
		expect(get(phoneBook).chips.every((c) => c.label === '☎ ?')).toBe(true);
		expect(get(tailgateDegradedLine)?.kind).toBe('catching_up');
		expect(get(callBlocked)).toBeNull(); // calls work: the link is up

		// The hello's snapshot (WS) restores them.
		handleTailgateMessage('tailgate_snapshot', { state: { ...twoSeats(), epoch: 2 } }, Date.now());
		expect(get(tailgateAwaitingSnapshot)).toBe(false);
		expect(get(phoneBook).chips.map((c) => c.word)).toEqual(['Ready', 'Ready']);
		expect(get(tailgateDegradedLine)).toBeNull();
		resolve(twoSeats());
		await Promise.resolve();
	});

	it('a failed catch-up refresh is retried on the next live frame', async () => {
		setup();
		goDown();
		const refresh = vi.spyOn(api, 'tailgateState').mockRejectedValueOnce(new Error('blip'));
		const s = twoSeats();
		handleTailgateMessage('tailgate_link', { link: { ...s.link, state: 'ok' }, node: s.node, event: s.event }, 0);
		expect(refresh).toHaveBeenCalledTimes(1);
		await Promise.resolve();
		await Promise.resolve();
		expect(get(tailgateAwaitingSnapshot)).toBe(true);

		// The server sends tailgate_link only on change; a live frame is
		// the next chance to catch up.
		refresh.mockResolvedValueOnce(twoSeats());
		handleTailgateMessage('tailgate_roles', { roles: [ROLE, ROLE2], asOf: 1764770800 }, 0);
		expect(refresh).toHaveBeenCalledTimes(2);
		await Promise.resolve();
		await Promise.resolve();
		expect(get(tailgateAwaitingSnapshot)).toBe(false);
		expect(get(phoneBook).chips.map((c) => c.word)).toEqual(['Ready', 'Ready']);
	});

	it('a REST snapshot of a live link also counts as fresh', async () => {
		setup();
		goDown();
		vi.spyOn(api, 'tailgateState').mockResolvedValue(twoSeats());
		await refreshTailgateState();
		expect(get(tailgateAwaitingSnapshot)).toBe(false);
		expect(get(phoneBook).chips.map((c) => c.word)).toEqual(['Ready', 'Ready']);
	});

	it('a snapshot of a down link (mirror reset) keeps waiting', () => {
		setup();
		const s = twoSeats();
		handleTailgateMessage('tailgate_snapshot', { state: { ...s, link: { ...s.link, state: 'connecting' } } }, Date.now());
		expect(get(tailgateAwaitingSnapshot)).toBe(true);
		expect(get(phoneBook).chips.every((c) => c.label === '☎ ?')).toBe(true);
		expect(get(tailgateDegradedLine)?.kind).toBe('connecting');
	});

	it('410 (revoked): chips, Call and the line are removed, not ☎ ?', () => {
		setup();
		const s = twoSeats();
		handleTailgateMessage('tailgate_link', { link: { ...s.link, state: 'revoked' }, node: s.node, event: s.event }, 0);
		expect(get(phoneBook).chips).toEqual([]);
		expect(get(phoneBook).on).toBe(false);
		expect(get(tailgateDegradedLine)).toBeNull();
	});

	it('an in-flight call says it lost track when Tailgate reconnected', async () => {
		setup();
		vi.spyOn(api, 'tailgateCall').mockResolvedValue({ ref: 'n-1', ringTimeout: 25 });
		await placeCall({ netId: 'net-1', associationId: 'a1', roleName: 'SAG 2', roleNumber: '1012', holder: 'Rosa Diaz' }, '2101');
		expect(get(callTray).phase).toBe('ringing');
		goDown();
		handleTailgateMessage('tailgate_snapshot', { state: { ...twoSeats(), epoch: 2 } }, Date.now());
		handleTailgateMessage('tailgate_callfrom', { ref: 'n-1', state: 'lost', netId: 'net-1', associationId: 'a1', roleNumber: '1012', roleName: 'SAG 2', from: '2101' });
		expect(get(callTray).message).toBe('Lost track of the call to SAG 2 (Tailgate reconnected)');
	});
});
