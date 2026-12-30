// Pure helpers for the workspace health view: how agents spread across the
// grades, and how a long list of detected issues folds into a few rows.

import type { AgentHealthSummary, DetectedIncident, SharedFault } from './types'

export type Band = 'good' | 'fair' | 'poor' | 'critical' | 'offline' | 'nodata'

export const BAND_LABEL: Record<Band, string> = {
  good: 'Good or better',
  fair: 'Fair',
  poor: 'Poor',
  critical: 'Critical',
  offline: 'Not reporting',
  nodata: 'No results yet',
}

export const BAND_ORDER: Band[] = ['critical', 'poor', 'fair', 'good', 'nodata', 'offline']

export function bandOf(agent: AgentHealthSummary): Band {
  if (!agent.is_online) return 'offline'
  switch (agent.health.grade) {
    case 'excellent':
    case 'good':
      return 'good'
    case 'fair':
      return 'fair'
    case 'poor':
      return 'poor'
    case 'critical':
      return 'critical'
    default:
      return 'nodata'
  }
}

export interface BandCount { band: Band; label: string; count: number; pct: number }

export function distribution(agents: AgentHealthSummary[]): BandCount[] {
  const counts = new Map<Band, number>()
  for (const a of agents) counts.set(bandOf(a), (counts.get(bandOf(a)) || 0) + 1)
  const total = agents.length || 1
  return BAND_ORDER
    .map(band => ({ band, label: BAND_LABEL[band], count: counts.get(band) || 0, pct: ((counts.get(band) || 0) / total) * 100 }))
    .filter(b => b.count > 0)
}

/** Reporting agents worst first, then those with nothing measured, then those not reporting. */
export function rankAgents(agents: AgentHealthSummary[]): AgentHealthSummary[] {
  const tier = (a: AgentHealthSummary) => (bandOf(a) === 'offline' ? 2 : bandOf(a) === 'nodata' ? 1 : 0)
  return [...agents].sort((a, b) =>
    tier(a) - tier(b)
    || a.health.overall_health - b.health.overall_health
    || a.agent_name.localeCompare(b.agent_name))
}

export interface IssueRow {
  key: string
  severity: 'critical' | 'warning' | 'info'
  title: string
  cause: string
  /** How many agents are affected, and out of how many when that is known */
  affected: number
  outOf?: number
  agents: string[]
  targets: string[]
  evidence: string[]
  steps: string[]
}

const SEVERITY_RANK: Record<string, number> = { critical: 0, warning: 1, info: 2 }

function severityOf(s: string): IssueRow['severity'] {
  return s === 'critical' || s === 'warning' ? s : 'info'
}

function unique(list: string[]): string[] {
  return [...new Set(list.filter(Boolean))]
}

const PROBE_NAME: Record<string, string> = {
  PING: 'Ping',
  MTR: 'Traceroute',
  TRAFFICSIM: 'Traffic test',
}

/**
 * Fold the controller's incidents into rows worth reading. Shared faults come
 * first, each absorbing the incident that describes the same target; agents
 * that are not reporting become one row; an agent's "health degraded" notice
 * is dropped because the agent list below already shows its score.
 */
export function foldIssues(incidentList?: DetectedIncident[] | null, faultList?: SharedFault[] | null): IssueRow[] {
  // The API sends null, not [], for a list with nothing in it.
  const incidents = incidentList ?? []
  const faults = faultList ?? []
  const rows: IssueRow[] = []
  const used = new Set<string>()

  // One far end is one fault, however many probe types and whichever
  // direction it fails in.
  const byTarget = new Map<string, SharedFault[]>()
  for (const f of faults) byTarget.set(f.target, [...(byTarget.get(f.target) || []), f])
  for (const [target, group] of byTarget) {
    const inbound = group.filter(f => f.role === 'destination')
    const outbound = group.filter(f => f.role !== 'destination')
    const agents = unique(group.flatMap(f => f.agents ?? []))
    const total = Math.max(...group.map(f => f.total))
    const types = unique(group.map(f => PROBE_NAME[f.probe_type] || f.probe_type)).join(' and ')
    // The incident for the same far end, and any raised for its own paths.
    const matches = incidents.filter(i => !used.has(i.id) && (
      (i.scope === 'infrastructure' && (i.affected_targets?.includes(target) || i.title.endsWith(` ${target}`)))
      || (outbound.length > 0 && /^agent_(paths|target)_/.test(i.id) && i.affected_agents?.length === 1 && i.affected_agents[0] === target)))
    matches.forEach(i => used.add(i.id))
    const match = matches.find(i => i.scope === 'infrastructure') ?? matches[0]

    let title = `${target} is failing for most agents`
    let cause = `${types} from ${agents.length} of ${total} agents gets little or nothing through. With this many agents affected the fault is at ${target} or just in front of it, so it is not counted against each agent.`
    if (inbound.length && outbound.length) {
      title = `${target} is failing in both directions`
      cause = `${types} gets little or nothing through between ${target} and ${agents.length} of ${total} agents, whichever end tests. The fault is at ${target} or its own connection, so it is not counted against each agent.`
    } else if (outbound.length) {
      title = `${target} cannot reach most of what it tests`
      cause = `${types} from ${target} to ${agents.length} of ${total} agents gets little or nothing through. The fault is at ${target} or its own connection.`
    }
    rows.push({
      key: `fault-${target}`,
      severity: 'critical',
      title,
      cause,
      affected: agents.length,
      outOf: total,
      agents,
      targets: [target],
      evidence: match?.evidence || [],
      steps: match?.recommendations || [],
    })
  }

  const offline = incidents.filter(i => !used.has(i.id) && / is offline$/.test(i.title))
  if (offline.length) {
    offline.forEach(i => used.add(i.id))
    const agents = unique(offline.flatMap(i => i.affected_agents || []))
    rows.push({
      key: 'offline',
      severity: 'warning',
      title: agents.length === 1 ? `${agents[0]} is not reporting` : `${agents.length} agents are not reporting`,
      cause: 'Nothing has arrived from them recently. The host may be off, cut off from the network, or the agent service may have stopped.',
      affected: agents.length,
      agents,
      targets: [],
      evidence: [],
      steps: ['Check that the host is powered on and online', 'Check that the agent service is running'],
    })
  }

  for (const i of incidents) {
    if (used.has(i.id)) continue
    // The agent list carries each agent's score and reason already.
    if (/ health degraded \(grade: /.test(i.title)) continue
    rows.push({
      key: i.id,
      severity: severityOf(i.severity),
      title: i.title,
      cause: i.suggested_cause,
      affected: i.affected_agents?.length || 0,
      agents: i.affected_agents || [],
      targets: i.affected_targets || [],
      evidence: i.evidence || [],
      steps: i.recommendations || [],
    })
  }

  return rows.sort((a, b) =>
    (SEVERITY_RANK[a.severity] ?? 3) - (SEVERITY_RANK[b.severity] ?? 3) || b.affected - a.affected)
}
