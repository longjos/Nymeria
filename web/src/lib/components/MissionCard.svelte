<script lang="ts" module>
	import type { Annotation, MissionStatus, NetCheckIn, NetMission, NetNote, NoteSeverity, OperatorStatus } from '#lib/types.js';
	import type { MissionSection, MissionPriority, MissionEditDraft, EditPlace, ResolvedPlace } from '#lib/missionRow.js';
	import type { PickerSectionId } from '#lib/stationPicker.js';

	/** What a mission row asks the Missions tab to do. Writes settle before they return. */
	export interface MissionCardActions {
		/** Toggle the expanded region / an editor in it (one expanded mission per tab). */
		toggle(section: MissionSection): void;
		/** Open (never close) the expanded region at `section`. */
		open(section: MissionSection): void;
		close(): void;
		/** Resolves true when the change landed. */
		setStatus(status: MissionStatus): Promise<boolean>;
		assign(ci: NetCheckIn): void;
		unassign(ci: NetCheckIn): void;
		/** A pick in the station picker: assign, or unassign when it is already on (the picker stays open). */
		pick(ci: NetCheckIn): void;
		/** A station's status from its row in the expanded mission (the roster's setStatus). */
		setStationStatus(ci: NetCheckIn, status: OperatorStatus): Promise<boolean>;
		link(annotationId: string): void;
		unlink(annotationId: string): void;
		showOnMap(): void;
		/** The row is hovered or holds focus: its stations and locations light up (hoveredMissionId). */
		hover(on: boolean): void;
		pickerHover(ci: NetCheckIn): void;
		/** The picker row the NCS is on: focus returns there if the row remounts mid-pick. */
		pickerActive(ci: NetCheckIn): void;
		pickerHoverEnd(): void;
		/** A station's name: its row on the Roster tab, scrolled to, flashed and focused (M21). */
		goToStation(ci: NetCheckIn): void;
		/** Priority from the expanded row's select or the ⋯ menu (M16); the select is put back on failure. */
		setPriority(priority: MissionPriority, el?: HTMLSelectElement): Promise<boolean>;
		/** Save an in-place edit of title, description and location. Resolves true when it landed (or nothing changed). */
		saveEdit(draft: MissionEditDraft): Promise<boolean>;
	}
</script>

