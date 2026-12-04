import { describe, it, expect, beforeEach } from 'vitest';
import { get } from 'svelte/store';
import { tailgateSeenSuggestions, markSuggestionsSeen, resetTailgateStore } from './tailgate';
import type { TailgateSuggestion } from '#lib/types.js';

const sug = (roleId: number, targetRef: string): TailgateSuggestion => ({
	roleId,
	roleNumber: String(1000 + roleId),
	roleName: `SAG ${roleId}`,
	targetKind: 'checkin',
	targetRef,
	targetLabel: targetRef,
	reason: 'callsign',
	strength: 3,
	flag: ''
});

describe('seen suggestions (event chip "new" badge)', () => {
	beforeEach(() => {
		resetTailgateStore();
		globalThis.localStorage?.clear();
	});

	it('starts empty for a net', () => {
		expect(get(tailgateSeenSuggestions).get('net-1')).toBeUndefined();
	});

	it('marks suggestions seen per net, cumulatively', () => {
		markSuggestionsSeen('net-1', [sug(8, 'a')]);
		markSuggestionsSeen('net-1', [sug(9, 'b')]);
		const seen = get(tailgateSeenSuggestions).get('net-1')!;
		expect([...seen].sort()).toEqual(['8|checkin|a', '9|checkin|b']);
		expect(get(tailgateSeenSuggestions).get('net-2')).toBeUndefined();
	});

	it('marking nothing new does not publish a change', () => {
		markSuggestionsSeen('net-1', [sug(8, 'a')]);
		const before = get(tailgateSeenSuggestions);
		markSuggestionsSeen('net-1', [sug(8, 'a')]);
		expect(get(tailgateSeenSuggestions)).toBe(before);
	});

	it('survives a reload through localStorage when available', () => {
		if (!globalThis.localStorage) return;
		markSuggestionsSeen('net-1', [sug(8, 'a')]);
		resetTailgateStore();
		expect(get(tailgateSeenSuggestions).get('net-1')).toBeUndefined();
		markSuggestionsSeen('net-1', [sug(9, 'b')]);
		expect([...get(tailgateSeenSuggestions).get('net-1')!].sort()).toEqual(['8|checkin|a', '9|checkin|b']);
	});
});
