<script lang="ts">
	// "Pick a station…" for one unmatched Tailgate role (#128): a WAI-ARIA
	// combobox (editable, list autocomplete). Type to filter, Up/Down to move,
	// Enter to pick, Escape to close the list (a second Escape clears the
	// text; a third reaches the dialog and closes it). The list renders
	// inline, under the field, so the dialog's scroller never clips it.
	import { filterOptions, groupOptions, moveActive, type PickerOption } from '#lib/tailgate/match.js';

	let {
		uid,
		label,
		options,
		disabled = false,
		busy = false,
		error = '',
		onPick
	}: {
		/** DOM-safe, unique within the page. */
		uid: string;
		/** Accessible name, e.g. "Station for REST 3, 1023". */
		label: string;
		options: PickerOption[];
		disabled?: boolean;
		busy?: boolean;
		error?: string;
		onPick: (o: PickerOption) => void;
	} = $props();

	let query = $state('');
	let open = $state(false);
	let active = $state(-1);
	let listEl = $state<HTMLDivElement | null>(null);

	let filtered = $derived(filterOptions(options, query));
	let groups = $derived(groupOptions(filtered));
	let activeId = $derived(open && active >= 0 && filtered[active] ? `${uid}-opt-${filtered[active].id}` : undefined);

	// A new filter starts with nothing highlighted (Enter then picks the
	// only match, if there is exactly one).
	$effect(() => {
		void query;
		active = -1;
	});

	// Keep the highlighted option in view.
	$effect(() => {
		if (!activeId || !listEl) return;
		listEl.querySelector(`#${CSS.escape(activeId)}`)?.scrollIntoView({ block: 'nearest' });
	});

	function pick(o: PickerOption) {
		open = false;
		query = '';
		onPick(o);
	}

	function onKeydown(e: KeyboardEvent) {
		switch (e.key) {
			case 'ArrowDown':
				e.preventDefault();
				if (!open) {
					open = true;
					active = filtered.length ? 0 : -1;
				} else active = moveActive(active, 1, filtered.length);
				break;
			case 'ArrowUp':
				e.preventDefault();
				if (!open) {
					open = true;
					active = filtered.length ? filtered.length - 1 : -1;
				} else active = moveActive(active, -1, filtered.length);
				break;
			case 'Enter': {
				const o = active >= 0 ? filtered[active] : filtered.length === 1 && query ? filtered[0] : null;
				if (open && o) {
					e.preventDefault();
					pick(o);
				} else if (!open) {
					e.preventDefault();
					open = true;
				}
				break;
			}
			case 'Escape':
				if (open) {
					e.preventDefault();
					e.stopPropagation();
					open = false;
					active = -1;
				} else if (query) {
					e.preventDefault();
					e.stopPropagation();
					query = '';
				}
				break;
			case 'Tab':
				open = false;
				break;
		}
	}
</script>

<div
	class="tg-pick"
	onfocusout={(e) => {
		const next = e.relatedTarget as Node | null;
		if (!next || !(e.currentTarget as HTMLElement).contains(next)) open = false;
	}}
>
	<div class="tg-pick-field" class:open>
		<input
			id="{uid}-input"
			type="text"
			role="combobox"
			class="tg-pick-input"
			aria-label={label}
			aria-autocomplete="list"
			aria-expanded={open}
			aria-controls="{uid}-list"
			aria-activedescendant={activeId}
			aria-describedby={error ? `${uid}-err` : undefined}
			aria-invalid={error ? true : undefined}
			aria-busy={busy}
			autocomplete="off"
			spellcheck="false"
			placeholder={busy ? 'Matching…' : 'Pick a station…'}
			{disabled}
			bind:value={query}
			oninput={() => (open = true)}
			onclick={() => (open = !open)}
			onkeydown={onKeydown}
		/>
		<svg class="tg-pick-caret" width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
			<path d="M2 4l3 3 3-3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
		</svg>
	</div>

	<!-- The listbox stays in the DOM (aria-controls must resolve); hidden when closed. -->
	<div class="tg-pick-list" id="{uid}-list" role="listbox" aria-label={label} hidden={!open} bind:this={listEl}>
		{#each groups as g (g.group)}
			<div role="group" aria-labelledby="{uid}-g-{g.group}" class="tg-pick-group">
				<div class="tg-pick-heading" id="{uid}-g-{g.group}" role="presentation">{g.heading}</div>
				{#each g.options as o (o.id)}
					{@const i = filtered.indexOf(o)}
					<div
						class="tg-pick-opt"
						class:active={i === active}
						id="{uid}-opt-{o.id}"
						role="option"
						aria-selected={i === active}
						tabindex="-1"
						onmousedown={(e) => e.preventDefault()}
						onclick={() => pick(o)}
						onkeydown={() => {}}
						onmousemove={() => (active = i)}
					>
						<span class="tg-pick-label">{o.label}</span>
						{#if o.detail}<span class="tg-pick-detail" class:flag={o.group === 'checkin'}>{o.detail}</span>{/if}
					</div>
				{/each}
			</div>
		{/each}
		{#if open && filtered.length === 0}
			<div class="tg-pick-empty" role="presentation">
				{options.length === 0 ? 'Nothing left to match in this net.' : `No station matches “${query}”.`}
			</div>
		{/if}
	</div>

	{#if error}
		<p class="tg-pick-error" id="{uid}-err" role="alert">{error}</p>
	{/if}
</div>

<style>
	.tg-pick {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
		min-width: 0;
	}

	.tg-pick-field {
		position: relative;
		display: flex;
		align-items: center;
	}

	.tg-pick-input {
		width: 100%;
		min-height: 40px;
		padding: 0 calc(var(--space-md) + 14px) 0 var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-text-muted);
		border-radius: var(--radius-md);
		color: var(--color-text);
		font: inherit;
		font-size: 0.85rem;
	}

	.tg-pick-input::placeholder {
		color: var(--color-text-muted);
		opacity: 1;
	}

	.tg-pick-input:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 1px;
	}

	.tg-pick-input:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	.tg-pick-input[aria-invalid='true'] {
		border-color: var(--color-error);
	}

	.tg-pick-caret {
		position: absolute;
		right: var(--space-sm);
		color: var(--color-text-muted);
		pointer-events: none;
		transition: transform 0.12s ease;
	}

	.open .tg-pick-caret {
		transform: rotate(180deg);
	}

	.tg-pick-list {
		max-height: 240px;
		overflow-y: auto;
		overscroll-behavior: contain;
		background: var(--color-bg);
		border: 1px solid var(--color-text-muted);
		border-radius: var(--radius-md);
		padding: var(--space-2xs) 0;
	}

	.tg-pick-list[hidden] {
		display: none;
	}

	.tg-pick-heading {
		padding: var(--space-xs) var(--space-sm) var(--space-2xs);
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.tg-pick-opt {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: var(--space-sm);
		min-height: 40px;
		padding: var(--space-xs) var(--space-sm);
		cursor: pointer;
		font-size: 0.85rem;
	}

	.tg-pick-opt.active {
		background: var(--color-raised-strong);
		box-shadow: inset 3px 0 0 var(--color-info-text);
	}

	.tg-pick-label {
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.tg-pick-detail {
		flex-shrink: 0;
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.tg-pick-detail.flag {
		color: var(--color-warning);
	}

	.tg-pick-empty {
		padding: var(--space-sm);
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}

	.tg-pick-error {
		margin: 0;
		font-size: 0.8rem;
		color: var(--color-error-text);
	}

	@media (pointer: coarse) {
		.tg-pick-input,
		.tg-pick-opt {
			min-height: 44px;
		}
	}
</style>
