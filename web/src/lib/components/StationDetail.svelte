<script lang="ts">
	import { onMount, tick } from 'svelte';
	import APRSIcon from './APRSIcon.svelte';
	import MessageBubble from './MessageBubble.svelte';
	import MessageCompose from './MessageCompose.svelte';
	import { api } from '#lib/api.js';
	import { stations } from '#lib/stores/stations.js';
	import { conversations, loadMessages, markConversationRead } from '#lib/stores/messages.js';
	import { canOperate, canPlot } from '#lib/stores/session.js';
	import { getTacticalAlias, tacticalAliases } from '#lib/stores/tactical.js';
	import { symbolInfo } from '#lib/symbols.js';
	import { timeAgo, formatCoord, formatSpeed, formatAltitude, formatCourse, stationDisplayName } from '#lib/utils.js';
	import { weatherUnits } from '#lib/stores/weather.js';
	import { formatTemp as fmtTemp, formatWindSpeed as fmtWind, formatPressure as fmtPressure, formatRain as fmtRain, pressureLabel } from '#lib/units.js';
	import type { Station } from '#lib/types.js';
	import type { DetailTab } from '#lib/stores/ui.js';
	import { phoneBook } from '#lib/stores/tailgate.js';
	import PhoneChip from './tailgate/PhoneChip.svelte';
	import CallButton from './tailgate/CallButton.svelte';
	import { activeNet } from '#lib/stores/netcontrol.js';

	let {
		stationKey,
		activeTab = 'info',
		visible = true,
		onTabChange,
		onClose,
		onBack,
		onFlyTo,
		onDistance
	}: {
		stationKey: string;
		activeTab?: DetailTab;
		/**
		 * False when this panel is mounted but not actually on screen — the
		 * mobile bottom sheet keeps its children mounted and only slides them
		 * out of view. Messages are only marked read while genuinely visible.
		 */
		visible?: boolean;
		onTabChange?: (tab: DetailTab) => void;
		onClose?: () => void;
		onBack?: () => void;
		onFlyTo?: (lat: number, lon: number) => void;
		/**
		 * Measure along-course distance from this station's last known position.
		 * The discoverable twin of the map long-press, for anyone who arrived
		 * here from a list rather than from the map.
		 */
		onDistance?: (stationKey: string, lat: number, lon: number, label: string) => void;
	} = $props();

	// Tailgate phone for a station that is a matched check-in or one of its
	// tracked devices (#129); null when the net isn't linked or no match.
	let stationPhone = $derived($phoneBook.forStation(stationKey));

	let station = $state<Station | null>(null);
	let loaded = $state(false);
	let scrollEl = $state<HTMLDivElement>(undefined!);

	// Tactical alias state
	let tacAlias = $derived($getTacticalAlias(stationKey));
	let editingAlias = $state(false);
	let aliasInput = $state('');

	function startEditAlias() {
		aliasInput = tacAlias ?? '';
		editingAlias = true;
	}

	async function saveAlias() {
		const val = aliasInput.trim();
		editingAlias = false;
		if (!val) {
			// Delete alias if cleared
			if (tacAlias) {
				try {
					await api.deleteTacticalAlias(stationKey);
					tacticalAliases.update((m) => {
						const next = new Map(m);
						next.delete(stationKey);
						return next;
					});
				} catch { /* ignore */ }
			}
			return;
		}
		try {
			const result = await api.setTacticalAlias(stationKey, val);
			tacticalAliases.update((m) => {
				const next = new Map(m);
				next.set(result.callsign, result);
				return next;
			});
		} catch { /* ignore */ }
	}

	function cancelEditAlias() {
		editingAlias = false;
	}

	function handleAliasKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter') saveAlias();
		if (e.key === 'Escape') cancelEditAlias();
	}

	function autofocus(node: HTMLInputElement) {
		node.focus();
		node.select();
	}

	let convo = $derived($conversations.get(stationKey));
	let messages = $derived(convo?.messages ?? []);

	// Whether this is an unknown station (not heard yet)
	let unknownStation = $derived(loaded && !station);

	$effect(() => {
		// Try store first, fall back to API
		const fromStore = $stations.get(stationKey);
		if (fromStore) {
			station = fromStore;
		}
	});

	onMount(async () => {
		const fromStore = $stations.get(stationKey) ?? null;
		if (fromStore) {
			station = fromStore;
			loaded = true;
		} else {
			try {
				station = await api.station(stationKey);
			} catch {
				// Station not heard yet — that's fine, we can still message them
			}
			loaded = true;
		}
	});

	$effect(() => {
		if (activeTab === 'messages' && stationKey) {
			loadMessages(stationKey);
		}
	});

	// Whether the browser tab itself is in front. Without this, a backgrounded
	// tab left on a thread would silently swallow the badge for every message
	// that arrived while the operator was looking at something else.
	let tabVisible = $state(true);
	onMount(() => {
		if (typeof document === 'undefined') return;
		const sync = () => { tabVisible = document.visibilityState === 'visible'; };
		sync();
		document.addEventListener('visibilitychange', sync);
		return () => document.removeEventListener('visibilitychange', sync);
	});

	// Viewing the thread is what marks it read. Reading convo?.unreadCount here
	// registers it as a dependency, so this also fires when a new message lands
	// while the thread is already open. The unread > 0 guard keeps it loop-free:
	// markConversationRead zeroes the count, the effect re-runs and returns.
	//
	// `visible` and `tabVisible` are dependencies too, so collapsing the mobile
	// sheet or backgrounding the tab stops marking read, and coming back marks
	// whatever accumulated meanwhile.
	$effect(() => {
		if (!visible || !tabVisible) return;
		if (activeTab !== 'messages' || !stationKey) return;
		if ((convo?.unreadCount ?? 0) <= 0) return;
		markConversationRead(stationKey);
	});

	$effect(() => {
		if (messages.length && activeTab === 'messages') {
			tick().then(() => {
				scrollEl?.scrollTo({ top: scrollEl.scrollHeight });
			});
		}
	});

	let displayName = $derived(station ? stationDisplayName(station.callsign, station.ssid) : stationKey);
	let info = $derived(station ? symbolInfo(station.symbol) : null);

	function handleFlyTo() {
		if (station?.position) {
			onFlyTo?.(station.position.lat, station.position.lon);
		}
	}

	function handleDistance() {
		if (station?.position) {
			onDistance?.(stationKey, station.position.lat, station.position.lon, tacAlias || stationKey);
		}
	}

	function handleMessage() {
		onTabChange?.('messages');
	}

	const tabs: { key: DetailTab; label: string }[] = [
		{ key: 'info', label: 'Info' },
		{ key: 'messages', label: 'Messages' },
		{ key: 'track', label: 'Track' }
	];
