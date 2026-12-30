import { describe, expect, it } from 'vitest'
import { alertOutcome, alertOutcomeLabel, axisTicks, formatDuration, incidentHeadline, incidentWhen, kindLabel, splitIssues, timelineSegments } from './incidents'
import type { VoiceQualityIssue } from './types'

const base: VoiceQualityIssue = {
  id: 'x',
  severity: 'warning',
  title: 't',
  category: 'loss_episode',
  affected_path: 'forward',
  target_agent_name: 'A → B',
  suspected_cause: '',
  evidence: [],
  time_pattern: 'unknown',
  mos_degradation: 0,
  mos_before: 0,
  mos_after: 0,
  recommendations: [],
}

const FROM = '2026-01-01T00:00:00Z'
const TO = '2026-01-02T00:00:00Z'

describe('splitIssues', () => {
  it('separates incidents from window-wide findings', () => {
    const incident = { ...base, episodes: [{ kind: 'loss_episode', start: FROM, end: TO, severity: 'warning' as const }] }
    const out = splitIssues([incident, base])
    expect(out.incidents).toEqual([incident])
    expect(out.findings).toEqual([base])
  })
  it('handles a missing list', () => {
    expect(splitIssues(undefined)).toEqual({ incidents: [], findings: [] })
  })
})

describe('timelineSegments', () => {
  it('places an episode by its share of the window', () => {
    const issue = { ...base, episodes: [{ kind: 'loss_episode', start: '2026-01-01T06:00:00Z', end: '2026-01-01T12:00:00Z', severity: 'critical' as const }] }
    const seg = timelineSegments(issue, FROM, TO)[0]!
    expect(seg.leftPct).toBeCloseTo(25)
    expect(seg.widthPct).toBeCloseTo(25)
    expect(seg.severity).toBe('critical')
    expect(seg.title).toContain('Packet loss')
    expect(seg.title).toContain('(6h)')
  })
  it('keeps a very short episode visible and inside the track', () => {
    const issue = { ...base, episodes: [{ kind: 'outage', start: '2026-01-01T23:59:00Z', end: TO, severity: 'critical' as const, ongoing: true }] }
    const seg = timelineSegments(issue, FROM, TO)[0]!
    expect(seg.widthPct).toBeGreaterThanOrEqual(0.8)
    expect(seg.leftPct + seg.widthPct).toBeLessThanOrEqual(100.0001)
    expect(seg.ongoing).toBe(true)
  })
  it('clips to the window and drops episodes outside it', () => {
    const issue = {
      ...base,
      episodes: [
        { kind: 'outage', start: '2025-12-31T18:00:00Z', end: '2026-01-01T06:00:00Z', severity: 'warning' as const },
        { kind: 'outage', start: '2026-01-03T00:00:00Z', end: '2026-01-03T01:00:00Z', severity: 'warning' as const },
      ],
    }
    const segs = timelineSegments(issue, FROM, TO)
    expect(segs).toHaveLength(1)
    expect(segs[0]!.leftPct).toBe(0)
    expect(segs[0]!.widthPct).toBeCloseTo(25)
  })
  it('returns nothing without a usable window', () => {
    const issue = { ...base, episodes: [{ kind: 'outage', start: FROM, end: TO, severity: 'warning' as const }] }
    expect(timelineSegments(issue, undefined, TO)).toEqual([])
    expect(timelineSegments(issue, TO, FROM)).toEqual([])
  })
})

describe('labels', () => {
  it('formats durations', () => {
    expect(formatDuration(30_000)).toBe('under a minute')
    expect(formatDuration(45 * 60_000)).toBe('45 min')
    expect(formatDuration(5 * 3_600_000)).toBe('5h')
    expect(formatDuration(5 * 3_600_000 + 10 * 60_000)).toBe('5h 10m')
    expect(formatDuration(51 * 3_600_000)).toBe('2d 3h')
  })
  it('names incident kinds', () => {
    expect(kindLabel('outage')).toBe('No results')
    expect(kindLabel('something_else')).toBe('something else')
  })
  it('says when an incident happened', () => {
    const one = { ...base, episodes: [{ kind: 'loss_episode', start: '2026-01-01T06:00:00Z', end: '2026-01-01T07:00:00Z', severity: 'warning' as const }] }
    expect(incidentWhen(one)).toBe('Jan 1, 06:00 to Jan 1, 07:00 UTC')
    const many = { ...base, episodes: [...one.episodes, { kind: 'loss_episode', start: '2026-01-01T09:00:00Z', end: '2026-01-01T09:30:00Z', severity: 'warning' as const }] }
    expect(incidentWhen(many)).toBe('2 times between Jan 1, 06:00 and Jan 1, 09:30 UTC')
    const now = { ...base, ongoing: true, episodes: [{ kind: 'outage', start: '2026-01-01T20:00:00Z', end: TO, severity: 'critical' as const, ongoing: true }] }
    expect(incidentWhen(now)).toBe('Since Jan 1, 20:00 UTC, still going')
    expect(incidentWhen(base)).toBe('')
  })
  it('spreads axis ticks across the window', () => {
    const ticks = axisTicks(FROM, TO, 3)
    expect(ticks.map((t) => t.leftPct)).toEqual([0, 50, 100])
    expect(ticks[1]!.label).toBe('Jan 1, 12:00')
    expect(axisTicks(undefined, TO)).toEqual([])
  })
})

describe('alerts for incidents', () => {
  const alerted = { ...base, alert_ids: [4] }
  const twice = { ...base, alert_ids: [4, 9] }
  const noRule = { ...base, alert_gap: 'no_rule' }
  const quietRule = { ...base, alert_gap: 'rule_did_not_fire', ongoing: true }

  it('says whether anyone was told', () => {
    expect(alertOutcome(alerted)).toBe('alerted')
    expect(alertOutcomeLabel(alerted)).toBe('Alert raised')
    expect(alertOutcomeLabel(twice)).toBe('2 alerts raised')
    expect(alertOutcomeLabel(noRule)).toBe('No alert: no rule covers this')
    expect(alertOutcomeLabel(quietRule)).toBe('No alert: the rule did not fire')
  })

  it('stays silent when the report does not say', () => {
    expect(alertOutcome(base)).toBe('unknown')
    expect(alertOutcomeLabel(base)).toBe('')
  })

  it('sums the incidents up in a sentence', () => {
    expect(incidentHeadline([])).toBe('')
    expect(incidentHeadline([alerted])).toBe('1 incident. Each one raised an alert.')
    expect(incidentHeadline([noRule])).toBe('1 incident. It raised no alert.')
    expect(incidentHeadline([noRule, quietRule])).toBe('2 incidents, 1 happening now. None of them raised an alert.')
    expect(incidentHeadline([alerted, noRule, quietRule])).toBe('3 incidents, 1 happening now. 2 raised no alert.')
    // An older controller sends no alert information: say nothing about it.
    expect(incidentHeadline([base, { ...base, ongoing: true }])).toBe('2 incidents, 1 happening now.')
  })
})
