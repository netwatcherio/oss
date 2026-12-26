// @vitest-environment jsdom
import { describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import type { TrafficSimResult } from '@/types';

vi.mock('apexcharts', () => ({
    default: class { render() { return Promise.resolve(); } destroy() {} updateOptions() {} updateSeries() {} zoomX() {} },
}));

vi.mock('@/services/themeService', () => ({
    themeService: { getTheme: () => 'light', onThemeChange: () => () => {}, subscribe: () => () => {} },
}));

import TrafficSimGraph from './TrafficSimGraph.vue';
import MosGraph from './MosGraph.vue';
import MetricTile from './ui/MetricTile.vue';

const row = (i: number, over: Partial<TrafficSimResult> = {}) => ({
    averageRTT: 20, minRTT: 15, maxRTT: 30, p95RTT: 28, jitterAvg: 2, lostPackets: 0, totalPackets: 1000,
    outOfSequence: 0, duplicates: 0, mos: 4.3, reportTime: new Date(Date.UTC(2026, 0, 1, 0, i)).toISOString(), ...over,
} as TrafficSimResult);

const tilesOf = (w: ReturnType<typeof mount>) =>
    Object.fromEntries(w.findAllComponents(MetricTile).map(t => [t.props('label'), t.text()]));

describe('TrafficSimGraph tiles', () => {
    it('labels each number and counts loss over all packets', () => {
        const w = mount(TrafficSimGraph as any, { props: { trafficResults: [row(0), row(1, { lostPackets: 100, outOfSequence: 4 }), row(2), row(3)] } });
        const t = tilesOf(w);
        expect(Object.keys(t)).toHaveLength(6);
        expect(t['Packet loss']).toContain('2.5%');
        expect(t['Packet loss']).toContain('100 of 4,000 packets lost');
        expect(t['Average delay']).toContain('20');
        expect(w.text()).toContain('95% of test cycles were faster');
    });
    it('flags numbers outside the healthy range and shows nothing without data', () => {
        const bad = mount(TrafficSimGraph as any, { props: { trafficResults: [row(0, { averageRTT: 250, lostPackets: 400 })] } });
        expect(bad.findAll('.nw-metric--critical').length).toBeGreaterThanOrEqual(2);
        expect(mount(TrafficSimGraph as any, { props: { trafficResults: [] } }).findAll('[data-testid="metric-tile"]')).toHaveLength(0);
    });
});

describe('MosGraph tiles', () => {
    it('shows latest, average, lowest and time with clear calls', () => {
        const w = mount(MosGraph as any, { props: { trafficSimResults: [row(0), row(1, { mos: 2.4 }), row(2), row(3)] } });
        const t = tilesOf(w);
        expect(t['Latest']).toContain('4.30');
        expect(t['Lowest']).toContain('2.40');
        expect(t['Time with clear calls']).toContain('75.0%');
        expect(w.find('.nw-metric--critical').exists()).toBe(true);
    });
});
