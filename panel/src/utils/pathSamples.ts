// One direction of an agent-to-agent path, read from the latest result, and
// the two directions of a path another agent runs toward this one.

export type PathStatus = 'healthy' | 'warning' | 'critical' | 'unknown';

export interface PathSample {
    /** Share of packets that got through, 0-100. */
    successRate: number;
    /** Average round trip in milliseconds. */
    rtt: number;
    lastRun: string;
}

export interface ReversePathStats {
    isLoading?: boolean;
    /** The other agent's tests toward this one. */
    inbound?: PathSample | null;
    /** This agent's return-path tests toward the other agent. */
    outbound?: PathSample | null;
}

/** A simulated-traffic result as one sample; null when it carried no packets. */
export function trafficSample(payload: any, lastRun: string): PathSample | null {
    const total = Number(payload?.totalPackets) || 0;
    if (total <= 0) return null;
    const lost = Number(payload?.lostPackets) || 0;
    return { successRate: ((total - lost) / total) * 100, rtt: Number(payload?.averageRTT) || 0, lastRun };
}

/** A ping result as one sample; null when nothing was sent. avg_rtt is in nanoseconds. */
export function pingSample(payload: any, lastRun: string): PathSample | null {
    const sent = Number(payload?.packets_sent) || 0;
    if (sent <= 0) return null;
    return {
        successRate: ((Number(payload?.packets_recv) || 0) / sent) * 100,
        rtt: (Number(payload?.avg_rtt) || 0) / 1e6,
        lastRun,
    };
}

/** Same thresholds as the cards for this agent's own probes. */
export function sampleStatus(s: PathSample | null | undefined): PathStatus {
    if (!s) return 'unknown';
    if (s.successRate >= 95 && s.rtt < 100) return 'healthy';
    if (s.successRate >= 80 && s.rtt < 200) return 'warning';
    return 'critical';
}

const RANK: PathStatus[] = ['unknown', 'healthy', 'warning', 'critical'];

/** A path is only as good as its worse direction. */
export function reversePathStatus(st: ReversePathStats | undefined): PathStatus {
    const a = sampleStatus(st?.inbound), b = sampleStatus(st?.outbound);
    return RANK.indexOf(a) >= RANK.indexOf(b) ? a : b;
}

const pct = (s: PathSample) => (s.successRate === 100 ? '100' : s.successRate.toFixed(1));

/** Short form for a card line, e.g. "100% · 23 ms". */
export function sampleText(s: PathSample): string {
    return `${pct(s)}% · ${Math.round(s.rtt)} ms`;
}

/** The same figures spelled out, for a tooltip. */
export function sampleTitle(s: PathSample): string {
    return `${pct(s)}% of packets answered, ${Math.round(s.rtt)} ms average round trip`;
}

/** The newer of the two directions' timestamps. */
export function reverseLastRun(st: ReversePathStats | undefined): string | undefined {
    return [st?.inbound?.lastRun, st?.outbound?.lastRun].filter(Boolean).sort().pop() as string | undefined;
}
