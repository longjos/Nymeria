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
 */

export interface RosterActionHost {
	isBusy(key: string): boolean;
	setBusy(key: string, on: boolean): void;
	notify(message: string, kind: 'success' | 'error' | 'info', duration?: number): void;
	/** Flash the row for `key` (a check-in id). */
	flash?(key: string): void;
	/** Say a sentence to screen readers without a visible toast. */
	announce?(message: string): void;
}

export interface RosterActionSpec<T> {
	/** Busy key: the check-in id for a row action. */
	key: string;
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
		if (host.isBusy(spec.key)) {
			spec.revert?.();
			return { status: 'skipped' };
		}
		host.setBusy(spec.key, true);
		let value: T;
		try {
			value = await spec.run();
		} catch (error) {
			host.setBusy(spec.key, false);
			spec.revert?.();
			host.notify(actionErrorMessage(spec.what, error), 'error', ROSTER_ERROR_TOAST_MS);
			return { status: 'failed', error };
		}
		host.setBusy(spec.key, false);
		spec.onSuccess?.(value);
		if (spec.flash !== false) host.flash?.(spec.key);
		if (spec.ok) host.notify(spec.ok, 'success');
		else if (spec.okAnnounce) host.announce?.(spec.okAnnounce);
		return { status: 'ok', value };
	};
}
