import { describe, it, expect } from 'vitest';
import {
    describeProbes, describeRange, fmtMs, fmtPct, rateLatency, rateLoss, rateJitter, rateMos,
    summarisePath, summariseTargets,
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
