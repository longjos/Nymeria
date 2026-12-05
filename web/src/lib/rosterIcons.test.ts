import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { ROSTER_ICONS } from './rosterIcons';

const src = readFileSync(fileURLToPath(new URL('./components/RosterIcon.svelte', import.meta.url)), 'utf8');

describe('rosterIcons: every name RosterIcon accepts is drawn', () => {
	it('has no duplicates', () => {
		expect(new Set(ROSTER_ICONS).size).toBe(ROSTER_ICONS.length);
	});

	it.each(ROSTER_ICONS.map((n) => [n]))('%s has a branch in RosterIcon.svelte', (name) => {
		expect(src).toContain(`name === '${name}'`);
	});

	it('RosterIcon draws nothing that is not listed', () => {
		const drawn = [...src.matchAll(/name === '([A-Za-z]+)'/g)].map((m) => m[1]);
		for (const n of drawn) expect(ROSTER_ICONS as readonly string[]).toContain(n);
	});
});
