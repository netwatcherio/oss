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
    expect(describeCondition('packet_loss', 'gt', 2)).toBe('Packet Loss > 2%')
    expect(describeCondition('path_silent', 'gt', 10)).toBe('Path Stopped Reporting > 10 min')
    expect(describeCondition('mos', 'lt', 3.6)).toBe('Call Quality (MOS, 1-5) < 3.6')
  })
  it('names an event without a made-up comparison', () => {
    expect(describeCondition('route_change', 'gt', 0)).toBe('Route Change')
  })
  it('falls back to the raw metric name', () => {
    expect(describeCondition('something_new', 'gte', 3)).toBe('something_new ≥ 3')
  })
})