<script lang="ts">
	// One mission row (missions review §3.2-§3.4), on the roster row's shell
	// (RosterCard): a coloured edge, two lines, a why line when the mission
	// needs a station, and one expanded region at a time. The decisions live
	// in lib/missionRow.ts; this file is markup and focus.
	//
	// Keyboard: the title button expands (Up / Down move between missions);
	// line 2 is a toolbar with one tab stop (Left / Right between the status
	// pill, Assign while it needs a station, Note and ⋯). Two tab stops a row.
	// Escape in
	// an open row folds it back to the title.
	import { tick, type Snippet } from 'svelte';
	import StatusPill from './StatusPill.svelte';
	import RosterIcon from './RosterIcon.svelte';
	import OperatorPicker from './OperatorPicker.svelte';
	import { menuNav, topLayer } from '#lib/popover.js';
	import { timeAgo, formatCoord } from '#lib/utils.js';
	import { severityMeta } from '#lib/stores/commandpalette.js';
	import { categoryMeta } from '#lib/annotationMeta.js';
	import { isW3WLocation, extractWords, w3wSuffix } from '#lib/w3w.js';
	import { extractGeocode, formatMGRSGroups, geocodeNearSuffix } from '#lib/geocodes.js';
	import { ageShort, staleLevel } from '#lib/staleness.js';
	import { MISSION_STATUSES, missionStatusMeta, isMissionClosed } from '#lib/missionMeta.js';
	import {
		cssVar, trafficLabel, stationIdentity, statusColor, statusLabel, statusTextColor, noteSeverityTextVar, noteCategoryName, STALE_META,
		ROSTER_STATUSES
	} from '#lib/rosterMeta.js';
	import {
		missionEdge, missionWhy, stationSummary, missionLocationSummary, missionAge, missionMenuItems, missionRowLabel,
		MISSION_WHY_TEXT_VAR, MISSION_PRIORITIES, type MissionMenuId, type MissionMenuItem
	} from '#lib/missionRow.js';
	import { placeMenu, rovingIndex } from '#lib/rosterRow.js';

	let {
		m,
		now,
		stations = [],
		links = [],
		linkable = [],
		candidates = [],
		pickerHeld,
		pickerFocusId,
		missionCounts,
		sagLegs,
		warningIds,
		busyIds,
		notes = [],
		workedBy = '',
		leadTactical = false,
		canOperate = false,
		canShowOnMap = false,
		busy = false,
		highlighted = false,
		section = null,
		actions,
		noteComposer,
		editPlaces = [],
		resolvePlace
	}: {
		m: NetMission;
		/** ageClock: the age, the edge and the why line follow the tick. */
		now: number;
		/** Stations on it, in roster order (checked-out ones left off). */
		stations?: NetCheckIn[];
		/** Locations linked to it. */
		links?: Annotation[];
		/** Net locations the link picker offers (already linked ones are left off here). */
		linkable?: Annotation[];
		/** Stations the station picker offers. */
		candidates?: NetCheckIn[];
		/** The picker's sections, held by the tab while it is open (survives the row moving group). */
		pickerHeld?: ReadonlyMap<string, PickerSectionId>;
		/** The picker row the NCS was last on: focus goes back there when the row remounts. */
		pickerFocusId?: string;
		/** Open missions per check-in id, shown on picker rows. */
		missionCounts?: ReadonlyMap<string, number>;
		/** Bike-ride net: vehicles on an active SAG leg, marked on picker rows (stationPicker sagLegLabels). */
		sagLegs?: ReadonlyMap<string, string>;
		/** Check-in ids inside an NWS warning (the picker's Needs attention). */
		warningIds?: ReadonlySet<string>;
		/** Busy keys (check-in ids): a station's status pill or pick in flight. */
		busyIds?: ReadonlySet<string>;
		/** Latest first. */
		notes?: NetNote[];
		/** "Worked by Medic 1, W4RST" once closed (missionMeta.workedByLine). */
		workedBy?: string;
		/** Bike-ride net: the tactical call leads a station's name. */
		leadTactical?: boolean;
		canOperate?: boolean;
		/** Something to frame on the map: its own point, a station or a linked location. */
		canShowOnMap?: boolean;
		busy?: boolean;
		/** Flash once (the roster's rr-flash) after a change lands. */
		highlighted?: boolean;
		/** Null when collapsed; otherwise what the expanded region shows. */
		section?: MissionSection | null;
		actions: MissionCardActions;
		/** The tab's note composer, rendered in place when section is 'note'. */
		noteComposer?: Snippet;
		/** Net locations offered while editing the location (a datalist). */
		editPlaces?: readonly EditPlace[];
		/** Where an edited location puts the mission (missionRow.resolveEditedLocation). */
		resolvePlace?: (text: string) => ResolvedPlace | null;
	} = $props();

	const closed = $derived(isMissionClosed(m.status));
	const count = $derived(stations.length);
	const edge = $derived(missionEdge(m, count, now));
	const why = $derived(missionWhy(m, count, now));
	const age = $derived(missionAge(m, now));
	const who = $derived(stationSummary(stations, leadTactical, 2));
	const linkLabels = $derived(links.map((a) => a.label));
	const place = $derived(missionLocationSummary(m, linkLabels));
	const expanded = $derived(section !== null);
	const regionId = $derived(`mc-x-${m.id}`);
	const menuItems = $derived(missionMenuItems(m, { canShowOnMap }));
	const showPriority = $derived(!!m.priority && m.priority !== 'routine');
	const openLinkable = $derived(linkable.filter((a) => !a.missionIds?.includes(m.id)));

	// ---- Priority select (M16) ------------------------------------------
	// Arrow keys change a closed select one step at a time; the host sends
	// only the last step pressed while a write is in flight. Until the chain
	// settles and the stored priority catches up, the select shows what the
	// NCS chose, so the next arrow steps on from there, not from the stored value.
	let priorityChoice = $state<string | null>(null);
	let priorityWrites = $state(0);
	const shownPriority = $derived(priorityChoice ?? m.priority);
	$effect(() => {
		if (priorityChoice !== null && priorityWrites === 0 && m.priority === priorityChoice) priorityChoice = null;
	});
	async function choosePriority(el: HTMLSelectElement) {
		const p = el.value as MissionPriority;
		priorityChoice = p;
		priorityWrites += 1;
		let ok = false;
		try {
			ok = await actions.setPriority(p, el);
		} finally {
			priorityWrites -= 1;
		}
		if (priorityWrites > 0) return;
		// Didn't save (or was skipped): show the stored value again. Saved:
		// the socket brings it; if it never does, stop overriding the stored value.
		if (!ok) priorityChoice = null;
		else setTimeout(() => { if (priorityWrites === 0 && priorityChoice === p) priorityChoice = null; }, 4000);
	}

	let rowEl = $state<HTMLDivElement>();
	let moreEl = $state<HTMLButtonElement>();

	// ---- ⋯ popover menu (the status menu is StatusPill's own) ------------
	let menuOpen = $state(false);
	let menuEl = $state<HTMLDivElement | null>(null);
	let menuPos = $state<{ top: number; left: number } | null>(null);

	async function toggleMenu(e: MouseEvent) {
		e.stopPropagation();
		if (menuOpen) {
			closeMenu(false);
			return;
		}
		menuOpen = true;
		menuPos = null;
		await tick();
		if (!moreEl || !menuEl) return;
		const r = menuEl.getBoundingClientRect();
		const p = placeMenu(moreEl.getBoundingClientRect(), { width: r.width, height: r.height }, { width: window.innerWidth, height: window.innerHeight }, 'right');
		menuPos = { top: p.top, left: p.left };
	}

	function closeMenu(refocus: boolean) {
		menuOpen = false;
		if (refocus) moreEl?.focus();
	}

	$effect(() => {
		if (!menuOpen) return;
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

	function chooseMore(item: MissionMenuId, entry?: MissionMenuItem) {
		switch (item) {
			case 'priority':
				// Focus goes back to ⋯; the tab keeps it there if the row moves (M16).
				closeMenu(true);
				if (entry?.priority && entry.priority !== m.priority) void actions.setPriority(entry.priority);
				return;
			case 'edit':
			case 'assign':
			case 'link':
			case 'note':
				closeMenu(false);
				actions.open(item);
				return;
			case 'map':
				closeMenu(true);
				actions.showOnMap();
				return;
			case 'cancel':
				// The pill takes focus: the row may move to Closed, and the tab
				// keeps the NCS's place (its toast has the Undo).
				closeMenu(true);
				void actions.setStatus('cancelled');
				return;
		}
	}

	// ---- Status: pill + menu (StatusPill). Never a one-tap advance (M11). ----
	const statusLabelOf = (s: MissionStatus) => missionStatusMeta(s).label;
	const statusDot = (s: MissionStatus) => cssVar(missionStatusMeta(s).dotVar);
	const statusWord = (s: MissionStatus) => cssVar(missionStatusMeta(s).textVar);

	// ---- Row expansion ----
	/** A click on the row's empty space expands it; controls keep their own clicks. */
	function onRowClick(e: MouseEvent) {
		const t = e.target as HTMLElement;
		if (t.closest('button, a, input, select, textarea, label, [role="menu"], [role="listbox"], .mc-region')) return;
		if (window.getSelection()?.toString()) return;
		actions.toggle('details');
	}

	/** Up / Down on a title moves to the next / previous mission. */
	function onTitleKeydown(e: KeyboardEvent) {
		if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
		const list = rowEl?.closest('.mission-list');
		if (!list) return;
		const ids = Array.from(list.querySelectorAll<HTMLButtonElement>('.mc-title'));
		const i = ids.indexOf(e.currentTarget as HTMLButtonElement);
		const next = ids[i + (e.key === 'ArrowDown' ? 1 : -1)];
		if (!next) return;
		e.preventDefault();
		next.focus();
		next.closest('.mission-card')?.scrollIntoView({ block: 'nearest' });
	}

	/** Escape inside an open row (no editor or menu open) folds it and returns
	 *  focus to its title, instead of reaching the side panel's Escape. */
	function onRowKeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape' || !expanded || menuOpen) return;
		e.stopPropagation();
		actions.close();
		rowEl?.querySelector<HTMLElement>('.mc-title')?.focus();
	}

	/** Focus on the row lights its stations and locations, as hover does (M29). */
	function onFocusOut(e: FocusEvent) {
		const next = e.relatedTarget as Node | null;
		if (next && rowEl?.contains(next)) return;
		actions.hover(false);
	}

	/** Line 2 is a toolbar: one tab stop, Left / Right / Home / End inside. The
	 *  status menu renders beside its pill, so its items are not toolbar items. */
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
	// the button that opened it when it folds (Escape, a pick). ----
	let lastSection: MissionSection | null = null;
	/** The button that opened the editor (line 2's Assign or Note, or the
	 *  region's), so a fold returns focus to it rather than to a twin. */
	let opener: HTMLElement | null = null;
	const isEditor = (s: MissionSection | null) => s === 'assign' || s === 'link' || s === 'note' || s === 'edit';
	$effect(() => {
		const cur = section;
		const prev = lastSection;
		lastSection = cur;
		if (cur === prev || !rowEl) return;
		if (cur === 'edit' && prev !== 'edit') startEdit();
		if (isEditor(cur)) {
			const a = document.activeElement;
			const inRow = a instanceof HTMLElement && rowEl.contains(a) && a.matches('button:not([role^="menuitem"])');
			opener = inRow && !a.closest('.mc-x-editor') ? a : null;
		}
		void tick().then(() => {
			if (!rowEl) return;
			if (cur === 'assign' || cur === 'link') {
				const ed = rowEl.querySelector<HTMLElement>('.mc-x-editor');
				// A remount (the row moved group after a pick) may already have
				// put focus back on the picked station: keep it there.
				if (ed && ed.contains(document.activeElement)) return;
				const back = cur === 'assign' && pickerFocusId ? ed?.querySelector<HTMLElement>(`[role="option"][data-id="${CSS.escape(pickerFocusId)}"]`) : null;
				if (back) {
					back.focus();
					return;
				}
				// A fresh open: bring the whole editor (list and its Done) into
				// view, not just its first row, which on a phone would sit at
				// the bottom edge with the rest below the fold.
				ed?.scrollIntoView({ block: 'nearest', behavior: window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
				ed?.querySelector<HTMLElement>('[role="option"][tabindex="0"], button[tabindex="0"]')?.focus({ preventScroll: true });
			} else if (cur === 'note') {
				rowEl.querySelector<HTMLElement>('.mc-x-editor textarea')?.focus();
			} else if (cur === 'edit') {
				const input = rowEl.querySelector<HTMLInputElement>('.mc-edit-title');
				input?.focus();
				input?.select();
				rowEl.querySelector('.mc-edit')?.scrollIntoView({ block: 'nearest' });
			} else if (cur === 'details' && isEditor(prev)) {
				const active = document.activeElement;
				if (!active || active === document.body) {
					const back = opener?.isConnected && rowEl.contains(opener) ? opener : rowEl.querySelector<HTMLElement>(`[data-editor="${prev}"]`);
					back?.focus();
				}
				opener = null;
			}
		});
	});

	// ---- Link picker: a listbox, the OperatorPicker keyboard model ----
	let linkIndex = $state(0);
	let linkEls = $state<Array<HTMLButtonElement | undefined>>([]);
	function onLinkKeydown(e: KeyboardEvent) {
		const n = openLinkable.length;
		const move = (i: number) => {
			e.preventDefault();
			e.stopPropagation();
			linkIndex = Math.max(0, Math.min(n - 1, i));
			linkEls[linkIndex]?.focus();
		};
		switch (e.key) {
			case 'ArrowDown': if (n) move(linkIndex + 1); break;
			case 'ArrowUp': if (n) move(linkIndex - 1); break;
			case 'Home': if (n) move(0); break;
			case 'End': if (n) move(n - 1); break;
			case 'Escape':
				e.stopPropagation();
				actions.open('details');
				break;
		}
	}

	// ---- Edit title, description and location in place (M16) ----
	let editTitle = $state('');
	let editDesc = $state('');
	let editLoc = $state('');
	let editError = $state('');
	let editSaving = $state(false);
	const editListId = $derived(`mc-edit-places-${m.id}`);

	// What the editor opened on: Save sends only what differs from it (C8).
	let editBase = { title: '', description: '', location: '' };

	function startEdit() {
		editTitle = m.title;
		editDesc = m.description ?? '';
		editLoc = m.location ?? '';
		editBase = { title: editTitle, description: editDesc, location: editLoc };
		editError = '';
		editSaving = false;
	}

	/** What the location field will do to the map point, said under it. */
	const editPlaceHint = $derived.by(() => {
		const t = editLoc.trim();
		if (t === editBase.location.trim()) return '';
		const hadPoint = m.lat != null && m.lon != null;
		if (!t) return hadPoint ? 'Clears the map point' : '';
		const at = resolvePlace?.(t) ?? null;
		if (!at) return hadPoint ? 'Text only: the old map point is cleared' : 'Text only: no map point';
		if (at.source === 'location') return 'On the map at this net location';
		return `On the map at ${formatCoord(at.lat, at.lon)}`;
	});

	async function saveEdit() {
		if (editSaving) return;
		if (!editTitle.trim()) {
			editError = 'A mission needs a title';
			rowEl?.querySelector<HTMLInputElement>('.mc-edit-title')?.focus();
			return;
		}
		editError = '';
		editSaving = true;
		try {
			await actions.saveEdit({ title: editTitle, description: editDesc, location: editLoc, base: editBase });
		} finally {
			editSaving = false;
		}
	}

	function cancelEdit() {
		actions.open('details');
	}

	/** Enter saves from a one-line field, Ctrl/⌘+Enter from the description;
	 *  Escape folds the editor (not the row, not the panel). */
	function onEditKeydown(e: KeyboardEvent) {
		const t = e.target as HTMLElement;
		if (e.key === 'Escape') {
			e.preventDefault();
			e.stopPropagation();
			cancelEdit();
		} else if (e.key === 'Enter' && (t.tagName === 'INPUT' || e.ctrlKey || e.metaKey)) {
			e.preventDefault();
			void saveEdit();
		}
	}

	function severityTone(sev: string | undefined): string {
		return cssVar(noteSeverityTextVar(sev));
	}
</script>

<!-- A place: what3words keeps its mono words (/// in text colour, M24),
     Plus Code / MGRS their code, anything else as typed. `full` adds the
     stored "near X" part. -->
{#snippet placeText(loc: string, full: boolean)}
	{#if isW3WLocation(loc)}
		{@const words = extractWords(loc)}
		{@const near = full ? w3wSuffix(loc) : null}
		<span class="mc-place-text" aria-label={words ? `what3words ${words.split('.').join(' dot ')}${near ? `, near ${near}` : ''}` : loc}>
			<span class="mc-w3w" aria-hidden="true">///{words}</span>{#if near}<span class="mc-near" aria-hidden="true"> · {near}</span>{/if}
		</span>
	{:else}
		{@const geo = extractGeocode(loc)}
		{#if geo}
			{@const code = geo.format === 'mgrs' ? formatMGRSGroups(geo.code) : geo.code}
			{@const near = full ? geocodeNearSuffix(loc) : null}
			<span class="mc-place-text" aria-label="{geo.format === 'mgrs' ? 'MGRS grid reference' : 'Plus Code'} {code}{near ? `, near ${near}` : ''}">
				<span class="mc-code" aria-hidden="true">{code}</span>{#if near}<span class="mc-near" aria-hidden="true"> · near {near}</span>{/if}
			</span>
		{:else}
			<span class="mc-place-text">{loc}</span>
		{/if}
	{/if}
{/snippet}

<!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_noninteractive_element_interactions, a11y_no_noninteractive_tabindex -->
<div
	bind:this={rowEl}
	role="group"
	aria-label={m.title}
	class="mission-card mc"
	class:mc--tint={edge.tint}
	class:mc--open={expanded}
	class:mc--closed={closed}
	class:busy
	class:highlighted
	data-mission-id={m.id}
	data-edge={edge.tone}
	aria-busy={busy}
	tabindex="-1"
	style="--edge: {cssVar(edge.colorVar)}"
	onclick={onRowClick}
	onkeydown={onRowKeydown}
	onmouseenter={() => actions.hover(true)}
	onmouseleave={() => actions.hover(false)}
	onfocusin={() => actions.hover(true)}
	onfocusout={onFocusOut}
>
	<!-- Line 1: title · age -->
	<div class="mc-line mc-line1">
		<button
			class="mc-title"
			aria-expanded={expanded}
			aria-controls={regionId}
			aria-label={missionRowLabel(m, count, expanded)}
			onclick={() => actions.toggle('details')}
			onkeydown={onTitleKeydown}
		><span class="mc-title-text">{m.title}</span></button>
		{#if age.text}
			<span
				class="mc-age"
				style="color: {cssVar(why ? MISSION_WHY_TEXT_VAR[why.tone] : '--color-text-muted')}"
				title={age.title}
			>{age.text}</span>
		{/if}
	</div>

	<!-- Line 2: status pill · priority · place · stations | Note · ⋯.
	     One toolbar, one tab stop: Left / Right move between its buttons. -->
	{#if canOperate}
		<div class="mc-line mc-line2" role="toolbar" aria-label="Status and actions for {m.title}" use:roving>
			{@render line2()}
		</div>
	{:else}
		<div class="mc-line mc-line2">
			{@render line2()}
		</div>
	{/if}
	{#snippet line2()}
		<div class="mc-state">
			<span class="mc-pill" data-mission-focus="status">
				<StatusPill
					value={m.status}
					options={MISSION_STATUSES}
					label={statusLabelOf}
					dotColor={statusDot}
					wordColor={statusWord}
					interactive={canOperate}
					{busy}
					ariaLabel="Status: {missionStatusMeta(m.status).label}. Change status for {m.title}"
					menuLabel="Status for {m.title}"
					onChoose={(st) => actions.setStatus(st)}
				/>
			</span>
			{#if showPriority}
				<span class="mc-traffic mc-traffic--{closed ? 'closed' : m.priority}">{trafficLabel(m.priority)}</span>
			{/if}
			{#if !expanded ? place || who.text || (closed && workedBy) : !closed && who.text}
				<span class="mc-info">
					<!-- Expanded, the region shows the place and a closed mission's
					     crew in full: not twice. -->
					{#if place && !expanded}
						<span class="mc-place" title={place.source === 'coords' ? formatCoord(m.lat ?? 0, m.lon ?? 0) : place.text}>
							<RosterIcon name="mapPin" size={12} />
							{#if place.source === 'coords'}
								<span class="mc-place-text">{formatCoord(m.lat ?? 0, m.lon ?? 0)}</span>
							{:else}
								{@render placeText(place.text, false)}
							{/if}
							{#if place.more > 0}<span class="mc-more" aria-label="and {place.more} more location{place.more === 1 ? '' : 's'}">+{place.more}</span>{/if}
						</span>
					{/if}
					{#if closed}
						{#if workedBy && !expanded}<span class="mc-who mc-who--closed" title={workedBy}>{workedBy}</span>{/if}
					{:else if who.text}
						<span class="mc-who" title={stations.map((s) => stationIdentity(s, leadTactical).primary).join(', ')}>{who.text}</span>
					{/if}
				</span>
			{/if}
			{#if why}
				<!-- The phone's why line (review §3.6): it sits between the place
				     and the full-width action line, so it lives inside line 2 and
				     only shows in a narrow panel; the wide one is below line 2. -->
				{@render whyLine('mc-why--narrow')}
			{/if}
		</div>
		{#if canOperate}
			<div class="mc-actions" class:mc-actions--wide={!!why}>
				{#if why}
					<button
						class="btn mc-assign"
						data-mission-focus="assign"
						aria-label="Assign a station to {m.title}"
						aria-expanded={section === 'assign'}
						onclick={() => actions.toggle('assign')}
					>Assign</button>
				{/if}
				<button
					class="btn btn-icon mc-note"
					class:open={section === 'note'}
					aria-expanded={section === 'note'}
					aria-label={notes.length ? `Add a note to ${m.title} (${notes.length} note${notes.length === 1 ? '' : 's'})` : `Add a note to ${m.title}`}
					title="Add note"
					onclick={() => actions.toggle('note')}
				>
					<RosterIcon name="note" size={14} />
					{#if notes.length}<span class="mc-note-dot" aria-hidden="true"></span>{/if}
				</button>
				<button
					bind:this={moreEl}
					data-mission-focus="more"
					class="btn btn-icon"
					class:open={menuOpen}
					aria-haspopup="menu"
					aria-expanded={menuOpen}
					aria-label="More actions for {m.title}"
					title="More actions"
					onclick={(e) => void toggleMenu(e)}
				>
					<RosterIcon name="more" />
				</button>
			</div>
		{/if}
	{/snippet}

	<!-- Line 3, only while it needs a station: why, in its tone (M2). The
	     button that resolves it, Assign, leads line 2's actions, so the row
	     stays at or under 84 px (a 28 px button here would cost 32 px). -->
	{#snippet whyLine(where: string)}
		{#if why}
			<span class="mc-line mc-why {where}" style="color: {cssVar(MISSION_WHY_TEXT_VAR[why.tone])}">
				<RosterIcon name="warning" size={14} />
				<span class="mc-why-text">{why.text}</span>
			</span>
		{/if}
	{/snippet}
	{#if why}
		{@render whyLine('mc-why--wide')}
	{/if}

	{#if expanded}
		<div class="mc-region" id={regionId} role="region" aria-label="Details for {m.title}">
			{#if section === 'edit' && canOperate}
				<!-- Edit in place (M16): title, description, location. Only what
				     changed is sent, so status and completedAt never move. -->
				<!-- svelte-ignore a11y_no_static_element_interactions -->
				<div class="mc-x-editor mc-edit" role="group" aria-label="Edit {m.title}" onkeydown={onEditKeydown}>
					<label class="mc-edit-field">
						<span class="mc-x-label">Title</span>
						<input
							class="mc-input mc-edit-title"
							type="text"
							bind:value={editTitle}
							aria-invalid={!!editError}
							aria-describedby={editError ? `${regionId}-err` : undefined}
							autocomplete="off"
						/>
					</label>
					<label class="mc-edit-field">
						<span class="mc-x-label">Description</span>
						<textarea class="mc-input" rows="2" bind:value={editDesc} placeholder="Optional"></textarea>
					</label>
					<label class="mc-edit-field">
						<span class="mc-x-label">Location</span>
						<input
							class="mc-input"
							type="text"
							bind:value={editLoc}
							list={editPlaces.length ? editListId : undefined}
							placeholder="Net location, coordinates, Plus Code or a description"
							aria-describedby={editPlaceHint ? `${regionId}-loc` : undefined}
							autocomplete="off"
						/>
						{#if editPlaces.length}
							<datalist id={editListId}>
								{#each editPlaces as p (p.label)}<option value={p.label}></option>{/each}
							</datalist>
						{/if}
					</label>
					{#if editPlaceHint}<p class="mc-x-meta" id="{regionId}-loc" aria-live="polite">{editPlaceHint}</p>{/if}
					{#if editError}<p class="mc-edit-error" id="{regionId}-err" role="alert">{editError}</p>{/if}
					<div class="mc-x-row mc-edit-actions">
						<span class="mc-x-meta mc-x-grow"><span class="mc-edit-keys">Enter saves · Esc cancels</span></span>
						<button class="btn" disabled={editSaving} onclick={cancelEdit}>Cancel</button>
						<button class="btn btn-primary" aria-busy={editSaving} aria-disabled={editSaving} onclick={() => void saveEdit()}>{editSaving ? 'Saving…' : 'Save'}</button>
					</div>
				</div>
			{:else}
			{#if m.description}
				<p class="mc-x-desc">{m.description}</p>
			{/if}
			{/if}
			{#if section !== 'edit' && (m.location || (m.lat != null && m.lon != null) || canShowOnMap)}
				<div class="mc-x-row">
					{#if m.location}
						<span class="mc-x-place"><RosterIcon name="mapPin" size={14} />{@render placeText(m.location, true)}</span>
					{:else if m.lat != null && m.lon != null}
						<span class="mc-x-place"><RosterIcon name="mapPin" size={14} /><span class="mc-place-text">{formatCoord(m.lat, m.lon)}</span></span>
					{:else}
						<span class="mc-x-grow"></span>
					{/if}
					{#if canShowOnMap}
						<button class="btn btn-quiet" onclick={actions.showOnMap}><RosterIcon name="target" size={14} />Show on map</button>
					{/if}
				</div>
			{/if}

			<!-- Stations. A closed mission has none left: say in full who worked it
			     (line 2 only has room for a truncated copy). -->
			{#if closed}
				{#if workedBy}
					<p class="mc-x-worked">{workedBy}</p>
				{/if}
			{:else}
				<div class="mc-x-head">
					<span class="mc-x-label">Stations{count ? ` (${count})` : ''}</span>
					{#if canOperate}
						<button class="btn btn-quiet" data-editor="assign" data-mission-focus="assign" aria-expanded={section === 'assign'} onclick={() => actions.toggle('assign')}><RosterIcon name="plus" size={14} />Assign station</button>
					{/if}
				</div>
				{#if stations.length}
					<ul class="mc-x-list mc-x-stations">
						{#each stations as s (s.id)}
							{@const id = stationIdentity(s, leadTactical)}
							{@const heard = ageShort(s.lastHeard, now)}
							<li class="mc-x-station">
								<!-- The name goes to the station's roster row (M21), for
								     Observers too: it only navigates. -->
								<button
									class="mc-x-ident"
									aria-label="{id.primary}{id.secondary ? ` (${id.secondary})` : ''}: show on the roster"
									title="Show on the roster"
									onclick={() => actions.goToStation(s)}
								>
									<span class="mc-x-primary" class:mono={id.primaryIsCallsign}>{id.primary}</span>
									{#if id.secondary}<span class="mc-x-secondary" class:mono={!id.primaryIsCallsign}>{id.secondary}</span>{/if}
								</button>
								<span class="mc-x-state">
									<!-- The roster's pill and menu: "Medic 1 on scene" is
									     recorded here without leaving the tab (M22). -->
									<StatusPill
										value={s.status}
										options={ROSTER_STATUSES}
										label={statusLabel}
										dotColor={statusColor}
										wordColor={statusTextColor}
										interactive={canOperate}
										busy={busyIds?.has(s.id) ?? false}
										ariaLabel="Status: {statusLabel(s.status)}. Change status for {s.callsign}"
										menuLabel="Status for {s.callsign}"
										onChoose={(st) => actions.setStationStatus(s, st)}
									/>
									{#if heard}<span class="mc-x-heard" style="color: {cssVar(STALE_META[staleLevel(s.lastHeard, now)].textVar)}" title="Last heard {timeAgo(s.lastHeard)}">{heard}</span>{/if}
								</span>
								{#if canOperate}
									<button class="btn" aria-label="Unassign {s.callsign} from {m.title}" aria-disabled={busy} onclick={() => actions.unassign(s)}>Unassign</button>
								{/if}
							</li>
						{/each}
					</ul>
				{:else if section !== 'assign'}
					<p class="mc-x-empty">No stations</p>
				{/if}
				{#if section === 'assign'}
					<div class="mc-x-editor">
						<!-- Multi-select that stays open (M18): each pick assigns, or
						     unassigns a checked one; Escape or Done folds it. -->
						<OperatorPicker
							{candidates}
							selectedIds={stations.map((s) => s.id)}
							selectedOnMission
							ariaLabel="Assign stations to {m.title}"
							emptyLabel="No stations checked in"
							{leadTactical}
							{now}
							{warningIds}
							{missionCounts}
							{sagLegs}
							held={pickerHeld}
							{busyIds}
							onSelect={(ci) => actions.pick(ci)}
							onActive={(ci) => actions.pickerActive(ci)}
							onHover={(ci) => actions.pickerHover(ci)}
							onHoverEnd={() => actions.pickerHoverEnd()}
							onClose={() => actions.open('details')}
						/>
						<div class="mc-x-pickfoot">
							<span class="mc-x-meta" aria-live="polite">{count === 0 ? 'Pick one or more' : `${count} on this mission`}</span>
							<button class="btn" onclick={() => actions.open('details')}>Done</button>
						</div>
					</div>
				{/if}
			{/if}

			<!-- Locations (one noun, M8) -->
			<div class="mc-x-head">
				<span class="mc-x-label">Locations{links.length ? ` (${links.length})` : ''}</span>
				{#if canOperate && !closed}
					<button class="btn btn-quiet" data-editor="link" aria-expanded={section === 'link'} onclick={() => actions.toggle('link')}><RosterIcon name="plus" size={14} />Link location</button>
				{/if}
			</div>
			{#if links.length}
				<ul class="mc-x-tags">
					{#each links as a (a.id)}
						<li class="mc-x-tag">
							<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
								<path d={categoryMeta[a.category || 'general']?.icon} stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
							</svg>
							<span class="mc-x-tag-label">{a.label}</span>
							{#if canOperate && !closed}
								<button class="mc-x-tag-x" aria-label="Unlink {a.label} from {m.title}" title="Unlink" aria-disabled={busy} onclick={() => actions.unlink(a.id)}><RosterIcon name="close" size={12} /></button>
							{/if}
						</li>
					{/each}
				</ul>
			{:else if section !== 'link'}
				<p class="mc-x-empty">No linked locations</p>
			{/if}
			{#if section === 'link'}
				<div class="mc-x-editor">
					<!-- svelte-ignore a11y_no_noninteractive_element_to_interactive_role -->
					<div class="mc-x-picker" role="listbox" aria-label="Link a location to {m.title}" tabindex="-1" onkeydown={onLinkKeydown}>
						{#each openLinkable as a, i (a.id)}
							<button
								class="mc-x-option"
								role="option"
								aria-selected="false"
								tabindex={i === linkIndex ? 0 : -1}
								bind:this={linkEls[i]}
								onfocus={() => (linkIndex = i)}
								onclick={() => actions.link(a.id)}
							>
								<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
									<path d={categoryMeta[a.category || 'general']?.icon} stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round" stroke-linejoin="round" />
								</svg>
								<span class="mc-x-tag-label">{a.label}</span>
							</button>
						{:else}
							<span class="mc-x-empty">No more locations to link</span>
						{/each}
					</div>
				</div>
			{/if}

			<!-- Notes -->
			<div class="mc-x-head">
				<span class="mc-x-label">Notes{notes.length ? ` (${notes.length})` : ''}</span>
				{#if canOperate}
					<button class="btn btn-quiet" data-editor="note" aria-expanded={section === 'note'} onclick={() => actions.toggle('note')}><RosterIcon name="note" size={14} />Add note</button>
				{/if}
			</div>
			{#if section === 'note' && noteComposer}
				<div class="mc-x-editor">{@render noteComposer()}</div>
			{/if}
			{#if notes.length}
				<ul class="mc-x-list">
					{#each notes as n (n.id)}
						<li class="mc-x-note">
							<span class="mc-x-note-meta">
								<span class="mc-tag">{noteCategoryName(n.category)}</span>
								{#if n.severity && n.severity !== 'info'}
									<span class="mc-tag" style="color: {severityTone(n.severity)}">{severityMeta[n.severity as NoteSeverity]?.label ?? n.severity}</span>
								{/if}
								<span>{n.authorName}</span>
								<span>· {timeAgo(n.createdAt)}</span>
							</span>
							<span class="mc-x-note-text">{n.content}</span>
						</li>
					{/each}
				</ul>
			{:else if section !== 'note'}
				<p class="mc-x-empty">No notes</p>
			{/if}

			<div class="mc-x-row mc-x-foot">
				{#if canOperate && !closed}
					<!-- Escalate or stand down (M16): the row moves within its group, focus stays here. -->
					<label class="mc-x-field" data-mission-focus="priority">
						<span class="mc-x-label mc-x-label--inline">Priority</span>
						<select
							class="mc-select"
							value={shownPriority}
							onchange={(e) => void choosePriority(e.currentTarget)}
						>
							{#if !(MISSION_PRIORITIES as readonly string[]).includes(shownPriority)}
								<option value={shownPriority} disabled>{trafficLabel(shownPriority)}</option>
							{/if}
							{#each MISSION_PRIORITIES as p (p)}
								<option value={p}>{trafficLabel(p)}</option>
							{/each}
						</select>
					</label>
				{/if}
				<span class="mc-x-meta mc-x-grow">{age.title}</span>
				{#if canOperate && section !== 'edit'}
					<button class="btn" data-editor="edit" aria-label="Edit title and details of {m.title}" onclick={() => actions.toggle('edit')}>Edit</button>
				{/if}
				{#if canOperate && closed}
					<button class="btn" aria-label="Reopen {m.title}" aria-disabled={busy} onclick={() => void actions.setStatus('open')}>Reopen</button>
				{/if}
			</div>
		</div>
	{/if}

	{#if menuOpen}
		<div
			class="mc-menu"
			role="menu"
			aria-label="More actions for {m.title}"
			bind:this={menuEl}
			style={menuPos ? `top:${menuPos.top}px; left:${menuPos.left}px` : 'top:0; left:0; opacity:0'}
			use:topLayer
			use:menuNav={{ onLeave: () => closeMenu(false), trigger: () => moreEl }}
		>
			{#each menuItems as item (item.priority ?? item.id)}
				{#if item.separatorBefore}<div class="mc-menu-sep" role="separator"></div>{/if}
				{#if item.groupLabel}<div class="mc-menu-group" role="presentation">{item.groupLabel}</div>{/if}
				{#if item.id === 'priority'}
					<button
						role="menuitemradio"
						aria-checked={!!item.checked}
						class="mc-menu-item mc-menu-radio"
						disabled={busy}
						onclick={() => chooseMore(item.id, item)}
					><span class="mc-menu-check" aria-hidden="true">{item.checked ? '✓' : ''}</span>{item.label}</button>
				{:else}
					<button
						role="menuitem"
						class="mc-menu-item"
						class:danger={item.danger}
						disabled={busy && item.id === 'cancel'}
						onclick={() => chooseMore(item.id, item)}
					>{item.label}</button>
				{/if}
			{/each}
		</div>
	{/if}
</div>

<style>
	/* The roster row's shell (RosterCard .rr), copied: Svelte scopes styles,
	   so the geometry is repeated here rather than hoisted to app.css. */
	.mc {
		position: relative;
		padding: var(--space-xs) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		transition: background var(--duration-fast);
		/* Clear the sticky group header above it (NetControlPanel .rg-head). */
		scroll-margin-top: calc(var(--roster-cmd-height, 0px) + var(--roster-group-height, 0px) + var(--space-sm));
	}

	.mc:focus {
		outline: none;
	}

	/* A control focused inside a card taller than the list is scrolled to on
	   its own: it clears the sticky group header too. */
	.mc :is(button, a[href], input, select, textarea, [tabindex]) {
		scroll-margin-top: calc(var(--roster-cmd-height, 0px) + var(--roster-group-height, 0px) + var(--space-sm));
	}

	.mc:focus-visible {
		box-shadow: inset 0 0 0 2px var(--color-accent);
	}

	/* The attention edge (missionEdge): full row height. */
	.mc::before {
		content: '';
		position: absolute;
		inset: 0 auto 0 0;
		width: var(--roster-edge-w);
		background: var(--edge);
	}

	/* The only red fill: an emergency that is not closed (M7). */
	.mc--tint,
	.mc--tint.mc--open {
		background: var(--traffic-emergency-soft);
	}

	.mc--open {
		background: var(--color-raised);
	}

	.mc.highlighted {
		animation: mc-flash 2s ease-out;
	}

	@keyframes mc-flash {
		0% { background: var(--color-raised-hover); box-shadow: inset 0 0 0 1px var(--color-text); }
		100% { box-shadow: inset 0 0 0 1px transparent; }
	}

	.mc.busy::before {
		animation: mc-busy 1s ease-in-out infinite;
	}

	@keyframes mc-busy {
		50% { opacity: 0.35; }
	}

	@media (prefers-reduced-motion: reduce) {
		.mc.highlighted { animation: none; box-shadow: inset 0 0 0 1px var(--color-text); }
		.mc.busy::before { animation: none; opacity: 0.55; }
	}

	.mc-line {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-width: 0;
	}

	.mono {
		font-family: monospace;
	}

	/* ---- Line 1: title · age --------------------------------------------- */
	.mc-line1 {
		min-height: 20px;
		align-items: baseline;
	}

	.mc-title {
		flex: 1;
		min-width: 0;
		display: flex;
		padding: 0;
		margin: 0;
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		font-weight: 600;
		line-height: 1.25;
		text-align: left;
		cursor: pointer;
	}

	.mc-title-text {
		min-width: 0;
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.mc--closed .mc-title {
		color: var(--color-text-muted);
	}

	.mc-title:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
	}

	.mc-age {
		flex-shrink: 0;
		font-size: var(--roster-t-meta);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	/* ---- Line 2: state + actions ------------------------------------------ */
	.mc-line2 {
		min-height: var(--control-h-row);
	}

	.mc-state {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: var(--space-sm);
	}

	.mc-pill {
		display: inline-flex;
		flex-shrink: 0;
	}

	.mc-traffic {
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

	.mc-traffic--priority {
		border-color: var(--traffic-priority);
		color: var(--traffic-priority-text);
	}

	.mc-traffic--welfare {
		border-color: var(--traffic-welfare-text);
		color: var(--traffic-welfare-text);
	}

	.mc-traffic--emergency {
		border-color: var(--traffic-emergency);
		color: var(--traffic-emergency-text);
		background: var(--traffic-emergency-soft);
	}

	/* A closed mission's priority is history: muted, never red (M7). */
	.mc-traffic--closed {
		color: var(--color-text-muted);
	}

	/* Place and stations share what is left of line 2, each with an ellipsis.
	   The place yields first (it shrinks ten times faster) down to about ten
	   characters; then the stations, which are what NCS reads (§3.2 item 7).
	   Neither grows, so free space never sits between them. */
	.mc-info {
		flex: 1;
		min-width: 0;
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		font-size: var(--roster-t-meta);
	}

	.mc-place {
		flex: 0 10 auto;
		/* The pin, the gap and the text's floor; "+N" adds its own room. */
		min-width: min(100%, calc(var(--mission-place-min) + 12px + var(--space-2xs)));
		display: inline-flex;
		align-items: center;
		gap: var(--space-2xs);
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	.mc-place :global(svg) {
		flex-shrink: 0;
	}

	.mc-place-text {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.mc-place:has(.mc-more) {
		min-width: min(100%, calc(var(--mission-place-min) + 12px + 3ch + 2 * var(--space-2xs)));
	}

	.mc-w3w,
	.mc-code {
		font-family: var(--w3w-mono);
		color: var(--color-text);
	}

	.mc-near {
		color: var(--color-text-muted);
	}

	.mc-more {
		flex-shrink: 0;
		color: var(--color-text-muted);
	}

	.mc-who {
		flex: 0 1 auto;
		min-width: 0;
		color: var(--color-text);
		font-size: var(--roster-t-body);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.mc-who--closed {
		color: var(--color-text-muted);
		font-size: var(--roster-t-meta);
	}

	.mc-actions {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
	}

	/* ---- Buttons: default, quiet, icon (roster review §3.5) -------------- */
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

	/* "This mission has notes": the roster's dot on the Note button. */
	.mc-note-dot {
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
	.mc-menu-item:focus-visible,
	.mc-x-option:focus-visible,
	.mc-x-tag-x:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	/* ---- Line 3: why (the roster's tight line box) ----------------------- */
	.mc-why {
		font-size: var(--roster-t-meta);
		font-weight: 600;
		line-height: 1.25;
	}

	.mc-why-text {
		flex: 1;
		min-width: 0;
	}

	/* One why line shows: below line 2 in a wide panel, inside it (above the
	   action line) in a narrow one. */
	.mc-why--narrow {
		display: none;
	}

	/* A closed mission's crew, in full (owner decision Q3). */
	.mc-x-worked {
		margin: 0;
		font-size: var(--roster-t-body);
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	/* ---- Expanded region -------------------------------------------------- */
	.mc-region {
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		margin-top: var(--space-xs);
		padding: var(--space-sm) 0 var(--space-xs);
		border-top: 1px solid var(--color-hairline);
		font-size: var(--roster-t-body);
		cursor: default;
	}

	.mc-x-desc,
	.mc-x-text {
		margin: 0;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.mc-x-row,
	.mc-x-head {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h-row);
		flex-wrap: wrap;
	}

	.mc-x-head {
		margin-top: var(--space-xs);
	}

	.mc-x-place {
		flex: 1;
		min-width: 0;
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		color: var(--color-text);
	}

	.mc-x-place .mc-place-text {
		white-space: normal;
		overflow-wrap: anywhere;
	}

	.mc-x-grow {
		flex: 1;
	}

	.mc-x-meta {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.mc-x-label {
		flex: 1;
		font-size: var(--roster-t-tag);
		font-weight: 600;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.mc-x-empty {
		margin: 0;
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.mc-x-list {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
	}

	.mc-x-station {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
	}

	.mc-x-state {
		display: inline-flex;
		align-items: center;
		gap: var(--space-sm);
		flex-shrink: 0;
		/* The free space sits between the name and the state, not inside
		   the name's link: a click there stays on the Missions tab. */
		margin-left: auto;
	}

	/* A station's name, a link to its roster row (M21): text until hovered
	   or focused, so the list still reads as names. Only as wide as its text. */
	.mc-x-ident {
		flex: 0 1 auto;
		max-width: 100%;
		min-width: 0;
		overflow: hidden;
		display: inline-flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h-row);
		padding: 0;
		border: none;
		background: none;
		color: var(--color-text);
		font: inherit;
		text-align: left;
		cursor: pointer;
		border-radius: var(--radius-sm);
	}

	.mc-x-ident:hover .mc-x-primary,
	.mc-x-ident:focus-visible .mc-x-primary {
		text-decoration: underline;
		text-underline-offset: var(--link-underline-offset);
	}

	.mc-x-ident:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
	}

	.mc-x-primary {
		font-weight: 700;
		white-space: nowrap;
	}

	.mc-x-secondary {
		color: var(--color-text-muted);
		font-size: var(--roster-t-meta);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.mc-x-heard {
		font-size: var(--roster-t-meta);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	/* Under the picker: how many are on it, and the way out besides Escape. */
	.mc-x-pickfoot {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-sm);
		margin-top: var(--space-xs);
	}

	/* Linked locations: 28 px tags with the full label (M8). */
	.mc-x-tags {
		list-style: none;
		margin: 0;
		padding: 0;
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}

	.mc-x-tag {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		max-width: 100%;
		min-height: var(--control-h-row);
		padding: 0 0 0 var(--space-sm);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		font-size: var(--roster-t-meta);
		color: var(--color-text);
	}

	.mc-x-tag svg,
	.mc-x-option svg {
		flex-shrink: 0;
		color: var(--color-text-muted);
	}

	.mc-x-tag-label {
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.mc-x-tag:not(:has(.mc-x-tag-x)) {
		padding-right: var(--space-sm);
	}

	.mc-x-tag-x {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--control-h-row);
		height: var(--control-h-row);
		padding: 0;
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		flex-shrink: 0;
	}

	.mc-x-tag-x:hover:not([aria-disabled='true']) {
		color: var(--color-text);
		background: var(--color-raised-strong);
	}

	.mc-x-editor {
		padding: var(--space-xs) 0;
	}

	/* The link picker: the station picker's shell (OperatorPicker). */
	.mc-x-picker {
		display: flex;
		flex-direction: column;
		max-height: calc(6 * var(--control-h));
		overflow-y: auto;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		background: var(--color-bg);
	}

	.mc-x-picker > .mc-x-empty {
		padding: var(--space-sm);
	}

	.mc-x-option {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h);
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-bottom: 1px solid var(--color-hairline);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		text-align: left;
		cursor: pointer;
	}

	.mc-x-option:last-child {
		border-bottom: none;
	}

	.mc-x-option:hover,
	.mc-x-option:focus-visible {
		background: var(--color-raised-strong);
	}

	.mc-x-note {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
	}

	.mc-x-note-meta {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: var(--space-xs);
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	.mc-x-note-text {
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.mc-tag {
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
	}

	.mc-x-foot {
		margin-top: var(--space-xs);
	}

	/* ---- Priority select and the in-place editor (M16) -------------------- */
	.mc-x-field {
		display: inline-flex;
		align-items: center;
		gap: var(--space-sm);
	}

	.mc-x-label--inline {
		flex: none;
		color: var(--color-text-muted);
	}

	/* The roster's .rr-select / .rr-input: 3:1 border, the row's height. */
	.mc-select,
	.mc-input {
		box-sizing: border-box;
		height: var(--control-h-row);
		padding: 0 var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
	}

	.mc-input {
		width: 100%;
		height: var(--control-h);
		font-size: var(--roster-t-body);
	}

	textarea.mc-input {
		height: auto;
		padding: var(--space-xs) var(--space-sm);
		resize: vertical;
		line-height: 1.4;
	}

	.mc-select:focus-visible,
	.mc-input:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: -1px;
		border-color: transparent;
	}

	.mc-input[aria-invalid='true'] {
		border-color: var(--color-error-text);
	}

	.mc-edit {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.mc-edit-field {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
	}

	.mc-edit-field .mc-x-label {
		color: var(--color-text-muted);
	}

	.mc-edit .mc-x-meta {
		margin: 0;
	}

	.mc-edit-error {
		margin: 0;
		font-size: var(--roster-t-meta);
		color: var(--color-error-text);
	}

	/* The one primary on an open editor: Save (roster review §3.5). */
	.btn-primary {
		background: var(--color-accent-strong);
		border-color: var(--color-accent-strong);
		color: var(--color-on-accent);
	}

	.btn-primary:hover:not([aria-disabled='true']):not(:disabled) {
		background: var(--color-accent-strong-hover);
		border-color: var(--color-accent-strong-hover);
	}

	/* ---- ⋯ menu (top layer) ----------------------------------------------- */
	.mc-menu {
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

	.mc-menu-item {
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

	.mc-menu-item:hover:not(:disabled),
	.mc-menu-item:focus-visible {
		background: var(--color-raised-strong);
	}

	.mc-menu-item:disabled {
		opacity: 0.55;
		cursor: default;
	}

	.mc-menu-item.danger {
		color: var(--color-error-text);
	}

	/* The ⋯ menu's Priority radios: a small heading, a check column. */
	.mc-menu-group {
		padding: var(--space-2xs) var(--space-sm);
		font-size: var(--roster-t-tag);
		font-weight: 600;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.mc-menu-check {
		width: 1em;
		flex-shrink: 0;
		text-align: center;
	}

	.mc-menu-sep {
		height: 1px;
		margin: var(--space-xs) 0;
		background: var(--color-hairline);
	}

	/* ---- Touch: 44 px targets --------------------------------------------- */
	@media (pointer: coarse) {
		.btn {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}

		.btn-icon {
			width: var(--control-h-coarse);
		}

		.mc-menu-item,
		.mc-x-option {
			min-height: var(--control-h-coarse);
		}

		.mc-edit-keys {
			display: none;
		}

		.mc-select,
		.mc-input {
			height: var(--control-h-coarse);
			font-size: 1rem;
		}

		.mc-x-tag,
		.mc-x-ident {
			min-height: var(--control-h-coarse);
		}

		.mc-x-tag-x {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}

		/* The title's hit area takes the row's top padding and the gap below,
		   without growing the row; the rest of the row also opens it. */
		.mc-title {
			position: relative;
		}

		.mc-title::after {
			content: '';
			position: absolute;
			inset: calc(-1 * var(--space-xs)) 0;
		}
	}

	/* ---- Narrow panel (phone, review §3.6): the title wraps to two lines,
	   place and stations take the full width under the pill, Note and ⋯ stay
	   at the end of the pill line. A row that needs a station gets the
	   roster's full-width action line instead: its why line, then Assign /
	   Note / ⋯ in equal widths (as RosterCard's .rr-actions--wide). Line 2
	   becomes one wrapping flex line: .mc-state lets its items join it. ---- */
	@container missions (max-width: 440px) {
		.mc-title-text {
			white-space: normal;
			display: -webkit-box;
			-webkit-line-clamp: 2;
			line-clamp: 2;
			-webkit-box-orient: vertical;
			overflow: hidden;
		}

		.mc-line2 {
			flex-wrap: wrap;
			row-gap: var(--space-xs);
			column-gap: var(--space-xs);
		}

		.mc-state {
			display: contents;
		}

		.mc-actions {
			order: 1;
			margin-left: auto;
		}

		.mc-info {
			order: 2;
		}

		.mc-why--narrow {
			display: flex;
			order: 3;
			flex-basis: 100%;
		}

		.mc-why--wide {
			display: none;
		}

		.mc-actions--wide {
			order: 4;
			flex-basis: 100%;
			margin-left: 0;
		}

		/* Equal widths: no padding to tip the share (labels are centred). */
		.mc-actions--wide > :global(*) {
			flex: 1;
			padding-inline: 0;
		}

		.mc-traffic {
			padding: 0 var(--space-xs);
		}

		.mc-info {
			flex-basis: 100%;
		}

		.mc-x-stations {
			gap: var(--space-sm);
		}

		/* A station: name over status and age, Unassign beside both. */
		.mc-x-station {
			display: grid;
			grid-template-columns: minmax(0, 1fr) auto;
			column-gap: var(--space-sm);
		}

		.mc-x-station > .mc-x-ident {
			justify-self: start;
		}

		.mc-x-station > .mc-x-state {
			margin-left: 0;
		}

		.mc-x-station > .btn {
			grid-column: 2;
			grid-row: 1 / span 2;
		}
	}
</style>
