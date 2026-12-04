// Svelte actions for the panel's anchored menus, shared by NetControlPanel's
// header menus and RosterCard's status and ⋯ menus (one menu pattern, review
// F14).

/**
 * Promote a fixed-position overlay into the top layer.
 *
 * Every shell Net Control renders in is transformed — SidePanel is
 * `translateX(0)` when open, BottomSheet carries an inline `translateY` —
 * and any transform other than `none` makes that ancestor the containing
 * block for `position: fixed` descendants. Coordinates from
 * getBoundingClientRect() are viewport coordinates, so the menus landed
 * hundreds of pixels away (measured: a menu anchored to a chip at x=856
 * rendered at x=1609 in a 1280px viewport, entirely off-screen).
 *
 * The top layer has no containing-block ancestor, so `fixed` resolves
 * against the viewport again. The attribute is set here rather than in the
 * markup deliberately: `[popover]` is `display: none` until shown, so on an
 * engine without the API the element must never receive the attribute at
 * all, or it would vanish instead of merely being mispositioned.
 */
export function topLayer(node: HTMLElement) {
	if (typeof node.showPopover !== 'function') return;
	try {
		node.setAttribute('popover', 'manual');
		node.showPopover();
	} catch {
		node.removeAttribute('popover');
	}
	return {
		destroy() {
			try {
				if (node.isConnected) node.hidePopover();
			} catch {
				/* already closed by the engine */
			}
		}
	};
}

const ITEM_SELECTOR = '[role="menuitem"]:not([disabled]), [role="menuitemradio"]:not([disabled]), [role="menuitemcheckbox"]:not([disabled])';

export interface MenuNavOptions {
	onLeave?: () => void;
	trigger?: () => Element | null | undefined;
	/** The item focused on open (default the first): a status menu starts on the current status. */
	initial?: () => number;
}

/**
 * The WAI-ARIA menu keyboard contract for a role="menu": focus lands on the
 * first item (or `initial`) when the menu opens, Up/Down move between items
 * and wrap, Home/End jump to the ends, and only the active item is tabbable
 * (roving tabindex) so Tab leaves the menu rather than walking it. Escape and
 * outside-press dismissal stay with the owner's handlers, which also return
 * focus to the invoking control. When Tab (or anything else) moves focus
 * somewhere other than the menu or its trigger, `onLeave` closes it so no
 * menu is left open detached from focus.
 */
export function menuNav(node: HTMLElement, opts?: MenuNavOptions) {
	const items = () => Array.from(node.querySelectorAll<HTMLElement>(ITEM_SELECTOR));

	function activate(index: number) {
		const list = items();
		if (list.length === 0) return;
		const i = ((index % list.length) + list.length) % list.length;
		list.forEach((el, n) => el.setAttribute('tabindex', n === i ? '0' : '-1'));
		list[i].focus();
	}

	function onKeydown(e: KeyboardEvent) {
		const list = items();
		if (list.length === 0) return;
		const cur = list.indexOf(document.activeElement as HTMLElement);
		switch (e.key) {
			case 'ArrowDown':
				e.preventDefault();
				activate(cur + 1);
				break;
			case 'ArrowUp':
				// From outside the item list, Up enters at the end.
				e.preventDefault();
				activate(cur < 0 ? -1 : cur - 1);
				break;
			case 'Home':
				e.preventDefault();
				activate(0);
				break;
			case 'End':
				e.preventDefault();
				activate(list.length - 1);
				break;
		}
	}

	function onFocusout(e: FocusEvent) {
		const to = e.relatedTarget as Node | null;
		// null: focus left the page or went to no element; outside-press
		// handling owns that case.
		if (!to || node.contains(to) || opts?.trigger?.()?.contains(to)) return;
		opts?.onLeave?.();
	}

	node.addEventListener('keydown', onKeydown);
	node.addEventListener('focusout', onFocusout);
	activate(opts?.initial?.() ?? 0);
	return {
		destroy() {
			node.removeEventListener('keydown', onKeydown);
			node.removeEventListener('focusout', onFocusout);
		}
	};
}
