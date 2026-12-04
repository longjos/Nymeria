<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { api } from '#lib/api.js';
	import { closePanel, settingsOpenSection } from '#lib/stores/ui.js';
	import CloseButton from './CloseButton.svelte';
	import { weatherConfig } from '#lib/stores/weather.js';
	import { loadW3WStatus } from '#lib/stores/w3w.js';
	import FilterBuilder from './FilterBuilder.svelte';
	import TailgateSettings from './tailgate/TailgateSettings.svelte';
	import { canAdmin } from '#lib/stores/session.js';
	import { tailgateLink } from '#lib/stores/tailgate.js';
	import PathSelect from './PathSelect.svelte';
	import PendingApprovals from './PendingApprovals.svelte';
	import SerialPortFields from './SerialPortFields.svelte';
	import KissTcpFields from './KissTcpFields.svelte';
	import { setPaths } from '#lib/stores/paths.js';
	import PathHint from './PathHint.svelte';
	import { transports } from '#lib/stores/transports.js';
	import { serialTransportId } from '#lib/serialPorts.js';
	import { kissTcpTransportId } from '#lib/kissTncs.js';
	import type {
		SettingsResponse, StationSettings, ServerSettings, BeaconSettings,
		SessionSettings, LoggingSettings, TransportSettings, TileCacheSettings,
		WeatherSettings, SerialPortInfo, SerialProfile, KissTncInfo, GpsSettings,
		WxEventType, WxZoneRef
	} from '#lib/types.js';
	import { wxLinkStatus } from '#lib/stores/wxAlerts.js';
	import { FLOOR_TEXT } from '#lib/wxAlertMeta.js';
	import { clockWithSeconds } from '#lib/wxAlertTime.js';

	let loading = $state(true);
	let error = $state<string | null>(null);
	let settings = $state<SettingsResponse | null>(null);
	let restartBanner = $state(false);

	// Section open states
	let openSections = $state<Record<string, boolean>>({
		station: true,
		transports: false,
		gps: false,
		beacon: false,
		session: false,
		logging: false,
		weather: false,
		wxalerts: false,
		tilecache: false,
		what3words: false,
		server: false,
		tailgate: false,
		database: false
	});

	// Per-section saving/toast state
	let saving = $state<Record<string, boolean>>({});
	let toast = $state<{ section: string; message: string; type: 'success' | 'error' } | null>(null);

	function showToast(section: string, message: string, type: 'success' | 'error') {
		toast = { section, message, type };
		setTimeout(() => { if (toast?.section === section) toast = null; }, 3000);
	}

	async function loadSettings() {
		loading = true;
		error = null;
		try {
			settings = await api.getSettings();
			if (settings.station.messagePath == null) {
				settings.station.messagePath = 'WIDE1-1,WIDE2-1';
			}
			if (settings.station.beaconPath == null) {
				settings.station.beaconPath = 'WIDE1-1,WIDE2-1';
			}
			gpsNmeaMode = settings.gps.device ? 'serial' : 'network';
		} catch (e: any) {
			error = e.message || 'Failed to load settings';
		} finally {
			loading = false;
		}
	}

	onMount(async () => {
		await loadSettings();
	});

	// A "Settings →" hint link elsewhere (e.g. the mission location popover,
	// or the Tailgate link pill) can ask us to land pre-expanded on a given
	// section. Watched, not read once: the pill can ask while Settings is
	// already open.
	$effect(() => {
		const section = $settingsOpenSection;
		if (!section || loading) return;
		untrack(() => openSection(section));
	});

	function openSection(section: string) {
		openSections[section] = true;
		if (section === 'wxalerts') loadWxEventTypes();
		settingsOpenSection.set(null);
		queueMicrotask(() => {
			const el = document.getElementById(`settings-section-${section}`);
			el?.scrollIntoView({ block: 'start', behavior: 'smooth' });
			el?.querySelector<HTMLElement>('.section-header')?.focus({ preventScroll: true });
		});
	}

	function toggle(section: string) {
		openSections[section] = !openSections[section];
		if (section === 'transports' && openSections.transports) {
			loadSerialPorts();
			loadKissTncs();
		}
		if (section === 'gps' && openSections.gps && !serialListLoaded && !serialPortsLoading) {
			loadSerialPorts();
		}
		if (section === 'wxalerts' && openSections.wxalerts) {
			loadWxEventTypes();
		}
	}

	// NMEA transport choice — the config itself just has device XOR host, this
	// is purely which fields the UI shows.
	let gpsNmeaMode = $state<'serial' | 'network'>('serial');

	let serialPorts = $state<SerialPortInfo[]>([]);
	let serialProfiles = $state<SerialProfile[]>([]);
	let serialBaudRates = $state<number[]>([1200, 2400, 4800, 9600, 19200, 38400, 57600, 115200]);
	let serialHostOS = $state('');
	let serialPortsLoading = $state(false);
	let serialPortsError = $state<string | null>(null);
	let serialListLoaded = $state(false);

	let kissTncs = $state<KissTncInfo[]>([]);
	let kissTncsLoading = $state(false);
	let kissTncsError = $state<string | null>(null);
	let kissListLoaded = $state(false);

	async function loadKissTncs() {
		kissTncsLoading = true;
		try {
			const resp = await api.kissTncs();
			kissTncs = resp.tncs ?? [];
			kissTncsError = resp.error || null;
			kissListLoaded = true;
		} catch (e: any) {
			kissTncs = [];
			kissTncsError = e.message || 'Failed to discover KISS TCP TNCs';
			kissListLoaded = true;
		} finally {
			kissTncsLoading = false;
		}
	}

	async function loadSerialPorts() {
		serialPortsLoading = true;
		try {
			const resp = await api.serialPorts();
			serialPorts = resp.ports ?? [];
			serialProfiles = resp.profiles ?? [];
			if (resp.baudRates?.length) serialBaudRates = resp.baudRates;
			serialHostOS = resp.hostOS ?? '';
			serialPortsError = resp.error || null;
			serialListLoaded = true;
		} catch (e: any) {
			serialPorts = [];
			serialPortsError = e.message || 'Failed to list serial ports';
			serialListLoaded = true;
		} finally {
			serialPortsLoading = false;
		}
	}

	// --- Save handlers ---

	async function saveStation() {
		if (!settings) return;
		saving['station'] = true;
		try {
			const resp = await api.updateStation(settings.station);
			if (resp.restartRequired) restartBanner = true;
			setPaths(settings.station.messagePath, settings.station.beaconPath);
			showToast('station', 'Station settings saved', 'success');
		} catch (e: any) {
			showToast('station', e.message || 'Save failed', 'error');
		} finally {
			saving['station'] = false;
		}
	}

	async function saveServer() {
		if (!settings) return;
		saving['server'] = true;
		try {
			const resp = await api.updateServer(settings.server);
			if (resp.restartRequired) restartBanner = true;
			showToast('server', 'Server settings saved', 'success');
		} catch (e: any) {
			showToast('server', e.message || 'Save failed', 'error');
		} finally {
			saving['server'] = false;
		}
	}

	async function saveTransports() {
		if (!settings) return;
		saving['transports'] = true;
		try {
			const resp = await api.updateTransports(settings.transports);
			if (resp.restartRequired) restartBanner = true;
			showToast('transports', 'Transport settings saved', 'success');
			try {
				const list = await api.transports();
				transports.set(list);
			} catch {
				// WS ticker will catch up
			}
		} catch (e: any) {
			showToast('transports', e.message || 'Save failed', 'error');
		} finally {
			saving['transports'] = false;
		}
	}

	async function saveBeacon() {
		if (!settings) return;
		saving['beacon'] = true;
		try {
			const resp = await api.updateBeacon(settings.beacon);
			if (resp.restartRequired) restartBanner = true;
			showToast('beacon', 'Beacon settings saved', 'success');
		} catch (e: any) {
			showToast('beacon', e.message || 'Save failed', 'error');
		} finally {
			saving['beacon'] = false;
		}
	}

	async function saveSession() {
		if (!settings) return;
		saving['session'] = true;
		try {
			const resp = await api.updateSession(settings.session);
			if (resp.restartRequired) restartBanner = true;
			showToast('session', 'Session settings saved', 'success');
		} catch (e: any) {
			showToast('session', e.message || 'Save failed', 'error');
		} finally {
			saving['session'] = false;
		}
	}

	async function saveLogging() {
		if (!settings) return;
		saving['logging'] = true;
		try {
			const resp = await api.updateLogging(settings.logging);
			if (resp.restartRequired) restartBanner = true;
			showToast('logging', 'Logging settings saved', 'success');
		} catch (e: any) {
			showToast('logging', e.message || 'Save failed', 'error');
		} finally {
			saving['logging'] = false;
		}
	}

	/** Reading-threshold min/max editor (station-card highlighting, unrelated
	 *  to NWS Alerts — see the "Reading thresholds" comment at the call site). */
	function setThreshold(key: 'temperature' | 'windSpeed' | 'windGust', bound: 'min' | 'max', raw: string) {
		if (!settings) return;
		if (!settings.weather.alerts) settings.weather.alerts = {};
		const n = raw === '' ? undefined : Number(raw);
		const existing = settings.weather.alerts[key] ?? {};
		settings.weather.alerts = { ...settings.weather.alerts, [key]: { ...existing, [bound]: n } };
	}

	async function saveWeather() {
		if (!settings) return;
		saving['weather'] = true;
		try {
			const resp = await api.updateWeather(settings.weather);
			if (resp.restartRequired) restartBanner = true;
			// Update the live weather config store so all components pick up the new units
			weatherConfig.set({
				retentionDays: settings.weather.retentionDays,
				alerts: settings.weather.alerts,
				units: (settings.weather.units === 'imperial' ? 'imperial' : 'metric')
			});
			showToast('weather', 'Weather settings saved', 'success');
		} catch (e: any) {
			showToast('weather', e.message || 'Save failed', 'error');
		} finally {
			saving['weather'] = false;
		}
	}

	// --- NWS Alerts (internal/wxalert) --------------------------------------

	let wxEventTypes = $state<WxEventType[]>([]);
	let wxWarningEventTypes = $derived(wxEventTypes.filter((e) => e.tier === 'warning'));
	let wxEventQuery = $state('');
	let wxEventOptions = $derived(
		settings
			? wxWarningEventTypes.filter(
					(e) => !settings!.wxAlerts.interruptEvents.includes(e.event) && e.event.toLowerCase().includes(wxEventQuery.toLowerCase())
				)
			: []
	);

	let wxZoneQuery = $state('');
	let wxZoneResults = $state<WxZoneRef[]>([]);
	let wxZoneSearchTimer: ReturnType<typeof setTimeout> | null = null;

	function handleWxZoneQuery(q: string) {
		wxZoneQuery = q;
		if (wxZoneSearchTimer) clearTimeout(wxZoneSearchTimer);
		if (q.trim().length < 2) {
			wxZoneResults = [];
			return;
		}
		wxZoneSearchTimer = setTimeout(async () => {
			try {
				wxZoneResults = await api.wxZoneSearch(q, '');
			} catch {
				wxZoneResults = [];
			}
		}, 300);
	}

	function addWxZone(ugc: string) {
		if (!settings || settings.wxAlerts.defaultZones.includes(ugc)) return;
		settings.wxAlerts.defaultZones = [...settings.wxAlerts.defaultZones, ugc];
		wxZoneQuery = '';
		wxZoneResults = [];
	}

	function removeWxZone(ugc: string) {
		if (!settings) return;
		settings.wxAlerts.defaultZones = settings.wxAlerts.defaultZones.filter((z) => z !== ugc);
	}

	function addWxInterruptEvent(event: string) {
		if (!settings || settings.wxAlerts.interruptEvents.includes(event)) return;
		settings.wxAlerts.interruptEvents = [...settings.wxAlerts.interruptEvents, event];
		wxEventQuery = '';
	}

	function removeWxInterruptEvent(event: string) {
		if (!settings) return;
		settings.wxAlerts.interruptEvents = settings.wxAlerts.interruptEvents.filter((e) => e !== event);
	}

	async function loadWxEventTypes() {
		if (wxEventTypes.length) return;
		try {
			wxEventTypes = await api.wxEventTypes();
		} catch {
			// The +/- add-event combobox is simply empty until this succeeds; the
			// existing checklist rows still render from settings.wxAlerts itself.
		}
	}

	// Bounds come from the server (config.Validate's own constants) so this
	// can never drift from what a save will actually accept.
	let wxBufferError = $derived.by(() => {
		if (!settings) return '';
		const lim = settings.wxAlerts.limits;
		if (!lim) return '';
		const v = settings.wxAlerts.defaultBufferMiles;
		if (v === null || v === undefined || Number.isNaN(v)) return 'Enter a number.';
		if (v < lim.bufferMilesMin || v > lim.bufferMilesMax) {
			return `Must be between ${lim.bufferMilesMin} and ${lim.bufferMilesMax} miles.`;
		}
		return '';
	});

	async function saveWxAlerts() {
		if (!settings) return;
		if (wxBufferError) {
			showToast('wxalerts', wxBufferError, 'error');
			return;
		}
		saving['wxalerts'] = true;
		try {
			await api.updateWxAlertsSettings(settings.wxAlerts);
			showToast('wxalerts', 'NWS Alerts settings saved', 'success');
		} catch (e: any) {
			showToast('wxalerts', e.message || 'Save failed', 'error');
		} finally {
			saving['wxalerts'] = false;
		}
	}

	const DURATION_RE = /^\d+(\.\d+)?(ms|s|m|h)$/;

	function setGpsNmeaMode(mode: 'serial' | 'network') {
		if (!settings) return;
		gpsNmeaMode = mode;
		// The config takes device XOR host for nmea — clear the one not shown.
		if (mode === 'serial') settings.gps.host = '';
		else settings.gps.device = '';
	}

	async function saveGPS() {
		if (!settings) return;
		const gps: GpsSettings = settings.gps;
		if (gps.enabled) {
			if (gps.minInterval && !DURATION_RE.test(gps.minInterval)) {
				showToast('gps', 'Min interval must look like "1s" or "500ms"', 'error');
				return;
			}
			if (gps.staleAfter && !DURATION_RE.test(gps.staleAfter)) {
				showToast('gps', 'Stale after must look like "30s" or "1m"', 'error');
				return;
			}
		}
		saving['gps'] = true;
		try {
			const resp = await api.updateGPS(gps);
			if (resp.restartRequired) restartBanner = true;
			showToast('gps', 'GPS settings saved', 'success');
		} catch (e: any) {
			showToast('gps', e.message || 'Save failed', 'error');
		} finally {
			saving['gps'] = false;
		}
	}

	async function saveTileCache() {
		if (!settings) return;
		saving['tilecache'] = true;
		try {
			const resp = await api.updateTileCache(settings.tileCache);
			if (resp.restartRequired) restartBanner = true;
			showToast('tilecache', 'Tile cache settings saved', 'success');
		} catch (e: any) {
			showToast('tilecache', e.message || 'Save failed', 'error');
		} finally {
			saving['tilecache'] = false;
		}
	}

	// Key changes take effect immediately (no restart) — SetAPIKey swaps the
	// live client's key. We re-fetch settings after a save/delete rather than
	// trusting the PUT/DELETE response body (which is just
	// {restartRequired}) so apiKeyConfigured/apiKeySource — and the blanked
	// write-only apiKey field — reflect the server's new state.
	async function saveWhat3Words() {
		if (!settings) return;
		saving['what3words'] = true;
		try {
			const resp = await api.updateWhat3Words(settings.what3words);
			if (resp.restartRequired) restartBanner = true;
			const fresh = await api.getSettings();
			settings.what3words = fresh.what3words;
			showToast('what3words', 'what3words settings saved', 'success');
			await loadW3WStatus();
		} catch (e: any) {
			showToast('what3words', e.message || 'Save failed', 'error');
		} finally {
			saving['what3words'] = false;
		}
	}

	async function removeW3WKey() {
		if (!settings) return;
		saving['what3words'] = true;
		try {
			const resp = await api.deleteWhat3WordsKey();
			if (resp.restartRequired) restartBanner = true;
			const fresh = await api.getSettings();
			settings.what3words = fresh.what3words;
			confirmRemoveW3WKey = false;
			showToast('what3words', 'API key removed', 'success');
			await loadW3WStatus();
		} catch (e: any) {
			showToast('what3words', e.message || 'Remove failed', 'error');
		} finally {
			saving['what3words'] = false;
		}
	}

	// --- Transport helpers ---

	function addTransport(type: string) {
		if (!settings) return;
		const t: TransportSettings = { type };
		if (type === 'aprsis') {
			t.host = 'rotate.aprs2.net';
			t.port = 14580;
		} else if (type === 'kisstcp') {
			t.host = 'localhost';
			t.port = 8001;
			if (!kissListLoaded && !kissTncsLoading) loadKissTncs();
			const highlighted = kissTncs.filter((n) => n.highlight);
			if (highlighted.length === 1) {
				t.host = highlighted[0].host;
				t.port = highlighted[0].port;
			}
		} else if (type === 'serial') {
			t.device = '';
			t.baud = 9600;
			if (!serialListLoaded && !serialPortsLoading) loadSerialPorts();
			const highlighted = serialPorts.filter((p) => p.highlight);
			if (highlighted.length === 1) {
				t.device = highlighted[0].stablePath || highlighted[0].name;
				const prof = serialProfiles.find((p) => p.id === highlighted[0].suggestedProfile);
				if (prof) t.baud = prof.baud;
			}
		}
		settings.transports = [...settings.transports, t];
	}

	function removeTransport(index: number) {
		if (!settings) return;
		settings.transports = settings.transports.filter((_, i) => i !== index);
	}

	let showPIN = $state(false);
	let addTransportType = $state<string | null>(null);

	let showW3WKey = $state(false);
	let confirmRemoveW3WKey = $state(false);
	let w3wKeyPlaceholder = $derived(
		settings?.what3words.apiKeyConfigured ? 'Key configured — leave blank to keep' : 'Paste your what3words API key'
	);
