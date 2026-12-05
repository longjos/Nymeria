<script lang="ts" module>
	import type { NetCheckIn, NetMission, NetNote, NoteSeverity, OperatorStatus, TrafficType, StationCategory } from '#lib/types.js';
	import type { RowSection, RowMenuId } from '#lib/rosterRow.js';

	/** What a row asks its roster to do. Writes return once the request settles. */
	export interface RosterCardActions {
		/** Toggle the expanded region / an editor in it (one expanded row per roster). */
		toggle(section: RowSection): void;
		/** Open (never close) the expanded region at `section`. */
		open(section: RowSection): void;
		close(): void;
		setStatus(status: OperatorStatus): Promise<boolean>;
		/** `el` is put back to the stored value if the write fails. */
		setTraffic(traffic: TrafficType, el?: HTMLSelectElement): void;
		setCategory(category: StationCategory, el?: HTMLSelectElement): void;
		checkOut(): void;
		checkBackIn(): void;
		pin(): void;
		unpin(): void;
		showOnMap(): void;
		place(): void;
		rollCallResponded(): void;
		unassign(missionId: string): void;
		assign(missionId: string): void;
		addDevice(callsign: string): Promise<boolean>;
		removeDevice(callsign: string): void;
		message(to: string): void;
		hoverMission(id: string | null): void;
		/** A mission's name: that mission, expanded, on the Missions tab (review M21). */
		openMission(id: string): void;
	}
	export type { RowMenuId };
</script>

