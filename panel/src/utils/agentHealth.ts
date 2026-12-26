// Per-agent target health for the workspace grid, worked out from the
// connectivity matrix: one request covers every agent in the workspace.
import type { ConnectivityMatrix, ConnectivityMatrixEntry } from '@/types';
import { severityOf, type LinkStatus } from './status';

export interface AgentTargetHealth {
    total: number;
    healthy: number;
    degraded: number;
    critical: number;
    blocked: number;
    unknown: number;
    /** Worst status across the agent's targets. */
    status: LinkStatus;
    /** Names of the degraded and critical targets, worst first. */
    issues: string[];
}

/** Same rule as the matrix cell: the controller's verdict, else the worst probe. */
export function entryStatus(e: ConnectivityMatrixEntry): LinkStatus {
    if (e.worst_status) return e.worst_status;
    let worst: LinkStatus = 'unknown';
    let sev = -1;
    for (const ps of e.probe_status ?? []) {
        const v = severityOf(ps.status);
        if (v > sev) { sev = v; worst = ps.status; }
    }
    return worst;
}

// For a card's icon: any measured target outranks "no data", and problems outrank healthy.
const CARD_RANK: LinkStatus[] = ['unknown', 'healthy', 'blocked', 'degraded', 'critical'];

export function targetHealthByAgent(matrix: ConnectivityMatrix | null | undefined): Record<number, AgentTargetHealth> {
    const out: Record<number, AgentTargetHealth> = {};
    const problems: Record<number, { name: string; sev: number }[]> = {};
    for (const e of matrix?.entries ?? []) {
        const h = (out[e.source_agent_id] ??= {
            total: 0, healthy: 0, degraded: 0, critical: 0, blocked: 0, unknown: 0, status: 'unknown', issues: [],
        });
        const status = entryStatus(e);
        h.total++;
        h[status]++;
        if (CARD_RANK.indexOf(status) > CARD_RANK.indexOf(h.status)) h.status = status;
        if (status === 'degraded' || status === 'critical') {
            (problems[e.source_agent_id] ??= []).push({ name: e.target_name || e.target_id, sev: severityOf(status) });
        }
    }
    for (const [id, list] of Object.entries(problems)) {
        out[Number(id)]!.issues = list.sort((a, b) => b.sev - a.sev).map(p => p.name);
    }
    return out;
}

const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;

/** One line for an agent card, e.g. "1 of 3 targets needs attention: 8.8.8.8". */
export function describeTargetHealth(h: AgentTargetHealth | undefined, lookbackMin = 15): string {
    if (!h || h.total === 0) return 'No targets monitored yet';
    const issues = h.degraded + h.critical;
    if (issues > 0) {
        const names = h.issues.slice(0, 2).join(', ') + (h.issues.length > 2 ? ` and ${h.issues.length - 2} more` : '');
        return `${issues} of ${plural(h.total, 'target')} ${issues === 1 ? 'needs' : 'need'} attention${names ? `: ${names}` : ''}`;
    }
    if (h.unknown === h.total) return `${plural(h.total, 'target')}, no results in the last ${lookbackMin} minutes`;
    const extras = [
        h.blocked ? `${h.blocked} blocking pings` : '',
        h.unknown ? `${h.unknown} without recent data` : '',
    ].filter(Boolean).join(', ');
    const base = h.healthy === h.total
        ? (h.total === 1 ? '1 target, healthy' : `All ${h.total} targets healthy`)
        : `${h.healthy} of ${plural(h.total, 'target')} healthy`;
    return extras ? `${base} (${extras})` : base;
}
