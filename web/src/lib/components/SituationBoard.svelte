<script lang="ts">
	import { timeAgo } from '#lib/utils.js';
	import { api } from '#lib/api.js';
	import type { NetMission } from '#lib/types.js';
	import {
		activeNet, checkIns,
		activeMissions, recentSignificantEvents,
		pinnedNotes, hasCheckpoints,
	} from '#lib/stores/netcontrol.js';
	import type { AttentionItem } from '#lib/stores/netcontrol.js';
	import { wxInAreaAlerts, wxIsAcked, wxMuted, wxLinkStatus, netAttentionItems, ackAlert, openWxAlert } from '#lib/stores/wxAlerts.js';
	import { tierRank } from '#lib/wxAlertMeta.js';
	import { clock } from '#lib/wxAlertTime.js';
	import { rideMode } from '#lib/stores/ride.js';
	import { ageClock } from '#lib/stores/clock.js';
	import { showToast } from '#lib/stores/toast.js';
	import { canOperate } from '#lib/stores/session.js';
	import { attentionItemTone, attentionTone } from '#lib/rosterOrder.js';
	import { stationIdentity, trafficColor, trafficLabel, cssVar } from '#lib/rosterMeta.js';
	import { missionWhy, MISSION_WHY_TEXT_VAR, NEEDS_A_STATION, liveMissionsByNeed, missionTabCount } from '#lib/missionRow.js';
	import { missionElapsed, checkInsByMission } from '#lib/missionMeta.js';
	import { timelineIcon, timelineSummary } from '#lib/timelineMeta.js';
	import RouteProgressBar from './RouteProgressBar.svelte';
	import RideSituation from './RideSituation.svelte';
	import WxAlertRow from './WxAlertRow.svelte';
	import WxTierGlyph from './WxTierGlyph.svelte';
	import RosterIcon from './RosterIcon.svelte';

	let {
		onNavigateTab,
		onOpenMission,
		onFlyTo,
		isDesktop = false,
	}: {
		onNavigateTab: (tab: 'roster' | 'missions' | 'timeline', filter?: string) => void;
		/** A mission row opens that mission, expanded, on the Missions tab (review M21). */
		onOpenMission?: (id: string) => void;
		onFlyTo?: (lat: number, lon: number) => void;
		/** When true and bike-ride mode is active, the desktop ride strip already
		 * owns the route rail — suppress SituationBoard's own copy so there is
		 * never a second one on screen (spec §0). */
		isDesktop?: boolean;
	} = $props();

	// Roster reasons plus weather, one item per station (stores/wxAlerts.ts
	// netAttentionItems): the same list the metrics bar's Attention counts.
	let mergedAttention = $derived($netAttentionItems);
	// Red only when a row is Missing, emergency or overdue; amber otherwise
	// (the roster's Needs attention count and the Attention metric agree).
	let attnTone = $derived(attentionTone(mergedAttention, $ageClock));

	// Advisory and up, IN the watch area — the standalone Weather section
	// below "Needs attention" (UX §8.2). Statements are noise for a net.
	let wxRows = $derived($wxInAreaAlerts.filter((a) => tierRank(a.tier) <= tierRank('advisory')));
	let wxHasWarning = $derived(wxRows.some((a) => a.tier === 'warning'));

	let activeCount = $derived($checkIns.filter((ci) => ci.status !== 'released').length);
	// One pass over the roster for every mission row (review F29).
	let opsByMission = $derived(checkInsByMission($checkIns));
	const stationsOn = (id: string) => opsByMission.get(id)?.length ?? 0;
	// The waiting missions first (review M3): Needs a station, then Working,
	// each in the one mission order. Reorders only on assign / unassign / close.
	let sbMissions = $derived(liveMissionsByNeed($activeMissions, stationsOn));
	// "2 need a station" beside the heading, in the Missions tab count's tone.
	let sbWaiting = $derived(missionTabCount($activeMissions, stationsOn, $ageClock));

	async function handleAttentionAction(item: AttentionItem) {
		if (!$activeNet) return;
		const ci = item.checkIn;
		switch (item.reason) {
			case 'missing':
				if (ci.lat != null && ci.lon != null) {
					onFlyTo?.(ci.lat, ci.lon);
				}
				onNavigateTab('roster', 'missing');
				break;
			case 'emergency':
				onNavigateTab('roster', 'missing');
				break;
			case 'weather':
				if (ci.lat != null && ci.lon != null) {
					onFlyTo?.(ci.lat, ci.lon);
				}
				onNavigateTab('roster');
				break;
			case 'stale':
				onNavigateTab('roster', 'stale');
				break;
			case 'rollcall':
				try {
					await api.recordRollCallResponse($activeNet.id, ci.id);
					showToast(`${ci.callsign} answered the roll call`, 'success');
				} catch (e) {
					console.error('Roll call response failed:', e);
					showToast(`Could not record ${ci.callsign}'s roll-call answer`, 'error');
				}
				break;
		}
	}

	function handleMissionClick(m: NetMission) {
		if (onOpenMission) onOpenMission(m.id);
		else onNavigateTab('missions');
	}

	function handleViewTimeline() {
		onNavigateTab('timeline');
	}