<script lang="ts">
	// One roster row (design review §3.2-§3.4). Collapsed: two lines, identity
	// then state + actions, in a fixed order, plus a "why" line when the row
	// needs the NCS. Expanded (one row at a time, owned by the roster): details,
	// missions, notes, traffic / category / devices as labelled controls. The
	// decisions live in lib/rosterRow.ts; this file is markup and focus.
	//
	// Keyboard: the identity button expands (Up/Down move between rows); the
	// state line is a toolbar with one tab stop (Left/Right between the status
	// pill, Responded while a roll call awaits or was missed, Call, Note and
	// ⋯); the why line's Show on map is the third stop.
	import { tick, type Snippet } from 'svelte';
	import PhoneChip from './tailgate/PhoneChip.svelte';
	import CallButton from './tailgate/CallButton.svelte';
	import WxTierGlyph from './WxTierGlyph.svelte';
	import MissionPicker from './MissionPicker.svelte';
	import StatusPill from './StatusPill.svelte';
	import RosterIcon from './RosterIcon.svelte';
	import type { PhoneChipView } from '#lib/tailgate/chip.js';
	import type { MessageFallback } from '#lib/tailgate/fallback.js';
	import { menuNav, topLayer } from '#lib/popover.js';
	import { timeAgo } from '#lib/utils.js';
	import { severityMeta } from '#lib/stores/commandpalette.js';
	import { stationCategoryMeta } from '#lib/stationCategoryMeta.js';
	import { ageShort, staleLevel } from '#lib/staleness.js';
	import {
		ROSTER_STATUSES, TRAFFIC_TYPES, STALE_META, cssVar, statusColor, statusLabel, statusTextColor,
		trafficMeta, trafficLabel, trafficColor, stationIdentity, noteSeverityTextVar, noteCategoryName
	} from '#lib/rosterMeta.js';
	import {
		rowEdge, rowWhy, splitRollCall, missionLine, rowMenuItems, phoneRoleRedundant, placeMenu, categoryTag,
		sourceLine, rovingIndex
	} from '#lib/rosterRow.js';

	let {
		ci,
		now,
		netId,
		leadTactical = false,
		canOperate = false,
		phone = null,
		phoneHolder = null,
		phoneFallback = null,
		missions = [],
		sagLeg = null,
		assignable = [],
		missionStationCount,
		notes = [],
		pinned = false,
		inWarning = false,
		awaiting = false,
		busy = false,
		highlighted = false,
		missionHighlighted = false,
		hoveredMissionId = null,
		section = null,
		canCheckBackIn = false,
		checkedOutText = 'Checked out',
		actions,
		noteComposer
	}: {
		ci: NetCheckIn;
		/** ageClock: ages and the edge follow the tick. */
		now: number;
		netId: string;
		/** Bike-ride net: the tactical call leads the row. */
		leadTactical?: boolean;
		canOperate?: boolean;
		phone?: PhoneChipView | null;
		/** "Phone: <holder>" when the phone's holder is not this operator. */
		phoneHolder?: string | null;
		phoneFallback?: MessageFallback | null;
		/** This station's missions (resolved, in assignment order). */
		missions?: NetMission[];
		/** Bike-ride net: "On SAG request 1" while this vehicle is on an active
		 *  SAG leg (stationPicker sagLegLabels, review M26), so the row says what
		 *  the vehicle is actually doing, not only its mission. */
		sagLeg?: string | null;
		/** Missions the picker offers (not complete). */
		assignable?: NetMission[];
		/** Stations on a mission, for the picker's "Needs a station". */
		missionStationCount?: (missionId: string) => number;
		/** Latest first. */
		notes?: NetNote[];
		pinned?: boolean;
		inWarning?: boolean;
		/** The open roll call is still waiting on this station (lib/rollCall.ts): amber, never red. */
		awaiting?: boolean;
		busy?: boolean;
		highlighted?: boolean;
		missionHighlighted?: boolean;
		hoveredMissionId?: string | null;
		/** Null when collapsed; otherwise what the expanded region shows. */
		section?: RowSection | null;
		canCheckBackIn?: boolean;
		checkedOutText?: string;
		actions: RosterCardActions;
		/** The roster's note composer, rendered in place when section is 'note'. */
		noteComposer?: Snippet;
	} = $props();

	const released = $derived(ci.status === 'released');
	const id = $derived(stationIdentity(ci, leadTactical));
	const edge = $derived(rowEdge(ci, now, inWarning, awaiting));
	// The roll call never costs a line: an awaited row gets a line-1 tag, a
	// missed one keeps its words on the why line, and Responded sits on line
	// 2 either way (about 60 px awaited, 80 px with a why line).
	const split = $derived(splitRollCall(rowWhy(ci, now, inWarning, awaiting), ci.missedRollCalls));
	const why = $derived(split.why);
	const rcTag = $derived(split.tag);
	const responded = $derived(split.responded);
	const missionText = $derived(missionLine(ci.missionIds ?? [], new Map(missions.map((m) => [m.id, m]))));
	const level = $derived(staleLevel(ci.lastHeard, now));
	const age = $derived(ageShort(ci.lastHeard, now));
	const tag = $derived(categoryTag(ci.category));
	const traffic = $derived(ci.traffic && ci.traffic !== 'none' ? trafficMeta(ci.traffic) : null);
	const hasPos = $derived(ci.lat != null && ci.lon != null);
	const expanded = $derived(section !== null);
	const regionId = $derived(`rr-x-${ci.id}`);
	const menuItems = $derived(rowMenuItems(ci, { pinned }));
	const phoneShowRole = $derived(phone ? !phoneRoleRedundant(phone.roleName, ci.tacticalCall) : true);
	/** The radio fallback names a tracked device, so it carries its callsign as text. */
	const fallbackOther = $derived(!!phoneFallback && phoneFallback.to !== ci.callsign.toUpperCase());
	/** Labelled buttons (Call, a named fallback) need a phone row's full-width action line;
	    Note and More alone stay at the end of the pill line. */
	const actionsWide = $derived(!!(phone && netId) || fallbackOther);
	/** "KD4VVC-9, SAG 1" for labels. */
	const name = $derived(ci.tacticalCall ? `${ci.callsign} (${ci.tacticalCall})` : ci.callsign);

	let rowEl = $state<HTMLDivElement>();
	let moreEl = $state<HTMLButtonElement>();
	let trafficSel = $state<HTMLSelectElement>();
	let categorySel = $state<HTMLSelectElement>();

	// ---- ⋯ popover menu (the status menu is StatusPill's own) ------------
	let menu = $state<'more' | null>(null);
	let menuEl = $state<HTMLDivElement | null>(null);
	let menuPos = $state<{ top: number; left: number } | null>(null);

	async function openMenu(which: 'more', e: MouseEvent) {
		e.stopPropagation();
		if (menu === which) {
			closeMenu(false);
			return;
		}
		menu = which;
		menuPos = null;
		await tick();
		if (!moreEl || !menuEl) return;
		const m = menuEl.getBoundingClientRect();
		const p = placeMenu(moreEl.getBoundingClientRect(), { width: m.width, height: m.height }, { width: window.innerWidth, height: window.innerHeight }, 'right');
		menuPos = { top: p.top, left: p.left };
	}

	function closeMenu(refocus: boolean) {
		menu = null;
		if (refocus) moreEl?.focus();
	}

	$effect(() => {
		if (!menu) return;
		const trigger = moreEl;
		const onDown = (e: PointerEvent) => {
			const t = e.target as Node;
			if (menuEl?.contains(t) || trigger?.contains(t)) return;
			closeMenu(false);
		};
		const onKey = (e: KeyboardEvent) => {
			if (e.key === 'Escape') {
				e.preventDefault();
				e.stopPropagation();
				closeMenu(true);
			}
		};
		const onMove = (e: Event) => {
			if (menuEl && e.target instanceof Node && menuEl.contains(e.target)) return;
			closeMenu(false);
		};
		window.addEventListener('pointerdown', onDown, true);
		window.addEventListener('keydown', onKey, true);
		window.addEventListener('scroll', onMove, true);
		window.addEventListener('resize', onMove);
		return () => {
			window.removeEventListener('pointerdown', onDown, true);
			window.removeEventListener('keydown', onKey, true);
			window.removeEventListener('scroll', onMove, true);
			window.removeEventListener('resize', onMove);
		};
	});

	// ---- Status: pill + menu (StatusPill) ----
	// After a successful change the panel keeps the NCS's place: the row may
	// move to another section (and remount), so NetControlPanel focuses the
	// new row's pill, scrolls it into view and flashes it once the status
	// lands. A failed change leaves focus on the pill (StatusPill).
	const chooseStatus = (st: OperatorStatus) => actions.setStatus(st);

	// ---- ⋯ menu ----
	async function chooseMore(item: RowMenuId) {
		switch (item) {
			case 'assign':
				closeMenu(false);
				actions.open('assign');
				return;
			case 'devices':
				closeMenu(false);
				actions.open('devices');
				return;
			case 'traffic':
			case 'category':
				closeMenu(false);
				actions.open('details');
				await tick();
				(item === 'traffic' ? trafficSel : categorySel)?.focus();
				return;
			case 'pin':
				closeMenu(true);
				if (pinned) actions.unpin();
				else actions.pin();
				return;
			case 'map':
				closeMenu(true);
				actions.showOnMap();
				return;
			case 'place':
				closeMenu(false);
				actions.place();
				return;
			case 'checkout':
				closeMenu(true);
				actions.checkOut();
				return;
		}
	}

	// ---- Row expansion ----
	/** A click on the row's empty space expands it; controls keep their own clicks. */
	function onRowClick(e: MouseEvent) {
		const t = e.target as HTMLElement;
		if (t.closest('button, a, input, select, textarea, label, [role="menu"], .rr-region')) return;
		if (window.getSelection()?.toString()) return;
		actions.toggle('details');
	}

	/** Up/Down on a row's identity button moves to the next / previous row. */
	function onIdKeydown(e: KeyboardEvent) {
		if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
		const list = rowEl?.closest('.roster');
		if (!list) return;
		const ids = Array.from(list.querySelectorAll<HTMLButtonElement>('.rr-id'));
		const i = ids.indexOf(e.currentTarget as HTMLButtonElement);
		const next = ids[i + (e.key === 'ArrowDown' ? 1 : -1)];
		if (!next) return;
		e.preventDefault();
		next.focus();
		next.closest('.operator-card')?.scrollIntoView({ block: 'nearest' });
	}

	/** Escape inside an open row (no editor or menu open) folds the row and
	 *  returns focus to its identity button, instead of reaching the side
	 *  panel's Escape (which would close Net Control). Editors and menus
	 *  stop their own Escape first. */
	function onRowKeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !expanded || menu) return;
		e.stopPropagation();
		actions.close();
		rowEl?.querySelector<HTMLElement>('.rr-id')?.focus();
	}

	/** The state line is a toolbar: one tab stop, Left/Right / Home / End inside.
	 *  The status menu renders beside its pill (StatusPill), so menu items are
	 *  not toolbar items: menuNav owns their tabindex and arrow keys. */
	function roving(node: HTMLElement) {
		let current = 0;
		const items = () => Array.from(node.querySelectorAll<HTMLElement>('button:not([role^="menuitem"])'));
		function apply() {
			const list = items();
			if (current >= list.length) current = 0;
			list.forEach((b, i) => {
				const want = i === current ? 0 : -1;
				if (b.tabIndex !== want) b.tabIndex = want;
			});
		}
		function onFocusin(e: FocusEvent) {
			const i = items().indexOf(e.target as HTMLElement);
			if (i >= 0 && i !== current) {
				current = i;
				apply();
			}
		}
		function onKeydown(e: KeyboardEvent) {
			const list = items();
			const i = list.indexOf(document.activeElement as HTMLElement);
			if (i < 0) return;
			const n = rovingIndex(e.key, i, list.length);
			if (n === null) return;
			e.preventDefault();
			current = n;
			apply();
			list[n].focus();
		}
		const mo = new MutationObserver(apply);
		mo.observe(node, { childList: true, subtree: true });
		node.addEventListener('focusin', onFocusin);
		node.addEventListener('keydown', onKeydown);
		apply();
		return {
			destroy() {
				mo.disconnect();
				node.removeEventListener('focusin', onFocusin);
				node.removeEventListener('keydown', onKeydown);
			}
		};
	}

	// ---- In-row editors: focus goes into an editor when it opens and back to
	// the button that opened it when it folds (Escape, Save, a pick). ----
	let lastSection: RowSection | null = null;
	$effect(() => {
		const cur = section;
		const prev = lastSection;
		lastSection = cur;
		if (cur === prev || !rowEl) return;
		void tick().then(() => {
			if (!rowEl) return;
			if (cur === 'assign' || cur === 'devices') {
				const ed = rowEl.querySelector<HTMLElement>('.rr-x-editor');
				const target = ed?.querySelector<HTMLElement>('input, button[tabindex="0"], [tabindex="-1"]');
				target?.focus();
			} else if (cur === 'details' && (prev === 'assign' || prev === 'devices' || prev === 'note')) {
				// Only when focus was lost with the editor (not if the operator moved on).
				const active = document.activeElement;
				if (!active || active === document.body) {
					rowEl.querySelector<HTMLElement>(`[data-editor="${prev}"]`)?.focus();
				}
			}
		});
	});

	// ---- Devices editor ----
	let deviceInput = $state('');
	async function addDevice() {
		const v = deviceInput.trim().toUpperCase();
		if (!v) return;
		if (await actions.addDevice(v)) deviceInput = '';
	}

	function severityTone(sev: string | undefined): string {
		return cssVar(noteSeverityTextVar(sev));
	}
