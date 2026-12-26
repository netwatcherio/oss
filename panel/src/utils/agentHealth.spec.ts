import { describe, expect, it } from 'vitest';
import type { ConnectivityMatrix, ConnectivityMatrixEntry } from '@/types';
import { describeTargetHealth, entryStatus, targetHealthByAgent } from './agentHealth';

const entry = (agent: number, target: string, worst?: string, probes: string[] = []) => ({
    source_agent_id: agent, source_agent_name: `a${agent}`, target_id: target, target_name: target, target_type: 'destination',
    worst_status: worst, probe_status: probes.map(s => ({ type: 'PING', status: s, avg_latency: 1, packet_loss: 0, last_updated: '' })),
} as ConnectivityMatrixEntry);
const matrix = (entries: ConnectivityMatrixEntry[]) => ({ entries } as ConnectivityMatrix);

describe('entryStatus', () => {
    it('prefers the controller verdict, else the worst probe', () => {
        expect(entryStatus(entry(1, 'x', 'degraded', ['critical']))).toBe('degraded');
        expect(entryStatus(entry(1, 'x', undefined, ['healthy', 'critical']))).toBe('critical');
        expect(entryStatus(entry(1, 'x'))).toBe('unknown');
    });
});

describe('targetHealthByAgent', () => {
    it('counts per agent and names problems worst first', () => {
        const h = targetHealthByAgent(matrix([
            entry(1, '1.1.1.1', 'healthy'), entry(1, '8.8.8.8', 'degraded'), entry(1, '9.9.9.9', 'critical'),
            entry(2, '1.1.1.1', 'healthy'),
        ]));
        expect(h[1]).toMatchObject({ total: 3, healthy: 1, degraded: 1, critical: 1, status: 'critical', issues: ['9.9.9.9', '8.8.8.8'] });
        expect(h[2]).toMatchObject({ total: 1, healthy: 1, status: 'healthy', issues: [] });
        expect(h[3]).toBeUndefined();
    });
    it('a measured target outranks one with no data', () => {
        expect(targetHealthByAgent(matrix([entry(1, 'a', 'unknown'), entry(1, 'b', 'healthy')]))[1]!.status).toBe('healthy');
        expect(targetHealthByAgent(matrix([entry(1, 'a', 'unknown')]))[1]!.status).toBe('unknown');
    });
    it('handles a missing matrix', () => {
        expect(targetHealthByAgent(null)).toEqual({});
    });
});

describe('describeTargetHealth', () => {
    const of = (...statuses: string[]) => targetHealthByAgent(matrix(statuses.map((s, i) => entry(1, `t${i}`, s))))[1];
    it.each([
        [['healthy', 'healthy', 'healthy'], 'All 3 targets healthy'],
        [['healthy'], '1 target, healthy'],
        [['healthy', 'critical'], '1 of 2 targets needs attention: t1'],
        [['critical', 'degraded', 'degraded', 'degraded'], '4 of 4 targets need attention: t0, t1 and 2 more'],
        [['unknown', 'unknown'], '2 targets, no results in the last 15 minutes'],
        [['healthy', 'unknown', 'blocked'], '1 of 3 targets healthy (1 blocking pings, 1 without recent data)'],
    ])('%j → %s', (statuses, want) => expect(describeTargetHealth(of(...statuses))).toBe(want));
    it('no targets', () => expect(describeTargetHealth(undefined)).toBe('No targets monitored yet'));
});
