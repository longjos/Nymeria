import { describe, it, expect } from 'vitest';
import {
	normalizeTactical,
	baseCall,
	isActiveCheckIn,
	resolveCheckIn,
	checkpointsFrom,
	checkpointLabel,
	targetView,
	reasonWord,
	preChecked,
	suggestionLabel,
	pickerOptions,
	filterOptions,
	groupOptions,
	matchedRows,
	unmatchedRoles,
	matchCounts,
	unmatchedInNet,
	moveActive,
	matchingPaused,
	linkedToast,
	suggestionKey,
	unseenSuggestions,
	newMatchesText,
	type MatchCheckpoint
} from './match';
import type {
	NetCheckIn,
	TailgateAssociation,
	TailgateRole,
	TailgateSuggestion,
	CheckpointWithPassages,
	TailgateLinkView
} from '#lib/types.js';

function ci(id: string, callsign: string, tacticalCall = '', over: Partial<NetCheckIn> = {}): NetCheckIn {
	return {
		id,
		netId: 'n1',
		callsign,
		tacticalCall,
		operatorName: '',
		status: 'available',
		traffic: 'none',
		source: 'voice',
		category: 'general',
		location: '',
		missionIds: [],
		trackedStations: [],
		checkedInAt: '2026-05-02T07:00:00Z',
		lastHeard: '2026-05-02T07:00:00Z',
		missedRollCalls: 0,
		...over
	} as NetCheckIn;
}

function role(id: number, number: string, name: string, kind = 'sag'): TailgateRole {
	return { id, number, name, kind, lane: '', priority: 0, holder: null, next: '' };
}

function assoc(id: string, roleId: number, roleNumber: string, roleName: string, targetKind: TailgateAssociation['targetKind'], targetRef: string, reason = 'manual'): TailgateAssociation {
	return { id, netId: 'n1', roleId, roleNumber, roleName, targetKind, targetRef, reason, createdBy: 'Priya', createdAt: '2026-05-02T07:00:00Z' };
}

const eakin: MatchCheckpoint = { id: 'cp3', label: 'Eakin', category: 'aid', seq: 3 };
const flat: MatchCheckpoint = { id: 'cp1', label: 'Flat Creek', category: 'aid', seq: 1 };

describe('normalizeTactical (port of match.Normalize)', () => {
	it.each([
		['Sag-2', 'SAG 2'],
		['SAG2', 'SAG 2'],
		['sag 2', 'SAG 2'],
		[' SAG  2 ', 'SAG 2'],
		['sag_2', 'SAG 2'],
		['REST3', 'REST 3'],
		['Rest Stop 3', 'REST STOP 3'],
		['NET CTRL', 'NET CTRL'],
		['Net-Ctrl', 'NET CTRL'],
		['Sag-2 (Rosa)', 'SAG 2'],
		['SAG 12', 'SAG 12'],
		['', ''],
		['  ', ''],
		['(Rosa)', '']
	])('%j → %j', (input, want) => {
		expect(normalizeTactical(input)).toBe(want);
	});
});

describe('baseCall', () => {
	it('strips the SSID and upper-cases', () => {
		expect(baseCall('kd4vvc-9')).toBe('KD4VVC');
		expect(baseCall(' W4ABC ')).toBe('W4ABC');
	});
});

describe('resolveCheckIn (port of match.Resolve)', () => {
	const maria = ci('maria', 'KD4VVC', 'NET CTRL', { checkedInAt: '2026-05-02T07:00:00Z' });
	const mariaOut = { ...maria, status: 'released', checkedOutAt: '2026-05-02T09:00:00Z' } as NetCheckIn;
	const ken = ci('ken', 'KF4ABC', 'Net-Ctrl', { checkedInAt: '2026-05-02T09:01:00Z' });

	it('check-out + new check-in with the same tactical call keeps the match', () => {
		expect(resolveCheckIn('tactical', 'NET CTRL', [maria])?.id).toBe('maria');
		expect(resolveCheckIn('tactical', 'NET CTRL', [mariaOut, ken])?.id).toBe('ken');
	});
	it('the most recent active check-in wins during an overlap', () => {
		expect(resolveCheckIn('tactical', 'NET CTRL', [maria, ken])?.id).toBe('ken');
	});
	it('a vacant seat resolves to nobody', () => {
		expect(resolveCheckIn('tactical', 'NET CTRL', [mariaOut])).toBeNull();
	});
	it('a check-in id ends at check-out', () => {
		expect(resolveCheckIn('checkin', 'maria', [maria])?.id).toBe('maria');
		expect(resolveCheckIn('checkin', 'maria', [mariaOut, ken])).toBeNull();
	});
	it('checkpoints never resolve to a check-in', () => {
		expect(resolveCheckIn('checkpoint', 'cp3', [maria])).toBeNull();
	});
	it('isActiveCheckIn', () => {
		expect(isActiveCheckIn(maria)).toBe(true);
		expect(isActiveCheckIn(mariaOut)).toBe(false);
		expect(isActiveCheckIn({ ...maria, status: 'released' } as NetCheckIn)).toBe(false);
	});
});

