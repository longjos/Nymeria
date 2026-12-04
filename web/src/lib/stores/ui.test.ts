import { describe, it, expect, beforeEach } from 'vitest';
import { get } from 'svelte/store';
import { composeFocus, detailTab, openConversation, openNetControl, panelMode, selectStation, selectedStation, takeComposeFocus } from './ui.js';

describe('openConversation (#134 APRS message fallback)', () => {
	beforeEach(() => {
		composeFocus.set(null);
		panelMode.set('closed');
		selectedStation.set(null);
	});

	it('opens the conversation pre-addressed to the call sign', () => {
		openConversation('W4ABC-9');
		expect(get(selectedStation)).toBe('W4ABC-9');
		expect(get(panelMode)).toBe('convo');
		expect(get(detailTab)).toBe('messages');
		expect(get(composeFocus)).toBeNull();
	});

	it('asks the compose box for that call sign to take focus, once', () => {
		openConversation('W4ABC-9', { focusCompose: true });
		expect(get(composeFocus)).toBe('W4ABC-9');
		expect(takeComposeFocus('KD4VVC')).toBe(false);
		expect(get(composeFocus)).toBe('W4ABC-9');
		expect(takeComposeFocus('W4ABC-9')).toBe(true);
		expect(get(composeFocus)).toBeNull();
		expect(takeComposeFocus('W4ABC-9')).toBe(false);
	});

	it('drops an unclaimed focus request once the user navigates away', () => {
		openConversation('W4ABC-9', { focusCompose: true });
		openNetControl();
		expect(get(composeFocus)).toBeNull();

		openConversation('W4ABC-9', { focusCompose: true });
		selectStation('W4ABC-9'); // map click: detail Info tab
		expect(get(composeFocus)).toBeNull();

		openConversation('W4ABC-9', { focusCompose: true });
		selectedStation.set('KD4VVC');
		expect(get(composeFocus)).toBeNull();
	});

	it('keeps the request while that conversation is still showing', () => {
		openConversation('W4ABC-9', { focusCompose: true });
		panelMode.set('convo');
		selectedStation.set('W4ABC-9');
		expect(get(composeFocus)).toBe('W4ABC-9');
	});
});
