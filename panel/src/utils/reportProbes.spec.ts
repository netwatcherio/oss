import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Agent } from '@/types';

const list = vi.fn();
vi.mock('@/services/apiService', () => ({ ProbeService: { list: (...a: unknown[]) => list(...a) } }));

import { loadReportProbes } from './reportProbes';

const agents = [
    { id: 1, name: 'Office' },
    { id: 2, name: 'Datacentre' },
] as Agent[];

describe('loadReportProbes', () => {
    beforeEach(() => list.mockReset());

    it('lists the probes of every agent, naming each by its agent and target', async () => {
        list.mockImplementation(async (_ws: number, agentId: number) => agentId === 1
            ? [{ id: 10, type: 'PING', targets: [{ target: 'example.test' }] }]
            : [{ id: 20, type: 'AGENT', targets: [{ target: '', agent_id: 1 }] }, { id: 21, type: 'NETINFO', targets: [] }]);

        expect(await loadReportProbes(5, agents)).toEqual([
            { id: 10, name: 'Office probe 10', type: 'PING', target: 'example.test', agentId: 1 },
            { id: 20, name: 'Datacentre probe 20', type: 'AGENT', target: 'Office', agentId: 2 },
            { id: 21, name: 'Datacentre probe 21', type: 'NETINFO', target: 'N/A', agentId: 2 },
        ]);
        expect(list).toHaveBeenCalledWith(5, 1);
        expect(list).toHaveBeenCalledWith(5, 2);
    });

    it('leaves out an agent whose probes cannot be read', async () => {
        list.mockImplementation(async (_ws: number, agentId: number) => {
            if (agentId === 1) throw new Error('forbidden');
            return [{ id: 20, type: 'PING', targets: [{ target: 'example.test' }] }];
        });

        const probes = await loadReportProbes(5, agents);
        expect(probes.map(p => p.id)).toEqual([20]);
    });
});
