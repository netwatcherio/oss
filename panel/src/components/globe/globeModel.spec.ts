import { describe, expect, it } from 'vitest'
import type { ConnectivityMatrix, ConnectivityMatrixEntry } from '@/types'
import { buildGlobeModel } from './globeModel'

function entry(src: number, target: string, status: ConnectivityMatrixEntry['worst_status']): ConnectivityMatrixEntry {
  return {
    source_agent_id: src,
    source_agent_name: `a${src}`,
    target_id: target,
    target_name: target,
    target_type: target.startsWith('agent:') ? 'agent' : 'destination',
    probe_status: [{ type: 'PING', status: status!, avg_latency: 10, packet_loss: 0, last_updated: '' }],
    worst_status: status,
  }
}

const matrix: ConnectivityMatrix = {
  source_agents: [
    { id: 1, name: 'nyc', is_online: true, geo: { lat: 40.7, lon: -74 } },
    { id: 2, name: 'lon', is_online: true, geo: { lat: 51.5, lon: -0.1 } },
    { id: 3, name: 'nowhere', is_online: false },
  ],
  target_labels: [],
  entries: [
    entry(1, 'agent:2', 'healthy'),
    entry(2, 'agent:1', 'critical'),
    entry(1, 'agent:3', 'degraded'), // unplaced target: no arc
    entry(1, '8.8.8.8', 'healthy'),
    entry(1, '1.1.1.1', 'degraded'),
    entry(2, '8.8.8.8', 'healthy'),
  ],
  generated_at: '',
  workspace_id: 1,
}

describe('buildGlobeModel', () => {
  const model = buildGlobeModel(matrix)

  it('places only agents with coordinates', () => {
    expect(model.nodes.map(n => n.id).sort()).toEqual([1, 2])
    expect(model.unplaced).toEqual([{ id: 3, name: 'nowhere', online: false }])
  })

  it('merges both directions of an agent pair into one asymmetric arc', () => {
    expect(model.links).toHaveLength(1)
    const link = model.links[0]!
    expect(link.id).toBe('1-2')
    expect(link.forwardStatus).toBe('healthy')
    expect(link.reverseStatus).toBe('critical')
    expect(link.worst).toBe('critical')
    expect(link.asymmetric).toBe(true)
  })

  it('summarises destination health on the probing agent', () => {
    const nyc = model.nodes.find(n => n.id === 1)!
    expect(nyc.destTotal).toBe(2)
    expect(nyc.destIssues).toBe(1)
    expect(nyc.destStatus).toBe('degraded')
    const lon = model.nodes.find(n => n.id === 2)!
    expect(lon.destStatus).toBe('healthy')
    expect(lon.status).toBe('critical')
  })
})
