import { writable, derived, get } from 'svelte/store';
import type { Net, NetCheckIn, NetMission, NetEvent, NetNote, StationCategory, Annotation, CheckpointWithPassages, CheckpointPassage } from '#lib/types.js';
import { api } from '#lib/api.js';
import { isMissionClosed } from '#lib/missionMeta.js';
import { sortMissions } from '#lib/missionRow.js';
import { wsClient } from './stations';
import { annotations, annotationList } from './annotations';
import { ageClock } from './clock';
import { computeNetMetrics, attentionItemsAt } from '#lib/rosterOrder.js';

export const activeNet = writable<Net | null>(null);
export const opsView = writable<{ lat: number; lon: number; zoom: number } | null>(null);
export const checkIns = writable<NetCheckIn[]>([]);
export const missions = writable<NetMission[]>([]);
export const timeline = writable<NetEvent[]>([]);
export const notes = writable<NetNote[]>([]);
export const checkpoints = writable<CheckpointWithPassages[]>([]);

// Net-scoped annotation views derived from the global annotation store.
export const activeNetId = derived(activeNet, ($net) => $net?.id ?? '');

// Every collection above holds rows for exactly one net. Whenever the active
// net changes identity — closed (null) or swapped for a different net — those
// rows belong to a net nobody is looking at any more, so drop them here rather
// than at each call site: activeNet is set from the init fetch, two WebSocket
// handlers and the pin/unpin/reorder responses, and a missed reset shows the
// previous net's roster (#108).
let lastNetId: string | null = null;
activeNet.subscribe((net) => {
	const id = net?.id ?? null;
	if (id === lastNetId) return;
	lastNetId = id;
	checkIns.set([]);
	missions.set([]);
	timeline.set([]);
	notes.set([]);
	checkpoints.set([]);
	opsView.set(null);
	// Clearing alone would leave any client that ADOPTS a net at runtime — the
	// net_updated handler picking up an already-running open net, or a net
	// being reopened — showing an empty roster, timeline and checkpoint set for
	// a live net until a full page reload. loadNetData is otherwise only called
	// from the initial fetch and from net creation, neither of which covers
	// those paths. Fire-and-forget: a failure here must not break the store,
	// and the WebSocket keeps the data current afterwards.
	if (id) {
		loadNetData(id).catch(() => {
			/* transient; live events continue to update these stores */
		});
	}
});

export const netAnnotations = derived(
	[annotations, activeNetId],
	([$anns, $netId]) => {
		if (!$netId) return [];
		return [...$anns.values()]
			.filter(a => a.netId === $netId)
			.sort((a, b) => (a.sortOrder ?? 0) - (b.sortOrder ?? 0));
	}
);

export const netLocationAnnotations = derived(
	netAnnotations,
	($na) => $na.filter(a => a.type === 'point' && a.geometry)
);

export const annotationsByName = derived(
	netAnnotations,
	($na) => {
		const map = new Map<string, Annotation>();
		for (const a of $na) {
			map.set(a.label.toLowerCase(), a);
			if (a.shortName) map.set(a.shortName.toLowerCase(), a);
		}
		return map;
	}
);

// Pinned check-ins — ordered by the net's pinnedStations list.
export const pinnedCheckIns = derived(
	[activeNet, checkIns],
	([$net, $cis]) => {
		if (!$net?.pinnedStations?.length) return [];
		const ciMap = new Map($cis.map(ci => [ci.callsign, ci]));
		return $net.pinnedStations.map(cs => ciMap.get(cs)).filter(Boolean) as NetCheckIn[];
	}
);

// Hover state for cross-component highlighting (mission card → map + roster)
export const hoveredMissionId = writable<string | null>(null);

// Hover state for operator highlighting (assign picker → map)
export const hoveredCheckInId = writable<string | null>(null);

// Check-ins linked to the currently hovered mission
export const highlightedCheckIns = derived(
	[hoveredMissionId, checkIns],
	([$hovered, $cis]) => {
		if (!$hovered) return new Set<string>();
		return new Set($cis.filter(ci => ci.missionIds?.includes($hovered)).map(ci => ci.id));
	}
);

