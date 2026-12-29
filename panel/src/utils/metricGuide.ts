// Plain-language guide to the numbers the panel shows: what each metric
// means, what "good" looks like, and a one-sentence verdict for a path.
// Thresholds match the connectivity matrix legend (healthy <5% loss and
// <100 ms, critical >25% loss or >200 ms) so a probe page and its matrix cell
// never disagree.
import { STATUS_LABEL, STATUS_SEVERITY, type LinkStatus } from './status';
import { calculateMOS, getMosQuality, getMosQualityLabel, type MosQuality } from './mos';

export type MetricKey =
    | 'current' | 'average' | 'range' | 'p95' | 'loss' | 'jitter' | 'mos'
    | 'successRate' | 'healthScore' | 'outOfOrder' | 'duplicates';

export interface MetricInfo {
    label: string;
    /** One short line shown under the value. */
    caption: string;
    /** Longer explanation for the hint popover. */
    explain: string;
}

export const LATENCY_DEGRADED_MS = 100;
export const LATENCY_CRITICAL_MS = 200;
export const LOSS_DEGRADED_PCT = 5;
export const LOSS_CRITICAL_PCT = 25;
/** Jitter above this is audible in calls even when latency and loss are fine. */
export const JITTER_DEGRADED_MS = 30;

/** MOS at or above this sounds clear ("good" on the five-step scale). */
export const MOS_CLEAR = 4.0;

export const METRICS: Record<MetricKey, MetricInfo> = {
    current: {
        label: 'Latest',
        caption: 'most recent round trip',
        explain: 'How long the most recent ping took to reach the target and come back.',
    },
    average: {
        label: 'Average',
        caption: 'typical round trip',
        explain: `Mean round-trip time over the selected period. Under ${LATENCY_DEGRADED_MS} ms is healthy; over ${LATENCY_CRITICAL_MS} ms feels slow and hurts calls.`,
    },
    range: {
        label: 'Fastest – slowest',
        caption: 'best and worst single ping',
        explain: 'The fastest and slowest individual pings in the period. A wide gap means latency is unstable, even if the average looks fine.',
    },
    p95: {
        label: '95th percentile',
        caption: '95% of pings were faster',
        explain: 'Only 1 ping in 20 was slower than this. It shows the bad moments that an average hides.',
    },
    loss: {
        label: 'Packet loss',
        caption: 'pings that got no reply',
        explain: `Share of pings that never came back. 0% is normal. Over 1% is noticeable in calls and video; ${LOSS_DEGRADED_PCT}% or more is a degraded connection.`,
    },
    jitter: {
        label: 'Jitter',
        caption: 'variation between pings',
        explain: `How much the round-trip time varies from one ping to the next. Under ${JITTER_DEGRADED_MS} ms is fine; higher makes audio choppy.`,
    },
    mos: {
        label: 'Call quality (MOS)',
        caption: 'estimated, 1 (bad) to 5',
        explain: 'Mean Opinion Score: an estimate of how a voice call would sound over this path, worked out from latency, jitter and loss. 4.0 or more is clear; under 3.6 people start to complain.',
    },
    successRate: {
        label: 'Success rate',
        caption: 'checks that got an answer',
        explain: 'Share of checks in the period that completed without an error or timeout.',
    },
    healthScore: {
        label: 'Health score',
        caption: 'all paths combined, 0 to 100',
        explain: 'Packet loss, latency, jitter and call quality across every path this agent tests, in both directions where measured. The worst path limits it, so one dead target still shows. 75 or more is healthy, 55 to 74 is degraded, and it drops to 0 while the agent is offline.',
    },
    outOfOrder: {
        label: 'Out of order',
        caption: 'packets that arrived late',
        explain: 'Packets that arrived after a later one. A few are harmless; many suggest the traffic is being split across routes.',
    },
    duplicates: {
        label: 'Duplicates',
        caption: 'packets received twice',
        explain: 'Packets delivered more than once. Usually a sign of a routing loop or a misbehaving device.',
    },
};

export function rateLatency(ms: number): LinkStatus {
    if (!Number.isFinite(ms) || ms <= 0) return 'unknown';
    if (ms >= LATENCY_CRITICAL_MS) return 'critical';
    if (ms >= LATENCY_DEGRADED_MS) return 'degraded';
    return 'healthy';
}

