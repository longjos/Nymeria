/**
 * One way to run a roster write (status, traffic, category, pin, unpin,
 * reorder, roll-call response, mission unassign, devices, notes) so every one
 * of them answers the project rule "every action has a visible response"
 * (review F9):
 *
 * - the row is busy while the request is in flight, and a second action on a
 *   busy row is skipped rather than raced;
 * - a failure reverts the control and says why in an error toast;
 * - a success flashes the row and, when asked, toasts or announces.
 *
 * The host supplies the side effects, so the policy is testable without a
 * component (see rosterAction.test.ts).
 *
 * Mission writes run through it too, keyed `mission:<id>` (missionKey). An
 * assignment touches two rows, so assign and unassign pass both keys
 * ([missionKey(m), ci.id]): both rows go busy, either one being busy skips
 * the write, and both flash.
 */

const MISSION_KEY_PREFIX = 'mission:';

/** The busy/flash key for a mission row; never collides with a check-in id. */
export function missionKey(missionId: string): string {
	return MISSION_KEY_PREFIX + missionId;
}

/** The mission id in a missionKey, else null (a check-in key). */
export function missionIdFromKey(key: string): string | null {
	if (!key.startsWith(MISSION_KEY_PREFIX)) return null;
	const id = key.slice(MISSION_KEY_PREFIX.length);
	return id || null;
}

export interface RosterActionHost {
	isBusy(key: string): boolean;
	setBusy(key: string, on: boolean): void;
	notify(message: string, kind: 'success' | 'error' | 'info', duration?: number): void;
	/** Flash the row for `key` (a check-in id or a missionKey). */
	flash?(key: string): void;
	/** Say a sentence to screen readers without a visible toast. */
	announce?(message: string): void;
}

export interface RosterActionSpec<T> {
	/**
	 * Busy key: the check-in id for a row action, missionKey(id) for a
	 * mission, or both for an assignment (every key is held together).
	 */
	key: string | readonly string[];
	/** Verb phrase for the error toast: "change N4MED's status". */
	what: string;
	run: () => Promise<T>;
	/** Success toast text. Omit for actions whose result is visible in place. */
	ok?: string;
	/** Screen-reader sentence on success, for actions with no toast. */
	okAnnounce?: string;
	/** Put the control back the way the data says it is. */
	revert?: () => void;
	/** Flash the row on success (default true). */
	flash?: boolean;
	onSuccess?: (value: T) => void;
}

export type RosterActionResult<T> =
	| { status: 'ok'; value: T }
	| { status: 'failed'; error: unknown }
	| { status: 'skipped' };

export const ROSTER_ERROR_TOAST_MS = 6000;

/** "Couldn't <what>: <reason>", with the server's reason when it gave one. */
export function actionErrorMessage(what: string, e: unknown): string {
	let reason = 'try again';
	if (e instanceof TypeError) reason = 'check the connection';
	else if (e instanceof Error && e.message) reason = e.message;
	return `Couldn't ${what}: ${reason}`;
}

export function createRosterAction(host: RosterActionHost) {
	return async function rosterAction<T>(spec: RosterActionSpec<T>): Promise<RosterActionResult<T>> {
		const keys: readonly string[] = typeof spec.key === 'string' ? [spec.key] : spec.key;
		if (keys.some((k) => host.isBusy(k))) {
			spec.revert?.();
			return { status: 'skipped' };
		}
		for (const k of keys) host.setBusy(k, true);
		let value: T;
		try {
			value = await spec.run();
		} catch (error) {
			for (const k of keys) host.setBusy(k, false);
			spec.revert?.();
			host.notify(actionErrorMessage(spec.what, error), 'error', ROSTER_ERROR_TOAST_MS);
			return { status: 'failed', error };
		}
		for (const k of keys) host.setBusy(k, false);
		spec.onSuccess?.(value);
		if (spec.flash !== false) for (const k of keys) host.flash?.(k);
		if (spec.ok) host.notify(spec.ok, 'success');
		else if (spec.okAnnounce) host.announce?.(spec.okAnnounce);
		return { status: 'ok', value };
	};
}
