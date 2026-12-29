import { describe, expect, it } from 'vitest'
import type { ProbeRouteInfo } from '../types'
import { buildLane, describeChange, groupLanes, shortNetwork, slowestStep, summarise } from './routeModel'

const agent = { agent_id: 1, agent_name: 'site-a' }

function hop(n: number, latency: number, loss = 0, extra: Record<string, unknown> = {}) {
  return { ip: `10.0.0.${n}`, is_agent: false, is_final_hop: false, hop: n, latency, loss, ...extra }
}

function route(over: Partial<ProbeRouteInfo>): ProbeRouteInfo {
  return { probe_id: 7, target: 'hub', has_route_change: false, ...over }
}

describe('buildLane', () => {
  it('puts routers that did not answer back in their places', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 5), hop(4, 9), { ...hop(5, 12), is_final_hop: true }],
      hop_count: 5, reached: true, avg_end_hop_latency: 12,
    }))
    expect(lane.hops.map(h => h.n)).toEqual([1, 2, 3, 4, 5])
    expect(lane.hops[2]!.silent).toBe(true)
    expect(lane.hops[4]!.final).toBe(true)
    expect(lane.status).toBe('ok')
  })

  it('reads loss that later hops do not show as a router ignoring probes', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 5, 30), hop(3, 9), hop(4, 12)],
      hop_count: 4, reached: true, avg_end_hop_latency: 12, avg_end_hop_loss: 0,
    }))
    expect(lane.hops[1]!.lossCarried).toBe(false)
    expect(lane.hops[1]!.tone).toBe('muted')
    expect(lane.status).toBe('ok')
  })

  it('names the hop where loss that reaches the destination first shows', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 5), hop(3, 9, 12), hop(4, 12, 12)],
      hop_count: 4, reached: true, avg_end_hop_latency: 12, avg_end_hop_loss: 12,
    }))
    expect(lane.status).toBe('loss')
    expect(lane.tone).toBe('bad')
    expect(lane.note).toContain('hop 3')
  })

  it('finds the hop that adds the delay on a slow route', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 6), hop(3, 170), hop(4, 176)],
      hop_count: 4, reached: true, avg_end_hop_latency: 176,
    }))
    expect(lane.status).toBe('slow')
    expect(slowestStep(lane)!.n).toBe(3)
    expect(lane.hops[2]!.tone).toBe('bad')
    // Hops after the slow one are not blamed for the delay they inherit.
    expect(lane.hops[3]!.tone).toBe('ok')
  })

  it('treats a trace that ran to the hop limit as no answer, not as loss', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 5), hop(3, 9)],
      hop_count: 30, reached: false, avg_end_hop_loss: 100,
    }))
    expect(lane.reached).toBe(false)
    expect(lane.status).toBe('no_answer')
    expect(lane.lastReplyHop).toBe(3)
    expect(lane.endLoss).toBeNull()
    expect(lane.hops.every(h => !h.final)).toBe(true)
  })

  it('works from an older controller that sends no positions or reach flag', () => {
    const lane = buildLane(agent, route({
      latest_hops: ['10.0.0.1', '10.0.0.3', '10.0.0.4'],
      latest_hops_detail: [
        { ip: '10.0.0.1', is_agent: false, is_final_hop: false },
        { ip: '10.0.0.3', is_agent: false, is_final_hop: false },
        { ip: '10.0.0.4', is_agent: false, is_final_hop: true },
      ],
      intermediate_hops: [
        { ip: '10.0.0.1', hop_index: 0, latency: 1, loss: 0 },
        { ip: '10.0.0.3', hop_index: 2, latency: 8, loss: 0 },
      ],
      avg_end_hop_latency: 11, avg_end_hop_loss: 0,
    }))
    expect(lane.reached).toBe(true)
    expect(lane.hops.map(h => [h.n, h.silent])).toEqual([[1, false], [2, true], [3, false], [4, false]])
    expect(lane.hops[2]!.latency).toBe(8)
    expect(lane.hops[3]!.latency).toBe(11)

    const dead = buildLane(agent, route({ latest_hops: ['10.0.0.1'], avg_end_hop_loss: 100 }))
    expect(dead.status).toBe('no_answer')
  })

  it('lists the networks crossed without repeats', () => {
    const lane = buildLane(agent, route({
      latest_hops_detail: [hop(1, 1), hop(2, 5, 0, { asn: 64501, asn_org: 'NORTHLINE-AS' }), hop(3, 9, 0, { asn: 64501, asn_org: 'NORTHLINE-AS' }), hop(4, 12, 0, { asn: 64510, asn_org: 'Meridian Transit Inc.' })],
      hop_count: 4, reached: true, avg_end_hop_latency: 12,
    }))
    expect(lane.networks).toEqual(['NORTHLINE', 'Meridian Transit'])
  })
})

describe('grouping and summary', () => {
  const lanes = [
    buildLane({ agent_id: 1, agent_name: 'a' }, route({ probe_id: 1, target: 'hub', latest_hops_detail: [hop(1, 1), hop(2, 20)], hop_count: 2, reached: true, avg_end_hop_latency: 20 })),
    buildLane({ agent_id: 2, agent_name: 'b' }, route({ probe_id: 2, target: 'hub', latest_hops_detail: [hop(1, 1), hop(2, 30, 8)], hop_count: 2, reached: true, avg_end_hop_latency: 30, avg_end_hop_loss: 8 })),
    buildLane({ agent_id: 1, agent_name: 'a' }, route({ probe_id: 3, target: 'dns', latest_hops_detail: [hop(1, 1)], hop_count: 30, reached: false, avg_end_hop_loss: 100 })),
  ]

  it('groups by destination with the worst route first and problem groups on top', () => {
    const groups = groupLanes(lanes, 'target')
    expect(groups.map(g => g.title)).toEqual(['hub', 'dns'])
    expect(groups[0]!.lanes[0]!.agentName).toBe('b')
    expect(groups[0]!.problems).toBe(1)
    expect(groups[1]!.noAnswer).toBe(1)
  })

  it('groups by agent', () => {
    const groups = groupLanes(lanes, 'agent')
    expect(groups.map(g => [g.title, g.lanes.length])).toEqual([['b', 1], ['a', 2]])
  })

  it('says what was found in one sentence', () => {
    expect(summarise(lanes).sentence).toBe('3 routes from 2 agents to 2 destinations. 1 is losing packets and 1 got no answer from the destination.')
    expect(summarise([lanes[0]!]).sentence).toBe('1 route from 1 agent to 1 destination. All of them arrive without loss.')
    expect(summarise([]).sentence).toBe('No traceroute results in this period.')
  })
})

describe('wording', () => {
  it('tells load balancing from a settled change', () => {
    expect(describeChange(100)).toContain('Settled')
    expect(describeChange(14)).toContain('load balancing')
  })
  it('shortens network names', () => {
    expect(shortNetwork('CUMULUS-CLOUD-02')).toBe('CUMULUS-CLOUD')
    expect(shortNetwork('Coastal Cable Inc.')).toBe('Coastal Cable')
    expect(shortNetwork(undefined, 64500)).toBe('AS64500')
  })
})
