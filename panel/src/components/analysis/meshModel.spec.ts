import { describe, expect, it } from 'vitest'
import type { AgentMeshLink, WorkspaceHealthMesh } from './types'
import { agentRows, buildPairs, countMesh, faultIsElsewhere, faultNote, faultSentence, filterPairs, foldFaultPairs, linkBasis, linkFigures } from './meshModel'

function link(src: number, dst: number, score: number, over: Partial<AgentMeshLink> = {}): AgentMeshLink {
  const grade = score >= 90 ? 'excellent' : score >= 75 ? 'good' : score >= 55 ? 'fair' : score >= 35 ? 'poor' : 'critical'
  return {
    source_agent_id: src, source_agent_name: `a${src}`, target_agent_id: dst, target_agent_name: `a${dst}`,
    health: { latency_score: 0, packet_loss_score: 0, route_stability: 100, mos_score: 1, overall_health: score, grade },
    metrics: { avg_latency: 20, packet_loss: score < 35 ? 100 : 0, jitter_avg: 0, sample_count: 50 },
    probe_types: ['TRAFFICSIM'], base_source: 'TRAFFICSIM', mtr_penalty: 0, probe_metrics: [],
    ...over,
  }
}

function mesh(links: AgentMeshLink[], scores: Record<number, number>): WorkspaceHealthMesh {
  const ids = [...new Set(links.flatMap(l => [l.source_agent_id, l.target_agent_id]))]
  return {
    workspace_id: 1, generated_at: '', links,
    overall_health: { latency_score: 0, packet_loss_score: 0, route_stability: 100, mos_score: 1, overall_health: 80, grade: 'good' },
    nodes: [...ids, 99].map(id => ({
      agent_id: id, agent_name: `a${id}`, is_online: true,
      link_count: links.filter(l => l.source_agent_id === id || l.target_agent_id === id).length,
      health: { latency_score: 0, packet_loss_score: 0, route_stability: 100, mos_score: 1, overall_health: scores[id] ?? 0, grade: scores[id] == null ? 'unknown' : scores[id]! >= 75 ? 'good' : 'critical' },
    })),
  }
}

describe('buildPairs', () => {
  const pairs = buildPairs([link(1, 2, 95), link(2, 1, 20), link(3, 1, 90), link(2, 3, 88), link(3, 2, 80)])

  it('puts both directions of a pair in one row, worst pair first', () => {
    expect(pairs.map(p => p.key)).toEqual(['1-2', '2-3', '1-3'])
    expect(pairs[0]!.ab!.health.overall_health).toBe(95)
    expect(pairs[0]!.ba!.health.overall_health).toBe(20)
    expect(pairs[2]!.ab).toBeUndefined()
  })

  it('flags a pair whose directions disagree, and not one tested one way only', () => {
    expect(pairs.map(p => p.differ)).toEqual([true, false, false])
    expect(pairs.map(p => p.troubled)).toEqual([true, false, false])
  })

  it('filters by agent, by need and by name', () => {
    expect(filterPairs(pairs, { mode: 'all', agentId: 3, q: '' }).map(p => p.key)).toEqual(['2-3', '1-3'])
    expect(filterPairs(pairs, { mode: 'attention', agentId: null, q: '' }).map(p => p.key)).toEqual(['1-2'])
    expect(filterPairs(pairs, { mode: 'differ', agentId: 3, q: '' })).toEqual([])
    expect(filterPairs(pairs, { mode: 'all', agentId: null, q: 'A3' }).map(p => p.key)).toEqual(['2-3', '1-3'])
  })

  it('counts what the view reports', () => {
    const m = mesh([link(1, 2, 95), link(2, 1, 20)], { 1: 60, 2: 60 })
    expect(countMesh(m, buildPairs(m.links))).toEqual({ agents: 2, paths: 2, pairs: 1, troubled: 1, differ: 1 })
  })
})

