<script lang="ts">
	// Net ↔ Tailgate event banner (#127, 02-ui.md §2.2), above the net's tab
	// strip so it reads above the roster on every tab. Nothing shows while
	// Tailgate isn't linked, hasn't been heard, or this net is linked to the
	// event on air (the header chip says that). The sentence lives in one
	// polite status region that is always in the DOM; it changes only when
	// the banner's meaning changes (bannerView's key), never per update.
	import { tick } from 'svelte';
	import { tailgateState, tailgateNetLinks, linkNetToEvent, openMatchSheet } from '#lib/stores/tailgate.js';
	import { api } from '#lib/api.js';
	import { linkedToast } from '#lib/tailgate/match.js';
	import { canOperate } from '#lib/stores/session.js';
	import { showToast } from '#lib/stores/toast.js';
	import { bannerView, eventLabel, readNotNow, writeNotNow } from '#lib/tailgate/banner.js';
	import { settingsErrorFrom } from '#lib/tailgate/format.js';
	import { focusNetFallback } from '#lib/tailgate/focus.js';
	import TailgateUnlinkDialog from './TailgateUnlinkDialog.svelte';

	let { netId }: { netId: string } = $props();

	let netLink = $derived($tailgateNetLinks.get(netId) ?? null);
	let linkedEventId = $derived(netLink?.eventId ?? null);

	// "Not now" / "Keep" for this net, in this browser, scoped to the net's
	// current link: re-read when the net or its link changes.
	let dismissed = $state<number | null>(null);
	$effect(() => {
		dismissed = readNotNow(netId, linkedEventId);
	});
	let view = $derived(
		bannerView({
			appLinked: $tailgateState.link.linked,
			linkState: $tailgateState.link.state,
			heard: $tailgateState.receivedAt !== null || $tailgateState.link.lastHelloAt !== null,
			onAir: $tailgateState.event,
			netLink,
			dismissedEventId: dismissed
		})
	);
	// Primitive deriveds only notify when the value changes, so a mirror
	// update that doesn't change what the banner says never touches the
	// status region (no re-announcement per update).
	let text = $derived(view?.text ?? '');
	let viewKey = $derived(view?.key ?? '');

	let busy = $state(false);
	let error = $state('');
	let confirmUnlink = $state(false);
	let unlinkBtn = $state<HTMLButtonElement | null>(null);

	// A different banner (or net) clears a stale error.
	$effect(() => {
		void viewKey;
		void netId;
		error = '';
	});

	/** Focus moved to <body> because its control unmounted: land it in the panel. */
	function refocusHeader() {
		const a = document.activeElement;
		if (a && a !== document.body && a.isConnected) return;
		focusNetFallback();
	}

	async function link(eventId: number) {
		busy = true;
		error = '';
		try {
			const v = await linkNetToEvent(netId, eventId);
			const name = v.eventLink ? eventLabel(v.eventLink) : 'the Tailgate event';
			// Nothing is matched automatically: point at the suggestions.
			let count: number | null = null;
			try {
				const s = await api.tailgateSuggestions(netId);
				count = Array.isArray(s) ? s.length : 0;
			} catch {
				count = null;
			}
			const t = linkedToast(name, count);
			showToast(t.text, 'success', t.review ? 8000 : 3000, t.review ? { label: 'Review', run: () => openMatchSheet(netId) } : undefined);
			// The banner goes away; hand focus to the header chip that replaces it.
			await tick();
			document.querySelector<HTMLElement>('[data-tg-event-chip]')?.focus();
		} catch (e) {
			error = settingsErrorFrom(e).message;
		} finally {
			busy = false;
		}
	}

	function dismiss(eventId: number) {
		writeNotNow(netId, eventId, linkedEventId);
		dismissed = eventId;
		// The dismiss button goes away with the banner: keep keyboard focus
		// in the panel rather than dropping it on <body>.
		void tick().then(refocusHeader);
	}
</script>

