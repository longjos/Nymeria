<script lang="ts">
	// "My Tailgate phone" (user menu, #130): pick and remember the phone
	// Tailgate rings first when you call, kept by call sign.
	import { onMount } from 'svelte';
	import RideDialog from '../ride/RideDialog.svelte';
	import MyPhonePicker from './MyPhonePicker.svelte';
	import { myPhone, tailgateState, loadMyPhone, rememberMyPhone } from '#lib/stores/tailgate.js';
	import { myPhoneCandidates } from '#lib/tailgate/call.js';
	import { showToast } from '#lib/stores/toast.js';
	import { ApiError } from '#lib/api.js';

	let { onClose }: { onClose: () => void } = $props();

	let selected = $state('');
	let touched = $state(false);
	let saving = $state(false);
	let error = $state('');

	let options = $derived(
		myPhoneCandidates({
			phones: $tailgateState.phones,
			roles: $tailgateState.roles,
			presence: $tailgateState.presence,
			calls: $tailgateState.calls,
			callsign: $myPhone.callsign
		})
	);

	$effect(() => {
		if (!touched) selected = $myPhone.extension ?? '';
	});

	onMount(() => {
		void loadMyPhone();
	});

	async function save(ext: string) {
		saving = true;
		error = '';
		try {
			await rememberMyPhone(ext);
			showToast(ext ? `Your phone is ${ext}.` : 'Your phone is forgotten.', 'success');
			onClose();
		} catch (e) {
			error = e instanceof ApiError ? e.message : "Couldn't save your phone.";
		} finally {
			saving = false;
		}
	}
</script>

<RideDialog title="My Tailgate phone" titleId="my-phone-title" describedBy="my-phone-desc" {onClose} closeDisabled={saving}>
	<div class="mpe">
		<p class="mpe-desc" id="my-phone-desc">
			{#if $myPhone.canRemember}
				Call buttons ring this phone first, then the station. Kept for {$myPhone.callsign}.
			{:else}
				Sign in with your callsign to remember a phone. You can still pick one each time you call.
			{/if}
		</p>
		{#if $myPhone.canRemember}
			<MyPhonePicker
				{options}
				bind:selected={() => selected, (v) => { selected = v; touched = true; }}
				callsign={$myPhone.callsign}
				canRemember={$myPhone.canRemember}
				showRemember={false}
				idPrefix="my-phone"
			/>
		{/if}
		{#if error}<p class="mpe-error" role="alert">{error}</p>{/if}
	</div>
	{#snippet footer()}
		{#if $myPhone.canRemember && $myPhone.extension}
			<button type="button" class="mpe-btn mpe-btn--quiet" disabled={saving} onclick={() => save('')}>Forget</button>
		{/if}
		<button type="button" class="mpe-btn" disabled={saving} onclick={onClose}>Cancel</button>
		{#if $myPhone.canRemember}
			<button type="button" class="mpe-btn mpe-btn--primary" disabled={saving || !selected} onclick={() => save(selected)}>
				{saving ? 'Saving…' : 'Save'}
			</button>
		{/if}
	{/snippet}
</RideDialog>

<style>
	.mpe {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		font-size: 0.82rem;
	}

	.mpe-desc {
		margin: 0;
		color: var(--color-text-muted);
	}

	.mpe-error {
		margin: 0;
		color: var(--color-error-text);
		font-weight: 600;
	}

	.mpe-btn {
		min-height: 36px;
		padding: 6px 14px;
		background: none;
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-weight: 600;
		cursor: pointer;
	}

	.mpe-btn--quiet {
		margin-right: auto;
		border-color: transparent;
		color: var(--color-text-muted);
	}

	.mpe-btn--primary {
		background: var(--color-accent);
		border-color: var(--color-accent);
		color: var(--color-on-accent);
	}

	.mpe-btn:disabled {
		opacity: 0.5;
		cursor: default;
	}

	.mpe-btn:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	@media (pointer: coarse) {
		.mpe-btn {
			min-height: 44px;
		}
	}
</style>
