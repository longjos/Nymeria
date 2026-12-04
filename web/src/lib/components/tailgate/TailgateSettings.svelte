<script lang="ts">
	// Settings → Tailgate (#125, #124 UI). Admin only. Pairs Nymeria with a
	// Tailgate (address + 12-digit code → Look up → compare the check number
	// → Pair), then shows the live link: state, round trip, as-of, event on
	// air, the lock line and Nymeria's plain-HTTP switch, Check now and
	// Unlink. Copy: 02-ui.md §2.1; the revoked copy is the contract's.
	import { onMount, tick, untrack } from 'svelte';
	import { api } from '#lib/api.js';
	import { tailgateLink, tailgateState } from '#lib/stores/tailgate.js';
	import { secondClock, startClock } from '#lib/stores/clock.js';
	import {
		type CodeGroups,
		type SettingsErrorView,
		fillCode,
		codeComplete,
		checkNumberAria,
		lockLine,
		clockHMS,
		eventLine,
		allowedLine,
		mayLine,
		peerLine,
		linkHeadline,
		previewSecondsLeft,
		settingsErrorFrom
	} from '#lib/tailgate/format.js';
	import type { TailgatePreview, TailgateSettingsView } from '#lib/types.js';

	const uid = $props.id();
	const PLAIN_LABEL = "Use plain HTTP: for RF paths where encryption isn't permitted";
	const PLAIN_INFO =
		"For radio paths where encryption isn't permitted. Making sure a link complies is the network operator's responsibility.";
	const CODE_LABELS = ['Code, digits 1 to 4', 'Code, digits 5 to 8', 'Code, digits 9 to 12'];

	// Server view of the link (static facts) and how loading it went.
	let settings = $state<TailgateSettingsView | null>(null);
	let loading = $state(true);
	let loadError = $state<SettingsErrorView | null>(null);

	// Pairing form.
	let address = $state('');
	let code = $state<CodeGroups>(['', '', '']);
	let usePlain = $state(false);
	let formInfoOpen = $state(false);
	let formError = $state<SettingsErrorView | null>(null);
	let lookingUp = $state(false);
	/** A link exists but the admin chose Pair again (certificate changed). */
	let repairing = $state(false);

	// Preview (pairing round 1 done).
	let preview = $state<TailgatePreview | null>(null);
	let previewDeadline = $state(0);
	let previewError = $state<SettingsErrorView | null>(null);
	let pairing = $state(false);

	// Linked view.
	let checking = $state(false);
	let checkResult = $state('');
	let actionError = $state<SettingsErrorView | null>(null);
	let transportOpen = $state(false);
	let linkedInfoOpen = $state(false);
	let transportSaving = $state(false);
	let transportError = $state<SettingsErrorView | null>(null);
	let confirmUnlink = $state(false);
	let unlinking = $state(false);

	/** One polite announcement line for results ("Linked to TG-RIDE."). */
	let announcement = $state('');
	/** Whether the announcement is a caution (amber) rather than a success. */
	let announceWarn = $state(false);

	// Elements focus moves to.
	let root = $state<HTMLElement>();
	let addressEl = $state<HTMLInputElement>();
	let codeEls = $state<HTMLInputElement[]>([]);
	let plainEl = $state<HTMLInputElement>();
	let checkEl = $state<HTMLElement>();
	let headlineEl = $state<HTMLElement>();
	let unlinkCancelEl = $state<HTMLButtonElement>();
	let unlinkOpenEl = $state<HTMLButtonElement>();

	async function load(quiet = false) {
		if (!quiet) loading = true;
		try {
			settings = await api.tailgateSettings();
			loadError = null;
		} catch (e) {
			if (!quiet || !settings) loadError = settingsErrorFrom(e);
		} finally {
			loading = false;
		}
	}

	onMount(() => {
		startClock();
		void load();
	});

	// The live link (WebSocket) is fresher than the settings view; when its
	// state changes (linked elsewhere, revoked, stopped, back) refetch the
	// static facts quietly.
	let lastLiveKey = '';
	/** Link states in which an earlier success line would mislead. */
	const DEGRADED = new Set(['reconnecting', 'down', 'revoked', 'stopped']);
	$effect(() => {
		const l = $tailgateLink;
		const key = `${l.linked}|${l.state}|${l.stopReason}|${l.encrypted}`;
		if (key === lastLiveKey) return;
		const first = lastLiveKey === '';
		lastLiveKey = key;
		if (first) return;
		untrack(() => {
			// Results ("Linked to …", "Tailgate answered in … ms") describe
			// a link that was working; once it degrades they would contradict
			// the headline, so they go.
			if (DEGRADED.has(l.state)) {
				checkResult = '';
				announcement = '';
				announceWarn = false;
			}
			void load(true);
		});
	});

	let live = $derived($tailgateLink.linked ? $tailgateLink : (settings?.link ?? $tailgateLink));
	let liveEvent = $derived($tailgateLink.linked ? $tailgateState.event : (settings?.event ?? null));

	type Mode = 'loading' | 'unavailable' | 'form' | 'preview' | 'linked' | 'revoked' | 'stopped';
	let mode = $derived.by<Mode>(() => {
		if (preview) return 'preview';
		if (!settings) return loading ? 'loading' : 'unavailable';
		if (settings.linked && !repairing) {
			if (live.state === 'revoked') return 'revoked';
			if (live.state === 'stopped') return 'stopped';
			return 'linked';
		}
		return 'form';
	});

	let upperName = $derived((settings?.name || 'Tailgate').toUpperCase());

	// ── Code boxes ────────────────────────────────────────────────────────
	function focusBox(i: number) {
		const el = codeEls[i];
		if (!el) return;
		el.focus();
		el.select();
	}

	function onCodeInput(i: number, e: Event) {
		const el = e.currentTarget as HTMLInputElement;
		const r = fillCode(code, i, el.value);
		code = r.groups;
		el.value = code[i];
		if (formError?.field === 'code') formError = null;
		if (r.focus !== i) focusBox(r.focus);
	}

	function onCodePaste(i: number, e: ClipboardEvent) {
		const text = e.clipboardData?.getData('text') ?? '';
		if (!/\d/.test(text)) return;
		e.preventDefault();
		const r = fillCode(code, i, text);
		code = r.groups;
		if (formError?.field === 'code') formError = null;
		focusBox(r.focus);
	}

	function onCodeKeydown(i: number, e: KeyboardEvent) {
		const el = e.currentTarget as HTMLInputElement;
		const atStart = el.selectionStart === 0 && el.selectionEnd === 0;
		const atEnd = el.selectionStart === el.value.length;
		if (e.key === 'Backspace' && el.value === '' && i > 0) {
			e.preventDefault();
			code[i - 1] = code[i - 1].slice(0, -1);
			codeEls[i - 1]?.focus();
		} else if (e.key === 'ArrowLeft' && atStart && i > 0) {
			e.preventDefault();
			focusBox(i - 1);
		} else if (e.key === 'ArrowRight' && atEnd && i < 2) {
			e.preventDefault();
			focusBox(i + 1);
		}
	}

	// ── Look up / Pair ────────────────────────────────────────────────────
	async function focusError(err: SettingsErrorView) {
		await tick();
		if (err.field === 'address') addressEl?.focus();
		else if (err.field === 'code') focusBox(Math.max(0, code.findIndex((g) => g.length !== 4)));
	}

	async function lookUp(e: SubmitEvent) {
		e.preventDefault();
		if (lookingUp) return;
		formError = null;
		announcement = '';
		announceWarn = false;
		if (!address.trim()) {
			formError = { message: "Enter Tailgate's address, like tg-ride.local.mesh.", code: 'bad_address', field: 'address' };
			void focusError(formError);
			return;
		}
		if (!codeComplete(code)) {
			formError = { message: 'The code is 12 digits.', code: 'bad_code', field: 'code' };
			void focusError(formError);
			return;
		}
		lookingUp = true;
		try {
			const pv = await api.tailgatePreview(address.trim(), code.join(''), usePlain);
			// Count down on this browser's clock: the server's expiresAt is on
			// its clock, so fall back to its TTL if the two disagree.
			const left = Date.parse(pv.expiresAt) - Date.now();
			previewDeadline = left > 5_000 && left <= 130_000 ? Date.parse(pv.expiresAt) : Date.now() + 105_000;
			previewError = null;
			preview = pv;
			await tick();
			checkEl?.focus();
		} catch (err) {
			formError = settingsErrorFrom(err);
			void focusError(formError);
		} finally {
			lookingUp = false;
		}
	}

	let secondsLeft = $derived(preview ? previewSecondsLeft(new Date(previewDeadline).toISOString(), $secondClock) : 0);
	let previewExpired = $derived(preview !== null && secondsLeft <= 0);

	/** Pairing failures Tailgate didn't act on keep the preview usable. */
	const RETRYABLE = new Set(['unreachable', 'rate_limited', 'network', 'tailgate_error']);

	async function pair() {
		if (!preview || pairing || previewExpired) return;
		pairing = true;
		previewError = null;
		try {
			const v = await api.tailgateConfirm(preview.previewId);
			settings = v;
			preview = null;
			repairing = false;
			code = ['', '', ''];
			usePlain = false;
			confirmUnlink = false;
			actionError = null;
			checkResult = '';
			announceWarn = false;
			announcement = `Linked to ${(v.name || 'Tailgate').toUpperCase()}.`;
			await tick();
			headlineEl?.focus();
		} catch (err) {
			const ev = settingsErrorFrom(err);
			if (RETRYABLE.has(ev.code)) {
				previewError = ev;
			} else {
				// Tailgate used up this look-up: back to the form. Code errors
				// sit under the code; anything else at form level.
				preview = null;
				formError = ev;
				void focusError(formError);
			}
		} finally {
			pairing = false;
		}
	}

	async function cancelPreview(focus: 'code' | 'plain' = 'code') {
		preview = null;
		previewError = null;
		await tick();
		if (focus === 'plain') plainEl?.focus();
		else focusBox(0);
	}

	function onWindowKeydown(e: KeyboardEvent) {
		// The preview and the unlink confirm block the app's global Escape
		// (data-blocks-escape), so they own it wherever focus is.
		if (e.key !== 'Escape' || !root || e.defaultPrevented) return;
		if (mode === 'preview' && !pairing) {
			e.preventDefault();
			e.stopPropagation();
			void cancelPreview();
		} else if (confirmUnlink && !unlinking) {
			e.preventDefault();
			e.stopPropagation();
			void closeUnlink();
		}
	}

	// ── Linked actions ────────────────────────────────────────────────────
	async function checkNow() {
		if (checking) return;
		checking = true;
		actionError = null;
		checkResult = '';
		try {
			const r = await api.tailgateCheck();
			checkResult = r.link.rttMs > 0 ? `Tailgate answered in ${r.link.rttMs} ms.` : 'Tailgate answered.';
		} catch (err) {
			actionError = settingsErrorFrom(err);
		} finally {
			checking = false;
			void load(true);
		}
	}

	async function setPlain(e: Event) {
		const el = e.currentTarget as HTMLInputElement;
		const want = el.checked;
		transportSaving = true;
		transportError = null;
		try {
			settings = await api.tailgateTransport(want);
			announceWarn = false;
			if (!want) announcement = 'Nymeria keeps this link encrypted.';
			else if (!settings.transport.notice) announcement = 'Plain HTTP allowed on both sides.';
			else announcement = '';
		} catch (err) {
			transportError = settingsErrorFrom(err);
			el.checked = !want;
		} finally {
			transportSaving = false;
		}
	}

	async function openUnlink() {
		confirmUnlink = true;
		actionError = null;
		await tick();
		unlinkCancelEl?.focus();
	}

	async function closeUnlink() {
		confirmUnlink = false;
		await tick();
		unlinkOpenEl?.focus();
	}

	/** Forget the link (Tailgate is told, best effort). Then the form shows. */
	async function unlink(thenPair = false) {
		if (unlinking) return;
		const name = upperName;
		const prevAddress = settings?.address ?? '';
		const wasRevoked = mode === 'revoked';
		unlinking = true;
		actionError = null;
		try {
			const r = await api.tailgateUnlink();
			settings = r;
			confirmUnlink = false;
			repairing = false;
			checkResult = '';
			transportOpen = false;
			address = prevAddress;
			announceWarn = !wasRevoked && !r.tailgateTold;
			announcement = wasRevoked
				? `Removed the link to ${name}.`
				: r.tailgateTold
				? `Unlinked from ${name}.`
				: `Unlinked here. ${name} couldn't be told: remove the link in Tailgate → Connections → Apps too.`;
			await tick();
			if (thenPair) focusBox(0);
			else addressEl?.focus();
		} catch (err) {
			actionError = settingsErrorFrom(err);
		} finally {
			unlinking = false;
		}
	}

	async function pairAgain() {
		repairing = true;
		address = settings?.address ?? address;
		code = ['', '', ''];
		formError = null;
		announcement = '';
		announceWarn = false;
		await tick();
		focusBox(0);
	}

	async function cancelRepair() {
		repairing = false;
		formError = null;
		await tick();
		headlineEl?.focus();
	}

	let headline = $derived(linkHeadline(live.state));
	let asOf = $derived(
		live.state === 'ok' ? clockHMS(new Date($secondClock).toISOString()) : clockHMS(live.lastFrameAt)
	);
	let pairedLine = $derived.by(() => {
		if (!settings?.pairedAt) return '';
		const t = Date.parse(settings.pairedAt);
		if (Number.isNaN(t)) return '';
		const when = new Intl.DateTimeFormat('en-GB', {
			day: 'numeric',
			month: 'short',
			hour: '2-digit',
			minute: '2-digit',
			hour12: false
		}).format(t);
		return `Paired ${when}${settings.pairedBy ? ` by ${settings.pairedBy}` : ''}`;
	});
	let previewPlainRefused = $derived(
		preview !== null && preview.transport.usePlain && preview.transport.encrypted
	);
	let mmss = $derived(`${Math.floor(secondsLeft / 60)}:${String(secondsLeft % 60).padStart(2, '0')}`);