export function rateLoss(pct: number): LinkStatus {
    if (!Number.isFinite(pct) || pct < 0) return 'unknown';
    if (pct > LOSS_CRITICAL_PCT) return 'critical';
    if (pct >= LOSS_DEGRADED_PCT) return 'degraded';
    return 'healthy';
}

export function rateJitter(ms: number): LinkStatus {
    if (!Number.isFinite(ms) || ms < 0) return 'unknown';
    return ms >= JITTER_DEGRADED_MS ? 'degraded' : 'healthy';
}

/** Maps the five-step MOS scale onto the shared status vocabulary. */
export function rateMos(quality: MosQuality): LinkStatus {
    if (quality === 'excellent' || quality === 'good') return 'healthy';
    if (quality === 'fair') return 'degraded';
    return 'critical';
}

const worst = (...s: LinkStatus[]): LinkStatus =>
    s.includes('critical') ? 'critical' : s.includes('degraded') ? 'degraded' : 'healthy';

export function fmtMs(ms: number): string {
    if (!Number.isFinite(ms)) return '–';
    return ms >= 100 ? `${Math.round(ms)} ms` : `${ms.toFixed(1)} ms`;
}

export function fmtPct(pct: number): string {
    if (!Number.isFinite(pct)) return '–';
    if (pct === 0) return '0%';
    return pct < 0.1 ? '<0.1%' : `${pct.toFixed(1)}%`;
}

export interface PathSample {
    /** What is being reached, e.g. "1.1.1.1" or an agent name. */
    target: string;
    samples: number;
    avgLatencyMs: number;
    p95LatencyMs?: number;
    lossPct: number;
    jitterMs?: number;
    /** Call quality the agent measured, when it did; otherwise it is estimated. */
    mosScore?: number;
    /** Agent the measurements come from, for "no results from X". */
    source?: string;
    /** Where the period stopped being measured or answered, if it did. */
    outage?: PathOutage;
}

export interface PathPoint {
    /** When the result was taken, ms since epoch. */
    t: number;
    lossPct: number;
}

export interface PathOutage {
    /**
     * silent: results stopped arriving, so the measuring agent is offline or
     * the probe stopped. unanswered: results keep arriving but every packet
     * in them was lost, so the far end stopped responding.
     */
    kind: 'silent' | 'unanswered';
    /** When it began, ms since epoch. */
    sinceMs: number;
    /** How long it had lasted by the end of the period. */
    durationMs: number;
    /** Results missing earlier in the period, in gaps that later recovered. */
    missingMs: number;
}

const OUTAGE_MIN_MS = 3 * 60_000;

/**
 * Looks at when results were taken, not only at their values. A path whose
 * agent went offline halfway through has perfect figures for the half it
 * reported, so the figures alone call it healthy.
 *
 * Returns the outage the period ends in, if any: results that stopped
 * arriving, or a run of results with every packet lost. `missingMs` adds up
 * earlier gaps that recovered. Returns null when the period is covered.
 */
export function findOutage(points: PathPoint[], fromMs: number, toMs: number, nowMs = Date.now()): PathOutage | null {
    const pts = points.filter(p => Number.isFinite(p.t)).sort((a, b) => a.t - b.t);
    if (pts.length < 2) return null;
    const end = Math.min(toMs, nowMs);
    const gaps: number[] = [];
    for (let i = 1; i < pts.length; i++) gaps.push(pts[i]!.t - pts[i - 1]!.t);
    const sorted = [...gaps].sort((a, b) => a - b);
    const spacing = sorted[Math.floor(sorted.length / 2)] ?? 0;
    // Three missed results in a row, and never less than three minutes: one
    // late report is not an outage.
    const limit = Math.max(spacing * 3, OUTAGE_MIN_MS);

    let missingMs = 0;
    for (const g of gaps) if (g > limit) missingMs += g - spacing;

    const last = pts[pts.length - 1]!;
    if (end - last.t > limit && last.t >= fromMs - limit) {
        return { kind: 'silent', sinceMs: last.t + spacing, durationMs: end - last.t - spacing, missingMs };
    }

    // The run of fully lost results the period ends with.
    let i = pts.length;
    while (i > 0 && pts[i - 1]!.lossPct >= 99.9) i--;
    if (i > 0 && i < pts.length) {
        const sinceMs = pts[i]!.t;
        const durationMs = end - sinceMs;
        if (durationMs > limit) return { kind: 'unanswered', sinceMs, durationMs, missingMs };
    }
    return null;
}

