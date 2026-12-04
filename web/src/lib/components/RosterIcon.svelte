<script lang="ts" module>
	export type { RosterIconName } from '#lib/rosterIcons.js';
</script>

<script lang="ts">
	// The roster's icons, as SVG (review F20): emoji and text glyphs depend on
	// installed fonts and turn into colour emoji that ignore the status colours
	// around them. Always decorative: the control carries the accessible name.
	// The list of names is lib/rosterIcons.ts (its test checks every one is drawn).
	import type { RosterIconName } from '#lib/rosterIcons.js';
	let { name, size = 16 }: { name: RosterIconName; size?: number } = $props();
</script>

<svg
	class="ri"
	width={size}
	height={size}
	viewBox="0 0 16 16"
	fill="none"
	stroke="currentColor"
	stroke-width="1.5"
	stroke-linecap="round"
	stroke-linejoin="round"
	aria-hidden="true"
	focusable="false"
>
	{#if name === 'note'}
		<path d="M10.5 2.5l3 3L6 13H3v-3z" /><path d="M9 4l3 3" />
	{:else if name === 'more'}
		<circle cx="3.5" cy="8" r="1.25" fill="currentColor" stroke="none" />
		<circle cx="8" cy="8" r="1.25" fill="currentColor" stroke="none" />
		<circle cx="12.5" cy="8" r="1.25" fill="currentColor" stroke="none" />
	{:else if name === 'mapPin'}
		<path d="M8 14.5s4.5-4.2 4.5-8a4.5 4.5 0 0 0-9 0c0 3.8 4.5 8 4.5 8z" /><circle cx="8" cy="6.5" r="1.6" />
	{:else if name === 'target'}
		<circle cx="8" cy="8" r="5" /><path d="M8 1v3M8 12v3M1 8h3M12 8h3" />
	{:else if name === 'close'}
		<path d="M4 4l8 8M12 4l-8 8" />
	{:else if name === 'check'}
		<path d="M3 8.5l3 3 7-7" />
	{:else if name === 'chevron'}
		<path d="M4.5 6.5L8 10l3.5-3.5" />
	{:else if name === 'warning'}
		<path d="M8 2l6.5 11.5h-13z" /><path d="M8 6.5v3" /><circle cx="8" cy="11.6" r="0.6" fill="currentColor" stroke="none" />
	{:else if name === 'message'}
		<rect x="1.75" y="3.25" width="12.5" height="9.5" rx="1.5" /><path d="M2 4l6 5 6-5" />
	{:else if name === 'plus'}
		<path d="M8 3v10M3 8h10" />
	{:else if name === 'pin'}
		<path d="M6 2h4l-.5 4 2.5 2.5H4L6.5 6z" /><path d="M8 8.5V14" />
	{:else if name === 'radio'}
		<circle cx="8" cy="9" r="1.4" fill="currentColor" stroke="none" /><path d="M5 6a4.2 4.2 0 0 0 0 6M11 6a4.2 4.2 0 0 1 0 6M2.8 3.8a7.3 7.3 0 0 0 0 10.4M13.2 3.8a7.3 7.3 0 0 1 0 10.4" />
	{:else if name === 'lock'}
		<rect x="3.5" y="7" width="9" height="7" rx="1.2" /><path d="M5.5 7V5a2.5 2.5 0 0 1 5 0v2" />
	{:else if name === 'checkIn'}
		<path d="M9.5 2.5h3a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1h-3" /><path d="M2 8h8M7 5l3 3-3 3" />
	{:else if name === 'checkOut'}
		<path d="M6.5 2.5h-3a1 1 0 0 0-1 1v9a1 1 0 0 0 1 1h3" /><path d="M6 8h8M11 5l3 3-3 3" />
	{:else if name === 'status'}
		<path d="M2.5 6.5h9l-2.5-2.5M13.5 9.5h-9l2.5 2.5" />
	{:else if name === 'assign'}
		<rect x="3" y="2.5" width="10" height="11.5" rx="1.2" /><path d="M6 2.5V1.5h4v1M5.5 7h5M5.5 10h3.5" />
	{:else if name === 'flag'}
		<path d="M3.5 14.5V2" /><path d="M3.5 2.5h8l-1.8 2.8 1.8 2.7h-8" />
	{:else if name === 'megaphone'}
		<path d="M2.5 6.5v3h2l5 3v-9l-5 3z" /><path d="M4.5 9.5l1 4h1.5l-.6-3.2" /><path d="M12 6a2.8 2.8 0 0 1 0 4" />
	{:else if name === 'swap'}
		<path d="M2.5 5h10l-2.5-2.5M13.5 11h-10l2.5 2.5" />
	{:else if name === 'storm'}
		<path d="M4.5 10.5H4a3 3 0 0 1-.3-6 4 4 0 0 1 7.6-.5 2.8 2.8 0 0 1 .7 5.5" /><path d="M8.5 8l-2 3.5h3L7.5 15" />
	{:else if name === 'phone'}
		<path d="M3 2.5h2.5l1.2 3-1.6 1a7.5 7.5 0 0 0 4.4 4.4l1-1.6 3 1.2V13a1 1 0 0 1-1 1A11.5 11.5 0 0 1 2 3.5a1 1 0 0 1 1-1z" />
	{:else if name === 'device'}
		<rect x="4.5" y="1.5" width="7" height="13" rx="1.2" /><path d="M7 12.2h2" />
	{:else if name === 'settings'}
		<path d="M2.5 4.5h11M2.5 11.5h11" /><circle cx="6" cy="4.5" r="1.6" fill="currentColor" /><circle cx="10" cy="11.5" r="1.6" fill="currentColor" />
	{:else if name === 'link'}
		<path d="M7 9a2.6 2.6 0 0 0 3.7 0l2.1-2.1a2.6 2.6 0 0 0-3.7-3.7L8.3 4" /><path d="M9 7a2.6 2.6 0 0 0-3.7 0L3.2 9.1a2.6 2.6 0 0 0 3.7 3.7l.8-.8" />
	{:else if name === 'dot'}
		<circle cx="8" cy="8" r="2" fill="currentColor" stroke="none" />
	{/if}
</svg>

<style>
	.ri {
		flex-shrink: 0;
		display: block;
	}
</style>