</script>

{#if released}
	<!-- Checked out: one line, the way back in the default style (review F12). -->
	<div
		class="operator-card rr rr--out"
		data-callsign={ci.callsign}
		data-id={ci.id}
		aria-busy={busy}
		class:busy
		class:highlighted
		style="--edge: {cssVar(edge.colorVar)}"
	>
		<div class="rr-line rr-line--out">
			<span class="rr-ident">
				<span class="rr-primary" class:mono={id.primaryIsCallsign}>{id.primary}</span>
				{#if id.secondary}<span class="rr-secondary" class:mono={!id.primaryIsCallsign}>{id.secondary}</span>{/if}
			</span>
			<span class="rr-out-when">{checkedOutText}</span>
			{#if canOperate && canCheckBackIn}
				<button class="btn" aria-label="Check {ci.callsign} back in" aria-disabled={busy} onclick={actions.checkBackIn}>
					{busy ? 'Checking in…' : 'Check back in'}
				</button>
			{/if}
		</div>
	</div>
{:else}
	<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
	<div
		bind:this={rowEl}
		class="operator-card rr"
		class:rr--alert={edge.tone === 'alert'}
		class:rr--tint={edge.tint}
		class:rr--open={expanded}
		class:busy
		class:highlighted
		class:mission-highlighted={missionHighlighted}
		data-callsign={ci.callsign}
		data-id={ci.id}
		aria-busy={busy}
		style="--edge: {cssVar(edge.colorVar)}"
		onclick={onRowClick}
		onkeydown={onRowKeydown}
	>
		<!-- Line 1: identity · alert glyphs · age -->
		<div class="rr-line rr-line1">
			<button
				class="rr-id"
				aria-expanded={expanded}
				aria-controls={regionId}
				aria-label="{name}, {statusLabel(ci.status)}{age ? `, heard ${age}` : ''}. {expanded ? 'Hide' : 'Show'} details"
				onclick={() => actions.toggle('details')}
				onkeydown={onIdKeydown}
			>
				<span class="rr-primary" class:mono={id.primaryIsCallsign}>{id.primary}</span>
				{#if id.secondary}<span class="rr-secondary" class:mono={!id.primaryIsCallsign}>{id.secondary}</span>{/if}
			</button>
			{#if inWarning}
				<WxTierGlyph tier="warning" size={12} title="Inside an active NWS warning" />
			{/if}
			{#if ci.source === 'aprs' && hasPos}
				<span class="rr-glyph" title="APRS position" aria-label="APRS position" role="img"><RosterIcon name="mapPin" size={12} /></span>
			{/if}
			{#if rcTag}
				<span class="rr-rc" role="img" aria-label={rcTag.label} title={rcTag.label}><RosterIcon name="warning" size={12} /><span aria-hidden="true">{rcTag.text}</span></span>
			{/if}
			<span class="rr-age" style="color: {cssVar(STALE_META[level].textVar)}" title="Last heard {timeAgo(ci.lastHeard)}">{age}</span>
		</div>

		<!-- Line 2: status pill · traffic · category · phone · mission | actions.
		     One toolbar, one tab stop: Left / Right move between its buttons. -->
		{#if canOperate}
		<div class="rr-line rr-line2" role="toolbar" aria-label="Status and actions for {ci.callsign}" use:roving>
			{@render line2()}
		</div>
		{:else}
		<div class="rr-line rr-line2">
			{@render line2()}
		</div>
		{/if}
		{#snippet line2()}
			<div class="rr-state">
				<StatusPill
					value={ci.status}
					options={ROSTER_STATUSES}
					label={statusLabel}
					dotColor={statusColor}
					wordColor={statusTextColor}
					interactive={canOperate}
					{busy}
					ariaLabel="Status: {statusLabel(ci.status)}. Change status for {ci.callsign}"
					menuLabel="Status for {ci.callsign}"
					onChoose={chooseStatus}
				/>
				{#if traffic}
					<span class="rr-traffic rr-traffic--{ci.traffic}">{traffic.label}</span>
				{/if}
				{#if tag}
					<span class="rr-tag" title={tag.label}>{tag.short}</span>
				{/if}
				{#if phone}
					<PhoneChip chip={phone} size="sm" showRole={phoneShowRole} />
				{/if}
				{#if sagLeg}
					<span class="rr-sag">{sagLeg}</span>
				{/if}
				{#if missionText}
					<!-- Opens the first mission on the Missions tab (M21); the
					     expanded row lists every one. Observers too: it only navigates. -->
					<!-- The slot takes line 2's free space; the link is only as wide
					     as its text, so blank space still expands the row. -->
					<span class="rr-mission">
						<button
							class="rr-mission-link"
							title={missions.map((m) => m.title).join(' · ')}
							aria-label="Mission: {missionText.title}{missionText.more > 0 ? ` and ${missionText.more} more` : ''}. Open in Missions"
							onclick={() => actions.openMission(missionText.id)}
						>
							<span class="rr-mission-title">{missionText.title}</span>
							{#if missionText.more > 0}<span class="rr-more">+{missionText.more}</span>{/if}
						</button>
					</span>
				{/if}
			</div>
			{#if canOperate}
				<div class="rr-actions" class:rr-actions--wide={actionsWide}>
					{#if responded}
						<button
							class="btn rr-responded"
							aria-label={responded === 'awaiting' ? `${ci.callsign} answered the roll call` : `Mark ${ci.callsign} as responded to roll call, clearing missed roll calls`}
							aria-disabled={busy}
							onclick={actions.rollCallResponded}
						>Responded</button>
					{/if}
					<CallButton chip={phone} {netId} variant="row" />
					{#if phoneFallback}
						<!-- Phone DOWN / No phone (#134): the radio side, next to Call. -->
						<!-- The target shows when it is a tracked device, not this row's own call. -->
						<button class="btn" class:btn-icon={!fallbackOther} aria-label={phoneFallback.label} title={phoneFallback.label} onclick={() => actions.message(phoneFallback.to)}>
							<RosterIcon name="message" />
							{#if fallbackOther}<span class="mono">{phoneFallback.to}</span>{/if}
						</button>
					{/if}
					<button
						class="btn btn-icon rr-note"
						class:open={section === 'note'}
						aria-expanded={section === 'note'}
						aria-label={notes.length ? `Add a note for ${ci.callsign} (${notes.length} note${notes.length === 1 ? '' : 's'})` : `Add a note for ${ci.callsign}`}
						title="Add note"
						onclick={() => actions.toggle('note')}
					>
						<RosterIcon name="note" size={14} />
						{#if notes.length}<span class="rr-note-dot" aria-hidden="true"></span>{/if}
					</button>
					<button
						bind:this={moreEl}
						class="btn btn-icon"
						class:open={menu === 'more'}
						aria-haspopup="menu"
						aria-expanded={menu === 'more'}
						aria-label="More actions for {ci.callsign}"
						title="More actions"
						onclick={(e) => void openMenu('more', e)}
					>
						<RosterIcon name="more" />
					</button>
				</div>
			{/if}
		{/snippet}

		<!-- Line 3, only when the row needs the NCS: why, and Show on map when that resolves it.
		     Responded lives on line 2. -->
		{#if why}
			<div class="rr-line rr-why rr-why--{why.tone}">
				<RosterIcon name="warning" size={14} />
				<span class="rr-why-text">{#each why.segments as seg, i (i)}{#if i > 0}{" · "}{/if}<span class="rr-why-seg rr-why-seg--{seg.tone}">{seg.text}</span>{/each}</span>
				{#if why.action === 'map'}
					<button class="btn" aria-label="Show {ci.callsign} on the map" onclick={actions.showOnMap}>Show on map</button>
				{/if}
			</div>
		{/if}

		{#if expanded}
			<div class="rr-region" id={regionId} role="region" aria-label="Details for {ci.callsign}">
				<!-- Who and where -->
				{#if ci.operatorName || ci.location || phoneHolder}
					<div class="rr-x-row">
						<span class="rr-x-text">{[ci.operatorName, ci.location].filter(Boolean).join(' · ')}</span>
						{#if phoneHolder}<span class="rr-x-meta">Phone: {phoneHolder}</span>{/if}
					</div>
				{/if}
				<div class="rr-x-row">
					<span class="rr-x-meta">{sourceLine(ci)}</span>
					<span class="rr-x-btns">
						{#if hasPos}
							<button class="btn btn-quiet" onclick={actions.showOnMap}><RosterIcon name="mapPin" size={14} />Show on map</button>
						{/if}
						{#if canOperate && (ci.source === 'voice' || !hasPos)}
							<button class="btn btn-quiet" onclick={actions.place}><RosterIcon name="target" size={14} />{hasPos ? 'Move on map' : 'Set position on map'}</button>
						{/if}
					</span>
				</div>

				<!-- Missions -->
				<div class="rr-x-head">
					<span class="rr-x-label">Missions</span>
					{#if canOperate}
						<button class="btn btn-quiet" data-editor="assign" aria-expanded={section === 'assign'} onclick={() => actions.toggle('assign')}><RosterIcon name="plus" size={14} />Assign mission</button>
					{/if}
				</div>
				{#if missions.length}
					<ul class="rr-x-list">
						{#each missions as m (m.id)}
							<li
								class="rr-x-mission"
								class:hovered={hoveredMissionId === m.id}
								onmouseenter={() => actions.hoverMission(m.id)}
								onmouseleave={() => actions.hoverMission(null)}
							>
								<span class="rr-dot" style="--dot: {trafficColor(m.priority)}" aria-hidden="true"></span>
								<button class="rr-x-text rr-x-goto" aria-label="{m.title}: open in Missions" title="Open in Missions" onclick={() => actions.openMission(m.id)}>{m.title}</button>
								{#if canOperate}
									<button class="btn" aria-label="Unassign {ci.callsign} from {m.title}" aria-disabled={busy} onclick={() => actions.unassign(m.id)}>Unassign</button>
								{/if}
							</li>
						{/each}
					</ul>
				{:else if section !== 'assign'}
					<p class="rr-x-empty">No missions</p>
				{/if}
				{#if section === 'assign'}
					<div class="rr-x-editor">
						<MissionPicker
							missions={assignable}
							stationCount={missionStationCount}
							excludeIds={ci.missionIds ?? []}
							ariaLabel="Assign mission to {ci.callsign}"
							onSelect={(mm) => actions.assign(mm.id)}
							onClose={() => actions.open('details')}
						/>
					</div>
				{/if}

				<!-- Notes -->
				<div class="rr-x-head">
					<span class="rr-x-label">Notes{notes.length ? ` (${notes.length})` : ''}</span>
					{#if canOperate}
						<button class="btn btn-quiet" data-editor="note" aria-expanded={section === 'note'} onclick={() => actions.toggle('note')}><RosterIcon name="note" size={14} />Add note</button>
					{/if}
				</div>
				{#if section === 'note' && noteComposer}
					<div class="rr-x-editor">{@render noteComposer()}</div>
				{/if}
				{#if notes.length}
					<ul class="rr-x-list">
						{#each notes as n (n.id)}
							<li class="rr-x-note">
								<span class="rr-x-note-meta">
									<span class="rr-tag">{noteCategoryName(n.category)}</span>
									{#if n.severity && n.severity !== 'info'}
										<span class="rr-tag" style="color: {severityTone(n.severity)}">{severityMeta[n.severity as NoteSeverity]?.label ?? n.severity}</span>
									{/if}
									<span>{n.authorName}</span>
									<span>· {timeAgo(n.createdAt)}</span>
								</span>
								<span class="rr-x-note-text">{n.content}</span>
							</li>
						{/each}
					</ul>
				{:else if section !== 'note'}
					<p class="rr-x-empty">No notes</p>
				{/if}

				<!-- Traffic, category, devices -->
				<div class="rr-x-fields">
					{#if canOperate}
						<label class="rr-x-field">
							<span class="rr-x-label">Traffic</span>
							<select
								bind:this={trafficSel}
								class="rr-select"
								value={ci.traffic || 'none'}
								aria-disabled={busy}
								onchange={(e) => actions.setTraffic(e.currentTarget.value as TrafficType, e.currentTarget)}
							>
								{#each TRAFFIC_TYPES as tt (tt)}
									<option value={tt}>{tt === 'none' ? 'No traffic' : trafficLabel(tt)}</option>
								{/each}
							</select>
						</label>
						<label class="rr-x-field">
							<span class="rr-x-label">Category</span>
							<select
								bind:this={categorySel}
								class="rr-select"
								value={ci.category || 'general'}
								aria-disabled={busy}
								onchange={(e) => actions.setCategory(e.currentTarget.value as StationCategory, e.currentTarget)}
							>
								{#each Object.entries(stationCategoryMeta) as [key, meta] (key)}
									<option value={key}>{meta.label}</option>
								{/each}
							</select>
						</label>
					{:else}
						<span class="rr-x-field"><span class="rr-x-label">Traffic</span><span class="rr-x-text">{ci.traffic && ci.traffic !== 'none' ? trafficLabel(ci.traffic) : 'No traffic'}</span></span>
						<span class="rr-x-field"><span class="rr-x-label">Category</span><span class="rr-x-text">{stationCategoryMeta[ci.category]?.label ?? 'General'}</span></span>
					{/if}
					<span class="rr-x-field">
						<span class="rr-x-label">Devices</span>
						<span class="rr-x-text">{ci.trackedStations?.length ?? 0}</span>
						<button class="btn btn-quiet" data-editor="devices" aria-expanded={section === 'devices'} aria-label="{canOperate ? 'Edit' : 'Show'} tracked devices for {ci.callsign}" onclick={() => actions.toggle('devices')}>{canOperate ? 'Edit' : 'Show'}</button>
					</span>
				</div>
				{#if section === 'devices'}
					<div class="rr-x-editor rr-devices">
						{#each ci.trackedStations ?? [] as dev (dev.callsign)}
							<span class="rr-device">
								<span class="mono">{dev.callsign}</span>
								<span class="rr-x-meta">{dev.autoLinked ? 'SSID' : 'manual'}</span>
								{#if canOperate}
									<button class="btn btn-icon btn-sm" aria-label="Stop tracking {dev.callsign}" title="Stop tracking" aria-disabled={busy} onclick={() => actions.removeDevice(dev.callsign)}><RosterIcon name="close" size={12} /></button>
								{/if}
							</span>
						{:else}
							<span class="rr-x-meta">No tracked devices</span>
						{/each}
						{#if canOperate}
							<span class="rr-device-add">
								<input
									type="text"
									class="rr-input"
									bind:value={deviceInput}
									aria-label="Callsign of a device to track for {ci.callsign}"
									placeholder="Callsign"
									onkeydown={(e) => { if (e.key === 'Enter') void addDevice(); if (e.key === 'Escape') { e.stopPropagation(); actions.open('details'); } }}
								/>
								<button class="btn" onclick={addDevice} disabled={!deviceInput.trim()} aria-disabled={busy}>Track</button>
							</span>
						{/if}
					</div>
				{/if}
			</div>
		{/if}

		{#if menu === 'more'}
			<div
				class="rr-menu"
				role="menu"
				aria-label="More actions for {ci.callsign}"
				bind:this={menuEl}
				style={menuPos ? `top:${menuPos.top}px; left:${menuPos.left}px` : 'top:0; left:0; opacity:0'}
				use:topLayer
				use:menuNav={{ onLeave: () => closeMenu(false), trigger: () => moreEl }}
			>
				{#each menuItems as item (item.id)}
					{#if item.separatorBefore}<div class="rr-menu-sep" role="separator"></div>{/if}
					<button
						role="menuitem"
						class="rr-menu-item"
						class:danger={item.danger}
						disabled={busy && (item.id === 'pin' || item.id === 'checkout')}
						onclick={() => void chooseMore(item.id)}
					>{item.label}</button>
				{/each}
			</div>
		{/if}
	</div>
{/if}

<style>
	/* ---- Row ------------------------------------------------------------- */
	.rr {
		position: relative;
		/* Clear the sticky command bar and section header when a row is scrolled into view. */
		scroll-margin-top: calc(var(--roster-cmd-height, 0px) + var(--roster-group-height, 0px) + var(--space-sm));
		padding: var(--space-xs) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		transition: background var(--duration-fast);
	}

	/* The status edge: full row height, expanded region included (review F28). */
	.rr::before {
		content: '';
		position: absolute;
		inset: 0 auto 0 0;
		width: var(--roster-edge-w);
		background: var(--edge);
	}

	.rr--tint {
		background: var(--traffic-emergency-soft);
	}

	.rr--open {
		background: var(--color-raised);
	}

	.rr--tint.rr--open {
		background: var(--traffic-emergency-soft);
	}

	.rr.highlighted {
		animation: rr-flash 2s ease-out;
	}

	@keyframes rr-flash {
		0% { background: var(--color-raised-hover); box-shadow: inset 0 0 0 1px var(--color-text); }
		100% { box-shadow: inset 0 0 0 1px transparent; }
	}

	.rr.mission-highlighted {
		background: var(--status-working-soft);
	}

	.rr.busy::before {
		animation: rr-busy 1s ease-in-out infinite;
	}

	@keyframes rr-busy {
		50% { opacity: 0.35; }
	}

	.rr-line {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-width: 0;
	}

	.mono {
		font-family: monospace;
	}

	/* ---- Line 1: identity ------------------------------------------------ */
	.rr-line1 {
		min-height: 20px;
	}

	.rr-id {
		display: inline-flex;
		align-items: baseline;
		gap: var(--space-sm);
		min-width: 0;
		max-width: 100%;
		padding: 0;
		margin: 0;
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		line-height: 1.25;
		text-align: left;
		cursor: pointer;
	}

	.rr-id:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
	}

	.rr-ident {
		display: inline-flex;
		align-items: baseline;
		gap: var(--space-sm);
		min-width: 0;
	}

	.rr-primary {
		font-size: var(--roster-t-call);
		font-weight: 700;
		white-space: nowrap;
	}

	.rr-secondary {
		font-size: var(--roster-t-body);
		font-weight: 600;
		color: var(--color-text);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		min-width: 0;
	}

	.rr-secondary.mono {
		color: var(--color-text-muted);
		font-weight: 400;
	}

	.rr-glyph {
		display: inline-flex;
		color: var(--color-text-muted);
	}

	.rr-age {
		margin-left: auto;
		flex-shrink: 0;
		font-size: var(--roster-t-meta);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	/* ---- Line 2: state + actions ----------------------------------------- */
	.rr-line2 {
		align-items: center;
		min-height: var(--control-h-row);
	}

	.rr-state {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-xs) var(--space-sm);
	}

	.rr-dot {
		width: 8px;
		height: 8px;
		border-radius: var(--radius-full);
		background: var(--dot);
		flex-shrink: 0;
	}

	/* The status pill and its menu live in StatusPill.svelte. */

	.rr-traffic {
		display: inline-flex;
		align-items: center;
		line-height: 1.5;
		padding: 0 var(--space-sm);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		font-size: var(--roster-t-meta);
		font-weight: 600;
		white-space: nowrap;
		flex-shrink: 0;
		color: var(--traffic-routine-text);
	}

	.rr-traffic--priority {
		border-color: var(--traffic-priority);
		color: var(--traffic-priority-text);
	}

	.rr-traffic--welfare {
		border-color: var(--traffic-welfare-text);
		color: var(--traffic-welfare-text);
	}

	.rr-traffic--emergency {
		border-color: var(--traffic-emergency);
		color: var(--traffic-emergency-text);
		background: var(--traffic-emergency-soft);
	}

	.rr-tag {
		display: inline-flex;
		align-items: center;
		padding: 0 var(--space-xs);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: var(--roster-t-tag);
		font-weight: 600;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
		line-height: 1.5;
		white-space: nowrap;
		flex-shrink: 0;
	}

	/* The mission text is a link to it on the Missions tab (M21): text until
	   hovered or focused, so line 2 still reads as state. */
	.rr-mission {
		flex: 1 1 6rem;
		min-width: 6rem;
		display: flex;
		align-items: center;
	}

	.rr-mission-link {
		flex: 0 1 auto;
		max-width: 100%;
		min-width: 0;
		position: relative;
		display: inline-flex;
		align-items: baseline;
		gap: var(--space-xs);
		font-size: var(--roster-t-body);
		color: var(--color-text);
		padding: 0;
		border: none;
		background: none;
		font-family: inherit;
		line-height: inherit;
		text-align: left;
		cursor: pointer;
		border-radius: var(--radius-sm);
	}

	.rr-mission-link:hover .rr-mission-title,
	.rr-mission-link:focus-visible .rr-mission-title,
	.rr-x-goto:hover,
	.rr-x-goto:focus-visible {
		text-decoration: underline;
		text-underline-offset: var(--link-underline-offset);
	}

	.rr-mission-link:focus-visible,
	.rr-x-goto:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
	}

	/* A mission's name in the expanded list: the same link. */
	.rr-x-goto {
		min-height: var(--control-h-row);
		padding: 0;
		border: none;
		background: none;
		font: inherit;
		text-align: left;
		cursor: pointer;
		border-radius: var(--radius-sm);
	}

	.rr-mission-title {
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
		min-width: 0;
	}

	.rr-sag {
		flex-shrink: 0;
		white-space: nowrap;
		font-size: var(--roster-t-body);
		font-weight: 600;
		color: var(--color-text);
	}

	.rr-more {
		flex-shrink: 0;
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.rr-actions {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		align-self: flex-start;
	}

	/* ---- Buttons: default, quiet, icon (review §3.5) ---------------------- */
	.btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-xs);
		height: var(--control-h-row);
		padding: 0 var(--space-sm);
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
		font-weight: 600;
		white-space: nowrap;
		cursor: pointer;
		flex-shrink: 0;
	}

	.btn:hover:not([aria-disabled='true']):not(:disabled) {
		background: var(--color-raised-strong);
	}

	.btn.open,
	.btn[aria-expanded='true'] {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
	}

	.btn-icon {
		width: var(--control-h-row);
		padding: 0;
		position: relative;
	}

	.btn-sm {
		width: 24px;
		height: 24px;
	}

	.btn-quiet {
		border-color: transparent;
		color: var(--color-text-muted);
	}

	.btn-quiet:hover:not([aria-disabled='true']) {
		color: var(--color-text);
	}

	.btn[aria-disabled='true'],
	.btn:disabled {
		opacity: 0.55;
		cursor: default;
	}

	/* "This station has notes": a dot on the Note button's corner, ringed so
	   it reads clear of the icon. */
	.rr-note-dot {
		position: absolute;
		top: calc(-1 * var(--space-2xs));
		right: calc(-1 * var(--space-2xs));
		width: 8px;
		height: 8px;
		border-radius: var(--radius-full);
		background: var(--color-text);
		box-shadow: 0 0 0 2px var(--color-bg);
	}

	.btn:focus-visible,
	.rr-select:focus-visible,
	.rr-input:focus-visible,
	.rr-menu-item:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	/* ---- Line 3: why ---------------------------------------------------- */
	/* Tight line box: a text-only why line adds 19 px, so an attention row
	   stays at or under 80 px on a fine pointer. */
	.rr-why {
		font-size: var(--roster-t-meta);
		font-weight: 600;
		line-height: 1.25;
	}

	.rr-why--alert {
		color: var(--color-error-text);
	}

	.rr-why--caution {
		color: var(--color-warning);
	}

	.rr-why-text {
		flex: 1;
		min-width: 0;
	}

	/* Each reason keeps its own colour: the roll-call wait is amber even on
	   a red (Missing / emergency / overdue) row. */
	.rr-why-seg--alert {
		color: var(--color-error-text);
	}

	.rr-why-seg--caution {
		color: var(--color-warning);
	}

	/* The why line's one button follows the button rule: 32 px, 44 px under
	   pointer: coarse (below). */
	.rr-why .btn {
		color: var(--color-text);
		height: var(--control-h);
	}

	/* Line 1's roll-call tag: amber, never red (review §3.2 item 4). */
	.rr-rc {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2xs);
		color: var(--color-warning);
		font-size: var(--roster-t-meta);
		font-weight: 600;
		white-space: nowrap;
		flex-shrink: 0;
	}

	/* ---- Checked out: one line ------------------------------------------ */
	.rr--out {
		padding-block: var(--space-xs);
	}

	.rr-line--out {
		color: var(--color-text-muted);
		min-height: var(--control-h-row);
	}

	.rr-line--out .rr-ident {
		flex: 0 1 auto;
	}

	.rr-line--out .rr-secondary {
		color: var(--color-text-muted);
	}

	.rr-out-when {
		flex: 1;
		font-size: var(--roster-t-meta);
		white-space: nowrap;
	}

	/* ---- Expanded region ------------------------------------------------- */
	.rr-region {
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		margin-top: var(--space-xs);
		padding: var(--space-sm) 0 var(--space-xs);
		border-top: 1px solid var(--color-hairline);
		font-size: var(--roster-t-body);
		cursor: default;
	}

	.rr-x-row,
	.rr-x-head {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h-row);
		flex-wrap: wrap;
	}

	.rr-x-head {
		margin-top: var(--space-xs);
	}

	.rr-x-text {
		flex: 1;
		min-width: 0;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.rr-x-meta {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.rr-x-btns {
		margin-left: auto;
		display: inline-flex;
		gap: var(--space-xs);
	}

	.rr-x-label {
		font-size: var(--roster-t-tag);
		font-weight: 600;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.rr-x-head .rr-x-label {
		flex: 1;
	}

	.rr-x-empty {
		margin: 0;
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.rr-x-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
	}

	.rr-x-mission {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-2xs) 0;
		border-radius: var(--radius-sm);
	}

	.rr-x-mission.hovered {
		background: var(--status-working-soft);
	}

	.rr-x-note {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
	}

	.rr-x-note-meta {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.rr-x-note-text {
		font-size: var(--roster-t-body);
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.rr-x-editor {
		padding: var(--space-xs) 0;
	}

	.rr-x-fields {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-sm) var(--space-md);
		margin-top: var(--space-xs);
	}

	.rr-x-field {
		display: inline-flex;
		align-items: center;
		gap: var(--space-sm);
	}

	.rr-x-field .rr-x-text {
		flex: none;
	}

	.rr-select,
	.rr-input {
		height: var(--control-h);
		padding: 0 var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
	}

	.rr-input {
		width: 9rem;
		text-transform: uppercase;
	}

	.rr-devices {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-sm);
	}

	.rr-device {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		padding: var(--space-2xs) var(--space-xs) var(--space-2xs) var(--space-sm);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		font-size: var(--roster-t-meta);
	}

	.rr-device-add {
		display: inline-flex;
		gap: var(--space-xs);
	}

	/* ---- Menus (top layer) ----------------------------------------------- */
	.rr-menu {
		position: fixed;
		margin: 0;
		inset: auto;
		min-width: 200px;
		padding: var(--space-xs);
		background: var(--color-surface);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		box-shadow: var(--shadow-md);
		z-index: var(--z-overlay);
		display: flex;
		flex-direction: column;
		color: var(--color-text);
	}

	.rr-menu-item {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h);
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		text-align: left;
		cursor: pointer;
	}

	.rr-menu-item:hover:not(:disabled),
	.rr-menu-item:focus-visible {
		background: var(--color-raised-strong);
	}

	.rr-menu-item:disabled {
		opacity: 0.55;
		cursor: default;
	}

	.rr-menu-item.danger {
		color: var(--color-error-text);
	}

	.rr-menu-sep {
		height: 1px;
		margin: var(--space-xs) 0;
		background: var(--color-hairline);
	}

	/* ---- Touch: 44 px targets (CallButton's rule) ------------------------ */
	@media (pointer: coarse) {
		.btn,
		.rr-select,
		.rr-input {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}

		.btn-icon {
			width: var(--control-h-coarse);
		}

		.rr-why .btn {
			height: var(--control-h-coarse);
		}

		.rr-menu-item,
		.rr-x-goto {
			min-height: var(--control-h-coarse);
		}

		/* Line 2's mission link is as tall as its line: 44 px beside the
		   pill. Its hit area also takes the gaps above and below, without
		   growing the row or reaching the pill and actions. On a phone,
		   where it wraps onto a line of its own, that is 24 px: a full 44
		   would add a line to every tasked row (review §3.6 keeps 4+ rows on
		   screen). Its 44 px twin is in the expanded row (.rr-x-goto), and a
		   tap beside it expands the row. */
		.rr-mission,
		.rr-mission-link {
			align-self: stretch;
		}

		.rr-mission-link {
			align-items: center;
		}

		.rr-mission-link::after {
			content: '';
			position: absolute;
			inset: calc(-1 * var(--space-xs)) 0;
		}

		/* The identity button spans line 1 and its hit area takes the row's
		   top padding and the gap below, without growing the row. The rest of
		   the row's surface also opens it (onRowClick). */
		.rr-id {
			flex: 1;
			position: relative;
		}

		.rr-id::after {
			content: '';
			position: absolute;
			inset: calc(-1 * var(--space-xs)) 0;
		}
	}

	/* ---- Narrow panel (phone): the mission wraps under the pill. Note and
	   More stay at the end of the pill line (44 px squares fit beside a pill
	   and a tag in 358 px); only a row with a labelled Call or fallback gets
	   its own full-width action line (review §3.6). Keeps 4+ rows on screen.
	   --------------------------------------------------------------------- */
	@container roster (max-width: 440px) {
		/* Pill + Emergency + a tag + Note + ⋯ must fit 326 px, so the tag
		   never drops onto a line of its own: item gaps are --space-xs here. */
		.rr-line2 {
			flex-wrap: wrap;
			row-gap: var(--space-xs);
			column-gap: var(--space-xs);
		}

		.rr-state {
			column-gap: var(--space-xs);
		}

		.rr-traffic {
			padding: 0 var(--space-xs);
		}

		.rr-mission {
			flex-basis: 100%;
		}

		.rr-actions--wide {
			flex-basis: 100%;
			align-self: auto;
		}

		.rr-actions--wide > :global(*) {
			flex: 1;
		}
	}
</style>