// Annotations linked to the currently hovered mission
export const highlightedAnnotations = derived(
	[hoveredMissionId, annotationList],
	([$hovered, $anns]) => {
		if (!$hovered) return new Set<string>();
		return new Set($anns.filter(a => a.missionIds?.includes($hovered)).map(a => a.id));
	}
);

// --- Checkpoint derived stores ---

export const orderedCheckpoints = derived(checkpoints, ($cps) =>
	[...$cps].sort((a, b) => a.meta.sequenceNumber - b.meta.sequenceNumber)
);

export const hasCheckpoints = derived(checkpoints, ($cps) => $cps.length > 0);

export const progressElements = derived(checkpoints, ($cps) => {
	// Compute element positions from passage data.
	const seqMap = new Map<string, number>();
	for (const cp of $cps) {
		seqMap.set(cp.meta.annotationId, cp.meta.sequenceNumber);
	}

	const elemMap = new Map<string, { label: string; lastCheckpointId: string; lastCheckpointSeq: number; lastPassageTime: string }>();
	for (const cp of $cps) {
		// ?? [] guards a server payload that ever sends null again: this runs
		// inside a derived-store subscription, where a throw kills the whole
		// Svelte flush and freezes the UI rather than failing locally.
		for (const p of cp.passages ?? []) {
			const seq = seqMap.get(p.checkpointId);
			if (seq == null) continue;
			const existing = elemMap.get(p.label);
			if (!existing || seq > existing.lastCheckpointSeq) {
				elemMap.set(p.label, {
					label: p.label,
					lastCheckpointId: p.checkpointId,
					lastCheckpointSeq: seq,
					lastPassageTime: p.passageTime,
				});
			}
		}
	}

	return [...elemMap.values()].sort((a, b) => b.lastCheckpointSeq - a.lastCheckpointSeq);
});

// The roster's sections (lib/rosterGroups.ts groupRoster) are derived in
// NetControlPanel, not here: they regroup on every ageClock tick so a station
// going quiet moves to Needs attention, but hold clock-only moves while focus
// is inside the roster (rosterSortNow), which only the component can see.

// Scoped to the active net as well as status: the reset above lands via a store
// subscription, so scoping here is what guarantees no stale row is ever rendered,
// not even for the single frame between two net payloads arriving.
export const activeCheckIns = derived([checkIns, activeNetId], ([$cis, $netId]) =>
	$netId ? $cis.filter((ci) => ci.status !== 'released' && ci.netId === $netId) : []
);

export const operatorsWithPosition = derived(checkIns, ($cis) =>
	$cis.filter((ci) => ci.lat != null && ci.lon != null && ci.status !== 'released')
);

export const missionsWithPosition = derived(missions, ($ms) =>
	$ms.filter((m) => m.lat != null && m.lon != null && !isMissionClosed(m.status))
);

export const assignmentLines = derived([checkIns, missions], ([$cis, $ms]) => {
	const missionMap = new Map($ms.map((m) => [m.id, m]));
	const lines: { operator: NetCheckIn; mission: NetMission }[] = [];
	for (const ci of $cis) {
		if (!ci.missionIds?.length || ci.lat == null || ci.lon == null) continue;
		for (const mid of ci.missionIds) {
			const mission = missionMap.get(mid);
			if (mission && mission.lat != null && mission.lon != null) {
				lines.push({ operator: ci, mission });
			}
		}
	}
	return lines;
});

// Category counts for active operators.
export const categoryCounts = derived(checkIns, ($cis) => {
	const active = $cis.filter(ci => ci.status !== 'released');
	const counts = new Map<StationCategory, number>();
	for (const ci of active) {
		const cat = (ci.category || 'general') as StationCategory;
		counts.set(cat, (counts.get(cat) || 0) + 1);
	}
	return counts;
});

// Notes grouped by checkInId — latest first.
export const notesByCheckIn = derived(notes, ($notes) => {
	const map = new Map<string, NetNote[]>();
	for (const n of $notes) {
		if (!n.checkInId) continue;
		const arr = map.get(n.checkInId) || [];
		arr.push(n);
		map.set(n.checkInId, arr);
	}
	// Sort each group: latest first.
	for (const arr of map.values()) {
		arr.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime());
	}
	return map;
});