/** "25 minutes", "2 hours", "3 days". */
export function fmtSpan(ms: number): string {
    const mins = Math.max(1, Math.round(ms / 60_000));
    const unit = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
    if (mins < 90) return unit(mins, 'minute');
    const hours = Math.round(mins / 60);
    if (hours < 48) return unit(hours, 'hour');
    return unit(Math.round(hours / 24), 'day');
}

function fmtClock(ms: number, nowMs = Date.now()): string {
    const d = new Date(ms);
    const time = d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
    if (d.toDateString() === new Date(nowMs).toDateString()) return time;
    return `${d.toLocaleDateString(undefined, { day: 'numeric', month: 'short' })}, ${time}`;
}

export interface Verdict {
    status: LinkStatus;
    headline: string;
    detail: string;
    /** Estimated call quality, when there was enough data to work it out. */
    mos?: { score: number; label: string; quality: MosQuality };
}

/**
 * One-sentence answer to "is this path OK?", with the reasons. The status
 * comes from latency and loss only (the matrix rule); jitter and call quality
 * are explained in the detail without changing it.
 */
export function summarisePath(p: PathSample): Verdict {
    const target = p.target || 'the target';
    if (p.outage) {
        // The figures passed in describe the time before the outage.
        const o = p.outage;
        const before = p.samples > 0 && p.lossPct < 100
            ? summarisePath({ ...p, outage: undefined })
            : null;
        const earlier = before
            ? ` Before that: ${before.detail.charAt(0).toLowerCase()}${before.detail.slice(1)}`
            : '';
        const at = fmtClock(o.sinceMs);
        const span = fmtSpan(o.durationMs);
        if (o.kind === 'silent') {
            const source = p.source || 'the agent';
            return {
                status: 'critical',
                headline: `No results from ${source} since ${at}`,
                detail: `${source.charAt(0).toUpperCase()}${source.slice(1)} stopped reporting on this path ${span} before the end of this period. It may be offline, or the probe may have been turned off, so nothing is known about the path since then.${earlier}`,
                mos: before?.mos,
            };
        }
        return {
            status: 'critical',
            headline: `${target} stopped responding at ${at}`,
            detail: `Every packet sent in the last ${span} of this period went unanswered. ${target.charAt(0).toUpperCase()}${target.slice(1)} may be down or unreachable.${earlier}`,
            mos: before?.mos,
        };
    }
    if (!p.samples) {
        return {
            status: 'unknown',
            headline: `No results for ${target} in this period`,
            detail: 'Pick a longer time range, or check that the agent is online and the probe is enabled.',
        };
    }
    if (p.lossPct >= 100) {
        return {
            status: 'critical',
            headline: `${target} is not responding`,
            detail: 'Every ping in this period went unanswered. The target may be down, unreachable from this agent, or blocking ICMP.',
        };
    }

    const latency = rateLatency(p.avgLatencyMs);
    const loss = rateLoss(p.lossPct);
    const status = worst(latency, loss);
    const jitter = p.jitterMs ?? 0;
    const mosResult = p.mosScore && p.mosScore > 0
        ? { mos: p.mosScore, quality: getMosQuality(p.mosScore) }
        : calculateMOS(p.avgLatencyMs, jitter, p.lossPct);
    const mos = { score: mosResult.mos, label: getMosQualityLabel(mosResult.quality), quality: mosResult.quality };

    const p95 = p.p95LatencyMs && p.p95LatencyMs > 0 ? `, and 95% within ${fmtMs(p.p95LatencyMs)}` : '';
    const parts: string[] = [];
    parts.push(
        latency === 'healthy'
            ? `Replies took ${fmtMs(p.avgLatencyMs)} on average${p95}.`
            : `Replies took ${fmtMs(p.avgLatencyMs)} on average${p95}; under ${LATENCY_DEGRADED_MS} ms is healthy.`,
    );
    if (p.lossPct === 0) parts.push('No packets were lost.');
    else if (loss === 'healthy') parts.push(`${fmtPct(p.lossPct)} of packets were lost, which is minor but can be heard in calls above 1%.`);
    else parts.push(`${fmtPct(p.lossPct)} of packets were lost; under ${LOSS_DEGRADED_PCT}% is healthy.`);
    if (rateJitter(jitter) === 'degraded') parts.push(`Jitter of ${fmtMs(jitter)} is high enough to make audio choppy.`);
    parts.push(`${p.mosScore && p.mosScore > 0 ? 'Call quality' : 'Estimated call quality'} is ${mos.label.toLowerCase()} (MOS ${mos.score.toFixed(2)}).`);

    const headline =
        status === 'healthy' ? `${target} is reachable and responding normally`
        : status === 'degraded' ? `The connection to ${target} is degraded`
        : `The connection to ${target} has serious problems`;

    return { status, headline, detail: parts.join(' '), mos };
}

