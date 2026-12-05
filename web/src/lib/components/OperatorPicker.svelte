<script lang="ts" module>
	const NO_IDS: ReadonlySet<string> = new Set();
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import type { NetCheckIn } from '#lib/types.js';
	import { statusColor, statusLabel, statusTextColor } from '#lib/rosterMeta.js';
	import {
		pickerSections, pickerOrder, holdPickerSections, missionCountLabel, type PickerSectionId
	} from '#lib/stationPicker.js';
	import RosterIcon from './RosterIcon.svelte';

	/**
	 * The one station picker, used by the mission row ("Assign station") and
	 * the mission create form. Both are multi-select: a pick toggles the
	 * station and the picker stays open, so sending three units is three
	 * picks (missions review M18). It leads with who is free (M17): sections
	 * Available → Working → Standing by → Needs attention, alphabetical by the
	 * identity the row leads with, each row with its status and how many
	 * missions it is already on (lib/stationPicker.ts).
	 *
	 * Sections are held from the moment the picker opens, so a station that
	 * becomes Assigned when picked keeps its place (with its new status and a
	 * check) instead of jumping under the pointer. A parent that remounts the
	 * picker mid-session (the mission row moving group) passes its own hold.
	 *
	 * Keyboard: one tab stop; Up / Down / Home / End move across sections,
	 * Enter or Space toggles, Escape closes (when there is something to close).
	 */
	let {
		candidates,
		selectedIds = [],
		selectedOnMission = false,
		emptyLabel = 'No available stations',
		ariaLabel = 'Assign station',
		leadTactical = false,
		now = Date.now(),
		warningIds = NO_IDS,
		missionCounts,
		sagLegs,
		held,
		busyIds = NO_IDS,
		onSelect,
		onActive,
		onHover,
		onHoverEnd,
		onClose
	}: {
		candidates: NetCheckIn[];
		/** Checked rows: a pick toggles one (multi-select, it stays listed). */
		selectedIds?: string[];
		/** The checked stations are already on the mission being picked for, so
		 *  that mission is in their count: show only their other missions. */
		selectedOnMission?: boolean;
		emptyLabel?: string;
		ariaLabel?: string;
		/** Bike-ride nets lead with the tactical call (rosterMeta stationIdentity). */
		leadTactical?: boolean;
		/** ageClock: who is stale (Needs attention). */
		now?: number;
		/** Check-in ids inside an active NWS warning (Needs attention). */
		warningIds?: ReadonlySet<string>;
		/** Open missions per check-in id (stationPicker openMissionCounts). */
		missionCounts?: ReadonlyMap<string, number>;
		/** Bike-ride net: "On SAG request 1" per vehicle on an active leg (stationPicker sagLegLabels). */
		sagLegs?: ReadonlyMap<string, string>;
		/** Sections held by the parent across a remount; else held from this mount. */
		held?: ReadonlyMap<string, PickerSectionId>;
		/** Stations with a write in flight: shown busy. */
		busyIds?: ReadonlySet<string>;
		onSelect: (ci: NetCheckIn) => void;
		/** The row holding the roving stop changed (focus or click). */
		onActive?: (ci: NetCheckIn) => void;
		onHover?: (ci: NetCheckIn) => void;
		onHoverEnd?: () => void;
		onClose?: () => void;
	} = $props();

	// Taken once, when the picker opens.
	const ownHeld = untrack(() => holdPickerSections(candidates, { now, warningIds }));

	const sections = $derived(
		pickerSections(candidates, {
			now,
			leadTactical,
			warningIds,
			missionCounts,
			sagLegs,
			held: held ?? ownHeld,
			onMission: selectedOnMission ? new Set(selectedIds) : undefined
		})
	);
	const rows = $derived(pickerOrder(sections));
	const indexOf = $derived(new Map(rows.map((c, i) => [c.id, i])));

	// The roving stop follows the station, not the index, so an update that
	// adds a row above it doesn't move the NCS to a different station.
	let activeId = $state<string | null>(null);
	const activeIndex = $derived(Math.max(0, activeId ? (indexOf.get(activeId) ?? 0) : 0));
	let rowEls = $state<Record<string, HTMLButtonElement | undefined>>({});

	function focusRow(i: number) {
		const clamped = Math.max(0, Math.min(rows.length - 1, i));
		const ci = rows[clamped];
		if (!ci) return;
		activeId = ci.id;
		rowEls[ci.id]?.focus();
		rowEls[ci.id]?.scrollIntoView({ block: 'nearest' });
	}

	function handleKeydown(e: KeyboardEvent) {
		if (rows.length === 0 && e.key !== 'Escape') return;
		switch (e.key) {
			case 'ArrowDown':
				e.preventDefault();
				e.stopPropagation();
				focusRow(activeIndex + 1);
				break;
			case 'ArrowUp':
				e.preventDefault();
				e.stopPropagation();
				focusRow(activeIndex - 1);
				break;
			case 'Home':
				e.preventDefault();
				e.stopPropagation();
				focusRow(0);
				break;
			case 'End':
				e.preventDefault();
				e.stopPropagation();
				focusRow(rows.length - 1);
				break;
			case 'Enter':
			case ' ':
				// Never let Enter bubble to the mission form's submit handler:
				// inside the picker Enter means "toggle this station".
				e.preventDefault();
				e.stopPropagation();
				if (rows[activeIndex]) onSelect(rows[activeIndex]);
				break;
			case 'Escape':
				// Only consume Escape when this picker actually has something to
				// close (the mission row's editor). In the create form the picker
				// is inline, so Escape must bubble to the form's own handler and
				// cancel the draft.
				if (onClose) {
					e.stopPropagation();
					onClose();
				}
				break;
		}
	}

	const uid = $props.id();
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_to_interactive_role -->
<div
	class="assign-picker"
	role="listbox"
	aria-label={ariaLabel}
	aria-multiselectable="true"
	onkeydown={handleKeydown}
	tabindex="-1"
