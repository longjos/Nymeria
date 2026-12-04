<script lang="ts">
	// The roster command bar's "?" (review F21): its grammar, replacing the
	// old hint line under the input. A native modal <dialog>, so it sits in
	// the top layer above the transformed side panel / bottom sheet, traps
	// focus and closes on Escape; the caller puts focus back on "?".
	// Rows come from lib/rosterCommandHelp.ts, whose test parses every example.
	import { onMount } from 'svelte';
	import { commandHelpRows, ROSTER_COMMAND_KEYS } from '#lib/rosterCommandHelp.js';

	let { rideMode = false, onClose }: { rideMode?: boolean; onClose: () => void } = $props();

	let dialog = $state<HTMLDialogElement>();
	let rows = $derived(commandHelpRows(rideMode));

	onMount(() => {
		dialog?.showModal();
		return () => {
			if (dialog?.open) dialog.close();
		};
	});

	function onCancel(e: Event) {
		e.preventDefault();
		onClose();
	}

	function onBackdrop(e: MouseEvent) {
		if (e.target === dialog) onClose();
	}
</script>

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions -->
<dialog
	bind:this={dialog}
	class="rch"
	aria-labelledby="rch-title"
	aria-modal="true"
	data-blocks-escape="true"
	oncancel={onCancel}
	onclick={onBackdrop}
>
	<div class="rch-head">
		<h2 id="rch-title" class="rch-title">Command bar</h2>
		<button class="rch-close" onclick={onClose} aria-label="Close command bar help">
			<svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true"><path d="M2 2l8 8M10 2l-8 8" stroke="currentColor" stroke-width="1.6" stroke-linecap="round"/></svg>
		</button>
	</div>
	<p class="rch-lede">Start with a callsign. Commands for a station that is already in the net act on it.</p>
	<dl class="rch-list">
		{#each rows as row (row.example)}
			<div class="rch-row">
				<dt><code class="rch-example">{row.example}</code></dt>
				<dd class="rch-meaning">{row.meaning}</dd>
			</div>
		{/each}
	</dl>
	<h3 class="rch-sub">Keys</h3>
	<dl class="rch-keys">
		{#each ROSTER_COMMAND_KEYS as [key, meaning] (key)}
			<div class="rch-key-row">
				<dt><kbd class="rch-key">{key}</kbd></dt>
				<dd class="rch-meaning">{meaning}</dd>
			</div>
		{/each}
	</dl>
</dialog>

<style>
	.rch {
		width: min(440px, calc(100vw - 2 * var(--space-md)));
		max-height: calc(100dvh - 2 * var(--space-lg));
		overflow-y: auto;
		margin: auto;
		padding: var(--space-md);
		background: var(--color-surface);
		color: var(--color-text);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow-lg);
	}

	/* Older engines don't inherit custom properties into ::backdrop. */
	.rch::backdrop {
		background: var(--color-scrim, rgba(0, 0, 0, 0.5));
	}

	.rch-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-sm);
	}

	.rch-title {
		margin: 0;
		font-size: 1rem;
		font-weight: 700;
	}

	.rch-close {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		background: none;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		cursor: pointer;
	}

	.rch-close:hover {
		background: var(--color-raised-strong);
	}

	.rch-lede {
		margin: var(--space-xs) 0 var(--space-md);
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.rch-list,
	.rch-keys {
		margin: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.rch-row {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
	}

	.rch-key-row {
		display: flex;
		align-items: baseline;
		gap: var(--space-sm);
	}

	dt,
	dd {
		margin: 0;
	}

	.rch-example {
		font-family: monospace;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text);
	}

	.rch-meaning {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.rch-sub {
		margin: var(--space-md) 0 var(--space-sm);
		font-size: 0.6875rem;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.rch-key {
		display: inline-block;
		min-width: 3.5rem;
		text-align: center;
		padding: var(--space-2xs) var(--space-xs);
		font-family: inherit;
		font-size: 0.75rem;
		font-weight: 700;
		background: var(--color-bg);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
	}

	@media (pointer: coarse) {
		.rch-close {
			width: 44px;
			height: 44px;
		}
	}
</style>