describe('checkpoints', () => {
	it('adapts the course checkpoints and labels them by sequence', () => {
		const cps = [
			{ annotation: { id: 'cp3', label: 'Eakin', category: 'aid' }, meta: { sequenceNumber: 3 } },
			{ annotation: { id: 'cpx', label: 'Finish', category: 'finish' }, meta: { sequenceNumber: 0 } }
		] as unknown as CheckpointWithPassages[];
		const out = checkpointsFrom(cps);
		expect(out).toEqual([
			{ id: 'cp3', label: 'Eakin', category: 'aid', seq: 3 },
			{ id: 'cpx', label: 'Finish', category: 'finish', seq: 0 }
		]);
		expect(checkpointLabel(out[0])).toBe('#3 Eakin');
		expect(checkpointLabel(out[1])).toBe('Finish');
		expect(checkpointsFrom(null as unknown as CheckpointWithPassages[])).toEqual([]);
	});
});

describe('targetView', () => {
	const sag = ci('c2', 'W4ABC-9', 'Sag-2');
	it('a tactical seat shows who holds it now', () => {
		expect(targetView('tactical', 'SAG 2', [sag], [])).toEqual({ label: 'W4ABC-9 "Sag-2"', speech: 'W4ABC-9 Sag-2', vacant: false, flag: '' });
	});
	it('a vacant tactical seat says so', () => {
		expect(targetView('tactical', 'SAG 2', [], [])).toEqual({ label: '"SAG 2" · nobody checked in', speech: 'SAG 2, nobody checked in', vacant: true, flag: '' });
	});
	it('a check-in id is flagged', () => {
		expect(targetView('checkin', 'c9', [ci('c9', 'KD4VVC')], [])).toEqual({ label: 'KD4VVC', speech: 'KD4VVC', vacant: false, flag: 'ends_at_checkout' });
		expect(targetView('checkin', 'gone', [], []).vacant).toBe(true);
	});
	it('a checkpoint', () => {
		expect(targetView('checkpoint', 'cp3', [], [eakin])).toEqual({ label: '⚑ #3 Eakin', speech: 'checkpoint #3 Eakin', vacant: false, flag: '' });
		expect(targetView('checkpoint', 'nope', [], [eakin]).vacant).toBe(true);
	});
});

describe('suggestions', () => {
	const s: TailgateSuggestion = {
		roleId: 12,
		roleNumber: '1012',
		roleName: 'SAG 2',
		targetKind: 'tactical',
		targetRef: 'SAG 2',
		targetLabel: 'W4ABC-9 "SAG 2"',
		reason: 'tactical',
		strength: 2,
		flag: ''
	};
	it('reads in full', () => {
		expect(suggestionLabel(s)).toBe('SAG 2, 1012, matches W4ABC-9 SAG 2, by tactical name');
		expect(suggestionLabel({ ...s, reason: 'kind', targetKind: 'checkin', targetLabel: 'KO4MED', flag: 'ends_at_checkout' })).toBe(
			'SAG 2, 1012, matches KO4MED, by kind only (weak), ends at check-out'
		);
	});
	it('reason words', () => {
		expect(reasonWord('callsign')).toBe('callsign');
		expect(reasonWord('tactical')).toBe('tactical name');
		expect(reasonWord('stop')).toBe('stop number');
		expect(reasonWord('kind')).toBe('kind only');
		expect(reasonWord('manual')).toBe('picked');
	});
	it('pre-checks everything but kind only', () => {
		expect(preChecked(s)).toBe(true);
		expect(preChecked({ ...s, reason: 'callsign' })).toBe(true);
		expect(preChecked({ ...s, reason: 'stop' })).toBe(true);
		expect(preChecked({ ...s, reason: 'kind' })).toBe(false);
	});
});