// Notes grouped by missionId — latest first.
export const notesByMission = derived(notes, ($notes) => {
	const map = new Map<string, NetNote[]>();
	for (const n of $notes) {
		if (!n.missionId) continue;
		const arr = map.get(n.missionId) || [];
		arr.push(n);
		map.set(n.missionId, arr);
	}
	for (const arr of map.values()) {
		arr.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime());
	}
	return map;
});

// Pinned/urgent notes (net-wide, not tied to a specific operator or mission, sorted latest first).
export const pinnedNotes = derived(notes, ($notes) =>
	$notes
		.filter((n) => n.pinned)
		.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
);

// --- Situation Board derived stores ---

// 'weather' items (a roster station inside an active warning-tier IN NWS
// alert) are produced by stores/wxAlerts.ts (wxWeatherAttentionItems), not
// here — this store would otherwise have to import from wxAlerts.ts, which
// already imports activeNet from here, and a bidirectional store import is a
// real TDZ crash risk in a cyclic ES module graph, not just a lint nit.
// Callers that render "Needs Attention" (SituationBoard.svelte) merge the
// two lists using ATTENTION_REASON_ORDER (lib/rosterOrder.ts).
export type { AttentionReason, AttentionItem } from '#lib/rosterOrder.js';
export { ATTENTION_REASON_ORDER } from '#lib/rosterOrder.js';

export const attentionItems = derived([checkIns, ageClock], ([$cis, $now]) => attentionItemsAt($cis, $now));

// Live missions in the one mission order (lib/missionRow.ts sortMissions:
// priority, oldest first, id), shared with the Missions tab and MissionPicker.
export const activeMissions = derived(missions, ($ms) =>
	sortMissions($ms.filter(m => !isMissionClosed(m.status)))
);

export const recentSignificantEvents = derived(timeline, ($tl) => {
	const noise = new Set(['position_update']);
	return [...$tl]
		.filter(e => !noise.has(e.type))
		.sort((a, b) => new Date(b.createdAt).getTime() - new Date(a.createdAt).getTime())
		.slice(0, 10);
});

// Situation metrics — computed counts for the metrics summary bar; the Stale
// count follows ageClock.
export type { NetMetrics } from '#lib/rosterOrder.js';

export const netMetrics = derived([checkIns, missions, ageClock], ([$cis, $ms, $now]) => computeNetMetrics($cis, $ms, $now));

let initialized = false;