</script>

<div class="settings-panel">
	<!-- Header -->
	<div class="panel-header">
		<h2>Settings</h2>
		<!-- 28px, not the 44px floor: a larger target would grow the panel header. -->
		<CloseButton onClick={() => closePanel()} label="Close settings" size={28} />
	</div>

	<!-- Restart banner -->
	{#if restartBanner}
		<div class="restart-banner">
			<svg width="16" height="16" viewBox="0 0 16 16" fill="none">
				<path d="M8 1l7 14H1L8 1z" stroke="currentColor" stroke-width="1.3" stroke-linejoin="round"/>
				<path d="M8 6v3M8 11.5h.01" stroke="currentColor" stroke-width="1.3" stroke-linecap="round"/>
			</svg>
			<span>Some changes require a restart to take effect.</span>
			<button class="banner-dismiss" onclick={() => { restartBanner = false; }}>Dismiss</button>
		</div>
	{/if}

	<!-- Toast notification -->
	{#if toast}
		<div class="toast" class:toast-error={toast.type === 'error'} class:toast-success={toast.type === 'success'}>
			{toast.message}
		</div>
	{/if}

	{#if loading}
		<div class="loading">
			<div class="skeleton"></div>
			<div class="skeleton"></div>
			<div class="skeleton"></div>
		</div>
	{:else if error}
		<div class="error-state">
			<p>{error}</p>
			<button onclick={loadSettings}>Retry</button>
		</div>
	{:else if settings}
		<div class="sections">
			<!-- Access Requests (admin only) -->
			<PendingApprovals />

			<!-- Units. Deliberately not a collapsible section: it is one binary
			     choice that governs every number in the app — course distance,
			     speed and temperature alike — and it was previously reachable
			     only by opening the collapsed Weather section, where nobody
			     looking for road distances would think to find it. Saves on
			     click; a single preference should not need a Save button. -->
			<div class="units-row">
				<div class="units-copy">
					<span class="units-title">Units</span>
					<span class="units-hint">Distance, speed and temperature</span>
				</div>
				<div class="unit-toggle">
					<button
						class="unit-option"
						class:active={settings.weather.units !== 'imperial'}
						disabled={saving['weather']}
						onclick={() => { if (settings && settings.weather.units !== 'metric') { settings.weather.units = 'metric'; saveWeather(); } }}
					>Metric</button>
					<button
						class="unit-option"
						class:active={settings.weather.units === 'imperial'}
						disabled={saving['weather']}
						onclick={() => { if (settings && settings.weather.units !== 'imperial') { settings.weather.units = 'imperial'; saveWeather(); } }}
					>Imperial</button>
				</div>
			</div>

			<!-- Station -->
			<div class="section" class:open={openSections.station}>
				<button class="section-header" onclick={() => toggle('station')}>
					<span class="section-title">Station</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.station}
					<div class="section-body">
						<div class="field-row">
							<label for="st-callsign">Callsign</label>
							<input id="st-callsign" type="text" bind:value={settings.station.callsign} placeholder="W1AW" />
						</div>
						<div class="field-row">
							<label for="st-ssid">SSID</label>
							<input id="st-ssid" type="number" min="0" max="15" bind:value={settings.station.ssid} />
						</div>
						<div class="field-group">
							<div class="field-row half">
								<label for="st-lat">Latitude</label>
								<input id="st-lat" type="number" step="0.0001" bind:value={settings.station.lat} />
							</div>
							<div class="field-row half">
								<label for="st-lon">Longitude</label>
								<input id="st-lon" type="number" step="0.0001" bind:value={settings.station.lon} />
							</div>
						</div>
						<div class="field-group">
							<div class="field-row half">
								<label for="st-symtable">Symbol Table</label>
								<input id="st-symtable" type="text" maxlength="1" bind:value={settings.station.symbolTable} placeholder="/" />
							</div>
							<div class="field-row half">
								<label for="st-symcode">Symbol Code</label>
								<input id="st-symcode" type="text" maxlength="1" bind:value={settings.station.symbolCode} placeholder="-" />
							</div>
						</div>
						<div class="field-row">
							<label for="st-comment">Comment</label>
							<input id="st-comment" type="text" bind:value={settings.station.comment} />
						</div>
						<div class="field-subhead">Digipeater path</div>
						<p class="field-help">
							New-N digipeater paths. Mobile (WIDE1-1,WIDE2-1) is the usual RF default.
							Use Fixed for a well-sited home station; Rural only in sparse areas.
							Internet (TCPIP*) is APRS-IS only. RELAY, WIDE, TRACE, and WIDE3+ are rejected.
						</p>
						<PathSelect id="st-msg-path" label="Messages" bind:value={settings.station.messagePath} />
						<PathSelect id="st-bcn-path" label="Beacons & objects" bind:value={settings.station.beaconPath} />
						<div class="field-row">
							<label for="st-maxpts">Track Max Points</label>
							<input id="st-maxpts" type="number" min="0" bind:value={settings.station.trackMaxPoints} />
						</div>
						<div class="field-group">
							<div class="field-row half">
								<label for="st-stale">Stale Timeout</label>
								<input id="st-stale" type="text" bind:value={settings.station.staleTimeout} placeholder="1h20m0s" />
							</div>
							<div class="field-row half">
								<label for="st-dedup">Dedup Window</label>
								<input id="st-dedup" type="text" bind:value={settings.station.dedupWindow} placeholder="30s" />
							</div>
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveStation} disabled={saving['station']}>
								{saving['station'] ? 'Saving...' : 'Save Station'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Transports -->
			<div class="section" class:open={openSections.transports}>
				<button class="section-header" onclick={() => toggle('transports')}>
					<span class="section-title">Transports</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.transports}
					<div class="section-body">
						{#each settings.transports as t, i}
							<div class="transport-card">
								<div class="transport-header">
									<span class="transport-type">{t.type.toUpperCase()}</span>
									<CloseButton
										onClick={() => removeTransport(i)}
										label="Remove transport"
										size={24}
										iconSize={14}
										tone="danger"
									/>
								</div>
								<div class="field-row">
									<label for="t{i}-name">Name</label>
									<input id="t{i}-name" type="text" bind:value={t.name} placeholder="Optional label (e.g. HA2 BT TNC)" />
								</div>
								{#if t.type === 'aprsis'}
									<div class="field-group">
										<div class="field-row half">
											<label for="t{i}-host">Host</label>
											<input id="t{i}-host" type="text" bind:value={t.host} />
										</div>
										<div class="field-row half">
											<label for="t{i}-port">Port</label>
											<input id="t{i}-port" type="number" bind:value={t.port} />
										</div>
									</div>
									<div class="field-row">
										<!-- svelte-ignore a11y_label_has_associated_control -->
										<label>Filter</label>
										<FilterBuilder value={t.filter ?? ''} oninput={(v) => { t.filter = v; }} />
									</div>
									<div class="field-group">
										<div class="field-row half">
											<label for="t{i}-call">Callsign</label>
											<input id="t{i}-call" type="text" bind:value={t.callsign} placeholder="Override" />
										</div>
										<div class="field-row half">
											<label for="t{i}-pass">Passcode</label>
											<input id="t{i}-pass" type="password" bind:value={t.passcode} placeholder="***" />
										</div>
									</div>
								{:else if t.type === 'kisstcp'}
									<KissTcpFields
										idPrefix={"t" + i}
										bind:host={t.host}
										bind:port={t.port}
										tncs={kissTncs}
										tncsLoading={kissTncsLoading}
										tncsError={kissTncsError}
										onrefresh={loadKissTncs}
										liveStatus={$transports.find((s) => s.id === kissTcpTransportId(settings?.transports ?? [], i)) ?? null}
									/>
								{:else if t.type === 'serial'}
									<SerialPortFields
										idPrefix={"t" + i}
										bind:device={t.device}
										bind:baud={t.baud}
										ports={serialPorts}
										hostOS={serialHostOS}
										profiles={serialProfiles}
										baudRates={serialBaudRates}
										portsLoading={serialPortsLoading}
										portsError={serialPortsError}
										onrefresh={loadSerialPorts}
										liveStatus={$transports.find((s) => s.id === serialTransportId(settings?.transports ?? [], i)) ?? null}
									/>
								{/if}
							</div>
						{/each}

						<div class="add-transport">
							{#if addTransportType}
								<div class="type-picker">
									<button class="type-option" onclick={() => { addTransport('aprsis'); addTransportType = null; }}>APRS-IS</button>
									<button class="type-option" onclick={() => { addTransport('kisstcp'); addTransportType = null; }}>KISS TCP</button>
									<button class="type-option" onclick={() => { addTransport('serial'); addTransportType = null; }}>Serial</button>
									<button class="type-cancel" onclick={() => { addTransportType = null; }}>Cancel</button>
								</div>
							{:else}
								<button class="add-btn" onclick={() => { addTransportType = 'pick'; }}>+ Add Transport</button>
							{/if}
						</div>

						<div class="section-actions">
							<button class="save-btn" onclick={saveTransports} disabled={saving['transports']}>
								{saving['transports'] ? 'Saving...' : 'Save Transports'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Live GPS -->
			<div class="section" class:open={openSections.gps}>
				<button class="section-header" onclick={() => toggle('gps')}>
					<span class="section-title">Live GPS</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.gps}
					<div class="section-body">
						<div class="field-row toggle-row">
							<label for="gps-enabled">Enabled</label>
							<input id="gps-enabled" type="checkbox" bind:checked={settings.gps.enabled} />
						</div>
						<p class="field-help">Turning this on or off requires a restart to take effect.</p>

						<div class="field-row">
							<!-- svelte-ignore a11y_label_has_associated_control -->
							<label>Source</label>
							<div class="unit-toggle">
								<button
									class="unit-option"
									class:active={settings.gps.type === 'gpsd'}
									disabled={!settings.gps.enabled}
									onclick={() => { if (settings) settings.gps.type = 'gpsd'; }}
								>gpsd</button>
								<button
									class="unit-option"
									class:active={settings.gps.type === 'nmea'}
									disabled={!settings.gps.enabled}
									onclick={() => { if (settings) settings.gps.type = 'nmea'; }}
								>NMEA</button>
								<button
									class="unit-option"
									class:active={settings.gps.type === 'modemmanager'}
									disabled={!settings.gps.enabled}
									onclick={() => { if (settings) settings.gps.type = 'modemmanager'; }}
								>Modem</button>
							</div>
						</div>

						{#if settings.gps.type === 'nmea'}
							<div class="field-row">
								<!-- svelte-ignore a11y_label_has_associated_control -->
								<label>Connection</label>
								<div class="unit-toggle">
									<button
										class="unit-option"
										class:active={gpsNmeaMode === 'serial'}
										disabled={!settings.gps.enabled}
										onclick={() => setGpsNmeaMode('serial')}
									>Serial</button>
									<button
										class="unit-option"
										class:active={gpsNmeaMode === 'network'}
										disabled={!settings.gps.enabled}
										onclick={() => setGpsNmeaMode('network')}
									>Network</button>
								</div>
							</div>

							{#if gpsNmeaMode === 'serial'}
								<SerialPortFields
									idPrefix="gps"
									bind:device={settings.gps.device}
									bind:baud={settings.gps.baud}
									ports={serialPorts}
									hostOS={serialHostOS}
									profiles={serialProfiles}
									baudRates={serialBaudRates}
									portsLoading={serialPortsLoading}
									portsError={serialPortsError}
									onrefresh={loadSerialPorts}
									liveStatus={null}
								/>
							{:else}
								<div class="field-group">
									<div class="field-row half">
										<label for="gps-nmea-host">Host</label>
										<input id="gps-nmea-host" type="text" bind:value={settings.gps.host} disabled={!settings.gps.enabled} />
									</div>
									<div class="field-row half">
										<label for="gps-nmea-port">Port</label>
										<input id="gps-nmea-port" type="number" bind:value={settings.gps.port} disabled={!settings.gps.enabled} />
									</div>
								</div>
							{/if}
						{:else if settings.gps.type === 'gpsd'}
							<div class="field-group">
								<div class="field-row half">
									<label for="gps-host">Host</label>
									<input id="gps-host" type="text" bind:value={settings.gps.host} placeholder="127.0.0.1" disabled={!settings.gps.enabled} />
								</div>
								<div class="field-row half">
									<label for="gps-port">Port</label>
									<input id="gps-port" type="number" bind:value={settings.gps.port} placeholder="2947" disabled={!settings.gps.enabled} />
								</div>
							</div>
						{:else}
							<div class="field-row">
								<label for="gps-modem">Modem</label>
								<input
									id="gps-modem"
									type="text"
									bind:value={settings.gps.device}
									placeholder="first GPS-capable modem"
									disabled={!settings.gps.enabled}
								/>
							</div>
							<p class="field-help">
								Uses the GNSS receiver inside an LTE modem via ModemManager (Linux only).
								Leave blank to use the first GPS-capable modem, or enter a modem index
								("0") or a D-Bus object path. Requires a polkit rule granting this user
								the ModemManager Device.Control and Location actions — see the
								<a href="https://github.com/longjos/Nymeria/wiki/ModemManager-GPS" target="_blank" rel="noopener noreferrer">ModemManager GPS wiki page</a>.
								Host, port, and baud are not used for this source.
							</p>
						{/if}

						<div class="field-group">
							<div class="field-row half">
								<label for="gps-min-interval">Min interval</label>
								<input id="gps-min-interval" type="text" bind:value={settings.gps.minInterval} placeholder="1s" disabled={!settings.gps.enabled} />
							</div>
							<div class="field-row half">
								<label for="gps-stale-after">Stale after</label>
								<input id="gps-stale-after" type="text" bind:value={settings.gps.staleAfter} placeholder="30s" disabled={!settings.gps.enabled} />
							</div>
						</div>

						<div class="field-row toggle-row">
							<label for="gps-use-for-beacon">Use for beacon</label>
							<input id="gps-use-for-beacon" type="checkbox" bind:checked={settings.gps.useForBeacon} disabled={!settings.gps.enabled} />
						</div>
						<p class="field-help">
							Beacons use the live fix when it is fresher than "Stale after"; otherwise they fall back to the station latitude/longitude.
						</p>

						<div class="section-actions">
							<button class="save-btn" onclick={saveGPS} disabled={saving['gps']}>
								{saving['gps'] ? 'Saving...' : 'Save GPS'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Beacon -->
			<div class="section" class:open={openSections.beacon}>
				<button class="section-header" onclick={() => toggle('beacon')}>
					<span class="section-title">Beacon</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.beacon}
					<div class="section-body">
						<div class="field-row toggle-row">
							<label for="bcn-enabled">Enabled</label>
							<input id="bcn-enabled" type="checkbox" bind:checked={settings.beacon.enabled} />
						</div>
						<div class="field-row">
							<label for="bcn-interval">Interval</label>
							<input id="bcn-interval" type="text" bind:value={settings.beacon.interval} placeholder="10m0s" />
						</div>
						<div class="field-row">
							<label for="bcn-comment">Comment</label>
							<input id="bcn-comment" type="text" bind:value={settings.beacon.comment} />
						</div>
						<p class="field-help beacon-path-line">
							Position reports go
							<PathHint kind="beacon" />
							— change under Station → Digipeater path.
						</p>
						<div class="section-actions">
							<button class="save-btn" onclick={saveBeacon} disabled={saving['beacon']}>
								{saving['beacon'] ? 'Saving...' : 'Save Beacon'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Session -->
			<div class="section" class:open={openSections.session}>
				<button class="section-header" onclick={() => toggle('session')}>
					<span class="section-title">Session</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.session}
					<div class="section-body">
						<div class="field-row">
							<label for="sess-pin">PIN</label>
							<div class="pin-field">
								{#if showPIN}
									<input id="sess-pin" type="text" bind:value={settings.session.pin} placeholder="No PIN set" />
								{:else}
									<input id="sess-pin" type="password" bind:value={settings.session.pin} placeholder="No PIN set" />
								{/if}
								<button class="pin-toggle" onclick={() => { showPIN = !showPIN; }}>
									{showPIN ? 'Hide' : 'Show'}
								</button>
							</div>
						</div>
						<div class="field-row">
							<label for="sess-timeout">Inactivity Timeout</label>
							<input id="sess-timeout" type="text" bind:value={settings.session.inactivityTimeout} placeholder="30m0s" />
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveSession} disabled={saving['session']}>
								{saving['session'] ? 'Saving...' : 'Save Session'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Logging -->
			<div class="section" class:open={openSections.logging}>
				<button class="section-header" onclick={() => toggle('logging')}>
					<span class="section-title">Logging</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.logging}
					<div class="section-body">
						<div class="field-row">
							<label for="log-level">Level</label>
							<select id="log-level" bind:value={settings.logging.level}>
								<option value="debug">Debug</option>
								<option value="info">Info</option>
								<option value="warn">Warn</option>
								<option value="error">Error</option>
							</select>
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveLogging} disabled={saving['logging']}>
								{saving['logging'] ? 'Saving...' : 'Save Logging'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Weather -->
			<div class="section" class:open={openSections.weather}>
				<button class="section-header" onclick={() => toggle('weather')}>
					<span class="section-title">Weather</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.weather}
					<div class="section-body">
						<div class="field-row">
							<label for="wx-retention">Retention Days</label>
							<input id="wx-retention" type="number" min="1" bind:value={settings.weather.retentionDays} />
						</div>

						<!-- Station-reading min/max highlighting (internal, unrelated to NWS
						     Alerts below — decision 4 keeps the word "alert" meaning exactly
						     one thing in this app, so the UI label here is "Reading thresholds". -->
						<div class="field-subhead">Reading thresholds</div>
						<div class="field-row half-pair">
							<label for="wx-temp-min">Temperature threshold</label>
							<input id="wx-temp-min" type="number" placeholder="Min °C" value={settings.weather.alerts?.temperature?.min ?? ''} oninput={(e) => setThreshold('temperature', 'min', (e.target as HTMLInputElement).value)} />
							<input type="number" placeholder="Max °C" value={settings.weather.alerts?.temperature?.max ?? ''} oninput={(e) => setThreshold('temperature', 'max', (e.target as HTMLInputElement).value)} />
						</div>
						<div class="field-row half-pair">
							<label for="wx-wind-min">Wind threshold</label>
							<input id="wx-wind-min" type="number" placeholder="Min km/h" value={settings.weather.alerts?.windSpeed?.min ?? ''} oninput={(e) => setThreshold('windSpeed', 'min', (e.target as HTMLInputElement).value)} />
							<input type="number" placeholder="Max km/h" value={settings.weather.alerts?.windSpeed?.max ?? ''} oninput={(e) => setThreshold('windSpeed', 'max', (e.target as HTMLInputElement).value)} />
						</div>
						<div class="field-row half-pair">
							<label for="wx-gust-min">Gust threshold</label>
							<input id="wx-gust-min" type="number" placeholder="Min km/h" value={settings.weather.alerts?.windGust?.min ?? ''} oninput={(e) => setThreshold('windGust', 'min', (e.target as HTMLInputElement).value)} />
							<input type="number" placeholder="Max km/h" value={settings.weather.alerts?.windGust?.max ?? ''} oninput={(e) => setThreshold('windGust', 'max', (e.target as HTMLInputElement).value)} />
						</div>
						<p class="field-help">Readings outside these limits are highlighted on station cards.</p>

						<div class="section-actions">
							<button class="save-btn" onclick={saveWeather} disabled={saving['weather']}>
								{saving['weather'] ? 'Saving...' : 'Save Weather'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- NWS Alerts -->
			<div class="section" id="settings-section-wxalerts" class:open={openSections.wxalerts}>
				<button class="section-header" onclick={() => toggle('wxalerts')}>
					<span class="section-title">NWS Alerts</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.wxalerts}
					<div class="section-body">
						<div class="field-row toggle-row">
							<label for="wxa-enabled">Enabled</label>
							<input id="wxa-enabled" type="checkbox" bind:checked={settings.wxAlerts.enabled} />
						</div>
						<p class="field-help">Applies immediately — no restart needed.</p>

						<div class="field-row">
							<label for="wxa-contact">Contact e-mail</label>
							<input id="wxa-contact" type="text" placeholder="ops@example.org" bind:value={settings.wxAlerts.contact} required={settings.wxAlerts.enabled} />
						</div>
						<p class="field-help">NWS requires a contact in the User-Agent header and returns 403 without one.</p>

						<div class="field-row">
							<label for="wxa-poll">Poll interval</label>
							<select id="wxa-poll" bind:value={settings.wxAlerts.pollInterval}>
								<option value="30s">30s</option>
								<option value="60s">60s</option>
								<option value="120s">120s</option>
								<option value="300s">300s</option>
							</select>
						</div>
						<p class="field-help">
							NWS asks for no more than one request every 30 s.
							{#if settings.wxAlerts.limits}
								Accepted range {settings.wxAlerts.limits.pollIntervalMin}–{settings.wxAlerts.limits.pollIntervalMax}.
							{/if}
						</p>

						<div class="field-row">
							<label for="wxa-buffer">
								Default buffer (mi)
								{#if settings.wxAlerts.limits}
									<span class="field-range">{settings.wxAlerts.limits.bufferMilesMin}–{settings.wxAlerts.limits.bufferMilesMax}</span>
								{/if}
							</label>
							<input
								id="wxa-buffer"
								type="number"
								min={settings.wxAlerts.limits?.bufferMilesMin ?? 2}
								max={settings.wxAlerts.limits?.bufferMilesMax ?? 50}
								step="1"
								aria-describedby="wxa-buffer-help"
								aria-invalid={wxBufferError ? 'true' : 'false'}
								class:input-invalid={!!wxBufferError}
								bind:value={settings.wxAlerts.defaultBufferMiles}
							/>
						</div>
						<p id="wxa-buffer-help" class="field-help" class:field-help-error={!!wxBufferError}>
							{#if wxBufferError}
								{wxBufferError}
							{:else if settings.wxAlerts.limits}
								How far past the watch area still counts as "in area". Accepted range
								{settings.wxAlerts.limits.bufferMilesMin}–{settings.wxAlerts.limits.bufferMilesMax} miles.
							{/if}
						</p>

						<div class="field-row toggle-row">
							<label for="wxa-sounds">Sounds on interrupt</label>
							<input id="wxa-sounds" type="checkbox" bind:checked={settings.wxAlerts.sounds} />
						</div>

						<div class="field-subhead">Home zones</div>
						<p class="field-help">Always watched, even with no net open.</p>
						<div class="wx-chip-list">
							{#each settings.wxAlerts.defaultZones as ugc (ugc)}
								<span class="wx-chip">
									{ugc}
									<button type="button" onclick={() => removeWxZone(ugc)} aria-label="Remove {ugc}">&times;</button>
								</span>
							{/each}
						</div>
						<input
							class="field-search"
							type="text"
							placeholder="Search zones…"
							value={wxZoneQuery}
							oninput={(e) => handleWxZoneQuery((e.target as HTMLInputElement).value)}
						/>
						{#if wxZoneResults.length}
							<div class="wx-chip-list">
								{#each wxZoneResults as z (z.ugc)}
									<button type="button" class="wx-chip wx-chip-add" onclick={() => addWxZone(z.ugc)}>+ {z.name} ({z.ugc})</button>
								{/each}
							</div>
						{/if}

						<div class="field-subhead">Default interrupt events</div>
						<div class="wx-chip-list">
							{#each settings.wxAlerts.interruptEvents as event (event)}
								<span class="wx-chip">
									{event}
									<button type="button" onclick={() => removeWxInterruptEvent(event)} aria-label="Remove {event}">&times;</button>
								</span>
							{/each}
						</div>
						<input
							class="field-search"
							type="text"
							placeholder="+ add event…"
							value={wxEventQuery}
							oninput={(e) => (wxEventQuery = (e.target as HTMLInputElement).value)}
						/>
						{#if wxEventQuery && wxEventOptions.length}
							<div class="wx-chip-list">
								{#each wxEventOptions.slice(0, 8) as e (e.event)}
									<button type="button" class="wx-chip wx-chip-add" onclick={() => addWxInterruptEvent(e.event)}>+ {e.event}</button>
								{/each}
							</div>
						{/if}

						<div class="field-row">
							<label for="wxa-watch-notify">Watches notify as</label>
							<select id="wxa-watch-notify" bind:value={settings.wxAlerts.watchNotify}>
								<option value="toast">Toast</option>
								<option value="badge">Badge only</option>
							</select>
						</div>
						<div class="field-row">
							<label for="wxa-advisory-notify">Advisories notify as</label>
							<select id="wxa-advisory-notify" bind:value={settings.wxAlerts.advisoryNotify}>
								<option value="badge">Badge only</option>
								<option value="panel">Panel only</option>
							</select>
						</div>
						<div class="field-row">
							<label for="wxa-statement-notify">Statements</label>
							<input id="wxa-statement-notify" type="text" value="Panel only" disabled />
						</div>

						<p class="field-help wx-floor-text">{FLOOR_TEXT}</p>

						<div class="wx-status-box">
							NWS &middot;
							{#if $wxLinkStatus.lastSuccessAt}
								last successful fetch {clockWithSeconds($wxLinkStatus.lastSuccessAt)}
							{:else}
								no successful fetch yet
							{/if}
							&middot; {$wxLinkStatus.regionCount} alerts in region &middot; {$wxLinkStatus.inAreaCount} in watch area &middot; zones cached {$wxLinkStatus.zonesCached}
						</div>

						<div class="section-actions">
							<button class="save-btn" onclick={saveWxAlerts} disabled={saving['wxalerts'] || !!wxBufferError}>
								{saving['wxalerts'] ? 'Saving...' : 'Save NWS Alerts'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Tile Cache -->
			<div class="section" class:open={openSections.tilecache}>
				<button class="section-header" onclick={() => toggle('tilecache')}>
					<span class="section-title">Tile Cache</span>
					<span class="section-badge restart">Restart</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.tilecache}
					<div class="section-body">
						<div class="field-row toggle-row">
							<label for="tc-enabled">Enabled</label>
							<input id="tc-enabled" type="checkbox" bind:checked={settings.tileCache.enabled} />
						</div>
						<div class="field-row">
							<label for="tc-dir">Data Directory</label>
							<input id="tc-dir" type="text" bind:value={settings.tileCache.dataDir} placeholder="./tiles" />
						</div>
						<div class="field-row">
							<label for="tc-url">Tile URL</label>
							<input id="tc-url" type="text" bind:value={settings.tileCache.tileUrl} />
						</div>
						<div class="field-row">
							<label for="tc-zoom">Max Zoom</label>
							<input id="tc-zoom" type="number" min="1" max="20" bind:value={settings.tileCache.maxZoom} />
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveTileCache} disabled={saving['tilecache']}>
								{saving['tilecache'] ? 'Saving...' : 'Save Tile Cache'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- what3words -->
			<div class="section" id="settings-section-what3words" class:open={openSections.what3words}>
				<button class="section-header" onclick={() => toggle('what3words')}>
					<span class="section-title">what3words</span>
					<span class="section-badge live">Live</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.what3words}
					<div class="section-body">
						<p class="field-help">
							Turn three words heard on the radio into a map pin. Get a free key at
							<a href="https://accounts.what3words.com" target="_blank" rel="noopener noreferrer">accounts.what3words.com</a>
							— the key stays on this server and is never sent to browsers.
						</p>
						<div class="field-row toggle-row">
							<label for="w3w-enabled">Enabled</label>
							<input id="w3w-enabled" type="checkbox" bind:checked={settings.what3words.enabled} />
						</div>
						<div class="field-row">
							<!-- svelte-ignore a11y_label_has_associated_control -->
							<label for="w3w-key">API Key</label>
							<div class="pin-field">
								{#if showW3WKey}
									<input id="w3w-key" type="text" bind:value={settings.what3words.apiKey} placeholder={w3wKeyPlaceholder} disabled={settings.what3words.apiKeySource === 'env'} />
								{:else}
									<input id="w3w-key" type="password" bind:value={settings.what3words.apiKey} placeholder={w3wKeyPlaceholder} disabled={settings.what3words.apiKeySource === 'env'} />
								{/if}
								<button type="button" class="pin-toggle" onclick={() => { showW3WKey = !showW3WKey; }}>
									{showW3WKey ? 'Hide' : 'Show'}
								</button>
							</div>
							<div class="w3w-key-status">
								{#if settings.what3words.apiKeySource === 'env'}
									<span class="w3w-status-dot muted"></span>
									<span class="field-help">Set by NYMERIA_W3W_API_KEY — edit the environment to change it.</span>
								{:else if settings.what3words.apiKeyConfigured}
									<span class="w3w-status-dot ok"></span>
									<span class="field-help">Key configured</span>
									{#if !confirmRemoveW3WKey}
										<button type="button" class="btn-mini" onclick={() => { confirmRemoveW3WKey = true; }}>Remove key</button>
									{:else}
										<span class="w3w-remove-confirm">
											Remove key?
											<button type="button" class="btn-mini" onclick={removeW3WKey} disabled={saving['what3words']}>Remove</button>
											<button type="button" class="btn-mini" onclick={() => { confirmRemoveW3WKey = false; }}>Cancel</button>
										</span>
									{/if}
								{:else}
									<span class="w3w-status-dot muted"></span>
									<span class="field-help">No key — feature hidden</span>
								{/if}
							</div>
						</div>
						<div class="field-row">
							<label for="w3w-baseurl">Base URL</label>
							<input id="w3w-baseurl" type="text" bind:value={settings.what3words.baseUrl} placeholder="https://api.what3words.com/v3" />
						</div>
						<div class="field-row">
							<label for="w3w-results">Autosuggest Rows</label>
							<input id="w3w-results" type="number" min="1" max="10" bind:value={settings.what3words.results} />
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveWhat3Words} disabled={saving['what3words']}>
								{saving['what3words'] ? 'Saving...' : 'Save what3words'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Server -->
			<div class="section" class:open={openSections.server}>
				<button class="section-header" onclick={() => toggle('server')}>
					<span class="section-title">Server</span>
					<span class="section-badge restart">Restart</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.server}
					<div class="section-body">
						<div class="field-row">
							<label for="srv-listen">Listen Address</label>
							<input id="srv-listen" type="text" bind:value={settings.server.listen} placeholder=":8080" />
						</div>
						<div class="section-actions">
							<button class="save-btn" onclick={saveServer} disabled={saving['server']}>
								{saving['server'] ? 'Saving...' : 'Save Server'}
							</button>
						</div>
					</div>
				{/if}
			</div>

			<!-- Tailgate (admin): the phone-system link -->
			{#if $canAdmin}
				<div class="section" id="settings-section-tailgate" class:open={openSections.tailgate}>
					<button
						class="section-header"
						onclick={() => toggle('tailgate')}
						aria-expanded={openSections.tailgate}
						aria-controls="settings-body-tailgate"
					>
						<span class="section-title">Tailgate</span>
						{#if $tailgateLink.linked}
							<span class="section-badge live">Live</span>
						{/if}
						<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none" aria-hidden="true">
							<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
						</svg>
					</button>
					{#if openSections.tailgate}
						<div class="section-body" id="settings-body-tailgate">
							<TailgateSettings />
						</div>
					{/if}
				</div>
			{/if}

			<!-- Database (read-only) -->
			<div class="section" class:open={openSections.database}>
				<button class="section-header" onclick={() => toggle('database')}>
					<span class="section-title">Database</span>
					<span class="section-badge readonly">Read-only</span>
					<svg class="chevron" width="14" height="14" viewBox="0 0 16 16" fill="none">
						<path d="M4 6l4 4 4-4" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
					</svg>
				</button>
				{#if openSections.database}
					<div class="section-body">
						<div class="field-row">
							<!-- svelte-ignore a11y_label_has_associated_control -->
							<label>Path</label>
							<div class="readonly-value">{settings.store.path}</div>
						</div>
					</div>
				{/if}
			</div>
		</div>
	{/if}
</div>

<style>
	.settings-panel {
		display: flex;
		flex-direction: column;
		height: 100%;
		overflow: hidden;
	}

	.panel-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: var(--space-md);
		border-bottom: 1px solid var(--color-primary);
		flex-shrink: 0;
	}

	.panel-header h2 {
		font-size: 1rem;
		font-weight: 600;
		margin: 0;
		color: var(--color-text);
	}

	/* Restart banner */
	.restart-banner {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-sm) var(--space-md);
		background: rgba(234, 179, 8, 0.12);
		border-bottom: 1px solid rgba(234, 179, 8, 0.3);
		color: #fbbf24;
		font-size: 0.78rem;
		flex-shrink: 0;
	}

	.restart-banner span {
		flex: 1;
	}

	.banner-dismiss {
		background: none;
		border: 1px solid rgba(234, 179, 8, 0.3);
		color: #fbbf24;
		border-radius: var(--radius-sm);
		padding: 2px 8px;
		font-size: 0.7rem;
		cursor: pointer;
	}

	.banner-dismiss:hover {
		background: rgba(234, 179, 8, 0.15);
	}

	/* Toast */
	.toast {
		position: absolute;
		top: 60px;
		left: 50%;
		transform: translateX(-50%);
		padding: 6px 16px;
		border-radius: var(--radius-md);
		font-size: 0.78rem;
		font-weight: 500;
		z-index: 10;
		animation: toastIn 0.2s ease-out;
	}

	.toast-success {
		background: rgba(34, 197, 94, 0.15);
		border: 1px solid rgba(34, 197, 94, 0.3);
		color: #4ade80;
	}

	.toast-error {
		background: rgba(239, 68, 68, 0.15);
		border: 1px solid rgba(239, 68, 68, 0.3);
		color: #f87171;
	}

	@keyframes toastIn {
		from { opacity: 0; transform: translateX(-50%) translateY(-8px); }
		to { opacity: 1; transform: translateX(-50%) translateY(0); }
	}

	/* Loading */
	.loading {
		padding: var(--space-md);
		display: flex;
		flex-direction: column;
		gap: var(--space-md);
	}

	.skeleton {
		height: 48px;
		border-radius: var(--radius-md);
		background: var(--color-primary);
		animation: shimmer 1.5s infinite;
	}

	@keyframes shimmer {
		0% { opacity: 0.5; }
		50% { opacity: 0.8; }
		100% { opacity: 0.5; }
	}

	.error-state {
		padding: var(--space-lg);
		text-align: center;
		color: var(--color-text-muted);
	}

	.error-state button {
		margin-top: var(--space-md);
		padding: 6px 16px;
		background: var(--color-accent);
		color: white;
		border: none;
		border-radius: var(--radius-sm);
		cursor: pointer;
	}

	/* Sections */
	.sections {
		flex: 1;
		overflow-y: auto;
		padding-bottom: var(--space-lg);
	}

	.section {
		border-bottom: 1px solid var(--color-primary);
	}

	.section-header {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		width: 100%;
		padding: var(--space-sm) var(--space-md);
		background: none;
		border: none;
		color: var(--color-text);
		cursor: pointer;
		font-size: 0.85rem;
		font-weight: 600;
		text-align: left;
		transition: background var(--duration-fast);
	}

	.section-header:hover {
		background: rgba(255, 255, 255, 0.03);
	}

	.section-title {
		flex: 1;
	}

	.section-badge {
		font-size: 0.6rem;
		font-weight: 600;
		padding: 1px 6px;
		border-radius: 10px;
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}

	.section-badge.live {
		background: rgba(34, 197, 94, 0.15);
		color: #4ade80;
		border: 1px solid rgba(34, 197, 94, 0.25);
	}

	.section-badge.restart {
		background: rgba(234, 179, 8, 0.12);
		color: #fbbf24;
		border: 1px solid rgba(234, 179, 8, 0.25);
	}

	.section-badge.readonly {
		background: rgba(148, 163, 184, 0.1);
		color: var(--color-text-muted);
		border: 1px solid rgba(148, 163, 184, 0.2);
	}

	.chevron {
		transition: transform var(--duration-fast);
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	.section.open .chevron {
		transform: rotate(180deg);
	}

	.section-body {
		padding: 0 var(--space-md) var(--space-md);
	}

	/* Fields */
	.field-row {
		margin-bottom: var(--space-sm);
	}

	.field-row label {
		display: block;
		font-size: 0.72rem;
		color: var(--color-text-muted);
		margin-bottom: 2px;
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}

	.field-row input[type="text"],
	.field-row input[type="number"],
	.field-row input[type="password"],
	.field-row select {
		width: 100%;
		padding: 6px 10px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.08);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.82rem;
		font-family: inherit;
		outline: none;
		transition: border-color var(--duration-fast);
	}

	.field-row input:focus,
	.field-row select:focus {
		border-color: var(--color-accent);
	}

	.field-row select {
		appearance: none;
		cursor: pointer;
	}

	.field-group {
		display: flex;
		gap: var(--space-sm);
	}

	.field-subhead {
		margin: var(--space-md) 0 var(--space-xs);
		font-size: 0.72rem;
		font-weight: 600;
		color: var(--color-text);
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}

	.field-help {
		margin: 0 0 var(--space-sm);
		font-size: 0.72rem;
		color: var(--color-text-muted);
		line-height: 1.4;
	}

	.beacon-path-line {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 0.35em;
	}

	.field-row.half {
		flex: 1;
	}

	.field-row.half-pair {
		display: flex;
		align-items: flex-end;
		gap: var(--space-sm);
	}
	.field-row.half-pair label {
		flex: 0 0 100%;
	}
	.field-row.half-pair input {
		flex: 1;
	}

	.field-search {
		width: 100%;
		padding: 6px 10px;
		margin-bottom: var(--space-xs);
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.08);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.8rem;
		font-family: inherit;
		outline: none;
	}

	.wx-chip-list {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
		margin-bottom: var(--space-xs);
	}

	.wx-chip {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 3px 8px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.1);
		border-radius: var(--radius-full);
		font-size: 0.72rem;
		color: var(--color-text);
	}

	.wx-chip button {
		background: none;
		border: none;
		color: var(--color-text-muted);
		cursor: pointer;
		padding: 0;
		font-size: 0.85rem;
		line-height: 1;
	}

	.wx-chip.wx-chip-add {
		cursor: pointer;
		color: var(--color-accent);
		border-color: var(--color-accent);
	}

	.field-range {
		margin-left: var(--space-1);
		font-size: var(--font-size-xs);
		font-weight: 400;
		color: var(--color-text-muted);
	}
	.input-invalid {
		border-color: var(--color-error);
	}
	.field-help-error {
		color: var(--color-error-text);
	}

	.wx-floor-text {
		color: var(--color-text);
		padding: var(--space-sm);
		background: var(--color-primary);
		border-radius: var(--radius-sm);
	}

	.wx-status-box {
		margin-bottom: var(--space-sm);
		padding: var(--space-sm);
		background: var(--color-primary);
		border-radius: var(--radius-sm);
		font-size: 0.72rem;
		color: var(--color-text-muted);
		line-height: 1.5;
	}

	.toggle-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		flex-direction: row;
	}

	.toggle-row label {
		margin-bottom: 0;
	}

	.toggle-row input[type="checkbox"] {
		width: 36px;
		height: 20px;
		appearance: none;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.15);
		border-radius: 10px;
		cursor: pointer;
		position: relative;
		transition: background var(--duration-fast);
	}

	.toggle-row input[type="checkbox"]::after {
		content: '';
		position: absolute;
		top: 2px;
		left: 2px;
		width: 14px;
		height: 14px;
		background: var(--color-text-muted);
		border-radius: 50%;
		transition: transform var(--duration-fast), background var(--duration-fast);
	}

	.toggle-row input[type="checkbox"]:checked {
		background: rgba(34, 197, 94, 0.2);
		border-color: rgba(34, 197, 94, 0.4);
	}

	.toggle-row input[type="checkbox"]:checked::after {
		transform: translateX(16px);
		background: #4ade80;
	}

	.readonly-value {
		padding: 6px 10px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.05);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		font-size: 0.82rem;
		font-family: monospace;
	}

	/* PIN field */
	.pin-field {
		display: flex;
		gap: var(--space-xs);
	}

	.pin-field input {
		flex: 1;
		padding: 6px 10px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.08);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.82rem;
		font-family: inherit;
		outline: none;
	}

	.pin-field input:focus {
		border-color: var(--color-accent);
	}

	.pin-toggle {
		padding: 4px 8px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.08);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		font-size: 0.7rem;
		white-space: nowrap;
	}

	.pin-toggle:hover {
		color: var(--color-text);
	}

	/* what3words key status row */
	.w3w-key-status {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		margin-top: var(--space-xs);
		flex-wrap: wrap;
	}

	.w3w-key-status .field-help {
		margin: 0;
	}

	.w3w-status-dot {
		width: 7px;
		height: 7px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.w3w-status-dot.ok {
		background: var(--color-success);
	}

	.w3w-status-dot.muted {
		background: var(--color-text-muted);
	}

	.w3w-remove-confirm {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		font-size: 0.72rem;
		color: var(--color-text-muted);
	}

	/* Section actions */
	.section-actions {
		margin-top: var(--space-sm);
		display: flex;
		justify-content: flex-end;
	}

	.save-btn {
		padding: 6px 16px;
		background: var(--color-accent);
		color: white;
		border: none;
		border-radius: var(--radius-sm);
		font-size: 0.78rem;
		font-weight: 600;
		cursor: pointer;
		transition: opacity var(--duration-fast);
	}

	.save-btn:hover:not(:disabled) {
		opacity: 0.9;
	}

	.save-btn:disabled {
		opacity: 0.5;
		cursor: not-allowed;
	}

	/* Transport cards */
	.transport-card {
		background: rgba(255, 255, 255, 0.02);
		border: 1px solid rgba(255, 255, 255, 0.06);
		border-radius: var(--radius-md);
		padding: var(--space-sm);
		margin-bottom: var(--space-sm);
	}

	.transport-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		margin-bottom: var(--space-sm);
	}

	.transport-type {
		font-size: 0.72rem;
		font-weight: 700;
		color: var(--color-accent);
		letter-spacing: 0.05em;
	}

	/* Add transport */
	.add-transport {
		margin-bottom: var(--space-sm);
	}

	.add-btn {
		width: 100%;
		padding: 8px;
		background: none;
		border: 1px dashed rgba(255, 255, 255, 0.15);
		border-radius: var(--radius-md);
		color: var(--color-text-muted);
		cursor: pointer;
		font-size: 0.78rem;
		transition: border-color var(--duration-fast), color var(--duration-fast);
	}

	.add-btn:hover {
		border-color: var(--color-accent);
		color: var(--color-accent);
	}

	.type-picker {
		display: flex;
		gap: var(--space-xs);
		flex-wrap: wrap;
	}

	.type-option {
		flex: 1;
		min-width: 70px;
		padding: 6px;
		background: var(--color-primary);
		border: 1px solid rgba(255, 255, 255, 0.1);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		cursor: pointer;
		font-size: 0.75rem;
		font-weight: 600;
		text-align: center;
	}

	.type-option:hover {
		border-color: var(--color-accent);
		color: var(--color-accent);
	}

	.type-cancel {
		padding: 6px;
		background: none;
		border: 1px solid rgba(255, 255, 255, 0.06);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		font-size: 0.75rem;
	}

	/* Unit toggle */
	.unit-toggle {
		display: flex;
		gap: 2px;
		background: var(--color-primary);
		border-radius: var(--radius-sm);
		padding: 2px;
	}

	.unit-option {
		flex: 1;
		padding: 5px 12px;
		font-size: 0.78rem;
		font-weight: 600;
		background: none;
		border: none;
		border-radius: 4px;
		color: var(--color-text-muted);
		cursor: pointer;
		transition: background var(--duration-fast), color var(--duration-fast);
	}

	.unit-option.active {
		background: var(--color-accent);
		color: white;
	}

	.unit-option:hover:not(.active) {
		color: var(--color-text);
	}

	.unit-option:disabled {
		cursor: default;
		opacity: 0.6;
	}

	.units-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-md);
		flex-wrap: wrap;
		padding: var(--space-md);
		background: var(--color-surface);
		border: 1px solid var(--color-border);
		border-radius: var(--radius-md);
	}

	.units-copy {
		display: flex;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.units-title {
		font-size: 0.85rem;
		font-weight: 600;
		color: var(--color-text);
	}

	.units-hint {
		font-size: 0.72rem;
		color: var(--color-text-muted);
	}

	.units-row .unit-option {
		min-height: 32px;
	}
</style>
