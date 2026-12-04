<script module lang="ts">
	import { writable } from 'svelte/store';

	// Several lists can be on screen at once (roster + SAG dock). Only the
	// first mounted line is a live region, so a system-wide state is
	// announced once, not once per list.
	const mounted = writable<number[]>([]);
	let nextId = 0;
</script>

<script lang="ts">
	// Degraded mode (#131): one line above a list of phone chips that says,
	// once, why every chip reads "☎ ?" ("Phone status unknown: Tailgate not
	// heard since 13:02" / "Tailgate's phone system is offline: use the
	// radio net"). The status region stays mounted while the list is, and
	// its text changes only when the meaning does (the time in "not heard
	// since" is fixed for one outage), so it is never re-announced per tick.
	// No toasts (owner decision).
	import { onMount } from 'svelte';
	import { tailgateDegradedLine } from '#lib/stores/tailgate.js';

	let { variant = 'panel' }: { /** panel: roster / course list; dock: the compact SAG dock. */ variant?: 'panel' | 'dock' } = $props();

	const id = nextId++;
	onMount(() => {
		mounted.update((ids) => [...ids, id]);
		return () => mounted.update((ids) => ids.filter((x) => x !== id));
	});
	let announcer = $derived($mounted[0] === id);

	let d = $derived($tailgateDegradedLine);
	// Primitive deriveds notify only on change: same line, no re-render.
	let text = $derived(d?.line ?? '');
	let kind = $derived(d?.kind ?? '');
	// A link or phone-system outage is a problem for NCS (warning edge);
	// connecting and catching up are transient (neutral edge).
	let problem = $derived(kind === 'link_down' || kind === 'pbx_off');
</script>

<div class="tg-degraded tg-degraded--{variant}" class:shown={text !== ''} class:problem data-tg-degraded={kind || undefined}>
	<span class="tg-degraded-glyph" aria-hidden="true">☎ ?</span>
	<p class="tg-degraded-text" role={announcer ? 'status' : undefined}>{text}</p>
</div>

<style>
	/* Collapsed to nothing when phone status can be trusted; the status
	   region stays mounted so a line that appears later is announced. */
	.tg-degraded {
		display: flex;
		align-items: baseline;
		gap: var(--space-sm);
		flex-shrink: 0;
	}

	.tg-degraded:not(.shown) {
		display: block;
		height: 0;
		overflow: hidden;
	}

	.tg-degraded:not(.shown) .tg-degraded-glyph {
		display: none;
	}

	.tg-degraded.shown {
		padding: 6px var(--space-md);
		background: var(--color-raised-strong);
		border-bottom: 1px solid var(--color-primary);
		border-left: 3px solid var(--color-text-muted);
	}

	.tg-degraded.shown.problem {
		border-left-color: var(--color-warning);
	}

	.tg-degraded--dock.shown {
		margin: 0 0 var(--space-xs);
		padding: 4px var(--space-sm);
		border: 1px solid var(--color-primary);
		border-left: 3px solid var(--color-text-muted);
		border-radius: var(--radius-sm);
	}

	.tg-degraded--dock.shown.problem {
		border-left-color: var(--color-warning);
	}

	/* Muted: a state to know, not an alarm (and never red: red is a ride
	   tier). --color-text-muted #aaa on --color-raised-strong over
	   --color-surface (≈ #26304b) is 5.8:1; --color-text 11.6:1. */
	.tg-degraded-glyph {
		flex-shrink: 0;
		font-size: 0.75rem;
		font-style: italic;
		color: var(--color-text-muted);
	}

	.tg-degraded-text {
		margin: 0;
		min-width: 0;
		font-size: 0.78rem;
		line-height: 1.4;
		color: var(--color-text-muted);
	}

	.tg-degraded.problem .tg-degraded-text {
		color: var(--color-text);
	}
</style>