/** Turns "5 targets, 1 critical, 1 degraded" into a sentence for an agent or workspace. */
/**
 * The verdict for a path measured two ways. Ping and simulated traffic can
 * disagree (ICMP is often rate-limited or dropped where real traffic is not,
 * and the reverse), so the worse of the two leads and the other is stated
 * beside it. Health scores count both, so the page must show both.
 */
export function summariseTests(ping: PathSample | null, traffic: PathSample | null): Verdict {
    const primary = ping ?? traffic;
    if (!primary) return summarisePath({ target: '', samples: 0, avgLatencyMs: 0, lossPct: 0 });
    // An outage is one statement about the path, not one per test.
    if (!ping || !traffic || primary.outage) return summarisePath(primary);

    const vp = summarisePath(ping);
    const vt = summarisePath(traffic);
    const trafficLeads = STATUS_SEVERITY[vt.status] > STATUS_SEVERITY[vp.status];
    const lead = trafficLeads ? vt : vp;
    const other = trafficLeads ? ping : traffic;
    const otherStatus = (trafficLeads ? vp : vt).status;
    const leadName = trafficLeads ? 'simulated traffic' : 'ping';
    const otherName = trafficLeads ? 'Ping' : 'Simulated traffic';
    const figures = `${fmtMs(other.avgLatencyMs)} average, ${other.lossPct === 0 ? 'no' : fmtPct(other.lossPct)} loss`;
    const note = otherStatus === lead.status
        ? `${otherName} on the same path agrees: ${figures}.`
        : `This is from ${leadName}. ${otherName} on the same path is ${STATUS_LABEL[otherStatus].toLowerCase()}: ${figures}.`;
    // Call quality comes from the traffic test when there is one: it measures it.
    return { ...lead, detail: `${lead.detail} ${note}`, mos: vt.mos ?? lead.mos };
}

export function summariseTargets(counts: { total: number; critical: number; degraded: number; unknown: number }, names: string[] = []): Verdict {
    const { total, critical, degraded, unknown } = counts;
    if (total === 0) {
        return {
            status: 'unknown',
            headline: 'Nothing is being monitored yet',
            detail: 'Add a probe to start measuring latency, packet loss and routes to a target.',
        };
    }
    const issues = critical + degraded;
    const list = names.length ? `: ${names.slice(0, 3).join(', ')}${names.length > 3 ? ` and ${names.length - 3} more` : ''}` : '';
    const plural = (n: number, w: string) => `${n} ${w}${n === 1 ? '' : 's'}`;
    if (issues === 0 && unknown === total) {
        return {
            status: 'unknown',
            headline: 'Waiting for the first results',
            detail: `${plural(total, 'target')} configured, but no data has arrived yet. Results usually appear within a minute or two of the agent connecting.`,
        };
    }
    if (issues === 0) {
        return {
            status: 'healthy',
            headline: total === 1 ? 'The monitored target is healthy' : `All ${total} targets are healthy`,
            detail: unknown > 0
                ? `${plural(unknown, 'target')} ${unknown === 1 ? 'has' : 'have'} no recent data. The rest are responding with normal latency and no significant packet loss.`
                : 'Every path this agent tests is responding with normal latency and no significant packet loss.',
        };
    }
    return {
        status: critical > 0 ? 'critical' : 'degraded',
        headline: `${issues} of ${plural(total, 'target')} ${issues === 1 ? 'needs' : 'need'} attention`,
        detail: `${critical > 0 ? `${critical} critical` : ''}${critical > 0 && degraded > 0 ? ', ' : ''}${degraded > 0 ? `${degraded} degraded` : ''}${list}. Open a target to see when the problem started and where on the route it occurs.`,
    };
}

