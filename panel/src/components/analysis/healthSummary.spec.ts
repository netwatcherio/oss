import { describe, expect, it } from 'vitest'
import type { AgentHealthSummary, DetectedIncident, SharedFault } from './types'
import { bandOf, distribution, foldIssues, rankAgents } from './healthSummary'

function agent(name: string, score: number, grade: any, online = true): AgentHealthSummary {
  return {
    agent_id: name.length, agent_name: name, is_online: online, probe_count: 1, worst_probes: [],
    health: { latency_score: 0, packet_loss_score: 0, route_stability: 100, mos_score: 1, overall_health: score, grade },
  }
}

function incident(over: Partial<DetectedIncident>): DetectedIncident {
  return { id: 'i', title: '', severity: 'warning', scope: 'agent-specific', suggested_cause: '', affected_agents: [], affected_targets: [], evidence: [], recommendations: [], ...over }
}

describe('agents by health', () => {
  const agents = [agent('a', 95, 'excellent'), agent('bb', 80, 'good'), agent('ccc', 20, 'critical'), agent('dddd', 0, 'critical', false), agent('eeeee', 0, 'unknown')]

  it('counts an agent that is not reporting apart from a critical one', () => {
    expect(bandOf(agents[2]!)).toBe('critical')
    expect(bandOf(agents[3]!)).toBe('offline')
    expect(distribution(agents).map(b => [b.band, b.count])).toEqual([['critical', 1], ['good', 2], ['nodata', 1], ['offline', 1]])
  })

  it('ranks reporting agents worst first, then unmeasured, then not reporting', () => {
    expect(rankAgents(agents).map(a => a.agent_name)).toEqual(['ccc', 'bb', 'a', 'eeeee', 'dddd'])
  })
})

describe('foldIssues', () => {
  it('reads a workspace with no faults or incidents, which the API sends as null', () => {
    expect(foldIssues(null, null)).toEqual([])
    expect(foldIssues([incident({ id: 'x', title: 'Degradation from a to b' })], null)).toHaveLength(1)
  })

  it('turns one failing destination into one row and absorbs its incident', () => {
    const faults: SharedFault[] = [
      { target: 'hub', probe_type: 'TRAFFICSIM', role: 'destination', failing: 3, total: 4, agents: ['a', 'b', 'c'] },
      { target: 'hub', probe_type: 'MTR', role: 'destination', failing: 2, total: 3, agents: ['a', 'b'] },
    ]
    const rows = foldIssues([
      incident({ id: 's', title: 'Shared degradation to hub', scope: 'infrastructure', severity: 'critical', evidence: ['seen'], recommendations: ['check'] }),
    ], faults)
    expect(rows).toHaveLength(1)
    expect(rows[0]!.title).toBe('hub is failing for most agents')
    expect([rows[0]!.affected, rows[0]!.outOf]).toEqual([3, 4])
    expect(rows[0]!.cause).toContain('Traffic test and Traceroute')
    expect(rows[0]!.evidence).toEqual(['seen'])
    expect(rows[0]!.steps).toEqual(['check'])
  })

  it('shows a far end that fails both ways as one row, with the incidents about it', () => {
    const faults: SharedFault[] = [
      { target: 'shop', probe_type: 'TRAFFICSIM', role: 'destination', failing: 3, total: 3, agents: ['a', 'b', 'c'] },
      { target: 'shop', probe_type: 'TRAFFICSIM', role: 'source', failing: 3, total: 3, agents: ['a', 'b', 'c'] },
    ]
    const rows = foldIssues([
      incident({ id: 'shared_target_agent_8', title: 'Shared degradation to shop', scope: 'infrastructure', severity: 'critical', affected_targets: ['shop'], evidence: ['seen'] }),
      incident({ id: 'agent_paths_shop', title: 'Degradation from shop to 3 destinations', severity: 'critical', affected_agents: ['shop'] }),
      incident({ id: 'agent_target_a_dns', title: 'Degradation from a to dns', severity: 'warning', affected_agents: ['a'] }),
    ], faults)
    expect(rows.map(r => r.title)).toEqual(['shop is failing in both directions', 'Degradation from a to dns'])
    expect(rows[0]!.evidence).toEqual(['seen'])
    expect([rows[0]!.affected, rows[0]!.outOf]).toEqual([3, 3])
  })

  it('folds offline agents into one row and drops per-agent grade notices', () => {
    const rows = foldIssues([
      incident({ id: '1', title: 'x is offline', severity: 'critical', affected_agents: ['x'] }),
      incident({ id: '2', title: 'y is offline', severity: 'critical', affected_agents: ['y'] }),
      incident({ id: '3', title: 'z health degraded (grade: critical)', severity: 'critical', affected_agents: ['z'] }),
      incident({ id: '4', title: 'Degradation from z to hub', severity: 'critical', affected_agents: ['z'], suggested_cause: 'local' }),
    ])
    expect(rows.map(r => r.title)).toEqual(['Degradation from z to hub', '2 agents are not reporting'])
    expect(rows[1]!.agents).toEqual(['x', 'y'])
  })
})
