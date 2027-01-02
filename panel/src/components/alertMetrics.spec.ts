import { describe, expect, it } from 'vitest'
import { ALERT_METRICS, ALERT_METRIC_GROUPS, alertMetric, describeCondition } from './alertMetrics'

describe('alert metric catalogue', () => {
  it('has one entry per metric and a group for each', () => {
    const values = ALERT_METRICS.map((m) => m.value)
    expect(new Set(values).size).toBe(values.length)
    const groups = new Set(ALERT_METRIC_GROUPS.map((g) => g.category))
    for (const m of ALERT_METRICS) expect(groups.has(m.category)).toBe(true)
  })

  it('explains every metric and gives it a usable starting comparison', () => {
    for (const m of ALERT_METRICS) {
      expect(m.hint.length, m.value).toBeGreaterThan(30)
      expect(m.threshold, m.value).toBeGreaterThanOrEqual(0)
      // An event has nothing to compare: it is saved as "> 0".
      if (m.event) expect([m.operator, m.threshold], m.value).toEqual(['gt', 0])
    }
  })

  it('starts "lower is worse" metrics with a below comparison', () => {
    for (const v of ['mos', 'health_score', 'tls_expiry_days']) expect(alertMetric(v)?.operator, v).toBe('lt')
  })

  it('offers the path-stopped-reporting rule', () => {
    const m = alertMetric('path_silent')
    expect(m).toMatchObject({ operator: 'gt', threshold: 10, unit: 'min', category: 'general' })
  })
})

describe('describeCondition', () => {
  it('reads a comparison with its unit', () => {
    expect(describeCondition('packet_loss', 'gt', 2)).toBe('Packet loss > 2%')
    expect(describeCondition('path_silent', 'gt', 10)).toBe('Path Stopped Reporting > 10 min')
    expect(describeCondition('mos', 'lt', 3.6)).toBe('Call Quality (MOS, 1-5) < 3.6')
  })
  it('names an event without a made-up comparison', () => {
    expect(describeCondition('route_change', 'gt', 0)).toBe('Route change')
  })
  it('falls back to the raw metric name', () => {
    expect(describeCondition('something_new', 'gte', 3)).toBe('something_new ≥ 3')
  })
})

import { describeCooldown, describeScope, metricScope } from './alertMetrics'

describe('rule scope', () => {
  const agents: Record<number, string> = { 7: 'Office' }
  const probes: Record<number, string> = { 12: 'PING to 192.0.2.1' }
  const agentName = (id: number) => agents[id]
  const probeName = (id: number) => probes[id]

  it('knows how far each metric can be narrowed', () => {
    expect(metricScope('packet_loss')).toBe('path')
    expect(metricScope('path_silent')).toBe('path')
    expect(metricScope('offline')).toBe('agent')
    expect(metricScope('cpu_usage')).toBe('agent')
    expect(metricScope('health_score')).toBe('workspace')
    // Every metric in the catalogue has a scope.
    for (const m of ALERT_METRICS) expect(['path', 'agent', 'workspace']).toContain(metricScope(m.value))
  })

  it('names what a rule covers', () => {
    expect(describeScope({ metric: 'packet_loss' }, agentName, probeName)).toBe('All probes')
    expect(describeScope({ metric: 'offline' }, agentName, probeName)).toBe('All agents')
    expect(describeScope({ metric: 'health_score' }, agentName, probeName)).toBe('Whole workspace')
    expect(describeScope({ metric: 'packet_loss', agent_id: 7 }, agentName, probeName)).toBe('Office')
    expect(describeScope({ metric: 'packet_loss', agent_id: 7, probe_id: 12 }, agentName, probeName)).toBe('PING to 192.0.2.1 on Office')
  })

  it('falls back to numbers for names it does not have', () => {
    expect(describeScope({ metric: 'packet_loss', probe_id: 99 }, agentName, probeName)).toBe('probe #99')
    expect(describeScope({ metric: 'offline', agent_id: 3 }, agentName, probeName)).toBe('agent #3')
  })

  it('ignores a scope the metric cannot use', () => {
    expect(describeScope({ metric: 'health_score', agent_id: 7 }, agentName, probeName)).toBe('Whole workspace')
    expect(describeScope({ metric: 'offline', agent_id: 7, probe_id: 12 }, agentName, probeName)).toBe('Office')
  })

  it('describes the time between alerts', () => {
    expect(describeCooldown(0)).toBe('Re-alerts immediately')
    expect(describeCooldown(5)).toBe('Re-alerts after 5 min')
    expect(describeCooldown(120)).toBe('Re-alerts after 2 h')
  })
})
