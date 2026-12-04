<script lang="ts">
	// "Call SAG 2 · 1012?" (#130): names both ends before anything rings.
	// You: the phone Tailgate rings first (remembered by call sign, or picked
	// here). Them: the role, who holds it and its phone status. Focus starts
	// on "Ring my phone"; Enter rings, Esc cancels.
	//
	// Three shells, one content: an anchored popover on desktop (its own Tab
	// loop), a modal sheet on phones (RideDialog: top layer, focus trap,
	// buttons full width, primary first) and inline in the command palette.
	//
	// Phone DOWN / No phone (#134): under the buttons, "Send APRS message to
	// W4ABC-9" opens the seat's tracker conversation instead. Ring my phone
	// stays (Tailgate routes to the backup); Tab reaches it after the primary.
	import { onMount, tick } from 'svelte';
	import RideDialog from '../ride/RideDialog.svelte';
	import PhoneChip from './PhoneChip.svelte';
	import MyPhonePicker from './MyPhonePicker.svelte';
	import {
		phoneBook,
		tailgateState,
		myPhone,
		callTray,
		callBlocked,
		loadMyPhone,
		rememberMyPhone,
		placeCall,
		type CallRequest
	} from '#lib/stores/tailgate.js';
	import { showToast } from '#lib/stores/toast.js';
	import { callTargetOf, myPhoneCandidates, myPhoneProblem, seatCallLabel } from '#lib/tailgate/call.js';
	import { trayBusy } from '#lib/tailgate/callTray.js';
	import { messageFallback } from '#lib/tailgate/fallback.js';
	import { canOperate } from '#lib/stores/session.js';
	import { openConversation } from '#lib/stores/ui.js';

	let {
		request,
		inline = false,
		onClose,
		onRang
	}: {
		request: CallRequest;
		/** Render in place (command palette) instead of a popover or sheet. */
		inline?: boolean;
		onClose: () => void;
		/** After "Ring my phone" or the APRS message fallback (the palette closes itself). */
		onRang?: () => void;
	} = $props();

	const uid = `cc-${Math.random().toString(36).slice(2, 8)}`;
	const titleId = `${uid}-title`;
	const descId = `${uid}-desc`;

	let shell = $state<'inline' | 'popover' | 'sheet'>('sheet');
	let rootEl = $state<HTMLElement | null>(null);
	let primaryEl = $state<HTMLButtonElement | null>(null);
	let pos = $state({ top: 0, left: 0, maxHeight: 480 });

	let seat = $derived($phoneBook.seats.find((s) => s.association.id === request.associationId) ?? null);
	let chip = $derived($phoneBook.chips.find((c) => c.id === request.associationId) ?? null);
	let target = $derived(seat ? callTargetOf(request.netId, seat) : null);
	let label = $derived(seat ? seatCallLabel(seat) : '');
	let role = $derived(seat?.role ?? null);

	let options = $derived(
		myPhoneCandidates({
			phones: $tailgateState.phones,
			roles: $tailgateState.roles,
			presence: $tailgateState.presence,
			calls: $tailgateState.calls,
			callsign: $myPhone.callsign
		})
	);
	let problem = $derived(myPhoneProblem($myPhone.extension ?? '', $tailgateState));

	// The choice: the remembered phone when it can ring, else the best guess.
	let selected = $state('');
	let touched = $state(false);
	let remember = $state(true);
	let pickerOpen = $state(false);
	/** The remembered phone has been fetched (or the fetch failed). */
	let phoneLoaded = $state(false);
	let busy = $state(false);
	let askEndTracking = $state(false);

	$effect(() => {
		if (touched) return;
		const mine = $myPhone.extension ?? '';
		if (mine && !problem && options.some((o) => o.number === mine)) {
			selected = mine;
		} else {
			const guess = options[0];
			selected = guess && guess.hint && guess.state === 'ok' ? guess.number : '';
		}
	});

	$effect(() => {
		// Wait for the remembered phone before deciding the picker is needed.
		if (request.pickPhone || (phoneLoaded && (!$myPhone.extension || problem))) pickerOpen = true;
	});

	let chosen = $derived(options.find((o) => o.number === selected) ?? null);
	let blocked = $derived($callBlocked);
	let canRing = $derived(phoneLoaded && !!target && !!selected && !blocked && !busy);

	/** "rings its backup NET CTRL 1000" / "Needs someone: rings NET CTRL 1000". */
	let themNote = $derived.by(() => {
		if (!chip || !role) return '';
		const next = (role.next ?? '').trim();
		if (chip.key === 'down' || chip.key === 'not_up') return next ? `rings its backup ${next}` : 'nobody else is set up to answer';
		if (chip.key === 'unstaffed') return next ? `rings ${next}` : 'nobody answers it';
		return '';
	});

	let holderName = $derived(target?.holder ?? '');

	/** "Send APRS message to W4ABC-9" when the phone is DOWN / No phone. */
	let fallback = $derived($canOperate && target ? messageFallback(seat, chip) : null);

	function sendMessage() {
		if (!fallback) return;
		const to = fallback.to;
		close();
		onRang?.();
		openConversation(to, { focusCompose: true });
	}

	onMount(() => {
		void loadMyPhone().finally(() => (phoneLoaded = true));
		if (inline) shell = 'inline';
		else if (!request.anchor || window.matchMedia('(max-width: 768px)').matches) shell = 'sheet';
		else shell = 'popover';
		void tick().then(() => {
			if (shell === 'popover' && rootEl) {
				place();
				try {
					rootEl.showPopover();
				} catch {
					// Already open or unsupported: it is still positioned fixed.
				}
				place(); // now that it has a height
			}
			primaryEl?.focus();
		});
		if (shell !== 'popover') return;
		const away = (e: PointerEvent) => {
			const t = e.target as Node | null;
			if (!t || rootEl?.contains(t) || request.anchor?.contains(t)) return;
			close();
		};
		const reflow = () => place();
		document.addEventListener('pointerdown', away, true);
		window.addEventListener('resize', reflow);
		return () => {
			document.removeEventListener('pointerdown', away, true);
			window.removeEventListener('resize', reflow);
		};
	});

	/** Below the button, right-aligned; above it when there is no room. */
	function place() {
		const a = request.anchor;
		if (!a || !rootEl) return;
		const r = a.getBoundingClientRect();
		const w = Math.min(360, window.innerWidth - 16);
		const h = rootEl.offsetHeight || 320;
		const below = window.innerHeight - r.bottom - 8;
		const above = r.top - 8;
		const left = Math.max(8, Math.min(r.right - w, window.innerWidth - w - 8));
		if (below >= Math.min(h, 320) || below >= above) {
			pos = { top: r.bottom + 6, left, maxHeight: Math.max(200, below - 6) };
		} else {
			const maxHeight = Math.max(200, above - 6);
			pos = { top: Math.max(8, r.top - 6 - Math.min(h, maxHeight)), left, maxHeight };
		}
	}

	function close() {
		const back = request.anchor;
		onClose();
		if (back && document.contains(back)) back.focus();
	}

	async function ring(force = false) {
		if (!canRing || !target) return;
		if (!force && trayBusy($callTray)) {
			askEndTracking = true;
			await tick();
			primaryEl?.focus();
			return;
		}
		busy = true;
		const from = selected;
		if ($myPhone.canRemember && remember && from !== ($myPhone.extension ?? '')) {
			rememberMyPhone(from).catch(() => showToast(`Couldn't remember ${from} as your phone.`, 'error'));
		}
		const t = target;
		close();
		onRang?.();
		await placeCall(t, from);
	}

	function onKey(e: KeyboardEvent) {
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			if (askEndTracking) {
				askEndTracking = false;
				void tick().then(() => primaryEl?.focus());
				return;
			}
			close();
			return;
		}
		if (e.key === 'Enter' && !e.shiftKey && !e.altKey && !e.ctrlKey && !e.metaKey) {
			const el = e.target as HTMLElement;
			// Buttons and links act on Enter themselves (Cancel must cancel).
			if (el.closest('button, a, textarea')) return;
			e.preventDefault();
			e.stopPropagation();
			void ring(askEndTracking);
			return;
		}
		if (e.key === 'Tab' && shell === 'popover' && rootEl) {
			// The popover is not modal: keep Tab inside it while it is open.
			const f = Array.from(
				rootEl.querySelectorAll<HTMLElement>('button:not([disabled]), input:not([disabled]), [tabindex]:not([tabindex="-1"])')
			).filter((x) => x.offsetParent !== null);
			if (f.length === 0) return;
			const first = f[0];
			const last = f[f.length - 1];
			if (e.shiftKey && document.activeElement === first) {
				e.preventDefault();
				last.focus();
			} else if (!e.shiftKey && document.activeElement === last) {
				e.preventDefault();
				first.focus();
			}
		}
	}
