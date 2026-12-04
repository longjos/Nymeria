<script lang="ts">
	// The call tray (#130): one strip, bottom-left over the map, from "Ringing
	// your phone 2101…" to "Call ended". Not a toast: a call outlives one.
	// Screen readers hear each state change once, politely, from a live
	// region that is always mounted; the ring countdown and call timer are
	// visual only. Cancel stops tracking; it never hangs up a call.
	import { secondClock } from '#lib/stores/clock.js';
	import { callTray, dispatchTray, retryCall, requestCall } from '#lib/stores/tailgate.js';
	import { trayBusy, trayTimer } from '#lib/tailgate/callTray.js';

	const FADE_MS = 5000;

	let s = $derived($callTray);
	let timer = $derived(trayTimer(s, $secondClock));
	let busy = $derived(trayBusy(s));

	// A bridge that never shows up in calls stops being tracked (callTray.ts).
	$effect(() => {
		const now = $secondClock;
		if (s.phase === 'bridged' && !s.seenCall) dispatchTray({ type: 'tick', at: now });
	});

	// "Call ended" fades after 5 s unless something newer replaced it.
	$effect(() => {
		if (s.phase !== 'ended') return;
		const seq = s.seq;
		const t = setTimeout(() => {
			if ($callTray.phase === 'ended' && $callTray.seq === seq) dispatchTray({ type: 'dismiss' });
		}, FADE_MS);
		return () => clearTimeout(t);
	});

	function changePhone() {
		const t = s.target;
		dispatchTray({ type: 'dismiss' });
		if (t) requestCall({ netId: t.netId, associationId: t.associationId, pickPhone: true });
	}
</script>

<div class="sr-only" role="status" aria-live="polite" aria-atomic="true">{s.announcement}</div>

{#if s.phase !== 'idle'}
	<div class="ct ct--{s.tone}" class:ct--ended={s.phase === 'ended'} data-phase={s.phase}>
		<span class="ct-glyph" aria-hidden="true">☎</span>
		<p class="ct-msg">{s.message}</p>
		{#if timer}
			<span class="ct-timer" aria-hidden="true">
				{#if s.phase === 'ringing'}<span class="ct-ring">◔</span>{/if}
				{timer}
			</span>
		{/if}
		<div class="ct-actions">
			{#if s.action === 'retry'}
				<button type="button" class="ct-btn" onclick={() => retryCall()}>Try again</button>
			{:else if s.action === 'change_phone'}
				<button type="button" class="ct-btn" onclick={changePhone}>Change phone</button>
			{/if}
			{#if busy}
				<button
					type="button"
					class="ct-btn"
					title="Stop following this call here. The call itself carries on."
					onclick={() => dispatchTray({ type: 'dismiss' })}
				>
					Cancel
				</button>
			{:else}
				<button type="button" class="ct-x" aria-label="Dismiss" onclick={() => dispatchTray({ type: 'dismiss' })}>&times;</button>
			{/if}
		</div>
	</div>
{/if}

<style>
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

	.ct {
		position: fixed;
		left: var(--space-md);
		bottom: calc(var(--ride-strip-h, 0px) + var(--space-md));
		z-index: var(--z-overlay);
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: max-content;
		max-width: min(520px, calc(100vw - var(--rail-width) - var(--space-xl)));
		min-height: 44px;
		padding: var(--space-xs) var(--space-xs) var(--space-xs) var(--space-md);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-left: 3px solid var(--color-info-text);
		border-radius: var(--radius-md);
		box-shadow: var(--shadow-md);
		color: var(--color-text);
		font-size: 0.82rem;
		transition: opacity var(--duration-slow) var(--ease-out);
	}

	.ct--warn {
		border-left-color: var(--color-warning);
	}

	.ct--error {
		border-left-color: var(--color-error);
	}

	.ct--error .ct-msg {
		color: var(--color-error-text);
	}

	.ct--ended {
		border-left-color: var(--color-text-muted);
	}

	.ct-glyph {
		font-size: 1rem;
		line-height: 1;
	}

	.ct-msg {
		margin: 0;
		min-width: 0;
		font-weight: 600;
	}

	.ct-timer {
		flex: none;
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-family: var(--font-mono, ui-monospace, monospace);
		font-variant-numeric: tabular-nums;
		color: var(--color-text-muted);
	}

	.ct-ring {
		display: inline-block;
		animation: ct-spin 2s linear infinite;
	}

	@keyframes ct-spin {
		to {
			transform: rotate(360deg);
		}
	}

	.ct-actions {
		flex: none;
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		margin-left: auto;
	}

	.ct-btn,
	.ct-x {
		min-height: 36px;
		padding: 4px 10px;
		background: none;
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-weight: 600;
		cursor: pointer;
	}

	.ct-x {
		min-width: 36px;
		border-color: transparent;
		color: var(--color-text-muted);
		font-size: 1.1rem;
		line-height: 1;
	}

	.ct-btn:hover,
	.ct-x:hover {
		border-color: var(--color-accent);
		color: var(--color-text);
	}

	.ct-btn:focus-visible,
	.ct-x:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	/* Phones: clear the bottom sheet's peek, full width. */
	@media (max-width: 768px) {
		.ct {
			left: var(--space-sm);
			right: var(--space-sm);
			width: auto;
			max-width: none;
			bottom: calc(var(--sheet-peek, 60px) + var(--ride-strip-h, 0px) + var(--space-sm));
			flex-wrap: wrap;
		}
	}

	@media (pointer: coarse) {
		.ct-btn,
		.ct-x {
			min-height: 44px;
			min-width: 44px;
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.ct-ring {
			animation: none;
		}
	}
</style>