export function initNetControlStore(): void {
	if (initialized) return;
	initialized = true;

	// Load active net on init.
	api.nets().then((nets) => {
		const open = nets.find((n) => n.status === 'open');
		if (open) {
			// The activeNet subscription above loads this net's data on any
			// identity change, so setting it here is enough — calling
			// loadNetData directly as well would double every request.
			activeNet.set(open);
		}
	}).catch(() => {});

	// WebSocket handlers.
	wsClient.on('net_created', (msg) => {
		const n = msg.data as Net;
		if (n) activeNet.set(n);
	});

	wsClient.on('net_updated', (msg) => {
		const n = msg.data as Net;
		if (!n) return;
		activeNet.update((current) => {
			// Order matters: the net we hold leaving 'open' has to drop out before
			// the generic "still open / newly open" replacement, or a close event
			// would reinstate the closed net as the active one (#108).
			if (current && current.id === n.id) return n.status === 'open' ? n : null;
			if (n.status === 'open') return n;
			return current;
		});
		// Sync ops view from net data — but only for the net we actually kept,
		// so a closing net doesn't re-seat the view the reset just cleared.
		if (lastNetId === n.id && n.opsViewLat != null && n.opsViewLon != null && n.opsViewZoom != null) {
			opsView.set({ lat: n.opsViewLat, lon: n.opsViewLon, zoom: n.opsViewZoom });
		}
	});

	wsClient.on('checkin_created', (msg) => {
		const ci = msg.data as NetCheckIn;
		if (!ci) return;
		checkIns.update((list) => [...list, ci]);
	});

	wsClient.on('checkin_updated', (msg) => {
		const ci = msg.data as NetCheckIn;
		if (!ci) return;
		checkIns.update((list) =>
			list.map((c) => (c.id === ci.id ? ci : c))
		);
	});

	wsClient.on('mission_created', (msg) => {
		const m = msg.data as NetMission;
		if (!m) return;
		missions.update((list) => [...list, m]);
	});

	wsClient.on('mission_updated', (msg) => {
		const m = msg.data as NetMission;
		if (!m) return;
		missions.update((list) =>
			list.map((existing) => (existing.id === m.id ? m : existing))
		);
	});

	wsClient.on('checkpoint_passage', (msg) => {
		const passage = msg.data as CheckpointPassage;
		if (!passage) return;
		checkpoints.update((list) =>
			list.map((cp) => {
				if (cp.meta.annotationId !== passage.checkpointId) return cp;
				return {
					...cp,
					passages: [...(cp.passages ?? []), passage],
					passageCount: cp.passageCount + 1,
					latestPassage: passage.passageTime,
				};
			})
		);
		// Also add a synthetic timeline entry.
		timeline.update((list) => [...list, {
			id: passage.id,
			netId: passage.netId,
			type: 'checkpoint_passage',
			callsign: passage.reportedBy || '',
			summary: `${passage.label} passed checkpoint`,
			details: '',
			createdAt: passage.passageTime,
		}]);
	});

	wsClient.on('checkpoint_meta_updated', (msg) => {
		const meta = msg.data as any;
		if (!meta) return;
		checkpoints.update((list) => {
			const known = list.some((cp) => cp.meta.annotationId === meta.annotationId);
			if (known) {
				return list.map((cp) =>
					cp.meta.annotationId === meta.annotationId
						? { ...cp, meta: { ...cp.meta, ...meta } }
						: cp
				);
			}
			// FIRST sequence number on a stop that was not a checkpoint yet.
			// A map alone silently dropped it — the stop stayed absent from
			// `checkpoints`, so hasCheckpoints stayed false and the course rail
			// and ride strip kept saying there was no course until a hard
			// reload. Numbering a stop is precisely how a course is built, so
			// this is the common path, not an edge case.
			const annotation = get(annotationList).find((a) => a.id === meta.annotationId);
			if (!annotation) return list;
			return [...list, { annotation, meta, passages: [], passageCount: 0 }];
		});
	});

	wsClient.on('net_timeline_entry', (msg) => {
		const data = msg.data as any;
		if (!data) return;

		// If the data has 'content' and 'category', it's a NetNote (emitted as timeline entry).
		// Deduplicate against notes already added optimistically from API responses.
		if (data.content && data.category) {
			const note = data as NetNote;
			notes.update((list) => {
				if (list.some((n) => n.id === note.id)) return list;
				return [...list, note];
			});
		}

		// Always push to timeline (logEvent creates a separate NetEvent).
		// The timeline entry is a NetEvent with type/summary/callsign fields.
		if (data.type && data.summary) {
			timeline.update((list) => [...list, data as NetEvent]);
		}
	});
}

export async function loadNetData(netId: string): Promise<void> {
	try {
		const data = await api.net(netId);
		checkIns.set(data.checkIns || []);
		missions.set(data.missions || []);

		// Merge net-scoped annotations into the global annotation store.
		const netAnns = data.annotations || [];
		if (netAnns.length > 0) {
			annotations.update((m) => {
				for (const a of netAnns) m.set(a.id, a);
				return new Map(m);
			});
		}

		// Hydrate ops view from persisted net data.
		const n = data.net;
		if (n && n.opsViewLat != null && n.opsViewLon != null && n.opsViewZoom != null) {
			opsView.set({ lat: n.opsViewLat, lon: n.opsViewLon, zoom: n.opsViewZoom });
		}

		const [events, netNotes, cps] = await Promise.all([
			api.netEvents(netId),
			api.netNotes(netId),
			api.getCheckpoints(netId).catch(() => []),
		]);
		timeline.set(events || []);
		notes.set(netNotes || []);
		checkpoints.set(cps || []);
	} catch {
		// Ignore fetch errors on init.
	}
}

export function clearNetControl(): void {
	activeNet.set(null);
	checkIns.set([]);
	missions.set([]);
	timeline.set([]);
	notes.set([]);
	checkpoints.set([]);
	opsView.set(null);
}