describe('pickerOptions', () => {
	const cis = [
		ci('a', 'W4ABC-9', 'Sag-2'),
		ci('b', 'W4ABC-8', 'SAG 2', { checkedInAt: '2026-05-02T06:00:00Z' }), // same seat, older
		ci('c', 'KF4AAA', 'SAG 3'),
		ci('d', 'KD4VVC'),
		ci('e', 'KO4MED'),
		ci('gone', 'KN4OLD', 'SAG 4', { status: 'released', checkedOutAt: '2026-05-02T08:00:00Z' })
	];
	const assocs = [assoc('x1', 13, '1013', 'SAG 3', 'tactical', 'SAG 3'), assoc('x2', 30, '1030', 'MEDICAL', 'checkin', 'e'), assoc('x3', 23, '1023', 'REST 3', 'checkpoint', 'cp3')];
	const opts = pickerOptions(cis, [eakin, flat], assocs);

	it('offers three groups: tactical seats, checkpoints, check-ins without a tactical call', () => {
		expect(opts.map((o) => `${o.group}:${o.ref}`)).toEqual(['tactical:SAG 2', 'checkpoint:cp1', 'checkpoint:cp3', 'checkin:d']);
	});
	it('a tactical seat is labelled by its current holder', () => {
		expect(opts[0]).toMatchObject({ kind: 'tactical', label: '"Sag-2"', detail: 'W4ABC-9' });
	});
	it('checkpoints stay offered when already matched (a stop may take several roles)', () => {
		expect(opts.find((o) => o.ref === 'cp3')).toMatchObject({ kind: 'checkpoint', label: '#3 Eakin', detail: 'also REST 3' });
	});
	it('check-ins without a tactical call are flagged', () => {
		expect(opts.find((o) => o.ref === 'd')).toMatchObject({ kind: 'checkin', label: 'KD4VVC', detail: 'ends at check-out' });
	});
	it('ids are unique and DOM-safe', () => {
		const ids = opts.map((o) => o.id);
		expect(new Set(ids).size).toBe(ids.length);
		for (const id of ids) expect(id).toMatch(/^[a-z0-9-]+$/);
	});
	it('filters by type-ahead across label and detail', () => {
		expect(filterOptions(opts, 'sag2').map((o) => o.ref)).toEqual(['SAG 2']);
		expect(filterOptions(opts, 'w4abc').map((o) => o.ref)).toEqual(['SAG 2']);
		expect(filterOptions(opts, 'eak').map((o) => o.ref)).toEqual(['cp3']);
		expect(filterOptions(opts, '#1').map((o) => o.ref)).toEqual(['cp1']);
		expect(filterOptions(opts, '').length).toBe(opts.length);
		expect(filterOptions(opts, 'zzz')).toEqual([]);
	});
	it('groups keep their order and drop when empty', () => {
		const g = groupOptions(filterOptions(opts, 'kd4'));
		expect(g.map((x) => x.group)).toEqual(['checkin']);
		expect(g[0].heading).toBe('Check-ins without a tactical call');
		expect(groupOptions(opts).map((x) => x.heading)).toEqual(['Tactical calls', 'Checkpoints and aid stops', 'Check-ins without a tactical call']);
	});
});

describe('sheet sections', () => {
	const roles = [role(1, '1000', 'NET CTRL', 'net_control'), role(12, '1012', 'SAG 2'), role(13, '1013', 'SAG 3'), role(23, '1023', 'REST 3', 'rest_stop')];
	const cis = [ci('a', 'W4ABC-9', 'SAG 2'), ci('d', 'KD4VVC'), ci('k', 'KN4AAA')];
	const assocs = [
		assoc('x1', 12, '1012', 'SAG 2', 'tactical', 'SAG 2', 'tactical'),
		assoc('x2', 26, '1026', 'REST 6', 'checkpoint', 'cp6'), // role deleted in Tailgate
		assoc('x3', 1, '1000', 'NET CTRL', 'checkin', 'd', 'callsign')
	];

	it('matched rows: role gone is flagged, ordered by role number', () => {
		const rows = matchedRows(assocs, roles, cis, [eakin]);
		expect(rows.map((r) => [r.assoc.roleNumber, r.roleGone])).toEqual([
			['1000', false],
			['1012', false],
			['1026', true]
		]);
		expect(rows[1].target.label).toBe('W4ABC-9 "SAG 2"');
		expect(rows[0].target.flag).toBe('ends_at_checkout');
	});
	it('unmatched roles: on-air roles with no match', () => {
		expect(unmatchedRoles(roles, assocs).map((r) => r.number)).toEqual(['1013', '1023']);
	});
	it('outside lines are phone lines: never listed to match, never counted', () => {
		const withCounty = [...roles, role(50, '1050', 'COUNTY', 'outside_line')];
		expect(unmatchedRoles(withCounty, assocs).map((r) => r.number)).toEqual(['1013', '1023']);
		// x2's role is gone from the event: not counted as matched.
		expect(matchCounts(withCounty, assocs)).toEqual({ matched: 2, total: 4 });
	});
	it('not matched in this net: active check-ins and checkpoints nobody points at', () => {
		expect(unmatchedInNet(cis, [eakin, flat], assocs)).toEqual(['KN4AAA', '#1 Flat Creek', '#3 Eakin']);
	});
});