>
	{#each sections as sec (sec.id)}
		<div class="assign-section" role="group" aria-labelledby="{uid}-{sec.id}">
			<div class="assign-section-head" id="{uid}-{sec.id}" role="presentation">
				<span>{sec.label}</span><span class="assign-section-count" aria-hidden="true">{sec.rows.length}</span>
			</div>
			{#each sec.rows as row (row.ci.id)}
				{@const ci = row.ci}
				{@const id = row.identity}
				{@const selected = selectedIds.includes(ci.id)}
				{@const count = missionCountLabel(row.missions, selected && selectedOnMission)}
				{@const busy = busyIds.has(ci.id)}
				<button
					type="button"
					class="assign-option"
					class:dimmed={row.dimmed}
					class:assign-option--sag={!!row.sag}
					role="option"
					aria-selected={selected}
					aria-busy={busy}
					data-id={ci.id}
					tabindex={indexOf.get(ci.id) === activeIndex ? 0 : -1}
					bind:this={rowEls[ci.id]}
					onfocus={() => {
						activeId = ci.id;
						onActive?.(ci);
					}}
					onclick={() => {
						activeId = ci.id;
						onSelect(ci);
					}}
					onmouseenter={() => onHover?.(ci)}
					onmouseleave={() => onHoverEnd?.()}
				>
					<span class="assign-option-check" class:on={selected} aria-hidden="true">{#if selected}<RosterIcon name="check" size={12} />{/if}</span>
					<span class="assign-option-name">
						<span class="assign-option-primary" class:mono={id.primaryIsCallsign}>{id.primary}</span>
						{#if id.secondary}
							<span class="assign-option-secondary" class:mono={!id.primaryIsCallsign}>{id.secondary}</span>
						{/if}
					</span>
					<span class="assign-option-meta">
						<span class="assign-option-status" style="--dot: {statusColor(ci.status)}; color: {statusTextColor(ci.status)}"><span class="assign-option-dot" aria-hidden="true"></span>{statusLabel(ci.status)}</span>
						<!-- The SAG mark outranks the mission count, and dropping the count
						     keeps the row on one line at desktop widths. -->
						{#if count && !row.sag}<span class="assign-option-count">· {count}</span>{/if}
						<!-- A SAG vehicle on a leg is committed, whatever its status says (review M26). -->
						{#if row.sag}<span class="assign-option-sag">· {row.sag}</span>{/if}
						{#if ci.lat != null}
							<span class="assign-option-pos" title="Has a position"><RosterIcon name="mapPin" size={12} /><span class="sr-only">, has a position</span></span>
						{/if}
					</span>
				</button>
			{/each}
		</div>
	{/each}
	{#if rows.length === 0}
		<div class="assign-empty" role="status">{emptyLabel}</div>
	{/if}
</div>

<style>
	/* Up to --picker-rows rows show before it scrolls (review M17: 3.5 did). */
	.assign-picker {
		--opt-h: var(--control-h);
		display: flex;
		flex-direction: column;
		background: var(--color-bg);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		max-height: calc(var(--picker-rows) * var(--opt-h) + 2 * var(--roster-group-height));
		overflow-y: auto;
		overscroll-behavior: contain;
		min-width: 0;
	}

	/* The roster's section header, small: caps, muted, with its count. Sticky
	   inside the list so the section a row is in always shows. */
	.assign-section-head {
		position: sticky;
		top: 0;
		z-index: var(--z-roster-sticky);
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		height: var(--roster-group-height);
		padding: 0 var(--space-sm);
		background: var(--color-bg);
		border-bottom: 1px solid var(--color-hairline);
		color: var(--color-text-muted);
		font-size: var(--roster-t-tag);
		font-weight: 700;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
	}

	.assign-section-count {
		font-variant-numeric: tabular-nums;
	}

	.assign-option {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: 100%;
		min-height: var(--opt-h);
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-bottom: 1px solid var(--color-hairline);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		text-align: left;
		cursor: pointer;
		/* Up / Down scroll a row clear of its sticky section header. */
		scroll-margin-top: var(--roster-group-height);
	}

	.assign-option:hover {
		background: var(--color-raised-strong);
	}

	.assign-section:last-child .assign-option:last-child {
		border-bottom: none;
	}

	.assign-option:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: -2px;
	}

	/* Selected: neutral fill, never the accent (roster review F4). */
	.assign-option[aria-selected='true'] {
		background: var(--color-raised-strong);
	}

	.assign-option[aria-busy='true'] {
		cursor: progress;
	}

	/* Needs attention: quieter identity, still pickable; the status word
	   keeps its own (AA) colour so Missing still reads. */
	.assign-option.dimmed .assign-option-name {
		color: var(--color-text-muted);
	}

	.assign-empty {
		padding: var(--space-sm);
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
		font-style: italic;
	}

	/* The roster's identity treatment: callsign monospace 700, tactical call
	   --color-text 600, no quotes, no accent (roster review F4, F19). */
	.assign-option-name {
		display: flex;
		align-items: baseline;
		gap: var(--space-sm);
		min-width: 0;
		flex: 1 1 auto;
	}

	.assign-option-primary {
		font-weight: 700;
		white-space: nowrap;
	}

	.assign-option-secondary {
		font-weight: 600;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.mono {
		font-family: monospace;
	}

	.assign-option-secondary.mono {
		font-weight: 400;
		color: var(--color-text-muted);
	}

	.assign-option-meta {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		font-size: var(--roster-t-meta);
		white-space: nowrap;
	}

	.assign-option-status {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		font-weight: 600;
	}

	.assign-option-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--dot);
	}

	.assign-option-count {
		color: var(--color-text-muted);
	}

	/* A row with a SAG mark is the longest: when the name and the meta don't
	   fit (a phone), the meta drops to its own line, right-aligned, rather
	   than crushing the name. */
	.assign-option--sag {
		flex-wrap: wrap;
		row-gap: 0;
		padding-block: var(--space-2xs);
	}
	.assign-option--sag .assign-option-meta {
		margin-left: auto;
	}

	/* Committed to a SAG leg: full text colour, so it reads before the
	   Available word beside it. Not amber: it is a fact, not a warning. */
	.assign-option-sag {
		color: var(--color-text);
		font-weight: 600;
	}

	.assign-option-pos {
		display: inline-flex;
		color: var(--color-text-muted);
	}

	/* A checkbox-shaped box so "multi-select" reads before anything is picked. */
	.assign-option-check {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: 16px;
		height: 16px;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
	}

	.assign-option-check.on {
		border-color: var(--color-text);
	}

	@media (pointer: coarse) {
		.assign-picker {
			--opt-h: var(--control-h-coarse);
		}
	}

	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
	}
</style>
