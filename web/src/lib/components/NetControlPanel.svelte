<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import { api, ApiError } from '#lib/api.js';
	import { timeAgo } from '#lib/utils.js';
	import { openICS309, openSettings, openConversation, missionDraftBackup, netControlRequestedTab, courseRequestedTab, connectionState } from '#lib/stores/ui.js';
	import { get } from 'svelte/store';
	import { canAdmin, canOperate } from '#lib/stores/session.js';
	import type { Net, NetCheckIn, NetMission, NetEvent, NetNote, NetSummary, OperatorStatus, TrafficType, Annotation, NoteCategory, NoteSeverity, StationCategory, W3WSuggestion, ReleasedStation } from '#lib/types.js';
	import {
		activeNet, checkIns, missions, timeline, notes,
		activeCheckIns,
		notesByCheckIn, notesByMission, pinnedNotes, pinnedCheckIns,
		netMetrics, categoryCounts,
		initNetControlStore, loadNetData, clearNetControl,
		opsView,
		hoveredMissionId, highlightedCheckIns,
		hoveredCheckInId,
		netAnnotations, annotationsByName, netLocationAnnotations,
		orderedCheckpoints
	} from '#lib/stores/netcontrol.js';
	import { annotationList } from '#lib/stores/annotations.js';
	import OperatorPicker from './OperatorPicker.svelte';
	import MissionCard, { type MissionCardActions } from './MissionCard.svelte';
	import MissionOpChip from './MissionOpChip.svelte';
	import { categoryMeta, isTerminalStatus } from '#lib/annotationMeta.js';
	import { stationCategoryMeta } from '#lib/stationCategoryMeta.js';
	import { parseCommand, getModeIndicator, getAutocompleteContext, type ParsedCommand, type AutocompleteContext } from '#lib/commandParser.js';
	import { showToast, announce } from '#lib/stores/toast.js';
	import { createRosterAction, actionErrorMessage, ROSTER_ERROR_TOAST_MS, missionKey, missionIdFromKey, type RosterActionSpec, type RosterActionResult } from '#lib/rosterAction.js';
	import { createLatestWins } from '#lib/latestWins.js';
	import { assignKeys, stationRestore, closeUndoPlan, runCloseUndo, closeUndoMessage, unassignMessage, missionStationLabel, missionLandingNeighbour, undoBusyMessage } from '#lib/missionActions.js';
	import { rosterVisible, canCheckBackIn, checkedOutLabel } from '#lib/rosterCheckIns.js';
	import { rosterSortNow, attentionTone } from '#lib/rosterOrder.js';
	import { groupRoster, groupTone, readGroupOpen, writeGroupOpen, rosterGroupOf, type RosterGroupId } from '#lib/rosterGroups.js';
	import {
		rollCallOpen, awaitingIds, rollCallProgress, rollCallProgressText, rollCallRestartPrompt, rollCallClosedText,
		rollCallMetaText
	} from '#lib/rollCall.js';
	import {
		NO_FILTER, isFiltered, toggleStatusFilter, toggleCategoryFilter, statusFilterFromSitBoard,
		applyRosterFilter, filterCount, filterDescription, categoryChips, showCategoryRow,
		stationJump, pinStripOrder, STATUS_FILTER_LABEL, type RosterFilter, type StatusFilter
	} from '#lib/rosterChrome.js';
	import RosterCommandHelp from './RosterCommandHelp.svelte';
	import { menuNav, topLayer } from '#lib/popover.js';
	import { staleClass, ageLabel, ageShort, isStaleCheckIn, staleLevel } from '#lib/staleness.js';
	import { toggleRowOpen, type RowOpen, type RowSection } from '#lib/rosterRow.js';
	import { ageClock } from '#lib/stores/clock.js';
	import { statusColor, statusLabel, statusTextColor, trafficLabel, stationIdentity, cssVar, noteSeverityTextVar, noteCategoryName } from '#lib/rosterMeta.js';
	import { missionStatusMeta, checkInsByMission, isMissionClosed, missionCloseMessage, workedByLine } from '#lib/missionMeta.js';
	import { openMissionCounts, holdPickerSections, sagLegLabels, type PickerSectionId } from '#lib/stationPicker.js';
	import { missionSections, visibleMissionOrder, missionSectionTone, metricOpensClosed, readMissionGroupOpen, writeMissionGroupOpen, toggleMissionOpen, missionJump, type MissionGroup, type MissionOpen, type MissionSection, missionEditPatch, resolveEditedLocation, MISSION_PRIORITIES, type MissionPriority, type MissionEditDraft, type EditPlace, missionDraftExtras, missionTabCount } from '#lib/missionRow.js';
	import { timelineIcon, timelineFilters as buildTimelineFilters, timelineFilterMatches, timelineSummary, type TimelineFilter } from '#lib/timelineMeta.js';
	import RosterIcon from './RosterIcon.svelte';
	import { formatCoord } from '#lib/utils.js';
	import { nearestAnnotation, annotationCentroid, annotationPickPoint } from '#lib/geo.js';
	import {
		isFullAddress, looksLikePartial, formatWords, w3wLocationLabel,
		cachedReverse, putReverse
	} from '#lib/w3w.js';
	import { w3wConfigured } from '#lib/stores/w3w.js';
	import {
		detectFormat, parsePlusCode, parseMGRS, isGeocodeError,
		formatMGRSGroups, formatPlusCode, formatMGRS,
		geocodeLocationLabel,
		type GeocodeParse, type GeocodeResult, type GeocodeErrorCode, type GeocodeFormat, type RefPoint
	} from '#lib/geocodes.js';
	import { gpsStatus } from '#lib/stores/gps.js';
	import LocationManager from './LocationManager.svelte';
	import SituationBoard from './SituationBoard.svelte';
	import SagPanel from './ride/SagPanel.svelte';
	import { rideMode, rideOpenItems, rideProfile, sagComposerSeed, sagBoard } from '#lib/stores/ride.js';
	import WxWatchAreaSheet from './WxWatchAreaSheet.svelte';
	import WxTierGlyph from './WxTierGlyph.svelte';
	import { wxActiveWarningIn, wxUnackedWarningsIn, wxIsNcs, openWxAlert, weatherCheckInIds, wxClock, netAttentionItems } from '#lib/stores/wxAlerts.js';
	import { clock, countdown } from '#lib/wxAlertTime.js';
	import CoursePanel from './course/CoursePanel.svelte';
	import RideConfigSheet from './RideConfigSheet.svelte';
	import { netProfiles, loadNetProfiles } from '#lib/stores/netProfile.js';
	import { netSummaryLines, popoverLeft } from '#lib/netHeader.js';
	import { closeStationChecked, plannedShutoffCount, stationsAwaitingSweep } from '#lib/stores/course.js';
	import TailgateNetBanner from './tailgate/TailgateNetBanner.svelte';
	import TailgateDegradedLine from './tailgate/TailgateDegradedLine.svelte';
	import TailgateEventChip from './tailgate/TailgateEventChip.svelte';
	import TailgateMatchSheet from './tailgate/TailgateMatchSheet.svelte';
	import { focusNetFallback } from '#lib/tailgate/focus.js';
	import { loadNetTailgate, tailgateLink, tailgateMatchSheet, closeMatchSheet, phoneBook, callBlocked, requestCall } from '#lib/stores/tailgate.js';
	import { findCallTargets, seatCallLabel } from '#lib/tailgate/call.js';
	import RosterCard, { type RosterCardActions } from './RosterCard.svelte';
	import { holderDiffers } from '#lib/tailgate/chip.js';
	import { messageFallback } from '#lib/tailgate/fallback.js';

	let {
		onFlyTo,
		onFlyToBounds,
		onSetOpsView,
		onGoToOpsView,
		onPlaceOperator,
		onPlaceAnnotation,
		annotationMapCoords = null,
		onMapCoordsConsumed,
		focusedAnnotationId = null,
		onFocusConsumed,
		onPlaceMissionLocation,
		missionMapCoords = null,
		onMissionMapCoordsConsumed,
		missionPickAnnotation = null,
		onMissionPickAnnotationConsumed,
		onClearMissionDraft,
		missionPickActive = false,
		onSetMissionDraftPoint,
		getMapCenter,
		isDesktop = false,
		onClose,
	}: {
		onFlyTo?: (lat: number, lon: number, zoom?: number) => void;
		onFlyToBounds?: (coords: Array<{ lat: number; lon: number }>) => void;
		onSetOpsView?: () => void;
		onGoToOpsView?: () => void;
		onPlaceOperator?: (ciId: string, callsign: string) => void;
		onPlaceAnnotation?: (id: string | null, name: string, mode: 'update' | 'form') => void;
		annotationMapCoords?: { lat: number; lon: number } | null;
		onMapCoordsConsumed?: () => void;
		focusedAnnotationId?: string | null;
		onFocusConsumed?: () => void;
		onPlaceMissionLocation?: (label: string) => void;
		missionMapCoords?: { lat: number; lon: number; label?: string } | null;
		onMissionMapCoordsConsumed?: () => void;
		/** A pick-mode click landed on an existing annotation — it IS the
		 * mission location (snap + link), not a dropped pin near it. */
		missionPickAnnotation?: { id: string; lat: number; lon: number } | null;
		onMissionPickAnnotationConsumed?: () => void;
		onClearMissionDraft?: () => void;
		missionPickActive?: boolean;
		/** Places the draggable draft pin on the map without routing through
		 * missionMapCoords — that path overwrites the location label with a
		 * nearby annotation's label, which a what3words resolve must never do
		 * to the words the NCS is about to read back on air. */
		onSetMissionDraftPoint?: (lat: number, lon: number) => void;
		/** Current map viewport centre, used to focus what3words autosuggest
		 * on the area the NCS is actually looking at. */
		getMapCenter?: () => { lat: number; lon: number; zoom: number } | null;
		/** Passed down to SituationBoard so it can suppress its own route rail
		 * when the desktop ride strip already owns it (spec §0). */
		isDesktop?: boolean;
		/** Bottom sheet only: the panel draws its own close button at the start
		 * of the one-row net header, in place of the sheet's "Net Control" bar
		 * (review F27, §3.6). */
		onClose?: () => void;
	} = $props();

	type Tab = 'situation' | 'roster' | 'missions' | 'locations' | 'timeline' | 'sag' | 'course';
	let currentTab = $state<Tab>('situation');

	// A net-location marker click routes here (see +page.svelte
	// handleAnnotationClick) only while Net Control is already the open
	// panel; jump straight to the Locations tab so the reveal in
	// LocationManager has somewhere to scroll.
	$effect(() => {
		if (focusedAnnotationId) currentTab = 'locations';
	});

	// The ride strip's zone navigation (and RidePeek on a phone) requests a
	// tab here the same way settingsOpenSection requests a Settings section.
	$effect(() => {
		const requested = $netControlRequestedTab;
		if (requested) {
			currentTab = requested;
			netControlRequestedTab.set(null);
		}
	});

	// The roster's ONE filter (lib/rosterChrome.ts): the metrics bar sets its
	// status half, the category row its category half, and the row's
	// "N of M · Clear" clears both. Switching tabs shows the tab unfiltered.
	let rosterFilter = $state<RosterFilter>(NO_FILTER);
	let pinnedNotesOpen = $state(false);
	let cmdHelpOpen = $state(false);
	let cmdHelpBtn = $state<HTMLButtonElement>();

	// Station category metadata imported from shared module (stationCategoryMeta)

	// Create net form
	let showCreateForm = $state(false);
	let newNetName = $state('');
	let newNetType = $state('tactical');
	let newNetProfile = $state('general');
	let newNetFreq = $state('');
	let newNetNotes = $state('');
	let creating = $state(false);

	// Command palette (enhanced quick-add)
	let quickAddInput = $state('');
	let quickAddRef = $state<HTMLInputElement>();
	let searchResults = $state<import('#lib/types.js').Station[]>([]);
	let searchTimeout: ReturnType<typeof setTimeout>;
	let cmdParsed = $state<ParsedCommand>({ type: 'unknown', raw: '' });
	let cmdModeLabel = $state('');
	let cmdAutocomplete = $state<AutocompleteContext | null>(null);
	let cmdAcIndex = $state(0);
	let cmdHistory = $state<string[]>(loadCmdHistory());
	let cmdHistoryPos = $state(-1);
	let cmdSavedInput = $state('');

	// Mission form
	let showMissionForm = $state(false);
	let newMissionTitle = $state('');
	let newMissionDesc = $state('');
	let newMissionPriority = $state('routine');
	// Check-in IDs, not callsigns: assignment is addressed by check-in, and the
	// mission card renders N operators, so the create form must too.
	let newMissionAssigneeIds = $state<string[]>([]);
	let titleEl = $state<HTMLInputElement>();

	// Mission location — one source of truth (design doc task #92 §3).
	// 'w3w'/'pluscode'/'mgrs' are distinct from 'map': the missionMapCoords
	// effect below overwrites the label with a nearby annotation's label,
	// which would destroy the exact words/code a resolve needs to preserve so
	// the NCS can read them back on air.
	type MissionLocSource = 'none' | 'annotation' | 'map' | 'typed' | 'coords' | 'w3w' | 'pluscode' | 'mgrs';
	let missionLocLabel = $state('');
	let missionLocLat = $state<number | null>(null);
	let missionLocLon = $state<number | null>(null);
	let missionLocSource = $state<MissionLocSource>('none');
	let missionLocNearId = $state<string | null>(null);
	let autoLinkedAnnId = $state<string | null>(null);

	// what3words — resolved words and the confirm-on-map safety gate.
	let missionLocWords = $state('');
	let missionLocNear = $state('');
	let missionLocConfirmed = $state(false);
	// Offline geocodes (#94) — normalized Plus Code / MGRS string, '' for
	// every other source. Shares missionLocConfirmed's gate with w3w.
	let missionLocCode = $state('');
	let w3wSuggestions = $state<W3WSuggestion[]>([]);
	let w3wLoading = $state(false);
	let w3wError = $state('');
	let w3wSearchedQuery = $state('');
	let w3wDebounce: ReturnType<typeof setTimeout> | null = null;
	let w3wSeq = 0;
	// Lazy reverse (coords -> ///words) shown under any chosen location.
	let reverseWords = $state('');
	let reverseCopied = $state<'plus' | 'mgrs' | 'w3w' | null>(null);

	let locOpen = $state(false);
	let locQuery = $state('');
	let locHighlight = $state(0);
	let locCoordLat = $state('');
	let locCoordLon = $state('');
	let locCoordError = $state('');
	// The More form's two long lists, folded behind their counts (M20).
	let formStationsOpen = $state(false);
	let formLinksOpen = $state(false);
	let missionSubmitting = $state(false);
	let formError = $state('');
	let srMessage = $state('');
	let pickingOnMap = $state(false);
	let locFieldTriggerEl = $state<HTMLButtonElement>();
	let locSearchEl = $state<HTMLInputElement>();
	let locPopoverEl = $state<HTMLDivElement>();
	const missionPriorities = ['routine', 'priority', 'welfare', 'emergency'] as const;
	const missionPriorityLabels: Record<(typeof missionPriorities)[number], string> = {
		routine: 'Routine',
		priority: 'Priority',
		welfare: 'Welfare',
		emergency: 'Emergency',
	};
	let priorityRefs: (HTMLButtonElement | undefined)[] = [];

	// Mission brief in create form
	let newNetMissionBrief = $state('');

	// The roster's one expanded row and what it shows (review §3.3): replaces
	// the four per-card expanders (devices, assign, note, note history).
	let rowOpen = $state<RowOpen | null>(null);

	// The Missions tab's one expanded mission and what it shows (review M18):
	// replaces the four per-card states (assign, link, note, note history).
	let missionOpen = $state<MissionOpen | null>(null);

	// Annotation linking in mission creation form
	let selectedAnnotationIds = $state<string[]>([]);

	let recentlyChangedMissionId = $state<string | null>(null);
	let recentlyChangedTimer: ReturnType<typeof setTimeout> | null = null;

	// Highlighted check-in (dedup flash)
	let highlightedCheckInId = $state<string | null>(null);

	// Note composer state
	let noteCheckInId = $state<string | null>(null);
	let noteMissionId = $state<string | null>(null);
	let noteContent = $state('');
	let noteCategory = $state<NoteCategory>('general');
	let noteSeverity = $state<NoteSeverity>('info');
	let showNetWideComposer = $state(false);

	// Note category metadata
	const noteCategoryMeta: Record<NoteCategory, { label: string; color: string; icon: string }> = {
		general: { label: 'Gen', color: '#6b7280', icon: 'M12 19l9 2-9-18-9 18 9-2zm0 0v-8' },
		medical: { label: 'Med', color: '#ef4444', icon: 'M12 2v20M2 12h20' },
		logistical: { label: 'Log', color: '#3b82f6', icon: 'M1 3h22v18H1zM1 9h22' },
		tactical: { label: 'Tac', color: '#8b5cf6', icon: 'M12 2l3 7h7l-5.5 4 2 7L12 16l-6.5 4 2-7L2 9h7z' },
		weather: { label: 'Wx', color: '#06b6d4', icon: 'M3 15a4 4 0 014-4 4 4 0 017.87 3H16a3 3 0 010 6H7' },
		resource: { label: 'Res', color: '#f59e0b', icon: 'M17 10V6a2 2 0 00-2-2H9a2 2 0 00-2 2v4M3 10h18v10H3z' },
		hazard: { label: 'Haz', color: '#f97316', icon: 'M12 2L2 20h20L12 2zM12 10v4M12 17h.01' },
		comms: { label: 'Com', color: '#6b7280', icon: 'M8.5 2A5.5 5.5 0 003 7.5v3A5.5 5.5 0 008.5 16H10v5l5-5h2.5A5.5 5.5 0 0023 10.5v-3A5.5 5.5 0 0017.5 2z' },
	};

	const severityMeta: Record<NoteSeverity, { label: string; color: string }> = {
		info: { label: 'Info', color: '#6b7280' },
		routine: { label: 'Routine', color: '#22c55e' },
		priority: { label: 'Priority', color: '#f59e0b' },
		urgent: { label: 'Urgent', color: '#ef4444' },
	};

	// Elapsed timer
	let elapsed = $state('');
	let timerInterval: ReturnType<typeof setInterval>;

	// Net lifecycle + overflow menus. Both popovers are position:fixed and
	// anchored from getBoundingClientRect(), because .sheet-content scrolls and
	// .side-panel clips — an absolutely-positioned menu would detach or vanish.
	let lifecycleOpen = $state(false);
	let moreOpen = $state(false);
	let showCloseDialog = $state(false);
	/** Replaces the panel content with WxWatchAreaSheet (NCS/admin, ⋯ menu). */
	let showWxWatchSheet = $state(false);
	/** Replaces the panel content with RideConfigSheet (bike-ride NCS, ⋯ menu). */
	let showRideConfigSheet = $state(false);
	let stateChipEl = $state<HTMLButtonElement | null>(null);
	let moreBtnEl = $state<HTMLButtonElement | null>(null);
	let popTop = $state(0);
	let popLeft = $state(0);
	let closeDialogEl = $state<HTMLDialogElement | null>(null);
	// Roll call (review F8): confirm before a new one replaces an open one.
	let showRollCallDialog = $state(false);
	let rollCallDialogEl = $state<HTMLDialogElement | null>(null);
	let rollCallCancelEl = $state<HTMLButtonElement | null>(null);
	let rollCallInvoker: HTMLElement | null = null;
	let rollCallPending = $state(false);
	let rollCallError = $state<string | null>(null);
	let closeCancelEl = $state<HTMLButtonElement | null>(null);
	/** Captured before the dialog mounts — showModal() moves focus, so
	    document.activeElement is no longer the invoker by the time effects run. */
	let closeDialogInvoker: HTMLElement | null = null;
	/** The active-net header — focus lands here once the net is gone. */
	let headerEl = $state<HTMLDivElement | null>(null);
	// The panel root outlives the active-net branch, so it is the only focus
	// target guaranteed to still exist after a net ends.
	let panelRootEl = $state<HTMLDivElement | null>(null);
	let closePending = $state(false);
	let closeError = $state<string | null>(null);
	/** After-action card. Component-local: NetControlPanel stays mounted when the
	    net closes, so the card renders. It is lost if the operator leaves and
	    comes back — the toast is the durable signal. */
	let closedSummary = $state<NetSummary | null>(null);
	/** Set once the dialog has decided how it closed, so focus returns correctly. */
	let closeDialogSucceeded = false;

	// Stakes shown in the close-net dialog. isTerminalStatus takes one argument.
	let openMissionCount = $derived($missions.filter((m) => !isMissionClosed(m.status)).length);
	let openLocationCount = $derived($netAnnotations.filter((a) => !isTerminalStatus(a.status)).length);


	onMount(() => {
		// Restore a mission draft saved by openW3WSettings before Settings
		// unmounted this component (see missionDraftBackup) — scoped to the
		// net it was captured in so a draft never leaks onto a different
		// net's form. Consumed unconditionally: a mismatched or stray
		// backup (e.g. the NCS switched nets while in Settings) is dropped
		// rather than left to surprise a later mount.
		const backup = get(missionDraftBackup);
		if (backup) {
			if ($activeNet && backup.netId === $activeNet.id) {
				showMissionForm = true;
				newMissionTitle = backup.title;
				newMissionDesc = backup.desc;
				newMissionPriority = backup.priority;
				newMissionAssigneeIds = backup.assigneeIds ?? [];
				missionLocLabel = backup.locLabel;
				missionLocLat = backup.locLat;
				missionLocLon = backup.locLon;
				missionLocSource = backup.locSource as MissionLocSource;
				missionLocNearId = backup.locNearId;
				missionLocWords = backup.locWords;
				missionLocNear = backup.locNear;
				missionLocConfirmed = backup.locConfirmed;
				missionLocCode = backup.locCode;
				selectedAnnotationIds = backup.selectedAnnotationIds;
			}
			missionDraftBackup.set(null);
		}

		initNetControlStore();

		timerInterval = setInterval(() => {
			const net = $activeNet;
			if (net?.status === 'open' && net.openedAt) {
				const ms = Date.now() - new Date(net.openedAt).getTime();
				const h = Math.floor(ms / 3600000);
				const m = Math.floor((ms % 3600000) / 60000);
				const s = Math.floor((ms % 60000) / 1000);
				elapsed = h > 0 ? `${h}h ${m}m` : `${m}m ${s}s`;
			} else {
				elapsed = '';
			}
		}, 1000);

		return () => {
			clearInterval(timerInterval);
		};
	});

	// --- Actions ---

	async function handleCreateNet() {
		if (!newNetName.trim()) return;
		creating = true;
		try {
			const net = await api.createNet({
				name: newNetName.trim(),
				type: newNetType,
				profile: newNetProfile as Net['profile'],
				frequency: newNetFreq.trim(),
				notes: newNetNotes.trim(),
				missionBrief: newNetMissionBrief.trim()
			});
			// Auto-open the net.
			await api.openNet(net.id);
			await loadNetData(net.id);
			showCreateForm = false;
			newNetName = '';
			newNetProfile = 'general';
			newNetFreq = '';
			newNetNotes = '';
			newNetMissionBrief = '';
		} catch (e) {
			console.error('Failed to create net:', e);
		} finally {
			creating = false;
		}
	}

	// --- Command palette helpers ---

	function loadCmdHistory(): string[] {
		try {
			const raw = sessionStorage.getItem('nymeria_cmd_history');
			return raw ? JSON.parse(raw) : [];
		} catch { return []; }
	}

	function saveCmdHistory(history: string[]) {
		try { sessionStorage.setItem('nymeria_cmd_history', JSON.stringify(history)); } catch { /* ignore */ }
	}

	function pushCmdHistory(cmd: string) {
		const trimmed = cmd.trim();
		if (!trimmed) return;
		cmdHistory = [trimmed, ...cmdHistory.filter(h => h !== trimmed)].slice(0, 20);
		saveCmdHistory(cmdHistory);
		cmdHistoryPos = -1;
	}

	function getCheckedInCallsigns(): string[] {
		return $checkIns.filter(ci => ci.status !== 'released').map(ci => ci.callsign);
	}

	function getMissionTitles(): string[] {
		return $missions.filter(m => !isMissionClosed(m.status)).map(m => m.title);
	}

	function findCheckInByCallsign(callsign: string): NetCheckIn | undefined {
		return $checkIns.find(ci => ci.callsign.toUpperCase() === callsign.toUpperCase() && ci.status !== 'released');
	}

	function findMissionByTitle(title: string): NetMission | undefined {
		const lower = title.toLowerCase();
		return $missions.find(m => m.title.toLowerCase() === lower && !isMissionClosed(m.status))
			|| $missions.find(m => m.title.toLowerCase().includes(lower) && !isMissionClosed(m.status));
	}

	function getAnnotationLocation(name: string): { label: string; lat: number; lon: number } | null {
		const ann = $annotationsByName.get(name.toLowerCase());
		if (!ann) return null;
		try {
			const geo = typeof ann.geometry === 'string' ? JSON.parse(ann.geometry) : ann.geometry;
			if (geo?.type === 'Point' && geo.coordinates) {
				return { label: ann.label, lat: geo.coordinates[1], lon: geo.coordinates[0] };
			}
		} catch { /* ignore */ }
		return null;
	}

	function updateParsedCommand() {
		const cis = getCheckedInCallsigns();
		cmdParsed = parseCommand(quickAddInput, cis);
		cmdModeLabel = getModeIndicator(cmdParsed, cis);

		// Autocomplete context
		const missionTitles = getMissionTitles();
		const ctx = getAutocompleteContext(quickAddInput, cis, missionTitles);

		// "call …": suggest the net's matched roles, with their phone word
		if (ctx?.phase === 'callsign' && /^call\s/i.test(quickAddInput.trimStart())) {
			const partial = ctx.partial.trim();
			const seats = partial ? findCallTargets(partial, $phoneBook.seats) : $phoneBook.seats.filter((x) => x.role);
			const loose = partial
				? $phoneBook.seats.filter((x) => x.role && seatCallLabel(x).toLowerCase().includes(partial.toLowerCase()))
				: [];
			const names = new Set<string>();
			for (const x of [...seats, ...loose]) if (x.role) names.add(x.role.name);
			ctx.suggestions = [...names].slice(0, 12);
		}

		// Inject location annotations into location-phase suggestions
		if (ctx?.phase === 'location') {
			const partial = ctx.partial.toLowerCase();
			const annNames: string[] = [];
			for (const ann of $netAnnotations) {
				try {
					const geo = typeof ann.geometry === 'string' ? JSON.parse(ann.geometry) : ann.geometry;
					if (geo?.type === 'Point' && geo.coordinates && (geo.coordinates[0] || geo.coordinates[1])) {
						const name = ann.shortName || ann.label;
						if (!partial || name.toLowerCase().includes(partial)) {
							annNames.push(name);
						}
					}
				} catch { /* skip */ }
			}
			ctx.suggestions = annNames;
		}

		cmdAutocomplete = ctx;
		cmdAcIndex = 0;
	}

	function handleQuickAddInput() {
		updateParsedCommand();

		// Also do APRS station search for the first token (check-in autocomplete)
		clearTimeout(searchTimeout);
		const q = quickAddInput.trim().split(/\s+/)[0];
		if (q.length < 2 || quickAddInput.trim().includes(' ')) {
			searchResults = [];
			return;
		}
		searchTimeout = setTimeout(async () => {
			try {
				searchResults = await api.searchOperators(q);
			} catch {
				searchResults = [];
			}
		}, 200);
	}

	function selectSearchResult(callsign: string) {
		quickAddInput = callsign + ' ';
		searchResults = [];
		updateParsedCommand();
		quickAddRef?.focus();
	}

	function selectAcSuggestion(suggestion: string) {
		const parts = quickAddInput.trimEnd().split(/\s+/);
		const ctx = cmdAutocomplete;
		if (!ctx) return;

		if (ctx.phase === 'callsign' && /^call\s/i.test(quickAddInput.trimStart())) {
			quickAddInput = 'call ' + suggestion;
		} else if (ctx.phase === 'callsign') {
			quickAddInput = suggestion + ' ';
		} else if (ctx.phase === 'action' || ctx.phase === 'category') {
			// Replace the last partial token
			if (ctx.partial) {
				parts[parts.length - 1] = suggestion;
			} else {
				parts.push(suggestion);
			}
			quickAddInput = parts.join(' ') + ' ';
		} else if (ctx.phase === 'mission_name' || ctx.phase === 'location') {
			// Replace everything after the keyword
			const keyword = ctx.phase === 'mission_name' ? 'assign' : 'loc';
			const kwIdx = parts.findIndex(p => p.toLowerCase() === keyword);
			if (kwIdx >= 0) {
				quickAddInput = parts.slice(0, kwIdx + 1).join(' ') + ' ' + suggestion + ' ';
			}
		}

		searchResults = [];
		updateParsedCommand();
		quickAddRef?.focus();
	}

	async function handleQuickAdd() {
		if (!$activeNet || !quickAddInput.trim()) return;

		const cis = getCheckedInCallsigns();
		const parsed = parseCommand(quickAddInput, cis);

		try {
			switch (parsed.type) {
				case 'checkin': {
					// Dedup: highlight existing operator instead of creating duplicate
					const existing = findCheckInByCallsign(parsed.callsign);
					if (existing) {
						void goToStation(existing);
						pushCmdHistory(quickAddInput);
						quickAddInput = '';
						searchResults = [];
						cmdAutocomplete = null;
						cmdModeLabel = '';
						cmdParsed = { type: 'unknown', raw: '' };
						quickAddRef?.focus();
						return;
					}
					await api.checkIn($activeNet.id, parsed.callsign, parsed.traffic, parsed.category);
					const desc = [parsed.callsign, 'checked in', parsed.traffic, parsed.category].filter(Boolean).join(' ');
					showToast(desc, 'success');
					break;
				}
				case 'status': {
					const ci = findCheckInByCallsign(parsed.callsign);
					if (!ci) { showToast(`${parsed.callsign} not found in roster`, 'error'); break; }
					await api.updateCheckIn($activeNet.id, ci.id, { status: parsed.status as OperatorStatus });
					showToast(`${parsed.callsign} → ${statusLabel(parsed.status)}`, 'success');
					break;
				}
				case 'checkout': {
					const ci = findCheckInByCallsign(parsed.callsign);
					if (!ci) { showToast(`${parsed.callsign} not found in roster`, 'error'); break; }
					await api.checkOut($activeNet.id, ci.id);
					showToast(`${parsed.callsign} checked out`, 'success');
					break;
				}
				case 'note': {
					if (!parsed.text) { showToast('Note text required', 'error'); break; }
					const ci = findCheckInByCallsign(parsed.callsign);
					const payload: { checkInId?: string; content: string; category: string; severity: string } = {
						content: parsed.text,
						category: 'general',
						severity: 'info',
					};
					if (ci) payload.checkInId = ci.id;
					await api.addNetNote($activeNet.id, payload);
					showToast(`Note added to ${parsed.callsign}`, 'success');
					break;
				}
				case 'mission_create': {
					await api.createMission($activeNet.id, { title: parsed.title, priority: 'routine' });
					showToast(`Mission created: ${parsed.title}`, 'success');
					break;
				}
				case 'mission_assign': {
					const ci = findCheckInByCallsign(parsed.callsign);
					if (!ci) { showToast(`${parsed.callsign} not found in roster`, 'error'); break; }
					const mission = findMissionByTitle(parsed.missionTitle);
					if (!mission) { showToast(`Mission "${parsed.missionTitle}" not found`, 'error'); break; }
					// A failed or skipped assign keeps the typed command for a retry.
					const r = await assignStation(mission, ci, { from: 'command' });
					if (r?.status !== 'ok') {
						if (r?.status === 'skipped') showToast(`${mission.title} or ${parsed.callsign} is busy. Try again.`, 'error', ROSTER_ERROR_TOAST_MS);
						quickAddRef?.focus();
						return;
					}
					break;
				}
				case 'location': {
					const ci = findCheckInByCallsign(parsed.callsign);
					if (!ci) { showToast(`${parsed.callsign} not found in roster`, 'error'); break; }
					if (parsed.lat != null && parsed.lon != null) {
						await api.updateCheckIn($activeNet.id, ci.id, { lat: parsed.lat, lon: parsed.lon } as any);
						showToast(`${parsed.callsign} location set`, 'success');
					} else if (parsed.locationName) {
						const loc = getAnnotationLocation(parsed.locationName);
						if (loc) {
							await api.updateCheckIn($activeNet.id, ci.id, { location: loc.label, lat: loc.lat, lon: loc.lon } as any);
							showToast(`${parsed.callsign} → ${loc.label}`, 'success');
						} else {
							await api.updateCheckIn($activeNet.id, ci.id, { location: parsed.locationName } as any);
							showToast(`${parsed.callsign} location: ${parsed.locationName}`, 'success');
						}
					} else {
						showToast('Location required: name or lat lon', 'error');
						break;
					}
					break;
				}
				case 'checkpoint_passage': {
					const seqNum = parseInt(parsed.checkpointRef, 10);
					const cp = $orderedCheckpoints.find(c => c.meta.sequenceNumber === seqNum);
					if (!cp) { showToast(`Checkpoint #${seqNum} not found`, 'error'); break; }
					await api.logPassage($activeNet.id, cp.meta.annotationId, { label: parsed.label });
					showToast(`${parsed.label} passed CP${seqNum} (${cp.annotation.label})`, 'success');
					break;
				}
				case 'lead_passage':
				case 'sweep_passage': {
					const seqNum = parseInt(parsed.checkpointRef, 10);
					const cp = $orderedCheckpoints.find(c => c.meta.sequenceNumber === seqNum);
					if (!cp) { showToast(`Checkpoint #${seqNum} not found`, 'error'); break; }
					const label = parsed.type === 'lead_passage' ? 'LEAD' : 'SWEEP';
					await api.logPassage($activeNet.id, cp.meta.annotationId, { label });
					showToast(`${label} passed CP${seqNum} (${cp.annotation.label})`, 'success');
					break;
				}
				case 'sag':
					// A SAG request is a multi-field record (pickup, dropoff, N rider
					// slots) that cannot be committed from one typed line — the palette
					// hands off to the real composer instead, prefilled with whatever
					// free text followed "sag " as the reason.
					currentTab = 'sag';
					sagComposerSeed.set({ reason: parsed.rest });
					break;
				case 'close': {
					// "close <stop>" — resolve the stop by sequence number ("close 3" /
					// "close cp3") or by a label substring, then run the exact same
					// sweep-gated close the Course board's own button does, so the
					// refusal (and its override path) behaves identically either way.
					currentTab = 'course';
					courseRequestedTab.set('stops');
					const rest = parsed.rest.trim();
					if (!rest) { quickAddRef?.focus(); return; }
					const seqMatch = rest.match(/^(?:cp)?\s*(\d+)/i);
					let cp = seqMatch
						? $orderedCheckpoints.find((c) => c.meta.sequenceNumber === parseInt(seqMatch[1], 10))
						: undefined;
					if (!cp) {
						cp = $orderedCheckpoints.find((c) => c.annotation.label.toLowerCase().includes(rest.toLowerCase()));
					}
					if (!cp) { showToast(`Could not find a stop matching "${rest}"`, 'error'); return; }
					const result = await closeStationChecked(cp.meta.annotationId);
					// Success and unexpected failures are toasted by closeStation()
					// itself; only the gate refusals are re-stated here, because
					// only here do we know the operator is one tab away from the
					// override form rather than looking straight at it.
					if (result.ok) return;
					if (result.gate === 'sweep_not_passed') {
						showToast(`${result.stationLabel} can't close yet — the sweep hasn't passed it. Net control can override from the stop's card below.`, 'error', 8000);
					} else if (result.gate === 'ncs_required') {
						showToast('Only net control or an admin can override the sweep gate', 'error', 8000);
					} else if (result.gate === 'already_closed') {
						showToast(`${cp.annotation.label} was already closed`, 'info');
					}
					return;
				}
				case 'incident':
					// Not yet a ride-mode record type — an "incident" is either a rider
					// exception (Riders tab), a mission, or a plain note, and the palette
					// cannot guess which without more fields than one typed line carries.
					// Point at the closest real surface instead of silently dropping it.
					currentTab = 'course';
					courseRequestedTab.set('riders');
					showToast('Incidents aren’t one ride-mode record — opening the Riders log; use a note or mission for anything else.', 'info');
					return;
				case 'call': {
					// Click-to-call by name (#130): "call sag 2", "call 1012", "KD4VVC call".
					if (!$canOperate) { showToast('Only operators can place calls.', 'error'); break; }
					if (!$phoneBook.on) { showToast('This net isn’t linked to the event on air in Tailgate.', 'error'); break; }
					const hits = findCallTargets(parsed.target, $phoneBook.seats);
					if (hits.length === 0) { showToast(`No Tailgate role matches “${parsed.target}” in this net.`, 'error'); break; }
					if (hits.length > 1) {
						showToast(`“${parsed.target}” matches ${hits.map(seatCallLabel).join(', ')}: type the number.`, 'error', 6000);
						break;
					}
					if ($callBlocked) { showToast($callBlocked, 'error'); break; }
					pushCmdHistory(quickAddInput);
					quickAddInput = '';
					searchResults = [];
					cmdAutocomplete = null;
					cmdModeLabel = '';
					cmdParsed = { type: 'unknown', raw: '' };
					// The confirm takes focus and gives it back to the command bar.
					requestCall({ netId: $activeNet.id, associationId: hits[0].association.id, anchor: quickAddRef ?? null });
					return;
				}
				case 'unknown':
					showToast('Unrecognized command', 'error');
					quickAddRef?.focus();
					return;
			}
			pushCmdHistory(quickAddInput);
			quickAddInput = '';
			searchResults = [];
			cmdAutocomplete = null;
			cmdModeLabel = '';
			cmdParsed = { type: 'unknown', raw: '' };
		} catch (e: any) {
			showToast(e?.message || 'Command failed', 'error');
		}

		quickAddRef?.focus();
	}

	function handleCmdKeydown(e: KeyboardEvent) {
		// Tab completion
		if (e.key === 'Tab' && cmdAutocomplete?.suggestions.length) {
			e.preventDefault();
			selectAcSuggestion(cmdAutocomplete.suggestions[cmdAcIndex]);
			return;
		}

		// Enter executes
		if (e.key === 'Enter') {
			// If autocomplete is showing and a suggestion is highlighted, complete it first
			if (cmdAutocomplete?.suggestions.length && cmdAcIndex >= 0) {
				// If user is mid-word on a callsign/action, complete; otherwise execute
				const ctx = cmdAutocomplete;
				if (ctx.partial && ctx.suggestions.length > 0 && ctx.phase !== 'note_text' && ctx.phase !== 'mission_title') {
					e.preventDefault();
					selectAcSuggestion(ctx.suggestions[cmdAcIndex]);
					return;
				}
			}
			e.preventDefault();
			handleQuickAdd();
			return;
		}

		// Arrow keys for autocomplete navigation
		if (e.key === 'ArrowDown') {
			if (cmdAutocomplete?.suggestions.length) {
				e.preventDefault();
				cmdAcIndex = Math.min(cmdAcIndex + 1, cmdAutocomplete.suggestions.length - 1);
				return;
			}
			// Command history (down = newer)
			if (cmdHistoryPos > 0) {
				e.preventDefault();
				cmdHistoryPos--;
				quickAddInput = cmdHistory[cmdHistoryPos];
				updateParsedCommand();
				return;
			} else if (cmdHistoryPos === 0) {
				e.preventDefault();
				cmdHistoryPos = -1;
				quickAddInput = cmdSavedInput;
				updateParsedCommand();
				return;
			}
			return;
		}

		if (e.key === 'ArrowUp') {
			if (cmdAutocomplete?.suggestions.length) {
				e.preventDefault();
				cmdAcIndex = Math.max(cmdAcIndex - 1, 0);
				return;
			}
			// Command history (up = older)
			if (cmdHistory.length > 0 && cmdHistoryPos < cmdHistory.length - 1) {
				e.preventDefault();
				if (cmdHistoryPos === -1) cmdSavedInput = quickAddInput;
				cmdHistoryPos++;
				quickAddInput = cmdHistory[cmdHistoryPos];
				updateParsedCommand();
				return;
			}
			return;
		}

		// Escape clears
		if (e.key === 'Escape') {
			e.preventDefault();
			quickAddInput = '';
			searchResults = [];
			cmdAutocomplete = null;
			cmdModeLabel = '';
			cmdParsed = { type: 'unknown', raw: '' };
			cmdHistoryPos = -1;
			quickAddRef?.focus();
			return;
		}
	}

	/** Dynamic hint text based on parse state */
	function getCmdHint(parsed: ParsedCommand, ac: AutocompleteContext | null): string {
		if (!quickAddInput.trim()) return '';
		if (parsed.type === 'unknown' && quickAddInput.trim().length > 0) {
			const first = quickAddInput.trim().split(/\s+/)[0].toLowerCase();
			if (first === 'mission') return 'Type mission title and press Enter';
			return '';
		}
		if (ac?.phase === 'action') return 'status \u00b7 note \u00b7 assign \u00b7 loc \u00b7 out';
		if (ac?.phase === 'note_text') return 'Type note text and press Enter';
		if (ac?.phase === 'mission_title') return 'Type mission title and press Enter';
		if (ac?.phase === 'mission_name') return 'Type or select mission name';
		if (ac?.phase === 'location') return 'Annotation name or lat lon';
		if (ac?.phase === 'category') return 'Station category';
		return '';
	}

	const cmdHint = $derived(getCmdHint(cmdParsed, cmdAutocomplete));

	/** Check-in ids (and "pins") with a roster request in flight. */
	let rosterBusy = $state<Set<string>>(new Set());
	function setRosterBusy(id: string, on: boolean) {
		const next = new Set(rosterBusy);
		if (on) next.add(id);
		else next.delete(id);
		rosterBusy = next;
	}

	let flashTimer: ReturnType<typeof setTimeout> | null = null;
	/** Replay the row's highlight flash (also used by the command bar's dedup). */
	async function flashCheckIn(id: string) {
		if (flashTimer) clearTimeout(flashTimer);
		// Clear first so a second flash on the same row restarts the animation.
		highlightedCheckInId = null;
		await tick();
		highlightedCheckInId = id;
		flashTimer = setTimeout(() => { highlightedCheckInId = null; }, 2000);
	}

	/** Every roster write goes through this: busy row, error toast + revert, success flash (review F9). */
	const rosterAction = createRosterAction({
		isBusy: (k) => rosterBusy.has(k),
		setBusy: setRosterBusy,
		notify: (msg, kind, duration) => showToast(msg, kind, duration),
		flash: (k) => {
			const mid = missionIdFromKey(k);
			if (mid) void flashMission(mid);
			else if ($checkIns.some((c) => c.id === k)) void flashCheckIn(k);
		},
		announce
	});

	/** "N4MED (Medic 1)" or "N4MED", for toasts and spoken confirmations. */
	function ciLabel(ci: NetCheckIn): string {
		return ci.tacticalCall ? `${ci.callsign} (${ci.tacticalCall})` : ci.callsign;
	}

	/** Put a native select back to the stored value after a skipped or failed write. */
	function revertSelect(el: HTMLSelectElement | undefined, value: string) {
		return el ? () => { el.value = value; } : undefined;
	}

	/** The status pill shows the stored value, so a failed change needs no revert: the toast says it didn't save. */
	async function handleStatusChange(ci: NetCheckIn, newStatus: OperatorStatus, opts: { from?: 'roster' | 'missions' } = {}): Promise<boolean> {
		const net = $activeNet;
		if (!net || newStatus === ci.status) return false;
		// The neighbour below (or above) takes focus if a filter hides the moved row.
		const neighbourId = rowNeighbourId(ci.id);
		const r = await rosterAction({
			key: ci.id,
			what: `change ${ci.callsign}'s status`,
			run: () => api.updateCheckIn(net.id, ci.id, { status: newStatus }),
			// The flash waits for the row to land in its new section (followStatus).
			flash: false,
			okAnnounce: `${ciLabel(ci)}: ${statusLabel(newStatus)}`
		});
		if (r.status !== 'ok') return false;
		// From a mission's station list the row stays put (same mission, same
		// station) and its pill keeps focus; the roster row follows by itself.
		if (opts.from !== 'missions') startFollow({ id: ci.id, status: newStatus, neighbourId, checkout: false });
		return true;
	}

	/** The row after (else before) this one on screen: it takes focus if the row leaves view. */
	function rowNeighbourId(id: string): string | null {
		const order = rosterRowOrder;
		const at = order.findIndex((c) => c.id === id);
		return (order[at + 1] ?? order[at - 1])?.id ?? null;
	}

	function startFollow(f: FollowStatus) {
		followStatus = f;
		if (followTimer) clearTimeout(followTimer);
		// The new status arrives over the socket; if it never does, still confirm.
		followTimer = setTimeout(() => {
			if (followStatus?.id === f.id) {
				followStatus = null;
				void flashCheckIn(f.id);
			}
		}, 4000);
	}

	// ---- Keep your place after a status change (review F6) -------------------
	// A status change can move the row to another section, which remounts it,
	// so the row itself can't hold on to focus. When the new status lands:
	// after tick(), focus the row's status pill, scroll it into view
	// (block 'nearest', clear of the sticky command bar and section header)
	// and flash it. If a filter (or the collapsed Checked out section) now
	// hides it, say so and focus its neighbour. Focus only moves if the NCS
	// hasn't moved on: it is on <body> (the row remounted) or still in the row.
	type FollowStatus = { id: string; status: OperatorStatus; neighbourId: string | null; checkout: boolean };
	let followStatus = $state<FollowStatus | null>(null);
	let followTimer: ReturnType<typeof setTimeout> | null = null;

	function focusIsFree(rowId: string): boolean {
		const a = document.activeElement;
		if (!a || a === document.body) return true;
		return a.closest<HTMLElement>('.operator-card')?.dataset.id === rowId;
	}

	$effect(() => {
		const f = followStatus;
		if (!f) return;
		const ci = $checkIns.find((c) => c.id === f.id);
		if (!ci || ci.status !== f.status) return;
		followStatus = null;
		if (followTimer) { clearTimeout(followTimer); followTimer = null; }
		const filteredOut = !displayedCheckIns.some((c) => c.id === f.id);
		const collapsed = f.checkout && !isGroupOpen('out');
		void tick().then(() => {
			const free = focusIsFree(f.id);
			const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
			const behavior: ScrollBehavior = reduce ? 'auto' : 'smooth';
			if (!filteredOut && !collapsed) {
				const row = document.querySelector<HTMLElement>(`.operator-card[data-id="${CSS.escape(f.id)}"]`);
				// A checked-out row has no pill: its Check back in button holds the place.
				const own =
					row?.querySelector<HTMLElement>('button.rr-pill') ??
					row?.querySelector<HTMLElement>('.rr-id') ??
					row?.querySelector<HTMLElement>('button');
				if (free) {
					own?.focus({ preventScroll: true });
					row?.scrollIntoView({ behavior, block: 'nearest' });
				}
				void flashCheckIn(f.id);
				if (own || !free) return;
			}
			if (filteredOut || collapsed) {
				announce(
					filteredOut
						? `${ciLabel(ci)} is now ${statusLabel(f.status)}. The filter (${filterDescription(rosterFilter)}) hides it.`
						: `${ciLabel(ci)} checked out; in Checked out (collapsed).`
				);
			}
			if (!free) return;
			const next = f.neighbourId
				? document.querySelector<HTMLElement>(`.operator-card[data-id="${CSS.escape(f.neighbourId)}"]`)
				: null;
			const target = next?.querySelector<HTMLElement>('.rr-id') ?? quickAddRef;
			target?.focus({ preventScroll: true });
			next?.scrollIntoView({ behavior, block: 'nearest' });
		});
	});

	function handleTrafficChange(ci: NetCheckIn, newTraffic: TrafficType, el?: HTMLSelectElement) {
		const net = $activeNet;
		if (!net) return;
		return rosterAction({
			key: ci.id,
			what: `change ${ci.callsign}'s traffic`,
			run: () => api.updateCheckIn(net.id, ci.id, { traffic: newTraffic }),
			revert: revertSelect(el, ci.traffic || 'none'),
			okAnnounce: newTraffic === 'none' ? `${ciLabel(ci)}: no traffic` : `${ciLabel(ci)}: ${trafficLabel(newTraffic)} traffic`
		});
	}

	function handleCategoryChange(ci: NetCheckIn, newCategory: StationCategory, el?: HTMLSelectElement) {
		const net = $activeNet;
		if (!net) return;
		return rosterAction({
			key: ci.id,
			what: `change ${ci.callsign}'s category`,
			run: () => api.updateCheckIn(net.id, ci.id, { category: newCategory }),
			revert: revertSelect(el, ci.category || 'general'),
			okAnnounce: `${ciLabel(ci)}: ${stationCategoryMeta[newCategory]?.label ?? newCategory}`
		});
	}

	async function handleCheckOut(ci: NetCheckIn) {
		if (!$activeNet || rosterBusy.has(ci.id)) return;
		const label = ci.tacticalCall ? `${ci.callsign} (${ci.tacticalCall})` : ci.callsign;
		// Checked out usually starts collapsed, so the row leaves view: keep the place (review F6).
		const neighbourId = rowNeighbourId(ci.id);
		setRosterBusy(ci.id, true);
		try {
			await api.checkOut($activeNet.id, ci.id);
			startFollow({ id: ci.id, status: 'released', neighbourId, checkout: true });
			showToast(`${label} checked out.`, 'info', 8000, { label: 'Undo', run: () => void handleReCheckIn(ci) });
		} catch (e) {
			showToast(`Couldn't check ${ci.callsign} out: ${e instanceof Error ? e.message : 'try again'}`, 'error', 6000);
		} finally {
			setRosterBusy(ci.id, false);
		}
	}

	async function handleReCheckIn(ci: NetCheckIn) {
		if (!$activeNet || rosterBusy.has(ci.id)) return;
		setRosterBusy(ci.id, true);
		try {
			const fresh = await api.reCheckIn($activeNet.id, ci.id);
			const label = fresh.tacticalCall ? `${fresh.callsign} (${fresh.tacticalCall})` : fresh.callsign;
			showToast(`${label} checked back in.`, 'success');
		} catch (e) {
			showToast(e instanceof ApiError || e instanceof Error ? e.message : `Couldn't check ${ci.callsign} back in.`, 'error', 6000);
		} finally {
			setRosterBusy(ci.id, false);
		}
	}

	/** The busy key for a station: its active check-in row, else the callsign. */
	function pinKey(callsign: string): string {
		return $checkIns.find((c) => c.callsign === callsign && c.status !== 'released')?.id ?? `pin:${callsign}`;
	}

	function handlePinStation(callsign: string) {
		const net = $activeNet;
		if (!net) return;
		return rosterAction({
			key: pinKey(callsign),
			what: `pin ${callsign}`,
			run: () => api.pinStation(net.id, callsign),
			onSuccess: (n) => activeNet.set(n),
			okAnnounce: `${callsign} pinned to the strip`
		});
	}

	function handleUnpinStation(callsign: string) {
		const net = $activeNet;
		if (!net) return;
		return rosterAction({
			key: pinKey(callsign),
			what: `unpin ${callsign}`,
			run: () => api.unpinStation(net.id, callsign),
			onSuccess: (n) => activeNet.set(n),
			okAnnounce: `${callsign} unpinned`
		});
	}

	let dragPinCallsign = $state<string | null>(null);

	function onPinDragStart(e: DragEvent, callsign: string) {
		dragPinCallsign = callsign;
		if (e.dataTransfer) {
			e.dataTransfer.effectAllowed = 'move';
			e.dataTransfer.setData('text/plain', callsign);
		}
	}

	function onPinDragOver(e: DragEvent) {
		e.preventDefault();
		if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
	}

	async function onPinDrop(e: DragEvent, targetCallsign: string) {
		e.preventDefault();
		if (!$activeNet || !dragPinCallsign || dragPinCallsign === targetCallsign) return;

		const pins = [...($activeNet.pinnedStations || [])];
		const fromIdx = pins.indexOf(dragPinCallsign);
		const toIdx = pins.indexOf(targetCallsign);
		if (fromIdx === -1 || toIdx === -1) return;

		pins.splice(fromIdx, 1);
		pins.splice(toIdx, 0, dragPinCallsign);

		dragPinCallsign = null;
		const netId = $activeNet.id;
		await rosterAction({
			key: 'pins',
			what: 'reorder the pinned stations',
			flash: false,
			run: () => api.reorderPins(netId, pins),
			onSuccess: (n) => activeNet.set(n),
			okAnnounce: 'Pinned stations reordered'
		});
	}

	/**
	 * Take the NCS to a station's row (pin chip, command-bar "Find", a station
	 * name in a mission: review M21): clear the filter if it hides the row,
	 * open its section if it is collapsed, scroll it in below the sticky
	 * command bar and flash it. Rows carry scroll-margin-top for the sticky
	 * bar. `focus` puts focus on the row's name (the mission jump; the command
	 * bar keeps its own focus).
	 */
	async function goToStation(ci: NetCheckIn, opts: { focus?: boolean } = {}) {
		if (currentTab !== 'roster') currentTab = 'roster';
		const group = rosterGroupOf(ci, rosterSortNow($ageClock, sortHeldAt), $weatherCheckInIds.has(ci.id));
		const jump = stationJump(ci, rosterFilter, $ageClock, attentionIds, group, isGroupOpen(group));
		if (jump.clearFilter) {
			rosterFilter = NO_FILTER;
			announce(`Filter cleared to show ${ci.callsign}`);
		}
		if (jump.openGroup) setGroupOpen(jump.openGroup, true, false);
		await tick();
		const el = document.querySelector<HTMLElement>(`.operator-card[data-id="${CSS.escape(ci.id)}"]`);
		if (el) {
			const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
			if (opts.focus) el.querySelector<HTMLElement>('.rr-id')?.focus({ preventScroll: true });
			el.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'nearest' });
		}
		void flashCheckIn(ci.id);
	}

	/**
	 * Take the NCS to a mission (its name on a roster row, a SitBoard row:
	 * review M21): the Missions tab, its group opened if collapsed (Closed,
	 * for now only), the mission expanded, scrolled in, flashed, and focus on
	 * its title.
	 */
	async function goToMission(id: string) {
		const m = $missions.find((x) => x.id === id);
		if (currentTab !== 'missions') currentTab = 'missions';
		if (!m) {
			showToast('That mission is no longer in this net', 'error');
			return;
		}
		const hasDraft = noteMissionId !== null && noteContent.trim() !== '';
		const jump = missionJump(m, missionStationCount(m.id), missionOpen, isMissionGroupOpen, hasDraft);
		if (jump.keepDraftOf) {
			// The jump may come from another tab, where the NCS can't see the
			// composer close: keep the text and say where it is.
			const draftOf = jump.keepDraftOf;
			missionNoteDrafts.set(draftOf, { content: noteContent, category: noteCategory, severity: noteSeverity });
			const title = $missions.find((x) => x.id === draftOf)?.title ?? 'the other mission';
			showToast(`Note draft kept on ${title}`, 'info', 6000, {
				label: 'Reopen',
				run: () => void goToMission(draftOf).then(() => setMissionOpen({ id: draftOf, section: 'note' }))
			});
		}
		if (jump.openGroup) setMissionGroupOpen(jump.openGroup, true, false);
		setMissionOpen(jump.open);
		await tick();
		const card = missionCardEl(m.id);
		if (card) {
			const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
			revealMissionCard(card, card.querySelector<HTMLElement>('.mc-title'), reduce ? 'auto' : 'smooth')?.focus({ preventScroll: true });
		}
		void flashMission(m.id);
	}

	function isPinned(callsign: string): boolean {
		return $activeNet?.pinnedStations?.includes(callsign) ?? false;
	}

	// ---- Roll call (review F8) -----------------------------------------------
	// Starting a roll call marks nobody missed: every station is "awaiting"
	// (amber) until it answers. Misses are counted when the roll call is
	// closed, or when a new one replaces it, which asks first.
	let rollCallIsOpen = $derived(rollCallOpen($activeNet));
	let rollCallAwaiting = $derived(awaitingIds($activeNet, $checkIns));
	let rollCallNow = $derived(rollCallProgress($activeNet, $checkIns));

	/** Keep the net we hold in step with a roll-call response (the WebSocket echo follows). */
	function adoptNet(n: Net) {
		if ($activeNet && n && n.id === $activeNet.id) activeNet.set(n);
	}

	function handleRollCall() {
		if (!$activeNet || rollCallPending) return;
		if (rollCallIsOpen) {
			openRollCallDialog();
			return;
		}
		void startRollCall(false);
	}

	async function startRollCall(force: boolean) {
		const net = $activeNet;
		if (!net || rollCallPending) return;
		const before = rollCallNow;
		rollCallPending = true;
		rollCallError = null;
		try {
			const n = await api.startRollCall(net.id, force);
			adoptNet(n);
			const awaited = $activeCheckIns.length;
			const started = `Roll call started: ${awaited} station${awaited === 1 ? '' : 's'} awaiting.`;
			showToast(force && before ? `${rollCallClosedText(before)} ${started}` : started, 'info');
			showRollCallDialog = false;
		} catch (e) {
			if (e instanceof ApiError && e.status === 409 && e.body.code === 'rollcall_open') {
				// Someone else started one first: ask, as for our own.
				openRollCallDialog();
			} else if (showRollCallDialog) {
				rollCallError = actionErrorMessage('start the roll call', e);
			} else {
				showToast(actionErrorMessage('start the roll call', e), 'error', ROSTER_ERROR_TOAST_MS);
			}
		} finally {
			rollCallPending = false;
		}
	}

	async function closeRollCall() {
		const net = $activeNet;
		if (!net || rollCallPending) return;
		const before = rollCallNow;
		rollCallPending = true;
		try {
			const n = await api.closeRollCall(net.id);
			adoptNet(n);
			const msg = before ? rollCallClosedText(before) : 'Roll call closed.';
			showToast(msg, 'info');
			announce(msg);
			// The progress line (and its Close button) unmounts: hold the place on Roll call.
			await tick();
			const a = document.activeElement;
			if (!a || a === document.body) document.querySelector<HTMLElement>('.rc-btn')?.focus();
		} catch (e) {
			showToast(actionErrorMessage('close the roll call', e), 'error', ROSTER_ERROR_TOAST_MS);
		} finally {
			rollCallPending = false;
		}
	}

	function openRollCallDialog() {
		rollCallError = null;
		rollCallInvoker = document.activeElement as HTMLElement | null;
		closePopovers();
		showRollCallDialog = true;
	}

	function cancelRollCallDialog() {
		if (rollCallPending) return;
		showRollCallDialog = false;
	}

	// Cancel takes initial focus; focus goes back to the invoker on close.
	$effect(() => {
		if (!rollCallDialogEl) return;
		rollCallCancelEl?.focus();
		return () => {
			const back = rollCallInvoker;
			rollCallInvoker = null;
			if (back?.isConnected) back.focus();
		};
	});

	function handleRollCallResponse(ci: NetCheckIn) {
		const net = $activeNet;
		if (!net) return;
		// During a roll call the NCS answers row after row: the next station
		// still awaited (in screen order) is where focus goes once this
		// row's Responded button is gone.
		const order = rosterRowOrder.map((c) => c.id);
		const at = order.indexOf(ci.id);
		const nextId = [...order.slice(at + 1), ...order.slice(0, Math.max(at, 0))]
			.find((id) => id !== ci.id && rollCallAwaiting.has(id)) ?? null;
		return rosterAction({
			key: ci.id,
			what: `record ${ci.callsign}'s roll-call response`,
			run: () => api.recordRollCallResponse(net.id, ci.id),
			okAnnounce: rollCallNow
				? `${ciLabel(ci)} answered. ${rollCallNow.answered + (rollCallAwaiting.has(ci.id) ? 1 : 0)} of ${rollCallNow.total} answered`
				: `${ciLabel(ci)} responded to roll call`,
			onSuccess: () => { followAnswer = { id: ci.id, nextId }; }
		});
	}

	// After a Responded press, once the row no longer offers the button (the
	// WebSocket echo), keep the keyboard place: the next awaited row's
	// Responded button, or this row's status pill.
	let followAnswer = $state<{ id: string; nextId: string | null } | null>(null);
	$effect(() => {
		const f = followAnswer;
		if (!f) return;
		const ci = $checkIns.find((c) => c.id === f.id);
		if (!ci || ci.rollCallPending || ci.missedRollCalls > 0) return;
		followAnswer = null;
		void tick().then(() => {
			if (!focusIsFree(f.id)) return;
			const rowOf = (id: string) => document.querySelector<HTMLElement>(`.operator-card[data-id="${CSS.escape(id)}"]`);
			const next = f.nextId ? rowOf(f.nextId)?.querySelector<HTMLElement>('.rr-responded') : null;
			const target = next ?? rowOf(f.id)?.querySelector<HTMLElement>('button.rr-pill') ?? null;
			if (!target) return;
			target.focus({ preventScroll: true });
			const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
			target.closest('.operator-card')?.scrollIntoView({ behavior: reduce ? 'auto' : 'smooth', block: 'nearest' });
		});
	});

	function requestCloseNet() {
		if (!$activeNet) return;
		closeError = null;
		closeDialogInvoker = document.activeElement as HTMLElement | null;
		closePopovers();
		showCloseDialog = true;
	}

	function finishCloseDialog(succeeded: boolean) {
		closeDialogSucceeded = succeeded;
		showCloseDialog = false;
	}

	async function confirmCloseNet() {
		if (!$activeNet || closePending) return;
		closePending = true;
		closeError = null;
		try {
			const { summary } = await api.closeNet($activeNet.id);
			closedSummary = summary;
			clearNetControl();
			showToast(
				`Net closed — ${summary.duration}, ${summary.totalCheckIns} check-ins, ${summary.totalMissions} missions.`,
				'info',
				6000
			);
			finishCloseDialog(true);
		} catch (e) {
			closeError = e instanceof ApiError ? e.message : 'Close net failed. The net is still open.';
			console.error('Close net failed:', e);
		} finally {
			closePending = false;
		}
	}

	// --- Popovers -------------------------------------------------------------

	function openPopover(anchor: HTMLElement | null, align: 'left' | 'right') {
		if (!anchor) return;
		const r = anchor.getBoundingClientRect();
		popTop = r.bottom + 6;
		popLeft = popoverLeft(r, align, window.innerWidth);
		// Once the menu is drawn, place it by its real width so it sits
		// against its anchor rather than where the widest menu would.
		void tick().then(() => {
			const menu = document.querySelector<HTMLElement>('.pop-menu');
			if (menu) popLeft = popoverLeft(r, align, window.innerWidth, menu.offsetWidth);
		});
	}

	function closePopovers() {
		lifecycleOpen = false;
		moreOpen = false;
	}

	// Dismiss an open popover on an outside press, or whenever the anchor could
	// have moved out from under it.
	$effect(() => {
		if (!lifecycleOpen && !moreOpen) return;
		const onDown = (e: PointerEvent) => {
			const t = e.target as HTMLElement;
			if (
				t.closest('.pop-menu') ||
				t === stateChipEl ||
				t === moreBtnEl ||
				t.closest('.net-state-chip') ||
				t.closest('.more-btn')
			) return;
			closePopovers();
		};
		const onScrollOrResize = () => closePopovers();
		window.addEventListener('pointerdown', onDown, true);
		window.addEventListener('scroll', onScrollOrResize, true);
		window.addEventListener('resize', onScrollOrResize);
		return () => {
			window.removeEventListener('pointerdown', onDown, true);
			window.removeEventListener('scroll', onScrollOrResize, true);
			window.removeEventListener('resize', onScrollOrResize);
		};
	});

	/**
	 * Open a <dialog> modally.
	 *
	 * showModal() is what buys the behaviour this panel used to hand-roll and
	 * got wrong: everything outside the dialog goes inert (the old loop walked
	 * document.body.children and skipped any node containing the dialog — which
	 * is the single SvelteKit app root, so nothing was ever made inert), Tab is
	 * trapped, background scroll is suppressed, and Escape is handled by the UA.
	 */
	function modalDialog(node: HTMLDialogElement) {
		node.showModal();
		return {
			destroy() {
				if (node.open) node.close();
			}
		};
	}

	// Tailgate event link for the active net (#127): on net change, on every
	// WebSocket reconnect (the hub has no on-connect push) and when a
	// Tailgate link appears or goes away.
	let tgNetId = $derived($activeNet?.id ?? '');
	let tgAppLinked = $derived($tailgateLink.linked);
	$effect(() => {
		if (tgNetId && $connectionState === 'connected') {
			void tgAppLinked;
			void loadNetTailgate(tgNetId);
		}
	});

	function handleWindowKeydown(e: KeyboardEvent) {
		// The close-net dialog is a native modal: the UA closes it on Escape and
		// traps Tab inside it, so there is nothing to do here.
		if (showCloseDialog || showRollCallDialog) return;
		if ((lifecycleOpen || moreOpen) && e.key === 'Escape') {
			e.preventDefault();
			const back = lifecycleOpen ? stateChipEl : moreBtnEl;
			closePopovers();
			back?.focus();
		}
	}

	// Set initial focus and restore it on close. Inertness, the Tab trap, the
	// scroll lock and Escape all belong to showModal() now (see modalDialog).
	$effect(() => {
		if (!closeDialogEl) return;

		// Cancel, never the danger button, takes initial focus.
		closeCancelEl?.focus();

		return () => {
			// On success the invoking row, the chip and the whole active-net
			// header unmount with the net, so headerEl and the invoker are both
			// detached by now; without the panel-root fallback focus would drop
			// to <body> and a keyboard operator would lose their place.
			const target =
				closeDialogSucceeded && headerEl?.isConnected ? headerEl : closeDialogInvoker;
			if (target?.isConnected) target.focus();
			else panelRootEl?.focus();
			closeDialogSucceeded = false;
			closeDialogInvoker = null;
		};
	});

	// More opened: with no title yet the title takes focus, else the form's
	// first field, the location.
	$effect(() => {
		if (showMissionForm) {
			queueMicrotask(() => (newMissionTitle.trim() ? locFieldTriggerEl : titleEl)?.focus());
		}
	});

	/** What the folded More form holds beyond the title (shown on More). */
	let missionExtras = $derived(
		missionDraftExtras({
			priority: newMissionPriority,
			location: missionLocLabel || (missionLocLat != null ? 'point' : ''),
			description: newMissionDesc,
			assignees: newMissionAssigneeIds.length,
			links: selectedAnnotationIds.length
		})
	);

	/** More folds and unfolds the form; its fields are kept (Cancel clears them). */
	function toggleMissionMore() {
		if (showMissionForm) {
			showMissionForm = false;
			locOpen = false;
			titleEl?.focus();
		} else {
			openNewMissionForm();
		}
	}

	/** The quick-create bar: Enter creates; Escape clears what is typed (and
	 *  the folded form), and only reaches the panel when there is nothing to clear. */
	function onQuickCreateKeydown(e: KeyboardEvent) {
		if (e.key === 'Enter' && !e.isComposing) {
			e.preventDefault();
			void handleCreateMission();
		} else if (e.key === 'Escape' && pickingOnMap) {
			// Map.svelte owns Escape during a map pick (see onFormKeydown): let it
			// through so the pick is cancelled, and keep the draft.
			return;
		} else if (e.key === 'Escape' && (newMissionTitle || showMissionForm || missionExtras > 0 || formError)) {
			e.preventDefault();
			e.stopPropagation();
			cancelMissionForm();
			titleEl?.focus();
		}
	}

	// Consume map-clicked coordinates into the location field (mirrors
	// LocationManager's mapClickedCoords effect).
	$effect(() => {
		if (!missionMapCoords) return;
		const { lat, lon } = missionMapCoords;
		const near = nearestAnnotation(lat, lon, locOptions, 100);
		unlinkStaleAutoLink();
		missionLocLat = lat;
		missionLocLon = lon;
		missionLocSource = 'map';
		missionLocNearId = near?.annotation.id ?? null;
		// An explicit label (a station/operator/mission marker the pick
		// landed on) wins over a merely-nearby annotation guess; a plain
		// background click behaves exactly as before.
		missionLocLabel = missionMapCoords.label ?? near?.annotation.label ?? '';
		// Dragging (or re-clicking) away from a what3words square / geocode
		// cell means the NCS is overriding it — the words/code are gone
		// because the pin is no longer in that square, which is correct and
		// honest.
		missionLocWords = '';
		missionLocNear = '';
		missionLocConfirmed = false;
		missionLocCode = '';
		srMessage = missionMapCoords.label
			? `Location set to ${missionMapCoords.label}`
			: near ? `Location set near ${near.annotation.label}` : `Location set to ${formatCoord(lat, lon)}`;
		pickingOnMap = false;
		onMissionMapCoordsConsumed?.();
	});

	// A pick-mode click landed on an existing annotation layer — snap the
	// location to it and, when it's a net-scoped, non-terminal location
	// option, link it to the mission (mirrors selectLocationAnnotation's own
	// list-pick behaviour). An annotation from another net (or otherwise not
	// in locOptions) still becomes the location text + coordinates, just
	// without being silently attached to this net's mission.
	$effect(() => {
		const pick = missionPickAnnotation;
		if (!pick) return;
		const a = $annotationList.find((x) => x.id === pick.id);
		if (a) {
			showMissionForm = true; // defensive; the form is already open
			selectLocationAnnotation(a, { lat: pick.lat, lon: pick.lon });
		}
		pickingOnMap = false;
		onMissionPickAnnotationConsumed?.();
	});

	// The map side cancelled (Esc) without ever sending coordinates back —
	// drop the panel's "picking" state so the trigger reverts.
	$effect(() => {
		if (!missionPickActive && pickingOnMap) {
			pickingOnMap = false;
		}
	});

	// Removes whatever annotation was auto-linked by a *previous* location
	// selection before a new selection overwrites autoLinkedAnnId — otherwise
	// switching location twice leaves the first pick's annotation linked to
	// the mission forever, invisibly (it no longer matches the location
	// chip, so nothing in the UI hints it's still selected).
	function unlinkStaleAutoLink() {
		if (autoLinkedAnnId && selectedAnnotationIds.includes(autoLinkedAnnId)) {
			selectedAnnotationIds = selectedAnnotationIds.filter((id) => id !== autoLinkedAnnId);
		}
		autoLinkedAnnId = null;
	}

	// fallback (the exact point clicked, when there was one) is used only for
	// LineString/Polygon geometry — clicking a spot on a route/area places
	// the mission there rather than at the route's midpoint. Point geometry
	// always wins over the fallback (see annotationPickPoint).
	function selectLocationAnnotation(a: Annotation, fallback?: { lat: number; lon: number }) {
		unlinkStaleAutoLink();
		const p = annotationPickPoint(a, fallback);
		if (p) {
			missionLocLat = p.lat;
			missionLocLon = p.lon;
		}
		missionLocLabel = a.label;
		missionLocSource = 'annotation';
		missionLocNearId = a.id;
		// A resolved geocode/w3w selection preceding this pick must not leave
		// stale words/code behind once the location has moved to an
		// annotation — same honesty rule as the missionMapCoords effect.
		missionLocWords = '';
		missionLocNear = '';
		missionLocCode = '';
		missionLocConfirmed = false;
		// Only link annotations that are actually valid location options for
		// this net (net-scoped, non-terminal) — an annotation picked off the
		// map that belongs to another net (or is terminal) still becomes the
		// mission's location text + coordinates, but is never silently
		// attached to this net's mission.
		if (locOptions.some((o) => o.id === a.id)) {
			if (!selectedAnnotationIds.includes(a.id)) {
				selectedAnnotationIds = [...selectedAnnotationIds, a.id];
			}
			autoLinkedAnnId = a.id;
		}
		locOpen = false;
		locQuery = '';
		srMessage = `Location set to ${a.label}`;
		queueMicrotask(() => locFieldTriggerEl?.focus());
	}

	function useTypedLocation() {
		const q = locQuery.trim();
		if (!q) return;
		unlinkStaleAutoLink();
		missionLocLabel = q;
		missionLocLat = null;
		missionLocLon = null;
		missionLocSource = 'typed';
		missionLocNearId = null;
		locOpen = false;
		locQuery = '';
		srMessage = `Location set to ${q}`;
		queueMicrotask(() => locFieldTriggerEl?.focus());
	}

	function useTypedCoords() {
		const lat = parseFloat(locCoordLat);
		const lon = parseFloat(locCoordLon);
		if (isNaN(lat) || lat < -90 || lat > 90) {
			locCoordError = 'Latitude must be −90 to 90';
			return;
		}
		if (isNaN(lon) || lon < -180 || lon > 180) {
			locCoordError = 'Longitude must be −180 to 180';
			return;
		}
		locCoordError = '';
		unlinkStaleAutoLink();
		missionLocLat = lat;
		missionLocLon = lon;
		missionLocSource = 'coords';
		missionLocNearId = null;
		locOpen = false;
		locCoordLat = '';
		locCoordLon = '';
		srMessage = missionLocLabel ? `Location set to ${missionLocLabel}` : `Location set to ${formatCoord(lat, lon)}`;
		queueMicrotask(() => locFieldTriggerEl?.focus());
	}

	function clearLocation() {
		missionLocLabel = '';
		missionLocLat = null;
		missionLocLon = null;
		missionLocSource = 'none';
		missionLocNearId = null;
		missionLocWords = '';
		missionLocNear = '';
		missionLocConfirmed = false;
		missionLocCode = '';
		unlinkStaleAutoLink();
		onClearMissionDraft?.();
		srMessage = 'Location cleared.';
		queueMicrotask(() => locFieldTriggerEl?.focus());
	}

	function startMapPick() {
		locOpen = false;
		locQuery = '';
		pickingOnMap = true;
		srMessage = 'Picking location on the map. Press Escape to cancel.';
		onPlaceMissionLocation?.(newMissionTitle.trim() || 'Mission location');
	}

	function onLocTriggerClick() {
		if (pickingOnMap) return;
		openLocPopover();
	}

	function openLocPopover() {
		// Clicking the chip body is forgiving for an unconfirmed resolve
		// (w3w/Plus Code/MGRS) — it re-flies to the pin (the confirmation
		// check) without auto-confirming.
		if (locNeedsConfirm && missionLocLat != null && missionLocLon != null) {
			flyToLocationPin(missionLocLat, missionLocLon);
		}
		locOpen = true;
		locQuery = missionLocSource !== 'none' ? missionLocLabel : '';
		locHighlight = 0;
		resetW3WSuggestState();
		queueMicrotask(() => {
			locSearchEl?.focus();
			locSearchEl?.select();
		});
	}

	// Closing on blur must not fire while focus is only moving to another
	// control inside the same popover (e.g. into the Coordinates fields).
	function onLocSearchBlur(e: FocusEvent) {
		const next = e.relatedTarget as Node | null;
		if (next && locPopoverEl?.contains(next)) return;
		setTimeout(() => { locOpen = false; }, 150);
	}

	// --- what3words -------------------------------------------------------

	function isMobileViewport(): boolean {
		return typeof window !== 'undefined' && window.matchMedia('(max-width: 768px)').matches;
	}

	// The panel lives in the bottom sheet on mobile — flying straight to the
	// pin's coordinates would centre it right where the sheet covers it.
	// Nudge the fly-to target north so the pin lands in the upper third of
	// the visible map instead (design §6.11's "ship this first" 5-liner).
	function latOffsetForSheet(lat: number, zoom: number): number {
		const metersPerPixel = (156543.03392 * Math.cos((lat * Math.PI) / 180)) / Math.pow(2, zoom);
		const pixelShift = 140;
		return (metersPerPixel * pixelShift) / 111320;
	}

	function flyToLocationPin(lat: number, lon: number) {
		const zoom = 16;
		const flyLat = isMobileViewport() ? lat + latOffsetForSheet(lat, zoom) : lat;
		onFlyTo?.(flyLat, lon, zoom);
	}

	function copyForW3WError(e: unknown): string {
		const code = e instanceof ApiError ? (e.body?.code as string | undefined) : undefined;
		switch (code) {
			case 'bad_words':
			case 'bad_request':
				return 'That isn’t a valid three-word address — check the spelling.';
			case 'quota_exceeded':
			case 'rate_limited':
				return 'what3words quota reached. Try again later, or use coordinates.';
			case 'invalid_key':
				return 'what3words rejected the API key. Check it in Settings.';
			case 'not_configured':
				return 'what3words isn’t configured. Add an API key in Settings.';
			default:
				return 'Couldn’t reach what3words. Check the connection, or use coordinates.';
		}
	}

	function resetW3WSuggestState() {
		if (w3wDebounce) {
			clearTimeout(w3wDebounce);
			w3wDebounce = null;
		}
		w3wSeq++;
		w3wSuggestions = [];
		w3wError = '';
		w3wSearchedQuery = '';
		w3wLoading = false;
	}

	// Fires on every keystroke while the query is what3words-shaped. Local
	// regex gate first (§9's quota guard) — a syntactically invalid or
	// too-short partial never reaches the network.
	function scheduleW3WSuggest() {
		if (w3wDebounce) {
			clearTimeout(w3wDebounce);
			w3wDebounce = null;
		}
		w3wSeq++;
		w3wSuggestions = [];
		w3wError = '';
		w3wSearchedQuery = '';
		if (!$w3wConfigured) {
			w3wLoading = false;
			return;
		}
		const q = locQuery.trim();
		if (!looksLikePartial(q) && !isFullAddress(q)) {
			w3wLoading = false;
			return;
		}
		const dotIdx = q.indexOf('.');
		if (dotIdx === -1 || q.slice(dotIdx + 1).length < 2) {
			w3wLoading = false;
			return;
		}
		w3wLoading = true; // optimistic — covers the debounce window too
		const seq = w3wSeq;
		w3wDebounce = setTimeout(() => { void runW3WSuggest(q, seq); }, 250);
	}

	async function runW3WSuggest(q: string, seq: number) {
		try {
			const center = getMapCenter?.() ?? null;
			const centroid = center ? null : annotationCentroid(locOptions);
			const focus = center ? { lat: center.lat, lon: center.lon } : (centroid ?? undefined);
			const resp = await api.w3wSuggest(q, focus);
			if (seq !== w3wSeq) return; // stale — a later keystroke has already superseded this
			w3wSuggestions = resp.suggestions ?? [];
			w3wSearchedQuery = q;
		} catch (e) {
			if (seq !== w3wSeq) return;
			w3wSuggestions = [];
			w3wError = copyForW3WError(e);
		} finally {
			if (seq === w3wSeq) w3wLoading = false;
		}
	}

	// The heart of the feature: resolve → draft pin → fly-to → unconfirmed
	// chip. The map fly-to is the safety check, not a nicety — a mis-heard
	// word lands you in another country, and this is how the NCS catches it.
	//
	// Guarded by the same w3wSeq generation counter runW3WSuggest uses: two
	// resolves can race (e.g. two suggestion rows triggered before either
	// response returns, or Enter on one address followed by Enter on a
	// retyped one before the first replies) and network order is not call
	// order, so an older response must never clobber a newer selection —
	// that would silently move the pin without the NCS asking for it.
	async function resolveW3W(words: string) {
		w3wLoading = true;
		w3wError = '';
		const seq = ++w3wSeq;
		try {
			const r = await api.w3wResolve(words);
			if (seq !== w3wSeq) return; // stale — a newer resolve/query has superseded this
			unlinkStaleAutoLink();
			const near = nearestAnnotation(r.lat, r.lon, locOptions, 100);
			const nearText = near?.annotation.label ?? r.nearestPlace ?? '';
			missionLocLat = r.lat;
			missionLocLon = r.lon;
			missionLocWords = r.words;
			missionLocNear = nearText;
			missionLocSource = 'w3w';
			missionLocCode = ''; // not a geocode selection
			missionLocNearId = near?.annotation.id ?? null;
			missionLocLabel = w3wLocationLabel(r.words, nearText || undefined);
			missionLocConfirmed = false;
			putReverse(r.lat, r.lon, r.words); // seed the reverse cache — free
			onSetMissionDraftPoint?.(r.lat, r.lon);
			flyToLocationPin(r.lat, r.lon);
			locOpen = false;
			locQuery = '';
			resetW3WSuggestState();
			srMessage = `Location set to ${formatWords(r.words)}${nearText ? `, near ${nearText}` : ''}. Shown on the map — confirm before creating.`;
			queueMicrotask(() => locFieldTriggerEl?.focus());
		} catch (e) {
			if (seq !== w3wSeq) return;
			w3wError = copyForW3WError(e);
		} finally {
			if (seq === w3wSeq) w3wLoading = false;
		}
	}

	function confirmLocation() {
		if (missionLocLat == null || missionLocLon == null) return;
		flyToLocationPin(missionLocLat, missionLocLon);
		missionLocConfirmed = true;
		srMessage = `Confirmed ${locChipPrimary} on the map.`;
	}

	function openW3WSettings() {
		// Settings and Net Control are mutually exclusive panels — opening
		// Settings unmounts this component and, with it, every mission-draft
		// field below (plain $state, no other persistence). Snapshot the
		// draft so onMount can restore it when the NCS comes back instead of
		// losing their in-progress mission over an API key paste.
		if (showMissionForm && $activeNet) {
			missionDraftBackup.set({
				netId: $activeNet.id,
				title: newMissionTitle,
				desc: newMissionDesc,
				priority: newMissionPriority,
				assigneeIds: [...newMissionAssigneeIds],
				locLabel: missionLocLabel,
				locLat: missionLocLat,
				locLon: missionLocLon,
				locSource: missionLocSource,
				locNearId: missionLocNearId,
				locWords: missionLocWords,
				locNear: missionLocNear,
				locConfirmed: missionLocConfirmed,
				locCode: missionLocCode,
				selectedAnnotationIds: [...selectedAnnotationIds],
			});
		}
		openSettings('what3words');
	}

	/** Shared copy handler for the reverse-formats row (§4) — one clipboard
	 * path for Plus Code / MGRS / what3words, "Copied" feedback keyed by
	 * which token was copied. Clipboard may be unavailable (permissions,
	 * insecure context) — this is a convenience, not worth an error row. */
	async function copyToken(kind: 'plus' | 'mgrs' | 'w3w', text: string) {
		if (!text) return;
		try {
			await navigator.clipboard?.writeText(text);
			reverseCopied = kind;
			setTimeout(() => { if (reverseCopied === kind) reverseCopied = null; }, 1500);
		} catch {
			// silent — see comment above
		}
	}

	// --- Offline geocodes (Plus Code / MGRS) — #94 -------------------------

	// Reference point for recovering a short Plus Code, and for shortening
	// the Plus Code shown in the reverse row — same order both places so the
	// code an operator reads out matches the code they'd type back in.
	// Captured fresh on every call; never stored, so a resolved code is
	// always a fixed lat/lon regardless of where the map pans afterward.
	function currentRefPoint(): RefPoint | null {
		// 1. Map centre — what the NCS is actually looking at. Same source the
		//    w3w autosuggest focus already uses.
		const c = getMapCenter?.();
		if (c) return { lat: c.lat, lon: c.lon };
		// 2. Net location centroid — the event's own footprint.
		const centroid = annotationCentroid(locOptions);
		if (centroid) return centroid;
		// 3. Our own GPS fix, when it's a real, non-stale one.
		const status = get(gpsStatus);
		if (status.fix && status.fix.mode >= 2 && !status.stale) {
			return { lat: status.fix.lat, lon: status.fix.lon };
		}
		return null;
	}

	// resolveW3W's success branch with the await removed — offline codes
	// resolve synchronously, but everything downstream (draft pin, fly-to,
	// unconfirmed chip, srMessage) is identical so the NCS gets the same
	// safety check regardless of which format they typed.
	function useGeocode(g: GeocodeResult) {
		unlinkStaleAutoLink();
		const near = nearestAnnotation(g.lat, g.lon, locOptions, 100);
		const nearText = near?.annotation.label ?? '';
		missionLocLat = g.lat;
		missionLocLon = g.lon;
		missionLocCode = g.label;
		missionLocWords = ''; // not a w3w selection
		missionLocNear = nearText;
		missionLocSource = g.format;
		missionLocNearId = near?.annotation.id ?? null;
		missionLocLabel = geocodeLocationLabel(
			g.format === 'mgrs' ? formatMGRSGroups(g.label) : g.label,
			nearText || undefined
		);
		missionLocConfirmed = false;
		onSetMissionDraftPoint?.(g.lat, g.lon);
		flyToLocationPin(g.lat, g.lon);
		locOpen = false;
		locQuery = '';
		resetW3WSuggestState();
		const formatName = g.format === 'mgrs' ? 'MGRS ' : 'Plus Code ';
		srMessage = `Location set to ${formatName}${missionLocLabel}. Shown on the map — confirm before creating.`;
		queueMicrotask(() => locFieldTriggerEl?.focus());
	}

	// Lazily resolve the ///words for whatever location is currently chosen,
	// module cache first. Silent on failure — a reverse lookup is a
	// convenience; failing loudly would be noise during an incident.
	$effect(() => {
		const lat = missionLocLat;
		const lon = missionLocLon;
		reverseWords = '';
		if (!$w3wConfigured || lat == null || lon == null) return;
		// Already showing the words as the primary label — no duplicate line.
		if (missionLocSource === 'w3w') return;
		const cached = cachedReverse(lat, lon);
		if (cached) {
			reverseWords = cached;
			return;
		}
		let cancelled = false;
		api.w3wReverse(lat, lon).then((r) => {
			if (cancelled) return;
			putReverse(lat, lon, r.words);
			reverseWords = r.words;
		}).catch(() => { /* silent — see comment above */ });
		return () => { cancelled = true; };
	});

	// Plus Code / MGRS reverse tokens — synchronous, no effect, no loading
	// state: the whole point of #94 is that these never touch the network.
	// Self-suppressed against the current source, same rule as the w3w leg.
	let reversePlusCode = $derived.by(() => {
		if (missionLocSource === 'pluscode' || missionLocLat == null || missionLocLon == null) return null;
		return formatPlusCode(missionLocLat, missionLocLon, currentRefPoint());
	});
	let reverseMGRS = $derived.by(() => {
		if (missionLocSource === 'mgrs' || missionLocLat == null || missionLocLon == null) return '';
		return formatMGRS(missionLocLat, missionLocLon, 4);
	});

	function commitLocRow(i: number) {
		if (i === 0) {
			// Enter on a complete code/address commits it directly instead of
			// requiring an arrow-down into the suggestion list first.
			if (locGeocode && !isGeocodeError(locGeocode)) {
				useGeocode(locGeocode);
				return;
			}
			if ($w3wConfigured && locIsFullAddress) {
				resolveW3W(locQuery.trim());
				return;
			}
			startMapPick();
			return;
		}
		if (i === 1 && geocodeRowCount === 1 && locGeocode && !isGeocodeError(locGeocode)) {
			useGeocode(locGeocode);
			return;
		}
		if (i >= 1 + geocodeRowCount && i < 1 + geocodeRowCount + w3wRowCount) {
			resolveW3W(w3wSuggestions[i - 1 - geocodeRowCount].words);
			return;
		}
		const annIdx = i - 1 - geocodeRowCount - w3wRowCount;
		if (annIdx >= 0 && annIdx < locFiltered.length) {
			selectLocationAnnotation(locFiltered[annIdx]);
			return;
		}
		if (showFreeTextRow) useTypedLocation();
	}

	// Keep the highlighted row in range as the filtered list shrinks.
	$effect(() => {
		if (locHighlight > locRowCount - 1) locHighlight = Math.max(0, locRowCount - 1);
	});

	// Jump the highlight onto a freshly-detected geocode resolve row so Enter
	// is unambiguous — but only on the actual 0->1 transition (tracked below),
	// so it never fights an operator who has arrowed back to row 0 on purpose
	// while a code is still showing.
	let prevGeocodeRowCount = 0;
	$effect(() => {
		const cur = geocodeRowCount;
		if (cur === 1 && prevGeocodeRowCount === 0 && locHighlight === 0) locHighlight = 1;
		prevGeocodeRowCount = cur;
	});

	function onLocKeydown(e: KeyboardEvent) {
		if (e.key === 'ArrowDown') {
			e.preventDefault();
			locHighlight = (locHighlight + 1) % locRowCount;
		} else if (e.key === 'ArrowUp') {
			e.preventDefault();
			locHighlight = (locHighlight - 1 + locRowCount) % locRowCount;
		} else if (e.key === 'Home') {
			e.preventDefault();
			locHighlight = 0;
		} else if (e.key === 'End') {
			e.preventDefault();
			locHighlight = locRowCount - 1;
		} else if (e.key === 'Enter') {
			e.preventDefault();
			commitLocRow(locHighlight);
		} else if (e.key === 'Tab') {
			locOpen = false;
		}
		// Escape is intentionally left unhandled here — it bubbles to
		// onFormKeydown, which owns the whole form's Escape priority chain.
	}

	function selectPriorityAt(i: number) {
		newMissionPriority = missionPriorities[i];
		queueMicrotask(() => priorityRefs[i]?.focus());
	}

	function onPriorityKeydown(e: KeyboardEvent, i: number) {
		if (e.key === 'ArrowRight' || e.key === 'ArrowDown') {
			e.preventDefault();
			selectPriorityAt((i + 1) % missionPriorities.length);
		} else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') {
			e.preventDefault();
			selectPriorityAt((i - 1 + missionPriorities.length) % missionPriorities.length);
		} else if (e.key === 'Enter') {
			e.preventDefault();
			handleCreateMission();
		}
		// Space is left to native button activation, which selects this chip.
	}

	function onFormKeydown(e: KeyboardEvent) {
		if (e.key !== 'Escape') return;
		if (locOpen) {
			// This form owns Escape for the location popover: closing it here
			// must not also bubble to SidePanel.svelte's window-level listener
			// and collapse the whole Net Control panel along with the draft.
			e.stopPropagation();
			locOpen = false;
			locQuery = '';
			queueMicrotask(() => locFieldTriggerEl?.focus());
		} else if (pickingOnMap) {
			// Deliberately left unstopped: Map.svelte owns Escape for an
			// in-progress map pick via its own window-level listener, and
			// calls stopImmediatePropagation() itself once it cancels the
			// pick — that is what keeps SidePanel from also closing. If we
			// stopped propagation here instead, the event would never reach
			// Map.svelte at all whenever focus is inside this form (e.g. the
			// title field) while picking, leaving the pick stuck forever
			// with no other way to cancel it.
		} else {
			// Same reasoning as the locOpen branch: cancelling the mission
			// form itself must not also bubble up and close the panel.
			e.stopPropagation();
			cancelMissionForm();
		}
	}

	function resetMissionForm() {
		showMissionForm = false;
		newMissionTitle = '';
		newMissionDesc = '';
		newMissionPriority = 'routine';
		newMissionAssigneeIds = [];
		missionLocLabel = '';
		missionLocLat = null;
		missionLocLon = null;
		missionLocSource = 'none';
		missionLocNearId = null;
		missionLocWords = '';
		missionLocNear = '';
		missionLocConfirmed = false;
		missionLocCode = '';
		autoLinkedAnnId = null;
		selectedAnnotationIds = [];
		locQuery = '';
		locOpen = false;
		locCoordLat = '';
		locCoordLon = '';
		locCoordError = '';
		formStationsOpen = false;
		formLinksOpen = false;
		formError = '';
		pickingOnMap = false;
		resetW3WSuggestState();
	}

	function toggleMissionAssignee(ciId: string) {
		newMissionAssigneeIds = newMissionAssigneeIds.includes(ciId)
			? newMissionAssigneeIds.filter((id) => id !== ciId)
			: [...newMissionAssigneeIds, ciId];
	}

	function cancelMissionForm() {
		resetMissionForm();
		onClearMissionDraft?.();
	}

	const MISSION_TITLE_ERROR = 'Type a title for the mission';

	async function handleCreateMission() {
		if (!$activeNet) return;
		if (missionSubmitting) return;
		if (!newMissionTitle.trim()) {
			formError = MISSION_TITLE_ERROR;
			titleEl?.focus();
			return;
		}
		formError = '';
		missionSubmitting = true;
		try {
			const data: Partial<NetMission> & { assigneeIds?: string[] } = {
				title: newMissionTitle.trim(),
				description: newMissionDesc.trim(),
				priority: newMissionPriority,
				location: missionLocLabel.trim(),
				assigneeIds: newMissionAssigneeIds,
			};
			if (missionLocLat != null && missionLocLon != null) {
				data.lat = missionLocLat;
				data.lon = missionLocLon;
			}
			// handleCreateMission never blocks on w3w confirmation — an NCS
			// under pressure must never be gated by a ceremony button. Instead,
			// an unconfirmed w3w mission gets the words in the success toast
			// one more time, in a place the NCS will see. Capture this before
			// resetMissionForm() clears the location state.
			const w3wToastWords =
				missionLocSource === 'w3w' && !missionLocConfirmed ? missionLocWords : '';
			const mission = await api.createMission($activeNet.id, data);
			let failed = 0;
			for (const annId of selectedAnnotationIds) {
				try {
					await api.linkAnnotation(annId, mission.id);
				} catch (err) {
					failed++;
					console.error('Link annotation failed:', err);
				}
			}
			resetMissionForm();
			onClearMissionDraft?.();
			const assignedCount = mission.assignedOperators?.length ?? 0;
			const opPart =
				assignedCount === 0
					? ''
					: assignedCount === 1
						? ' — 1 station assigned'
						: ` — ${assignedCount} stations assigned`;
			showToast(
				(w3wToastWords ? `Mission created at ${formatWords(w3wToastWords)}` : `Mission created: ${mission.title}`) + opPart,
				'success'
			);
			// A roster mismatch never fails the create — say so instead of
			// silently dropping the operator.
			const skipped = mission.skippedAssignees ?? [];
			if (skipped.length > 0) {
				showToast(
					`${skipped.length} operator${skipped.length === 1 ? '' : 's'} not in roster — mission created without them`,
					'error',
					5000
				);
			}
			if (failed > 0) {
				showToast(`Mission created — ${failed} annotation link(s) failed`, 'error', 5000);
			}
			// Focus lands on the new row's Assign (its title if it already has
			// stations), scrolled into view and flashed, once it arrives (M20).
			followMission(mission.id, () => true, 'assign', { neighbourId: null, from: titleEl ?? null });
		} catch (e) {
			console.error('Create mission failed:', e);
			formError = 'Could not create mission — check the connection and try again';
			showToast('Create mission failed', 'error', 5000);
		} finally {
			missionSubmitting = false;
		}
	}

	// Mission writes go through rosterAction too (busy, error toast), keyed
	// missionKey(id) so they never block a station row; an assignment holds
	// both rows. The card's own flash (recentlyChangedMissionId) is the
	// mission row's flash.
	async function flashMission(id: string) {
		if (recentlyChangedTimer) clearTimeout(recentlyChangedTimer);
		// Clear first so a second flash on the same card restarts the animation.
		recentlyChangedMissionId = null;
		await tick();
		recentlyChangedMissionId = id;
		recentlyChangedTimer = setTimeout(() => { recentlyChangedMissionId = null; }, 2000);
	}

	// ---- Keep your place on the Missions tab (review M12) --------------------
	// A status change or a first/last station moves the card (the list groups
	// by what the mission needs), and the button that was pressed is gone, so focus drops to
	// <body>. When the mission reaches the state the write was after (or 4 s
	// pass), focus the card's own control, scroll it into view and flash it,
	// the roster's F6 treatment. If it now sits in a collapsed group (Closed),
	// say so and focus the card that was next to it. A mission that closed is not followed
	// into Closed: focus stays with the open work, on the card that was next
	// to it (its toast has the Undo). A neighbour gets focus on its title,
	// never on a status or action button, so a repeated Enter can't close a
	// second mission. Focus only moves if the NCS hasn't moved on: it is on <body>
	// or still inside the card.
	// 'pick' lands on the picked station's row in the open station picker
	// (the picker stays open between picks, M18), so the next pick is one
	// arrow key away even when the row moved group and remounted.
	// 'priority' / 'more' land on the expanded row's priority select or the
	// ⋯ button after a priority change (M16).
	type MissionFocus = 'status' | 'assign' | 'priority' | 'more' | { pick: string };
	// `from`: the control outside the row the write came from (the quick-create
	// input). Focus may move off it, as it may off <body>.
	// `reclaim`: a row whose title focus was parked on by an earlier landing
	// (the neighbour a close moved to). Undo takes focus back from that title,
	// or from the toast that carried the Undo, to the restored row.
	type MissionFollow = { id: string; until: (m: NetMission) => boolean; focus: MissionFocus; neighbourId: string | null; leave: boolean; from?: HTMLElement | null; reclaim?: string | null };
	let missionFollow = $state<MissionFollow | null>(null);
	let missionFollowTimer: ReturnType<typeof setTimeout> | null = null;

	/**
	 * `neighbourId` should be taken before the write: by the time it answers,
	 * the socket may already have moved or hidden the card.
	 */
	function followMission(
		id: string,
		until: (m: NetMission) => boolean,
		focus: MissionFocus,
		opts: { leave?: boolean; neighbourId?: string | null; from?: HTMLElement | null; reclaim?: string | null } = {}
	) {
		const neighbourId = opts.neighbourId !== undefined ? opts.neighbourId : missionLandingNeighbour(visibleMissions, id);
		const f: MissionFollow = { id, until, focus, neighbourId, leave: opts.leave ?? false, from: opts.from, reclaim: opts.reclaim };
		missionFollow = f;
		if (missionFollowTimer) clearTimeout(missionFollowTimer);
		// The change arrives over the socket; if it never does, still land.
		missionFollowTimer = setTimeout(() => { if (missionFollow === f) landMission(f); }, 4000);
	}

	$effect(() => {
		const f = missionFollow;
		if (!f) return;
		const m = $missions.find((x) => x.id === f.id);
		if (m && f.until(m)) landMission(f);
	});

	function missionCardEl(id: string): HTMLElement | null {
		return document.querySelector<HTMLElement>(`.mission-card[data-mission-id="${CSS.escape(id)}"]`);
	}

	/**
	 * Bring a landed card into view and say which control to focus. A card
	 * taller than the list (a phone, until the compact row lands) can't fit:
	 * its top is aligned under the sticky header so the title, pill and
	 * priority show, and if the asked-for control would then be below the
	 * fold the row's title takes focus instead, so the NCS sees which mission
	 * moved and focus is never under the header (WCAG 2.4.11). Chrome's
	 * 'nearest' counts a control under the sticky header as visible, so it
	 * can't be trusted to clear it.
	 */
	function revealMissionCard(card: HTMLElement, target: HTMLElement | null, behavior: ScrollBehavior): HTMLElement | null {
		const port = card.closest<HTMLElement>('.tab-content');
		if (!port || card.offsetHeight <= port.clientHeight) {
			// 'nearest' leaves a row whose top is under the sticky group header
			// alone (Chrome counts the border box as visible and ignores the
			// row's scroll-margin), so a row tucked under it is aligned to the top.
			const under = port && card.getBoundingClientRect().top < port.getBoundingClientRect().top + (parseFloat(getComputedStyle(card).scrollMarginTop) || 0);
			card.scrollIntoView({ behavior, block: under ? 'start' : 'nearest' });
			return target;
		}
		card.scrollIntoView({ behavior, block: 'start' });
		if (!target || target === card) return target;
		const pr = port.getBoundingClientRect();
		const cr = card.getBoundingClientRect();
		const tr = target.getBoundingClientRect();
		const margin = parseFloat(getComputedStyle(card).scrollMarginTop) || 0;
		// Where the control's bottom lands once the card is aligned to the top.
		if (pr.top + margin + (tr.bottom - cr.top) <= pr.bottom) return target;
		return card.querySelector<HTMLElement>('.mc-title') ?? card;
	}

	/**
	 * The row's own control for this kind of change: its status pill after a
	 * status change (MissionCard wraps it in [data-mission-focus="status"]);
	 * its Assign after an assign or unassign (line 2's while it needs a
	 * station, else the expanded region's). Else its title, else the row.
	 */
	function missionFocusTarget(card: HTMLElement | null, focus: MissionFocus): HTMLElement | null {
		if (!card) return null;
		if (typeof focus === 'object') {
			// Where the NCS was in the picker (they may have arrowed on while the
			// pick was in flight), else the picked row.
			const pf = pickerFocus;
			const at = pf && pf.missionId === card.dataset.missionId ? pf.checkInId : focus.pick;
			const opt =
				card.querySelector<HTMLElement>(`.mc-x-editor [role="option"][data-id="${CSS.escape(at)}"]`) ??
				card.querySelector<HTMLElement>(`.mc-x-editor [role="option"][data-id="${CSS.escape(focus.pick)}"]`);
			if (opt) return opt;
			focus = 'assign';
		}
		const el = card.querySelector<HTMLElement>(`[data-mission-focus="${focus}"]`);
		const target = el && !el.matches('button, select') ? el.querySelector<HTMLElement>('button, select') : el;
		return target ?? card.querySelector<HTMLElement>('.mc-title') ?? card;
	}

	function landMission(f: MissionFollow) {
		missionFollow = null;
		if (missionFollowTimer) { clearTimeout(missionFollowTimer); missionFollowTimer = null; }
		if (currentTab !== 'missions') return;
		void tick().then(() => {
			const a = document.activeElement;
			const card = missionCardEl(f.id);
			const parked = f.reclaim != null && a instanceof HTMLElement &&
				(a.closest('.toast-container') != null || a === missionCardEl(f.reclaim)?.querySelector('.mc-title'));
			const free = !a || a === document.body || (card != null && card.contains(a)) || (f.from != null && a === f.from) || parked;
			const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
			const behavior: ScrollBehavior = reduce ? 'auto' : 'smooth';
			if (card && !f.leave) {
				if (free) {
					const target = missionFocusTarget(card, f.focus);
					if (typeof f.focus === 'object' && target?.matches('[role="option"]')) {
						// Picking in an open picker: focus only comes back to the
						// picked row if the move remounted the picker (focus fell to
						// <body>); if the NCS has already arrowed on, leave it there.
						const inPicker = a instanceof HTMLElement && a.closest('.mc-x-editor') && card.contains(a);
						if (!inPicker) {
							target.focus({ preventScroll: true });
							target.scrollIntoView({ behavior, block: 'nearest' });
						}
					} else if ((f.focus === 'priority' || f.focus === 'more') && target && target !== card && !target.matches('.mc-title')) {
						// Escalating from the row's own control (M16): focus stays on it.
						// A row taller than the list (a phone) would hand focus to its
						// title, and the next arrow key would no longer change the
						// priority; keep the control and centre it instead, clear of
						// the sticky header.
						const shown = revealMissionCard(card, target, behavior);
						if (shown !== target) target.scrollIntoView({ behavior, block: 'center' });
						if (a !== target) target.focus({ preventScroll: true });
					} else {
						revealMissionCard(card, target, behavior)?.focus({ preventScroll: true });
					}
				}
				void flashMission(f.id);
				return;
			}
			const m = $missions.find((x) => x.id === f.id);
			// A close is already said by its toast; only a hidden card needs saying.
			if (m && !card) announce(`${m.title} is now ${missionStatusMeta(m.status).label}, under Closed.`);
			if (!free) return;
			const next = f.neighbourId ? missionCardEl(f.neighbourId) : null;
			if (!next) return;
			// Its title: a real control (Up / Down go on through the list),
			// and Enter there only expands, so it can't close a second mission.
			const title = next.querySelector<HTMLElement>('.mc-title') ?? next;
			revealMissionCard(next, title, behavior)?.focus({ preventScroll: true });
		});
	}

	/**
	 * Status from the Missions tab. Closing (Done or Cancelled) releases the
	 * stations and says how many, with an Undo that puts the status and the
	 * stations back (owner decisions Q2, Q4).
	 */
	function handleMissionStatusChange(m: NetMission, status: NetMission['status']) {
		const net = $activeNet;
		if (!net || status === m.status) return;
		const prior = m.status;
		const closing = isMissionClosed(status) && !isMissionClosed(prior);
		const neighbourId = missionLandingNeighbour(visibleMissions, m.id);
		return rosterAction({
			key: missionKey(m.id),
			what: `mark "${m.title}" ${missionStatusMeta(status).label}`,
			run: () => api.updateMission(net.id, m.id, { status }),
			// The flash waits for the card to land (followMission).
			flash: false,
			// Closing says it in the toast; any other move is only announced.
			okAnnounce: closing ? undefined : `${m.title}: ${missionStatusMeta(status).label}`,
			onSuccess: (res) => {
				const landed = res.status ?? status;
				followMission(m.id, (x) => x.status === landed, 'status', { leave: closing, neighbourId });
				if (!closing) return;
				const released = res.released ?? [];
				showToast(missionCloseMessage(m.title, status, res.releasedCount ?? 0), 'success', 8000, {
					label: 'Undo',
					run: () => void undoMissionClose(m, prior, released, neighbourId)
				});
			}
		});
	}

	/**
	 * Undo a Done or Cancel: reopen, put the stations back, restore their
	 * statuses. Planned when Undo is pressed, from the roster as it is then,
	 * so a station someone has moved since keeps its new status.
	 */
	function undoMissionClose(m: NetMission, prior: NetMission['status'], released: ReleasedStation[], neighbourId: string | null = null): Promise<unknown> | undefined {
		const net = $activeNet;
		if (!net) return;
		const title = m.title;
		const plan = closeUndoPlan(m.id, prior, released, $checkIns);
		return undoOrSayBusy(title, (): unknown => undoMissionClose(m, prior, released, neighbourId), {
			key: [missionKey(plan.missionId), ...plan.assign],
			what: `reopen "${title}"`,
			run: () =>
				runCloseUndo(plan, {
					setMissionStatus: (st) => api.updateMission(net.id, plan.missionId, { status: st }),
					assign: (ciId) => api.assignMissionOperator(net.id, plan.missionId, ciId),
					setStationStatus: (ciId, st) => api.updateCheckIn(net.id, ciId, { status: st })
				}),
			flash: false,
			onSuccess: (res) => {
				showToast(
					closeUndoMessage(title, res.restored, res.failed.length, plan.gone.length),
					res.failed.length > 0 ? 'error' : 'success',
					res.failed.length > 0 ? ROSTER_ERROR_TOAST_MS : 3000
				);
				// Back to the restored row's pill, even from the neighbour the
				// close parked focus on.
				followMission(plan.missionId, (x) => !isMissionClosed(x.status), 'status', { reclaim: neighbourId });
			}
		});
	}

	/**
	 * Run an Undo through rosterAction, and say so when it is skipped because
	 * a row it needs is busy: the toast with the Undo is gone by then, so a
	 * silent skip would lose it. The busy toast offers the Undo again.
	 */
	async function undoOrSayBusy<T>(title: string, again: () => unknown, spec: RosterActionSpec<T>) {
		const r = await rosterAction(spec);
		if (r.status === 'skipped') {
			showToast(undoBusyMessage(title), 'error', ROSTER_ERROR_TOAST_MS, { label: 'Undo', run: () => void again() });
		}
		return r;
	}

	// Assignment is ONE operation, addressable from either object: the
	// mission card, the roster row and the command bar all land here, through
	// rosterAction keyed by the mission and the station (review M19).
	function assignStation(m: NetMission, ci: NetCheckIn, opts: { from: 'missions' | 'roster' | 'command'; pick?: boolean }) {
		const net = $activeNet;
		if (!net) return;
		const label = missionStationLabel(ci, $rideMode);
		const neighbourId = missionLandingNeighbour(visibleMissions, m.id);
		return rosterAction({
			key: assignKeys(m.id, ci.id),
			what: `assign ${ci.callsign} to ${m.title}`,
			run: () => api.assignMissionOperator(net.id, m.id, ci.id),
			// The mission card flashes when it lands (followMission).
			flash: opts.from !== 'missions',
			ok: opts.from === 'command' ? `${label} assigned to ${m.title}` : undefined,
			okAnnounce: `${label} assigned to ${m.title}`,
			onSuccess: () => {
				if (opts.from === 'missions') {
					// From the picker it stays open for the next pick (M18); from
					// anywhere else the editor folds back to the details.
					if (!opts.pick && missionOpen?.id === m.id && missionOpen.section === 'assign') missionOpen = { id: m.id, section: 'details' };
					// The station on it moves the row to Working, and the first one
					// starts the mission. Land once both have arrived over the socket
					// (either may come first), so the row is scrolled to where it ends up.
					const wasOpen = m.status === 'open';
					followMission(m.id, (x) => (!wasOpen || x.status !== 'open') && stationOnMission(x.id, ci.id), opts.pick ? { pick: ci.id } : 'assign', { neighbourId });
				}
				if (rowOpen?.id === ci.id && rowOpen.section === 'assign') rowOpen = { id: ci.id, section: 'details' };
			}
		});
	}

	/**
	 * Unassign from either tab. Undoable, like check-out (review F10, M19):
	 * Undo assigns the same mission again and puts back the working status
	 * the unassign took away, unless someone has changed the station since.
	 */
	function unassignStation(ci: NetCheckIn, m: NetMission, opts: { from: 'missions' | 'roster'; pick?: boolean }) {
		const net = $activeNet;
		if (!net) return;
		const label = missionStationLabel(ci, $rideMode);
		const prior = ci.status;
		const lastStation = operatorsForMission(m.id).length <= 1;
		const neighbourId = missionLandingNeighbour(visibleMissions, m.id);
		return rosterAction({
			key: assignKeys(m.id, ci.id),
			what: `unassign ${ci.callsign} from ${m.title}`,
			run: () => api.unassignMissionOperator(net.id, m.id, ci.id),
			flash: opts.from !== 'missions',
			onSuccess: (left) => {
				if (opts.from === 'missions') {
					// The last station off puts an in-progress mission back to Open.
					const settles = lastStation && m.status === 'active';
					followMission(m.id, (x) => (!settles || x.status === 'open') && !stationOnMission(x.id, ci.id), opts.pick ? { pick: ci.id } : 'assign', { neighbourId });
				}
				const undo = (): unknown =>
					undoOrSayBusy(m.title, undo, {
						key: assignKeys(m.id, ci.id),
						what: `assign ${ci.callsign} to ${m.title} again`,
						run: async () => {
							// Read the station before the assign: its echo over the socket
							// would make the status look changed by someone else.
							const now = $checkIns.find((c) => c.id === ci.id)?.status ?? left.status;
							const back = stationRestore(prior, left.status, now);
							await api.assignMissionOperator(net.id, m.id, ci.id);
							if (back) await api.updateCheckIn(net.id, ci.id, { status: back });
						},
						// On the Missions tab the card flashes when it lands.
						flash: opts.from !== 'missions',
						okAnnounce: `${label} assigned to ${m.title} again`,
						onSuccess: () => {
							// Back on, an Open mission starts again and the card moves.
							if (opts.from === 'missions') followMission(m.id, (x) => x.status !== 'open' && stationOnMission(x.id, ci.id), 'assign');
						}
					});
				showToast(unassignMessage(label, m.title), 'info', 8000, { label: 'Undo', run: () => void undo() });
			}
		});
	}

	async function handleAddTrackedStation(ciId: string, dev: string): Promise<boolean> {
		const net = $activeNet;
		if (!net || !dev) return false;
		const r = await rosterAction({
			key: ciId,
			what: `track ${dev}`,
			run: () => api.addTrackedStation(net.id, ciId, dev),
			okAnnounce: `Now tracking ${dev}`
		});
		return r.status === 'ok';
	}

	function handleRemoveTrackedStation(ciId: string, callsign: string) {
		const net = $activeNet;
		if (!net) return;
		return rosterAction({
			key: ciId,
			what: `stop tracking ${callsign}`,
			run: () => api.removeTrackedStation(net.id, ciId, callsign),
			okAnnounce: `Stopped tracking ${callsign}`
		});
	}

	/**
	 * Unsent mission note text a jump folded away (goToMission), by mission id:
	 * reopening that mission's note brings it back.
	 */
	const missionNoteDrafts = new Map<string, { content: string; category: NoteCategory; severity: NoteSeverity }>();

	function openNoteComposer(opts: { checkInId?: string; missionId?: string }) {
		noteCheckInId = opts.checkInId ?? null;
		noteMissionId = opts.missionId ?? null;
		showNetWideComposer = !opts.checkInId && !opts.missionId;
		const kept = opts.missionId ? missionNoteDrafts.get(opts.missionId) : undefined;
		if (kept && opts.missionId) missionNoteDrafts.delete(opts.missionId);
		noteContent = kept?.content ?? '';
		noteCategory = kept?.category ?? 'general';
		noteSeverity = kept?.severity ?? 'info';
	}

	function closeNoteComposer() {
		noteCheckInId = null;
		noteMissionId = null;
		showNetWideComposer = false;
		noteContent = '';
		noteCategory = 'general';
		noteSeverity = 'info';
	}

	let noteSaving = $state(false);
	async function handleAddNote() {
		if (!$activeNet || !noteContent.trim() || noteSaving) return;
		noteSaving = true;
		try {
			const note = await api.addNetNote($activeNet.id, {
				checkInId: noteCheckInId ?? undefined,
				missionId: noteMissionId ?? undefined,
				content: noteContent.trim(),
				category: noteCategory,
				severity: noteSeverity,
			});
			// The socket may have delivered it already (stores/netcontrol.ts dedupes the same way).
			notes.update((list) => (list.some((n) => n.id === note.id) ? list : [...list, note]));
			const ciId = noteCheckInId;
			const mId = noteMissionId;
			closeNoteComposer();
			if (ciId && rowOpen?.id === ciId && rowOpen.section === 'note') rowOpen = { id: ciId, section: 'details' };
			if (mId && missionOpen?.id === mId && missionOpen.section === 'note') missionOpen = { id: mId, section: 'details' };
			showToast('Note saved.', 'success');
			if (ciId) void flashCheckIn(ciId);
			if (mId) void flashMission(mId);
		} catch (e) {
			// The composer stays open with the text, so nothing typed is lost.
			showToast(actionErrorMessage('save the note', e), 'error', ROSTER_ERROR_TOAST_MS);
		} finally {
			noteSaving = false;
		}
	}

	// Operators assigned to each mission
	// Stations on each mission, built in one pass per roster change (review F29).
	let opsByMission = $derived(checkInsByMission($checkIns));
	function missionStationCount(missionId: string): number {
		return opsByMission.get(missionId)?.length ?? 0;
	}
	function operatorsForMission(missionId: string): NetCheckIn[] {
		return opsByMission.get(missionId) ?? [];
	}
	function stationOnMission(missionId: string, checkInId: string): boolean {
		return operatorsForMission(missionId).some((c) => c.id === checkInId);
	}

	// Grouped by what each mission needs (lib/missionRow.ts, review M1):
	// Needs a station → Working → Closed, with sticky headers and counts;
	// priority, oldest, id inside a live group; newest close first in Closed.
	// A position update or a clock tick never reorders; only an assign /
	// unassign, a close or a priority does. Closed collapses, as Checked out
	// does on the roster, and its open state is remembered (M25: no filter).
	let missionGroupsView = $derived(missionSections($missions, missionStationCount));
	let missionGroupOpen = $state<Partial<Record<MissionGroup, boolean>>>({ closed: readMissionGroupOpen('closed', groupStorage()) });
	function isMissionGroupOpen(id: MissionGroup): boolean {
		return missionGroupOpen[id] ?? true;
	}
	/** `remember: false` opens it for now without changing what the NCS chose (the metric's jump). */
	function setMissionGroupOpen(id: MissionGroup, open: boolean, remember = true) {
		missionGroupOpen = { ...missionGroupOpen, [id]: open };
		if (remember) writeMissionGroupOpen(id, open, groupStorage());
	}
	/** The Missions tab's count (M3): missions that need a station, toned
	 *  as the Needs a station header (red: an unassigned emergency; amber:
	 *  one is late), ticking on ageClock so a row turning late shows here. */
	let missionTab = $derived(missionTabCount($missions, missionStationCount, $ageClock));
	/** The rows on screen, in order: where focus goes when a row leaves. */
	let visibleMissions = $derived(visibleMissionOrder(missionGroupsView, isMissionGroupOpen));

	/**
	 * The Missions metric: open the tab at the top, on the most urgent row.
	 * With nothing open and something closed, show Closed (for now only).
	 */
	async function openMissionsFromMetric() {
		showTab('missions');
		if (metricOpensClosed($missions) && !isMissionGroupOpen('closed')) setMissionGroupOpen('closed', true, false);
		await tick();
		const port = document.querySelector<HTMLElement>('.tab-content');
		if (port) port.scrollTop = 0;
	}

	// Annotations linked to a specific mission
	function annotationsForMission(missionId: string): Annotation[] {
		return $annotationList.filter((a) => a.missionIds?.includes(missionId));
	}

	// Annotations available for linking (non-terminal)
	let linkableAnnotations = $derived(
		$annotationList.filter((a) => !isTerminalStatus(a.status))
	);

	// Mission location picker — net-scoped point annotations only (not
	// linkableAnnotations, which is not net-scoped and would leak other nets').
	let locOptions = $derived(
		$netLocationAnnotations.filter((a) => !isTerminalStatus(a.status))
	);
	let locFiltered = $derived.by(() => {
		const q = locQuery.trim().toLowerCase();
		if (!q) return locOptions;
		return locOptions.filter((a) =>
			a.label.toLowerCase().includes(q) ||
			(a.shortName && a.shortName.toLowerCase().includes(q))
		);
	});
	// --- offline geocode detection & rows (#94) — checked ahead of w3w's own
	// derived block below since detectFormat's precedence already puts w3w
	// first; pluscode/mgrs only ever come back once a w3w shape is ruled out.
	let locFormat = $derived(detectFormat(locQuery));
	let locGeocode = $derived.by((): GeocodeParse | null => {
		if (locFormat === 'pluscode') return parsePlusCode(locQuery, currentRefPoint());
		if (locFormat === 'mgrs') return parseMGRS(locQuery);
		return null;
	});
	let geocodeRowCount = $derived(locGeocode && !isGeocodeError(locGeocode) ? 1 : 0);
	let geocodeErrCode = $derived(
		locGeocode && isGeocodeError(locGeocode) ? locGeocode.error : null
	);

	// Copy for the inline error under the Plus Code / MGRS group header —
	// short-code-without-reference is the only one with an action in it,
	// because it's the only one that is actually fixable from here (pan the
	// map). The others are terminal and self-explanatory.
	function geocodeErrorCopy(code: GeocodeErrorCode, format: GeocodeFormat | null): string {
		if (code === 'needs_reference') {
			return 'Short Plus Code needs a nearby reference — pan the map there first, or type the full code.';
		}
		if (code === 'too_coarse') {
			return 'That Plus Code is too coarse to place a pin — include the characters after the +.';
		}
		return format === 'mgrs'
			? 'Not a valid MGRS grid reference.'
			: 'Not a valid Plus Code — check the characters after the +.';
	}

	// Announce the error once, on the transition into it — this only reruns
	// when geocodeErrCode's *value* actually changes, not on every keystroke
	// that leaves it unchanged (e.g. typing further into an already-invalid
	// code).
	$effect(() => {
		const code = geocodeErrCode;
		if (code) srMessage = geocodeErrorCopy(code, locFormat);
	});

	let showFreeTextRow = $derived(
		locQuery.trim().length > 0 &&
		geocodeRowCount === 0 &&
		!locFiltered.some((a) => a.label.toLowerCase() === locQuery.trim().toLowerCase())
	);

	// --- what3words detection & rows ---
	let locIsFullAddress = $derived(isFullAddress(locQuery));
	let locW3WShaped = $derived(locIsFullAddress || looksLikePartial(locQuery));
	// Stricter than locW3WShaped: also requires the ≥2-chars-after-first-dot
	// quota guard, so the "what3words" group (and any network call) only
	// appears once there's something worth searching for.
	let w3wGateOk = $derived.by(() => {
		if (!locW3WShaped) return false;
		const q = locQuery.trim();
		const dotIdx = q.indexOf('.');
		return dotIdx !== -1 && q.slice(dotIdx + 1).length >= 2;
	});
	let w3wRowCount = $derived(
		$w3wConfigured && w3wGateOk && !w3wLoading && !w3wError ? w3wSuggestions.length : 0
	);
	let w3wNoResults = $derived(
		$w3wConfigured && w3wGateOk && !w3wLoading && !w3wError &&
		w3wSuggestions.length === 0 && w3wSearchedQuery === locQuery.trim()
	);

	let locRowCount = $derived(
		1 + geocodeRowCount + w3wRowCount + locFiltered.length + (showFreeTextRow ? 1 : 0)
	);

	// Whether the current selection still needs the map fly-to acknowledged
	// before it's trustworthy — true for every resolve that skipped a human
	// picking a point directly (w3w, Plus Code, MGRS all share the gate).
	let locNeedsConfirm = $derived(
		missionLocSource === 'w3w' || missionLocSource === 'pluscode' || missionLocSource === 'mgrs'
	);

	// The annotation behind the current selection, when source is 'annotation'
	// (for its category icon/color) or 'map'/'w3w' with a near match (for its
	// label) — a what3words resolve that lands near a net location still
	// picks up that location's icon/colour without losing the words.
	let missionLocAnn = $derived(
		missionLocNearId ? ($netLocationAnnotations.find((a) => a.id === missionLocNearId) ?? null) : null
	);

	let locChipPrimary = $derived.by(() => {
		if (missionLocSource === 'w3w') return formatWords(missionLocWords);
		if (missionLocSource === 'mgrs') return formatMGRSGroups(missionLocCode);
		if (missionLocSource === 'pluscode') return missionLocCode;
		if (missionLocSource === 'map') return missionLocLabel || 'Dropped pin';
		if (missionLocSource === 'coords' && !missionLocLabel && missionLocLat != null && missionLocLon != null) {
			return formatCoord(missionLocLat, missionLocLon);
		}
		return missionLocLabel;
	});
	let locChipSecondary = $derived.by(() => {
		if (missionLocLat == null || missionLocLon == null) return '';
		const coords = formatCoord(missionLocLat, missionLocLon);
		if (missionLocSource === 'w3w') return missionLocNear ? `near ${missionLocNear} · ${coords}` : coords;
		if (missionLocSource === 'pluscode' || missionLocSource === 'mgrs') {
			return missionLocNear ? `near ${missionLocNear} · ${coords}` : coords;
		}
		if (missionLocSource === 'map') return missionLocLabel ? `near · ${coords}` : coords;
		if (missionLocSource === 'coords') return missionLocLabel ? coords : '';
		return coords;
	});


	// While focus is inside the roster, clock-only re-sorts wait: a station
	// crossing 20 min would otherwise move the card under the operator and the
	// keyed {#each} move blurs the focused control. Held from focusin, released
	// on a focusout that leaves the roster (which also covers a focused node
	// being removed by a data change). Ages, classes and counts stay live.
	let sortHeldAt = $state<number | null>(null);
	function rosterFocusIn() {
		sortHeldAt ??= get(ageClock);
	}
	function rosterFocusOut(e: FocusEvent) {
		const root = e.currentTarget as HTMLElement;
		const next = e.relatedTarget as Node | null;
		if (!next || !root.contains(next)) sortHeldAt = null;
	}

	// SitBoard's "Needs attention" stations: the Attention metric counts them
	// and the Attention filter shows them, so the three always agree.
	let attentionIds = $derived(new Set($netAttentionItems.map((i) => i.checkIn.id)));
	/** SitBoard tab badge: the Attention metric's stations plus unacknowledged in-area NWS warnings. */
	let sitBoardCount = $derived($netAttentionItems.length + $wxUnackedWarningsIn.length);
	let sitBoardCountLabel = $derived(
		[
			$netAttentionItems.length > 0 ? `${$netAttentionItems.length} ${$netAttentionItems.length === 1 ? 'station needs' : 'stations need'} attention` : '',
			$wxUnackedWarningsIn.length > 0 ? `${$wxUnackedWarningsIn.length} ${$wxUnackedWarningsIn.length === 1 ? 'warning' : 'warnings'} to acknowledge` : ''
		].filter(Boolean).join(', ')
	);
	let attentionLevel = $derived(attentionTone($netAttentionItems, $ageClock));

	// The roster after the filter. The stale filter reads ageClock, so a
	// station going quiet joins it on the tick.
	let displayedCheckIns = $derived(
		// A checked-out station shows once, and not at all once it is back.
		applyRosterFilter(rosterVisible($checkIns), rosterFilter, $ageClock, attentionIds)
	);
	let rosterFiltered = $derived(isFiltered(rosterFilter));

	// ---- Roster sections (review F25) ----------------------------------------
	// Needs attention / Available / Working / Standing by / Checked out, each
	// alphabetical by the identity the row leads with (lib/rosterGroups.ts).
	// Section membership reads the held sort clock, so a station crossing
	// 20 min while the NCS works in the roster waits for focus to leave.
	let rosterSections = $derived(
		groupRoster(displayedCheckIns, {
			now: rosterSortNow($ageClock, sortHeldAt),
			leadTactical: $rideMode,
			warningIds: $weatherCheckInIds
		})
	);
	/** The flat row order on screen (open sections in order), for neighbours. */
	let rosterRowOrder = $derived(rosterSections.flatMap((g) => (isGroupOpen(g.id) ? g.rows : [])));

	function groupStorage(): Storage | null {
		try { return globalThis.localStorage ?? null; } catch { return null; }
	}
	/** Open state of the collapsible sections (Checked out), remembered across reloads. */
	let groupOpen = $state<Partial<Record<RosterGroupId, boolean>>>({ out: readGroupOpen('out', groupStorage()) });
	function isGroupOpen(id: RosterGroupId): boolean {
		return groupOpen[id] ?? true;
	}
	/** `remember: false` opens it for now without changing what the NCS chose (a jump). */
	function setGroupOpen(id: RosterGroupId, open: boolean, remember = true) {
		groupOpen = { ...groupOpen, [id]: open };
		if (remember) writeGroupOpen(id, open, groupStorage());
	}

	// ---- Roster rows (RosterCard) -------------------------------------------
	const NO_NOTES: NetNote[] = [];
	let missionsById = $derived(new Map($missions.map((m) => [m.id, m])));
	let assignableMissions = $derived($missions.filter((m) => !isMissionClosed(m.status)));

	/** Move the one expanded row; the note composer follows the 'note' section. */
	function setRowOpen(next: RowOpen | null) {
		const wasNote = rowOpen?.section === 'note' ? rowOpen.id : null;
		rowOpen = next;
		if (next?.section === 'note') {
			// One composer: a mission's note editor folds back to its details.
			if (missionOpen?.section === 'note') missionOpen = { id: missionOpen.id, section: 'details' };
			if (noteCheckInId !== next.id) openNoteComposer({ checkInId: next.id });
		} else if (wasNote && noteCheckInId === wasNote) {
			closeNoteComposer();
		}
	}

	/** Escape in an in-row editor folds back to the row's details. */
	function closeRowEditor() {
		if (rowOpen) setRowOpen({ id: rowOpen.id, section: 'details' });
	}

	// ---- Mission rows (MissionCard) -----------------------------------------
	const NO_ANNOTATIONS: Annotation[] = [];
	const NO_CHECKINS: NetCheckIn[] = [];

	/** Move the one expanded mission; the note composer follows the 'note' section. */
	function setMissionOpen(next: MissionOpen | null) {
		const wasNote = missionOpen?.section === 'note' ? missionOpen.id : null;
		missionOpen = next;
		if (next?.section === 'note') {
			if (rowOpen?.section === 'note') rowOpen = { id: rowOpen.id, section: 'details' };
			if (noteMissionId !== next.id) openNoteComposer({ missionId: next.id });
		} else if (wasNote && noteMissionId === wasNote) {
			closeNoteComposer();
		}
	}

	/** Escape in a mission's editor folds back to its details. */
	function closeMissionEditor() {
		if (missionOpen) setMissionOpen({ id: missionOpen.id, section: 'details' });
	}

	/** Something for Show on map to frame: its own point, a placed station or a linked location. */
	function missionHasMapTarget(m: NetMission, stations: NetCheckIn[], links: Annotation[]): boolean {
		return (m.lat != null && m.lon != null) || stations.some((s) => s.lat != null && s.lon != null) || links.some((a) => !!a.geometry);
	}

	/** The create form has its own station picker: an open mission editor folds
	 *  back to its details so two pickers never stack (M18). */
	function openNewMissionForm() {
		if (missionOpen && missionOpen.section !== 'details') setMissionOpen({ id: missionOpen.id, section: 'details' });
		showMissionForm = true;
	}

	// ---- The station picker (review M17, M18) --------------------------------
	// Multi-select: each pick toggles the station on the mission and the
	// picker stays open. Picks on one mission run one after another, so three
	// quick picks are three assigns rather than one assign and two "busy"
	// skips; each reads the mission and station as they are when it runs.
	const pickChains = new Map<string, Promise<unknown>>();
	function pickStation(missionId: string, checkInId: string) {
		const run = async () => {
			const m = $missions.find((x) => x.id === missionId);
			const ci = $checkIns.find((c) => c.id === checkInId);
			if (!m || !ci || isMissionClosed(m.status)) return;
			if (stationOnMission(m.id, ci.id)) await unassignStation(ci, m, { from: 'missions', pick: true });
			else await assignStation(m, ci, { from: 'missions', pick: true });
		};
		const next = (pickChains.get(missionId) ?? Promise.resolve()).then(run, run);
		pickChains.set(missionId, next);
		void next.finally(() => { if (pickChains.get(missionId) === next) pickChains.delete(missionId); });
	}

	/** The picker row the NCS was last on: a remounted row (it moved group
	 *  mid-pick) puts focus back there. Cleared when the picker closes. */
	let pickerFocus = $state<{ missionId: string; checkInId: string } | null>(null);

	/** The mission whose station picker is open, if any: the create form
	 *  folds its own picker while it is, so two never stack (M18). */
	let assigningMission = $derived(
		missionOpen?.section === 'assign' ? ($missions.find((x) => x.id === missionOpen?.id) ?? null) : null
	);

	/** Fold the open mission's picker and put focus in the create form's. */
	function pickForNewMission() {
		closeMissionEditor();
		formStationsOpen = true;
		void tick().then(() => document.querySelector<HTMLElement>('.mission-form .assign-picker [role="option"][tabindex="0"]')?.focus());
	}

	/** Open missions per station, for the picker's "· 2 missions". */
	let pickerMissionCounts = $derived(openMissionCounts($checkIns, $missions));
	// Ride nets (M26): SAG vehicles on an active leg, marked in the station
	// picker so a committed vehicle doesn't look free for a mission.
	const NO_SAG_LEGS: ReadonlyMap<string, string> = new Map();
	let pickerSagLegs = $derived($rideMode ? sagLegLabels($sagBoard?.requests ?? []) : NO_SAG_LEGS);

	// The picker's sections are held from when it opens until it closes, so a
	// picked station keeps its place while it turns Assigned. Held here, not in
	// the picker: the first pick moves the mission to Working and remounts it.
	let pickerHeld = $state<{ missionId: string; held: Map<string, PickerSectionId> } | null>(null);
	$effect(() => {
		const id = missionOpen?.section === 'assign' ? missionOpen.id : null;
		if (!id) {
			if (pickerHeld) pickerHeld = null;
			if (untrack(() => pickerFocus)) pickerFocus = null;
			return;
		}
		if (pickerHeld?.missionId === id) return;
		pickerFocus = null;
		pickerHeld = untrack(() => ({
			missionId: id,
			held: holdPickerSections($activeCheckIns, { now: $ageClock, warningIds: $weatherCheckInIds })
		}));
	});

	// An open picker stays still on screen while picks land (M18). A pick adds
	// a station row above the picker and can move the mission to another
	// group; without this the list slides under the pointer and the next click
	// lands on the row above the one aimed at (often the station just picked,
	// so it unassigns it). Before each update the picker's top is measured,
	// after it the list is scrolled by however far the picker moved.
	let pickerAnchor: { id: string; top: number } | null = null;
	function openPickerEl(id: string): HTMLElement | null {
		return missionCardEl(id)?.querySelector<HTMLElement>('.mc-x-editor .assign-picker') ?? null;
	}
	$effect.pre(() => {
		void $missions;
		void $checkIns;
		const id = missionOpen?.section === 'assign' ? missionOpen.id : null;
		const el = id ? openPickerEl(id) : null;
		pickerAnchor = id && el ? { id, top: el.getBoundingClientRect().top } : null;
	});
	$effect(() => {
		void $missions;
		void $checkIns;
		const a = pickerAnchor;
		pickerAnchor = null;
		if (!a) return;
		const el = openPickerEl(a.id);
		const port = el?.closest<HTMLElement>('.tab-content');
		if (!el || !port) return;
		const moved = el.getBoundingClientRect().top - a.top;
		if (Math.abs(moved) >= 1) port.scrollTop += moved;
	});

	function missionCardActions(m: NetMission): MissionCardActions {
		return {
			toggle: (section: MissionSection) => setMissionOpen(toggleMissionOpen(missionOpen, m.id, section)),
			open: (section: MissionSection) => setMissionOpen({ id: m.id, section }),
			close: () => { if (missionOpen?.id === m.id) setMissionOpen(null); },
			setStatus: async (st) => (await handleMissionStatusChange(m, st))?.status === 'ok',
			assign: (ci) => void assignStation(m, ci, { from: 'missions' }),
			unassign: (ci) => void unassignStation(ci, m, { from: 'missions' }),
			pick: (ci) => pickStation(m.id, ci.id),
			pickerActive: (ci) => { pickerFocus = { missionId: m.id, checkInId: ci.id }; },
			setStationStatus: (ci, st) => handleStatusChange(ci, st, { from: 'missions' }),
			link: (annId) => void handleLinkAnnotationToMission(m.id, annId),
			unlink: (annId) => void handleUnlinkAnnotationFromMission(annId, m.id),
			showOnMap: () => handleFlyToMission(m),
			hover: (on) => {
				if (on) hoveredMissionId.set(m.id);
				else if (get(hoveredMissionId) === m.id) hoveredMissionId.set(null);
			},
			pickerHover: (ci) => handleAssignPickerHover(m, ci),
			pickerHoverEnd: () => hoveredCheckInId.set(null),
			// The row unmounts with the tab, so its hover can't end itself.
			goToStation: (ci) => { hoveredMissionId.set(null); void goToStation(ci, { focus: true }); },
			setPriority: async (p, el) => {
				const r = await handleMissionPriorityChange(m, p, el);
				// undefined: nothing to send, the mission already has that priority.
				return r === undefined || r.status === 'ok';
			},
			saveEdit: (draft) => handleMissionEdit(m, draft)
		};
	}

	/** Net locations an edited mission location can name, with their points (M16). */
	const NO_PLACES: EditPlace[] = [];
	// One entry per label: the datalist is keyed by it, and a typed label can
	// only name one place (the first, as resolveEditedLocation takes it).
	let editPlaces = $derived.by<EditPlace[]>(() => {
		const seen = new Set<string>();
		const out: EditPlace[] = [];
		for (const a of locOptions) {
			if (seen.has(a.label)) continue;
			seen.add(a.label);
			out.push({ label: a.label, point: annotationPickPoint(a) });
		}
		return out;
	});
	const resolveMissionPlace = (text: string) => resolveEditedLocation(text, editPlaces, currentRefPoint());

	/**
	 * Escalate or stand down a mission (M16). The row moves within its group
	 * (priority sorts it) and the tab keeps the NCS's place: focus comes back
	 * to the control they used, the select or the ⋯ button.
	 */
	function handleMissionPriorityChange(m: NetMission, priority: MissionPriority, el?: HTMLSelectElement) {
		const stored = $missions.find((x) => x.id === m.id) ?? m;
		// Nothing to send unless a write is in flight: then this undoes it.
		if (!$activeNet || (priority === stored.priority && !missionPriorityWriter.inFlight(m.id))) return Promise.resolve(undefined);
		// Each arrow key on the select is a change (Chromium); only the last
		// one pressed while a write is in flight is sent next (latestWins).
		return missionPriorityWriter.push(m.id, { priority, viaSelect: !!el });
	}

	type PriorityWrite = { priority: MissionPriority; viaSelect: boolean };
	const missionPriorityWriter = createLatestWins<PriorityWrite, RosterActionResult<unknown> | undefined>(
		async (id, { priority, viaSelect }) => {
			const net = $activeNet;
			// The latest stored mission: an earlier write in the chain may have changed it.
			const m = $missions.find((x) => x.id === id);
			if (!net || !m) return undefined;
			const label = trafficLabel(priority);
			return rosterAction({
				key: missionKey(m.id),
				what: `change the priority of "${m.title}"`,
				run: () => api.updateMission(net.id, m.id, { priority }),
				// No revert here: the row shows the value it is sending until the
				// chain settles, and puts the stored one back if it didn't save.
				flash: false,
				okAnnounce: `${m.title}: ${label}`,
				onSuccess: () => followMission(m.id, (x) => x.priority === priority, viaSelect ? 'priority' : 'more')
			});
		}
	);

	/**
	 * Save an in-place edit (M16): only the fields that changed are sent, so
	 * the server keeps the status and completedAt. The editor folds on
	 * success; on failure it stays open with the text, and the toast says why.
	 */
	async function handleMissionEdit(m: NetMission, draft: MissionEditDraft): Promise<boolean> {
		const net = $activeNet;
		if (!net) return false;
		const r = missionEditPatch(m, draft, resolveMissionPlace);
		if (!r.ok) return false;
		const fold = () => { if (missionOpen?.id === m.id && missionOpen.section === 'edit') setMissionOpen({ id: m.id, section: 'details' }); };
		if (Object.keys(r.patch).length === 0) {
			fold();
			return true;
		}
		const title = r.patch.title ?? m.title;
		const res = await rosterAction({
			key: missionKey(m.id),
			what: `save "${m.title}"`,
			run: () => api.updateMission(net.id, m.id, r.patch),
			ok: `Mission updated: ${title}`,
			onSuccess: () => {
				fold();
				void flashMission(m.id);
			}
		});
		return res.status === 'ok';
	}

	function rowActions(ci: NetCheckIn): RosterCardActions {
		const flyTo = () => { if (ci.lat != null && ci.lon != null) onFlyTo?.(ci.lat, ci.lon); };
		return {
			toggle: (section: RowSection) => setRowOpen(toggleRowOpen(rowOpen, ci.id, section)),
			open: (section: RowSection) => setRowOpen({ id: ci.id, section }),
			close: () => { if (rowOpen?.id === ci.id) setRowOpen(null); },
			setStatus: (st) => handleStatusChange(ci, st),
			setTraffic: (t, el) => void handleTrafficChange(ci, t, el),
			setCategory: (c, el) => void handleCategoryChange(ci, c, el),
			checkOut: () => {
				if (rowOpen?.id === ci.id) setRowOpen(null);
				void handleCheckOut(ci);
			},
			checkBackIn: () => void handleReCheckIn(ci),
			pin: () => void handlePinStation(ci.callsign),
			unpin: () => void handleUnpinStation(ci.callsign),
			showOnMap: flyTo,
			place: () => onPlaceOperator?.(ci.id, ci.callsign),
			rollCallResponded: () => void handleRollCallResponse(ci),
			unassign: (mid) => { const m = missionsById.get(mid); if (m) void unassignStation(ci, m, { from: 'roster' }); },
			assign: (mid) => { const m = missionsById.get(mid); if (m) void assignStation(m, ci, { from: 'roster' }); },
			addDevice: (cs) => handleAddTrackedStation(ci.id, cs),
			removeDevice: (cs) => void handleRemoveTrackedStation(ci.id, cs),
			message: (to) => openConversation(to, { focusCompose: true }),
			hoverMission: (id) => hoveredMissionId.set(id),
			openMission: (id) => { hoveredMissionId.set(null); void goToMission(id); }
		};
	}
	let catChips = $derived(categoryChips($categoryCounts));

	function handleMetricClick(filter: StatusFilter) {
		rosterFilter = toggleStatusFilter(rosterFilter, filter);
		currentTab = 'roster';
	}

	/** The ride hint's link: open the SAG composer, carrying over whatever was
	 *  typed in the mission bar as the request's reason (the palette's
	 *  `sag …` handoff), so a pickup started here isn't typed twice.
	 *  The typed text stays in the mission bar until the request is actually
	 *  created; on Cancel the operator lands back here with it intact and focus
	 *  on the link, rather than on <body> with the text gone. */
	let sagTabEl = $state<HTMLButtonElement | null>(null);
	let rideLinkEl = $state<HTMLButtonElement | null>(null);
	function newSagFromMissions() {
		const reason = newMissionTitle.trim();
		currentTab = 'sag';
		sagComposerSeed.set({
			...(reason ? { reason } : {}),
			onDone: (saved) => {
				if (saved) {
					// Only clear what was handed over, not something typed since.
					if (reason && newMissionTitle.trim() === reason) newMissionTitle = '';
					void tick().then(() => sagTabEl?.focus());
					return;
				}
				currentTab = 'missions';
				announce(reason ? 'SAG request cancelled; your text is still in the mission bar' : 'SAG request cancelled');
				void tick().then(() => rideLinkEl?.focus());
			}
		});
		announce(reason ? 'Opened a new SAG request with what you typed' : 'Opened a new SAG request');
	}

	function showTab(tab: Tab) {
		currentTab = tab;
		rosterFilter = NO_FILTER;
	}

	function clearRosterFilter() {
		rosterFilter = NO_FILTER;
		announce('Filter cleared');
	}

	function handleFlyToMission(m: NetMission) {
		const coords: Array<{ lat: number; lon: number }> = [];

		// Mission location
		if (m.lat != null && m.lon != null) {
			coords.push({ lat: m.lat, lon: m.lon });
		}

		// Assigned operator positions
		const ops = operatorsForMission(m.id);
		for (const op of ops) {
			if (op.lat != null && op.lon != null) {
				coords.push({ lat: op.lat, lon: op.lon });
			}
		}

		// Linked annotation coordinates
		const anns = annotationsForMission(m.id);
		for (const ann of anns) {
			if (!ann.geometry) continue;
			try {
				const geom = JSON.parse(ann.geometry);
				if (geom.type === 'Point') {
					coords.push({ lat: geom.coordinates[1], lon: geom.coordinates[0] });
				} else if (geom.type === 'LineString') {
					for (const c of geom.coordinates) {
						coords.push({ lat: c[1], lon: c[0] });
					}
				} else if (geom.type === 'Polygon') {
					for (const c of geom.coordinates[0]) {
						coords.push({ lat: c[1], lon: c[0] });
					}
				}
			} catch { /* skip malformed geometry */ }
		}

		if (coords.length > 0) {
			onFlyToBounds?.(coords);
		} else if (m.lat != null && m.lon != null) {
			onFlyTo?.(m.lat, m.lon);
		}
	}

	function handleAssignPickerHover(m: NetMission, ci: NetCheckIn) {
		hoveredCheckInId.set(ci.id);
		const coords: Array<{ lat: number; lon: number }> = [];

		// Hovered candidate operator
		if (ci.lat != null && ci.lon != null) {
			coords.push({ lat: ci.lat, lon: ci.lon });
		}

		// Mission location
		if (m.lat != null && m.lon != null) {
			coords.push({ lat: m.lat, lon: m.lon });
		}

		// Already-assigned operator positions
		const ops = operatorsForMission(m.id);
		for (const op of ops) {
			if (op.lat != null && op.lon != null) {
				coords.push({ lat: op.lat, lon: op.lon });
			}
		}

		// Linked annotation coordinates
		const anns = annotationsForMission(m.id);
		for (const ann of anns) {
			if (!ann.geometry) continue;
			try {
				const geom = JSON.parse(ann.geometry);
				if (geom.type === 'Point') {
					coords.push({ lat: geom.coordinates[1], lon: geom.coordinates[0] });
				} else if (geom.type === 'LineString') {
					for (const c of geom.coordinates) {
						coords.push({ lat: c[1], lon: c[0] });
					}
				} else if (geom.type === 'Polygon') {
					for (const c of geom.coordinates[0]) {
						coords.push({ lat: c[1], lon: c[0] });
					}
				}
			} catch { /* skip */ }
		}

		if (coords.length > 1) {
			onFlyToBounds?.(coords);
		} else if (coords.length === 1) {
			onFlyTo?.(coords[0].lat, coords[0].lon);
		}
	}

	function handleLinkAnnotationToMission(missionId: string, annId: string) {
		const label = $annotationList.find((a) => a.id === annId)?.label ?? 'Location';
		return rosterAction({
			key: missionKey(missionId),
			what: 'link the location to the mission',
			run: () => api.linkAnnotation(annId, missionId),
			flash: false,
			okAnnounce: `${label} linked`,
			onSuccess: () => {
				if (missionOpen?.id === missionId && missionOpen.section === 'link') missionOpen = { id: missionId, section: 'details' };
				flashMission(missionId);
			}
		});
	}

	async function handleTogglePin(noteId: string) {
		if (!$activeNet) return;
		try {
			const updated = await api.toggleNotePin($activeNet.id, noteId);
			notes.update((list) =>
				list.map((n) => (n.id === noteId ? updated : n))
			);
			announce(updated.pinned ? 'Note pinned' : 'Note unpinned');
		} catch (e) {
			showToast(actionErrorMessage('change the note pin', e), 'error', ROSTER_ERROR_TOAST_MS);
		}
	}

	function handleUnlinkAnnotationFromMission(annId: string, missionId: string) {
		const label = $annotationList.find((a) => a.id === annId)?.label ?? 'Location';
		return rosterAction({
			key: missionKey(missionId),
			what: 'unlink the location from the mission',
			run: () => api.unlinkAnnotation(annId, missionId),
			flash: false,
			okAnnounce: `${label} unlinked`,
			onSuccess: () => flashMission(missionId)
		});
	}

	function toggleAnnotationSelector(annId: string) {
		const idx = selectedAnnotationIds.indexOf(annId);
		if (idx >= 0) {
			selectedAnnotationIds = selectedAnnotationIds.filter((id) => id !== annId);
		} else {
			selectedAnnotationIds = [...selectedAnnotationIds, annId];
		}
	}

	let timelineFilter = $state<TimelineFilter>('all');
	let timelineCallsignFilter = $state('');
	// The Phone filter only appears once Tailgate has logged something here.
	let timelineFilters = $derived(buildTimelineFilters($timeline.some((e) => e.type === 'tailgate_call' || e.type === 'tailgate_role')));
	let filteredTimeline = $derived(
		$timeline.filter((e) => {
			if (!timelineFilterMatches(timelineFilter, e.type)) return false;
			if (timelineCallsignFilter.trim()) {
				const q = timelineCallsignFilter.trim().toUpperCase();
				return e.callsign.toUpperCase().includes(q) || e.summary.toUpperCase().includes(q) || timelineSummary(e.type, e.summary).toUpperCase().includes(q);
			}
			return true;
		}).reverse()
	);

	// Parse category from timeline note entries (format: "[CATEGORY] Note by ...")
	function parseNoteCategory(summary: string): NoteCategory | null {
		const match = summary.match(/^\[(\w+)\]/);
		if (match) {
			const cat = match[1].toLowerCase();
			if (cat in noteCategoryMeta) return cat as NoteCategory;
		}
		return null;
	}