/** What each probe type does, in words a non-specialist can follow. */
export const PROBE_TYPES: Record<string, { name: string; what: string }> = {
    PING: { name: 'Ping', what: 'How long pings take to reach the target and return, and how many get no reply.' },
    MTR: { name: 'Traceroute', what: 'Every hop between the agent and the target. Use it to see where on the route latency or loss begins.' },
    TRAFFICSIM: { name: 'Simulated traffic', what: 'A steady stream of UDP packets, shaped like a voice call, measuring delay, jitter and loss.' },
    AGENT: { name: 'Agent-to-agent tests', what: 'Ping, traceroute and simulated traffic between two agents, measured in both directions.' },
    DNS: { name: 'DNS lookups', what: 'Whether a resolver answers a query, how fast, and what it returns.' },
    HTTP: { name: 'HTTP checks', what: 'Whether a URL responds, with which status, and how long each phase of the request takes.' },
    TLS: { name: 'TLS certificate checks', what: 'Whether the certificate is valid and how long until it expires.' },
    RPERF: { name: 'Throughput tests', what: 'How much data the path can carry between two agents.' },
    SPEEDTEST: { name: 'Speed tests', what: 'Download and upload speed to a public test server.' },
    SNMP: { name: 'SNMP polling', what: 'Values read from a network device over SNMP.' },
};

export const VOICE_QUALITY_WHAT = 'Estimated call quality over time on a 1 to 5 scale (MOS). 4.0 or more sounds clear; under 3.6 people start to notice.';

/** "Ping and traceroute from Office Agent, every 60 s" for a page subtitle. */
export function describeProbes(types: string[], source?: string, intervalSec?: number): string {
    // Listed in PROBE_TYPES order (ping first), whatever order the probes were created in.
    const order = Object.keys(PROBE_TYPES);
    const rank = (t: string) => (order.indexOf(t) === -1 ? order.length : order.indexOf(t));
    const names = [...new Set(types)].sort((a, b) => rank(a) - rank(b)).map(t => PROBE_TYPES[t]?.name ?? t).filter(Boolean);
    if (!names.length) return '';
    const lower = names.map((n, i) => (i === 0 ? n : n.charAt(0).toLowerCase() + n.slice(1)));
    const list = lower.length === 1 ? lower[0] : `${lower.slice(0, -1).join(', ')} and ${lower[lower.length - 1]}`;
    const every = intervalSec && intervalSec > 0
        ? `, every ${intervalSec >= 120 && intervalSec % 60 === 0 ? `${intervalSec / 60} min` : `${intervalSec} s`}`
        : '';
    return `${list}${source ? ` from ${source}` : ''}${every}`;
}

/** "the last 3 hours" / "24 Dec 08:00 to 24 Dec 11:00" for a verdict's context line. */
export function describeRange(range: [Date | string, Date | string] | null | undefined, now = Date.now()): string {
    if (!range || range.length !== 2) return '';
    const from = new Date(range[0]).getTime();
    const to = new Date(range[1]).getTime();
    if (!Number.isFinite(from) || !Number.isFinite(to) || to <= from) return '';
    const span = to - from;
    // "Ends now" allows for the page having been open a few minutes.
    if (Math.abs(now - to) < 10 * 60_000) {
        const mins = Math.round(span / 60_000);
        if (mins < 90) return `last ${mins} minutes`;
        const hours = Math.round(mins / 60);
        if (hours < 48) return `last ${hours} hours`;
        return `last ${Math.round(hours / 24)} days`;
    }
    const fmt = (t: number) => new Date(t).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
    return `${fmt(from)} to ${fmt(to)}`;
}
