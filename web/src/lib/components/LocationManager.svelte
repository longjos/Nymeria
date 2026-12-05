<script lang="ts">
	import { untrack } from 'svelte';
	import { api } from '#lib/api.js';
	import type { Annotation, AnnotationBatch, AnnotationCategory, Net } from '#lib/types.js';
	import { netAnnotations, orderedCheckpoints } from '#lib/stores/netcontrol.js';
	import { annotations, annotationList } from '#lib/stores/annotations.js';
	import { categoryMeta, isSequenceable } from '#lib/annotationMeta.js';
	import { eventTemplates, type LocationTemplate } from '#lib/data/locationTemplates.js';
	import { showToast } from '#lib/stores/toast.js';
	import { timeAgo } from '#lib/utils.js';
	import BatchRemoveDialog from './BatchRemoveDialog.svelte';
	import RosterIcon from './RosterIcon.svelte';
	import { groupByBatch } from '#lib/annotationBatches.js';
	import { planFocusReveal, revealAnnotation, type RevealDeps } from '#lib/annotationFocus.js';

	let {
		net,
		onFlyTo,
		onPlaceOnMap,
		mapClickedCoords = null,
		onMapCoordsConsumed,
		focusedAnnotationId = null,
		onFocusConsumed,
	}: {
		net: Net;
		onFlyTo?: (lat: number, lon: number) => void;
		onPlaceOnMap?: (id: string | null, name: string, mode: 'update' | 'form') => void;
		mapClickedCoords?: { lat: number; lon: number } | null;
		onMapCoordsConsumed?: () => void;
		focusedAnnotationId?: string | null;
		onFocusConsumed?: () => void;
	} = $props();

	// Point-only event categories for location management.
	const locationCategories: AnnotationCategory[] = [
		'checkpoint', 'aid', 'staging', 'shelter', 'hazard', 'parking', 'start', 'finish', 'general',
	];

	// Edit state
	let editingId = $state<string | null>(null);
	let editLabel = $state('');
	let editShortName = $state('');
	let editCategory = $state<AnnotationCategory>('general');
	let editDescription = $state('');
	let editLat = $state('');
	let editLon = $state('');

	// Add form state
	let showAddForm = $state(false);
	let newLabel = $state('');
	let newShortName = $state('');
	let newCategory = $state<AnnotationCategory>('general');
	let newDescription = $state('');
	let newLat = $state('');
	let newLon = $state('');

	// Template modal
	let showTemplateModal = $state(false);

	// Copy from previous
	let showCopyModal = $state(false);
	let previousNets = $state<Net[]>([]);
	let loadingNets = $state(false);

	// Import
	let fileInputRef = $state<HTMLInputElement>();
	let importing = $state(false);

	// Saving feedback
	let saving = $state(false);

	// Imported sets strip
	let highlightBatchId = $state<string | null>(null);
	let removeTarget = $state<AnnotationBatch | null>(null);
	let renamingBatchId = $state<string | null>(null);
	let renameValue = $state('');
	let stripExpanded = $state(false);
	let importBtnEl = $state<HTMLButtonElement | null>(null);

	/**
	 * Sets are derived from this net's own annotations. The list keeps its
	 * sortOrder ordering untouched — reordering stays completely free, so an NCS
	 * can interleave a hand-added checkpoint into an imported route with no
	 * "ungroup" step. The strip answers "which ones came from that file?"
	 * without moving a single row.
	 */
	let batches = $derived(groupByBatch($netAnnotations));
	let stripCollapsible = $derived(batches.length > 2);

	function toggleHighlight(id: string) {
		highlightBatchId = highlightBatchId === id ? null : id;
	}

	function startRename(batch: AnnotationBatch) {
		renamingBatchId = batch.id;
		renameValue = batch.label;
	}

	async function commitRename(batch: AnnotationBatch) {
		const label = renameValue.trim();
		renamingBatchId = null;
		if (!label || label === batch.label) return;
		try {
			await api.renameAnnotationBatch(batch.id, label);
		} catch (e: any) {
			showToast(e?.message || 'Rename failed', 'error');
		}
	}

	// Link existing annotations modal
	let showLinkModal = $state(false);
	let unscopedAnnotations = $state<Annotation[]>([]);
	let linkingIds = $state<Set<string>>(new Set());

	// Checkpoint meta editing
	let editSeqNum = $state('');
	let passageLabel = $state('lead');

	// Get checkpoint meta for an annotation.
	function getCheckpointSeq(annId: string): number | null {
		const cp = $orderedCheckpoints.find(c => c.meta.annotationId === annId);
		return cp?.meta.sequenceNumber ?? null;
	}

	// Auto-assign next sequence number for new checkpoint annotations.
	function nextCheckpointSeq(): number {
		if ($orderedCheckpoints.length === 0) return 1;
		return Math.max(...$orderedCheckpoints.map(c => c.meta.sequenceNumber)) + 1;
	}

	async function saveCheckpointMeta(annId: string, seqStr: string) {
		const seq = parseInt(seqStr, 10);
		if (isNaN(seq) || seq < 1) return;
		try {
			await api.updateCheckpointMeta(net.id, annId, { sequenceNumber: seq });
			showToast(`Checkpoint sequence set to #${seq}`, 'success');
		} catch (e: any) {
			showToast(e?.message || 'Failed to set checkpoint meta', 'error');
		}
	}

	async function handleLogPassage(annId: string) {
		try {
			await api.logPassage(net.id, annId, { label: passageLabel });
			showToast(`${passageLabel} passage logged`, 'success');
		} catch (e: any) {
			showToast(e?.message || 'Failed to log passage', 'error');
		}
	}

	// Consume map-clicked coordinates into the active form
	$effect(() => {
		if (mapClickedCoords) {
			if (editingId) {
				editLat = String(mapClickedCoords.lat.toFixed(6));
				editLon = String(mapClickedCoords.lon.toFixed(6));
			} else if (showAddForm) {
				newLat = String(mapClickedCoords.lat.toFixed(6));
				newLon = String(mapClickedCoords.lon.toFixed(6));
			}
			onMapCoordsConsumed?.();
		}
	});

	// Focused annotation highlight — same reveal/hold contract as
	// AnnotationPanel, via the shared #lib/annotationFocus helper. This list
	// has no per-row collapse and no category/batch filter of its own, so the
	// plan is always a no-op here; the call stays for structural parity with
	// AnnotationPanel rather than because it does anything.
	let highlightedLocId = $state<string | null>(null);
	let locHoldTimer: ReturnType<typeof setTimeout> | null = null;
	let locFocusGen = 0;
	let listEl = $state<HTMLElement | null>(null);

	function startLocReveal(id: string, gen: number): () => void {
		const ann = $netAnnotations.find((a) => a.id === id);
		if (!ann) {
			onFocusConsumed?.();
			showToast('That location is not in this net', 'error');
			return () => {};
		}

		planFocusReveal(ann, {
			collapsedBatchIds: new Set(),
			filterCategory: '',
			filterBatchId: '',
		});

		if (locHoldTimer) {
			clearTimeout(locHoldTimer);
			locHoldTimer = null;
		}

		let focusedOnce = false;
		const deps: RevealDeps = {
			find: (x) =>
				(listEl ?? document).querySelector(`[data-annotation-id="${CSS.escape(x)}"]`),
			nextFrame: (cb) => requestAnimationFrame(cb),
			cancelFrame: (h) => cancelAnimationFrame(h),
			reducedMotion: window.matchMedia('(prefers-reduced-motion: reduce)').matches,
			scrollTo: (el, smooth) => {
				el.scrollIntoView({ behavior: smooth ? 'smooth' : 'auto', block: 'center' });
				if (!focusedOnce) {
					focusedOnce = true;
					el.focus({ preventScroll: true });
				}
			},
			setHighlight: (v) => {
				if (gen === locFocusGen) highlightedLocId = v;
			},
			setTimer: (cb, ms) => {
				const h = setTimeout(cb, ms);
				locHoldTimer = h;
				// RevealDeps declares a numeric handle so it stays testable
				// without a DOM/Node timer; the real handle is round-tripped
				// through clearTimer regardless of what type it actually is.
				return h as unknown as number;
			},
			clearTimer: (h) => clearTimeout(h),
			done: (found) => {
				onFocusConsumed?.();
				if (!found) showToast(`Could not scroll to "${ann.label}"`, 'error');
			},
		};

		return revealAnnotation(id, deps);
	}

	$effect(() => {
		const id = focusedAnnotationId;
		if (!id) return;
		const gen = ++locFocusGen;
		const cancel = untrack(() => startLocReveal(id, gen));
		return cancel;
	});

	let sortedAnnotations = $derived(
		[...$netAnnotations].sort((a, b) => (a.sortOrder ?? 0) - (b.sortOrder ?? 0))
	);

	function makeGeometry(lat: number, lon: number): string {
		return JSON.stringify({ type: 'Point', coordinates: [lon, lat] });
	}

	function extractCoords(a: Annotation): { lat: number; lon: number } | null {
		try {
			const geo = typeof a.geometry === 'string' ? JSON.parse(a.geometry) : a.geometry;
			if (geo?.type === 'Point' && geo.coordinates) {
				return { lat: geo.coordinates[1], lon: geo.coordinates[0] };
			}
			if (geo?.type === 'LineString' && geo.coordinates?.length > 0) {
				return { lat: geo.coordinates[0][1], lon: geo.coordinates[0][0] };
			}
			if (geo?.type === 'Polygon' && geo.coordinates?.[0]?.length > 0) {
				return { lat: geo.coordinates[0][0][1], lon: geo.coordinates[0][0][0] };
			}
		} catch { /* ignore */ }
		return null;
	}

	// --- Actions ---

	async function handleAdd() {
		if (!newLabel.trim()) return;
		saving = true;
		try {
			const lat = parseFloat(newLat);
			const lon = parseFloat(newLon);
			const hasCoords = !isNaN(lat) && !isNaN(lon) && (lat !== 0 || lon !== 0);
			const created = await api.createAnnotation({
				type: 'point',
				label: newLabel.trim(),
				shortName: newShortName.trim().toUpperCase(),
				category: newCategory,
				description: newDescription.trim(),
				geometry: hasCoords ? makeGeometry(lat, lon) : makeGeometry(0, 0),
				netId: net.id,
				sortOrder: $netAnnotations.length,
				priority: 'routine',
			});
			// Auto-set checkpoint meta for new checkpoint annotations.
			if (isSequenceable(newCategory) && created?.id) {
				const seq = nextCheckpointSeq();
				await api.updateCheckpointMeta(net.id, created.id, { sequenceNumber: seq }).catch(() => {});
			}
			resetAddForm();
		} catch (e) {
			console.error('Create location annotation failed:', e);
		} finally {
			saving = false;
		}
	}

	function resetAddForm() {
		showAddForm = false;
		newLabel = '';
		newShortName = '';
		newCategory = 'general';
		newDescription = '';
		newLat = '';
		newLon = '';
	}

	function startEdit(a: Annotation) {
		editingId = a.id;
		editLabel = a.label;
		editShortName = a.shortName || '';
		editCategory = a.category;
		editDescription = a.description || '';
		const coords = extractCoords(a);
		editLat = coords?.lat ? String(coords.lat) : '';
		editLon = coords?.lon ? String(coords.lon) : '';
		// Populate checkpoint sequence if applicable.
		const seq = getCheckpointSeq(a.id);
		editSeqNum = seq != null ? String(seq) : String(nextCheckpointSeq());
	}

	async function saveEdit() {
		if (!editingId || !editLabel.trim()) return;
		saving = true;
		try {
			const lat = parseFloat(editLat);
			const lon = parseFloat(editLon);
			const hasCoords = !isNaN(lat) && !isNaN(lon) && (lat !== 0 || lon !== 0);
			await api.updateAnnotation(editingId, {
				label: editLabel.trim(),
				shortName: editShortName.trim().toUpperCase(),
				category: editCategory,
				description: editDescription.trim(),
				geometry: hasCoords ? makeGeometry(lat, lon) : makeGeometry(0, 0),
			});
			// Save checkpoint meta if category is checkpoint.
			if (isSequenceable(editCategory) && editSeqNum) {
				await saveCheckpointMeta(editingId, editSeqNum);
			}
			editingId = null;
		} catch (e) {
			console.error('Update location annotation failed:', e);
		} finally {
			saving = false;
		}
	}

	function cancelEdit() {
		editingId = null;
	}

	async function handleDelete(a: Annotation) {
		if (!confirm(`Delete "${a.label}"?`)) return;
		try {
			await api.deleteAnnotation(a.id);
		} catch (e) {
			console.error('Delete location annotation failed:', e);
		}
	}

	async function handleMoveUp(a: Annotation, index: number) {
		if (index === 0) return;
		const prev = sortedAnnotations[index - 1];
		try {
			await Promise.all([
				api.updateAnnotation(a.id, { sortOrder: prev.sortOrder ?? 0 }),
				api.updateAnnotation(prev.id, { sortOrder: a.sortOrder ?? 0 }),
			]);
		} catch (e) {
			console.error('Reorder failed:', e);
		}
	}

	async function handleMoveDown(a: Annotation, index: number) {
		if (index >= sortedAnnotations.length - 1) return;
		const next = sortedAnnotations[index + 1];
		try {
			await Promise.all([
				api.updateAnnotation(a.id, { sortOrder: next.sortOrder ?? 0 }),
				api.updateAnnotation(next.id, { sortOrder: a.sortOrder ?? 0 }),
			]);
		} catch (e) {
			console.error('Reorder failed:', e);
		}
	}

	function handleFlyTo(a: Annotation) {
		const coords = extractCoords(a);
		if (coords && (coords.lat || coords.lon)) {
			onFlyTo?.(coords.lat, coords.lon);
		}
	}

	// --- Link existing ---

	function openLinkModal() {
		unscopedAnnotations = $annotationList.filter(a => !a.netId);
		showLinkModal = true;
	}

	async function handleLink(ann: Annotation) {
		linkingIds = new Set([...linkingIds, ann.id]);
		try {
			await api.updateAnnotation(ann.id, { netId: net.id });
			// Re-fetch net annotations to guarantee the store reflects the link.
			await refreshNetAnnotations();
			unscopedAnnotations = unscopedAnnotations.filter(a => a.id !== ann.id);
			showToast(`Linked "${ann.label}" to net`, 'success');
		} catch (e: any) {
			showToast(e?.message || 'Failed to link annotation', 'error');
		} finally {
			linkingIds = new Set([...linkingIds].filter(id => id !== ann.id));
		}
	}

	async function handleUnlink(ann: Annotation) {
		try {
			await api.updateAnnotation(ann.id, { netId: '' });
			// Re-fetch net annotations to guarantee the store reflects the unlink.
			await refreshNetAnnotations();
			showToast(`Unlinked "${ann.label}" from net`, 'success');
		} catch (e: any) {
			showToast(e?.message || 'Failed to unlink annotation', 'error');
		}
	}

	async function refreshNetAnnotations() {
		try {
			const fresh = await api.netAnnotations(net.id);
			annotations.update((m) => {
				// Remove stale net-scoped entries for this net.
				for (const [id, a] of m) {
					if (a.netId === net.id) m.delete(id);
				}
				// Merge fresh net annotations.
				for (const a of fresh) m.set(a.id, a);
				return new Map(m);
			});
		} catch {
			// Fallback: the WS event should still update the store.
		}
	}

	// --- Import ---

	function triggerImport() {
		fileInputRef?.click();
	}

	async function handleFileImport(e: Event) {
		const input = e.target as HTMLInputElement;
		const file = input.files?.[0];
		if (!file) return;
		importing = true;
		try {
			const res = await api.importNetAnnotations(net.id, file);
			showToast(`Imported ${res.count} locations from ${res.batchLabel}`, 'success');
			highlightBatchId = res.batchId;
			stripExpanded = true;
		} catch (err: any) {
			showToast('Import failed: ' + (err?.message ?? 'unknown error'), 'error');
		} finally {
			importing = false;
			input.value = '';
		}
	}

	// --- Copy from previous ---

	async function openCopyModal() {
		showCopyModal = true;
		loadingNets = true;
		try {
			const nets = await api.nets();
			previousNets = nets.filter(n => n.id !== net.id);
		} catch {
			previousNets = [];
		} finally {
			loadingNets = false;
		}
	}

	async function handleCopy(sourceNetId: string) {
		const sourceName = previousNets.find((n) => n.id === sourceNetId)?.name ?? 'another net';
		try {
			const res = await api.copyNetAnnotations(net.id, sourceNetId);
			showCopyModal = false;
			showToast(`Copied ${res.count} locations from ${sourceName}`, 'success');
			highlightBatchId = res.batchId;
			stripExpanded = true;
		} catch (e: any) {
			showToast('Copy failed: ' + (e?.message ?? 'unknown error'), 'error');
		}
	}

	// --- Templates ---

	async function applyTemplate(locations: LocationTemplate[], templateName: string) {
		showTemplateModal = false;
		saving = true;
		// Stamp every created location with one client-minted batch id so a wrong
		// template is a single "Remove all" instead of a dozen manual deletes.
		const batchId = crypto.randomUUID();
		const batchLabel = `Template: ${templateName}`;
		try {
			const base = $netAnnotations.length;
			for (let i = 0; i < locations.length; i++) {
				const loc = locations[i];
				await api.createAnnotation({
					type: 'point',
					label: loc.name,
					shortName: loc.shortName,
					category: loc.category,
					description: loc.description,
					geometry: makeGeometry(0, 0),
					netId: net.id,
					sortOrder: base + i,
					priority: 'routine',
					batchId,
					batchLabel,
				});
			}
			showToast(`Added ${locations.length} locations from ${templateName}`, 'success');
			highlightBatchId = batchId;
			stripExpanded = true;
		} catch (e: any) {
			showToast('Apply template failed: ' + (e?.message ?? 'unknown error'), 'error');
		} finally {
			saving = false;
		}
	}
