<script lang="ts">
	// Match stations (#128): Tailgate roles ↔ this net's stations. Four
	// sections: Suggested (checkboxes, pre-checked except "kind only"),
	// Matched (Unlink with a 10 s Undo), Not matched in Tailgate (a combobox
	// per role), Not matched in this net (info). Nothing auto-confirms.
	// Matches anchor on the tactical call or checkpoint; a check-in id is
	// the flagged fallback ("ends at check-out").
	//
	// RideDialog is a real <dialog> opened with showModal(): top layer,
	// inert background, Tab stays inside, Escape closes (the combobox eats
	// Escape while its list is open). Enter on a suggestion confirms. The
	// page behind is inert, so Unlink's Undo lives inside the dialog (a row
	// in Matched for 10 s); closing the sheet hands it to a toast.
	import { onDestroy, onMount, tick } from 'svelte';
	import RideDialog from '../ride/RideDialog.svelte';
	import TailgateTargetPicker from './TailgateTargetPicker.svelte';
	import { api } from '#lib/api.js';
	import { tailgateState, tailgateNetLinks, tailgateAssociations, changeAssociations, markSuggestionsSeen } from '#lib/stores/tailgate.js';
	import { checkIns, checkpoints } from '#lib/stores/netcontrol.js';
	import { canOperate } from '#lib/stores/session.js';
	import { showToast } from '#lib/stores/toast.js';
	import { eventLabel } from '#lib/tailgate/banner.js';
	import { settingsErrorFrom } from '#lib/tailgate/format.js';
	import {
		checkpointsFrom,
		matchedRows,
		unmatchedRoles,
		unmatchedInNet,
		pickerOptions,
		preChecked,
		reasonWord,
		suggestionLabel,
		suggestionKey,
		matchingPaused,
		FLAG_ENDS_AT_CHECKOUT,
		type PickerOption,
		type MatchedRow
	} from '#lib/tailgate/match.js';
	import type { TailgateSuggestion, TailgateRole, TailgateAssociation, TailgateAssociationAdd } from '#lib/types.js';

	let { netId, onClose }: { netId: string; onClose: () => void } = $props();

	let netLink = $derived($tailgateNetLinks.get(netId) ?? null);
	let eventName = $derived(netLink ? eventLabel(netLink) : 'the Tailgate event');
	let onAir = $derived(
		!!netLink && !!$tailgateState.event && $tailgateState.event.active && $tailgateState.event.id === netLink.eventId
	);
	let assocs = $derived($tailgateAssociations.get(netId) ?? []);
	let cps = $derived(checkpointsFrom($checkpoints));
	let roles = $derived(onAir ? $tailgateState.roles : []);

	// Read only while the link is down, the event is off air, or for a
	// role below Operator. Existing matches stay listed.
	let paused = $derived(
		matchingPaused($tailgateState.link) ?? (onAir ? null : `${eventName} isn't on air in Tailgate: matching is paused`)
	);
	let readOnly = $derived(!!paused || !$canOperate);

	let suggestions = $state<TailgateSuggestion[]>([]);
	let loading = $state(true);
	let loadError = $state('');
	/** User's own tick/untick per suggestion (role + target); defaults otherwise. */
	let choice = $state<Record<string, boolean>>({});
	let confirming = $state(false);
	let confirmError = $state('');
	let pickBusy = $state<number | null>(null);
	let pickErrors = $state<Record<number, string>>({});
	let rowBusy = $state<string | null>(null);
	let matchedError = $state('');
	/** Polite announcements inside the dialog (the toast host is behind it). */
	let announce = $state('');

	const UNDO_MS = 10000;
	/** The last Unlink, undoable for UNDO_MS from inside the sheet. */
	let pendingUndo = $state<{ assoc: TailgateAssociation; text: string; until: number } | null>(null);
	let undoBusy = $state(false);
	let undoTimer: ReturnType<typeof setTimeout> | undefined;

	const sugKey = suggestionKey;
	let isChecked = $derived((s: TailgateSuggestion) => choice[sugKey(s)] ?? preChecked(s));
	let chosen = $derived(suggestions.filter((s) => isChecked(s)));

	// "No longer in the event" is only knowable while Tailgate is heard and
	// the event is on air (an empty mirror after a restart isn't a deletion).
	let matched = $derived(
		matchedRows(assocs, roles, $checkIns, cps).map((r) => (paused ? { ...r, roleGone: false } : r))
	);
	let unmatched = $derived(unmatchedRoles(roles, assocs));
	let options = $derived(pickerOptions($checkIns, cps, assocs));
	let notInTailgate = $derived(unmatchedInNet($checkIns, cps, assocs));
	let busy = $derived(confirming || pickBusy !== null || rowBusy !== null || undoBusy);

	let seq = 0;
	async function loadSuggestions() {
		const mine = ++seq;
		if (!onAir || !$canOperate) {
			suggestions = [];
			loading = false;
			return;
		}
		try {
			const s = await api.tailgateSuggestions(netId);
			if (mine !== seq) return;
			suggestions = Array.isArray(s) ? s : [];
			loadError = '';
			// Listed here, so no longer "new" on the event chip.
			markSuggestionsSeen(netId, suggestions);
		} catch (e) {
			if (mine !== seq) return;
			loadError = settingsErrorFrom(e).message;
		} finally {
			if (mine === seq) loading = false;
		}
	}

	onMount(() => {
		void loadSuggestions();
	});

	// Another operator matched something, a role changed in Tailgate, or the
	// roster moved: refresh suggestions (debounced; never mid-action).
	let first = true;
	$effect(() => {
		void assocs;
		void roles;
		void $checkIns;
		void cps;
		void onAir;
		if (first) {
			first = false;
			return;
		}
		const t = setTimeout(() => {
			if (!busy) void loadSuggestions();
		}, 400);
		return () => clearTimeout(t);
	});

	function toAdd(s: TailgateSuggestion): TailgateAssociationAdd {
		return { roleId: s.roleId, targetKind: s.targetKind, targetRef: s.targetRef, reason: s.reason };
	}

	async function confirm() {
		if (readOnly || confirming || chosen.length === 0) return;
		confirming = true;
		confirmError = '';
		const n = chosen.length;
		try {
			await changeAssociations(netId, chosen.map(toAdd), []);
			announce = `Matched ${n} ${n === 1 ? 'station' : 'stations'} to ${eventName}.`;
			choice = {};
			await loadSuggestions();
			await tick();
			document.getElementById('tg-m-matched')?.focus();
		} catch (e) {
			confirmError = settingsErrorFrom(e).message;
			void loadSuggestions();
		} finally {
			confirming = false;
		}
	}

	function suggestionKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter') {
			e.preventDefault();
			void confirm();
		}
	}

	/**
	 * Focus the control at idx among the enabled matches of selector (the
	 * nearest earlier one if the list got shorter), else the fallback.
	 * Call only after the busy flags are cleared and the DOM has settled:
	 * focus() on a disabled control silently does nothing.
	 */
	function focusIn(selector: string, idx: number, fallbackId: string) {
		const els = [...document.querySelectorAll<HTMLElement>(selector)].filter((el) => !(el as HTMLButtonElement).disabled);
		(els[Math.min(idx, els.length - 1)] ?? document.getElementById(fallbackId))?.focus();
	}

	async function pick(role: TailgateRole, o: PickerOption) {
		pickBusy = role.id;
		pickErrors = { ...pickErrors, [role.id]: '' };
		const idx = unmatched.findIndex((r) => r.id === role.id);
		let ok = false;
		try {
			await changeAssociations(netId, [{ roleId: role.id, targetKind: o.kind, targetRef: o.ref, reason: 'manual' }], []);
			ok = true;
			announce = `${role.name} matched to ${o.label.replace(/"/g, '')}.`;
			void loadSuggestions();
		} catch (e) {
			pickErrors = { ...pickErrors, [role.id]: settingsErrorFrom(e).message };
		} finally {
			pickBusy = null;
		}
		if (ok) {
			// The row moved to Matched: keep focus on the next role's picker.
			await tick();
			focusIn('[data-tg-unmatched] input[role="combobox"]', idx, 'tg-m-unmatched');
		}
	}

	function clearUndo() {
		clearTimeout(undoTimer);
		undoTimer = undefined;
		pendingUndo = null;
	}

	function armUndo(a: TailgateAssociation, text: string) {
		clearUndo();
		pendingUndo = { assoc: a, text, until: Date.now() + UNDO_MS };
		undoTimer = setTimeout(() => {
			// Don't strand keyboard focus on a button that is going away.
			const hadFocus = document.activeElement?.id === 'tg-m-undo';
			clearUndo();
			if (hadFocus) void tick().then(() => document.getElementById('tg-m-matched')?.focus());
		}, UNDO_MS);
	}

	/** Re-adds exactly what Unlink removed; the seat may be vacant by now. */
	function readd(a: TailgateAssociation) {
		return changeAssociations(
			netId,
			[{ roleId: a.roleId, targetKind: a.targetKind, targetRef: a.targetRef, reason: (a.reason || 'manual') as TailgateAssociationAdd['reason'], undo: true }],
			[]
		);
	}

	async function runUndo() {
		if (!pendingUndo || undoBusy) return;
		const a = pendingUndo.assoc;
		undoBusy = true;
		matchedError = '';
		let ok = false;
		try {
			await readd(a);
			ok = true;
			announce = `${a.roleName} matched again.`;
			void loadSuggestions();
		} catch (e) {
			matchedError = `Couldn't undo: ${settingsErrorFrom(e).message}`;
		} finally {
			undoBusy = false;
			clearUndo();
		}
		await tick();
		if (ok) document.querySelector<HTMLElement>(`[data-tg-matched] button[data-role-id="${a.roleId}"]`)?.focus();
		else document.getElementById('tg-m-matched')?.focus();
	}

	// Closing the sheet with an Undo still running: the page is no longer
	// inert, so the rest of the 10 s moves to a toast.
	onDestroy(() => {
		const p = pendingUndo;
		clearTimeout(undoTimer);
		if (!p) return;
		const left = p.until - Date.now();
		if (left < 1000) return;
		showToast(`Unlinked ${p.text}.`, 'info', left, {
			label: 'Undo',
			run: () => {
				readd(p.assoc)
					.then(() => showToast(`${p.assoc.roleName} matched again.`, 'success'))
					.catch((e) => showToast(`Couldn't undo: ${settingsErrorFrom(e).message}`, 'error', 6000));
			}
		});
	});

	async function unlink(row: MatchedRow) {
		const a = row.assoc;
		rowBusy = a.id;
		matchedError = '';
		const idx = matched.findIndex((r) => r.assoc.id === a.id);
		let ok = false;
		try {
			await changeAssociations(netId, [], [a.id]);
			ok = true;
			void loadSuggestions();
			if (row.roleGone) {
				announce = `Removed ${a.roleName}.`;
			} else {
				armUndo(a, `${a.roleName} from ${row.target.speech}`);
			}
		} catch (e) {
			matchedError = settingsErrorFrom(e).message;
		} finally {
			rowBusy = null;
		}
		if (!ok) return;
		await tick();
		if (!row.roleGone && pendingUndo) document.getElementById('tg-m-undo')?.focus();
		else focusIn('[data-tg-matched] button[data-role-id]', idx, 'tg-m-matched');
	}
