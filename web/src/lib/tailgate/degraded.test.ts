import { describe, it, expect } from 'vitest';
import { degradedState, degradedLine, LINK_DOWN_CALL_REASON, PBX_OFF_LINE } from './degraded.js';
import { callBlockedReason } from './call.js';
import type { TailgateLinkView, TailgateNode, TailgateLinkState } from '#lib/types.js';

function link(state: TailgateLinkState, extra: Partial<TailgateLinkView> = {}): TailgateLinkView {
	return {
		linked: state !== 'unlinked',
		state,
		stopReason: '',
		name: 'tg-ride',
		prefix: '445',
		version: '0.9.0',
		fingerprint: '',
		transport: 'tls',
		encrypted: true,
		certPin: '',
		hostAllowsPlain: false,
		appAllowsPlain: false,
		scopes: ['read', 'dial'],
		pingMs: 1000,
		lastFrameAt: '2026-12-03T13:02:00Z',
		lastHelloAt: '2026-12-03T12:00:00Z',
		rttMs: 4,
		notice: '',
		...extra
	};
}

const UP: TailgateNode = { name: 'tg-ride', prefix: '445', pbxUp: true, startedAt: 1000 };
const OFF: TailgateNode = { ...UP, pbxUp: false };
const fmt = (iso: string) => (iso === '2026-12-03T13:02:00Z' ? '13:02' : '??:??');

describe('degradedState', () => {
	it('says a system-wide state once, with the copy from the issue', () => {
		const tests: { name: string; link: TailgateLinkView; node: TailgateNode | null; awaiting?: boolean; want: null | { kind: string; line: string; chip: string; call: string | null } }[] = [
			{ name: 'ok, phone system up', link: link('ok'), node: UP, want: null },
			{ name: 'ok, no node yet', link: link('ok'), node: null, want: null },
			// Reconnecting is not degraded: chips keep their last state and as-of.
			{ name: 'reconnecting', link: link('reconnecting'), node: UP, want: null },
			{
				name: 'down',
				link: link('down'),
				node: UP,
				want: {
					kind: 'link_down',
					line: 'Phone status unknown: Tailgate not heard since 13:02',
					chip: 'Tailgate not heard since 13:02',
					call: 'Tailgate unreachable: use the radio'
				}
			},
			{
				name: 'down hides a stale phone-system state',
				link: link('down'),
				node: OFF,
				want: {
					kind: 'link_down',
					line: 'Phone status unknown: Tailgate not heard since 13:02',
					chip: 'Tailgate not heard since 13:02',
					call: 'Tailgate unreachable: use the radio'
				}
			},
			{
				name: 'down, never heard since Nymeria started',
				link: link('down', { lastFrameAt: null }),
				node: null,
				want: {
					kind: 'link_down',
					line: 'Phone status unknown: Tailgate not heard since Nymeria started',
					chip: 'Tailgate not heard since Nymeria started',
					call: 'Tailgate unreachable: use the radio'
				}
			},
			{
				name: 'connecting after a restart: never stale chips',
				link: link('connecting', { lastFrameAt: null }),
				node: null,
				want: {
					kind: 'connecting',
					line: 'Phone status unknown: connecting to Tailgate…',
					chip: 'connecting to Tailgate',
					call: 'Tailgate unreachable: use the radio'
				}
			},
			{
				name: 'phone system offline',
				link: link('ok'),
				node: OFF,
				want: {
					kind: 'pbx_off',
					line: "Tailgate's phone system is offline: use the radio net",
					chip: "Tailgate's phone system is offline",
					call: "Tailgate's phone system is offline: use the radio net"
				}
			},
			{
				name: 'phone system offline while reconnecting',
				link: link('reconnecting'),
				node: OFF,
				want: {
					kind: 'pbx_off',
					line: "Tailgate's phone system is offline: use the radio net",
					chip: "Tailgate's phone system is offline",
					call: "Tailgate's phone system is offline: use the radio net"
				}
			},
			{
				// The link came back without a hello: the browser waits for a
				// fresh snapshot before trusting any chip; calls work.
				name: 'back, waiting for a fresh snapshot',
				link: link('ok'),
				node: UP,
				awaiting: true,
				want: {
					kind: 'catching_up',
					line: 'Phone status unknown: Tailgate is back, catching up…',
					chip: 'Tailgate is back, catching up',
					call: null
				}
			},
			// The feature is off, not degraded: chips and Call go away.
			{ name: 'unlinked', link: link('unlinked'), node: UP, want: null },
			{ name: 'revoked (410)', link: link('revoked'), node: UP, want: null },
			{ name: 'stopped (pin mismatch)', link: link('stopped'), node: OFF, want: null },
			{ name: 'revoked, awaiting', link: link('revoked'), node: UP, awaiting: true, want: null }
		];
		for (const tc of tests) {
			const got = degradedState({ link: tc.link, node: tc.node, awaitingSnapshot: tc.awaiting, fmt });
			if (tc.want === null) {
				expect(got, tc.name).toBeNull();
				continue;
			}
			expect(got, tc.name).not.toBeNull();
			expect(got!.kind, tc.name).toBe(tc.want.kind);
			expect(got!.line, tc.name).toBe(tc.want.line);
			expect(got!.chipReason, tc.name).toBe(tc.want.chip);
			expect(got!.callReason, tc.name).toBe(tc.want.call);
		}
	});

	it('the call reason matches what disables Call', () => {
		for (const [l, n] of [
			[link('down'), UP],
			[link('connecting'), null],
			[link('ok'), OFF]
		] as const) {
			const d = degradedState({ link: l, node: n, fmt });
			expect(d?.callReason).toBe(callBlockedReason(l, n));
		}
		expect(LINK_DOWN_CALL_REASON).toBe('Tailgate unreachable: use the radio');
		expect(PBX_OFF_LINE).toBe("Tailgate's phone system is offline: use the radio net");
	});

	it('its key changes only when what the line means changes', () => {
		const a = degradedState({ link: link('down'), node: UP, fmt })!;
		const b = degradedState({ link: link('down', { rttMs: 99, pingMs: 5000 }), node: UP, fmt })!;
		expect(a.key).toBe(b.key);
		const c = degradedState({ link: link('ok'), node: OFF, fmt })!;
		expect(c.key).not.toBe(a.key);
		const d = degradedState({ link: link('connecting', { lastFrameAt: null }), node: null, fmt })!;
		expect(d.key).not.toBe(a.key);
	});
});

describe('degradedLine', () => {
	const base = { link: link('down'), node: UP, fmt };

	it('shows only for a net linked to a Tailgate event', () => {
		expect(degradedLine({ ...base, netLinked: false, phonesOn: false })).toBeNull();
		expect(degradedLine({ ...base, netLinked: true, phonesOn: true })?.kind).toBe('link_down');
		// After a restart nothing has been heard (no chips yet), but the
		// net is linked: the line still says why there is no phone status.
		expect(degradedLine({ ...base, link: link('connecting', { lastFrameAt: null }), node: null, netLinked: true, phonesOn: false })?.kind).toBe(
			'connecting'
		);
	});

	it('leaves "phone system offline" to the banner when the net shows no chips', () => {
		expect(degradedLine({ link: link('ok'), node: OFF, fmt, netLinked: true, phonesOn: false })).toBeNull();
		expect(degradedLine({ link: link('ok'), node: OFF, fmt, netLinked: true, phonesOn: true })?.kind).toBe('pbx_off');
	});

	it('is null when nothing is wrong', () => {
		expect(degradedLine({ link: link('ok'), node: UP, fmt, netLinked: true, phonesOn: true })).toBeNull();
	});
});
