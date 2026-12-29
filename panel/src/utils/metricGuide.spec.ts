import { describe, it, expect } from 'vitest';
import {
    describeProbes, describeRange, fmtMs, fmtPct, rateLatency, rateLoss, rateJitter, rateMos,
    summarisePath, summariseTargets, summariseTests, findOutage, fmtSpan,
} from './metricGuide';

describe('ratings match the connectivity matrix thresholds', () => {
    it('latency: <100 healthy, 100–199 degraded, 200+ critical', () => {
        expect(rateLatency(99.9)).toBe('healthy');
        expect(rateLatency(100)).toBe('degraded');
        expect(rateLatency(200)).toBe('critical');
        expect(rateLatency(0)).toBe('unknown');
        expect(rateLatency(NaN)).toBe('unknown');
    });
    it('loss: <5 healthy, 5–25 degraded, >25 critical', () => {
        expect(rateLoss(0)).toBe('healthy');
        expect(rateLoss(4.9)).toBe('healthy');
        expect(rateLoss(5)).toBe('degraded');
        expect(rateLoss(25)).toBe('degraded');
        expect(rateLoss(25.1)).toBe('critical');
    });
    it('jitter and MOS', () => {
        expect(rateJitter(5)).toBe('healthy');
        expect(rateJitter(30)).toBe('degraded');
        expect(rateMos('excellent')).toBe('healthy');
        expect(rateMos('fair')).toBe('degraded');
        expect(rateMos('bad')).toBe('critical');
    });
});

describe('formatting', () => {
    it('keeps one decimal under 100 ms and none above', () => {
        expect(fmtMs(16.24)).toBe('16.2 ms');
        expect(fmtMs(134.9)).toBe('135 ms');
        expect(fmtMs(NaN)).toBe('–');
    });
    it('never rounds a little loss down to zero', () => {
        expect(fmtPct(0)).toBe('0%');
        expect(fmtPct(0.04)).toBe('<0.1%');
        expect(fmtPct(2.345)).toBe('2.3%');
    });
});

describe('summarisePath', () => {
    const base = { target: '1.1.1.1', samples: 100, avgLatencyMs: 16, p95LatencyMs: 20, lossPct: 0, jitterMs: 1 };

    it('healthy path says so and includes call quality', () => {
        const v = summarisePath(base);
        expect(v.status).toBe('healthy');
        expect(v.headline).toBe('1.1.1.1 is reachable and responding normally');
        expect(v.detail).toContain('16.0 ms on average');
        expect(v.detail).toContain('95% within 20.0 ms');
        expect(v.detail).toContain('No packets were lost');
        expect(v.mos?.score).toBeGreaterThan(4);
    });
    it('explains the threshold when latency is high', () => {
        const v = summarisePath({ ...base, avgLatencyMs: 150 });
        expect(v.status).toBe('degraded');
        expect(v.detail).toContain('under 100 ms is healthy');
    });
    it('loss drives critical', () => {
        const v = summarisePath({ ...base, lossPct: 40 });
        expect(v.status).toBe('critical');
        expect(v.headline).toContain('serious problems');
    });
    it('minor loss stays healthy but is mentioned', () => {
        const v = summarisePath({ ...base, lossPct: 1.5 });
        expect(v.status).toBe('healthy');
        expect(v.detail).toContain('1.5% of packets were lost');
    });
    it('total loss is reported as not responding', () => {
        expect(summarisePath({ ...base, lossPct: 100 }).headline).toBe('1.1.1.1 is not responding');
    });
    it('no samples is unknown, not healthy', () => {
        const v = summarisePath({ ...base, samples: 0 });
        expect(v.status).toBe('unknown');
        expect(v.mos).toBeUndefined();
    });
    it('high jitter is called out without changing the status', () => {
        const v = summarisePath({ ...base, jitterMs: 45 });
        expect(v.status).toBe('healthy');
        expect(v.detail).toContain('Jitter of 45.0 ms');
    });
});

describe('summariseTargets', () => {
    it('all healthy', () => {
        const v = summariseTargets({ total: 3, critical: 0, degraded: 0, unknown: 0 });
        expect(v.status).toBe('healthy');
        expect(v.headline).toBe('All 3 targets are healthy');
    });
    it('names the targets with problems', () => {
        const v = summariseTargets({ total: 5, critical: 1, degraded: 1, unknown: 0 }, ['8.8.8.8', 'Branch']);
        expect(v.status).toBe('critical');
        expect(v.headline).toBe('2 of 5 targets need attention');
        expect(v.detail).toContain('1 critical, 1 degraded: 8.8.8.8, Branch');
    });
    it('nothing configured and nothing reported yet are both unknown', () => {
        expect(summariseTargets({ total: 0, critical: 0, degraded: 0, unknown: 0 }).headline).toBe('Nothing is being monitored yet');
        expect(summariseTargets({ total: 2, critical: 0, degraded: 0, unknown: 2 }).headline).toBe('Waiting for the first results');
    });
});

describe('describeProbes / describeRange', () => {
    it('builds a readable subtitle', () => {
        expect(describeProbes(['MTR', 'PING', 'PING'], 'Office', 60)).toBe('Ping and traceroute from Office, every 60 s');
        expect(describeProbes(['DNS'], undefined, 300)).toBe('DNS lookups, every 5 min');
        expect(describeProbes([])).toBe('');
    });
    it('describes a range that ends now relatively', () => {
        const now = Date.UTC(2026, 11, 24, 12);
        expect(describeRange([new Date(now - 3 * 3600_000), new Date(now)], now)).toBe('last 3 hours');
        expect(describeRange([new Date(now - 30 * 60_000), new Date(now)], now)).toBe('last 30 minutes');
        expect(describeRange([new Date(now - 7 * 86400_000), new Date(now)], now)).toBe('last 7 days');
        expect(describeRange(null)).toBe('');
    });
});