</script>

<div class="station-detail">
	{#if !loaded}
		<div class="loading">Loading...</div>
	{:else if unknownStation}
		<!-- Unknown station: show header + messages only -->
		<div class="detail-header">
			{#if onBack}
				<button class="back-btn" onclick={onBack} aria-label="Back to conversations">
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none">
						<path d="M10 12L6 8l4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
			{/if}
			<div class="unknown-icon">?</div>
			<div class="header-text">
				<span class="callsign">{stationKey}</span>
				<span class="symbol-label">Not yet heard</span>
			</div>
		</div>

		<div class="tab-content messages-tab">
			<div class="message-area" bind:this={scrollEl}>
				{#if messages.length === 0}
					<p class="empty">No messages yet. Send the first one below.</p>
				{:else}
					{#each messages as msg (msg.id)}
						<MessageBubble message={msg} />
					{/each}
				{/if}
			</div>
			{#if $canOperate}
				<MessageCompose to={stationKey} onSent={() => {}} />
			{:else}
				<p class="role-hint">Operator role required to send messages</p>
			{/if}
		</div>
	{:else if station}
		<div class="detail-header">
			{#if onBack}
				<button class="back-btn" onclick={onBack} aria-label="Back to conversations">
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none">
						<path d="M10 12L6 8l4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
			{/if}
			<APRSIcon symbol={station.symbol} size={36} />
			<div class="header-text">
				{#if editingAlias}
					<div class="alias-edit">
						<input
							type="text"
							class="alias-input"
							bind:value={aliasInput}
							onkeydown={handleAliasKeydown}
							onblur={saveAlias}
							placeholder="Tactical alias..."
							use:autofocus
						/>
					</div>
				{:else if tacAlias}
					<span class="tac-alias">
						{tacAlias}
						{#if $canPlot}
							<button class="alias-edit-btn" onclick={startEditAlias} title="Edit tactical alias">&#9998;</button>
						{/if}
					</span>
					<span class="callsign secondary">{displayName}</span>
				{:else}
					<span class="callsign">
						{displayName}
						{#if $canPlot}
							<button class="alias-edit-btn" onclick={startEditAlias} title="Set tactical alias">&#9998;</button>
						{/if}
					</span>
				{/if}
				{#if info && !editingAlias}
					<span class="symbol-label">{info.label}</span>
				{/if}
			</div>
			<span class="last-heard">{timeAgo(station.lastHeard)}</span>
		</div>
		{#if stationPhone}
			<div class="phone-row">
				<PhoneChip chip={stationPhone} size="row" />
				<CallButton chip={stationPhone} netId={$activeNet?.id ?? ''} />
			</div>
		{/if}

		<div class="tab-bar" role="tablist">
			{#each tabs as tab}
				<button
					role="tab"
					class="tab"
					class:active={activeTab === tab.key}
					aria-selected={activeTab === tab.key}
					onclick={() => onTabChange?.(tab.key)}
				>
					{tab.label}
				</button>
			{/each}
		</div>

		{#if activeTab === 'info'}
			<div class="tab-content">
				{#if station.position}
					<div class="info-card">
						<h3>Position</h3>
						<div class="info-row">
							<span class="label">Coordinates</span>
							<span>{formatCoord(station.position.lat, station.position.lon)}</span>
						</div>
						{#if station.position.altitude}
							<div class="info-row">
								<span class="label">Altitude</span>
								<span>{formatAltitude(station.position.altitude, $weatherUnits)}</span>
							</div>
						{/if}
						{#if station.position.speed}
							<div class="info-row">
								<span class="label">Speed</span>
								<span>{formatSpeed(station.position.speed, $weatherUnits)}</span>
							</div>
						{/if}
						{#if station.position.course}
							<div class="info-row">
								<span class="label">Course</span>
								<span>{formatCourse(station.position.course)}</span>
							</div>
						{/if}
					</div>
				{/if}

				{#if station.weather}
					{@const wx = station.weather}
					<div class="info-card wx-card">
						<h3>Weather</h3>
						{#if wx.temperature !== undefined}
							<div class="info-row">
								<span class="label">Temperature</span>
								<span class="wx-val">{fmtTemp(wx.temperature, $weatherUnits)}</span>
							</div>
						{/if}
						{#if wx.windDir !== undefined || wx.windSpeed !== undefined}
							<div class="info-row">
								<span class="label">Wind</span>
								<span class="wx-val">
									{#if wx.windDir !== undefined}
										{@const dirs = ['N','NNE','NE','ENE','E','ESE','SE','SSE','S','SSW','SW','WSW','W','WNW','NW','NNW']}
										{dirs[Math.round(wx.windDir / 22.5) % 16]}
									{/if}
									{#if wx.windSpeed !== undefined}
										{fmtWind(wx.windSpeed, $weatherUnits)}
									{/if}
								</span>
							</div>
						{/if}
						{#if wx.windGust !== undefined}
							<div class="info-row">
								<span class="label">Gust</span>
								<span class="wx-val">{fmtWind(wx.windGust, $weatherUnits)}</span>
							</div>
						{/if}
						{#if wx.humidity !== undefined}
							<div class="info-row">
								<span class="label">Humidity</span>
								<span class="wx-val">{wx.humidity}%</span>
							</div>
						{/if}
						{#if wx.pressure !== undefined}
							<div class="info-row">
								<span class="label">Pressure</span>
								<span class="wx-val">{fmtPressure(wx.pressure, $weatherUnits)} {pressureLabel($weatherUnits)}</span>
							</div>
						{/if}
						{#if wx.rain1h !== undefined}
							<div class="info-row">
								<span class="label">Rain (1h)</span>
								<span class="wx-val">{fmtRain(wx.rain1h, $weatherUnits)}</span>
							</div>
						{/if}
						{#if wx.rain24h !== undefined}
							<div class="info-row">
								<span class="label">Rain (24h)</span>
								<span class="wx-val">{fmtRain(wx.rain24h, $weatherUnits)}</span>
							</div>
						{/if}
						{#if wx.luminosity !== undefined}
							<div class="info-row">
								<span class="label">Luminosity</span>
								<span class="wx-val">{wx.luminosity} W/m²</span>
							</div>
						{/if}
					</div>
				{/if}

				<div class="info-card">
					<h3>Info</h3>
					<div class="info-row">
						<span class="label">Source</span>
						<span>{station.source}</span>
					</div>
					{#if station.comment}
						<div class="info-row">
							<span class="label">Comment</span>
							<span>{station.comment}</span>
						</div>
					{/if}
					<div class="info-row">
						<span class="label">Track Points</span>
						<span>{station.track?.length ?? 0}</span>
					</div>
				</div>

				<div class="actions">
					{#if station.position}
						<button class="btn" onclick={handleFlyTo}>Fly To</button>
						<button
							class="btn btn-secondary"
							onclick={handleDistance}
							title="Measure along-course distance from this station"
						>Distance</button>
					{/if}
					<button class="btn btn-secondary" onclick={handleMessage}>Message</button>
				</div>
			</div>
		{:else if activeTab === 'messages'}
			<div class="tab-content messages-tab">
				<div class="message-area" bind:this={scrollEl}>
					{#if messages.length === 0}
						<p class="empty">No messages yet. Send the first one below.</p>
					{:else}
						{#each messages as msg (msg.id)}
							<MessageBubble message={msg} />
						{/each}
					{/if}
				</div>
				{#if $canOperate}
					<MessageCompose to={stationKey} onSent={() => {}} />
				{:else}
					<p class="role-hint">Operator role required to send messages</p>
				{/if}
			</div>
		{:else if activeTab === 'track'}
			<div class="tab-content">
				{#if station.track && station.track.length > 0}
					<div class="track-list">
						{#each station.track.slice().reverse().slice(0, 50) as tp}
							<div class="track-row">
								<span class="coords">{formatCoord(tp.lat, tp.lon)}</span>
								{#if tp.speed && tp.speed > 1}
									<span class="track-speed">{formatSpeed(tp.speed, $weatherUnits)}</span>
								{/if}
								{#if tp.course && tp.course > 0}
									<span class="track-course" title={formatCourse(tp.course)}>
										<span class="course-arrow" style="display:inline-block;transform:rotate({tp.course}deg)">&#x2191;</span>
									</span>
								{/if}
								<span class="time">{timeAgo(tp.time)}</span>
							</div>
						{/each}
					</div>
				{:else}
					<p class="empty">No track history available.</p>
				{/if}
			</div>
		{/if}
	{/if}
</div>

<style>
	.station-detail {
		display: flex;
		flex-direction: column;
		height: 100%;
	}

	.back-btn {
		display: flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: 28px;
		height: 28px;
		padding: 0;
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		cursor: pointer;
	}

	.back-btn:hover {
		color: var(--color-accent);
	}

	.detail-header {
		display: flex;
		align-items: center;
		gap: 0.75rem;
		padding: var(--space-md);
		border-bottom: 1px solid var(--color-primary);
		flex-shrink: 0;
	}

	.phone-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-sm);
		padding: var(--space-xs) var(--space-md);
		border-bottom: 1px solid var(--color-primary);
		min-width: 0;
		flex-shrink: 0;
	}

	.header-text {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.callsign {
		font-weight: 600;
		font-family: monospace;
		font-size: 1.1rem;
	}

	.symbol-label {
		font-size: 0.8rem;
		color: var(--color-text-muted);
	}

	.last-heard {
		margin-left: auto;
		font-size: 0.8rem;
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	.tab-bar {
		display: flex;
		border-bottom: 1px solid var(--color-primary);
		flex-shrink: 0;
	}

	.tab {
		flex: 1;
		padding: 0.6rem 0;
		background: none;
		border: none;
		border-bottom: 2px solid transparent;
		color: var(--color-text-muted);
		font-size: 0.85rem;
		font-weight: 500;
		cursor: pointer;
		transition: color var(--duration-fast), border-color var(--duration-fast);
	}

	.tab:hover {
		color: var(--color-text);
	}

	.tab.active {
		color: var(--color-accent);
		border-bottom-color: var(--color-accent);
	}

	.tab-content {
		flex: 1;
		overflow-y: auto;
		padding: var(--space-md);
	}

	.messages-tab {
		display: flex;
		flex-direction: column;
		padding: 0;
	}

	.message-area {
		flex: 1;
		overflow-y: auto;
		padding: var(--space-md);
		display: flex;
		flex-direction: column;
	}

	.info-card {
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
		padding: 0.75rem;
		margin-bottom: 0.75rem;
	}

	.info-card.wx-card .wx-val {
		font-family: monospace;
		font-weight: 600;
	}

	.info-card h3 {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: 0.05em;
		margin-bottom: 0.5rem;
	}

	.info-row {
		display: flex;
		justify-content: space-between;
		padding: 0.3rem 0;
		font-size: 0.85rem;
	}

	.info-row + .info-row {
		border-top: 1px solid var(--color-primary);
	}

	.info-row .label {
		color: var(--color-text-muted);
	}

	.actions {
		display: flex;
		gap: 0.5rem;
	}

	.btn {
		padding: 0.45rem 1rem;
		border-radius: var(--radius-sm);
		font-size: 0.85rem;
		font-weight: 600;
		background: var(--color-accent);
		color: white;
		border: none;
		cursor: pointer;
	}

	.btn-secondary {
		background: var(--color-primary);
		color: var(--color-text);
	}

	.track-list {
		max-height: 100%;
	}

	.track-row {
		display: flex;
		justify-content: space-between;
		padding: 0.25rem 0;
		font-size: 0.8rem;
		font-family: monospace;
	}

	.track-row + .track-row {
		border-top: 1px solid var(--color-primary);
	}

	.track-row .time {
		color: var(--color-text-muted);
	}

	.track-speed {
		color: var(--color-accent, #4dabf7);
		font-size: 0.75rem;
		white-space: nowrap;
	}

	.track-course {
		font-size: 0.75rem;
	}

	.course-arrow {
		color: var(--color-accent, #4dabf7);
		line-height: 1;
	}

	.unknown-icon {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 36px;
		height: 36px;
		border-radius: 50%;
		background: var(--color-primary);
		color: var(--color-text-muted);
		font-weight: 700;
		font-family: monospace;
		font-size: 1rem;
		flex-shrink: 0;
	}

	.loading, .empty {
		padding: 2rem;
		text-align: center;
		color: var(--color-text-muted);
		font-size: 0.85rem;
	}

	.role-hint {
		padding: 0.75rem var(--space-md);
		text-align: center;
		color: var(--color-text-muted);
		font-size: 0.8rem;
		font-style: italic;
		border-top: 1px solid var(--color-primary);
	}

	.tac-alias {
		font-weight: 600;
		font-size: 1.1rem;
		color: var(--color-accent);
		display: flex;
		align-items: center;
		gap: 0.35rem;
	}

	.callsign.secondary {
		font-size: 0.85rem;
		color: var(--color-text-muted);
		font-weight: 400;
	}

	.alias-edit-btn {
		background: none;
		border: none;
		color: var(--color-text-muted);
		cursor: pointer;
		font-size: 0.85rem;
		padding: 0 2px;
		line-height: 1;
		opacity: 0.5;
		transition: opacity var(--duration-fast);
	}

	.alias-edit-btn:hover {
		opacity: 1;
		color: var(--color-accent);
	}

	.alias-edit {
		display: flex;
		align-items: center;
		gap: 0.25rem;
	}

	.alias-input {
		padding: 0.2rem 0.4rem;
		background: var(--color-surface);
		border: 1px solid var(--color-accent);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.95rem;
		font-family: monospace;
		font-weight: 600;
		outline: none;
		width: 100%;
		max-width: 180px;
	}
</style>
