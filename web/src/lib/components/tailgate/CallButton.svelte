<script lang="ts">
	// Call a matched station's Tailgate role (#130). Operator and Admin only:
	// Observers and Plotters see the phone chip, never a Call button. A click
	// opens CallConfirm (one at a time); nothing rings until the operator
	// confirms. After a click the button is inert for 1.5 s (the SAG dock's
	// rule against a double advance). When Tailgate can't take calls the
	// button stays in place, disabled, with the reason in its name and title.
	import { canOperate } from '#lib/stores/session.js';
	import { callBlocked, requestCall } from '#lib/stores/tailgate.js';
	import type { PhoneChipView } from '#lib/tailgate/chip.js';

	let {
		chip,
		netId,
		variant = 'bar'
	}: {
		/** The phone chip shown beside the button: the seat (role) it calls. */
		chip: PhoneChipView | null;
		netId: string;
		/** bar: roster action bar / station detail; row: course stop rows (compact). */
		variant?: 'bar' | 'row';
	} = $props();

	const INERT_MS = 1500;
	let inert = $state(false);
	let timer: ReturnType<typeof setTimeout> | null = null;

	let label = $derived(chip ? `${chip.roleName} · ${chip.roleNumber}` : '');
	let reason = $derived($callBlocked);
	let name = $derived(reason ? `Call ${label}: ${reason}` : `Call ${label}`);

	function click(e: MouseEvent) {
		e.stopPropagation();
		if (!chip || reason || inert) return;
		inert = true;
		if (timer) clearTimeout(timer);
		timer = setTimeout(() => (inert = false), INERT_MS);
		requestCall({ netId, associationId: chip.id, anchor: e.currentTarget as HTMLElement });
	}

	$effect(() => () => {
		if (timer) clearTimeout(timer);
	});
</script>

{#if $canOperate && chip && netId}
	<button
		type="button"
		class="cb cb--{variant}"
		aria-disabled={reason || inert ? 'true' : undefined}
		aria-label={name}
		title={reason ?? `Ring your phone, then ${label}`}
		onclick={click}
	>
		<span class="cb-glyph" aria-hidden="true">☎</span>
		<span class="cb-word" aria-hidden="true">Call</span>
	</button>
{/if}

<style>
	.cb {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-xs);
		min-height: 32px;
		padding: 4px 10px;
		background: none;
		/* 3:1 control border (design review F16); --color-primary was 1.36:1. */
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
		font-weight: 600;
		white-space: nowrap;
		cursor: pointer;
		transition:
			background var(--duration-fast),
			color var(--duration-fast);
	}

	.cb--row {
		min-height: 28px;
		padding: 2px 8px;
	}

	/* The accent is for the primary button and focus only (review §3.5). */
	.cb:hover:not([aria-disabled='true']) {
		background: var(--color-raised-strong);
	}

	.cb:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
	}

	.cb[aria-disabled='true'] {
		cursor: default;
		opacity: 0.55;
	}

	.cb-glyph {
		font-size: 0.85rem;
		line-height: 1;
	}

	@media (pointer: coarse) {
		.cb,
		.cb--row {
			min-height: 44px;
			min-width: 44px;
		}
	}
</style>
