/**
 * Latest-wins writes, one chain per key (review C8: the mission priority
 * select). Chromium changes a closed <select> on every arrow key and fires
 * `change` each time, so an NCS arrowing from Routine to Emergency sends
 * three writes. Racing them, or skipping the ones that land while one is in
 * flight, can leave the mission on a value the NCS only passed through.
 *
 * push(key, value) sends at once when nothing is in flight for the key.
 * While a send is in flight, later pushes only replace the pending value;
 * when the send settles the latest pending value is sent next, so every
 * key ends on the last value pushed. Every push for one chain resolves with
 * the result of the chain's final send.
 */
export interface LatestWins<V, R> {
	push(key: string, value: V): Promise<R>;
	/** A value is queued behind an in-flight send for this key. */
	hasPending(key: string): boolean;
	/** A send is in flight for this key. */
	inFlight(key: string): boolean;
}

export function createLatestWins<V, R>(send: (key: string, value: V) => Promise<R>): LatestWins<V, R> {
	const chains = new Map<string, { pending: { value: V } | null; done: Promise<R> }>();

	return {
		push(key, value) {
			const live = chains.get(key);
			if (live) {
				live.pending = { value };
				return live.done;
			}
			const chain: { pending: { value: V } | null; done: Promise<R> } = { pending: null, done: Promise.resolve() as Promise<R> };
			chains.set(key, chain);
			chain.done = (async () => {
				try {
					let v = value;
					for (;;) {
						let r: R;
						try {
							r = await send(key, v);
						} catch (e) {
							if (!chain.pending) throw e;
							r = undefined as R;
						}
						const next = chain.pending;
						chain.pending = null;
						if (!next) return r;
						v = next.value;
					}
				} finally {
					chains.delete(key);
				}
			})();
			return chain.done;
		},
		hasPending: (key) => chains.get(key)?.pending != null,
		inFlight: (key) => chains.has(key)
	};
}
