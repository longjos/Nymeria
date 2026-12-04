<script lang="ts">
	/**
	 * One assigned-station chip. Rendered identically in two places:
	 *  - the mission card's assigned-stations row
	 *  - the mission create form's "picked so far" row
	 * That equivalence is the point — what you pick while composing looks
	 * exactly like what you get once the mission exists.
	 * Status word and dot colour come from rosterMeta, like the roster's pill;
	 * the name that leads follows the roster's rule (stationIdentity: callsign
	 * first, the tactical call first in a bike-ride net). The other name
	 * follows, muted, in both modes.
	 */
	import { statusColor, statusLabel, statusTextColor, stationIdentity } from '#lib/rosterMeta.js';
	import RosterIcon from './RosterIcon.svelte';

	let {
		callsign,
		tacticalCall = '',
		leadTactical = false,
		status,
		removable = false,
		onRemove
	}: {
		callsign: string;
		tacticalCall?: string;
		leadTactical?: boolean;
		status: string;
		removable?: boolean;
		onRemove?: () => void;
	} = $props();

	let id = $derived(stationIdentity({ callsign, tacticalCall }, leadTactical));
</script>

<div class="mission-op-chip">
	<span class="mission-op-dot" style="background: {statusColor(status)}" aria-hidden="true"></span>
	<span class="mission-op-name" class:mono={id.primaryIsCallsign}>{id.primary}</span>
	{#if id.secondary}
		<span class="mission-op-alt" class:mono={!id.primaryIsCallsign}>{id.secondary}</span>
	{/if}
	<span class="mission-op-status" style="color: {statusTextColor(status)}">{statusLabel(status)}</span>
	{#if removable}
		<button
			type="button"
			class="mission-op-remove"
			title="Unassign {callsign}"
			aria-label="Unassign {callsign}"
			onclick={(e) => { e.stopPropagation(); onRemove?.(); }}
		><RosterIcon name="close" size={12} /></button>
	{/if}
</div>

<style>
	.mission-op-chip {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		padding: 0 var(--space-xs) 0 var(--space-sm);
		font-size: var(--roster-t-meta);
		min-height: var(--control-h-row);
	}

	.mission-op-dot {
		width: 8px;
		height: 8px;
		border-radius: var(--radius-full);
		flex-shrink: 0;
	}

	.mission-op-name {
		font-weight: 600;
		color: var(--color-text);
	}

	.mono {
		font-family: monospace;
	}

	.mono.mission-op-name {
		font-weight: 700;
	}

	.mission-op-alt {
		color: var(--color-text-muted);
	}

	.mission-op-status {
		font-weight: 600;
		padding-right: var(--space-xs);
	}

	.mission-op-remove {
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		padding: 0;
		cursor: pointer;
		width: var(--control-h-row);
		height: var(--control-h-row);
		display: flex;
		align-items: center;
		justify-content: center;
	}

	.mission-op-remove:hover {
		color: var(--color-text);
		background: var(--color-raised-strong);
	}

	.mission-op-remove:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	@media (pointer: coarse) {
		.mission-op-chip {
			min-height: var(--control-h-coarse);
		}

		.mission-op-remove {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}
	}
</style>
