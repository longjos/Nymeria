// Where keyboard focus goes when a Tailgate net control (#127) unmounts under
// it: the banner's first action if one is showing, else the net header
// (tabindex=-1), so focus never drops to <body>.
export function focusNetFallback(doc: Document = document): void {
	const target =
		doc.querySelector<HTMLElement>('[data-tg-banner].shown button:not(:disabled)') ??
		doc.querySelector<HTMLElement>('[data-net-header]');
	target?.focus();
}
