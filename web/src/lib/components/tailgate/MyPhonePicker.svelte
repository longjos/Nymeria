<script lang="ts">
	// "Which phone are you at?" (#130). A native radio group (arrow keys move
	// and select, Tab leaves the group), best guesses first: a phone Tailgate
	// lists under your call sign, then a phone holding a role you hold, then
	// the rest. Search narrows by number prefix or name. "Remember for
	// KD4VVC" keeps the choice by call sign (sessions live in memory).
	import { filterPhoneOptions, type PhoneOption } from '#lib/tailgate/call.js';

	let {
		options,
		selected = $bindable(''),
		remember = $bindable(true),
		callsign,
		canRemember,
		idPrefix,
		legend = 'Which phone are you at?',
		showRemember = true,
		onPick
	}: {
		options: PhoneOption[];
		selected?: string;
		remember?: boolean;
		callsign: string;
		canRemember: boolean;
		/** Unique per mounted picker: names the radio group and labels. */
		idPrefix: string;
		legend?: string;
		/** The "Remember for …" row (off where saving is the whole point). */
		showRemember?: boolean;
		/** Enter in the search box picked the first match. */
		onPick?: (number: string) => void;
	} = $props();

	let query = $state('');
	let searchable = $derived(options.length > 5);
	let shown = $derived.by(() => {
		const hits = filterPhoneOptions(options, query);
		// Never hide the chosen phone behind a filter.
		const chosen = options.find((o) => o.number === selected);
		return chosen && !hits.includes(chosen) ? [chosen, ...hits] : hits;
	});

	function searchKey(e: KeyboardEvent) {
		if (e.key !== 'Enter') return;
		// Enter in the box picks the first match; it never rings from here.
		e.preventDefault();
		e.stopPropagation();
		const first = filterPhoneOptions(options, query)[0];
		if (first) {
			selected = first.number;
			onPick?.(first.number);
		}
	}

	function stateWord(o: PhoneOption): string {
		return o.state === 'down' ? 'DOWN' : o.state === 'busy' ? 'On a call' : '';
	}
</script>

<fieldset class="mpp">
	<legend class="mpp-legend">{legend}</legend>

	{#if options.length === 0}
		<p class="mpp-empty">Tailgate lists no phone that can ring. Ask the Tailgate admin to turn one on.</p>
	{:else}
		{#if searchable}
			<input
				class="mpp-search"
				type="search"
				placeholder="Search 2xxx or name…"
				aria-label="Search phones"
				autocomplete="off"
				bind:value={query}
				onkeydown={searchKey}
			/>
		{/if}
		<div class="mpp-list">
			{#each shown as o (o.number)}
				{@const word = stateWord(o)}
				<label class="mpp-opt" class:mpp-opt--on={selected === o.number}>
					<input type="radio" name="{idPrefix}-phone" value={o.number} bind:group={selected} />
					<span class="mpp-main">
						<span class="mpp-num">{o.number}</span>
						<span class="mpp-name">{o.name}</span>
					</span>
					{#if word}
						<span class="mpp-state" class:mpp-state--down={o.state === 'down'}>{word}</span>
					{:else if o.hint}
						<span class="mpp-hint">{o.hint}</span>
					{/if}
				</label>
			{:else}
				<p class="mpp-empty" role="status">No phone matches “{query.trim()}”.</p>
			{/each}
		</div>
	{/if}

	{#if !showRemember}
		<!-- saved by the caller -->
	{:else if canRemember}
		<label class="mpp-remember">
			<input type="checkbox" bind:checked={remember} />
			<span>Remember for {callsign}</span>
		</label>
	{:else}
		<p class="mpp-note">Sign in with your callsign to remember a phone.</p>
	{/if}
</fieldset>

<style>
	.mpp {
		margin: 0;
		padding: 0;
		border: 0;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
	}

	.mpp-legend {
		padding: 0;
		margin-bottom: var(--space-xs);
		font-size: 0.78rem;
		font-weight: 600;
		color: var(--color-text);
	}

	.mpp-search {
		width: 100%;
		min-height: 32px;
		padding: 4px 8px;
		background: var(--color-bg);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: 0.8rem;
	}

	.mpp-search:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	.mpp-list {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-height: 220px;
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	.mpp-opt {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: 36px;
		padding: 4px var(--space-sm);
		border: 1px solid transparent;
		border-radius: var(--radius-sm);
		cursor: pointer;
		font-size: 0.8rem;
	}

	.mpp-opt:hover {
		background: var(--color-raised-strong);
	}

	.mpp-opt--on {
		border-color: var(--color-primary);
		background: var(--color-raised-strong);
	}

	.mpp-opt input {
		margin: 0;
		accent-color: var(--color-accent);
		flex: none;
	}

	.mpp-opt:has(input:focus-visible) {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	.mpp-main {
		display: flex;
		align-items: baseline;
		gap: var(--space-sm);
		flex: 1;
		min-width: 0;
	}

	.mpp-num {
		font-family: var(--font-mono, ui-monospace, monospace);
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.mpp-name {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--color-text);
	}

	.mpp-hint,
	.mpp-state {
		flex: none;
		font-size: 0.7rem;
		color: var(--color-text-muted);
	}

	.mpp-state--down {
		color: var(--color-error-text);
		font-weight: 700;
	}

	.mpp-empty,
	.mpp-note {
		margin: 0;
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.mpp-remember {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: 32px;
		font-size: 0.78rem;
		cursor: pointer;
	}

	.mpp-remember input {
		margin: 0;
		accent-color: var(--color-accent);
	}

	@media (pointer: coarse) {
		.mpp-opt,
		.mpp-remember {
			min-height: 44px;
		}
	}
</style>
