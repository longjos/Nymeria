<script lang="ts" generics="V extends string">
	// The status pill and its menu, shared by the roster row and the mission
	// row (missions review §3.4 / §3.5, chunk 4). A dot and a word that open a
	// menu of the statuses, the current one checked; never a one-tap cycle.
	//
	// Keyboard: Enter / Space opens the menu on the current status (menuNav:
	// Up / Down / Home / End, Tab leaves and closes). Escape closes it and
	// returns focus to the pill; so does a choice. A failed change (onChoose
	// resolves false) leaves focus on the pill; a successful one leaves focus
	// to the owner, which may move the row and focus its new pill.
	//
	// The menu is a top-layer popover anchored to the pill (placeMenu: below,
	// flipped above when it does not fit, always inside the viewport), closed
	// by an outside press, a scroll outside it or a resize. It is rendered next
	// to the pill, so an owner's roving toolbar must skip [role^="menuitem"].
	import { tick } from 'svelte';
	import RosterIcon from './RosterIcon.svelte';
	import { menuNav, topLayer } from '#lib/popover.js';
	import { placeMenu } from '#lib/rosterRow.js';

	let {
		value,
		options,
		label,
		dotColor,
		wordColor,
		interactive = true,
		busy = false,
		ariaLabel,
		menuLabel,
		align = 'left',
		onChoose
	}: {
		value: V;
		/** The statuses offered, in menu order. */
		options: readonly V[];
		/** The word for a status. */
		label: (v: V) => string;
		/** CSS colour for the dot (>= 3:1), e.g. var(--status-available). */
		dotColor: (v: V) => string;
		/** CSS colour for the pill's word (>= 4.5:1). */
		wordColor: (v: V) => string;
		/** False: a static pill (Observers), no button and no menu. */
		interactive?: boolean;
		/** A write is in flight: the pill does not open. */
		busy?: boolean;
		/** The button's accessible name, e.g. "Status: Available. Change status for W4ABC". */
		ariaLabel: string;
		/** The menu's accessible name, e.g. "Status for W4ABC". */
		menuLabel: string;
		align?: 'left' | 'right';
		/** Resolves true when the change landed; false keeps focus on the pill. */
		onChoose: (v: V) => boolean | void | Promise<boolean | void>;
	} = $props();

	let pillEl = $state<HTMLButtonElement>();
	let menuEl = $state<HTMLDivElement | null>(null);
	let open = $state(false);
	let menuPos = $state<{ top: number; left: number } | null>(null);

	/** Focus the pill (an owner keeping the NCS's place). */
	export function focus() {
		pillEl?.focus();
	}

	async function toggle(e: MouseEvent) {
		e.stopPropagation();
		if (busy) return;
		if (open) {
			close(false);
			return;
		}
		open = true;
		menuPos = null;
		await tick();
		if (!pillEl || !menuEl) return;
		const m = menuEl.getBoundingClientRect();
		const p = placeMenu(pillEl.getBoundingClientRect(), { width: m.width, height: m.height }, { width: window.innerWidth, height: window.innerHeight }, align);
		menuPos = { top: p.top, left: p.left };
	}

	function close(refocus: boolean) {
		open = false;
		if (refocus) pillEl?.focus();
	}

	$effect(() => {
		if (!open) return;
		const onDown = (e: PointerEvent) => {
			const t = e.target as Node;
			if (menuEl?.contains(t) || pillEl?.contains(t)) return;
			close(false);
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape') {
				e.preventDefault();
				e.stopPropagation();
				close(true);
			}
		};
		const onMove = (e: Event) => {
			if (menuEl && e.target instanceof Node && menuEl.contains(e.target)) return;
			close(false);
		};
		window.addEventListener('pointerdown', onDown, true);
		window.addEventListener('keydown', onKey, true);
		window.addEventListener('scroll', onMove, true);
		window.addEventListener('resize', onMove);
		return () => {
			window.removeEventListener('pointerdown', onDown, true);
			window.removeEventListener('keydown', onKey, true);
			window.removeEventListener('scroll', onMove, true);
			window.removeEventListener('resize', onMove);
		};
	});

	async function choose(v: V) {
		close(true);
		if (v === value) return;
		const ok = await onChoose(v);
		if (ok === false) pillEl?.focus();
	}
