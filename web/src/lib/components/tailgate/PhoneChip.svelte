<script lang="ts">
	// A Tailgate phone status chip (#129). Glyph + word + colour, never colour
	// alone; the words are Tailgate's (status.ts). DOWN is a red OUTLINE with
	// the phone glyph, never a filled red block: in ride mode a filled red
	// means exactly one tier (emergency). Unknown states are muted italic and
	// never read as Ready. The chip is an image with a full sentence for its
	// accessible name ("Tailgate phone for SAG 2, 1012: Ready, as of 13:05");
	// it never announces changes. Contrast pairs: see lib/tailgate/chip.ts.
	import type { PhoneChipView } from '#lib/tailgate/chip.js';

	let {
		chip,
		size = 'sm',
		showRole
	}: {
		chip: PhoneChipView;
		/** xs: glyph + word (dock rows, palette); sm: + role (roster, course); row: role · number · holder · word (station detail). */
		size?: 'xs' | 'sm' | 'row';
		/** Defaults to on except in xs, where the context usually names the role. */
		showRole?: boolean;
	} = $props();

	let withRole = $derived(showRole ?? size !== 'xs');
	let muted = $derived(
		chip.key === 'stale' || chip.key === 'unknown' || chip.key === 'off'
	);
</script>

<span
	class="pc pc--{size} pc--{chip.key}"
	class:pc--muted={muted}
	role="img"
	aria-label={chip.aria}
	title={chip.degraded ? chip.aria : chip.status.detail}
	data-phone-key={chip.key}
>
	<span class="pc-glyph" aria-hidden="true">{chip.glyph}</span>
	{#if withRole}
		<span class="pc-role" aria-hidden="true">{chip.roleName}</span>
		{#if size === 'row'}
			<span class="pc-sep" aria-hidden="true">·</span>
			<span class="pc-num" aria-hidden="true">{chip.roleNumber}</span>
			{#if chip.holder}
				<span class="pc-sep" aria-hidden="true">·</span>
				<span class="pc-holder" aria-hidden="true">{chip.holder}</span>
			{/if}
		{/if}
		<span class="pc-sep" aria-hidden="true">·</span>
	{/if}
	<span class="pc-word" aria-hidden="true">{chip.word}</span>
</span>

<style>
	.pc {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-width: 0;
		max-width: 100%;
		padding: 1px 6px;
		border: 1px solid transparent;
		border-radius: var(--radius-sm, 4px);
		font-size: 0.72rem;
		font-weight: 600;
		line-height: 1.3;
		white-space: nowrap;
		color: var(--color-text);
		background: transparent;
		font-variant-numeric: tabular-nums;
	}

	.pc--xs {
		gap: 3px;
		padding: 0 4px;
		font-size: 0.66rem;
	}

	.pc--row {
		gap: 6px;
		padding: 3px 8px;
		font-size: 0.8rem;
	}

	.pc-glyph {
		flex-shrink: 0;
		letter-spacing: -0.05em;
	}

	.pc-role,
	.pc-num {
		flex-shrink: 0;
	}

	.pc-holder {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		font-weight: 400;
	}

	.pc-sep {
		opacity: 0.7;
		font-weight: 400;
	}

	.pc-word {
		flex-shrink: 0;
	}

	/* DOWN / Number off: red outline + red-text, never filled. */
	.pc--down {
		border-color: var(--color-error);
		color: var(--color-error-text);
	}

	/* Not up: amber fill, dark text. */
	.pc--not_up {
		background: var(--color-warning);
		border-color: var(--color-warning);
		color: var(--color-on-warning);
	}

	.pc--unstaffed {
		border-color: var(--color-warning);
		color: var(--color-warning);
	}

	.pc--on_call {
		border: 2px solid var(--color-text);
		padding-top: 0;
		padding-bottom: 0;
	}

	.pc--row.pc--on_call {
		padding-top: 2px;
		padding-bottom: 2px;
	}

	.pc--ringing,
	.pc--outside {
		border-style: dashed;
		border-color: var(--color-text);
	}

	.pc--ready {
		color: var(--color-success);
	}

	.pc--muted {
		color: var(--color-text-muted);
		font-style: italic;
		font-weight: 400;
	}

	@media (forced-colors: active) {
		.pc {
			border-color: CanvasText;
		}
		.pc--ready,
		.pc--muted {
			border-color: transparent;
		}
	}
</style>
