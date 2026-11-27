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
