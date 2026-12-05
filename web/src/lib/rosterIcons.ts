// The names RosterIcon.svelte draws: the SVG icon set for the roster and the
// rest of Net Control (SitBoard, Missions, Timeline). SVG instead of emoji
// and text glyphs (review F20): those depend on installed fonts and turn into
// colour emoji that ignore the status colours around them.
export const ROSTER_ICONS = [
	'note',
	'more',
	'mapPin',
	'target',
	'close',
	'check',
	'chevron',
	'warning',
	'message',
	'plus',
	'pin',
	'radio',
	'lock',
	'checkIn',
	'checkOut',
	'status',
	'assign',
	'flag',
	'megaphone',
	'swap',
	'storm',
	'phone',
	'device',
	'settings',
	'link',
	'dot'
] as const;

export type RosterIconName = (typeof ROSTER_ICONS)[number];
