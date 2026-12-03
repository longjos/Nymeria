<script lang="ts">
	// Map-HUD pill for the Tailgate link (#125), modelled on WxLinkPill: it
	// appears only when the link is stale, down or stopped — never while
	// healthy or when no Tailgate is linked. Admins can click through to the
	// Tailgate settings; everyone else gets the same sentence, read-only.
	import { onMount } from 'svelte';
	import { tailgateLink } from '#lib/stores/tailgate.js';
	import { canAdmin } from '#lib/stores/session.js';
	import { openSettings } from '#lib/stores/ui.js';
	import { secondClock, startClock } from '#lib/stores/clock.js';
	import { pillView } from '#lib/tailgate/format.js';

	onMount(startClock);

	let pill = $derived(pillView($tailgateLink, $secondClock, $canAdmin));
</script>

{#if pill}
	{#if $canAdmin}
		<button
			type="button"
			class="tg-link-pill"
			class:error={pill.tone === 'error'}
			onclick={() => openSettings('tailgate')}
			title={pill.sentence}
			aria-label={pill.sentence}
		>
			<span aria-hidden="true">{pill.label}</span>
		</button>
	{:else}
		<span class="tg-link-pill static" class:error={pill.tone === 'error'} role="img" title={pill.sentence} aria-label={pill.sentence}>
			<span aria-hidden="true">{pill.label}</span>
		</span>
	{/if}
{/if}

<style>
	/* Same geometry as WxLinkPill. Amber passes AA as text on the dark HUD
	   fill; the down state is an OUTLINE in --color-error with
	   --color-error-text words, never a filled red (red means emergency). */
	.tg-link-pill {
		height: 24px;
		display: inline-flex;
		align-items: center;
		padding: 0 10px;
		background: rgba(10, 15, 30, 0.82);
		border: 1px solid var(--color-warning);
		border-radius: var(--radius-full);
		color: var(--color-warning);
		font-size: 11px;
		font-weight: 700;
		letter-spacing: 0.02em;
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
		cursor: pointer;
	}

	.tg-link-pill.static {
		cursor: default;
	}

	.tg-link-pill.error {
		border-color: var(--color-error);
		color: var(--color-error-text);
	}

	button.tg-link-pill:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	@media (pointer: coarse) {
		/* 44 px tap area without changing the pill's look. */
		button.tg-link-pill {
			position: relative;
		}
		button.tg-link-pill::after {
			content: '';
			position: absolute;
			inset: -10px -4px;
		}
	}
</style>