</script>

<svelte:window onkeydown={onWindowKeydown} />

{#snippet errorLine(err: SettingsErrorView | null, id: string)}
	{#if err}
		<p class="tg-error" role="alert" {id}>{err.message}</p>
	{/if}
{/snippet}

{#snippet plainSwitch(prefix: string, checked: boolean, disabled: boolean, onchange: (e: Event) => void, infoOpen: boolean, toggleInfo: () => void, bindForm: boolean)}
	<div class="tg-plain">
		<label class="tg-check-row" for={`${prefix}-plain`}>
			{#if bindForm}
				<input id={`${prefix}-plain`} type="checkbox" bind:checked={usePlain} bind:this={plainEl} {disabled} />
			{:else}
				<input id={`${prefix}-plain`} type="checkbox" {checked} {disabled} {onchange} />
			{/if}
			<span>{PLAIN_LABEL}</span>
		</label>
		<button
			type="button"
			class="tg-info"
			aria-expanded={infoOpen}
			aria-controls={`${prefix}-plain-info`}
			aria-label="About plain HTTP"
			onclick={toggleInfo}>i</button
		>
	</div>
	<p class="tg-help" id={`${prefix}-plain-info`} hidden={!infoOpen}>{PLAIN_INFO}</p>
{/snippet}

<div class="tg" bind:this={root}>
	<p class="tg-announce" class:warn={announceWarn} role="status" aria-live="polite">{announcement}</p>

	{#if mode === 'loading'}
		<p class="tg-muted" aria-busy="true">Loading the Tailgate link…</p>
	{:else if mode === 'unavailable'}
		{#if loadError?.code === 'not_configured'}
			<p class="tg-muted">{loadError.message}</p>
		{:else}
			{@render errorLine(loadError, `${uid}-load-err`)}
			<div class="tg-actions">
				<button type="button" class="tg-btn" onclick={() => load()}>Try again</button>
			</div>
		{/if}
	{:else if mode === 'form'}
		<form class="tg-form" onsubmit={lookUp} novalidate>
			{#if settings && !settings.linked && settings.warning}
				<!-- Tailgate removed the link (a signed 410), so Nymeria forgot it. -->
				<p class="tg-warn" role="status">{settings.warning}</p>
			{/if}
			<p class="tg-lede">
				{#if repairing}
					Pair {upperName} again with a new code.
				{:else}
					Link Nymeria to a Tailgate phone system to see phone status beside each station and place calls.
				{/if}
			</p>
			<div class="tg-field">
				<label for={`${uid}-address`}>Address</label>
				<input
					id={`${uid}-address`}
					type="text"
					bind:value={address}
					bind:this={addressEl}
					placeholder="tg-ride.local.mesh"
					autocomplete="off"
					autocapitalize="off"
					spellcheck="false"
					inputmode="url"
					aria-invalid={formError?.field === 'address'}
					aria-describedby={formError?.field === 'address' ? `${uid}-address-err` : `${uid}-address-hint`}
					oninput={() => {
						if (formError?.field === 'address') formError = null;
					}}
				/>
				<p class="tg-help" id={`${uid}-address-hint`}>Host name or IP, with :port if it isn't 8470.</p>
				{#if formError?.field === 'address'}{@render errorLine(formError, `${uid}-address-err`)}{/if}
			</div>

			<fieldset class="tg-field tg-code" aria-describedby={formError?.field === 'code' ? `${uid}-code-err` : `${uid}-code-hint`}>
				<legend>Code</legend>
				<div class="tg-code-boxes">
					{#each CODE_LABELS as label, i (i)}
						{#if i > 0}<span class="tg-code-sep" aria-hidden="true">–</span>{/if}
						<input
							bind:this={codeEls[i]}
							class="tg-code-box"
							type="text"
							inputmode="numeric"
							pattern="[0-9]*"
							autocomplete="off"
							aria-label={label}
							aria-invalid={formError?.field === 'code'}
							placeholder="0000"
							value={code[i]}
							oninput={(e) => onCodeInput(i, e)}
							onpaste={(e) => onCodePaste(i, e)}
							onkeydown={(e) => onCodeKeydown(i, e)}
						/>
					{/each}
				</div>
				<p class="tg-help" id={`${uid}-code-hint`}>Shown in Tailgate → Connections → Apps. Paste all 12 digits into any box.</p>
				{#if formError?.field === 'code'}{@render errorLine(formError, `${uid}-code-err`)}{/if}
			</fieldset>

			{@render plainSwitch(`${uid}-form`, usePlain, lookingUp, () => {}, formInfoOpen, () => (formInfoOpen = !formInfoOpen), true)}

			{#if formError && formError.field !== 'address' && formError.field !== 'code'}
				{@render errorLine(formError, `${uid}-form-err`)}
			{/if}

			<div class="tg-actions">
				{#if repairing}
					<button type="button" class="tg-btn" onclick={cancelRepair}>Cancel</button>
				{/if}
				<button type="submit" class="tg-btn primary" disabled={lookingUp} aria-busy={lookingUp}>
					{lookingUp ? 'Looking up…' : 'Look up'}
				</button>
			</div>
		</form>
	{:else if mode === 'preview' && preview}
		<div class="tg-preview" data-blocks-escape="true">
			<p class="tg-peer">{peerLine(preview.peer)}</p>
			{#if preview.replaces}
				<p class="tg-warn">Pairing replaces the link to {preview.replaces.toUpperCase()}.</p>
			{/if}
			{#if preview.keyChanged}
				<p class="tg-warn" role="alert">{preview.keyChanged.message}</p>
			{/if}

			<div class="tg-checknum" bind:this={checkEl} tabindex="-1">
				<span class="tg-checknum-label" id={`${uid}-check-label`}>Check number</span>
				<span class="tg-checknum-value" role="img" aria-label={checkNumberAria(preview.checkNumber)}>{preview.checkNumber}</span>
			</div>
			<p class="tg-question">Does it match the number on Tailgate's screen?</p>
			<p class="tg-muted">{mayLine(preview.scopes)}</p>
			<p class="tg-lock">
				<span>{lockLine({ encrypted: preview.transport.encrypted, certPin: preview.peer.certPin })}</span>
				<button type="button" class="tg-linkbtn" onclick={() => cancelPreview('plain')} disabled={pairing}>Change</button>
			</p>
			{#if previewPlainRefused}
				<p class="tg-muted">Tailgate keeps this link encrypted.</p>
			{/if}

			{#if previewExpired}
				<p class="tg-error" role="alert">This look-up expired. Look up again with the code.</p>
			{:else}
				<p class="tg-help">Pair within {mmss}.</p>
			{/if}
			{@render errorLine(previewError, `${uid}-preview-err`)}

			<div class="tg-actions">
				<button type="button" class="tg-btn" onclick={() => cancelPreview()} disabled={pairing}>Cancel</button>
				{#if previewExpired}
					<button type="button" class="tg-btn primary" onclick={() => cancelPreview()}>Look up again</button>
				{:else}
					<button type="button" class="tg-btn primary" onclick={pair} disabled={pairing} aria-busy={pairing}>
						{pairing ? 'Pairing…' : 'Pair'}
					</button>
				{/if}
			</div>
		</div>
	{:else if mode === 'revoked' && settings}
		<div class="tg-stopped">
			<p class="tg-warn" bind:this={headlineEl} tabindex="-1">
				{settings.warning || "Tailgate doesn't know this link any more."}
			</p>
			<p class="tg-help">
				Phone status and Call buttons are off. Nothing was deleted: remove the link, or pair again with a new code.
			</p>
			{@render errorLine(actionError, `${uid}-action-err`)}
			<div class="tg-actions">
				<button type="button" class="tg-btn" onclick={() => unlink(false)} disabled={unlinking} aria-busy={unlinking}>
					{unlinking ? 'Removing…' : 'Remove'}
				</button>
				<button type="button" class="tg-btn primary" onclick={() => unlink(true)} disabled={unlinking}>Pair again</button>
			</div>
		</div>
	{:else if mode === 'stopped' && settings}
		<div class="tg-stopped">
			<p class="tg-warn" bind:this={headlineEl} tabindex="-1">
				{settings.warning || `Nymeria stopped using the link to ${upperName}.`}
			</p>
			{#if checkResult}<p class="tg-ok">{checkResult}</p>{/if}
			{@render errorLine(actionError, `${uid}-action-err`)}
			<div class="tg-actions">
				<button type="button" class="tg-btn" onclick={checkNow} disabled={checking} aria-busy={checking}>
					{checking ? 'Checking…' : 'Check now'}
				</button>
				<button type="button" class="tg-btn primary" onclick={pairAgain}>Pair again</button>
			</div>
		</div>
	{:else if mode === 'linked' && settings}
		<div class="tg-linked">
			<p class="tg-headline" bind:this={headlineEl} tabindex="-1">
				<span class="tg-dot tone-{headline.tone}" aria-hidden="true"></span>
				<strong>{headline.word}</strong>
				<span class="tg-sep" aria-hidden="true">·</span>
				<span>{upperName}</span>
				{#if live.state === 'ok' && live.rttMs > 0}
					<span class="tg-sep" aria-hidden="true">·</span>
					<span><span class="tg-num">{live.rttMs}</span> ms</span>
				{/if}
				{#if asOf}
					<span class="tg-sep" aria-hidden="true">·</span>
					<span>as of <span class="tg-num">{asOf}</span></span>
				{/if}
			</p>

			<p class="tg-lock">
				<span>{lockLine({ encrypted: live.encrypted, certPin: settings.transport.certPin })}</span>
				<button
					type="button"
					class="tg-linkbtn"
					aria-expanded={transportOpen}
					aria-controls={`${uid}-transport`}
					onclick={() => (transportOpen = !transportOpen)}>Change…</button
				>
			</p>
			<div id={`${uid}-transport`} class="tg-transport" hidden={!transportOpen}>
				{#if transportOpen}
					{@render plainSwitch(
						`${uid}-linked`,
						settings.transport.usePlain,
						transportSaving,
						setPlain,
						linkedInfoOpen,
						() => (linkedInfoOpen = !linkedInfoOpen),
						false
					)}
					{#if transportSaving}<p class="tg-help" aria-busy="true">Asking Tailgate…</p>{/if}
					{#if settings.transport.notice}<p class="tg-notice">{settings.transport.notice}</p>{/if}
					{@render errorLine(transportError, `${uid}-transport-err`)}
				{/if}
			</div>

			<p class="tg-line">{eventLine(liveEvent)}</p>
			<p class="tg-muted">{allowedLine(live.scopes.length ? live.scopes : settings.scopes)}</p>
			<p class="tg-help">
				{settings.address}{#if pairedLine}<span class="tg-sep" aria-hidden="true">{' · '}</span>{pairedLine}{/if}
			</p>
			{#if live.notice}<p class="tg-notice">{live.notice}</p>{/if}

			{#if checkResult}<p class="tg-ok">{checkResult}</p>{/if}
			{@render errorLine(actionError, `${uid}-action-err`)}

			{#if confirmUnlink}
				<div class="tg-confirm" role="group" aria-labelledby={`${uid}-unlink-q`} data-blocks-escape="true">
					<p id={`${uid}-unlink-q`}>Unlink {upperName}? Phone status goes away and Call buttons stop working.</p>
					<div class="tg-actions">
						<button type="button" class="tg-btn" bind:this={unlinkCancelEl} onclick={closeUnlink} disabled={unlinking}>Cancel</button>
						<button type="button" class="tg-btn danger" onclick={() => unlink(false)} disabled={unlinking} aria-busy={unlinking}>
							{unlinking ? 'Unlinking…' : 'Unlink'}
						</button>
					</div>
				</div>
			{:else}
				<div class="tg-actions split">
					<button type="button" class="tg-btn" onclick={checkNow} disabled={checking} aria-busy={checking}>
						{checking ? 'Checking…' : 'Check now'}
					</button>
					<button type="button" class="tg-linkbtn danger" bind:this={unlinkOpenEl} onclick={openUnlink}>Unlink…</button>
				</div>
			{/if}
		</div>
	{/if}
</div>

<style>
	.tg {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		font-size: 0.82rem;
		color: var(--color-text);
	}

	.tg p {
		margin: 0;
		line-height: 1.45;
	}

	.tg-announce:empty {
		display: none;
	}

	.tg-announce {
		color: var(--color-success);
		font-size: 0.78rem;
	}

	.tg-announce.warn {
		color: var(--color-warning);
	}

	.tg-form,
	.tg-preview,
	.tg-linked,
	.tg-stopped {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.tg-lede,
	.tg-muted,
	.tg-help,
	.tg-lock {
		color: var(--color-text-muted);
	}

	.tg-help {
		font-size: 0.72rem;
	}

	/* Fields: same look as the rest of Settings. */
	.tg-field {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
		margin: 0;
		padding: 0;
		border: none;
		min-width: 0;
	}

	.tg-field > label,
	.tg-field > legend {
		padding: 0;
		font-size: 0.72rem;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
		margin-bottom: var(--space-2xs);
	}

	.tg-field input[type='text'] {
		width: 100%;
		min-height: 32px;
		padding: 6px 10px;
		background: var(--color-primary);
		border: 1px solid var(--color-hairline);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.82rem;
		font-family: inherit;
		outline: none;
		transition: border-color var(--duration-fast);
	}

	.tg-field input[type='text']:focus-visible {
		border-color: var(--color-accent);
		box-shadow: 0 0 0 1px var(--color-accent);
	}

	.tg-field input[aria-invalid='true'] {
		border-color: var(--color-error);
	}

	.tg-code-boxes {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
	}

	.tg-field input.tg-code-box {
		width: 5.2em;
		min-height: 36px;
		text-align: center;
		font-family: monospace;
		font-size: 1rem;
		letter-spacing: 0.14em;
		font-variant-numeric: tabular-nums;
	}

	.tg-code-box::placeholder {
		color: var(--color-text-muted);
		opacity: 0.35;
	}

	.tg-code-sep {
		color: var(--color-text-muted);
	}

	.tg-plain {
		display: flex;
		align-items: flex-start;
		gap: var(--space-sm);
	}

	.tg-check-row {
		display: flex;
		align-items: flex-start;
		gap: var(--space-sm);
		flex: 1;
		cursor: pointer;
		color: var(--color-text);
		line-height: 1.4;
	}

	.tg-check-row input {
		margin: 2px 0 0;
		width: 16px;
		height: 16px;
		flex-shrink: 0;
		accent-color: var(--color-accent);
	}

	.tg-info {
		flex-shrink: 0;
		width: 22px;
		height: 22px;
		border-radius: var(--radius-full);
		border: 1px solid var(--color-text-muted);
		background: none;
		color: var(--color-text-muted);
		font: italic 700 0.72rem/1 Georgia, serif;
		cursor: pointer;
	}

	.tg-info[aria-expanded='true'] {
		color: var(--color-text);
		border-color: var(--color-text);
	}

	/* Preview: the check number is the one emphasised thing. */
	.tg-peer {
		font-weight: 600;
		letter-spacing: 0.02em;
		overflow-wrap: anywhere;
	}

	.tg-checknum {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
		padding: var(--space-sm) var(--space-md);
		background: var(--color-raised);
		border: 1px solid var(--color-hairline);
		border-radius: var(--radius-md);
		outline: none;
	}

	.tg-checknum:focus-visible {
		border-color: var(--color-accent);
	}

	.tg-checknum-label {
		font-size: 0.68rem;
		font-weight: 600;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.08em;
	}

	.tg-checknum-value {
		font-family: monospace;
		font-size: 2rem;
		font-weight: 700;
		letter-spacing: 0.12em;
		font-variant-numeric: tabular-nums;
		color: var(--color-text);
		line-height: 1.1;
	}

	.tg-question {
		font-weight: 600;
	}

	.tg-lock {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-sm);
	}

	/* Linked view. */
	.tg-headline {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs);
		font-size: 0.85rem;
		outline: none;
	}

	.tg-headline:focus-visible,
	.tg-stopped .tg-warn:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
		border-radius: var(--radius-sm);
	}

	.tg-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.tone-ok {
		background: var(--color-success);
	}
	.tone-amber {
		background: var(--color-warning);
	}
	.tone-error {
		background: var(--color-error);
	}
	.tone-muted {
		background: var(--color-text-muted);
	}

	.tg-sep {
		color: var(--color-text-muted);
	}

	.tg-num {
		font-variant-numeric: tabular-nums;
	}

	.tg-transport {
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		padding: var(--space-sm);
		background: var(--color-raised);
		border-radius: var(--radius-sm);
	}

	.tg-transport[hidden] {
		display: none;
	}

	.tg-notice {
		color: var(--color-text-muted);
		border-left: 2px solid var(--color-hairline);
		padding-left: var(--space-sm);
	}

	.tg-ok {
		color: var(--color-success);
	}

	.tg-warn {
		color: var(--color-warning);
	}

	.tg-error {
		color: var(--color-error-text);
		font-size: 0.78rem;
	}

	.tg-confirm {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		padding: var(--space-sm);
		border: 1px solid var(--color-error);
		border-radius: var(--radius-sm);
	}

	/* Buttons. */
	.tg-actions {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
		gap: var(--space-sm);
		margin-top: var(--space-xs);
	}

	.tg-actions.split {
		justify-content: space-between;
	}

	.tg-btn {
		min-height: 32px;
		padding: 6px 16px;
		background: none;
		color: var(--color-text);
		border: 1px solid rgba(255, 255, 255, 0.2);
		border-radius: var(--radius-sm);
		font-size: 0.78rem;
		font-weight: 600;
		font-family: inherit;
		cursor: pointer;
		transition: opacity var(--duration-fast), background var(--duration-fast);
	}

	.tg-btn:hover:not(:disabled) {
		background: var(--color-raised-strong);
	}

	.tg-btn.primary {
		background: var(--color-accent);
		border-color: var(--color-accent);
		color: var(--color-on-accent);
	}

	.tg-btn.primary:hover:not(:disabled) {
		opacity: 0.9;
		background: var(--color-accent);
	}

	.tg-btn.danger {
		border-color: var(--color-error);
		color: var(--color-error-text);
	}

	.tg-btn:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}

	.tg-linkbtn {
		background: none;
		border: none;
		padding: 2px 0;
		color: var(--color-info-text);
		font: inherit;
		font-size: 0.78rem;
		text-decoration: underline;
		text-underline-offset: 2px;
		cursor: pointer;
	}

	.tg-linkbtn.danger {
		color: var(--color-error-text);
	}

	.tg-linkbtn:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}

	.tg button:focus-visible,
	.tg-check-row input:focus-visible {
		outline: 2px solid var(--color-text);
		outline-offset: 2px;
	}

	/* Touch: 44 px targets. */
	@media (pointer: coarse) {
		.tg-btn,
		.tg-field input[type='text'] {
			min-height: 44px;
		}
		.tg-field input.tg-code-box {
			min-height: 44px;
			font-size: 1.1rem;
		}
		.tg-linkbtn {
			min-height: 44px;
			padding: 0 var(--space-xs);
		}
		.tg-info {
			width: 32px;
			height: 32px;
			margin: -4px 0;
		}
		.tg-check-row input {
			width: 20px;
			height: 20px;
		}
	}

	/* Narrow screens: one column, full-width actions, the code boxes share the row. */
	@media (max-width: 600px) {
		.tg-code-boxes {
			width: 100%;
		}
		.tg-field input.tg-code-box {
			flex: 1;
			width: auto;
			min-width: 0;
		}
		.tg-actions:not(.split) > .tg-btn {
			flex: 1;
		}
		.tg-checknum-value {
			font-size: 1.75rem;
		}
	}
</style>
