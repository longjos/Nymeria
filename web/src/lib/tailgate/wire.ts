// Tailgate's snake_case snapshot (apps.md §7.1) → Nymeria's camelCase view.
// Mirrors Go's tailgate.ViewFromWire field for field. Production code never
// sees wire JSON (the server's mirror serves camelCase); tests use this to
// run Tailgate's fixtures through the same status code the UI runs.
import type {
	TailgateCall,
	TailgateEvent,
	TailgateHolder,
	TailgateNode,
	TailgatePhone,
	TailgatePresence,
	TailgateRole
} from '#lib/types.js';
import type { StatusSource } from './status.js';

export interface WireHolder {
	kind: 'extension' | 'person' | 'outside';
	extension?: string;
	operator?: string;
	callsign?: string;
	licensed?: boolean;
	label?: string;
	state?: string;
	since: number;
}

export interface WireRole {
	id: number;
	number: string;
	name: string;
	kind: string;
	lane: string;
	priority: number;
	holder: WireHolder | null;
	next: string;
}

export interface WireSnapshot {
	as_of: number;
	node: { name: string; prefix: string; pbx_up: boolean; started_at: number } | null;
	event: { id: number; name: string; short: string; active: boolean; day: number; days: number } | null;
	roles: WireRole[] | null;
	presence: { number: string; state: string; last_seen: number; since: number }[] | null;
	calls: { id: string; parties: { number: string; role?: string; role_number?: string; state: string }[] | null; started_at: number }[] | null;
	phones: { number: string; name: string; operator_callsign: string; enabled: boolean }[] | null;
}

export interface SnapshotView extends StatusSource {
	event: TailgateEvent | null;
}

function holder(h: WireHolder | null): TailgateHolder | null {
	if (!h) return null;
	return {
		kind: h.kind,
		extension: h.extension ?? '',
		operator: h.operator ?? '',
		callsign: h.callsign ?? '',
		licensed: h.licensed ?? false,
		label: h.label ?? '',
		state: h.state ?? '',
		since: h.since ?? 0
	};
}

export function fromWire(s: WireSnapshot): SnapshotView {
	const node: TailgateNode | null = s.node
		? { name: s.node.name, prefix: s.node.prefix, pbxUp: s.node.pbx_up, startedAt: s.node.started_at }
		: null;
	const event: TailgateEvent | null = s.event ? { ...s.event } : null;
	const roles: TailgateRole[] = (s.roles ?? []).map((r) => ({
		id: r.id,
		number: r.number,
		name: r.name,
		kind: r.kind,
		lane: r.lane,
		priority: r.priority,
		holder: holder(r.holder),
		next: r.next ?? ''
	}));
	const presence: TailgatePresence[] = (s.presence ?? []).map((p) => ({
		number: p.number,
		state: p.state as TailgatePresence['state'],
		lastSeen: p.last_seen,
		since: p.since
	}));
	const calls: TailgateCall[] = (s.calls ?? []).map((c) => ({
		id: c.id,
		startedAt: c.started_at,
		parties: (c.parties ?? []).map((p) => ({
			number: p.number,
			role: p.role ?? '',
			roleNumber: p.role_number ?? '',
			state: p.state
		}))
	}));
	const phones: TailgatePhone[] = (s.phones ?? []).map((p) => ({
		number: p.number,
		name: p.name,
		operatorCallsign: p.operator_callsign,
		enabled: p.enabled
	}));
	return { node, event, roles, presence, calls, phones, asOf: s.as_of };
}
