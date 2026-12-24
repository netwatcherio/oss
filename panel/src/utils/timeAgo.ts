// Short relative times for tables. Go's zero time ("0001-01-01…", or year 0
// once shifted to a local zone) and null both mean it never happened.

export function realDate(raw: string | null | undefined): Date | null {
    if (!raw) return null;
    const d = new Date(raw);
    return Number.isNaN(d.getTime()) || d.getUTCFullYear() < 2000 ? null : d;
}

export function timeAgo(raw: string | null | undefined, now = Date.now()): string {
    const d = realDate(raw);
    if (!d) return 'Never';
    const s = (now - d.getTime()) / 1000;
    if (s < 60) return 'Just now'; // includes clocks slightly ahead of ours
    if (s < 3600) return `${Math.floor(s / 60)}m ago`;
    if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
    if (s < 30 * 86400) return `${Math.floor(s / 86400)}d ago`;
    return d.toLocaleDateString();
}

/** Full local date and time, for tooltips. Empty when it never happened. */
export function fullDate(raw: string | null | undefined): string {
    return realDate(raw)?.toLocaleString() ?? '';
}

export function shortDate(raw: string | null | undefined): string {
    return realDate(raw)?.toLocaleDateString() ?? '–';
}

/** Elapsed time since `raw`, e.g. "2h 14m". */
export function durationSince(raw: string, now = Date.now()): string {
    const s = Math.max(0, Math.floor((now - new Date(raw).getTime()) / 1000));
    if (s < 60) return `${s}s`;
    if (s < 3600) return `${Math.floor(s / 60)}m`;
    if (s < 86400) return `${Math.floor(s / 3600)}h ${Math.floor((s % 3600) / 60)}m`;
    return `${Math.floor(s / 86400)}d ${Math.floor((s % 86400) / 3600)}h`;
}
