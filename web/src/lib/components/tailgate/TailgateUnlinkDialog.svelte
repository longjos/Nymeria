<script lang="ts">
	// Confirm "Unlink this net" (#127). Matches stay in the store so the net
	// can be re-linked later without matching again.
	import RideDialog from '../ride/RideDialog.svelte';
	import { unlinkNetFromEvent } from '#lib/stores/tailgate.js';
	import { showToast } from '#lib/stores/toast.js';
	import { settingsErrorFrom } from '#lib/tailgate/format.js';

	let {
		netId,
		eventName,
		onClose
	}: {
		netId: string;
		eventName: string;
		/** Called after Cancel, Escape, or a finished unlink. */
		onClose: () => void;
	} = $props();

	let busy = $state(false);
	let error = $state('');

	async function unlink() {
		busy = true;
		error = '';
		try {
			await unlinkNetFromEvent(netId);
			showToast(`Net unlinked from ${eventName}.`, 'success');
			onClose();
		} catch (e) {
			error = settingsErrorFrom(e).message;
		} finally {
			busy = false;
		}
	}
</script>

<RideDialog title="Unlink this net" titleId="tg-unlink-title" onClose={onClose} closeDisabled={busy}>
	<p class="tg-unlink-text">
		Unlink this net from {eventName}? Phone chips and Call buttons go away; matches are kept for re-linking.
	</p>
	{#if error}
		<p class="tg-unlink-error" role="alert">{error}</p>
	{/if}
	{#snippet footer()}
		<button type="button" class="tg-btn" onclick={onClose} disabled={busy}>Cancel</button>
		<button type="button" class="tg-btn tg-btn-danger" onclick={unlink} disabled={busy} aria-busy={busy}>
			{busy ? 'Unlinking…' : 'Unlink'}
		</button>
	{/snippet}
</RideDialog>

<style>
	.tg-unlink-text {
		margin: 0;
		font-size: 0.9rem;
		line-height: 1.45;
	}

	.tg-unlink-error {
		margin: 0;
		font-size: 0.85rem;
		color: var(--color-error-text);
	}

	.tg-btn {
		min-height: 44px;
		padding: 0 var(--space-md);
		background: none;
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
		color: var(--color-text);
		font: inherit;
		font-size: 0.85rem;
		font-weight: 600;
		cursor: pointer;
	}

	.tg-btn:hover:not(:disabled) {
		background: var(--color-raised-strong);
	}

	.tg-btn:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	.tg-btn:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	/* Outline, not a red fill: unlinking is reversible, not an emergency. */
	.tg-btn-danger {
		border-color: var(--color-error);
		color: var(--color-error-text);
	}
</style>