describe('keyboard and state helpers', () => {
	it('moveActive wraps and handles empty lists', () => {
		expect(moveActive(-1, 1, 3)).toBe(0);
		expect(moveActive(2, 1, 3)).toBe(0);
		expect(moveActive(0, -1, 3)).toBe(2);
		expect(moveActive(-1, -1, 3)).toBe(2);
		expect(moveActive(0, 1, 0)).toBe(-1);
	});
	it('matching pauses unless the link is up', () => {
		const link = (state: TailgateLinkView['state'], lastFrameAt: string | null = '2026-05-02T13:02:00Z') =>
			({ state, lastFrameAt }) as TailgateLinkView;
		expect(matchingPaused(link('ok'))).toBeNull();
		expect(matchingPaused(link('reconnecting'))).toBeNull();
		const fmt = (iso: string) => iso.slice(11, 16);
		expect(matchingPaused(link('down'), fmt)).toBe('Tailgate not heard since 13:02: matching is paused');
		expect(matchingPaused(link('connecting', null), fmt)).toBe('Tailgate not heard yet: matching is paused');
		expect(matchingPaused(link('stopped'), fmt)).toBe('Tailgate link stopped: matching is paused');
		expect(matchingPaused(link('revoked'), fmt)).toBe('Tailgate link stopped: matching is paused');
	});
});

describe('linkedToast (C12: nothing is matched automatically)', () => {
	it('points at suggestions to review', () => {
		expect(linkedToast('SPRING RIDE', 9)).toEqual({ text: 'Net linked to SPRING RIDE. 9 suggested matches: review them.', review: true });
		expect(linkedToast('SPRING RIDE', 1)).toEqual({ text: 'Net linked to SPRING RIDE. 1 suggested match: review it.', review: true });
	});
	it('without suggestions it still offers matching by hand', () => {
		expect(linkedToast('SPRING RIDE', 0)).toEqual({ text: 'Net linked to SPRING RIDE. Match stations to see phone status.', review: true });
		expect(linkedToast('SPRING RIDE', null)).toEqual({ text: 'Net linked to SPRING RIDE.', review: false });
	});
});

describe('new suggestions on the event chip', () => {
	const s: TailgateSuggestion = {
		roleId: 8,
		roleNumber: '1014',
		roleName: 'SAG 4',
		targetKind: 'checkin',
		targetRef: 'ci-1',
		targetLabel: 'KG4YFA',
		reason: 'callsign',
		strength: 3,
		flag: 'ends_at_checkout'
	};
	it('keys a suggestion by role and target', () => {
		expect(suggestionKey(s)).toBe('8|checkin|ci-1');
		expect(suggestionKey({ ...s, targetRef: 'ci-2' })).not.toBe(suggestionKey(s));
	});
	it('counts only unseen, pre-checked suggestions', () => {
		const weak: TailgateSuggestion = { ...s, roleId: 9, reason: 'kind' };
		expect(unseenSuggestions([s, weak], new Set())).toEqual([s]);
		expect(unseenSuggestions([s, weak], new Set([suggestionKey(s)]))).toEqual([]);
	});
	it('a new target for a seen role is new again', () => {
		const moved = { ...s, targetRef: 'ci-2' };
		expect(unseenSuggestions([moved], new Set([suggestionKey(s)]))).toEqual([moved]);
	});
	it('words', () => {
		expect(newMatchesText(1)).toBe('1 new suggested match');
		expect(newMatchesText(3)).toBe('3 new suggested matches');
	});
});
