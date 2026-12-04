<script lang="ts">
	// Net header chip for a net linked to the Tailgate event on air (#127):
	// [☎ SPRING RIDE · 11/13 matched ▾]. It is a menu button (WAI-ARIA menu:
	// arrow keys, Home/End, Escape returns focus here). Nothing renders while
	// Tailgate isn't linked, the net isn't linked, or its event is off air.
	//
	// New suggested matches (a station checked in that matches a Tailgate
	// role, say) make the chip stand out: an info-blue ring, an "N new"
	// badge, one short pulse, and a polite announcement. Nothing is
	// matched automatically; "new" clears once the match sheet lists them.
	import { tailgateState, tailgateNetLinks, tailgateAssociations, tailgateBoardUrl, openMatchSheet, tailgateMatchSheet, tailgateSeenSuggestions, seenSuggestionsFor } from '#lib/stores/tailgate.js';
	import { canOperate } from '#lib/stores/session.js';
	import { checkIns } from '#lib/stores/netcontrol.js';
	import { api } from '#lib/api.js';
	import { bannerState, chipView, eventLabel } from '#lib/tailgate/banner.js';
	import { focusNetFallback } from '#lib/tailgate/focus.js';
	import { matchCounts, unseenSuggestions, newMatchesText } from '#lib/tailgate/match.js';
	import type { TailgateSuggestion } from '#lib/types.js';
	import TailgateUnlinkDialog from './TailgateUnlinkDialog.svelte';
	import { tick } from 'svelte';

	let { netId }: { netId: string } = $props();

	let netLink = $derived($tailgateNetLinks.get(netId) ?? null);
	let shown = $derived(
		bannerState({
			appLinked: $tailgateState.link.linked,
			linkState: $tailgateState.link.state,
			heard: $tailgateState.receivedAt !== null || $tailgateState.link.lastHelloAt !== null,
			onAir: $tailgateState.event,
			netLink,
			dismissedEventId: null
		}) === 'linked'
	);
	let counts = $derived(matchCounts($tailgateState.roles, $tailgateAssociations.get(netId) ?? []));
	let chip = $derived(netLink ? chipView(netLink, counts.matched, counts.total) : null);

	// ── New suggested matches ────────────────────────────────────────────
	let onAir = $derived(
		!!netLink && !!$tailgateState.event && $tailgateState.event.active && $tailgateState.event.id === netLink.eventId
	);
	let watching = $derived(shown && onAir && $canOperate);
	let suggestions = $state<TailgateSuggestion[]>([]);
	let sugSeq = 0;

	// Re-ask when the roster, the roles or the matches move (debounced). A
	// failed read keeps the last answer: the badge must not flicker.
	$effect(() => {
		void $tailgateAssociations.get(netId);
		void $tailgateState.roles;
		void $checkIns;
		if (!watching) {
			suggestions = [];
			return;
		}
		const mine = ++sugSeq;
		const t = setTimeout(async () => {
			try {
				const s = await api.tailgateSuggestions(netId);
				if (mine === sugSeq) suggestions = Array.isArray(s) ? s : [];
			} catch {
				/* keep the last list */
			}
		}, 600);
		return () => clearTimeout(t);
	});

	// Load this net's seen set from storage (outside a $derived: it writes).
	$effect(() => {
		seenSuggestionsFor(netId);
	});
	const NONE = new Set<string>();
	let seen = $derived($tailgateSeenSuggestions.get(netId) ?? NONE);
	let fresh = $derived($tailgateMatchSheet === netId ? [] : unseenSuggestions(suggestions, seen));
	let newCount = $derived(fresh.length);

	// One pulse and one announcement per increase, never for the same count.
	let pulsing = $state(false);
	let announce = $state('');
	let lastCount = 0;
	$effect(() => {
		const n = newCount;
		if (n > lastCount) {
			pulsing = true;
			const what = n === 1 ? `${fresh[0].roleName} ${fresh[0].roleNumber} matches ${fresh[0].targetLabel.replace(/"/g, '')}` : newMatchesText(n);
			announce = `Tailgate: ${n === 1 ? `new suggested match, ${what}` : what}. Open the Tailgate chip to review.`;
			const t = setTimeout(() => (pulsing = false), 2600);
			lastCount = n;
			return () => clearTimeout(t);
		}
		lastCount = n;
		if (n === 0) announce = '';
	});

	// Board link and/or Unlink: without either there is no menu to open.
	let hasActions = $derived(!!$tailgateBoardUrl || $canOperate);

	let open = $state(false);
	let confirmUnlink = $state(false);
	let btn = $state<HTMLButtonElement | null>(null);
	let menuEl = $state<HTMLDivElement | null>(null);
	let top = $state(0);
	let left = $state(0);

	// The chip disappears (event off air, unlinked elsewhere): close the menu.
	$effect(() => {
		if (!shown || !hasActions) open = false;
	});

	function toggle(e: MouseEvent) {
		e.stopPropagation();
		if (open) {
			open = false;
			return;
		}
		if (btn) {
			const r = btn.getBoundingClientRect();
			top = r.bottom + 6;
			left = Math.max(8, Math.min(r.left, window.innerWidth - 248));
		}
		open = true;
	}

	function close(refocus: boolean) {
		open = false;
		if (refocus) btn?.focus();
	}

	/** Render the menu in the top layer so panel overflow never clips it. */
	function topLayer(node: HTMLElement) {
		if (typeof node.showPopover !== 'function') return;
		try {
			node.setAttribute('popover', 'manual');
			node.showPopover();
		} catch {
			node.removeAttribute('popover');
		}
		return {
			destroy() {
				try {
					if (node.isConnected) node.hidePopover();
				} catch {
					/* already closed */
				}
			}
		};
	}

	/** Roving tabindex + Up/Down/Home/End; focus starts on the first item. */
	function menuNav(node: HTMLElement) {
		const items = () => Array.from(node.querySelectorAll<HTMLElement>('[role="menuitem"]'));
		function activate(index: number) {
			const list = items();
			if (list.length === 0) return;
			const i = ((index % list.length) + list.length) % list.length;
			list.forEach((el, n) => el.setAttribute('tabindex', n === i ? '0' : '-1'));
			list[i].focus();
		}
		function onKeydown(e: KeyboardEvent) {
			const list = items();
			const cur = list.indexOf(document.activeElement as HTMLElement);
			switch (e.key) {
				case 'ArrowDown':
					e.preventDefault();
					activate(cur + 1);
					break;
				case 'ArrowUp':
					e.preventDefault();
					activate(cur < 0 ? -1 : cur - 1);
					break;
				case 'Home':
					e.preventDefault();
					activate(0);
					break;
				case 'End':
					e.preventDefault();
					activate(list.length - 1);
					break;
				case ' ':
				case 'Spacebar':
					// WAI-ARIA menus: Space activates the item like Enter (a
					// link would otherwise scroll the page).
					if (cur >= 0) {
						e.preventDefault();
						list[cur].click();
					}
					break;
				case 'Escape':
					e.preventDefault();
					e.stopPropagation();
					close(true);
					break;
				case 'Tab':
					close(false);
					break;
			}
		}
		node.addEventListener('keydown', onKeydown);
		activate(0);
		return {
			destroy() {
				node.removeEventListener('keydown', onKeydown);
			}
		};
	}

	// Outside press, scroll or resize closes the menu (the anchor may move).
	$effect(() => {
		if (!open) return;
		const onDown = (e: PointerEvent) => {
			const t = e.target as Node;
			if (menuEl?.contains(t) || btn?.contains(t)) return;
			close(false);
		};
		const onMove = () => close(false);
		window.addEventListener('pointerdown', onDown, true);
		window.addEventListener('scroll', onMove, true);
		window.addEventListener('resize', onMove);
		return () => {
			window.removeEventListener('pointerdown', onDown, true);
			window.removeEventListener('scroll', onMove, true);
			window.removeEventListener('resize', onMove);
		};
	});