describe('summarisePath with measured call quality', () => {
    it('uses the agent score instead of estimating', () => {
        const v = summarisePath({ target: 'x', samples: 10, avgLatencyMs: 20, lossPct: 0, jitterMs: 2, mosScore: 3.2 });
        expect(v.mos?.score).toBe(3.2);
        expect(v.detail).toContain('Call quality is');
        expect(v.detail).not.toContain('Estimated');
    });
});

describe('findOutage', () => {
    const T0 = Date.UTC(2026, 0, 10, 12, 0, 0);
    const min = 60_000;
    // One result a minute from T0 for `n` minutes, with the given loss.
    const run = (n: number, lossPct = 0, startMin = 0) =>
        Array.from({ length: n }, (_, i) => ({ t: T0 + (startMin + i) * min, lossPct }));
    const to = T0 + 90 * min;

    it('finds nothing wrong with a fully covered period', () => {
        expect(findOutage(run(90), T0, to, to + min)).toBeNull();
    });

    it('notices results that stopped arriving', () => {
        // The agent reported cleanly for 40 minutes, then went offline.
        const o = findOutage(run(40), T0, to, to + min)!;
        expect(o.kind).toBe('silent');
        expect(o.sinceMs).toBe(T0 + 40 * min);
        expect(o.durationMs).toBe(50 * min);
    });

    it('notices a far end that stopped answering', () => {
        const o = findOutage([...run(60), ...run(30, 100, 60)], T0, to, to)!;
        expect(o.kind).toBe('unanswered');
        expect(o.sinceMs).toBe(T0 + 60 * min);
        expect(o.durationMs).toBe(30 * min);
    });

    it('does not call one late or lost result an outage', () => {
        expect(findOutage(run(88), T0, to, to)).toBeNull();
        expect(findOutage([...run(89), ...run(1, 100, 89)], T0, to, to)).toBeNull();
    });

    it('measures a live period up to now, not to its future end', () => {
        expect(findOutage(run(60), T0, T0 + 600 * min, T0 + 61 * min)).toBeNull();
    });

    it('leaves a period with no answers at all to the plain verdict', () => {
        expect(findOutage(run(90, 100), T0, to, to)).toBeNull();
    });

    it('adds up earlier gaps that recovered', () => {
        const o = findOutage([...run(20), ...run(20, 0, 40), ...run(20, 100, 60)], T0, T0 + 80 * min, T0 + 80 * min)!;
        expect(o.kind).toBe('unanswered');
        expect(o.missingMs).toBe(20 * min);
    });
});

describe('summarisePath with an outage', () => {
    const base = { target: 'Branch office', source: 'Data centre', samples: 40, avgLatencyMs: 17.5, lossPct: 0 };
    const sinceMs = new Date(2026, 0, 10, 11, 5).getTime();

    it('does not call a path healthy when its agent stopped reporting', () => {
        const v = summarisePath({ ...base, outage: { kind: 'silent', sinceMs, durationMs: 47 * 60_000, missingMs: 0 } });
        expect(v.status).toBe('critical');
        expect(v.headline).toMatch(/^No results from Data centre since /);
        expect(v.detail).toContain('stopped reporting on this path 47 minutes before the end of this period');
        expect(v.detail).toContain('Before that: replies took 17.5 ms on average');
    });

    it('says when the far end stopped answering', () => {
        const v = summarisePath({ ...base, outage: { kind: 'unanswered', sinceMs, durationMs: 20 * 60_000, missingMs: 0 } });
        expect(v.status).toBe('critical');
        expect(v.headline).toMatch(/^Branch office stopped responding at /);
        expect(v.detail).toContain('Every packet sent in the last 20 minutes of this period went unanswered');
    });

    it('formats spans', () => {
        expect(fmtSpan(60_000)).toBe('1 minute');
        expect(fmtSpan(5 * 3600_000)).toBe('5 hours');
    });
});

describe('summariseTests', () => {
    const good = { target: 'Branch office', samples: 60, avgLatencyMs: 14.5, lossPct: 0 };

    it('leads with ping when ping is the worse test', () => {
        const v = summariseTests({ ...good, lossPct: 30 }, { ...good, mosScore: 4.4 });
        expect(v.status).toBe('critical');
        expect(v.detail).toContain('This is from ping. Simulated traffic on the same path is healthy: 14.5 ms average, no loss.');
        // Call quality is the measured one, from the traffic test.
        expect(v.mos?.score).toBe(4.4);
    });

    it('leads with simulated traffic when that is worse', () => {
        const v = summariseTests(good, { ...good, lossPct: 8 });
        expect(v.status).toBe('degraded');
        expect(v.detail).toContain('This is from simulated traffic. Ping on the same path is healthy');
    });

    it('says so when both agree', () => {
        const v = summariseTests(good, good);
        expect(v.status).toBe('healthy');
        expect(v.detail).toContain('Simulated traffic on the same path agrees: 14.5 ms average, no loss.');
    });

    it('is the plain verdict with one test', () => {
        expect(summariseTests(null, good)).toEqual(summarisePath(good));
        expect(summariseTests(good, null)).toEqual(summarisePath(good));
    });
});