<div class="tg-net-banner" data-tg-banner class:shown={view !== null} class:muted={view?.state === 'off_air'}>
	<p class="tg-banner-text" role="status">{text}</p>
	{#if view && $canOperate}
		{#if view.primary || view.secondary}
			<div class="tg-banner-actions">
				{#if view.primary}
					{@const p = view.primary}
					<button type="button" class="tg-banner-btn primary" onclick={() => link(p.eventId)} disabled={busy} aria-busy={busy}>
						{busy ? 'Linking…' : p.label}
					</button>
				{/if}
				{#if view.secondary}
					{@const s = view.secondary}
					<button type="button" class="tg-banner-btn quiet" onclick={() => dismiss(s.dismissEventId)} disabled={busy}>
						{s.label}
					</button>
				{/if}
			</div>
		{:else if view.state === 'off_air' && netLink}
			<div class="tg-banner-actions">
				<button type="button" class="tg-banner-btn quiet" bind:this={unlinkBtn} onclick={() => (confirmUnlink = true)}>
					Unlink this net
				</button>
			</div>
		{/if}
	{/if}
	{#if error}
		<p class="tg-banner-error" role="alert">{error}</p>
	{/if}
</div>

{#if confirmUnlink && netLink}
	<TailgateUnlinkDialog
		{netId}
		eventName={eventLabel(netLink)}
		onClose={async () => {
			confirmUnlink = false;
			await tick();
			// After a confirmed unlink the off-air line (and its button) is
			// gone and the offer banner, if any, takes its place.
			if (unlinkBtn?.isConnected) unlinkBtn.focus();
			else refocusHeader();
		}}
	/>
{/if}

<style>
	/* Collapsed to nothing when there is no banner; the status region stays
	   mounted so a banner that appears later is announced once. */
	.tg-net-banner {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs) var(--space-md);
		flex-shrink: 0;
	}

	.tg-net-banner:not(.shown) {
		display: block;
		height: 0;
		overflow: hidden;
	}

	.tg-net-banner.shown {
		margin: var(--space-xs) var(--space-sm) 0;
		padding: var(--space-sm) var(--space-md);
		background: var(--color-raised-strong);
		border: 1px solid var(--color-primary);
		border-left: 3px solid var(--color-info-text);
		border-radius: var(--radius-md);
	}

	/* Off air is information, not a problem: neutral edge. */
	.tg-net-banner.shown.muted {
		border-left-color: var(--color-text-muted);
	}

	.tg-banner-text {
		margin: 0;
		flex: 1 1 16rem;
		min-width: 0;
		font-size: 0.85rem;
		line-height: 1.4;
		color: var(--color-text);
	}

	.tg-net-banner.muted .tg-banner-text {
		color: var(--color-text-muted);
	}

	.tg-banner-actions {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
	}

	.tg-banner-btn {
		min-height: 36px;
		padding: 0 var(--space-md);
		border-radius: var(--radius-md);
		font: inherit;
		font-size: 0.8rem;
		font-weight: 600;
		cursor: pointer;
		white-space: nowrap;
	}

	.tg-banner-btn.primary {
		background: var(--color-primary);
		border: 1px solid var(--color-info-text);
		color: var(--color-text);
	}

	.tg-banner-btn.primary:hover:not(:disabled) {
		background: var(--color-info);
		color: var(--color-on-accent);
	}

	.tg-banner-btn.quiet {
		background: none;
		border: 1px solid transparent;
		color: var(--color-text-muted);
		text-decoration: underline;
		text-underline-offset: 2px;
	}

	.tg-banner-btn.quiet:hover:not(:disabled) {
		color: var(--color-text);
	}

	.tg-banner-btn:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	.tg-banner-btn:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	.tg-banner-error {
		margin: 0;
		flex-basis: 100%;
		font-size: 0.8rem;
		color: var(--color-error-text);
	}

	@media (pointer: coarse) {
		.tg-banner-btn {
			min-height: 44px;
		}
	}
</style>
