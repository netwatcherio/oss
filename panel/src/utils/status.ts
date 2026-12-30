// Shared status vocabulary for probes, links and matrix cells.
// Colours live in src/styles/tokens.css; this module gives TS/canvas/WebGL
// code the same values so every view agrees on what "degraded" looks like.

export type LinkStatus = 'healthy' | 'degraded' | 'critical' | 'blocked' | 'unknown';

export const STATUSES: LinkStatus[] = ['critical', 'degraded', 'blocked', 'unknown', 'healthy'];

/** Higher = worse. Used for problem-first sorting. */
export const STATUS_SEVERITY: Record<LinkStatus, number> = {
    healthy: 0,
    unknown: 1,
    blocked: 1,
    degraded: 2,
    critical: 3,
};

export const STATUS_LABEL: Record<LinkStatus, string> = {
    healthy: 'Healthy',
    degraded: 'Degraded',
    critical: 'Critical',
    blocked: 'Blocked',
    unknown: 'No data',
};

/** Bootstrap icon per status, so status is never conveyed by colour alone. */
export const STATUS_ICON: Record<LinkStatus, string> = {
    healthy: 'bi-check-circle-fill',
    degraded: 'bi-exclamation-triangle-fill',
    critical: 'bi-x-octagon-fill',
    blocked: 'bi-shield-slash-fill',
    unknown: 'bi-question-circle',
};

export function severityOf(status: string | undefined | null): number {
    return STATUS_SEVERITY[status as LinkStatus] ?? 0;
}

export function isIssue(status: string | undefined | null): boolean {
    return severityOf(status) >= STATUS_SEVERITY.degraded;
}

/** Reads the live token value (theme-aware) for non-CSS renderers. */
export function statusColor(status: LinkStatus, variant: '' | 'soft' | 'fg' = ''): string {
    const name = `--nw-status-${status}${variant ? `-${variant}` : ''}`;
    return getComputedStyle(document.documentElement).getPropertyValue(name).trim();
}

/**
 * How many times a history strip switches between "fine" and "has issues",
 * ignoring empty buckets. Two or more in one window reads as flapping.
 */
export function countFlaps(history: { s: string }[] | undefined): number {
    let flaps = 0;
    let prev: boolean | null = null;
    for (const b of history ?? []) {
        if (!b.s) continue;
        const bad = isIssue(b.s);
        if (prev !== null && bad !== prev) flaps++;
        prev = bad;
    }
    return flaps;
}

/** What a probe type is called in the interface. */
const TEST_LABEL: Record<string, string> = {
    PING: 'Ping',
    MTR: 'Traceroute',
    TRAFFICSIM: 'Traffic test',
};

export function testLabel(type: string): string {
    return TEST_LABEL[type] ?? type;
}

/** Latency for a tight readout: "17 ms", "1.2 s". Empty readings show a dash. */
export function fmtLatency(ms: number | undefined | null): string {
    if (!(Number(ms) > 0)) return '—';
    const v = Number(ms);
    if (v >= 10000) return `${Math.round(v / 1000)} s`;
    if (v >= 1000) return `${(v / 1000).toFixed(1)} s`;
    return `${Math.round(v)} ms`;
}

/** Packet loss for a tight readout: "0%", "0.4%", "80%". */
export function fmtLossPct(pct: number | undefined | null): string {
    const v = Number(pct);
    if (!(v > 0)) return '0%';
    if (v >= 99.95) return '100%';
    return v < 1 ? `${v.toFixed(1)}%` : `${Math.round(v)}%`;
}