describe('agentRows', () => {
  it('lists agents in the mesh worst first with their paths out and in', () => {
    const m = mesh([link(1, 2, 95), link(3, 2, 10), link(2, 1, 90)], { 1: 92, 2: 30, 3: 10 })
    const rows = agentRows(m)
    expect(rows.map(r => r.node.agent_name)).toEqual(['a3', 'a2', 'a1'])
    const a2 = rows[1]!
    expect(a2.out.map(l => l.target_agent_id)).toEqual([1])
    expect(a2.in.map(l => l.source_agent_id)).toEqual([3, 1])
  })

  it('puts an agent with nothing of its own to score last', () => {
    const m = mesh([link(1, 2, 10, { fault_at: 'destination' })], { 2: 10 })
    expect(agentRows(m).map(r => [r.node.agent_name, r.tone])).toEqual([['a2', 'critical'], ['a1', 'nodata']])
  })
})

describe('wording', () => {
  it('says which end a failure is charged to', () => {
    const l = link(1, 2, 0, { fault_at: 'destination' })
    expect(faultIsElsewhere(l, 1)).toBe(true)
    expect(faultIsElsewhere(l, 2)).toBe(false)
    expect(faultNote(l)).toBe("Counted against a2 only: its other paths fail too, while a1's other paths work.")
    expect(linkFigures(l)).toBe('nothing gets through')
  })

  it('says what the score rests on', () => {
    expect(linkBasis(link(1, 2, 90))).toBe('Scored from the traffic test.')
    expect(linkBasis(link(1, 2, 80, { probe_types: ['MTR', 'TRAFFICSIM'], mtr_penalty: 6.5 }))).toContain('takes off 6.5 points')
    expect(linkBasis(link(1, 2, 80, { base_source: 'PING', probe_types: ['MTR', 'PING'] }))).toBe('Scored from the ping, because no traffic test runs on this path. Traceroute adds nothing against it.')
    expect(linkFigures(link(1, 2, 90))).toBe('20.0 ms · 0% loss')
  })
})

describe('faults', () => {
  it('folds the pairs of one faulty agent into a single row', () => {
    const pairs = buildPairs([
      link(2, 1, 0, { fault_at: 'destination' }), link(3, 1, 0, { fault_at: 'destination' }),
      link(4, 5, 0, { fault_at: 'source' }), link(2, 3, 90),
    ])
    const rows = foldFaultPairs(pairs)
    expect(rows.map(r => r.kind === 'fold' ? `${r.agentName} x${r.count}` : r.pair.key)).toEqual(['a1 x2', '4-5', '2-3'])
  })

  it('says which direction fails', () => {
    const base = { agent_id: 1, agent_name: 'hub', failing: 16, total: 38 }
    expect(faultSentence({ ...base, in_failing: 16, in_total: 19, out_failing: 0, out_total: 19 })).toContain('16 of the 19 agents that test it cannot get through')
    expect(faultSentence({ ...base, in_failing: 0, in_total: 1, out_failing: 1, out_total: 1 })).toContain('to 1 of the 1 agent it tests')
    expect(faultSentence({ ...base, in_failing: 2, in_total: 2, out_failing: 2, out_total: 3 })).toContain('in both directions')
  })
})

describe('an offline agent in the mesh', () => {
  it('says the agent is offline instead of comparing its other paths', () => {
    const l = link(1, 2, 0, { fault_at: 'destination', outage: { kind: 'unanswered', since: '2026-01-10T11:00:00Z', minutes: 15 } })
    expect(faultNote(l)).toBe('Counted against a2 only: it is offline, and a1 is not at fault for that.')
    const f = { agent_id: 2, agent_name: 'a2', failing: 4, total: 4, in_failing: 2, in_total: 2, out_failing: 2, out_total: 2 }
    expect(faultSentence(f, true)).toBe('It is offline, so the 4 paths it shares have stopped working: nothing reaches it, and it is not testing outward.')
  })
})