</script>

<div class="loc-manager">
	<!-- Toolbar -->
	<div class="loc-toolbar">
		<button class="loc-btn" class:open={showAddForm} aria-expanded={showAddForm} aria-label="Add location" onclick={() => (showAddForm = !showAddForm)}>
			<RosterIcon name="plus" size={14} />Add
		</button>
		<button class="loc-btn" bind:this={importBtnEl} onclick={triggerImport} disabled={importing}>
			{importing ? 'Importing…' : 'Import GPX/KML'}
		</button>
		<button class="loc-btn" onclick={openCopyModal}>
			Copy from…
		</button>
		<button class="loc-btn" onclick={openLinkModal}>
			Link existing
		</button>
		<button class="loc-btn" onclick={() => (showTemplateModal = true)}>
			Template
		</button>
		<input
			bind:this={fileInputRef}
			type="file"
			accept=".gpx,.kml"
			class="hidden-input"
			onchange={handleFileImport}
		/>
	</div>

	<!-- Add form -->
	{#if showAddForm}
		<div class="loc-form">
			<div class="loc-form-row">
				<input type="text" bind:value={newLabel} placeholder="Location name" class="loc-input loc-input-name" />
				<input type="text" bind:value={newShortName} placeholder="Short" class="loc-input loc-input-short" maxlength="8" />
			</div>
			<div class="loc-form-row">
				<select bind:value={newCategory} class="loc-select">
					{#each locationCategories as cat}
						<option value={cat}>{categoryMeta[cat].label}</option>
					{/each}
				</select>
			</div>
			<textarea bind:value={newDescription} rows="2" placeholder="Description (optional)" class="loc-textarea"></textarea>
			<div class="loc-form-row loc-coord-row">
				<input type="text" bind:value={newLat} placeholder="Lat" inputmode="decimal" class="loc-input" />
				<input type="text" bind:value={newLon} placeholder="Lon" inputmode="decimal" class="loc-input" />
				<button
					class="loc-btn loc-btn-map"
					type="button"
					title="Place on map"
					onclick={() => onPlaceOnMap?.(null, newLabel.trim() || 'New location', 'form')}
				>
					<RosterIcon name="mapPin" size={14} />
					Map
				</button>
			</div>
			<div class="loc-form-actions">
				<button class="loc-btn" onclick={resetAddForm}>Cancel</button>
				<button class="loc-btn loc-btn-primary" onclick={handleAdd} disabled={!newLabel.trim() || saving}>
					{saving ? 'Saving…' : 'Add'}
				</button>
			</div>
		</div>
	{/if}

	<!-- Imported sets strip -->
	{#if batches.length > 0}
		<div class="loc-strip">
			{#if stripCollapsible && !stripExpanded}
				<button
					class="loc-strip-summary"
					aria-expanded="false"
					onclick={() => (stripExpanded = true)}
				>
					{batches.length} imported sets
					<span class="loc-strip-caret" aria-hidden="true">&#9662;</span>
				</button>
			{:else}
				<div class="loc-strip-head">
					<span class="loc-strip-title">Imported sets</span>
					{#if stripCollapsible}
						<button
							class="loc-strip-hide"
							aria-expanded="true"
							onclick={() => (stripExpanded = false)}
						>Hide</button>
					{/if}
				</div>
				{#each batches as batch (batch.id)}
					<div class="loc-strip-row">
						<span class="loc-strip-dot" aria-hidden="true"></span>
						{#if renamingBatchId === batch.id}
							<!-- svelte-ignore a11y_autofocus -->
							<input
								class="loc-input loc-strip-input"
								bind:value={renameValue}
								maxlength="120"
								autofocus
								aria-label={`Rename set ${batch.label}`}
								onkeydown={(e) => {
									if (e.key === 'Enter') { e.preventDefault(); commitRename(batch); }
									else if (e.key === 'Escape') { e.preventDefault(); renamingBatchId = null; }
								}}
								onblur={() => commitRename(batch)}
							/>
						{:else}
							<span class="loc-strip-label" title={batch.label}>{batch.label}</span>
							<span class="loc-strip-meta">{batch.count} &middot; {timeAgo(batch.createdAt)}</span>
						{/if}
						<div class="loc-strip-actions">
							<button
								class="loc-btn loc-strip-btn"
								aria-pressed={highlightBatchId === batch.id}
								class:loc-strip-btn-on={highlightBatchId === batch.id}
								title="Highlight this set in the list"
								onclick={() => toggleHighlight(batch.id)}
							>Show</button>
							<button
								class="loc-btn loc-strip-btn loc-strip-icon"
								aria-label={`Rename set ${batch.label}`}
								onclick={() => startRename(batch)}
							>
								<svg width="12" height="12" viewBox="0 0 16 16" fill="none" aria-hidden="true">
									<path d="M11.5 1.5l3 3L5 14H2v-3L11.5 1.5z" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>
								</svg>
							</button>
							<button
								class="loc-btn loc-strip-btn loc-strip-danger"
								aria-label={`Remove all ${batch.count} items in ${batch.label}`}
								onclick={() => (removeTarget = batch)}
							>Remove all</button>
						</div>
					</div>
				{/each}
			{/if}
		</div>
	{/if}

	<!-- Location list -->
	<div class="loc-list" bind:this={listEl}>
		{#each sortedAnnotations as ann, i (ann.id)}
			{@const coords = extractCoords(ann)}
			{@const hasCoords = coords && (coords.lat !== 0 || coords.lon !== 0)}
			{#if editingId === ann.id}
				<!-- Inline edit form -->
				<div class="loc-form loc-form-inline">
					<div class="loc-form-row">
						<input type="text" bind:value={editLabel} placeholder="Name" class="loc-input loc-input-name" />
						<input type="text" bind:value={editShortName} placeholder="Short" class="loc-input loc-input-short" maxlength="8" />
					</div>
					<div class="loc-form-row">
						<select bind:value={editCategory} class="loc-select">
							{#each locationCategories as cat}
								<option value={cat}>{categoryMeta[cat].label}</option>
							{/each}
						</select>
					</div>
					<textarea bind:value={editDescription} rows="2" placeholder="Description" class="loc-textarea"></textarea>
					{#if isSequenceable(editCategory)}
						<div class="loc-form-row loc-cp-row">
							<label class="loc-cp-label" for="cp-seq">Seq #</label>
							<input id="cp-seq" type="number" bind:value={editSeqNum} min="1" class="loc-input loc-input-seq" />
						</div>
					{/if}
					<div class="loc-form-row loc-coord-row">
						<input type="text" bind:value={editLat} placeholder="Lat" inputmode="decimal" class="loc-input" />
						<input type="text" bind:value={editLon} placeholder="Lon" inputmode="decimal" class="loc-input" />
						<button
							class="loc-btn loc-btn-map"
							type="button"
							title="Place on map"
							onclick={() => onPlaceOnMap?.(editingId, editLabel.trim() || 'Location', 'form')}
						>
							<RosterIcon name="mapPin" size={14} />
							Map
						</button>
					</div>
					<div class="loc-form-actions">
						<button class="loc-btn" onclick={cancelEdit}>Cancel</button>
						<button class="loc-btn loc-btn-primary" onclick={saveEdit} disabled={!editLabel.trim() || saving}>Save</button>
					</div>
				</div>
			{:else}
				<!-- Location row -->
				<div
					class="loc-row"
					class:loc-row-batch={!!highlightBatchId && ann.batchId === highlightBatchId}
					class:focused={highlightedLocId === ann.id}
					tabindex="-1"
					data-annotation-id={ann.id}
					aria-current={highlightedLocId === ann.id ? 'true' : undefined}
				>
					<div class="loc-order-btns">
						<button class="loc-order-btn loc-order-up" onclick={() => handleMoveUp(ann, i)} disabled={i === 0} title="Move up" aria-label="Move {ann.label} up"><RosterIcon name="chevron" size={12} /></button>
						<button class="loc-order-btn" onclick={() => handleMoveDown(ann, i)} disabled={i === sortedAnnotations.length - 1} title="Move down" aria-label="Move {ann.label} down"><RosterIcon name="chevron" size={12} /></button>
					</div>
					<div class="loc-info">
						<div class="loc-name-row">
							<span class="loc-name">{ann.label}</span>
							{#if ann.shortName}
								<span class="loc-short-badge">{ann.shortName}</span>
							{/if}
							{#if isSequenceable(ann.category)}
								{@const seq = getCheckpointSeq(ann.id)}
								{#if seq != null}
									<span class="loc-seq-badge">#{seq}</span>
								{/if}
							{/if}
							<span class="loc-cat-badge">{categoryMeta[ann.category]?.label || ann.category}</span>
						</div>
						{#if hasCoords}
							<span class="loc-coords">{coords.lat.toFixed(4)}, {coords.lon.toFixed(4)}</span>
						{:else}
							<button class="loc-coords loc-coords-unset loc-coords-clickable" onclick={() => onPlaceOnMap?.(ann.id, ann.label, 'update')}>
								Place on map
							</button>
						{/if}
					</div>
					<div class="loc-actions">
						{#if isSequenceable(ann.category) && getCheckpointSeq(ann.id) != null}
							<button class="loc-action-btn loc-action-passage" onclick={() => handleLogPassage(ann.id)} title="Log passage" aria-label="Log passage at {ann.label}">
								<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5">
									<path d="M4 2v12M4 3h7l-2 3 2 3H4"/>
								</svg>
							</button>
						{/if}
						{#if hasCoords}
							<button class="loc-action-btn" onclick={() => handleFlyTo(ann)} title="Show on map" aria-label="Show {ann.label} on map">
								<RosterIcon name="target" size={14} />
							</button>
						{/if}
						<button class="loc-action-btn loc-action-map" onclick={() => onPlaceOnMap?.(ann.id, ann.label, 'update')} title="Set position on map" aria-label="Set position of {ann.label} on map">
							<RosterIcon name="mapPin" size={14} />
						</button>
						<button class="loc-action-btn" onclick={() => startEdit(ann)} title="Edit" aria-label="Edit {ann.label}">
							<svg width="14" height="14" viewBox="0 0 16 16" fill="none">
								<path d="M11.5 1.5l3 3L5 14H2v-3L11.5 1.5z" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round"/>
							</svg>
						</button>
						<button class="loc-action-btn loc-action-unlink" onclick={() => handleUnlink(ann)} title="Unlink from net" aria-label="Unlink {ann.label} from this net">
							<svg width="14" height="14" viewBox="0 0 16 16" fill="none">
								<path d="M7 9l-1.5 1.5a2.12 2.12 0 01-3-3L4 6M9 7l1.5-1.5a2.12 2.12 0 013 3L12 10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
								<path d="M3 13L13 3" stroke="currentColor" stroke-width="1.5" stroke-linecap="round"/>
							</svg>
						</button>
						<button class="loc-action-btn loc-action-danger" onclick={() => handleDelete(ann)} title="Delete" aria-label="Delete {ann.label}">
							<svg width="14" height="14" viewBox="0 0 16 16" fill="none">
								<path d="M2 4h12M5 4V2h6v2M6 7v5M10 7v5M3 4l1 10h8l1-10" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"/>
							</svg>
						</button>
					</div>
				</div>
			{/if}
		{/each}
		{#if sortedAnnotations.length === 0 && !showAddForm}
			<div class="loc-empty">
				No locations yet. Add one, import a GPX or KML file, or load a template.
			</div>
		{/if}
	</div>
</div>

<!-- Template modal -->
{#if showTemplateModal}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="loc-modal-backdrop" onmousedown={(e) => { if (e.target === e.currentTarget) showTemplateModal = false; }}>
		<div class="loc-modal" role="dialog" aria-label="Event templates">
			<div class="loc-modal-header">
				<span class="loc-modal-title">Load template</span>
				<button class="loc-modal-close" aria-label="Close" onclick={() => (showTemplateModal = false)}><RosterIcon name="close" size={16} /></button>
			</div>
			<div class="loc-modal-body">
				{#each eventTemplates as tmpl}
					<div class="loc-template-card">
						<div class="loc-template-info">
							<span class="loc-template-name">{tmpl.name}</span>
							<span class="loc-template-desc">{tmpl.description}</span>
							<div class="loc-template-locations">
								{#each tmpl.locations as loc}
									<span class="loc-template-chip">{loc.shortName}</span>
								{/each}
							</div>
						</div>
						<button class="loc-btn" onclick={() => applyTemplate(tmpl.locations, tmpl.name)} aria-label="Apply template {tmpl.name}">
							Apply
						</button>
					</div>
				{/each}
			</div>
		</div>
	</div>
{/if}

<!-- Copy modal -->
{#if showCopyModal}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="loc-modal-backdrop" onmousedown={(e) => { if (e.target === e.currentTarget) showCopyModal = false; }}>
		<div class="loc-modal" role="dialog" aria-label="Copy from previous net">
			<div class="loc-modal-header">
				<span class="loc-modal-title">Copy locations from</span>
				<button class="loc-modal-close" aria-label="Close" onclick={() => (showCopyModal = false)}><RosterIcon name="close" size={16} /></button>
			</div>
			<div class="loc-modal-body">
				{#if loadingNets}
					<div class="loc-modal-loading">Loading nets…</div>
				{:else if previousNets.length === 0}
					<div class="loc-modal-loading">No other nets found</div>
				{:else}
					{#each previousNets as pnet}
						<button class="loc-copy-row" onclick={() => handleCopy(pnet.id)}>
							<span class="loc-copy-name">{pnet.name}</span>
							<span class="loc-copy-status">{pnet.status}</span>
						</button>
					{/each}
				{/if}
			</div>
		</div>
	</div>
{/if}

<!-- Link existing modal -->
{#if showLinkModal}
	<!-- svelte-ignore a11y_no_static_element_interactions -->
	<div class="loc-modal-backdrop" onmousedown={(e) => { if (e.target === e.currentTarget) showLinkModal = false; }}>
		<div class="loc-modal" role="dialog" aria-label="Link existing annotations">
			<div class="loc-modal-header">
				<span class="loc-modal-title">Link existing locations</span>
				<button class="loc-modal-close" aria-label="Close" onclick={() => (showLinkModal = false)}><RosterIcon name="close" size={16} /></button>
			</div>
			<div class="loc-modal-body">
				{#if unscopedAnnotations.length === 0}
					<div class="loc-modal-loading">All annotations are already linked to a net</div>
				{:else}
					{#each unscopedAnnotations as ann (ann.id)}
						<div class="loc-link-row">
							<span class="loc-link-dot" style="background: {categoryMeta[ann.category]?.defaultColor || '#6b7280'}"></span>
							<div class="loc-link-info">
								<span class="loc-link-label">{ann.label}</span>
								<span class="loc-link-type">{ann.type === 'point' ? 'Point' : ann.type === 'line' ? 'Line' : 'Area'}</span>
							</div>
							<button
								class="loc-btn"
								onclick={() => handleLink(ann)}
								disabled={linkingIds.has(ann.id)}
								aria-label="Link {ann.label} to this net"
							>
								{linkingIds.has(ann.id) ? 'Linking…' : 'Link'}
							</button>
						</div>
					{/each}
				{/if}
			</div>
		</div>
	</div>
{/if}

{#if removeTarget}
	<BatchRemoveDialog
		batch={removeTarget}
		netClosed={net.status === 'closed'}
		netName={net.name}
		returnFocusOnSuccess={importBtnEl}
		onClose={() => (removeTarget = null)}
	/>
{/if}

<style>
	/* Same edges as the other Net Control tabs: --space-md at the sides. */
	.loc-manager {
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
		padding: 0 var(--space-md) var(--space-md);
	}

	/* Toolbar */
	.loc-toolbar {
		display: flex;
		gap: var(--space-xs);
		flex-wrap: wrap;
		padding: var(--space-sm) 0;
	}

	/* Net Control's three button variants (review §3.5): default here,
	   primary only for a form's submit, never the accent anywhere else. */
	.loc-btn {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-xs);
		height: var(--control-h);
		padding: 0 var(--space-sm);
		font: inherit;
		font-size: 0.75rem;
		font-weight: 600;
		background: transparent;
		border: 1px solid var(--color-control-border);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		cursor: pointer;
		transition: background var(--duration-fast);
		white-space: nowrap;
	}

	.loc-btn:hover:not(:disabled) {
		background: var(--color-raised-strong);
	}

	.loc-btn.open {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
	}

	.loc-btn:focus-visible,
	.loc-action-btn:focus-visible,
	.loc-order-btn:focus-visible,
	.loc-modal-close:focus-visible,
	.loc-coords-clickable:focus-visible {
		outline: 2px solid var(--color-accent);
		outline-offset: 1px;
	}

	@media (pointer: coarse) {
		.loc-btn {
			height: var(--control-h-coarse);
			min-width: var(--control-h-coarse);
		}
	}

	.loc-btn:disabled {
		opacity: 0.4;
		cursor: not-allowed;
	}

	.loc-btn-primary {
		background: var(--color-accent);
		border-color: var(--color-accent);
		color: var(--color-on-accent);
	}

	.loc-btn-primary:hover:not(:disabled) {
		background: var(--color-accent);
		opacity: 0.9;
	}

	.hidden-input {
		display: none;
	}

	/* Form */
	.loc-form {
		display: flex;
		flex-direction: column;
		gap: var(--space-xs);
		padding: var(--space-sm);
		background: rgba(255, 255, 255, 0.03);
		border: 1px solid rgba(255, 255, 255, 0.08);
		border-radius: var(--radius-sm);
	}

	.loc-form-inline {
		margin-bottom: var(--space-xs);
	}

	.loc-form-row {
		display: flex;
		gap: var(--space-xs);
	}

	.loc-input {
		flex: 1;
		padding: 6px 8px;
		font-size: 0.8rem;
		background: var(--color-bg);
		border: 1px solid rgba(255, 255, 255, 0.1);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-family: inherit;
		outline: none;
		transition: border-color var(--duration-fast);
	}

	.loc-input:focus {
		border-color: var(--color-accent);
	}

	.loc-input-name {
		flex: 2;
	}

	.loc-input-short {
		flex: 0 0 80px;
		text-transform: uppercase;
		font-family: 'SF Mono', 'Fira Code', monospace;
		font-size: 0.75rem;
	}

	.loc-select {
		flex: 1;
		padding: 6px 8px;
		font-size: 0.8rem;
		background: var(--color-bg);
		border: 1px solid rgba(255, 255, 255, 0.1);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-family: inherit;
		outline: none;
	}

	.loc-textarea {
		width: 100%;
		padding: 6px 8px;
		font-size: 0.8rem;
		background: var(--color-bg);
		border: 1px solid rgba(255, 255, 255, 0.1);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-family: inherit;
		resize: vertical;
		outline: none;
	}

	.loc-textarea:focus, .loc-select:focus {
		border-color: var(--color-accent);
	}

	.loc-form-actions {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-xs);
	}

	/* Imported sets strip */
	.loc-strip {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.loc-strip-head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: 0 var(--space-xs) 2px;
	}

	.loc-strip-title {
		font-size: 0.6875rem;
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.05em;
		color: var(--color-text-muted);
	}

	.loc-strip-hide,
	.loc-strip-summary {
		background: none;
		border: none;
		color: var(--color-text-muted);
		font-family: inherit;
		font-size: 0.6875rem;
		cursor: pointer;
		padding: 4px 6px;
		border-radius: var(--radius-sm);
	}

	.loc-strip-summary {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		min-height: 30px;
		background: rgba(255, 255, 255, 0.03);
		border-radius: var(--radius-sm);
		font-size: 0.75rem;
	}

	.loc-strip-hide:hover,
	.loc-strip-summary:hover {
		color: var(--color-text);
	}

	.loc-strip-row {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		min-height: 30px;
		padding: 0 var(--space-xs);
		background: rgba(255, 255, 255, 0.03);
		border-radius: var(--radius-sm);
	}

	.loc-strip-dot {
		flex-shrink: 0;
		width: 6px;
		height: 6px;
		border-radius: 50%;
		background: var(--color-text-muted);
	}

	.loc-strip-label {
		flex: 1;
		min-width: 0;
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--color-text);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.loc-strip-meta {
		flex-shrink: 0;
		font-size: 0.6875rem;
		color: var(--color-text-muted);
	}

	.loc-strip-input {
		flex: 1;
		min-width: 0;
		font-size: 0.75rem;
		font-weight: 600;
	}

	.loc-strip-actions {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		flex-shrink: 0;
	}

	.loc-strip-btn {
		padding: 3px 8px;
		font-size: 0.6875rem;
		min-height: 24px;
	}

	.loc-strip-icon {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 26px;
		padding: 0;
	}

	.loc-strip-btn-on {
		background: var(--color-raised-strong);
		border-color: var(--color-text);
	}

	.loc-strip-danger:hover:not(:disabled) {
		border-color: var(--color-error);
		color: var(--color-error-text);
	}

	/* "Show" marks the set's members without disturbing sortOrder. */
	.loc-row-batch {
		border-left: 2px solid var(--color-text);
		padding-left: var(--space-xs);
	}

	@media (max-width: 640px) {
		.loc-strip-row {
			flex-wrap: wrap;
			min-height: 56px;
			padding: var(--space-xs);
		}

		.loc-strip-actions {
			width: 100%;
			justify-content: flex-end;
		}

		.loc-strip-btn {
			min-height: 32px;
		}

		.loc-strip-icon {
			width: 32px;
		}
	}

	/* List */
	.loc-list {
		display: flex;
		flex-direction: column;
	}

	.loc-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-xs) 0;
		border-bottom: 1px solid rgba(255, 255, 255, 0.04);
		transition: background 200ms ease-out, box-shadow 200ms ease-out;
	}

	.loc-row:last-child {
		border-bottom: none;
	}

	/* Marker-click reveal hold — see the matching rule on AnnotationPanel's
	   .entry for why this is a transition, not a keyframe animation. */
	/* Selected: neutral fill and a text-colour ring, never the accent (F4). */
	.loc-row.focused {
		background: var(--color-raised-strong);
		box-shadow: inset 0 0 0 2px var(--color-text);
	}

	.loc-order-btns {
		display: flex;
		flex-direction: column;
		gap: 1px;
		flex-shrink: 0;
	}

	.loc-order-btn {
		padding: 0;
		width: 20px;
		height: 16px;
		display: flex;
		align-items: center;
		justify-content: center;
		background: transparent;
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		cursor: pointer;
		transition: all var(--duration-fast);
		line-height: 1;
	}

	.loc-order-btn:hover:not(:disabled) {
		background: var(--color-raised-strong);
		color: var(--color-text);
	}

	.loc-order-up :global(svg) {
		transform: rotate(180deg);
	}

	.loc-order-btn:disabled {
		opacity: 0.2;
		cursor: default;
	}

	.loc-info {
		flex: 1;
		min-width: 0;
	}

	.loc-name-row {
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		flex-wrap: wrap;
	}

	.loc-name {
		font-size: 0.82rem;
		font-weight: 600;
		color: var(--color-text);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.loc-short-badge {
		padding: 1px 5px;
		font-size: 0.65rem;
		font-family: 'SF Mono', 'Fira Code', monospace;
		font-weight: 600;
		background: rgba(255, 255, 255, 0.08);
		border-radius: 3px;
		color: var(--color-text-muted);
		flex-shrink: 0;
	}

	.loc-seq-badge {
		padding: 1px 5px;
		font-size: 0.65rem;
		font-family: 'SF Mono', 'Fira Code', monospace;
		font-weight: 700;
		background: rgba(42, 157, 143, 0.15);
		border-radius: 3px;
		color: #2a9d8f;
		flex-shrink: 0;
	}

	.loc-cp-row {
		align-items: center;
	}

	.loc-cp-label {
		font-size: 0.75rem;
		color: var(--color-text-muted);
		font-weight: 600;
		white-space: nowrap;
	}

	.loc-input-seq {
		width: 60px;
	}

	.loc-action-passage {
		color: #2a9d8f;
	}

	.loc-action-passage:hover {
		background: rgba(42, 157, 143, 0.15);
	}

	/* Category is identity, not state: the roster's neutral tag (outline +
	   word), never white on a colour fill (review F11, F16). */
	.loc-cat-badge {
		padding: 0 var(--space-xs);
		font-size: var(--roster-t-tag);
		font-weight: 600;
		line-height: 1.5;
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
		text-transform: uppercase;
		letter-spacing: var(--roster-tag-tracking);
		flex-shrink: 0;
	}

	.loc-coords {
		font-size: 0.72rem;
		color: var(--color-text-muted);
		font-family: 'SF Mono', 'Fira Code', monospace;
	}

	.loc-coords-unset {
		font-family: inherit;
	}

	/* "Place on map": a quiet text button (review F4), no opacity on text. */
	.loc-coords-clickable {
		background: none;
		border: none;
		padding: 0;
		cursor: pointer;
		color: var(--color-text);
		font: inherit;
		font-size: 0.75rem;
		text-decoration: underline;
		text-decoration-color: var(--color-control-border);
		text-underline-offset: 2px;
		border-radius: var(--radius-sm);
	}

	.loc-coords-clickable:hover {
		text-decoration-color: currentColor;
	}

	.loc-actions {
		display: flex;
		gap: 2px;
		flex-shrink: 0;
	}

	.loc-action-btn {
		padding: 0;
		width: var(--control-h-row);
		height: var(--control-h-row);
		background: transparent;
		border: none;
		color: var(--color-text-muted);
		cursor: pointer;
		border-radius: var(--radius-sm);
		display: flex;
		align-items: center;
		justify-content: center;
		transition: color var(--duration-fast), background var(--duration-fast);
	}

	.loc-action-btn:hover {
		color: var(--color-text);
		background: var(--color-raised-strong);
	}

	/* Danger: the words / glyph in --color-error-text (review §3.5). */
	.loc-action-danger:hover {
		color: var(--color-error-text);
	}

	@media (pointer: coarse) {
		.loc-action-btn {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}
	}

	.loc-coord-row {
		align-items: center;
	}

	.loc-btn-map {
		flex-shrink: 0;
	}

	.loc-empty {
		text-align: center;
		padding: var(--space-lg) var(--space-md);
		color: var(--color-text-muted);
		font-size: 0.82rem;
	}

	/* Modal */
	.loc-modal-backdrop {
		position: fixed;
		inset: 0;
		z-index: 600;
		background: rgba(0, 0, 0, 0.6);
		display: flex;
		justify-content: center;
		align-items: center;
		padding: var(--space-lg);
	}

	.loc-modal {
		width: min(480px, 90vw);
		max-height: min(70vh, 500px);
		background: var(--color-surface);
		border: 1px solid var(--color-primary);
		border-radius: var(--radius-lg);
		box-shadow: var(--shadow-lg);
		display: flex;
		flex-direction: column;
		overflow: hidden;
	}

	.loc-modal-header {
		display: flex;
		align-items: center;
		justify-content: space-between;
		padding: var(--space-md);
		border-bottom: 1px solid rgba(255, 255, 255, 0.06);
	}

	.loc-modal-title {
		font-weight: 600;
		font-size: 0.9rem;
	}

	.loc-modal-close {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: var(--control-h);
		height: var(--control-h);
		background: none;
		border: none;
		color: var(--color-text-muted);
		cursor: pointer;
		padding: 0;
		border-radius: var(--radius-sm);
	}

	.loc-modal-close:hover {
		color: var(--color-text);
		background: var(--color-raised-strong);
	}

	@media (pointer: coarse) {
		.loc-modal-close {
			width: var(--control-h-coarse);
			height: var(--control-h-coarse);
		}
	}

	.loc-modal-body {
		flex: 1;
		overflow-y: auto;
		padding: var(--space-md);
		display: flex;
		flex-direction: column;
		gap: var(--space-sm);
	}

	.loc-modal-loading {
		text-align: center;
		color: var(--color-text-muted);
		padding: var(--space-lg);
		font-size: 0.85rem;
	}

	/* Template cards */
	.loc-template-card {
		display: flex;
		align-items: center;
		gap: var(--space-md);
		padding: var(--space-sm);
		background: rgba(255, 255, 255, 0.03);
		border: 1px solid rgba(255, 255, 255, 0.06);
		border-radius: var(--radius-sm);
	}

	.loc-template-info {
		flex: 1;
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.loc-template-name {
		font-weight: 600;
		font-size: 0.85rem;
	}

	.loc-template-desc {
		font-size: 0.75rem;
		color: var(--color-text-muted);
	}

	.loc-template-locations {
		display: flex;
		gap: 4px;
		flex-wrap: wrap;
		margin-top: 2px;
	}

	.loc-template-chip {
		padding: 0 var(--space-xs);
		font-size: var(--roster-t-tag);
		font-family: 'SF Mono', 'Fira Code', monospace;
		line-height: 1.5;
		border: 1px solid var(--color-tag-border);
		border-radius: var(--radius-sm);
		color: var(--color-text-muted);
	}

	/* Copy rows */
	.loc-copy-row {
		display: flex;
		align-items: center;
		justify-content: space-between;
		width: 100%;
		padding: var(--space-sm);
		background: none;
		border: 1px solid rgba(255, 255, 255, 0.06);
		border-radius: var(--radius-sm);
		color: var(--color-text);
		font-size: 0.85rem;
		cursor: pointer;
		transition: background var(--duration-fast);
	}

	.loc-copy-row:hover {
		background: rgba(255, 255, 255, 0.05);
	}

	.loc-copy-name {
		font-weight: 600;
	}

	.loc-copy-status {
		font-size: 0.72rem;
		color: var(--color-text-muted);
		text-transform: uppercase;
	}

	/* Link existing rows */
	.loc-link-row {
		display: flex;
		align-items: center;
		gap: var(--space-sm);
		padding: var(--space-sm);
		background: rgba(255, 255, 255, 0.03);
		border: 1px solid rgba(255, 255, 255, 0.06);
		border-radius: var(--radius-sm);
	}

	.loc-link-dot {
		width: 10px;
		height: 10px;
		border-radius: 50%;
		flex-shrink: 0;
	}

	.loc-link-info {
		flex: 1;
		display: flex;
		align-items: center;
		gap: var(--space-xs);
		min-width: 0;
	}

	.loc-link-label {
		font-size: 0.85rem;
		font-weight: 600;
		color: var(--color-text);
		white-space: nowrap;
		overflow: hidden;
		text-overflow: ellipsis;
	}

	.loc-link-type {
		font-size: 0.65rem;
		padding: 1px 5px;
		border-radius: 3px;
		background: rgba(255, 255, 255, 0.08);
		color: var(--color-text-muted);
		text-transform: uppercase;
		flex-shrink: 0;
	}

	/* Unlink action button */
	.loc-action-unlink:hover {
		color: var(--color-warning);
	}
</style>