</script>

{#if interactive}
	<button
		bind:this={pillEl}
		class="rr-pill"
		class:open
		style="--dot: {dotColor(value)}; --word: {wordColor(value)}"
		aria-haspopup="menu"
		aria-expanded={open}
		aria-disabled={busy}
		aria-label={ariaLabel}
		onclick={toggle}
	>
		<span class="rr-dot" aria-hidden="true"></span>
		<span class="rr-pill-word">{label(value)}</span>
		<RosterIcon name="chevron" size={12} />
	</button>
	{#if open}
		<div
			class="rr-menu"
			role="menu"
			aria-label={menuLabel}
			bind:this={menuEl}
			style={menuPos ? `top:${menuPos.top}px; left:${menuPos.left}px` : 'top:0; left:0; opacity:0'}
			use:topLayer
			use:menuNav={{ onLeave: () => close(false), trigger: () => pillEl, initial: () => Math.max(0, options.indexOf(value)) }}
		>
			{#each options as st (st)}
				<button
					role="menuitemradio"
					aria-checked={value === st}
					class="rr-menu-item"
					style="--dot: {dotColor(st)}"
					onclick={() => void choose(st)}
				>
					<span class="rr-dot" aria-hidden="true"></span>
					<span class="rr-menu-word">{label(st)}</span>
					{#if value === st}<span class="rr-menu-check"><RosterIcon name="check" size={14} /></span>{/if}
				</button>
			{/each}
		</div>
	{/if}
{:else}
	<span class="rr-pill rr-pill--static" style="--dot: {dotColor(value)}; --word: {wordColor(value)}">
		<span class="rr-dot" aria-hidden="true"></span>
		<span class="rr-pill-word">{label(value)}</span>
	</span>
{/if}

<style>
	/* The roster row's pill and status menu, moved here unchanged (RosterCard
	   keeps its own copy of .rr-menu for the ⋯ menu: scoped styles). */
	.rr-dot {
		width: 8px;
		height: 8px;
		border-radius: var(--radius-full);
		background: var(--dot);
		flex-shrink: 0;
	}

	.rr-pill {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		height: var(--control-h-row);
		padding: 0 var(--space-sm);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-full);
		background: transparent;
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
		font-weight: 600;
		white-space: nowrap;
		cursor: pointer;
		flex-shrink: 0;
	}

	.rr-pill-word {
		color: var(--word);
	}

	.rr-pill:hover:not([aria-disabled='true']) {
		background: var(--color-raised-strong);
	}

	.rr-pill.open {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
	}

	.rr-pill--static {
		cursor: default;
		border-color: transparent;
		padding-left: 0;
	}

	.rr-pill[aria-disabled='true'] {
		opacity: 0.55;
		cursor: default;
	}

	.rr-pill:focus-visible,
	.rr-menu-item:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	/* ---- Menu (top layer) ---------------------------------------------- */
	.rr-menu {
		position: fixed;
		margin: 0;
		inset: auto;
		min-width: 180px;
		padding: var(--space-xs);
		background: var(--color-surface);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		box-shadow: var(--shadow-md);
		z-index: var(--z-overlay);
		display: flex;
		flex-direction: column;
		color: var(--color-text);
	}

	.rr-menu-item {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h-coarse);
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		text-align: left;
		cursor: pointer;
	}

	.rr-menu-item:hover:not(:disabled),
	.rr-menu-item:focus-visible {
		background: var(--color-raised-strong);
	}

	.rr-menu-item[aria-checked='true'] {
		font-weight: 600;
	}

	.rr-menu-word {
		flex: 1;
	}

	.rr-menu-check {
		display: inline-flex;
		color: var(--color-text);
	}

	/* ---- Touch: 44 px targets ------------------------------------------ */
	@media (pointer: coarse) {
		.rr-pill {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}
	}
</style>
