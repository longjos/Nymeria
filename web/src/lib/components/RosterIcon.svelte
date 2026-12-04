<script lang="ts" module>
	export type RosterIconName = 'note' | 'more' | 'mapPin' | 'target' | 'close' | 'check' | 'chevron' | 'warning' | 'message' | 'plus';
</script>

<script lang="ts">
	// The roster's icons, as SVG (review F20): emoji and text glyphs depend on
	// installed fonts and turn into colour emoji that ignore the status colours
	// around them. Always decorative: the control carries the accessible name.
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
	{/if}
</svg>

<style>
	.ri {
		flex-shrink: 0;
		display: block;
	}
</style>