</script>

<div class="sitboard">
	<!-- NEEDS ATTENTION -->
	{#if mergedAttention.length > 0}
		<section class="sb-section sb-attention" class:sb-attention-alert={attnTone === 'alert'}>
			<h3 class="sb-heading sb-heading-{attnTone}">
				<RosterIcon name="warning" size={14} />
				Needs attention
				<span class="sb-count">{mergedAttention.length}</span>
			</h3>
			<div class="sb-items">
				{#each mergedAttention as item (item.checkIn.id + item.reason)}
					{@const tone = attentionItemTone(item, $ageClock)}
					{@const id = stationIdentity(item.checkIn, $rideMode)}
					<div class="attn-item attn-{tone}">
						<span class="attn-icon">
							<RosterIcon name={item.reason === 'weather' ? 'storm' : 'warning'} size={14} />
						</span>
						<div class="attn-info">
							<span class="attn-primary" class:attn-mono={id.primaryIsCallsign}>{id.primary}</span>
							{#if id.secondary}
								<span class="attn-secondary" class:attn-mono={!id.primaryIsCallsign}>{id.secondary}</span>
							{/if}
							<span class="attn-detail">{item.detail}</span>
						</div>
						{#if item.reason !== 'rollcall' || $canOperate}
						<button
							class="btn"
							aria-label="{item.action} {id.primary}{id.secondary ? ` (${id.secondary})` : ''}: {item.detail}"
							onclick={() => handleAttentionAction(item)}
						>
							{item.action}
						</button>
						{/if}
					</div>
				{/each}
			</div>
		</section>
	{:else if activeCount > 0}
		<section class="sb-section sb-all-clear">
			<div class="all-clear-indicator">
				<RosterIcon name="check" size={18} />
				<span>All clear</span>
			</div>
		</section>
	{/if}

	<!-- WEATHER -->
	{#if wxRows.length > 0 || $wxLinkStatus.state === 'down'}
		<section class="sb-section sb-weather">
			<h3 class="sb-heading" class:sb-heading-alert={wxHasWarning}>
				<WxTierGlyph tier={wxHasWarning ? 'warning' : 'watch'} size={14} />
				Weather &middot; NWS &middot; {clock($wxLinkStatus.lastSuccessAt)}
				<span class="sb-count">{wxRows.length}</span>
			</h3>
			<div class="sb-items" role="list">
				{#if $wxLinkStatus.state === 'down'}
					<div class="attn-item attn-alert">
						<span class="attn-icon"><RosterIcon name="storm" size={14} /></span>
						<span class="attn-detail">NWS link down since {clock($wxLinkStatus.lastSuccessAt)} — new warnings will NOT arrive</span>
					</div>
				{/if}
				{#each wxRows as a (a.id)}
					<WxAlertRow alert={a} acked={$wxIsAcked(a)} muted={$wxMuted.has(a.id)} compact onOpen={openWxAlert} onAck={ackAlert} />
				{/each}
			</div>
		</section>
	{/if}

	<!-- RIDE STATUS (bike-ride profile nets) -->
	{#if $rideMode}
		<RideSituation />
	{/if}

	<!-- ROUTE PROGRESS -->
	{#if $hasCheckpoints && !($rideMode && isDesktop)}
		<RouteProgressBar {onFlyTo} onNavigateTab={() => onNavigateTab('roster')} />
	{/if}

	<!-- ACTIVE MISSIONS -->
	{#if $activeMissions.length > 0}
		<section class="sb-section">
			<h3 class="sb-heading">
				<RosterIcon name="flag" size={14} />
				Active missions
				<span class="sb-count">{$activeMissions.length}</span>
				{#if sbWaiting.count > 0}
					<span class="sb-waiting sb-waiting--{sbWaiting.tone}" title={sbWaiting.label}>· {sbWaiting.count} need{sbWaiting.count === 1 ? 's' : ''} a station</span>
				{/if}
			</h3>
			<div class="sb-items">
				{#each sbMissions as mission (mission.id)}
					{@const ops = opsByMission.get(mission.id) ?? []}
					<button class="mission-item" onclick={() => handleMissionClick(mission)}>
						<span class="mission-prio-dot" style="background: {trafficColor(mission.priority)}" title="{trafficLabel(mission.priority)} priority"></span>
						<div class="mission-info">
							<div class="mission-title-row">
								<span class="mission-title">{mission.title}</span>
								{#if ops.length > 0}
									<!-- Unassigned rows say how long they have waited on the why line below; the age is not repeated here. -->
									<span class="mission-meta">{ops.length} assigned &middot; {missionElapsed(mission, $ageClock)}</span>
								{/if}
							</div>
							{#if ops.length > 0}
								<span class="mission-ops">
									{#each ops as o, i (o.callsign)}
										{@const oid = stationIdentity(o, $rideMode)}
										{#if i > 0}<span aria-hidden="true">{" \u00B7 "}</span>{/if}<span class:mono={oid.primaryIsCallsign}>{oid.primary}</span>{#if oid.secondary}&nbsp;<span class="mission-op-alt" class:mono={!oid.primaryIsCallsign}>{oid.secondary}</span>{/if}
									{/each}
								</span>
							{:else}
								{@const why = missionWhy(mission, 0, $ageClock)}
								<!-- The Missions tab's wording and tone (lib/missionRow.ts): red for an Emergency, amber once late. -->
								<span class="mission-warning" style="color: {cssVar(MISSION_WHY_TEXT_VAR[why?.tone ?? 'neutral'])}"><RosterIcon name="warning" size={12} />{why?.text ?? NEEDS_A_STATION}</span>
							{/if}
						</div>
					</button>
				{/each}
			</div>
		</section>
	{/if}

	<!-- PINNED NOTES -->
	{#if $pinnedNotes.length > 0}
		<section class="sb-section">
			<h3 class="sb-heading">
				<RosterIcon name="pin" size={14} />
				Pinned notes
				<span class="sb-count">{$pinnedNotes.length}</span>
			</h3>
			<div class="sb-items">
				{#each $pinnedNotes as note (note.id)}
					<div class="note-item">
						<span class="note-pin-icon"><RosterIcon name="pin" size={14} /></span>
						<div class="note-info">
							<span class="note-content">{note.content}</span>
							<span class="note-author">{note.authorName} &middot; {timeAgo(note.createdAt)}</span>
						</div>
					</div>
				{/each}
			</div>
		</section>
	{/if}

	<!-- RECENT ACTIVITY -->
	{#if $recentSignificantEvents.length > 0}
		<section class="sb-section">
			<h3 class="sb-heading">
				<svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
					<circle cx="12" cy="12" r="10"/>
					<polyline points="12 6 12 12 16 14"/>
				</svg>
				Recent activity
			</h3>
			<div class="sb-items">
				{#each $recentSignificantEvents as evt (evt.id)}
					<div class="activity-item">
						<span class="activity-icon"><RosterIcon name={timelineIcon(evt.type, evt.summary)} size={14} /></span>
						<span class="activity-summary">{timelineSummary(evt.type, evt.summary)}</span>
						<span class="activity-time">{timeAgo(evt.createdAt)}</span>
					</div>
				{/each}
			</div>
			<div class="sb-footer">
				<button class="btn" onclick={handleViewTimeline}>View full log</button>
			</div>
		</section>
	{/if}

	<!-- Empty state when net is open but nothing is happening yet -->
	{#if mergedAttention.length === 0 && wxRows.length === 0 && $wxLinkStatus.state !== 'down' && $activeMissions.length === 0 && $pinnedNotes.length === 0 && $recentSignificantEvents.length === 0 && activeCount === 0}
		<div class="sb-empty">
			<p>No activity yet. Check in stations to get started.</p>
		</div>
	{/if}
</div>

<style>
	/* Same rules as the roster (review §3.5): tokens only, the four-size type
	   scale, three button variants, red only for Missing / emergency / overdue,
	   the accent only for focus. */
	.sitboard {
		display: flex;
		flex-direction: column;
	}

	.sb-section {
		border-bottom: 1px solid var(--color-hairline);
	}

	/* Caps for group headers only (§3.5 copy). */
	.sb-heading {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		font-size: var(--roster-t-tag);
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: var(--roster-tag-tracking);
		color: var(--color-text-muted);
		padding: var(--space-sm) var(--space-md);
		margin: 0;
	}

	.sb-heading-alert {
		color: var(--color-error-text);
	}

	.sb-heading-caution {
		color: var(--color-warning);
	}

	.sb-count {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 18px;
		height: 18px;
		padding: 0 var(--space-xs);
		border-radius: var(--radius-full);
		background: var(--color-raised-strong);
		color: var(--color-text);
		font-size: var(--roster-t-tag);
		font-variant-numeric: tabular-nums;
		letter-spacing: 0;
	}

	.sb-items {
		display: flex;
		flex-direction: column;
	}

	/* Needs attention: the slow pulse is kept for a red list only. */
	.sb-attention-alert {
		animation: pulse-attention 3s ease-in-out infinite;
	}

	@keyframes pulse-attention {
		0%, 100% { background: transparent; }
		50% { background: var(--status-missing-soft); }
	}

	@media (prefers-reduced-motion: reduce) {
		.sb-attention-alert { animation: none; }
	}

	.attn-item {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		border-top: 1px solid var(--color-hairline);
		/* The roster's status edge: red for alert rows, amber for caution. */
		border-left: var(--roster-edge-w) solid transparent;
		padding-left: calc(var(--space-md) - var(--roster-edge-w));
		transition: background var(--duration-fast);
	}

	.attn-item:first-child {
		border-top: none;
	}

	.attn-item:hover {
		background: var(--color-raised);
	}

	.attn-alert {
		border-left-color: var(--color-error);
	}

	.attn-caution {
		border-left-color: var(--color-warning);
	}

	.attn-icon {
		display: inline-flex;
		flex-shrink: 0;
	}

	.attn-alert .attn-icon {
		color: var(--color-error-text);
	}

	.attn-caution .attn-icon {
		color: var(--color-warning);
	}

	.attn-info {
		flex: 1;
		display: flex;
		align-items: baseline;
		column-gap: var(--space-sm);
		min-width: 0;
		flex-wrap: wrap;
	}

	/* Identity as on a roster row: callsign monospace 700, tactical call
	   --color-text 600 with no quotes and no accent (review F4, F19). */
	.attn-primary {
		font-size: var(--roster-t-body);
		font-weight: 700;
		color: var(--color-text);
	}

	.attn-secondary {
		font-size: var(--roster-t-body);
		font-weight: 600;
		color: var(--color-text);
	}

	.attn-mono {
		font-family: monospace;
	}

	.attn-primary.attn-mono {
		font-size: var(--roster-t-call);
	}

	.attn-secondary.attn-mono {
		color: var(--color-text-muted);
		font-weight: 400;
	}

	.attn-detail {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	/* ---- Buttons: the roster's default variant (review §3.5) ---- */
	.btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		height: var(--control-h);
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
		transition: background var(--duration-fast);
	}

	.btn:hover {
		background: var(--color-raised-strong);
	}

	.btn:focus-visible,
	.mission-item:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	@media (pointer: coarse) {
		.btn {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}
	}

	/* All clear */
	.all-clear-indicator {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		font-size: var(--roster-t-body);
		color: var(--color-success);
		font-weight: 600;
	}

	/* Active missions */
	.mission-item {
		display: flex;
		align-items: flex-start;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		background: none;
		border: none;
		border-top: 1px solid var(--color-hairline);
		color: var(--color-text);
		text-align: left;
		cursor: pointer;
		transition: background var(--duration-fast);
		width: 100%;
		min-height: 44px;
		font: inherit;
	}

	.mission-item:first-child {
		border-top: none;
	}

	.mission-item:hover {
		background: var(--color-raised);
	}

	.mission-prio-dot {
		width: 10px;
		height: 10px;
		border-radius: var(--radius-full);
		flex-shrink: 0;
		margin-top: var(--space-xs);
	}

	.mission-info {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
	}

	.mission-title-row {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-sm);
	}

	.mission-title {
		font-size: var(--roster-t-body);
		font-weight: 600;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.mission-meta {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
		white-space: nowrap;
		flex-shrink: 0;
		font-variant-numeric: tabular-nums;
	}

	/* Each operator: the leading name, then the other name muted (the
	   roster's identity rule). Callsigns are monospace, tactical calls not. */
	.mission-ops {
		font-size: var(--roster-t-meta);
		color: var(--color-text);
	}

	.mission-ops .mono {
		font-family: monospace;
	}

	.mission-op-alt {
		color: var(--color-text-muted);
	}

	/* The waiting count beside the heading: sentence case, the why line's tones. */
	.sb-waiting {
		text-transform: none;
		letter-spacing: normal;
		font-weight: 600;
		color: var(--color-text-muted);
	}
	.sb-waiting--caution { color: var(--color-warning); }
	.sb-waiting--alert { color: var(--color-error-text); }

	.mission-warning {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		font-size: var(--roster-t-meta);
		font-weight: 600;
	}

	/* Pinned notes */
	.note-item {
		display: flex;
		align-items: flex-start;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		border-top: 1px solid var(--color-hairline);
	}

	.note-item:first-child {
		border-top: none;
	}

	.note-pin-icon {
		display: inline-flex;
		flex-shrink: 0;
		color: var(--color-text-muted);
		padding-top: var(--space-2xs);
	}

	.note-info {
		display: flex;
		flex-direction: column;
		gap: var(--space-2xs);
		min-width: 0;
	}

	.note-content {
		font-size: var(--roster-t-body);
		line-height: 1.4;
	}

	.note-author {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}

	/* Recent activity */
	.activity-item {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-xs) var(--space-md);
		border-top: 1px solid var(--color-hairline);
		font-size: var(--roster-t-meta);
	}

	.activity-item:first-child {
		border-top: none;
	}

	.activity-icon {
		display: inline-flex;
		flex-shrink: 0;
		color: var(--color-text-muted);
	}

	.activity-summary {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--color-text);
	}

	.activity-time {
		color: var(--color-text-muted);
		white-space: nowrap;
		flex-shrink: 0;
		font-variant-numeric: tabular-nums;
	}

	.sb-footer {
		display: flex;
		justify-content: flex-end;
		padding: var(--space-sm) var(--space-md);
		border-top: 1px solid var(--color-hairline);
	}

	/* Empty state */
	.sb-empty {
		padding: var(--space-lg) var(--space-md);
		text-align: center;
		color: var(--color-text-muted);
		font-size: var(--roster-t-body);
	}
</style>