</script>

{#snippet youLine()}
	<div class="cc-row">
		<span class="cc-key">You</span>
		{#if pickerOpen}
			<div class="cc-val cc-val--picker">
				{#if problem}
					<p class="cc-problem" role="alert">{problem.text}</p>
				{/if}
				<MyPhonePicker
					{options}
					bind:selected={() => selected, (v) => { selected = v; touched = true; }}
					bind:remember
					callsign={$myPhone.callsign}
					canRemember={$myPhone.canRemember}
					idPrefix={uid}
				/>
			</div>
		{:else}
			<span class="cc-val">
				<span class="cc-num">{selected}</span>
				{#if chosen?.name}<span class="cc-sep" aria-hidden="true">·</span> {chosen.name}{/if}
				<button type="button" class="cc-link" onclick={() => (pickerOpen = true)} aria-label="Change your phone ({selected})">Change</button>
			</span>
		{/if}
	</div>
{/snippet}

{#snippet themLine()}
	<div class="cc-row">
		<span class="cc-key">Them</span>
		<span class="cc-val">
			<span class="cc-strong">{role?.name}</span>
			{#if holderName}<span class="cc-sep" aria-hidden="true">·</span> {holderName}{/if}
			{#if chip}<span class="cc-sep" aria-hidden="true">·</span> <PhoneChip {chip} size="xs" />{/if}
			{#if themNote}<span class="cc-note">: {themNote}</span>{/if}
		</span>
	</div>
{/snippet}

{#snippet body()}
	{#if !target}
		<p class="cc-desc" id={descId}>That station isn't matched to a Tailgate role on air any more.</p>
	{:else if askEndTracking}
		<p class="cc-desc" id={descId}>
			The tray is following another call. End tracking the current call? The call itself carries on.
		</p>
	{:else}
		<p class="cc-desc" id={descId}>Rings your phone first, then {role?.name}.</p>
		{@render youLine()}
		{@render themLine()}
		{#if blocked}
			<p class="cc-problem" role="alert">{blocked}</p>
		{/if}
	{/if}
{/snippet}

{#snippet fallbackRow()}
	{#if fallback && !askEndTracking}
		<div class="cc-fallback">
			<span class="cc-fallback-why" id="{uid}-fb">{chip?.status.word === 'No phone' ? 'No phone to ring.' : 'Their phone is down.'}</span>
			<button type="button" class="cc-btn cc-btn--secondary" aria-describedby="{uid}-fb" onclick={sendMessage}>
				<span class="cc-fallback-glyph" aria-hidden="true">✉</span>
				{fallback.label}
			</button>
		</div>
	{/if}
{/snippet}

{#snippet actions()}
	<div class="cc-actions" class:cc-actions--sheet={shell === 'sheet'}>
		{#if !target}
			<button type="button" class="cc-btn cc-btn--primary" bind:this={primaryEl} onclick={close}>Close</button>
		{:else if askEndTracking}
			<button type="button" class="cc-btn" onclick={() => { askEndTracking = false; void tick().then(() => primaryEl?.focus()); }}>Keep tracking</button>
			<button type="button" class="cc-btn cc-btn--primary" bind:this={primaryEl} onclick={() => ring(true)} disabled={!canRing}>End and ring my phone</button>
		{:else}
			<button type="button" class="cc-btn" onclick={close}>Cancel</button>
			<button
				type="button"
				class="cc-btn cc-btn--primary"
				bind:this={primaryEl}
				onclick={() => ring()}
				aria-disabled={canRing ? undefined : 'true'}
				title={blocked ?? (selected ? '' : 'Pick the phone you are at first')}
			>
				{busy ? 'Ringing…' : 'Ring my phone'}
			</button>
		{/if}
	</div>
{/snippet}

{#if shell === 'sheet' && !inline}
	<RideDialog title={target ? `Call ${label}?` : 'Call'} {titleId} describedBy={descId} onClose={close}>
		<!-- svelte-ignore a11y_no_static_element_interactions -->
		<div class="cc cc--sheet" onkeydown={onKey}>
			{@render body()}
		</div>
		{#snippet footer()}
			<!-- svelte-ignore a11y_no_static_element_interactions -->
			<div class="cc-footer" onkeydown={onKey}>{@render actions()}{@render fallbackRow()}</div>
		{/snippet}
	</RideDialog>
{:else}
	<div
		bind:this={rootEl}
		class="cc cc--{shell}"
		role="dialog"
		aria-labelledby={titleId}
		aria-describedby={descId}
		popover={shell === 'popover' ? 'manual' : undefined}
		style={shell === 'popover' ? `top:${pos.top}px;left:${pos.left}px;max-height:${pos.maxHeight}px` : undefined}
		onkeydown={onKey}
		tabindex="-1"
	>
		<h3 class="cc-title" id={titleId}>{target ? `Call ${label}?` : 'Call'}</h3>
		{@render body()}
		{@render actions()}
		{@render fallbackRow()}
	</div>
{/if}

<style>
	.cc {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		color: var(--color-text);
		font-size: 0.82rem;
	}

	.cc--popover {
		position: fixed;
		inset: auto;
		margin: 0;
		width: min(360px, calc(100vw - 16px));
		overflow-y: auto;
		padding: var(--space-md);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow-lg);
		z-index: var(--z-overlay);
	}

	.cc--inline {
		padding: var(--space-md);
		border-top: 1px solid var(--color-hairline);
		background: var(--color-raised);
	}

	.cc--popover:focus,
	.cc--inline:focus {
		outline: none;
	}

	.cc-title {
		margin: 0;
		font-size: 0.95rem;
		font-weight: 700;
	}

	.cc-desc {
		margin: 0;
		color: var(--color-text-muted);
	}

	.cc-row {
		display: grid;
		grid-template-columns: 3.5em 1fr;
		gap: var(--space-sm);
		align-items: baseline;
	}

	.cc-key {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.cc-val {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
		min-width: 0;
	}

	.cc-val--picker {
		display: block;
	}

	.cc-num {
		font-family: var(--font-mono, ui-monospace, monospace);
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.cc-strong {
		font-weight: 700;
	}

	.cc-sep {
		color: var(--color-text-muted);
	}

	.cc-note {
		color: var(--color-text-muted);
	}

	.cc-link {
		margin-left: var(--space-xs);
		padding: 2px 6px;
		min-height: 28px;
		background: none;
		border: 0;
		color: var(--color-info-text);
		font: inherit;
		text-decoration: underline;
		cursor: pointer;
	}

	.cc-link:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	.cc-problem {
		margin: 0 0 var(--space-xs);
		color: var(--color-error-text);
		font-weight: 600;
	}

	.cc-actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-sm);
		margin-top: var(--space-xs);
	}

	.cc-footer {
		width: 100%;
	}

	.cc-footer .cc-actions {
		margin: 0;
	}

	.cc-btn {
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

	.cc-btn:hover:not([aria-disabled='true']):not(:disabled) {
		border-color: var(--color-accent);
	}

	.cc-btn--primary {
		background: var(--color-accent);
		border-color: var(--color-accent);
		color: var(--color-on-accent);
	}

	/* Phone DOWN / No phone: the radio side, one click away (#134). */
	.cc-fallback {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-xs) var(--space-sm);
		margin-top: var(--space-xs);
		padding-top: var(--space-sm);
		border-top: 1px solid var(--color-hairline);
	}

	.cc-footer .cc-fallback {
		margin-top: var(--space-sm);
	}

	.cc-fallback-why {
		color: var(--color-error-text);
		font-weight: 600;
	}

	.cc-btn--secondary {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		border-color: var(--color-info-text);
		color: var(--color-info-text);
	}

	.cc-fallback-glyph {
		font-size: 0.95em;
	}

	.cc-btn[aria-disabled='true'],
	.cc-btn:disabled {
		opacity: 0.5;
		cursor: default;
	}

	.cc-btn:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	/* Phones: full-width buttons, primary first (on top). */
	@media (max-width: 768px) {
		.cc-actions--sheet {
			flex-direction: column-reverse;
		}

		.cc-actions--sheet .cc-btn,
		.cc-footer .cc-fallback .cc-btn {
			width: 100%;
			min-height: 44px;
			justify-content: center;
		}
	}

	@media (pointer: coarse) {
		.cc-btn,
		.cc-link {
			min-height: 44px;
		}
	}
</style>
