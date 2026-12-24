import { describe, expect, it, vi } from 'vitest';
import type { Probe, ProbeData } from '@/types';
import { useServiceData } from './useServiceData';

const probe = (id: number, type: string) => ({ id, type } as Probe);
const row = (id: number, type: string, at: string) => ({ probe_id: id, agent_id: 1, type, created_at: at, payload: {} } as ProbeData);
const range = [new Date(0), new Date(1)] as const;

describe('useServiceData', () => {
  it('loads only DNS, HTTP and TLS probes', async () => {
    const fetch = vi.fn(async (p: Probe) => [row(p.id, p.type, 'a')]);
    const { state, load } = useServiceData(fetch);
    await load([probe(1, 'PING'), probe(2, 'DNS'), probe(3, 'TLS')], ...range);
    expect(state.entries.map(e => e.probe.id)).toEqual([2, 3]);
    expect(fetch).toHaveBeenCalledTimes(2);
  });

  it('marks a failed fetch without losing the others', async () => {
    vi.spyOn(console, 'warn').mockImplementation(() => {});
    const { state, load } = useServiceData(async p => { if (p.id === 1) throw new Error('x'); return []; });
    await load([probe(1, 'DNS'), probe(2, 'HTTP')], ...range);
    expect(state.entries.map(e => e.failed)).toEqual([true, false]);
    expect(state.loading).toBe(false);
  });

  it('ignores a slow answer for an older range', async () => {
    let release!: (r: ProbeData[]) => void;
    const answers = [new Promise<ProbeData[]>(r => { release = r; }), Promise.resolve([row(1, 'DNS', 'new')])];
    const { state, load } = useServiceData(() => answers.shift()!);
    const first = load([probe(1, 'DNS')], ...range);
    await load([probe(1, 'DNS')], ...range);
    release([row(1, 'DNS', 'old')]);
    await first;
    expect(state.entries[0]!.rows.map(r => r.created_at)).toEqual(['new']);
  });

  it('adds live rows once', async () => {
    const { state, load, addLive } = useServiceData(async () => []);
    await load([probe(1, 'DNS')], ...range);
    addLive(row(1, 'DNS', 'a'));
    addLive(row(1, 'DNS', 'a'));
    addLive(row(9, 'DNS', 'b'));
    expect(state.entries[0]!.rows).toHaveLength(1);
  });
});