</script>

{#if shown && chip && netLink && !hasActions}
	<!-- Nothing to do from here (Observer, no board URL): a plain status
	     chip, not a menu button that opens an empty menu. -->
	<span class="tg-event-chip is-static" data-tg-event-chip>
		<span class="tg-chip-glyph" aria-hidden="true">☎</span>
		<span class="tg-chip-name" aria-hidden="true">{chip.name}</span>
		{#if chip.count}<span class="tg-chip-count" aria-hidden="true">· {chip.count}</span>{/if}
		<span class="sr-only">{chip.status}</span>
	</span>
{:else if shown && chip && netLink}
	<button
		type="button"
		class="tg-event-chip"
		class:has-new={newCount > 0}
		class:pulse={pulsing}
		data-tg-event-chip
		bind:this={btn}
		onclick={toggle}
		aria-haspopup="menu"
		aria-expanded={open}
		aria-label={newCount > 0 ? `${chip.aria}, ${newMatchesText(newCount)}` : chip.aria}
		title={newCount > 0 ? `${newMatchesText(newCount)}: open Match stations to review` : undefined}
	>
		<span class="tg-chip-glyph" aria-hidden="true">☎</span>
		<span class="tg-chip-name" aria-hidden="true">{chip.name}</span>
		{#if chip.count}<span class="tg-chip-count" aria-hidden="true">· {chip.count}</span>{/if}
		{#if newCount > 0}<span class="tg-chip-new" aria-hidden="true">{newCount} new</span>{/if}
		<svg class="tg-chip-caret" width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
			<path d="M2 4l3 3 3-3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
		</svg>
	</button>

	{#if open}
		<div
			class="tg-chip-menu"
			role="menu"
			aria-label="Tailgate: {eventLabel(netLink)}"
			data-blocks-escape="true"
			style="top:{top}px; left:{left}px"
			bind:this={menuEl}
			use:topLayer
			use:menuNav
		>
			<div class="tg-chip-meta" aria-hidden="true">
				<span class="tg-chip-meta-name">{netLink.eventName || eventLabel(netLink)}</span>
				<span class="tg-chip-meta-sub">Linked by {netLink.linkedBy || 'an operator'}</span>
			</div>
			{#if $canOperate}
				<button
					type="button"
					class="tg-chip-row"
					role="menuitem"
					onclick={() => {
						open = false;
						openMatchSheet(netId);
					}}
				>
					<span>Match stations…</span>
					{#if newCount > 0}
						<span class="tg-chip-new" aria-hidden="true">{newCount} new</span>
						<span class="sr-only">({newMatchesText(newCount)})</span>
					{/if}
				</button>
			{/if}
			{#if $tailgateBoardUrl}
				<a
					class="tg-chip-row"
					role="menuitem"
					href={$tailgateBoardUrl}
					target="_blank"
					rel="noopener noreferrer"
					onclick={() => close(false)}
				>
					<span>Open Tailgate board</span>
					<span class="tg-chip-ext" aria-hidden="true">↗</span>
					<span class="sr-only">(opens in a new tab)</span>
				</a>
			{/if}
			{#if $canOperate}
				<button
					type="button"
					class="tg-chip-row danger"
					role="menuitem"
					onclick={() => {
						open = false;
						confirmUnlink = true;
					}}
				>
					Unlink this net
				</button>
			{/if}
		</div>
	{/if}
{/if}

{#if watching}
	<!-- Polite, outside the button so it is announced once per increase. -->
	<span class="sr-only" role="status" aria-live="polite">{announce}</span>
{/if}

{#if confirmUnlink && netLink}
	<TailgateUnlinkDialog
		{netId}
		eventName={eventLabel(netLink)}
		onClose={async () => {
			confirmUnlink = false;
			await tick();
			// A confirmed unlink removes this chip: hand focus to the banner
			// that replaces it, else the net header.
			if (btn?.isConnected) btn.focus();
			else focusNetFallback();
		}}
	/>
{/if}

<style>
	/* Quiet, informational: the phone feature is on for this net. */
	/* Keeps its natural width; the header row wraps it onto its own line
	   rather than crushing it (or the net name) when space runs out. Only
	   when even a full line is too narrow does the event name truncate. */
	.tg-event-chip {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
		min-width: 0;
		max-width: 100%;
		height: 24px;
		padding: 0 8px;
		background: var(--color-raised-strong);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-full);
		color: var(--color-text);
		font: inherit;
		font-size: 0.7rem;
		font-weight: 700;
		cursor: pointer;
	}

	.tg-event-chip.is-static {
		cursor: default;
	}

	.tg-event-chip:not(.is-static):hover {
		border-color: var(--color-info-text);
	}

	.tg-event-chip:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	/* New suggested matches: info blue (red is reserved for ride tiers). */
	.tg-event-chip.has-new {
		border-color: var(--color-info-text);
		box-shadow: 0 0 0 1px var(--color-info-text);
	}

	.tg-event-chip.pulse {
		animation: tg-chip-pulse 1.2s ease-out 2;
	}

	@keyframes tg-chip-pulse {
		0% {
			box-shadow: 0 0 0 1px var(--color-info-text);
		}
		60% {
			box-shadow: 0 0 0 6px color-mix(in srgb, var(--color-info-text) 0%, transparent);
		}
		100% {
			box-shadow: 0 0 0 1px var(--color-info-text);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.tg-event-chip.pulse {
			animation: none;
		}
	}

	/* --color-bg on --color-info-text: about 6.9:1. */
	.tg-chip-new {
		flex-shrink: 0;
		display: inline-flex;
		align-items: center;
		height: 16px;
		padding: 0 6px;
		border-radius: var(--radius-full);
		background: var(--color-info-text);
		color: var(--color-bg);
		font-size: 0.65rem;
		font-weight: 800;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
	}

	.tg-chip-row .tg-chip-new {
		margin-left: auto;
	}

	.tg-chip-glyph {
		flex-shrink: 0;
	}

	.tg-chip-name {
		min-width: 3ch;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.tg-chip-count {
		flex-shrink: 0;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
		color: var(--color-text-muted);
	}

	.tg-chip-caret {
		flex-shrink: 0;
		color: var(--color-text-muted);
	}

	@media (pointer: coarse) {
		.tg-event-chip {
			position: relative;
		}
		.tg-event-chip::after {
			content: '';
			position: absolute;
			inset: -10px -4px;
		}
	}

	.tg-chip-menu {
		position: fixed;
		inset: auto;
		margin: 0;
		z-index: var(--z-overlay);
		min-width: 240px;
		max-width: min(280px, calc(100vw - 16px));
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
		box-shadow: var(--shadow-lg);
		padding: var(--space-xs);
		display: flex;
		flex-direction: column;
		color: var(--color-text);
	}

	.tg-chip-meta {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: var(--space-xs) var(--space-sm) var(--space-sm);
		border-bottom: 1px solid var(--color-hairline);
		margin-bottom: var(--space-xs);
	}

	.tg-chip-meta-name {
		font-size: 0.85rem;
		font-weight: 600;
	}

	.tg-chip-meta-sub {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.tg-chip-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: 100%;
		min-height: 44px;
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: 0.85rem;
		text-align: left;
		text-decoration: none;
		cursor: pointer;
	}

	.tg-chip-row:hover,
	.tg-chip-row:focus-visible {
		background: var(--color-primary);
		outline: none;
	}

	.tg-chip-row.danger {
		color: var(--color-error-text);
	}

	.tg-chip-ext {
		margin-left: auto;
		color: var(--color-text-muted);
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}
</style>