</script>

<svelte:window onkeydown={handleWindowKeydown} />

<!-- The one note composer: a roster row and a mission row render it in place. -->
{#snippet noteComposerBody(kind: 'roster' | 'mission', onEscape: () => void)}
	<div class="note-composer">
		<div class="note-cat-row" role="group" aria-label="Note category">
			{#each Object.keys(noteCategoryMeta) as key (key)}
				<button
					class="note-cat-chip"
					class:active={noteCategory === key}
					aria-pressed={noteCategory === key}
					onclick={() => { noteCategory = key as NoteCategory; }}
				>{noteCategoryName(key)}</button>
			{/each}
		</div>
		<!-- svelte-ignore a11y_autofocus -->
		<textarea
			class="note-textarea"
			aria-label="Note text"
			bind:value={noteContent}
			placeholder={kind === 'mission' ? 'Mission note…' : 'Note text…'}
			rows="2"
			autofocus
			onkeydown={(e) => { if (e.key === 'Escape') { e.stopPropagation(); onEscape(); } }}
		></textarea>
		<div class="note-sev-row">
			<span class="note-sev-label" id="note-sev-label-{kind}">Severity</span>
			<div class="note-sev-options" role="group" aria-labelledby="note-sev-label-{kind}">
				{#each Object.entries(severityMeta) as [key, meta] (key)}
					<button
						class="note-sev-opt"
						class:active={noteSeverity === key}
						aria-pressed={noteSeverity === key}
						style="--sev-color: {cssVar(noteSeverityTextVar(key))}"
						onclick={() => { noteSeverity = key as NoteSeverity; }}
					><span class="note-sev-dot" aria-hidden="true"></span>{meta.label}</button>
				{/each}
			</div>
			<button class="note-save-btn" onclick={handleAddNote} disabled={!noteContent.trim() || noteSaving}>{noteSaving ? 'Saving…' : 'Save'}</button>
		</div>
	</div>
{/snippet}
{#snippet rowNoteComposer()}{@render noteComposerBody('roster', closeRowEditor)}{/snippet}
{#snippet missionNoteComposer()}{@render noteComposerBody('mission', closeMissionEditor)}{/snippet}

<div class="net-panel" bind:this={panelRootEl} tabindex="-1">
	{#if showWxWatchSheet && $activeNet}
		<WxWatchAreaSheet netId={$activeNet.id} onClose={() => (showWxWatchSheet = false)} />
	{:else if showRideConfigSheet && $activeNet}
		<RideConfigSheet netId={$activeNet.id} onClose={() => (showRideConfigSheet = false)} />
	{:else if !$activeNet}
		<!-- No active net -->
		<div class="panel-header">
			<span class="title">Net Control</span>
		</div>

		{#if closedSummary}
			<div class="summary-card">
				<span class="summary-kicker">Net ended</span>
				<span class="summary-name">{closedSummary.name}</span>
				<div class="summary-grid">
					<div class="summary-stat">
						<span class="summary-value">{closedSummary.duration}</span>
						<span class="summary-label">Duration</span>
					</div>
					<div class="summary-stat">
						<span class="summary-value">{closedSummary.totalCheckIns}</span>
						<span class="summary-label">Check-ins</span>
					</div>
					<div class="summary-stat">
						<span class="summary-value">{closedSummary.totalMissions}</span>
						<span class="summary-label">Missions</span>
					</div>
				</div>
				<div class="summary-actions">
					<button class="btn-secondary" onclick={() => openICS309(closedSummary?.netId)}>Open ICS-309 Log</button>
					<button class="btn-secondary" onclick={() => (closedSummary = null)}>Dismiss</button>
				</div>
			</div>
		{/if}

		{#if !showCreateForm}
			<div class="empty-state">
				<svg width="48" height="48" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5">
					<path d="M12 2L2 7l10 5 10-5-10-5zM2 17l10 5 10-5M2 12l10 5 10-5" stroke-linecap="round" stroke-linejoin="round"/>
				</svg>
				<p>No active net</p>
				<button class="btn-primary" onclick={() => { showCreateForm = true; loadNetProfiles(); }}>Create Net</button>
			</div>
		{:else}
			<div class="create-form">
				<div class="form-group">
					<label for="net-name">Net Name</label>
					<input id="net-name" type="text" bind:value={newNetName} placeholder="Emergency Net" />
				</div>
				<div class="form-row">
					<div class="form-group">
						<label for="net-type">Type</label>
						<select id="net-type" bind:value={newNetType}>
							<option value="tactical">Tactical</option>
							<option value="resource">Resource</option>
							<option value="traffic">Traffic</option>
							<option value="training">Training</option>
						</select>
					</div>
					<div class="form-group">
						<label for="net-freq">Frequency</label>
						<input id="net-freq" type="text" bind:value={newNetFreq} placeholder="146.520 MHz" />
					</div>
				</div>
				<div class="form-group">
					<label for="net-profile">Profile</label>
					<select id="net-profile" bind:value={newNetProfile}>
						{#each $netProfiles as p (p.id)}
							<option value={p.id}>{p.label}</option>
						{:else}
							<option value="general">General</option>
						{/each}
					</select>
					{#if $netProfiles.find((p) => p.id === newNetProfile)?.description}
						<p class="form-hint">{$netProfiles.find((p) => p.id === newNetProfile)?.description}</p>
					{/if}
					<p class="form-hint">Set once &mdash; a net's profile can't change after it opens.</p>
				</div>
				<div class="form-group">
					<label for="net-brief">Mission Brief</label>
					<textarea id="net-brief" bind:value={newNetMissionBrief} rows="2" placeholder="Overall mission objective..."></textarea>
				</div>
				<div class="form-group">
					<label for="net-notes">Notes</label>
					<textarea id="net-notes" bind:value={newNetNotes} rows="2" placeholder="Optional notes..."></textarea>
				</div>
				<div class="form-actions">
					<button class="btn-secondary" onclick={() => (showCreateForm = false)}>Cancel</button>
					<button class="btn-primary" onclick={handleCreateNet} disabled={creating || !newNetName.trim()}>
						{creating ? 'Creating...' : 'Create & Open'}
					</button>
				</div>
			</div>
		{/if}
	{:else}
		<!-- Active net header. The net's lifecycle belongs to the status chip, not to
		     the action row: ending a net is not a sibling of logging a note. -->
		<!-- The registry loads only for the create form; the active net's own
		     profile view (stores/ride) carries the label otherwise. -->
		{@const profileLabel = $netProfiles.find((p) => p.id === $activeNet?.profile)?.label ?? ($rideProfile?.netId === $activeNet?.id ? $rideProfile?.profile.label : undefined)}
		{@const netFacts = netSummaryLines($activeNet, profileLabel)}
		<div class="panel-header" class:has-close={!!onClose} data-net-header bind:this={headerEl} tabindex="-1">
			{#if onClose}
				<!-- Bottom sheet: the sheet's own "Net Control" bar is hidden while a
				     net is open, so its close button lives here (review §3.6). -->
				<button class="action-btn header-close" onclick={onClose} aria-label="Close Net Control">
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
					</svg>
				</button>
			{/if}
			<div class="header-info">
				<div class="header-title-row">
					<span class="title">{$activeNet.name}</span>
					<button
						class="net-state-chip state-{$activeNet.status}"
						bind:this={stateChipEl}
						onclick={(e) => {
							e.stopPropagation();
							moreOpen = false;
							if (!lifecycleOpen) openPopover(stateChipEl, 'left');
							lifecycleOpen = !lifecycleOpen;
						}}
						aria-haspopup="menu"
						aria-expanded={lifecycleOpen}
						aria-label="Net status: {$activeNet.status}{elapsed ? `, open ${elapsed}` : ''}. Net details and lifecycle actions."
					>
						<span class="chip-state">{$activeNet.status}</span>
						{#if elapsed}<span class="chip-elapsed">{elapsed}</span>{/if}
						<svg class="chip-caret" width="10" height="10" viewBox="0 0 10 10" fill="none" aria-hidden="true">
							<path d="M2 4l3 3 3-3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
						</svg>
					</button>
					{#if $activeNet.profile !== 'general'}
						<span class="net-profile-chip">{profileLabel ?? $activeNet.profile}</span>
					{/if}
					{#if $wxActiveWarningIn}
						{@const wxWarn = $wxActiveWarningIn}
						<button
							class="wx-header-chip"
							onclick={() => openWxAlert(wxWarn.id)}
							aria-label="{wxWarn.event} in watch area, ends {clock(wxWarn.endsAt)}. Open alert."
						>
							<WxTierGlyph tier="warning" size={12} />
							{wxWarn.shortCode}
							<span class="wx-header-ttl">{countdown(wxWarn.endsAt, $wxClock).text}</span>
						</button>
					{/if}
					<TailgateEventChip netId={$activeNet.id} />
				</div>
				{#if $activeNet.frequency}
					<span class="frequency">{$activeNet.frequency}</span>
				{/if}
				{#if $activeNet.missionBrief}
					<span class="mission-brief">{$activeNet.missionBrief}</span>
				{/if}
			</div>
			<!-- role="group", not "toolbar": a toolbar promises arrow-key
			     navigation with a roving tabindex, and these are plain
			     Tab-reachable buttons. The two menus below do implement the
			     menu contract (see menuNav). -->
			<div class="header-actions" role="group" aria-label="Net actions">
				<!-- Roll call and notes are Operator writes; Observers keep the ⋯ menu. -->
				{#if $canOperate}
				<button
					class="action-btn labelled rc-btn"
					class:rc-btn--open={rollCallIsOpen}
					onclick={handleRollCall}
					title={rollCallIsOpen ? 'Roll call open' : 'Roll call'}
					aria-label={rollCallNow ? `Roll call open, ${rollCallNow.answered} of ${rollCallNow.total} answered. Start a new roll call` : 'Start roll call'}
					aria-busy={rollCallPending}
				>
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<path d="M1 8h3l2-5 3 10 2-5h4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
					<span class="action-text">Roll call</span>
					{#if rollCallNow}<span class="rc-badge" aria-hidden="true">{rollCallNow.answered}/{rollCallNow.total}</span>{/if}
				</button>

				<button class="action-btn labelled" onclick={() => openNoteComposer({})} title="Log note" aria-label="Log a note to the net log">
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<path d="M12 2l2 2-8 8H4v-2l8-8z" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
						<path d="M2 14h12" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
					</svg>
					<span class="action-text">Log note</span>
				</button>
				{/if}

				<button
					class="action-btn more-btn"
					bind:this={moreBtnEl}
					title="More"
					onclick={(e) => {
						e.stopPropagation();
						lifecycleOpen = false;
						if (!moreOpen) openPopover(moreBtnEl, 'right');
						moreOpen = !moreOpen;
					}}
					aria-haspopup="menu"
					aria-expanded={moreOpen}
					aria-label="More net actions"
				>
					<svg width="16" height="16" viewBox="0 0 16 16" aria-hidden="true">
						<circle cx="3" cy="8" r="1.4" fill="currentColor"/>
						<circle cx="8" cy="8" r="1.4" fill="currentColor"/>
						<circle cx="13" cy="8" r="1.4" fill="currentColor"/>
					</svg>
				</button>
			</div>
		</div>

		{#if lifecycleOpen && $activeNet}
			<div
				class="pop-menu"
				role="menu"
				aria-label="Net lifecycle"
				data-blocks-escape="true"
				style="top:{popTop}px; left:{popLeft}px"
				use:topLayer
				use:menuNav={{ onLeave: closePopovers, trigger: () => (lifecycleOpen ? stateChipEl : moreBtnEl) }}
			>
				<div class="pop-meta">
					<span class="pop-name">{$activeNet.name}</span>
					<span class="pop-sub">Opened {$activeNet.openedAt ? timeAgo($activeNet.openedAt) : '—'} · NCS {$activeNet.ncsCallsign}</span>
					<!-- Frequency, profile and brief: under the title on a wide panel,
					     only here on a phone (the header is one row there, F27). -->
					{#if netFacts.length}
						<dl class="pop-facts">
							{#each netFacts as fact (fact.kind)}
								<div class="pop-fact pop-fact--{fact.kind}">
									<dt>{fact.label}</dt>
									<dd>{fact.text}</dd>
								</div>
							{/each}
						</dl>
					{/if}
				</div>
				{#if $activeNet.status === 'open'}
					<button class="pop-row pop-row-danger" role="menuitem" onclick={requestCloseNet}>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
							<path d="M8 2v6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
							<path d="M4.5 4.5a5 5 0 1 0 7 0" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
						</svg>
						<span>End net…</span>
					</button>
				{/if}
			</div>
		{/if}

		{#if moreOpen && $activeNet}
			<div
				class="pop-menu"
				role="menu"
				aria-label="More net actions"
				data-blocks-escape="true"
				style="top:{popTop}px; left:{popLeft}px"
				use:topLayer
				use:menuNav={{ onLeave: closePopovers, trigger: () => (lifecycleOpen ? stateChipEl : moreBtnEl) }}
			>
				<button
					class="pop-row"
					class:ops-view-set={$opsView}
					role="menuitem"
					onclick={() => { onSetOpsView?.(); closePopovers(); }}
				>
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<circle cx="8" cy="8" r="6" stroke="currentColor" stroke-width="1.5"/>
						<circle cx="8" cy="8" r="2" fill="currentColor"/>
						<path d="M8 1v3M8 12v3M1 8h3M12 8h3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
					</svg>
					<span>{$opsView ? 'Ops View saved — save again' : 'Save Ops View'}</span>
				</button>

				<button class="pop-row" role="menuitem" onclick={() => { openICS309($activeNet?.id); closePopovers(); }}>
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<path d="M4 2h8a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1z" stroke="currentColor" stroke-width="1.5"/>
						<path d="M6 5h4M6 8h4M6 11h2" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
					</svg>
					<span>ICS-309 Log</span>
				</button>

				<!-- Moved here from the roster's header band (review F1). A real link,
				     so the browser downloads it. -->
				<a
					class="pop-row"
					role="menuitem"
					href={api.rosterExportUrl($activeNet.id)}
					download
					onclick={() => { closePopovers(); showToast('Roster export (CSV) downloading.', 'info'); }}
				>
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<path d="M8 2v8M4.5 6.5L8 10l3.5-3.5M3 13h10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
					<span>Export roster (CSV)</span>
				</a>

				<!-- Stays a real link: middle-click and copy-link matter when handing a
				     URL to an agency rep. -->
				<a
					class="pop-row"
					role="menuitem"
					href="/dashboard?net={$activeNet.id}"
					target="_blank"
					rel="noopener"
					aria-label="Agency View (opens in a new tab)"
					onclick={() => closePopovers()}
				>
					<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
						<rect x="2" y="3" width="12" height="8" rx="1" stroke="currentColor" stroke-width="1.5"/>
						<line x1="5" y1="13" x2="11" y2="13" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
						<line x1="8" y1="11" x2="8" y2="13" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
					</svg>
					<span>Agency View</span>
					<span class="pop-hint" aria-hidden="true">↗</span>
				</a>

				{#if $wxIsNcs}
					<button class="pop-row" role="menuitem" onclick={() => { showWxWatchSheet = true; closePopovers(); }}>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
							<path d="M8 1L2 4v4c0 4 2.5 6.5 6 7 3.5-.5 6-3 6-7V4L8 1z" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>
						</svg>
						<span>Weather watch area…</span>
					</button>
				{/if}
				{#if $rideMode && $wxIsNcs}
					<button class="pop-row" role="menuitem" onclick={() => { showRideConfigSheet = true; closePopovers(); }}>
						<svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true">
							<path d="M8 1v4M4.5 3L6 6M11.5 3L10 6M8 6v5M5 11h6M3 14h10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
						</svg>
						<span>Ride settings…</span>
					</button>
				{/if}
			</div>
		{/if}

		<!-- Metrics bar -->
		{#if $activeCheckIns.length > 0 || $missions.length > 0}
			<!-- Also a group, not a toolbar — same reason as .header-actions. -->
			<div class="metrics-bar" role="group" aria-label="Net status and roster filter">
				<!-- "In" is every station: it shows the roster unfiltered. The other
				     station metrics are the roster's status filter (aria-pressed);
				     a selected metric is a neutral fill, never the accent (F22). -->
				<button
					class="metric"
					onclick={() => showTab('roster')}
					title="Every checked-in station: show the roster unfiltered"
				>
					<span class="metric-value">{$netMetrics.totalIn}</span>
					<span class="metric-label">In</span>
				</button>
				<button
					class="metric metric-available"
					class:active={rosterFilter.status === 'available'}
					aria-pressed={rosterFilter.status === 'available'}
					onclick={() => handleMetricClick('available')}
					title="Available for tasking: filter the roster"
				>
					<span class="metric-value">{$netMetrics.available}</span>
					<span class="metric-label">{STATUS_FILTER_LABEL.available}</span>
				</button>
				<button
					class="metric metric-tasked"
					class:active={rosterFilter.status === 'tasked'}
					aria-pressed={rosterFilter.status === 'tasked'}
					onclick={() => handleMetricClick('tasked')}
					title="Assigned, en route or on scene: filter the roster"
				>
					<span class="metric-value">{$netMetrics.assigned}</span>
					<span class="metric-label">{STATUS_FILTER_LABEL.tasked}</span>
				</button>
				<button
					class="metric metric-attention metric-tone-{attentionLevel}"
					class:active={rosterFilter.status === 'attention'}
					aria-pressed={rosterFilter.status === 'attention'}
					onclick={() => handleMetricClick('attention')}
					title="Needs attention, as listed on SitBoard (missing, emergency, weather, stale, missed roll calls): filter the roster"
				>
					<span class="metric-value">{$netAttentionItems.length}</span>
					<span class="metric-label">{STATUS_FILTER_LABEL.attention}</span>
				</button>
				{#if $netMetrics.stale > 0 || rosterFilter.status === 'stale'}
					<button
						class="metric metric-stale"
						class:active={rosterFilter.status === 'stale'}
						aria-pressed={rosterFilter.status === 'stale'}
						onclick={() => handleMetricClick('stale')}
						title="Not heard from in 20+ minutes: filter the roster"
					>
						<span class="metric-value">{$netMetrics.stale}</span>
						<span class="metric-label">{STATUS_FILTER_LABEL.stale}</span>
					</button>
				{/if}
				<span class="metric-divider" aria-hidden="true"></span>
				<button
					class="metric metric-missions"
					onclick={() => void openMissionsFromMetric()}
					aria-label="Missions: {$netMetrics.missionsActive} active, {$netMetrics.missionsDone} closed"
					title={$netMetrics.missionsActive === 0 && $netMetrics.missionsDone > 0 ? 'Open the Missions tab on closed missions' : 'Open the Missions tab'}
				>
					<span class="metric-value">{$netMetrics.missionsActive}</span>
					<span class="metric-label">Missions{#if $netMetrics.missionsDone > 0}<span class="metric-sub">{' '}· {$netMetrics.missionsDone} closed</span>{/if}</span>
				</button>
			</div>
		{/if}

		<!-- Tailgate event link: above the tabs, so above the roster (#127). -->
		<TailgateNetBanner netId={$activeNet.id} />
		{#if $tailgateMatchSheet === $activeNet.id}
			<TailgateMatchSheet
				netId={$activeNet.id}
				onClose={async () => {
					closeMatchSheet();
					await tick();
					const chip = document.querySelector<HTMLElement>('[data-tg-event-chip]');
					if (chip) chip.focus();
					else focusNetFallback();
				}}
			/>
		{/if}

		<!-- Tabs -->
		<div class="tabs" role="tablist" aria-label="Net control sections">
			<button class="tab" role="tab" aria-selected={currentTab === 'situation'} class:active={currentTab === 'situation'} onclick={() => showTab('situation')}>
				<span class="tab-label">SitBoard</span>
				<!-- Stations needing attention (the Attention metric's number) plus NWS warnings still to acknowledge. -->
				{#if sitBoardCount > 0}<span class="tab-count tab-count-alert" aria-label={sitBoardCountLabel}>{sitBoardCount}</span>{/if}
			</button>
			{#if $rideMode}
				<button class="tab" role="tab" bind:this={sagTabEl} aria-selected={currentTab === 'sag'} class:active={currentTab === 'sag'} onclick={() => showTab('sag')}>
					<span class="tab-label">SAG</span>
					{#if $rideOpenItems.length > 0}<span class="tab-count" aria-label="{$rideOpenItems.length} open ride records">{$rideOpenItems.length}</span>{/if}
				</button>
				<button class="tab" role="tab" aria-selected={currentTab === 'course'} class:active={currentTab === 'course'} onclick={() => showTab('course')}>
					<span class="tab-label">Course</span>
					{#if $stationsAwaitingSweep.length > 0}<span class="tab-count tab-count-alert" aria-label="{$stationsAwaitingSweep.length} stops awaiting sweep">{$stationsAwaitingSweep.length}</span>{:else if $plannedShutoffCount > 0}<span class="tab-count">{$plannedShutoffCount}</span>{/if}
				</button>
			{/if}
			<button class="tab" role="tab" aria-selected={currentTab === 'roster'} class:active={currentTab === 'roster'} onclick={() => showTab('roster')}>
				<span class="tab-label">Roster</span>
				<span class="tab-count">{$activeCheckIns.length}</span>
			</button>
			<button class="tab" role="tab" aria-selected={currentTab === 'missions'} class:active={currentTab === 'missions'} onclick={() => showTab('missions')}>
				<span class="tab-label">Missions</span>
				<!-- Missions waiting for a station, not all open ones (review M3). -->
				{#if missionTab.count > 0}<span class="tab-count" class:tab-count-alert={missionTab.tone === 'alert'} class:tab-count-caution={missionTab.tone === 'caution'} aria-label={missionTab.label} title={missionTab.label}>{missionTab.count}</span>{/if}
			</button>
			<button class="tab" role="tab" aria-selected={currentTab === 'locations'} class:active={currentTab === 'locations'} onclick={() => showTab('locations')}>
				<span class="tab-label">Locations</span>
				{#if $netAnnotations.length > 0}<span class="tab-count">{$netAnnotations.length}</span>{/if}
			</button>
			<button class="tab" role="tab" aria-selected={currentTab === 'timeline'} class:active={currentTab === 'timeline'} onclick={() => showTab('timeline')}>
				<span class="tab-label">Timeline</span>
			</button>
		</div>

		<!-- Tab content -->
		<div class="tab-content">
			{#if currentTab === 'situation'}
				<SituationBoard
					onOpenMission={(id) => void goToMission(id)}
					onNavigateTab={(tab, filter) => {
						currentTab = tab;
						rosterFilter = { ...NO_FILTER, status: statusFilterFromSitBoard(filter) };
					}}
					onFlyTo={(lat, lon) => onFlyTo?.(lat, lon)}
					{isDesktop}
				/>
			{:else if currentTab === 'sag'}
				<SagPanel />
			{:else if currentTab === 'course'}
				<CoursePanel onFlyTo={(lat, lon, zoom) => onFlyTo?.(lat, lon, zoom)} onNavigateTab={(tab) => { currentTab = tab as Tab; }} />
			{:else if currentTab === 'roster'}
				<!-- Roster chrome (review §3.1): A command bar (sticky), B filter row,
				     C+D pinned stations and notes, E Tailgate degraded line. Only A
				     stays on screen while the list scrolls. -->
				{#if $canOperate}
				<!-- A: command bar. Every command writes, so Observers get a one-line
				     explanation instead (review F13). -->
				<div class="quick-add">
					<div class="quick-add-wrap">
						<input
							bind:this={quickAddRef}
							type="text"
							bind:value={quickAddInput}
							oninput={handleQuickAddInput}
							onkeydown={handleCmdKeydown}
							aria-label="Roster command: check in or command a station"
							aria-describedby={cmdModeLabel || cmdHint ? 'roster-cmd-mode' : undefined}
							placeholder={isDesktop ? 'Check in or command a station — e.g. KD7BBC R' : 'Callsign or command…'}
							autocomplete="off"
							autocapitalize="characters"
							spellcheck="false"
							class="quick-add-input"
						/>
						<button class="quick-add-btn" onclick={handleQuickAdd} disabled={!quickAddInput.trim()} aria-label={cmdModeLabel ? `Run: ${cmdModeLabel}` : 'Run command'}>
							<svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true"><path d="M5 12h14M12 5l7 7-7 7"/></svg>
						</button>
						<button
							bind:this={cmdHelpBtn}
							class="quick-add-help"
							onclick={() => (cmdHelpOpen = true)}
							aria-haspopup="dialog"
							aria-label="Command bar help"
							title="Command bar help"
						>?</button>
					</div>
					{#if cmdModeLabel || cmdHint}
						<!-- What Enter will do ("Check in · Routine", "Find", "Status → En route")
						     and what to type next, on its own line under the input so the text
						     field keeps the full row while typing. Read on focus through
						     aria-describedby, not announced per keystroke. -->
						<div class="cmd-status" id="roster-cmd-mode">
							{#if cmdModeLabel}<span class="cmd-mode-badge">{cmdModeLabel}</span>{/if}
							{#if cmdHint}<span class="cmd-hint">{cmdHint}</span>{/if}
						</div>
					{/if}
					{#if cmdAutocomplete?.suggestions.length && quickAddInput.trim()}
						<div class="search-dropdown">
							{#each cmdAutocomplete.suggestions.slice(0, 8) as suggestion, i}
								<button
									class="search-item"
									class:search-item-active={i === cmdAcIndex}
									onmousedown={() => selectAcSuggestion(suggestion)}
									onmouseenter={() => { cmdAcIndex = i; }}
								>
									<span class="search-call">{suggestion}</span>
									{#if cmdAutocomplete?.phase === 'callsign'}
										{@const ci = findCheckInByCallsign(suggestion)}
										{#if ci}
											<span class="search-comment">{statusLabel(ci.status)}{ci.tacticalCall ? ` · ${ci.tacticalCall}` : ''}</span>
										{/if}
									{/if}
								</button>
							{/each}
						</div>
					{:else if searchResults.length > 0}
						<div class="search-dropdown">
							{#each searchResults.slice(0, 5) as st}
								{@const key = st.ssid > 0 ? `${st.callsign}-${st.ssid}` : st.callsign}
								<button class="search-item" onmousedown={() => selectSearchResult(key)}>
									<span class="search-call">{key}</span>
									{#if st.comment}
										<span class="search-comment">{st.comment}</span>
									{/if}
								</button>
							{/each}
						</div>
					{/if}
				</div>
				{:else if $activeNet}
					<p class="roster-readonly">View only. Sign in as an operator to check stations in or change the roster.</p>
				{/if}
				{#if cmdHelpOpen}
					<RosterCommandHelp
						rideMode={$rideMode}
						onClose={async () => { cmdHelpOpen = false; await tick(); cmdHelpBtn?.focus(); }}
					/>
				{/if}

				<!-- B, C, D share one band and one hairline under it. -->
				{#if showCategoryRow($categoryCounts, rosterFilter) || $pinnedCheckIns.length > 0 || $pinnedNotes.length > 0}
				<div class="roster-chrome">
				<div class="roster-chrome-inner">
				<!-- B: one filter row. Category chips scroll sideways; the count and
				     Clear stay put and clear the metrics-bar status filter too (F22). -->
				{#if showCategoryRow($categoryCounts, rosterFilter)}
					<div class="filter-row">
						<!-- Phone width: the chips become one native select, so the
						     filter shares a line with the pinned strip (see .roster-chrome). -->
						<select
							class="cat-select"
							aria-label="Filter the roster by category"
							value={rosterFilter.category ?? ''}
							onchange={(e) => { rosterFilter = { ...rosterFilter, category: (e.currentTarget.value || null) as StationCategory | null }; }}
						>
							<!-- The chips' own words, so the closed select stays chip-narrow. -->
							<option value="">All</option>
							{#each catChips as chip (chip.category)}
								<option value={chip.category}>{chip.short} {chip.count}</option>
							{/each}
						</select>
						<div class="filter-scroll" role="group" aria-label="Filter the roster by category">
							<button class="cat-chip" class:active={rosterFilter.category === null} aria-pressed={rosterFilter.category === null}
								onclick={() => { rosterFilter = toggleCategoryFilter(rosterFilter, null); }}>
								All
							</button>
							{#each catChips as chip (chip.category)}
								<button class="cat-chip" class:active={rosterFilter.category === chip.category} aria-pressed={rosterFilter.category === chip.category}
									aria-label="{chip.label}: {chip.count}"
									onclick={() => { rosterFilter = toggleCategoryFilter(rosterFilter, chip.category); }}>
									{chip.short} <span class="cat-chip-count" aria-hidden="true">{chip.count}</span>
								</button>
							{/each}
						</div>
						{#if rosterFiltered}
							<div class="filter-summary">
								<span class="filter-count" role="status" aria-label="Showing {filterCount(displayedCheckIns, $activeCheckIns.length)} stations: {filterDescription(rosterFilter)}">{filterCount(displayedCheckIns, $activeCheckIns.length)}</span>
								<span class="filter-dot" aria-hidden="true">·</span>
								<button class="filter-clear" onclick={clearRosterFilter} aria-label="Clear filter: {filterDescription(rosterFilter)}">Clear</button>
							</div>
						{/if}
					</div>
				{/if}

				<!-- C + D: one pinned line. Pinned notes lead it as a chip that keeps
				     the first note's preview and expands the notes in place below;
				     pinned stations follow (review §3.1 C, D). One line instead of
				     two keeps the first row within 150 px of the top. -->
				{#if $pinnedCheckIns.length > 0 || $pinnedNotes.length > 0}
					<div class="pin-strip" role="group" aria-label="Pinned notes and stations">
						{#if $pinnedNotes.length > 0}
							<button
								class="pinned-notes-toggle"
								class:pnt-alone={$pinnedCheckIns.length === 0}
								aria-expanded={pinnedNotesOpen}
								aria-controls="roster-pinned-notes"
								title={pinnedNotesOpen ? undefined : $pinnedNotes[0].content}
								onclick={() => (pinnedNotesOpen = !pinnedNotesOpen)}
							>
								<svg class="pnt-chevron" width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
								<span class="pnt-label">{$pinnedNotes.length}{' '}<span class="pnt-word">pinned&nbsp;</span>note{$pinnedNotes.length === 1 ? '' : 's'}</span>
								{#if !pinnedNotesOpen}
									<span class="pnt-preview">— {$pinnedNotes[0].content}</span>
								{/if}
							</button>
						{/if}
						<!-- Urgent, then stale, first (pinStripOrder); the NCS's order holds within each. -->
						{#each pinStripOrder($pinnedCheckIns, $ageClock) as pci (pci.callsign)}
							{@const isStale = isStaleCheckIn(pci, $ageClock)}
							{@const isUrgent = pci.status === 'missing' || pci.traffic === 'emergency' || staleLevel(pci.lastHeard, $ageClock) === 'overdue'}
							{@const who = stationIdentity(pci, $rideMode)}
							{@const age = ageShort(pci.lastHeard, $ageClock)}
							<!-- The chip is a group of two real buttons (go to the row, unpin), so
							     Enter and Space both work and no button nests in another (F14).
							     Dragging to reorder is an Operator write. -->
							<!-- svelte-ignore a11y_no_static_element_interactions -->
							<div
								class="pin-chip"
								class:pin-stale={isStale && !isUrgent}
								class:pin-urgent={isUrgent}
								class:pin-busy={rosterBusy.has(pci.id) || rosterBusy.has('pins')}
								draggable={$canOperate ? 'true' : 'false'}
								ondragstart={(e) => { if ($canOperate) onPinDragStart(e, pci.callsign); }}
								ondragover={onPinDragOver}
								ondrop={(e) => onPinDrop(e, pci.callsign)}
							>
								<button
									class="pin-chip-main"
									aria-label="Go to {who.primary}{who.secondary ? ` (${who.secondary})` : ''}, {statusLabel(pci.status)}{pci.traffic === 'emergency' ? ', emergency traffic' : ''}, heard {ageLabel(pci.lastHeard, $ageClock)}"
									onclick={() => goToStation(pci)}
								>
									<span class="pin-dot" style="background: {statusColor(pci.status)}" aria-hidden="true"></span>
									<span class="pin-call" class:mono={who.primaryIsCallsign}>{who.primary}</span>
									{#if who.secondary}
										<span class="pin-tactical">{who.secondary}</span>
									{/if}
									<span class="pin-status" style="color: {statusTextColor(pci.status)}">{statusLabel(pci.status)}</span>
									{#if age}<span class="pin-age {staleClass(pci.lastHeard, $ageClock)}">{age}</span>{/if}
								</button>
								{#if $canOperate}
									<button class="pin-remove" aria-label="Unpin {pci.callsign}" title="Unpin {pci.callsign}" aria-disabled={rosterBusy.has(pci.id)} onclick={() => handleUnpinStation(pci.callsign)}>
										<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M2 2l6 6M8 2l-6 6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>
									</button>
								{/if}
							</div>
						{/each}
					</div>
				{/if}

				<!-- D, expanded: the pinned notes in full, under the pinned line. -->
				{#if $pinnedNotes.length > 0}
					{#if pinnedNotesOpen}
						<div class="pinned-banner" id="roster-pinned-notes">
							{#each $pinnedNotes as pn (pn.id)}
								<!-- Neutral edge (M10): a category is not an alarm, so medical
								     is not red here any more than it is on the row. -->
								<div class="pinned-note">
									<span class="pinned-cat">{noteCategoryName(pn.category)}</span>
									<span class="pinned-text">{pn.content}</span>
									<span class="pinned-age">{timeAgo(pn.createdAt)}</span>
									{#if $canOperate}
										<button class="pinned-remove" title="Unpin note" aria-label="Unpin note: {pn.content}" onclick={() => handleTogglePin(pn.id)}>
											<svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M2 2l6 6M8 2l-6 6" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/></svg>
										</button>
									{/if}
								</div>
							{/each}
						</div>
					{/if}
				{/if}
				</div>
				</div>
				{/if}

				<!-- E: Tailgate degraded mode (#131), said once above the roster -->
				<TailgateDegradedLine />

				<!-- Roll call in progress (review F8): how many have answered, and
				     the way to end it. Unanswered rows say "Roll call: awaiting". -->
				{#if rollCallNow}
					{@const pct = rollCallNow.total === 0 ? 100 : Math.round((rollCallNow.answered / rollCallNow.total) * 100)}
					<div class="rc-line" role="group" aria-label="Roll call in progress">
						<svg class="rc-glyph" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
							<path d="M1 8h3l2-5 3 10 2-5h4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
						</svg>
						<span class="rc-text">
							<span class="rc-count">{rollCallProgressText(rollCallNow)}</span>
							<span class="rc-meta">{rollCallMetaText(rollCallNow, $ageClock)}</span>
						</span>
						{#if $canOperate}
							<button class="rc-close" onclick={closeRollCall} aria-disabled={rollCallPending} aria-describedby="rc-close-help">Close roll call</button>
							<span class="sr-only" id="rc-close-help">Stations that have not answered are recorded as missed.</span>
						{/if}
						<span class="rc-meter" aria-hidden="true"><span class="rc-meter-fill" style="width: {pct}%"></span></span>
					</div>
				{/if}

				<!-- Roster -->
				<!-- One roster row; rendered by each section below. -->
				{#snippet rosterRow(ci: NetCheckIn)}
					{@const phone = $phoneBook.forCheckIn(ci.id)}
					{@const holder = phone ? ($phoneBook.seatForCheckIn(ci.id)?.role?.holder ?? null) : null}
					<RosterCard
						{ci}
						now={$ageClock}
						netId={$activeNet?.id ?? ''}
						leadTactical={$rideMode}
						canOperate={$canOperate}
						{phone}
						phoneHolder={phone && holder && holderDiffers(holder, ci) ? phone.holder : null}
						phoneFallback={phone && $canOperate ? messageFallback($phoneBook.seats.find((x) => x.association.id === phone.id), phone) : null}
						missions={(ci.missionIds ?? []).map((mid) => missionsById.get(mid)).filter((mm) => !!mm)}
						sagLeg={pickerSagLegs.get(ci.id) ?? null}
						assignable={assignableMissions}
						missionStationCount={missionStationCount}
						notes={$notesByCheckIn.get(ci.id) ?? NO_NOTES}
						pinned={isPinned(ci.callsign)}
						inWarning={$weatherCheckInIds.has(ci.id)}
						awaiting={rollCallAwaiting.has(ci.id)}
						busy={rosterBusy.has(ci.id)}
						highlighted={highlightedCheckInId === ci.id}
						missionHighlighted={$highlightedCheckIns.has(ci.id)}
						hoveredMissionId={$hoveredMissionId}
						section={rowOpen?.id === ci.id ? rowOpen.section : null}
						canCheckBackIn={ci.status === 'released' && canCheckBackIn(ci, $checkIns)}
						checkedOutText={checkedOutLabel(ci)}
						actions={rowActions(ci)}
						noteComposer={rowNoteComposer}
					/>
				{/snippet}

				<!-- F: sections with sticky headers and counts (review F25). Alphabetical
				     inside each, so only a status (or attention) change moves a row. -->
				<div class="roster" class:roster--no-cmd={!$canOperate} onfocusin={rosterFocusIn} onfocusout={rosterFocusOut}>
					{#each rosterSections as g (g.id)}
						{@const open = isGroupOpen(g.id)}
						{@const tone = g.id === 'attention' ? groupTone(g.rows, $ageClock) : 'neutral'}
						<section class="roster-group rg-{g.id}" aria-labelledby="rg-h-{g.id}">
							<h3 class="rg-head" id="rg-h-{g.id}">
								{#if g.collapsible}
									<button
										class="rg-toggle"
										aria-expanded={open}
										aria-controls="rg-rows-{g.id}"
										aria-label="{g.label}, {g.count} station{g.count === 1 ? '' : 's'}. {open ? 'Hide' : 'Show'}"
										onclick={() => setGroupOpen(g.id, !open)}
									>
										<svg class="rg-chevron" class:open width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
										<span class="rg-label">{g.label}</span>
										<span class="rg-count">{g.count}</span>
									</button>
								{:else}
									<span class="rg-label">{g.label}</span>
									<span class="rg-count rg-count--{tone}">{g.count}<span class="sr-only">{g.count === 1 ? ' station' : ' stations'}</span></span>
								{/if}
							</h3>
							<!-- Always rendered so the toggle's aria-controls resolves; rows mount only when open. -->
							<div class="rg-rows" id="rg-rows-{g.id}" hidden={!open}>
								{#if open}
									{#each g.rows as ci (ci.id)}
										{@render rosterRow(ci)}
									{/each}
								{/if}
							</div>
						</section>
					{/each}
					{#if $checkIns.length === 0}
						<div class="roster-empty">
							<p class="roster-empty-title">No stations checked in yet</p>
							{#if $canOperate}
								<p class="roster-empty-body">Type a callsign above and press Enter. Add R, P, W or E for traffic: <kbd>KD7BBC R</kbd></p>
								<button class="roster-empty-btn" onclick={() => quickAddRef?.focus()}>Check in a station</button>
							{:else}
								<p class="roster-empty-body">Stations appear here as net control checks them in.</p>
							{/if}
						</div>
					{:else if displayedCheckIns.length === 0 && rosterFiltered}
						<div class="roster-empty">
							<p class="roster-empty-title">No stations match {filterDescription(rosterFilter)}</p>
							<p class="roster-empty-body">{$activeCheckIns.length} station{$activeCheckIns.length === 1 ? ' is' : 's are'} checked in.</p>
							<button class="roster-empty-btn" onclick={clearRosterFilter}>Clear filter</button>
						</div>
					{/if}
				</div>

			{:else if currentTab === 'missions'}
				<!-- Quick create (review §3.1 A, M20): a sticky title bar. Enter
				     creates the mission (Routine unless More says otherwise) and
				     focus lands on the new row's Assign. More opens the rest of the
				     form below; its fields are kept while it is folded, and the More
				     button counts them so a fold never hides what Enter will send. -->
				{#if $canOperate}
					<div class="quick-add mission-quick">
						<div class="quick-add-wrap">
							<input
								type="text"
								class="quick-add-input mission-quick-input"
								bind:value={newMissionTitle}
								bind:this={titleEl}
								placeholder={isDesktop ? 'New mission — type a title and press Enter' : 'New mission…'}
								aria-label="New mission title"
								aria-describedby={formError ? 'mission-form-error' : undefined}
								aria-invalid={!!formError}
								autocomplete="off"
								oninput={() => { if (formError === MISSION_TITLE_ERROR && newMissionTitle.trim()) formError = ''; }}
								onkeydown={onQuickCreateKeydown}
							/>
							{#if !showMissionForm}
								<button
									class="quick-add-btn"
									onclick={handleCreateMission}
									disabled={missionSubmitting || !newMissionTitle.trim()}
									aria-busy={missionSubmitting}
									aria-label={newMissionTitle.trim() ? `Create mission: ${newMissionTitle.trim()}` : 'Create mission'}
									title="Create mission"
								><RosterIcon name="plus" size={16} /></button>
							{/if}
							<button
								class="bar-btn mission-more"
								class:active={showMissionForm}
								aria-expanded={showMissionForm}
								aria-controls="mission-form"
								aria-label={missionExtras > 0 ? `More options, ${missionExtras} set` : 'More options'}
								onclick={toggleMissionMore}
							>
								More{#if missionExtras > 0 && !showMissionForm}<span class="mission-more-count" aria-hidden="true">{missionExtras}</span>{/if}
								<svg class="mission-more-chev" class:open={showMissionForm} width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
							</button>
						</div>
						{#if formError && !showMissionForm}
							<div class="form-error mission-quick-error" id="mission-form-error" role="alert">{formError}</div>
						{/if}
					</div>
				{/if}

				{#if showMissionForm && $canOperate}
					<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
					<div class="mission-form" id="mission-form" role="group" aria-label="More options for the new mission" onkeydown={onFormKeydown}>
						<div class="mission-loc-field">
							{#if pickingOnMap}
								<button type="button" class="loc-trigger picking" bind:this={locFieldTriggerEl} onclick={onLocTriggerClick}>
									<svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M8 1C5.24 1 3 3.24 3 6c0 3.75 5 9 5 9s5-5.25 5-9c0-2.76-2.24-5-5-5zm0 7a2 2 0 110-4 2 2 0 010 4z" fill="currentColor"/></svg>
									Picking on map… <kbd>Esc</kbd>
								</button>
							{:else if missionLocSource === 'none'}
								<button
									type="button"
									class="loc-trigger"
									bind:this={locFieldTriggerEl}
									aria-haspopup="listbox"
									aria-expanded={locOpen}
									onclick={onLocTriggerClick}
									onkeydown={(e) => { if (e.key === 'ArrowDown') { e.preventDefault(); openLocPopover(); } }}
								>
									<svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M8 1C5.24 1 3 3.24 3 6c0 3.75 5 9 5 9s5-5.25 5-9c0-2.76-2.24-5-5-5zm0 7a2 2 0 110-4 2 2 0 010 4z" fill="currentColor"/></svg>
									Add location
									<svg class="chev" width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
								</button>
							{:else}
								<div class="loc-chip" class:unconfirmed={locNeedsConfirm && !missionLocConfirmed} role="group" aria-label="Mission location">
									<button
										type="button"
										class="loc-chip-main"
										bind:this={locFieldTriggerEl}
										onclick={openLocPopover}
										aria-label={
											missionLocSource === 'w3w' ? `what3words location ${missionLocWords.split('.').join(' dot ')}` :
											missionLocSource === 'pluscode' ? `Plus Code ${missionLocCode}` :
											missionLocSource === 'mgrs' ? `MGRS grid reference ${formatMGRSGroups(missionLocCode)}` :
											undefined
										}
									>
										{#if missionLocAnn}
											<span class="loc-chip-icon" style="--loc-cat-color: {categoryMeta[missionLocAnn.category]?.defaultColor ?? 'var(--color-tag-neutral)'}">
												<svg width="16" height="16" viewBox="0 0 16 16"><path d={categoryMeta[missionLocAnn.category]?.icon} stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
											</span>
										{:else}
											<span class="loc-chip-icon" style="--loc-cat-color: var(--color-tag-neutral)">
												<svg width="16" height="16" viewBox="0 0 16 16" fill="none"><path d="M8 1C5.24 1 3 3.24 3 6c0 3.75 5 9 5 9s5-5.25 5-9c0-2.76-2.24-5-5-5zm0 7a2 2 0 110-4 2 2 0 010 4z" fill="currentColor"/></svg>
											</span>
										{/if}
										<span class="loc-chip-text">
											{#if missionLocSource === 'w3w'}
												<span class="loc-chip-label loc-chip-label-w3w" aria-hidden="true">
													<span class="w3w-slashes">///</span>{missionLocWords}
												</span>
											{:else if missionLocSource === 'pluscode' || missionLocSource === 'mgrs'}
												<span class="loc-chip-label loc-chip-label-code" aria-hidden="true">{locChipPrimary}</span>
											{:else}
												<span class="loc-chip-label">{locChipPrimary}</span>
											{/if}
											{#if locChipSecondary}<span class="loc-chip-coords">{locChipSecondary}</span>{/if}
										</span>
									</button>
									{#if locNeedsConfirm}
										{#if missionLocConfirmed}
											<span class="loc-chip-confirmed">✓ Confirmed</span>
										{:else}
											<button type="button" class="loc-chip-confirm" onclick={confirmLocation}>Confirm on map</button>
										{/if}
									{/if}
									<button type="button" class="loc-chip-map" title="Pick on map" aria-label="Pick on map" onclick={startMapPick}>
										<svg width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M8 1C5.24 1 3 3.24 3 6c0 3.75 5 9 5 9s5-5.25 5-9c0-2.76-2.24-5-5-5zm0 7a2 2 0 110-4 2 2 0 010 4z" fill="currentColor"/></svg>
									</button>
									<button type="button" class="loc-chip-clear" title="Clear location" aria-label="Clear location" onclick={clearLocation}><RosterIcon name="close" size={14} /></button>
								</div>
								{#if missionLocLat != null && missionLocLon != null}
									<div class="loc-reverse" aria-label="This location in other formats">
										{#if reverseMGRS}
											<div class="loc-reverse-token">
												<span class="loc-reverse-kind">MGRS</span>
												<span class="loc-reverse-value">{formatMGRSGroups(reverseMGRS)}</span>
												<button type="button" class="loc-reverse-copy" aria-label="Copy MGRS grid reference {formatMGRSGroups(reverseMGRS)}" onclick={() => copyToken('mgrs', formatMGRSGroups(reverseMGRS))}>
													{reverseCopied === 'mgrs' ? 'Copied' : '⧉'}
												</button>
											</div>
										{/if}
										{#if reversePlusCode}
											{@const rpc = reversePlusCode}
											<div class="loc-reverse-token">
												<span class="loc-reverse-kind">Plus</span>
												<span class="loc-reverse-value" title={rpc.short !== rpc.full ? rpc.full : undefined}>{rpc.short}</span>
												<button type="button" class="loc-reverse-copy" aria-label="Copy full Plus Code {rpc.full}" onclick={() => copyToken('plus', rpc.full)}>
													{reverseCopied === 'plus' ? 'Copied' : '⧉'}
												</button>
											</div>
										{/if}
										{#if $w3wConfigured && reverseWords && missionLocSource !== 'w3w'}
											<div class="loc-reverse-token">
												<span class="loc-reverse-kind">///</span>
												<span class="loc-reverse-value loc-reverse-value-w3w">{formatWords(reverseWords)}</span>
												<button type="button" class="loc-reverse-copy" aria-label="Copy three-word address {formatWords(reverseWords)}" onclick={() => copyToken('w3w', formatWords(reverseWords))}>
													{reverseCopied === 'w3w' ? 'Copied' : '⧉'}
												</button>
											</div>
										{/if}
									</div>
								{/if}
							{/if}

							{#if locOpen}
								<div class="loc-popover" bind:this={locPopoverEl}>
									<input
										type="text"
										class="loc-search"
										role="combobox"
										autocomplete="off"
										bind:value={locQuery}
										bind:this={locSearchEl}
										placeholder="Search locations or type a name"
										aria-expanded="true"
										aria-controls="mission-loc-list"
										aria-autocomplete="list"
										aria-activedescendant={'mission-loc-opt-' + locHighlight}
										oninput={() => { locHighlight = 0; scheduleW3WSuggest(); }}
										onkeydown={onLocKeydown}
										onblur={onLocSearchBlur}
										inputmode="text"
										autocapitalize="none"
										autocorrect="off"
										spellcheck="false"
									/>
									<div class="loc-list" role="listbox" id="mission-loc-list">
										<button
											type="button"
											id="mission-loc-opt-0"
											role="option"
											aria-selected={locHighlight === 0}
											class="loc-opt loc-opt-map"
											class:highlight={locHighlight === 0}
											onmousedown={() => startMapPick()}
										>
											<RosterIcon name="mapPin" size={14} />Choose on map
										</button>

										{#if geocodeRowCount === 1 && locGeocode && !isGeocodeError(locGeocode)}
											{@const g = locGeocode}
											<div class="loc-group-header" role="presentation">{g.format === 'mgrs' ? 'MGRS' : 'Plus Code'}</div>
											<button
												type="button"
												id="mission-loc-opt-1"
												role="option"
												aria-selected={locHighlight === 1}
												class="loc-opt loc-opt-geocode"
												class:highlight={locHighlight === 1}
												onmousedown={() => useGeocode(g)}
											>
												<span class="loc-opt-geocode-icon" aria-hidden="true">
													<svg width="14" height="14" viewBox="0 0 16 16" fill="none"><path d="M2 2h4v4H2V2zM10 2h4v4h-4V2zM2 10h4v4H2v-4zM10 10h4v4h-4v-4z" stroke="currentColor" stroke-width="1.3" fill="none" stroke-linejoin="round"/></svg>
												</span>
												<span class="loc-opt-geocode-text">
													<span class="loc-opt-geocode-line1">
														Use {g.format === 'mgrs' ? 'MGRS' : 'Plus Code'}
														<span class="loc-opt-geocode-code">{g.format === 'mgrs' ? formatMGRSGroups(g.label) : g.label}</span>
													</span>
													<span class="loc-opt-geocode-line2">
														{#if g.recoveredFrom}{g.recoveredFrom} · {/if}±{g.precisionM} m
													</span>
												</span>
												<span class="loc-opt-geocode-coords">{formatCoord(g.lat, g.lon)}</span>
											</button>
										{:else if geocodeErrCode}
											<div class="loc-group-header" role="presentation">{locFormat === 'mgrs' ? 'MGRS' : 'Plus Code'}</div>
											<p class="loc-status loc-status-error" role="presentation">{geocodeErrorCopy(geocodeErrCode, locFormat)}</p>
										{/if}

										{#if $w3wConfigured && w3wGateOk}
											<div class="loc-group-header" role="presentation">what3words</div>
											{#if w3wLoading}
												<p class="loc-w3w-status" role="presentation">Looking up three-word addresses…</p>
											{:else if w3wError}
												<p class="loc-w3w-status loc-w3w-error" role="presentation">{w3wError}</p>
											{:else if w3wSuggestions.length > 0}
												{#each w3wSuggestions as sug, i (sug.words)}
													{@const rowIdx = 1 + geocodeRowCount + i}
													<button
														type="button"
														id={'mission-loc-opt-' + rowIdx}
														role="option"
														aria-selected={locHighlight === rowIdx}
														class="loc-opt loc-opt-w3w"
														class:highlight={locHighlight === rowIdx}
														onmousedown={() => resolveW3W(sug.words)}
													>
														<span class="loc-opt-w3w-words">{formatWords(sug.words)}</span>
														<span class="loc-opt-w3w-meta">
															{sug.nearestPlace}{#if sug.nearestPlace && sug.distanceToFocusKm}<span> · </span>{/if}{#if sug.distanceToFocusKm}{sug.distanceToFocusKm.toFixed(1)} km{/if}
														</span>
													</button>
												{/each}
											{:else if w3wNoResults}
												<p class="loc-w3w-status" role="presentation">No what3words matches for “{locQuery.trim()}”</p>
											{/if}
										{:else if !$w3wConfigured && locW3WShaped}
											<div class="loc-w3w-hint" role="presentation">
												<p class="loc-w3w-hint-title">That looks like a what3words address.</p>
												{#if $canAdmin}
													<p>
														Add a free API key in Settings → what3words to turn three words into a map pin.
														<button type="button" class="loc-w3w-hint-link" onmousedown={(e) => { e.preventDefault(); openW3WSettings(); }}>Settings →</button>
													</p>
												{:else}
													<p>Ask an admin to add a what3words API key.</p>
												{/if}
											</div>
										{/if}

										{#each locFiltered as ann, i (ann.id)}
											{@const rowIdx = 1 + geocodeRowCount + w3wRowCount + i}
											<button
												type="button"
												id={'mission-loc-opt-' + rowIdx}
												role="option"
												aria-selected={locHighlight === rowIdx}
												class="loc-opt"
												class:highlight={locHighlight === rowIdx}
												onmousedown={() => selectLocationAnnotation(ann)}
											>
												<span class="loc-opt-icon" style="--loc-cat-color: {categoryMeta[ann.category]?.defaultColor ?? 'var(--color-tag-neutral)'}">
													<svg width="16" height="16" viewBox="0 0 16 16"><path d={categoryMeta[ann.category]?.icon} stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
												</span>
												<span class="loc-opt-label">{ann.label}</span>
												{#if ann.shortName}<span class="loc-opt-short">{ann.shortName}</span>{/if}
											</button>
										{/each}
										{#if showFreeTextRow}
											{@const freeIdx = 1 + geocodeRowCount + w3wRowCount + locFiltered.length}
											<button
												type="button"
												id={'mission-loc-opt-' + freeIdx}
												role="option"
												aria-selected={locHighlight === freeIdx}
												class="loc-opt loc-opt-free"
												class:highlight={locHighlight === freeIdx}
												onmousedown={() => useTypedLocation()}
											>
												Use “{locQuery.trim()}”
											</button>
										{/if}
										{#if locFiltered.length === 0 && !locQuery.trim()}
											<p class="loc-empty">No net locations yet — choose on map or type a name</p>
										{/if}
									</div>
									<details class="loc-coords">
										<summary>Coordinates</summary>
										<div class="form-row">
											<input type="text" bind:value={locCoordLat} placeholder="Lat" inputmode="decimal" aria-label="Latitude" />
											<input type="text" bind:value={locCoordLon} placeholder="Lon" inputmode="decimal" aria-label="Longitude" />
											<button type="button" class="btn-mini" onclick={useTypedCoords}>Use</button>
										</div>
										{#if locCoordError}<div class="form-error" role="alert">{locCoordError}</div>{/if}
									</details>
								</div>
							{/if}
						</div>

						<div class="mission-priority-group" role="radiogroup" aria-label="Priority">
							{#each missionPriorities as p, i}
								<button
									type="button"
									class="priority-chip priority-{p}"
									role="radio"
									aria-checked={newMissionPriority === p}
									tabindex={newMissionPriority === p ? 0 : -1}
									bind:this={priorityRefs[i]}
									onclick={() => (newMissionPriority = p)}
									onkeydown={(e) => onPriorityKeydown(e, i)}
								>
									{missionPriorityLabels[p]}
								</button>
							{/each}
						</div>

						<textarea class="mission-desc" bind:value={newMissionDesc} rows="2" placeholder="Description (optional)" aria-label="Description"></textarea>

						<!-- The two long lists fold behind their counts, so Create stays on screen (§3.6). -->
						<div class="mission-form-lists">
							<button type="button" class="bar-btn" class:active={formStationsOpen} aria-expanded={formStationsOpen} aria-controls="mf-stations" onclick={() => (formStationsOpen = !formStationsOpen)}>
								<svg class="mission-more-chev" class:open={formStationsOpen} width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
								Assign stations{newMissionAssigneeIds.length > 0 ? ` (${newMissionAssigneeIds.length})` : ''}
							</button>
							{#if linkableAnnotations.length > 0}
								<button type="button" class="bar-btn" class:active={formLinksOpen} aria-expanded={formLinksOpen} aria-controls="mf-links" onclick={() => (formLinksOpen = !formLinksOpen)}>
									<svg class="mission-more-chev" class:open={formLinksOpen} width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true"><path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" fill="none" stroke-linecap="round" stroke-linejoin="round"/></svg>
									Link locations{selectedAnnotationIds.length > 0 ? ` (${selectedAnnotationIds.length})` : ''}
								</button>
							{/if}
						</div>
						<div class="mission-assign-field" id="mf-stations" hidden={!formStationsOpen}>
							{#if formStationsOpen}
							{#if newMissionAssigneeIds.length > 0}
								<div class="mission-operators">
									{#each newMissionAssigneeIds as ciId (ciId)}
										{@const pickedCi = $activeCheckIns.find((c) => c.id === ciId)}
										{#if pickedCi}
											<MissionOpChip
												callsign={pickedCi.callsign}
												tacticalCall={pickedCi.tacticalCall}
												leadTactical={$rideMode}
												status={pickedCi.status}
												removable
												onRemove={() => toggleMissionAssignee(pickedCi.id)}
											/>
										{/if}
									{/each}
								</div>
							{/if}
							{#if assigningMission}
								<!-- A mission's own picker is open below: one station picker
								     on screen at a time (M18). -->
								<p class="form-picker-held">
									<span>Picking stations for {assigningMission.title}.</span>
									<button type="button" class="btn-mini" onclick={pickForNewMission}>Pick for this mission</button>
								</p>
							{:else}
								<OperatorPicker
									candidates={$activeCheckIns}
									selectedIds={newMissionAssigneeIds}
									ariaLabel="Assign stations to this mission"
									leadTactical={$rideMode}
									now={$ageClock}
									warningIds={$weatherCheckInIds}
									missionCounts={pickerMissionCounts}
									sagLegs={pickerSagLegs}
									emptyLabel="No stations checked in"
									onSelect={(ci) => toggleMissionAssignee(ci.id)}
								/>
							{/if}
							{/if}
						</div>
						<div class="annotation-link-section" id="mf-links" hidden={!formLinksOpen}>
							{#if formLinksOpen}
								<div class="annotation-chips-wrap" role="group" aria-label="Locations to link">
									{#each linkableAnnotations as ann}
										{@const cat = ann.category || 'general'}
										{@const selected = selectedAnnotationIds.includes(ann.id)}
										<button
											type="button"
											class="annotation-chip"
											class:selected
											aria-pressed={selected}
											onclick={() => toggleAnnotationSelector(ann.id)}
										>
											<svg width="10" height="10" viewBox="0 0 16 16" fill="none" aria-hidden="true">
												<path d={categoryMeta[cat].icon} stroke="currentColor" stroke-width="1.2" fill="none" stroke-linecap="round" stroke-linejoin="round"/>
											</svg>
											{ann.label}
										</button>
									{/each}
								</div>
							{/if}
						</div>

						{#if formError}
							<div class="form-error" id="mission-form-error" role="alert">{formError}</div>
						{/if}

						<div class="sr-live" aria-live="polite">{srMessage}</div>

						<div class="form-actions" class:submitting={missionSubmitting}>
							<button type="button" class="bar-btn" disabled={missionSubmitting} onclick={cancelMissionForm}>Cancel</button>
							<button type="button" class="bar-btn bar-btn--primary" onclick={handleCreateMission} disabled={missionSubmitting || !newMissionTitle.trim()} aria-busy={missionSubmitting}>{missionSubmitting ? 'Creating…' : 'Create mission'}</button>
						</div>
					</div>
				{/if}

				{#if $rideMode}
					<!-- Ride nets (review M26, owner Q6): two job lists, one rule.
					     A pickup logged here would get no seats, bibs or legs. Drawn
					     after the More form so the form stays attached to the bar that
					     opened it; Observers get the rule without the link. -->
					<p class="mission-ride-hint">
						<span>Rider pickups go in SAG.<span class="mission-ride-rest">{' '}Missions are for everything else.</span></span>
						{#if $canOperate}
							<button type="button" class="mission-ride-link" bind:this={rideLinkEl} onclick={newSagFromMissions}>New SAG request<span aria-hidden="true">›</span></button>
						{/if}
					</p>
				{/if}

				<!-- Mission list: one MissionCard per mission (review §3.2-§3.4), one
				     expanded at a time (missionOpen), in sections by what the mission
				     needs (M1) with sticky headers and counts, the roster's markup. -->
				{#snippet missionRow(m: NetMission)}
					{@const stations = operatorsForMission(m.id)}
					{@const links = annotationsForMission(m.id)}
					<MissionCard
						{m}
						now={$ageClock}
						{stations}
						{links}
						linkable={missionOpen?.id === m.id && missionOpen.section === 'link' ? linkableAnnotations : NO_ANNOTATIONS}
						candidates={missionOpen?.id === m.id && missionOpen.section === 'assign' ? $activeCheckIns : NO_CHECKINS}
						pickerHeld={pickerHeld?.missionId === m.id ? pickerHeld.held : undefined}
						pickerFocusId={pickerFocus?.missionId === m.id ? pickerFocus.checkInId : undefined}
						missionCounts={pickerMissionCounts}
						sagLegs={pickerSagLegs}
						warningIds={$weatherCheckInIds}
						busyIds={rosterBusy}
						notes={$notesByMission.get(m.id) ?? NO_NOTES}
						workedBy={isMissionClosed(m.status) ? workedByLine(m.workedBy, $checkIns, $rideMode) : ''}
						leadTactical={$rideMode}
						canOperate={$canOperate}
						canShowOnMap={missionHasMapTarget(m, stations, links)}
						busy={rosterBusy.has(missionKey(m.id))}
						highlighted={recentlyChangedMissionId === m.id}
						section={missionOpen?.id === m.id ? missionOpen.section : null}
						actions={missionCardActions(m)}
						noteComposer={missionNoteComposer}
						editPlaces={missionOpen?.id === m.id && missionOpen.section === 'edit' ? editPlaces : NO_PLACES}
						resolvePlace={resolveMissionPlace}
					/>
				{/snippet}
				<div class="mission-list" class:mission-list--no-cmd={!$canOperate}>
					{#if $missions.length === 0}
						<p class="empty">{$canOperate ? 'No missions. Type a title above to create one.' : 'No missions.'}</p>
					{:else if openMissionCount === 0}
						<p class="empty">No open missions.</p>
					{/if}
					{#each missionGroupsView as g (g.id)}
						{@const open = isMissionGroupOpen(g.id)}
						{@const tone = g.id === 'needs' ? missionSectionTone(g.rows, missionStationCount, $ageClock) : 'neutral'}
						{@const noun = g.count === 1 ? 'mission' : 'missions'}
						<section class="mission-group mg-{g.id}" aria-labelledby="mg-h-{g.id}">
							<h3 class="rg-head" id="mg-h-{g.id}">
								{#if g.collapsible}
									<button
										class="rg-toggle"
										aria-expanded={open}
										aria-controls="mg-rows-{g.id}"
										aria-label="{g.label}, {g.count} {noun}. {open ? 'Hide' : 'Show'}"
										onclick={() => setMissionGroupOpen(g.id, !open)}
									>
										<svg class="rg-chevron" class:open width="12" height="12" viewBox="0 0 12 12" fill="none" aria-hidden="true"><path d="M4.5 2.5L8 6l-3.5 3.5" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
										<span class="rg-label">{g.label}</span>
										<span class="rg-count">{g.count}</span>
									</button>
								{:else}
									<span class="rg-label">{g.label}</span>
									<span class="rg-count rg-count--{tone}">{g.count}<span class="sr-only"> {noun}</span></span>
								{/if}
							</h3>
							<!-- Always rendered so the toggle's aria-controls resolves; rows mount only when open. -->
							<div class="mg-rows" id="mg-rows-{g.id}" hidden={!open}>
								{#if open}
									{#each g.rows as m (m.id)}
										{@render missionRow(m)}
									{/each}
								{/if}
							</div>
						</section>
					{/each}
				</div>

			{:else if currentTab === 'locations'}
				{#if $activeNet}
					<LocationManager
						net={$activeNet}
						onFlyTo={(lat, lon) => onFlyTo?.(lat, lon)}
						onPlaceOnMap={onPlaceAnnotation}
						mapClickedCoords={annotationMapCoords}
						{onMapCoordsConsumed}
						{focusedAnnotationId}
						{onFocusConsumed}
					/>
				{:else}
					<p class="empty">Open a net to manage locations.</p>
				{/if}

			{:else if currentTab === 'timeline'}
				<!-- Net-wide note composer -->
				{#if showNetWideComposer}
					<div class="note-composer note-composer-top">
						<div class="note-cat-row" role="group" aria-label="Note category">
							{#each Object.keys(noteCategoryMeta) as key (key)}
								<button
									class="note-cat-chip"
									class:active={noteCategory === key}
									aria-pressed={noteCategory === key}
									onclick={() => { noteCategory = key as NoteCategory; }}
								>{noteCategoryName(key)}</button>
							{/each}
						</div>
						<textarea
							class="note-textarea"
							aria-label="Note text"
							bind:value={noteContent}
							placeholder="Net-wide note..."
							rows="2"
							onkeydown={(e) => { if (e.key === 'Escape') closeNoteComposer(); }}
						></textarea>
						<div class="note-sev-row">
							<span class="note-sev-label" id="note-sev-label-net">Severity</span>
							<div class="note-sev-options" role="group" aria-labelledby="note-sev-label-net">
								{#each Object.entries(severityMeta) as [key, meta]}
									<button
										class="note-sev-opt"
										class:active={noteSeverity === key}
										aria-pressed={noteSeverity === key}
										style="--sev-color: {cssVar(noteSeverityTextVar(key))}"
										onclick={() => { noteSeverity = key as NoteSeverity; }}
									><span class="note-sev-dot" aria-hidden="true"></span>{meta.label}</button>
								{/each}
							</div>
							<button class="note-save-btn" onclick={handleAddNote} disabled={!noteContent.trim() || noteSaving}>{noteSaving ? 'Saving…' : 'Save'}</button>
						</div>
					</div>
				{/if}

				<!-- Timeline filters -->
				<!-- One filter row, as on the roster: chips scroll sideways, search stays put. -->
				<div class="timeline-filters filter-row">
					<div class="filter-scroll" role="group" aria-label="Show events">
						{#each timelineFilters as [value, label]}
							<button
								class="cat-chip"
								class:active={timelineFilter === value}
								aria-pressed={timelineFilter === value}
								onclick={() => (timelineFilter = value)}
							>{label}</button>
						{/each}
					</div>
					<input
						type="text"
						class="timeline-search"
						bind:value={timelineCallsignFilter}
						aria-label="Filter events by callsign"
						placeholder="Callsign…"
						autocapitalize="characters"
						spellcheck="false"
					/>
				</div>

				<!-- Timeline feed -->
				<div class="timeline-feed">
					{#each filteredTimeline as evt (evt.id)}
						{@const noteCat = evt.type === 'note' ? parseNoteCategory(evt.summary) : null}
						{#if evt.type === 'note' && noteCat}
							<div class="timeline-entry timeline-note">
								<span class="tl-icon"><RosterIcon name={timelineIcon(evt.type, evt.summary)} size={14} /></span>
								<div class="tl-content">
									<div class="tl-note-header">
										<span class="note-tag">{noteCategoryName(noteCat)}</span>
									</div>
									<span class="tl-summary">{evt.summary.replace(/^\[\w+\]\s*/, '')}</span>
									<span class="tl-time">{timeAgo(evt.createdAt)}</span>
								</div>
							</div>
						{:else}
							<div class="timeline-entry">
								<span class="tl-icon"><RosterIcon name={timelineIcon(evt.type, evt.summary)} size={14} /></span>
								<div class="tl-content">
									<span class="tl-summary">{timelineSummary(evt.type, evt.summary)}</span>
									<span class="tl-time">{timeAgo(evt.createdAt)}</span>
								</div>
							</div>
						{/if}
					{/each}
					{#if filteredTimeline.length === 0}
						<p class="empty">No timeline events yet.</p>
					{/if}
				</div>
			{/if}
		</div>
	{/if}

	<!-- Close-net dialog. Inline by design: no new component file in this package.
	     Structure and geometry mirror BatchRemoveDialog. -->
	{#if showCloseDialog && $activeNet}
		<!-- A real <dialog> opened with showModal(): the UA supplies inertness,
		     the focus trap and Escape. data-blocks-escape keeps SidePanel's own
		     window-level Escape from closing the panel behind the dialog — a
		     native modal is implicitly aria-modal, so the attribute SidePanel
		     looks for first is not present. The dim is on ::backdrop, and the
		     dialog box itself is the only element, so a press that lands on the
		     dialog and nothing inside it is a backdrop press. -->
		<dialog
			class="cn-dialog"
			bind:this={closeDialogEl}
			use:modalDialog
			role="alertdialog"
			data-blocks-escape="true"
			aria-labelledby="close-net-title"
			aria-describedby="close-net-stakes"
			oncancel={(e) => { e.preventDefault(); if (!closePending) finishCloseDialog(false); }}
			onmousedown={(e) => { if (e.target === e.currentTarget && !closePending) finishCloseDialog(false); }}
		>
			<div class="cn-grab" aria-hidden="true"></div>

			<div class="cn-header">
				<span class="cn-title" id="close-net-title">End net</span>
				<button class="cn-x" onclick={() => finishCloseDialog(false)} disabled={closePending} aria-label="Close"><RosterIcon name="close" size={16} /></button>
			</div>

			<div class="cn-body">
				<div class="cn-identity">
					<span class="cn-name">{$activeNet.name}</span>
					<span class="cn-sub">Open {elapsed || '—'} · NCS {$activeNet.ncsCallsign}</span>
				</div>

				<ul class="cn-stakes" id="close-net-stakes">
					{#if $netMetrics.totalIn > 0}
						<li class="cn-row">
							<span class="cn-icon" aria-hidden="true">!</span>
							<span>{$netMetrics.totalIn} operator{$netMetrics.totalIn === 1 ? ' is' : 's are'} still checked in. They will be checked out and the roster closes.</span>
						</li>
					{/if}
					{#if openMissionCount > 0}
						<li class="cn-row">
							<span class="cn-icon" aria-hidden="true">!</span>
							<span>{openMissionCount} mission{openMissionCount === 1 ? ' is' : 's are'} still open. They are recorded incomplete in the log.</span>
						</li>
					{/if}
					{#if openLocationCount > 0}
						<li class="cn-row">
							<span class="cn-icon" aria-hidden="true">!</span>
							<span>{openLocationCount} net location{openLocationCount === 1 ? '' : 's'} will be marked resolved or closed. This cannot be undone.</span>
						</li>
					{/if}
					<li class="cn-row">
						<span class="cn-icon" aria-hidden="true">▤</span>
						<span>The roster, the timeline and the ICS-309 log are kept. You can still export them after the net ends.</span>
					</li>
				</ul>

				<p class="cn-footnote">There is no “reopen net” in the app. Ending a net is final.</p>

				{#if closeError}<div class="cn-error" role="alert">{closeError}</div>{/if}
			</div>

			<div class="cn-footer">
				<button class="cn-btn" bind:this={closeCancelEl} onclick={() => finishCloseDialog(false)} disabled={closePending}>Keep net open</button>
				<button class="cn-btn cn-btn-danger" onclick={confirmCloseNet} disabled={closePending} aria-busy={closePending}>
					{closePending ? 'Ending…' : `End “${$activeNet.name}”`}
				</button>
			</div>
		</dialog>
	{/if}

	<!-- Start-a-new-roll-call confirm (review F8): a new roll call closes the
	     open one and records its unanswered stations as missed. Same native
	     modal pattern as the close-net dialog. -->
	{#if showRollCallDialog && $activeNet}
		<dialog
			class="cn-dialog"
			bind:this={rollCallDialogEl}
			use:modalDialog
			role="alertdialog"
			data-blocks-escape="true"
			aria-labelledby="rc-dialog-title"
			aria-describedby="rc-dialog-body"
			oncancel={(e) => { e.preventDefault(); cancelRollCallDialog(); }}
			onmousedown={(e) => { if (e.target === e.currentTarget) cancelRollCallDialog(); }}
		>
			<div class="cn-grab" aria-hidden="true"></div>
			<div class="cn-header">
				<span class="cn-title" id="rc-dialog-title">Start a new roll call?</span>
				<button class="cn-x" onclick={cancelRollCallDialog} disabled={rollCallPending} aria-label="Close"><RosterIcon name="close" size={16} /></button>
			</div>
			<div class="cn-body">
				<p class="rc-dialog-body" id="rc-dialog-body">
					{rollCallNow ? rollCallRestartPrompt(rollCallNow) : 'A roll call is still open. Starting a new one closes it.'}
				</p>
				{#if rollCallError}<div class="cn-error" role="alert">{rollCallError}</div>{/if}
			</div>
			<div class="cn-footer">
				<button class="cn-btn" bind:this={rollCallCancelEl} onclick={cancelRollCallDialog} disabled={rollCallPending}>Keep this roll call</button>
				<button class="cn-btn cn-btn-strong" onclick={() => startRollCall(true)} disabled={rollCallPending} aria-busy={rollCallPending}>
					{rollCallPending ? 'Starting…' : 'Start new roll call'}
				</button>
			</div>
		</dialog>
	{/if}
</div>

<style>
	.net-panel {
		display: flex;
		flex-direction: column;
		height: 100%;
		overflow-x: hidden;
		/* what3words display font — used by the location chip, the reverse
		   line, and the mission card's ///words. Promote to app.css if a
		   second component ever needs it. */
		--w3w-mono: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
	}

	.panel-header {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		padding: var(--space-sm) var(--space-md);
		border-bottom: 1px solid var(--color-primary);
		flex-shrink: 0;
	}

	.header-info {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	/* Wraps: chips that don't fit beside the net name move to the next line
	   instead of squeezing the name (the most important thing here). */
	.header-title-row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs) var(--space-sm);
	}

	.title {
		flex: 0 0 auto;
		max-width: 100%;
		font-weight: 600;
		font-size: 0.95rem;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	/* The status chip owns the net's lifecycle: state, how long it has been in
	   that state, and the menu that changes it. */
	.net-state-chip {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		min-height: 34px;
		padding: 0 var(--space-sm);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-full);
		font-family: inherit;
		font-size: 0.7rem;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text);
		cursor: pointer;
	}

	.net-state-chip.state-open { border-color: #22c55e; }

	.net-profile-chip {
		display: inline-flex;
		align-items: center;
		flex-shrink: 0;
		min-height: 24px;
		padding: 0 var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-full);
		font-size: var(--roster-t-tag);
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: var(--roster-tag-tracking);
		color: var(--color-text-muted);
	}
	.net-state-chip.state-open .chip-state { color: #22c55e; }
	.net-state-chip.state-closed .chip-state { color: var(--color-text-muted); }

	.chip-elapsed {
		font-family: monospace;
		font-weight: 600;
		text-transform: none;
		letter-spacing: 0;
		color: var(--color-text-muted);
	}

	.chip-caret {
		flex-shrink: 0;
		color: var(--color-text-muted);
	}

	.wx-header-chip {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		flex-shrink: 0;
		height: 24px;
		padding: 0 8px;
		background: var(--color-wx-warning-soft);
		border: 1px solid var(--color-wx-warning);
		border-radius: var(--radius-full);
		font-size: 0.7rem;
		font-weight: 700;
		color: var(--color-wx-warning-text);
		cursor: pointer;
	}

	.wx-header-ttl {
		font-variant-numeric: tabular-nums;
		opacity: 0.85;
	}

	.frequency {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.mission-brief {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		font-style: italic;
		max-width: 200px;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.header-actions {
		display: flex;
		gap: var(--space-sm);
		flex-shrink: 0;
		flex-wrap: wrap;
		justify-content: flex-end;
		align-items: center;
	}

	.action-btn {
		display: flex;
		align-items: center;
		justify-content: center;
		min-width: 44px;
		height: 44px;
		background: none;
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		transition: all var(--duration-fast);
	}

	.action-btn:hover {
		background: var(--color-raised-strong);
		color: var(--color-text);
	}

	/* The two frequent actions carry visible text: `title` is not a label on a
	   hoverless tablet. */
	.action-btn.labelled {
		width: auto;
		padding: 0 var(--space-sm);
		gap: var(--space-xs);
		color: var(--color-text);
	}

	.action-text {
		font-size: 0.8rem;
		font-weight: 600;
	}

	/* Popovers — one pattern, instantiated twice. position: fixed is required:
	   .sheet-content is overflow-y:auto and .side-panel is overflow:hidden. */
	.pop-menu {
		position: fixed;
		/* The UA stylesheet gives every [popover] inset:0 + margin:auto, which
		   would fight the anchored top/left set inline. */
		inset: auto;
		margin: 0;
		z-index: var(--z-overlay);
		min-width: 240px;
		max-width: min(280px, calc(100vw - 16px));
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
		box-shadow: var(--shadow-lg);
		padding: var(--space-xs);
		display: flex;
		flex-direction: column;
	}

	.pop-meta {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: var(--space-xs) var(--space-sm) var(--space-sm);
	}

	.pop-name {
		font-size: 0.85rem;
		font-weight: 600;
	}

	.pop-sub {
		font-size: 0.7rem;
		color: var(--color-text-muted);
	}

	/* Frequency, profile, brief (netHeader.ts): label column + value. */
	.pop-facts {
		display: grid;
		grid-template-columns: auto 1fr;
		gap: var(--space-2xs) var(--space-sm);
		margin: var(--space-xs) 0 0;
		font-size: 0.75rem;
	}

	.pop-fact {
		display: contents;
	}

	.pop-fact dt {
		color: var(--color-text-muted);
	}

	.pop-fact dd {
		margin: 0;
		color: var(--color-text);
		overflow-wrap: anywhere;
	}

	.pop-fact--brief dd {
		font-style: italic;
	}

	.pop-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: 100%;
		min-height: 44px;
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-family: inherit;
		font-size: 0.85rem;
		text-align: left;
		text-decoration: none;
		cursor: pointer;
	}

	.pop-row:hover,
	.pop-row:focus-visible {
		background: var(--color-primary);
	}

	.pop-row.ops-view-set { color: #22c55e; }

	.pop-row-danger { color: var(--color-error-text); }

	.pop-row-danger:hover,
	.pop-row-danger:focus-visible {
		background: rgba(231, 76, 60, 0.16);
	}

	.pop-hint {
		margin-left: auto;
		color: var(--color-text-muted);
	}

	/* Close-net dialog — same geometry as BatchRemoveDialog */
	.cn-dialog::backdrop {
		background: rgba(0, 0, 0, 0.6);
	}

	.cn-dialog {
		/* Reset the UA <dialog> box: 1em padding, a solid border and the
		   max-width/max-height that would otherwise fight the sizes below.
		   Centring is the UA's own inset:0 + margin:auto, left in place. */
		padding: 0;
		max-width: none;
		width: min(440px, 92vw);
		max-height: min(80vh, 620px);
		color: var(--color-text);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow-lg);
		overflow: hidden;
	}

	/* Qualified with [open]: an author `display` would beat the UA's
	   `dialog:not([open]) { display: none }` and render a closed dialog. */
	.cn-dialog[open] {
		display: flex;
		flex-direction: column;
	}

	.cn-grab {
		display: none;
	}

	.cn-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: var(--space-md);
		border-bottom: 1px solid rgba(255, 255, 255, 0.06);
		flex-shrink: 0;
	}

	.cn-title {
		font-weight: 600;
		font-size: 0.9rem;
	}

	/* Icon-only close (the panel's SVG close glyph), square, 32 px; 44 px
	   under pointer: coarse. */
	.cn-x {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		flex-shrink: 0;
		width: var(--control-h);
		height: var(--control-h);
		padding: 0;
		background: none;
		border: none;
		color: var(--color-text-muted);
		cursor: pointer;
		border-radius: var(--radius-sm);
	}

	@media (pointer: coarse) {
		.cn-x {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}
	}

	.cn-x:hover:not(:disabled) {
		color: var(--color-text);
	}

	.cn-body {
		flex: 1;
		overflow-y: auto;
		padding: var(--space-md);
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.cn-identity {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.cn-name {
		font-size: 0.95rem;
		font-weight: 600;
	}

	.cn-sub {
		font-size: 0.7rem;
		color: var(--color-text-muted);
	}

	.cn-stakes {
		list-style: none;
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		margin: 0;
		padding: 0;
	}

	.cn-row {
		display: flex;
		gap: var(--space-sm);
		font-size: 0.8rem;
		line-height: 1.4;
	}

	.cn-icon {
		flex-shrink: 0;
		width: 18px;
		text-align: center;
		color: var(--color-error-text);
		font-weight: 700;
	}

	.cn-footnote {
		font-size: 0.6875rem;
		color: var(--color-text-muted);
		margin: 0;
	}

	.cn-error {
		font-size: 0.75rem;
		line-height: 1.4;
		color: var(--color-error-text);
		padding: var(--space-sm);
		background: rgba(231, 76, 60, 0.1);
		border-radius: var(--radius-sm);
	}

	.cn-footer {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-sm);
		padding: var(--space-md);
		border-top: 1px solid rgba(255, 255, 255, 0.06);
		flex-shrink: 0;
	}

	.cn-btn {
		padding: 8px 14px;
		min-height: 44px;
		font-size: 0.8125rem;
		font-family: inherit;
		background: transparent;
		border: 1px solid rgba(255, 255, 255, 0.12);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		transition: border-color var(--duration-fast), color var(--duration-fast), background var(--duration-fast);
	}

	.cn-btn:hover:not(:disabled) {
		border-color: rgba(255, 255, 255, 0.25);
		color: var(--color-text);
	}

	.cn-btn:disabled {
		opacity: 0.45;
		cursor: not-allowed;
	}

	.cn-btn-danger {
		background: var(--color-error);
		border-color: var(--color-error);
		color: #fff;
		font-weight: 600;
	}

	.cn-btn-danger:hover:not(:disabled) {
		background: color-mix(in srgb, var(--color-error) 85%, black);
		border-color: color-mix(in srgb, var(--color-error) 85%, black);
		color: #fff;
	}

	/* Roll-call confirm: the default outline, in full-strength text. Not the
	   accent fill (review §3.5 keeps that for submit/Save) and not red. */
	.cn-btn-strong {
		color: var(--color-text);
		border-color: rgba(255, 255, 255, 0.25);
		font-weight: 600;
	}

	.rc-dialog-body {
		margin: 0;
		font-size: var(--roster-t-body);
		line-height: 1.5;
	}

	/* ---- Roll call (review F8) ------------------------------------------- */
	/* Header button: the open roll call's answered count, amber. */
	.rc-btn {
		position: relative;
	}

	.rc-badge {
		font-size: var(--roster-t-meta);
		font-weight: 700;
		font-variant-numeric: tabular-nums;
		color: var(--color-warning);
	}

	.rc-btn--open {
		border-color: var(--color-warning);
	}

	/* Progress line above the roster: amber, one line, with a thin meter. */
	.rc-line {
		position: relative;
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-height: var(--control-h-coarse);
		padding: var(--space-xs) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
		background: color-mix(in srgb, var(--color-warning) 8%, transparent);
		color: var(--color-warning);
	}

	.rc-glyph {
		flex-shrink: 0;
	}

	.rc-text {
		flex: 1;
		min-width: 0;
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		column-gap: var(--space-sm);
	}

	.rc-count {
		font-size: var(--roster-t-body);
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.rc-meta {
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
		font-variant-numeric: tabular-nums;
	}

	.rc-close {
		flex-shrink: 0;
		height: var(--control-h);
		padding: 0 var(--space-sm);
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		font-weight: 600;
		white-space: nowrap;
		cursor: pointer;
	}

	.rc-close:hover:not([aria-disabled='true']) {
		background: var(--color-raised-strong);
	}

	.rc-close[aria-disabled='true'] {
		opacity: 0.55;
		cursor: progress;
	}

	.rc-close:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	.rc-meter {
		position: absolute;
		left: 0;
		right: 0;
		bottom: -1px;
		height: 2px;
		background: transparent;
	}

	.rc-meter-fill {
		display: block;
		height: 100%;
		background: var(--color-warning);
		transition: width var(--duration-fast);
	}

	@media (pointer: coarse) {
		.rc-close {
			height: var(--control-h-coarse);
		}
	}

	/* After-action card: "Duration 3m · 0 check-ins" makes an accidental end
	   self-evident, where the panel used to just silently empty. */
	.summary-card {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		margin: var(--space-md);
		padding: var(--space-md);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-md);
	}

	.summary-kicker {
		font-size: var(--roster-t-tag);
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: var(--roster-tag-tracking);
		color: var(--color-text-muted);
	}

	.summary-name {
		font-size: 1rem;
		font-weight: 600;
	}

	.summary-grid {
		display: flex;
		gap: var(--space-lg);
	}

	.summary-stat {
		display: flex;
		flex-direction: column;
	}

	.summary-value {
		font-size: 1.1rem;
		font-weight: 700;
	}

	.summary-label {
		font-size: var(--roster-t-tag);
		text-transform: uppercase;
		letter-spacing: var(--roster-tag-tracking);
		color: var(--color-text-muted);
	}

	.summary-actions {
		display: flex;
		gap: var(--space-sm);
		flex-wrap: wrap;
	}

	/* Tabs — one row, never wraps. Tabs share the width when it fits and
	   scroll horizontally when the panel is narrower. */
	.tabs {
		display: flex;
		align-items: stretch;
		gap: 0;
		padding: 0;
		border-bottom: 1px solid var(--color-primary);
		flex-shrink: 0;
		overflow-x: auto;
		overflow-y: hidden;
		scrollbar-width: none;
		-webkit-overflow-scrolling: touch;
		scroll-snap-type: x proximity;
	}
	.tabs::-webkit-scrollbar { display: none; }

	.tab {
		flex: 1 0 auto;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-xs);
		min-height: 44px;
		/* Tight padding and the meta size, so the seven ride tabs (SAG and
		   Course added) fit a 480 px panel without scrolling. */
		padding: 0 var(--space-xs);
		background: none;
		border: none;
		border-bottom: 2px solid transparent;
		color: var(--color-text-muted);
		font-size: var(--roster-t-meta);
		font-weight: 500;
		letter-spacing: 0.01em;
		white-space: nowrap;
		scroll-snap-align: start;
		cursor: pointer;
		transition: color var(--duration-fast), border-color var(--duration-fast);
	}

	.tab:hover { color: var(--color-text); }
	.tab:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: -2px;
		border-radius: var(--radius-sm);
	}
	/* Selected is the neutral treatment (review §3.5): raised fill and a
	   --color-text rule. Accent is only for the primary button and focus. */
	.tab.active {
		color: var(--color-text);
		background: var(--color-raised-strong);
		border-bottom-color: var(--color-text);
		border-radius: var(--radius-sm) var(--radius-sm) 0 0;
	}

	.tab-count {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		min-width: 18px;
		height: 18px;
		padding: 0 var(--space-xs);
		border-radius: var(--radius-full);
		background: var(--color-primary);
		color: var(--color-text-muted);
		font-size: var(--roster-t-tag);
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		line-height: 1;
		transition: background var(--duration-fast), color var(--duration-fast);
	}
	/* Only alert counts are red; the active tab's count stays neutral (§3.1). */
	.tab.active .tab-count {
		background: var(--color-raised-strong);
		color: var(--color-text);
	}

	.tab-count-alert,
	.tab.active .tab-count-alert {
		background: var(--color-error);
		/* Black on the red fill: 5.50:1 (white was 3.82:1). */
		color: var(--color-on-status);
		animation: tab-alert-pulse 2s ease-in-out infinite;
	}
	/* A late (amber) count: steady, no pulse; red stays for emergencies. */
	.tab-count-caution,
	.tab.active .tab-count-caution {
		background: var(--color-warning);
		/* Black on the amber fill: 9.78:1. */
		color: var(--color-on-warning);
	}
	@keyframes tab-alert-pulse {
		0%, 100% { box-shadow: 0 0 0 0 rgba(231, 76, 60, 0.55); }
		50% { box-shadow: 0 0 0 4px rgba(231, 76, 60, 0); }
	}
	@media (prefers-reduced-motion: reduce) {
		.tab-count-alert { animation: none; }
	}
	/* Phone widths: tighten so all five tabs fit without scrolling. */
	@media (max-width: 480px) {
		.tab { gap: var(--space-2xs); }
	}

	.tab-content {
		flex: 1;
		overflow-y: auto;
		overflow-x: hidden;
		/* The sticky roster command bar: control, padding, hairline. The
		   control follows the button rule: 32 px, 44 px under pointer: coarse. */
		--roster-control-height: var(--control-h);
		--roster-cmd-height: calc(var(--roster-control-height) + 2 * var(--space-xs) + 1px);
	}

	@media (pointer: coarse) {
		.tab-content {
			--roster-control-height: var(--control-h-coarse);
		}
	}

	/* Metrics bar */
	.metrics-bar {
		display: flex;
		align-items: center;
		gap: 2px;
		padding: 6px var(--space-md);
		border-bottom: 1px solid var(--color-primary);
		background: color-mix(in srgb, var(--color-primary) 30%, transparent);
		flex-shrink: 0;
		flex-wrap: wrap;
	}

	.metric {
		display: flex;
		flex-direction: column;
		align-items: center;
		padding: 4px 10px;
		background: none;
		border: 1px solid transparent;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		transition: all var(--duration-fast);
		min-width: 44px;
		line-height: 1;
	}

	.metric:hover {
		background: var(--color-raised-strong);
		border-color: var(--color-primary);
		color: var(--color-text);
	}

	.metric.active {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
		color: var(--color-text);
	}

	.metric-value {
		font-family: monospace;
		font-size: 1.1rem;
		font-weight: 700;
		line-height: 1.2;
	}

	.metric-label {
		font-size: 0.6875rem;
		letter-spacing: 0.02em;
		color: var(--color-text-muted);
		white-space: nowrap;
	}

	.metric:hover .metric-label,
	.metric.active .metric-label {
		color: var(--color-text);
	}

	.metric-sub {
		font-weight: 400;
	}

	.metric-available .metric-value { color: var(--status-available-text); }
	.metric-tasked .metric-value { color: var(--status-working-text); }
	/* Attention: red only when the list holds Missing, emergency traffic or an
	   overdue station (rosterOrder.ts attentionTone); amber otherwise. */
	.metric-tone-neutral .metric-value { color: var(--color-text-muted); }
	.metric-tone-caution .metric-value { color: var(--color-warning); }
	.metric-tone-alert .metric-value { color: var(--status-missing-text); }
	.metric-tone-alert:not(.active) {
		animation: pulse-alert 2s ease-in-out infinite;
	}
	.metric-stale .metric-value { color: var(--color-warning); }
	.metric-missions .metric-value { color: var(--color-text); }

	.metric-divider {
		width: 1px;
		height: 28px;
		background: var(--color-primary);
		margin: 0 4px;
		flex-shrink: 0;
	}

	@keyframes pulse-alert {
		0%, 100% { background: transparent; }
		50% { background: var(--status-missing-soft); }
	}

	/* Command bar (review §3.1 A): sticky at the top of the tab's scroll area,
	   44 px controls, so it never scrolls away while everything else can. */
	.quick-add {
		position: sticky;
		top: 0;
		z-index: var(--z-roster-sticky);
		padding: var(--space-xs) var(--space-md);
		background: var(--color-bg);
		border-bottom: 1px solid var(--color-hairline);
	}

	.quick-add-wrap {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
	}

	.quick-add-input {
		flex: 1;
		height: var(--roster-control-height);
		box-sizing: border-box;
		background: var(--color-surface);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-family: monospace;
		font-size: 1rem;
		padding: 0 var(--space-sm);
		text-transform: uppercase;
		min-width: 0;
	}

	.quick-add-input:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: -1px;
		border-color: transparent;
	}

	/* Sentence-case sans placeholder: it fits the 480 px panel unclipped. */
	.quick-add-input::placeholder {
		text-transform: none;
		font-family: var(--font-sans);
		font-size: 0.875rem;
		color: var(--color-text-muted);
		opacity: 1;
	}

	/* What Enter will do, plus the next-step hint: a thin line under the
	   input, shown only while typing. Neutral: the word names the mode. */
	.cmd-status {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		min-width: 0;
		margin-top: var(--space-xs);
		font-size: 0.75rem;
		line-height: 1.4;
	}

	.cmd-mode-badge {
		flex-shrink: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		padding: 0 var(--space-xs);
		font-weight: 600;
		background: var(--color-raised-strong);
		border: 1px solid var(--color-control-border);
		color: var(--color-text);
		border-radius: var(--radius-sm);
		white-space: nowrap;
		animation: cmd-badge-in 150ms ease-out;
	}

	.cmd-hint {
		flex-shrink: 2;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--color-text-muted);
	}

	@keyframes cmd-badge-in {
		from { opacity: 0; transform: scale(0.9); }
		to { opacity: 1; transform: scale(1); }
	}

	.quick-add-btn {
		width: var(--roster-control-height);
		height: var(--roster-control-height);
		background: var(--color-accent-strong);
		border: none;
		border-radius: var(--radius-sm);
		color: var(--color-on-accent);
		cursor: pointer;
		flex-shrink: 0;
		display: flex;
		align-items: center;
		justify-content: center;
	}

	.quick-add-btn:hover:not(:disabled) {
		background: var(--color-accent-strong-hover);
	}

	.quick-add-btn:disabled {
		opacity: 0.55;
		cursor: default;
	}

	.quick-add-help {
		width: var(--roster-control-height);
		height: var(--roster-control-height);
		flex-shrink: 0;
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 1rem;
		font-weight: 700;
		cursor: pointer;
	}

	.quick-add-help:hover {
		background: var(--color-raised-strong);
	}

	.search-dropdown {
		position: absolute;
		left: var(--space-md);
		right: var(--space-md);
		top: calc(100% - 1px);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: 0 0 var(--radius-sm) var(--radius-sm);
		z-index: 10;
		max-height: 280px;
		overflow-y: auto;
	}

	.search-item {
		display: flex;
		flex-direction: column;
		gap: 2px;
		width: 100%;
		padding: 8px 12px;
		background: none;
		border: none;
		border-bottom: 1px solid var(--color-primary);
		color: var(--color-text);
		text-align: left;
		cursor: pointer;
		min-height: 36px;
		transition: background 80ms;
	}

	.search-item:hover,
	.search-item-active {
		background: var(--color-primary);
	}

	.search-item:last-child { border-bottom: none; }

	.search-call {
		font-family: monospace;
		font-weight: 600;
		font-size: 0.85rem;
	}

	.search-comment {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	/* Roster. A size container, so a row moves its actions to their own line
	   when the panel is phone-narrow (RosterCard @container roster). */
	.roster {
		padding: 0;
		container: roster / inline-size;
	}

	/* Observers have no sticky command bar: headers stick at the top. */
	.roster--no-cmd {
		--roster-cmd-height: 0px;
	}

	.rg-head {
		position: sticky;
		top: var(--roster-cmd-height);
		z-index: calc(var(--z-roster-sticky) - 1);
		box-sizing: border-box;
		height: var(--roster-group-height);
		margin: 0;
		padding: 0 var(--space-md);
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		background: var(--color-bg);
		border-bottom: 1px solid var(--color-hairline);
		font-size: var(--roster-t-tag);
		font-weight: 700;
		letter-spacing: var(--roster-tag-tracking);
		text-transform: uppercase;
		color: var(--color-text-muted);
	}

	.rg-count {
		min-width: 1.5em;
		padding: 0 var(--space-xs);
		border-radius: var(--radius-full);
		background: var(--color-raised-strong);
		color: var(--color-text);
		font-variant-numeric: tabular-nums;
		text-align: center;
		letter-spacing: 0;
		line-height: 1.6;
	}
	.rg-count--alert { color: var(--color-error-text); }
	.sr-only {
		position: absolute;
		width: 1px;
		height: 1px;
		padding: 0;
		margin: -1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
		border: 0;
	}
	.rg-count--caution { color: var(--color-warning); }

	/* The Checked out header is a toggle spanning the header. */
	.rg-toggle {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: calc(100% + 2 * var(--space-md));
		height: 100%;
		margin: 0 calc(-1 * var(--space-md));
		padding: 0 var(--space-md);
		background: none;
		border: none;
		font: inherit;
		letter-spacing: inherit;
		text-transform: inherit;
		color: inherit;
		cursor: pointer;
	}
	.rg-toggle:hover { color: var(--color-text); background: var(--color-raised); }
	.rg-toggle:focus-visible { outline: 2px solid var(--color-accent); outline-offset: -2px; }
	.rg-chevron { flex-shrink: 0; transition: transform var(--duration-fast); }
	.rg-chevron.open { transform: rotate(90deg); }

	@media (pointer: coarse) {
		/* 44 px toggle plus the header's 1 px hairline (border-box). */
		.rg-out,
		.mg-closed { --roster-group-height: calc(var(--control-h-coarse) + 1px); }
	}

	.pin-age.stale-yellow { color: var(--color-age-quiet); }
	.pin-age.stale-amber { color: var(--color-age-stale); }
	.pin-age.overdue { color: var(--color-age-overdue); font-weight: 700; }

	/* Note composer */
	.note-composer {
		padding: var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		min-width: 0;
		overflow: hidden;
	}

	.note-composer-top {
		margin: 0;
		border-radius: 0;
		border-left: none;
		border-right: none;
		border-top: none;
	}

	.note-cat-row {
		display: flex;
		gap: 4px;
		overflow-x: auto;
		-webkit-overflow-scrolling: touch;
		scrollbar-width: none;
	}

	.note-cat-row::-webkit-scrollbar { display: none; }

	/* Same chip as the roster's category filter (.cat-chip): radius-sm, 3:1
	   outline, neutral selected state. The category colour is a dot only. */
	.note-cat-chip {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		min-height: 32px;
		padding: 0 var(--space-sm);
		background: none;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: 0.75rem;
		font-weight: 600;
		cursor: pointer;
		transition: background var(--duration-fast), border-color var(--duration-fast);
	}

	/* No colour dot: the word says the category, and red / green are
	   reserved on this panel (missions review M10). */
	.note-cat-chip:hover {
		background: var(--color-raised-strong);
		color: var(--color-text);
	}

	.note-cat-chip.active {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
		color: var(--color-text);
	}

	.note-textarea {
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.85rem;
		padding: 8px 10px;
		outline: none;
		resize: vertical;
		font-family: inherit;
		width: 100%;
		box-sizing: border-box;
	}

	.note-textarea:focus {
		border-color: var(--color-accent);
	}

	.note-sev-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		flex-wrap: wrap;
	}

	.note-sev-label {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	/* Severity is a word with a dot, never colour alone (review F14). */
	.note-sev-options {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-xs);
	}

	.note-sev-opt {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		min-height: 32px;
		padding: 0 var(--space-sm);
		background: none;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: 0.875rem;
		cursor: pointer;
		transition: background var(--duration-fast), border-color var(--duration-fast);
	}

	.note-sev-opt:hover {
		background: var(--color-raised-strong);
	}

	.note-sev-opt.active {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
		color: var(--color-text);
		font-weight: 600;
	}

	.note-sev-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--sev-color);
		flex-shrink: 0;
	}

	.note-save-btn {
		margin-left: auto;
		min-height: 36px;
		padding: 6px 16px;
		background: var(--color-accent);
		border: none;
		border-radius: var(--radius-sm);
		color: white;
		font-size: 0.85rem;
		font-weight: 600;
		cursor: pointer;
	}

	.note-save-btn:disabled {
		opacity: 0.4;
		cursor: default;
	}

	/* Touch: every composer control is a 44 px target (review F26). */
	@media (pointer: coarse) {
		.note-cat-chip,
		.note-sev-opt,
		.note-save-btn {
			min-height: var(--control-h-coarse);
		}
	}

	/* The roster's default button variant (review §3.5), used by the Missions
	   tab: 3:1 border, text colour, neutral hover; open = the same fill with a
	   text-colour border. Never the accent. */
	.bar-btn {
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-meta);
		font-weight: 600;
		gap: var(--space-xs);
		padding: 0 var(--space-sm);
		cursor: pointer;
		height: var(--control-h);
		display: inline-flex;
		align-items: center;
		justify-content: center;
		transition: background var(--duration-fast);
		white-space: nowrap;
	}

	.bar-btn:hover {
		background: var(--color-raised-strong);
	}

	.bar-btn.active {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
	}

	.bar-btn:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	@media (pointer: coarse) {
		.bar-btn {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}
	}

	.bar-spacer {
		flex: 1;
	}

	.bar-btn:disabled {
		opacity: 0.6;
		cursor: default;
	}

	/* The one primary on the tab (review §3.5): Create mission. */
	.bar-btn--primary {
		background: var(--color-accent-strong);
		border-color: var(--color-accent-strong);
		color: var(--color-on-accent);
	}

	.bar-btn--primary:hover:not(:disabled) {
		background: var(--color-accent-strong-hover);
		border-color: var(--color-accent-strong-hover);
	}

	/* A pin write is in flight (rosterAction): aria-disabled, not native
	   `disabled`, which blurs the focused control and drops focus to <body>.
	   Rows do the same in RosterCard. */
	.pin-remove[aria-disabled='true'] {
		opacity: 0.55;
		cursor: progress;
	}

	.roster-readonly {
		margin: 0;
		padding: var(--space-sm) var(--space-md);
		font-size: 0.75rem;
		color: var(--color-text-muted);
		border-bottom: 1px solid var(--color-hairline);
	}

	/* ---- Mission location field (task #92) ---- */
	.mission-loc-field { position: relative; display: flex; flex-direction: column; gap: var(--space-xs); }

	.loc-trigger {
		display: flex; align-items: center; gap: var(--space-sm);
		width: 100%; min-height: var(--control-h); padding: 0 var(--space-sm);
		background: var(--color-bg); border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm); color: var(--color-text-muted);
		font-size: var(--roster-t-body); text-align: left; cursor: pointer;
		transition: border-color var(--duration-fast), color var(--duration-fast);
	}
	.loc-trigger:hover { border-color: var(--color-text-muted); color: var(--color-text); }
	.loc-trigger .chev { margin-left: auto; opacity: 0.6; }
	.loc-trigger.picking {
		border-color: var(--color-text); color: var(--color-text); background: var(--color-raised-strong);
		animation: locPulse 1.4s ease-in-out infinite;
	}
	@keyframes locPulse { 0%,100% { opacity: 1 } 50% { opacity: 0.55 } }

	/* ---- Selected chip ---- */
	.loc-chip {
		display: flex; align-items: center; gap: var(--space-sm);
		min-height: var(--control-h); padding: var(--space-2xs) var(--space-sm);
		background: var(--color-bg);
		border: 1px solid var(--color-control-border); border-radius: var(--radius-sm);
	}
	@media (pointer: coarse) {
		.loc-trigger, .loc-chip { min-height: var(--control-h-coarse); }
	}
	/* A what3words resolve hasn't been visually confirmed on the map yet —
	   the map fly-to is the safety check, not a nicety, so this stays
	   visually distinct until the NCS acknowledges it or creates the mission. */
	.loc-chip.unconfirmed {
		border-left: 2px solid var(--color-warning);
	}
	.loc-chip-main {
		display: flex; align-items: center; gap: var(--space-sm);
		flex: 1; min-width: 0; background: none; border: none; padding: 0;
		color: var(--color-text); text-align: left; cursor: pointer;
	}
	.loc-chip-icon { flex: 0 0 16px; color: var(--loc-cat-color, var(--color-tag-neutral)); }
	.loc-chip-text { min-width: 0; display: flex; flex-direction: column; gap: 1px; }
	.loc-chip-label {
		font-size: 0.85rem; font-weight: 600; color: var(--color-text);
		white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
	}
	.loc-chip-label-w3w {
		font-family: var(--w3w-mono); font-size: 0.85rem; font-weight: 600;
		color: var(--color-text);
	}
	.w3w-slashes { color: var(--color-text-muted); }
	/* Plus Code / MGRS chip label (#94) — same treatment as the w3w mono
	   label so all three resolved-location sources read consistently. */
	.loc-chip-label-code {
		font-family: var(--w3w-mono); font-size: 0.85rem; font-weight: 600;
		letter-spacing: 0.02em; color: var(--color-text);
	}
	.loc-chip-coords {
		font-family: 'SF Mono','Fira Code',monospace; font-size: 0.7rem;
		color: var(--color-text-muted);
	}
	.loc-chip-confirm, .loc-chip-confirmed {
		flex: 0 0 auto; white-space: nowrap; font-size: 0.72rem; font-weight: 600;
	}
	.loc-chip-confirm {
		padding: 5px 10px; background: none; border: 1px solid var(--color-warning);
		border-radius: var(--radius-full); color: var(--color-warning); cursor: pointer;
		transition: background var(--duration-fast);
	}
	.loc-chip-confirm:hover { background: rgba(245, 158, 11, 0.12); }
	.loc-chip-confirmed { color: var(--color-success); padding: 5px 4px; }
	.loc-chip-map, .loc-chip-clear {
		flex: 0 0 auto; width: 32px; height: 32px;
		display: inline-flex; align-items: center; justify-content: center;
		background: none; border: none; border-radius: var(--radius-sm);
		color: var(--color-text-muted); cursor: pointer;
		transition: color var(--duration-fast), background var(--duration-fast);
	}
	.loc-chip-map:hover, .loc-chip-clear:hover { color: var(--color-text); background: rgba(255,255,255,0.06); }

	/* ---- Reverse row (coords -> Plus Code / MGRS / ///words) under any
	   chosen location (#94 §4) — up to three compact tokens, one per format,
	   self-suppressing the token matching the current source. ---- */
	.loc-reverse {
		display: flex; flex-wrap: wrap; align-items: center;
		gap: 4px var(--space-md); padding: 2px 2px 0 10px;
	}
	.loc-reverse-token { display: inline-flex; align-items: center; gap: 4px; min-width: 0; }
	.loc-reverse-kind {
		font-size: var(--roster-t-tag); letter-spacing: var(--roster-tag-tracking); text-transform: uppercase;
		color: var(--color-text-muted); flex: none;
	}
	.loc-reverse-value {
		font-family: 'SF Mono','Fira Code',monospace; font-size: 0.72rem;
		color: var(--color-text-muted);
		overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
	}
	.loc-reverse-value-w3w { font-family: var(--w3w-mono); }
	.loc-reverse-copy {
		display: inline-flex; align-items: center; justify-content: center;
		min-width: 28px; min-height: 28px; padding: 2px 6px;
		background: none; border: none; border-radius: var(--radius-sm);
		color: var(--color-text-muted); cursor: pointer; font-size: 0.72rem;
		transition: color var(--duration-fast), background var(--duration-fast);
	}
	.loc-reverse-copy:hover { color: var(--color-text); background: rgba(255,255,255,0.06); }

	/* ---- Popover ---- */
	.loc-popover {
		position: absolute; top: 100%; left: 0; right: 0; margin-top: 2px;
		z-index: 10; display: flex; flex-direction: column;
		background: var(--color-bg); border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm); box-shadow: var(--shadow-md);
		max-height: 260px; overflow: hidden;
	}
	.loc-search {
		border: none !important; border-bottom: 1px solid var(--color-primary) !important;
		border-radius: 0 !important; background: var(--color-surface) !important;
	}
	.loc-list { overflow-y: auto; flex: 1; }
	.loc-opt {
		display: flex; align-items: center; gap: var(--space-sm);
		width: 100%; min-height: 40px; padding: 8px 10px;
		background: none; border: none; color: var(--color-text);
		font-size: 0.8rem; text-align: left; cursor: pointer;
		transition: background var(--duration-fast);
	}
	.loc-opt:hover, .loc-opt.highlight { background: rgba(255,255,255,0.06); }
	.loc-opt-map { display: flex; align-items: center; gap: var(--space-sm); color: var(--color-text); font-weight: 600; border-bottom: 1px solid var(--color-primary); }
	.loc-opt-icon { flex: 0 0 16px; color: var(--loc-cat-color, var(--color-tag-neutral)); }
	.loc-opt-label { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
	.loc-opt-short {
		font-family: 'SF Mono','Fira Code',monospace; font-size: 0.7rem;
		color: var(--color-text-muted); padding: 1px 5px;
		background: rgba(255,255,255,0.06); border-radius: var(--radius-sm);
	}
	.loc-empty { padding: var(--space-md); font-size: 0.78rem; color: var(--color-text-muted); text-align: center; }
	.loc-coords { border-top: 1px solid var(--color-primary); padding: var(--space-sm) 10px; }
	.loc-coords summary { font-size: 0.75rem; color: var(--color-text-muted); cursor: pointer; list-style: none; }
	.loc-coords summary::marker { content: ''; }

	/* ---- what3words group in the popover ---- */
	.loc-group-header {
		padding: 6px 10px 2px; font-size: 0.7rem; letter-spacing: 0.04em;
		text-transform: uppercase; color: var(--color-text-muted);
	}
	.loc-opt-w3w { flex-direction: column; align-items: flex-start; gap: 2px; min-height: 44px; }
	.loc-opt-w3w-words { font-family: var(--w3w-mono); font-size: 0.82rem; color: var(--color-text); }
	.loc-opt-w3w-meta { font-size: 0.72rem; color: var(--color-text-muted); }
	.loc-w3w-status {
		padding: 8px 10px; font-size: 0.78rem; color: var(--color-text-muted);
	}
	.loc-w3w-error { color: var(--color-warning); }

	/* ---- Offline geocode resolve row + error (#94) ---- */
	.loc-opt-geocode { align-items: center; gap: var(--space-sm); min-height: 44px; }
	.loc-opt-geocode-icon { flex: 0 0 14px; color: var(--color-text-muted); }
	.loc-opt-geocode-text { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 1px; }
	.loc-opt-geocode-line1 {
		font-size: 0.8rem; color: var(--color-text);
		white-space: nowrap; overflow: hidden; text-overflow: ellipsis;
	}
	.loc-opt-geocode-code {
		font-family: 'SF Mono','Fira Code',monospace; font-weight: 600;
		letter-spacing: 0.02em; margin-left: 4px;
	}
	.loc-opt-geocode-line2 { font-size: 0.7rem; color: var(--color-text-muted); }
	.loc-opt-geocode-coords {
		flex: 0 0 auto; font-family: 'SF Mono','Fira Code',monospace; font-size: 0.68rem;
		color: var(--color-text-muted); font-variant-numeric: tabular-nums;
	}
	.loc-status {
		padding: 8px 10px; font-size: 0.78rem; color: var(--color-text-muted); line-height: 1.4;
	}
	.loc-status-error { color: var(--color-warning); }
	.loc-w3w-hint {
		padding: var(--space-sm) 10px; border-bottom: 1px solid var(--color-primary);
		font-size: 0.76rem; color: var(--color-text-muted); line-height: 1.4;
	}
	.loc-w3w-hint p { margin: 0 0 2px; }
	.loc-w3w-hint-title { color: var(--color-text); font-weight: 600; }
	.loc-w3w-hint-link {
		background: none; border: none; padding: 0; color: var(--color-text); text-decoration: underline;
		font-size: inherit; cursor: pointer;
	}

	/* ---- Priority chips (same geometry as .annotation-chip) ---- */
	.mission-priority-group { display: flex; gap: var(--space-sm); }
	/* Priority picker: the roster's chip shape (radius-sm, 3:1 border) and its
	   traffic colours from rosterMeta (welfare is blue, routine neutral). */
	.priority-chip {
		flex: 1; min-height: var(--control-h); padding: 0 var(--space-sm);
		background: none; border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm); color: var(--color-text-muted);
		font: inherit; font-size: 0.75rem; font-weight: 600; cursor: pointer;
		transition: background var(--duration-fast);
	}
	.priority-chip:hover { background: var(--color-raised-strong); color: var(--color-text); }
	.priority-chip[aria-checked='true'] { color: var(--color-text); background: var(--color-raised-strong); border-color: var(--color-text); }
	.priority-chip.priority-priority[aria-checked='true']  { border-color: var(--traffic-priority); color: var(--traffic-priority-text); }
	.priority-chip.priority-welfare[aria-checked='true']   { border-color: var(--traffic-welfare-text); color: var(--traffic-welfare-text); }
	.priority-chip.priority-emergency[aria-checked='true'] { border-color: var(--traffic-emergency); color: var(--traffic-emergency-text); background: var(--traffic-emergency-soft); }
	@media (pointer: coarse) { .priority-chip { min-height: var(--control-h-coarse); } }


	.btn-mini {
		flex: 0 0 auto; min-height: 32px; padding: 4px 10px;
		background: none; border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm); color: var(--color-text);
		font-size: 0.75rem; cursor: pointer;
		transition: all var(--duration-fast);
	}
	.btn-mini:hover { background: var(--color-raised-strong); color: var(--color-text); }

	/* ---- Feedback ---- */
	.form-error { font-size: 0.75rem; color: var(--color-error-text); }
	.sr-live { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
	.form-actions.submitting { pointer-events: none; }

	@media (max-width: 768px) {
		.loc-popover { max-height: min(320px, 40vh); }
		.loc-opt-w3w { min-height: 44px; }
		.loc-opt-w3w-meta { font-size: 0.72rem; }
	}

	/* Missions */

	/* The quick-create bar (M20): the roster's command bar, holding a
	   sentence-case title rather than a callsign. */
	.mission-quick-input {
		font-family: var(--font-sans);
		text-transform: none;
	}

	.mission-quick-error {
		margin-top: var(--space-xs);
	}

	/* Ride nets: one muted line under the bar (§3.1 A′). Not sticky, so the
	   group headers keep the bar's height to stick under. */
	.mission-ride-hint {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		column-gap: var(--space-sm);
		margin: 0;
		padding: var(--space-xs) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
		color: var(--color-text-muted);
		font-size: var(--roster-t-meta);
		line-height: 1.4;
	}
	.mission-ride-link {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2xs);
		min-height: var(--control-h-row);
		padding: 0;
		background: none;
		border: none;
		color: var(--color-text);
		font: inherit;
		font-weight: 600;
		text-decoration: underline;
		text-underline-offset: 2px;
		cursor: pointer;
	}
	.mission-ride-link:hover { text-decoration-thickness: 2px; }
	.mission-ride-link:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 2px;
		border-radius: var(--radius-sm);
	}
	@media (pointer: coarse) {
		.mission-ride-link { min-height: var(--control-h-coarse); }
	}
	/* Phone widths: the rule's first half, so the link stays on its line. */
	@media (max-width: 480px) {
		.mission-ride-rest { display: none; }
	}

	.mission-more-count {
		min-width: 1.25em;
		padding: 0 var(--space-xs);
		border-radius: var(--radius-full);
		background: var(--color-raised-strong);
		border: 1px solid var(--color-control-border);
		font-size: var(--roster-t-tag);
		line-height: 1.4;
		text-align: center;
		font-variant-numeric: tabular-nums;
	}

	.mission-more-chev {
		flex-shrink: 0;
		transition: transform var(--duration-fast);
	}

	.mission-more-chev.open {
		transform: rotate(180deg);
	}

	/* The rest of the new mission, under the bar. Not sticky: the list
	   scrolls over it. Controls on the button scale (32 px, 44 coarse). */
	.mission-form {
		padding: var(--space-sm) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.mission-form input,
	.mission-form textarea {
		box-sizing: border-box;
		background: var(--color-bg);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font: inherit;
		font-size: var(--roster-t-body);
		padding: 0 var(--space-sm);
		min-height: var(--control-h);
	}

	.mission-form textarea {
		padding: var(--space-xs) var(--space-sm);
		resize: vertical;
		line-height: 1.4;
	}

	.mission-form input:focus-visible,
	.mission-form textarea:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: -1px;
		border-color: transparent;
	}

	.mission-form .mission-desc {
		min-height: calc(2 * var(--control-h) - var(--space-sm));
	}

	/* Folded lists take no gap in the form. */
	.mission-form [hidden] {
		display: none;
	}

	/* One row of four, also on a phone ("Emergency" fits at 83 px). */
	.mission-form .priority-chip {
		padding: 0 var(--space-xs);
	}

	.mission-form .form-actions {
		margin-top: 0;
	}

	.mission-form-lists {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-sm);
	}

	@media (pointer: coarse) {
		.mission-form input,
		.mission-form textarea {
			min-height: var(--control-h-coarse);
			font-size: 1rem;
		}
	}

	.mission-assign-field {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		min-width: 0;
	}


	/* Mission rows on hairlines, the roster's shell (MissionCard). A size
	   container, so a row stacks its line 2 when the panel is phone-narrow
	   (MissionCard @container missions). */
	.mission-list {
		display: flex;
		flex-direction: column;
		container: missions / inline-size;
	}
	/* Observers have no quick-create bar: group headers stick at the top, and
	   a row scrolled into view clears only its header (MissionCard). */
	.mission-list--no-cmd {
		--roster-cmd-height: 0px;
	}
	.mg-rows {
		display: flex;
		flex-direction: column;
	}

	/* what3words words and Plus Code / MGRS codes in the create form's
	   location control (MissionCard draws its own). */
	.w3w-words { font-family: var(--w3w-mono); color: var(--color-text); }
	.geocode-code {
		font-family: 'SF Mono','Fira Code',monospace; color: var(--color-text);
		letter-spacing: 0.02em;
	}

	/* The create form's picker, folded while a mission's own is open. */
	.form-picker-held {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-xs) var(--space-sm);
		margin: var(--space-xs) 0 0;
		font-size: var(--roster-t-meta);
		color: var(--color-text-muted);
	}
	.form-picker-held .btn-mini { min-height: var(--control-h); }
	.form-picker-held .btn-mini:focus-visible { outline: 2px solid var(--color-accent); outline-offset: 2px; }
	@media (pointer: coarse) { .form-picker-held .btn-mini { min-height: var(--control-h-coarse); } }

	/* Stations picked in the create form */
	.mission-operators {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
		margin-top: 4px;
	}

	/* Annotation linking in mission form */
	.annotation-link-section {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.field-label-sm {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		font-weight: 500;
	}

	.link-count {
		color: var(--color-text-muted);
	}

	.annotation-chips-wrap {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-sm);
		max-height: 120px;
		overflow-y: auto;
	}

	.annotation-chip {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 6px 12px;
		background: none;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: 0.75rem;
		cursor: pointer;
		transition: all var(--duration-fast);
		min-height: 36px;
	}

	.annotation-chip:hover {
		border-color: var(--color-text-muted);
		color: var(--color-text);
	}

	/* Selected: neutral fill, text-colour border (review F4). */
	.annotation-chip.selected {
		border-color: var(--color-text);
		color: var(--color-text);
		background: var(--color-raised-strong);
	}

	/* Timeline */
	.timeline-filters.filter-row {
		padding: var(--space-sm) var(--space-md);
		border-bottom: 1px solid var(--color-hairline);
	}

	.timeline-search {
		background: var(--color-bg);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.75rem;
		font-family: monospace;
		padding: 6px 10px;
		outline: none;
		width: 7.5rem;
		text-transform: uppercase;
		height: var(--control-h);
		flex-shrink: 0;
	}

	.timeline-search:focus {
		border-color: var(--color-accent);
	}

	.timeline-search::placeholder {
		text-transform: none;
		color: var(--color-text-muted);
	}

	/* After the base rule so the 44 px touch height wins (same specificity). */
	@media (pointer: coarse) {
		.timeline-search {
			height: var(--control-h-coarse);
		}
	}

	.timeline-feed {
		padding: 0;
	}

	.timeline-entry {
		display: flex;
		gap: var(--space-sm);
		padding: 10px 16px;
		border-bottom: 1px solid var(--color-primary);
	}

	.timeline-entry.timeline-note {
		background: var(--color-raised);
	}

	.tl-icon {
		display: inline-flex;
		justify-content: center;
		flex-shrink: 0;
		width: 22px;
		padding-top: var(--space-2xs);
		color: var(--color-text-muted);
	}

	.tl-content {
		flex: 1;
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: flex-start;
		gap: var(--space-xs);
		min-width: 0;
	}

	.tl-summary {
		font-size: 0.85rem;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.tl-time {
		font-size: 0.7rem;
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	.tl-note-header {
		width: 100%;
		margin-bottom: 2px;
	}

	/* A note's category and severity: the roster's neutral tag (outline + word),
	   never white on a colour fill (review F16). */
	.note-tag {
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

	/* Empty state */
	.empty-state {
		display: flex;
		flex-direction: column;
		align-items: center;
		justify-content: center;
		gap: var(--space-md);
		padding: var(--space-2xl) var(--space-md);
		color: var(--color-text-muted);
	}

	.empty-state p {
		font-size: 0.9rem;
	}

	.empty {
		padding: 2rem 1rem;
		text-align: center;
		color: var(--color-text-muted);
		font-size: 0.85rem;
	}

	/* Roster empty and filtered-empty states (review F24). */
	.roster-empty {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-xl) var(--space-md);
		text-align: center;
	}

	.roster-empty-title {
		margin: 0;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--color-text);
	}

	.roster-empty-body {
		margin: 0;
		max-width: 40ch;
		font-size: 0.75rem;
		line-height: 1.5;
		color: var(--color-text-muted);
	}

	.roster-empty-body kbd {
		white-space: nowrap;
		font-family: monospace;
		font-size: 0.75rem;
		padding: 0 var(--space-xs);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
	}

	.roster-empty-btn {
		margin-top: var(--space-xs);
		height: 32px;
		padding: 0 var(--space-md);
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.875rem;
		font-weight: 600;
		cursor: pointer;
	}

	.roster-empty-btn:hover {
		background: var(--color-raised-strong);
	}

	@media (pointer: coarse) {
		.roster-empty-btn {
			height: 44px;
		}
	}

	/* Forms */
	.create-form {
		padding: var(--space-md);
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.form-group {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.form-group label {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		font-weight: 500;
	}

	.form-group input,
	.form-group select,
	.form-group textarea {
		background: var(--color-bg);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.85rem;
		padding: 10px 12px;
		outline: none;
		min-height: 44px;
	}

	.form-group input:focus,
	.form-group select:focus,
	.form-group textarea:focus {
		border-color: var(--color-accent);
	}

	.form-group textarea {
		resize: vertical;
	}

	.form-hint {
		font-size: 0.7rem;
		color: var(--color-text-muted);
		margin: 0;
	}

	.form-row {
		display: flex;
		gap: var(--space-sm);
	}

	.form-row .form-group {
		flex: 1;
	}

	.form-actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-sm);
		margin-top: var(--space-xs);
	}

	.btn-primary {
		background: var(--color-accent);
		border: none;
		border-radius: var(--radius-sm);
		color: white;
		font-size: 0.85rem;
		font-weight: 600;
		padding: 10px 20px;
		cursor: pointer;
		transition: opacity var(--duration-fast);
		min-height: 44px;
	}

	.btn-primary:hover { opacity: 0.9; }
	.btn-primary:disabled { opacity: 0.4; cursor: default; }

	/* Default variant colours (review §3.5); keeps its 44 px size beside btn-primary. */
	.btn-secondary {
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.85rem;
		padding: 10px 20px;
		cursor: pointer;
		transition: all var(--duration-fast);
		min-height: 44px;
	}

	.btn-secondary:hover {
		background: var(--color-raised-strong);
	}

	/* --- B + C + D band (review §3.1): filter row, pinned stations, pinned
	   notes. One hairline under the band; each chip line carries 2 px above
	   and below, so lines sit 4 px apart and A-D total 150 px. --- */
	.roster-chrome {
		border-bottom: 1px solid var(--color-hairline);
		container: roster-chrome / inline-size;
	}

	/* Phone width (bottom sheet): the category filter is a select and shares
	   one line with the pinned strip; the expanded notes wrap below. So the
	   chrome is one 44 px line under the command bar, not three. */
	.cat-select {
		display: none;
	}

	@container roster-chrome (max-width: 440px) {
		.roster-chrome-inner {
			display: flex;
			flex-wrap: wrap;
			align-items: center;
		}

		.roster-chrome-inner > .filter-row {
			flex: 0 1 auto;
			max-width: 60%;
			padding-right: 0;
		}

		.roster-chrome-inner > .pin-strip {
			flex: 1 1 0;
		}

		.roster-chrome-inner > .filter-row + .pin-strip {
			padding-left: var(--space-sm);
		}

		.roster-chrome-inner > .pinned-banner {
			flex-basis: 100%;
		}

		.roster-chrome-inner .filter-scroll {
			display: none;
		}

		.roster-chrome-inner .cat-select {
			display: block;
			min-width: 0;
			max-width: 8rem;
			height: var(--control-h);
			padding: 0 var(--space-sm);
			background: var(--color-surface);
			border: 1px solid var(--color-control-border);
			border-radius: var(--radius-sm);
			color: var(--color-text);
			font: inherit;
			font-size: var(--roster-t-meta);
			font-weight: 600;
			text-overflow: ellipsis;
		}

		.cat-select:focus-visible {
			outline: 2px solid var(--color-accent);
			outline-offset: 1px;
		}

		/* Phone: the notes chip says "2 notes" (the preview is its title and
		   the expanded list), so the pinned stations stay in view. */
		.roster-chrome-inner .pinned-notes-toggle:not(.pnt-alone) .pnt-preview,
		.roster-chrome-inner .pinned-notes-toggle:not(.pnt-alone) .pnt-word {
			display: none;
		}
	}

	@media (pointer: coarse) {
		.roster-chrome-inner .cat-select {
			height: var(--control-h-coarse);
		}
	}

	/* D: the first chip of the pinned line, the same 32 px chip as a pinned
	   station; the first note's preview shows while closed. Alone (no pinned
	   stations) it takes the full line. */
	.pinned-notes-toggle {
		display: flex;
		align-items: center;
		flex-shrink: 0;
		gap: var(--space-xs);
		max-width: 16rem;
		height: var(--control-h);
		padding: 0 var(--space-sm);
		background: var(--color-raised);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: var(--roster-t-meta);
		font-weight: 600;
		text-align: left;
		cursor: pointer;
		min-width: 0;
	}

	.pinned-notes-toggle.pnt-alone {
		flex-shrink: 1;
		max-width: 100%;
	}

	.pinned-notes-toggle:hover {
		background: var(--color-raised-strong);
	}

	.pinned-notes-toggle:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	.pnt-chevron {
		flex-shrink: 0;
		transition: transform var(--duration-fast);
	}

	.pinned-notes-toggle[aria-expanded='true'] .pnt-chevron {
		transform: rotate(90deg);
	}

	.pnt-label {
		white-space: nowrap;
	}

	.pnt-preview {
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
		font-weight: 400;
		color: var(--color-text-muted);
	}

	.pinned-banner {
		border-top: 1px solid var(--color-hairline);
	}

	.pinned-note {
		display: flex;
		align-items: baseline;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		border-left: 3px solid var(--color-tag-neutral);
		border-bottom: 1px solid var(--color-hairline);
	}

	.pinned-note:last-child {
		border-bottom: none;
	}

	.pinned-cat {
		font-size: 0.6875rem;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	.pinned-text {
		flex: 1;
		min-width: 0;
		font-size: 0.875rem;
		color: var(--color-text);
		line-height: 1.35;
		word-break: break-word;
	}

	.pinned-age {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	.pinned-remove {
		flex-shrink: 0;
		align-self: center;
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		height: 32px;
		background: none;
		border: 1px solid transparent;
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
	}

	.pinned-remove:hover,
	.pinned-remove:focus-visible {
		color: var(--color-text);
		border-color: var(--color-control-border);
	}

	/* Pinned stations: sideways scroll without a native scrollbar; the fade
	   on the right edge says there is more (review F23). */
	.pin-strip {
		display: flex;
		gap: var(--space-sm);
		padding: var(--space-2xs) var(--space-md);
		min-width: 0;
		overflow-x: auto;
		scrollbar-width: none;
		mask-image: var(--fade-right-edge);
	}

	.pin-strip::-webkit-scrollbar {
		display: none;
	}

	.pin-chip {
		display: flex;
		align-items: stretch;
		height: 32px;
		background: var(--color-raised);
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		font-size: 0.75rem;
		white-space: nowrap;
		transition: background var(--duration-fast), border-color var(--duration-fast), opacity var(--duration-fast);
		flex-shrink: 0;
		color: var(--color-text);
	}

	.pin-chip:last-child {
		margin-right: var(--fade-edge-width); /* scroll past the fade */
	}

	.pin-chip.pin-busy {
		opacity: 0.55;
	}

	.pin-chip-main {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		padding: 0 var(--space-sm);
		background: none;
		border: none;
		border-radius: inherit;
		color: inherit;
		font: inherit;
		cursor: pointer;
	}

	.pin-chip:hover {
		background: var(--color-raised-strong);
	}

	.pin-chip.pin-stale {
		border-color: var(--color-warning);
	}

	.pin-chip.pin-urgent {
		border-color: var(--color-error);
		background: var(--status-missing-soft);
	}

	.pin-dot {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.pin-call {
		font-weight: 700;
		font-size: 0.75rem;
	}

	.pin-call.mono {
		font-family: monospace;
		font-size: 0.8125rem;
	}

	.pin-tactical,
	.pin-age {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.pin-status {
		font-size: 0.75rem;
		font-weight: 600;
	}

	/* Unpin is always visible (review F23): hover-only hid it on touch. */
	.pin-remove {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 32px;
		background: none;
		border: none;
		border-left: 1px solid var(--color-hairline);
		border-radius: 0 var(--radius-sm) var(--radius-sm) 0;
		color: var(--color-text-muted);
		cursor: pointer;
	}

	.pin-remove:hover,
	.pin-remove:focus-visible {
		color: var(--color-text);
		background: var(--color-raised-strong);
	}


	/* --- Filter row (review §3.1 B): one line, chips scroll sideways --- */
	.filter-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-2xs) var(--space-md);
		min-width: 0;
	}

	.filter-scroll {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		flex: 1;
		min-width: 0;
		overflow-x: auto;
		scrollbar-width: none;
		mask-image: var(--fade-right-edge);
	}

	.filter-scroll::-webkit-scrollbar {
		display: none;
	}

	.filter-scroll > :last-child {
		margin-right: var(--fade-edge-width);
	}

	.cat-chip {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		height: 32px;
		padding: 0 var(--space-sm);
		flex-shrink: 0;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		background: transparent;
		color: var(--color-text-muted);
		font-size: 0.75rem;
		font-weight: 600;
		letter-spacing: 0.03em;
		cursor: pointer;
		transition: background var(--duration-fast), color var(--duration-fast);
	}

	.cat-chip:hover {
		background: var(--color-raised-strong);
		color: var(--color-text);
	}

	/* Selected: neutral fill and a text-colour border, never the accent (F4). */
	.cat-chip.active {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
		color: var(--color-text);
	}

	.cat-chip-count {
		font-weight: 400;
		font-variant-numeric: tabular-nums;
	}

	.filter-summary {
		display: inline-flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
		font-size: 0.75rem;
		color: var(--color-text-muted);
		font-variant-numeric: tabular-nums;
	}

	.filter-clear {
		height: 32px;
		padding: 0 var(--space-sm);
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.75rem;
		font-weight: 600;
		cursor: pointer;
	}

	.filter-clear:hover {
		background: var(--color-raised-strong);
	}

	/* Touch: 44 px targets on the roster chrome (review F26), as CallButton
	   and the row's controls already do. The chrome lines grow; they scroll
	   away under the sticky command bar. The pin chip's buttons sit inside
	   its 1 px border, so the chip is 2 px taller than the target. */
	@media (pointer: coarse) {
		.cat-chip,
		.filter-clear,
		.pinned-notes-toggle {
			height: var(--control-h-coarse);
		}

		.cat-chip,
		.filter-clear {
			min-width: var(--control-h-coarse);
			justify-content: center;
		}

		.pin-chip {
			height: calc(var(--control-h-coarse) + 2px);
		}

		.pin-remove {
			width: var(--control-h-coarse);
		}

		.pinned-remove {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}
	}

	/* Touch: the header chip, the metrics and the tabs are 44 px too (review
	   F26). Six ride tabs at 390 px then scroll sideways, as .tabs already can. */
	@media (pointer: coarse) {
		.net-state-chip,
		.metric {
			min-height: var(--control-h-coarse);
		}

		.tab {
			min-width: var(--control-h-coarse);
		}
	}

	/* Phone (bottom sheet), portrait or landscape: a one-row net header and a
	   one-line metrics bar, so the fixed chrome stays under 200 px and the
	   roster gets the screen (review F27, §3.6). Frequency, profile and brief
	   move into the status chip's menu (pop-facts); Roll call and Log note
	   keep their aria-labels and drop their visible words. Keep the media
	   query in step with +page.svelte's isDesktop line. */
	@media (max-width: 768px), (max-height: 499px) {
		.panel-header {
			align-items: center;
			gap: var(--space-xs);
			padding-block: var(--space-xs);
		}

		/* .sheet-content already pads the panel: the close button and ⋯ sit
		   on the sheet's 16 px edges, where its own bar's close button was. */
		.panel-header.has-close {
			padding-inline: 0;
		}

		.header-close {
			flex-shrink: 0;
			border-color: transparent;
			color: var(--color-text);
		}

		.header-info {
			flex: 1;
		}

		/* The name shrinks before anything wraps; only extra chips (weather,
		   Tailgate) take a second line when there is no room. */
		.title {
			flex: 1 1 4rem;
			min-width: 0;
			max-width: max-content;
		}

		.frequency,
		.mission-brief,
		.net-profile-chip {
			display: none;
		}

		.header-actions {
			flex-wrap: nowrap;
			gap: var(--space-xs);
		}

		.action-btn.labelled {
			width: var(--control-h-coarse);
			padding: 0;
		}

		.action-btn.labelled .action-text {
			display: none;
		}

		/* An open roll call keeps its answered count beside the icon. */
		.action-btn.labelled.rc-btn--open {
			width: auto;
			padding: 0 var(--space-xs);
		}

		.metrics-bar {
			flex-wrap: nowrap;
			gap: 0;
			padding: 0 var(--space-md);
			overflow-x: auto;
			scrollbar-width: none;
			mask-image: var(--fade-right-edge);
		}

		.metrics-bar::-webkit-scrollbar {
			display: none;
		}

		.metrics-bar > :last-child {
			margin-right: var(--fade-edge-width);
		}

		.metric {
			flex-direction: row;
			align-items: baseline;
			justify-content: center;
			gap: var(--space-xs);
			flex-shrink: 0;
			min-height: var(--control-h-coarse);
			padding: 0 var(--space-sm);
			line-height: var(--control-h-coarse);
		}

		.metric-value {
			font-size: 1rem;
			line-height: inherit;
		}

		.metric-label {
			font-size: 0.75rem;
		}

		.metric-divider {
			height: var(--space-lg);
			align-self: center;
		}
	}

	/* Portrait phone: the chip says the state; how long it has been open is
	   in its accessible name and its menu ("Opened 5h ago"). */
	@media (max-width: 480px) {
		.chip-elapsed {
			display: none;
		}
	}

	@media (max-width: 640px) {
		/* Bottom sheet. The dialog is in the top layer, so `fixed` resolves
		   against the viewport even though every shell ancestor is transformed. */
		.cn-dialog {
			width: 100%;
			position: fixed;
			inset: auto 0 0 0;
			margin: 0;
			max-height: 80vh;
			overflow-y: auto;
			border-radius: var(--radius-lg) var(--radius-lg) 0 0;
			border-bottom: none;
			padding-bottom: max(var(--space-md), env(safe-area-inset-bottom));
		}

		.cn-grab {
			display: block;
			width: 36px;
			height: 4px;
			margin: var(--space-sm) auto 0;
			border-radius: var(--radius-full);
			background: rgba(255, 255, 255, 0.2);
		}

		/* Danger sits at the thumb; DOM order unchanged so Cancel keeps focus. */
		.cn-footer {
			flex-direction: column-reverse;
		}

		.cn-btn {
			width: 100%;
		}
	}

</style>