</script>

<RideDialog title="Match stations · {eventName}" titleId="tg-match-title" {onClose} closeDisabled={confirming}>
	{#if paused}
		<p class="tg-m-paused" role="status">{paused}</p>
	{/if}
	<p class="tg-m-sr" role="status" aria-live="polite">{announce}</p>

	<!-- Suggested -->
	<section class="tg-m-section" aria-labelledby="tg-m-suggested">
		<h3 class="tg-m-h" id="tg-m-suggested" tabindex="-1">
			Suggested <span class="tg-m-count">({loading ? '…' : suggestions.length})</span>
		</h3>
		{#if loading}
			<p class="tg-m-note" role="status">Reading Tailgate roles…</p>
		{:else if loadError}
			<div class="tg-m-inline-error" role="alert">
				<span>{loadError}</span>
				<button type="button" class="tg-m-link" onclick={() => { loading = true; void loadSuggestions(); }}>Try again</button>
			</div>
		{:else if suggestions.length === 0}
			<p class="tg-m-note">
				{readOnly ? 'No suggestions right now.' : 'No suggestions: pick stations by hand under “Not matched in Tailgate”.'}
			</p>
		{:else}
			<ul class="tg-m-list" role="list">
				{#each suggestions as s (sugKey(s))}
					{@const weak = s.reason === 'kind'}
					<li class="tg-m-row tg-m-sug" class:weak>
						<input
							type="checkbox"
							class="tg-m-check"
							id="tg-sug-{s.roleId}"
							checked={isChecked(s)}
							disabled={readOnly || confirming}
							aria-label={suggestionLabel(s)}
							onchange={(e) => (choice = { ...choice, [sugKey(s)]: (e.currentTarget as HTMLInputElement).checked })}
							onkeydown={suggestionKeydown}
						/>
						<label class="tg-m-pair" for="tg-sug-{s.roleId}" aria-hidden="true">
							<span class="tg-m-role">{s.roleName} <span class="tg-m-num">· {s.roleNumber}</span></span>
							<span class="tg-m-target"><span class="tg-m-arrow">↔</span>{s.targetLabel}</span>
							<span class="tg-m-reason" class:weak>
								{reasonWord(s.reason)}{#if weak}&nbsp;⚠{/if}{#if s.flag === FLAG_ENDS_AT_CHECKOUT}{' '}<span class="tg-m-flag">· ends at check-out</span>{/if}
							</span>
						</label>
					</li>
				{/each}
			</ul>
		{/if}
		{#if confirmError}
			<p class="tg-m-error" role="alert">{confirmError}</p>
		{/if}
	</section>

	<!-- Matched -->
	<section class="tg-m-section" aria-labelledby="tg-m-matched" data-tg-matched>
		<h3 class="tg-m-h" id="tg-m-matched" tabindex="-1">Matched <span class="tg-m-count">({matched.length})</span></h3>
		{#if pendingUndo}
			<div class="tg-m-undo" role="status">
				<span>Unlinked {pendingUndo.text}.</span>
				<button
					type="button"
					id="tg-m-undo"
					class="tg-m-btn"
					onclick={runUndo}
					disabled={undoBusy}
					aria-busy={undoBusy}
					aria-label="Undo: match {pendingUndo.assoc.roleName} again"
				>
					{undoBusy ? 'Undoing…' : 'Undo'}
				</button>
			</div>
		{/if}
		{#if matched.length === 0}
			<p class="tg-m-note">Nothing matched yet.</p>
		{:else}
			<ul class="tg-m-list" role="list">
				{#each matched as row (row.assoc.id)}
					{@const a = row.assoc}
					<li class="tg-m-row tg-m-matched" class:gone={row.roleGone}>
						<div class="tg-m-pair">
							{#if row.roleGone}
								<span class="tg-m-role"><s>{a.roleName} · {a.roleNumber}</s></span>
								<span class="tg-m-target tg-m-muted">no longer in {eventName}</span>
							{:else}
								<span class="tg-m-role">{a.roleName} <span class="tg-m-num">· {a.roleNumber}</span></span>
								<span class="tg-m-target" class:tg-m-muted={row.target.vacant}><span class="tg-m-arrow">↔</span>{row.target.label}</span>
								<span class="tg-m-reason">
									{reasonWord(a.reason)}{#if row.target.flag === FLAG_ENDS_AT_CHECKOUT}{' '}<span class="tg-m-flag">· ends at check-out</span>{/if}
								</span>
							{/if}
						</div>
						{#if !readOnly}
							<button
								type="button"
								class="tg-m-btn"
								data-role-id={a.roleId}
								disabled={rowBusy !== null || undoBusy}
								aria-busy={rowBusy === a.id}
								aria-label={row.roleGone
									? `Remove ${a.roleName}, ${a.roleNumber}, no longer in ${eventName}`
									: `Unlink ${a.roleName}, ${a.roleNumber}, from ${row.target.speech}`}
							onclick={() => unlink(row)}
							>
								{rowBusy === a.id ? '…' : row.roleGone ? 'Remove' : 'Unlink'}
							</button>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
		{#if matchedError}
			<p class="tg-m-error" role="alert">{matchedError}</p>
		{/if}
	</section>

	<!-- Not matched in Tailgate -->
	<section class="tg-m-section" aria-labelledby="tg-m-unmatched" data-tg-unmatched>
		<h3 class="tg-m-h" id="tg-m-unmatched" tabindex="-1">
			Not matched in Tailgate <span class="tg-m-count">({unmatched.length})</span>
		</h3>
		{#if unmatched.length === 0}
			<p class="tg-m-note">{roles.length ? `Every ${eventName} role is matched.` : 'No Tailgate roles to show.'}</p>
		{:else}
			<ul class="tg-m-list" role="list">
				{#each unmatched as r (r.id)}
					<li class="tg-m-row tg-m-unmatched">
						<span class="tg-m-role" id="tg-um-{r.id}">{r.name} <span class="tg-m-num">· {r.number}</span></span>
						{#if readOnly}
							<span class="tg-m-muted tg-m-small">Not matched</span>
						{:else}
							<TailgateTargetPicker
								uid="tg-pick-{r.id}"
								label="Station for {r.name}, {r.number}"
								{options}
								disabled={pickBusy !== null && pickBusy !== r.id}
								busy={pickBusy === r.id}
								error={pickErrors[r.id] ?? ''}
								onPick={(o) => pick(r, o)}
							/>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</section>

	<!-- Not matched in this net (info only) -->
	<section class="tg-m-section" aria-labelledby="tg-m-notnet">
		<h3 class="tg-m-h" id="tg-m-notnet">Not matched in this net <span class="tg-m-count">({notInTailgate.length})</span></h3>
		{#if notInTailgate.length === 0}
			<p class="tg-m-note">Every station in this net is matched.</p>
		{:else}
			<p class="tg-m-info">{notInTailgate.join(', ')}</p>
		{/if}
	</section>

	{#snippet footer()}
		<button type="button" class="tg-m-btn" onclick={onClose} disabled={confirming}>Close</button>
		{#if $canOperate}
			<button
				type="button"
				class="tg-m-btn primary"
				onclick={confirm}
				disabled={readOnly || confirming || chosen.length === 0}
				aria-busy={confirming}
				aria-label={confirming ? 'Confirming matches' : `Confirm ${chosen.length} ${chosen.length === 1 ? 'match' : 'matches'}`}
			>
				{confirming ? 'Confirming…' : `Confirm ${chosen.length}`}
			</button>
		{/if}
	{/snippet}
</RideDialog>

<style>
	.tg-m-paused {
		margin: 0;
		padding: var(--space-xs) var(--space-sm);
		border-left: 3px solid var(--color-text-muted);
		background: var(--color-raised);
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}

	.tg-m-section {
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
	}

	.tg-m-h {
		margin: 0;
		font-size: 0.75rem;
		font-weight: 700;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.tg-m-h:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	.tg-m-count {
		font-weight: 600;
		letter-spacing: 0;
	}

	.tg-m-note,
	.tg-m-info {
		margin: 0;
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}

	.tg-m-info {
		color: var(--color-text);
		line-height: 1.5;
	}

	.tg-m-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		border: 1px solid var(--color-hairline);
		border-radius: var(--radius-md);
		overflow: hidden;
	}

	.tg-m-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-xs) var(--space-sm);
		min-height: 44px;
		background: var(--color-raised);
	}

	.tg-m-row + .tg-m-row {
		border-top: 1px solid var(--color-hairline);
	}

	.tg-m-check {
		flex-shrink: 0;
		width: 18px;
		height: 18px;
		margin: 0;
		accent-color: var(--color-info);
		cursor: pointer;
	}

	.tg-m-check:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	/* Role · number | ↔ target | reason: one line on desktop, the target
	   wraps to a second "↳" line on a phone. */
	.tg-m-pair {
		flex: 1;
		min-width: 0;
		display: grid;
		grid-template-columns: minmax(7.5rem, auto) 1fr auto;
		align-items: baseline;
		column-gap: var(--space-sm);
		font-size: 0.85rem;
		cursor: default;
	}

	label.tg-m-pair {
		cursor: pointer;
	}

	.tg-m-role {
		font-weight: 600;
		white-space: nowrap;
	}

	.tg-m-num {
		font-weight: 400;
		color: var(--color-text-muted);
		font-variant-numeric: tabular-nums;
	}

	.tg-m-target {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.tg-m-arrow {
		color: var(--color-text-muted);
		margin-right: var(--space-2xs);
	}

	.tg-m-reason {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	.tg-m-reason.weak {
		color: var(--color-warning);
	}

	.tg-m-flag {
		color: var(--color-warning);
	}

	.tg-m-sug.weak .tg-m-target {
		color: var(--color-text-muted);
	}

	.tg-m-muted {
		color: var(--color-text-muted);
		font-style: italic;
	}

	.tg-m-small {
		font-size: 0.8rem;
	}

	.tg-m-matched.gone .tg-m-role {
		color: var(--color-text-muted);
	}

	/* A fixed role column so every row's picker starts at the same edge. */
	.tg-m-unmatched {
		display: grid;
		grid-template-columns: 9rem 1fr;
		align-items: start;
	}

	.tg-m-unmatched > .tg-m-role {
		padding-top: 10px;
		font-size: 0.85rem;
		white-space: normal;
		overflow-wrap: anywhere;
	}

	.tg-m-undo {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-sm);
		padding: var(--space-xs) var(--space-sm);
		border-left: 3px solid var(--color-info);
		background: var(--color-raised);
		font-size: 0.8rem;
	}

	.tg-m-sr {
		position: absolute;
		width: 1px;
		height: 1px;
		margin: -1px;
		padding: 0;
		overflow: hidden;
		clip: rect(0 0 0 0);
		white-space: nowrap;
		border: 0;
	}

	.tg-m-btn {
		flex-shrink: 0;
		min-height: 36px;
		padding: 0 var(--space-md);
		background: none;
		border: 1px solid var(--color-text-muted);
		border-radius: var(--radius-md);
		color: var(--color-text);
		font: inherit;
		font-size: 0.8rem;
		font-weight: 600;
		cursor: pointer;
		white-space: nowrap;
	}

	.tg-m-btn:hover:not(:disabled) {
		background: var(--color-raised-strong);
	}

	.tg-m-btn:focus-visible,
	.tg-m-link:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	.tg-m-btn:disabled {
		opacity: 0.6;
		cursor: not-allowed;
	}

	.tg-m-btn.primary {
		min-height: 44px;
		background: var(--color-primary);
		border-color: var(--color-info-text);
	}

	.tg-m-btn.primary:hover:not(:disabled) {
		background: var(--color-info);
		color: var(--color-on-accent);
	}

	.tg-m-error {
		margin: 0;
		font-size: 0.8rem;
		color: var(--color-error-text);
	}

	.tg-m-inline-error {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-sm);
		align-items: baseline;
		font-size: 0.8rem;
		color: var(--color-error-text);
	}

	.tg-m-link {
		background: none;
		border: none;
		padding: 0;
		color: var(--color-text);
		font: inherit;
		text-decoration: underline;
		text-underline-offset: 2px;
		cursor: pointer;
	}

	@media (pointer: coarse) {
		.tg-m-btn {
			min-height: 44px;
		}
		.tg-m-check {
			width: 22px;
			height: 22px;
		}
	}

	@media (max-width: 640px) {
		.tg-m-pair {
			grid-template-columns: 1fr auto;
			row-gap: 2px;
		}
		.tg-m-target {
			grid-column: 1 / -1;
			grid-row: 2;
		}
		.tg-m-arrow {
			font-size: 0;
		}
		.tg-m-arrow::before {
			content: '↳';
			font-size: 0.85rem;
		}
		.tg-m-unmatched {
			grid-template-columns: 1fr;
			row-gap: var(--space-2xs);
		}
		.tg-m-unmatched > .tg-m-role {
			padding-top: 0;
		}
	}
</style>
