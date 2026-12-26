// @vitest-environment jsdom
import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import HealthExplain from './HealthExplain.vue';
import type { HealthVector } from './types';

const health = (over: Partial<HealthVector> = {}): HealthVector => ({
    latency_score: 97, packet_loss_score: 25, route_stability: 100, mos_score: 3.5, overall_health: 45, grade: 'poor',
    confidence: 1, limited_by: 'packet_loss',
    summary: 'Held down by packet loss (10.0%); the other measurements are better than this score suggests.',
    factors: [
        { key: 'packet_loss', label: 'Packet loss', score: 25, weight: 0.41, impact: 46.2, detail: '10.00% of packets lost' },
        { key: 'latency', label: 'Latency and jitter', score: 97, weight: 0.35, impact: 1.1, detail: '20.0 ms average, 2.0 ms jitter' },
        { key: 'reachability', label: 'Reachability', score: 100, weight: 0, impact: 0, detail: '0 of 20 traceroutes arrived. Ping or traffic tests get through, so this does not count against the score' },
    ],
    ...over,
});

describe('HealthExplain', () => {
    it('says why, lists each factor with its cost, and marks the limiting one', () => {
        const w = mount(HealthExplain, { props: { health: health() } });
        expect(w.text()).toContain('Held down by packet loss');
        const rows = w.findAll('.he-factor');
        expect(rows).toHaveLength(3);
        expect(rows[0]!.text()).toContain('limits the score');
        expect(rows[0]!.text()).toContain('−46 pts');
        expect(rows[0]!.text()).toContain('41% of the score');
        expect(rows[1]!.text()).not.toContain('limits the score');
        // A dead-end traceroute the target merely ignores costs nothing.
        expect(rows[2]!.text()).toContain('no cost');
        expect(rows[2]!.text()).not.toContain('% of the score');
    });
    it('flags a provisional score', () => {
        expect(mount(HealthExplain, { props: { health: health({ confidence: 0.2 }) } }).text()).toContain('Few samples so far');
        expect(mount(HealthExplain, { props: { health: health() } }).text()).not.toContain('Few samples so far');
    });
});
