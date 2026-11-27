// Turns connectivity-matrix data into what the globe draws: agents placed by
// their GeoIP location, and one arc per agent pair carrying both directions.
//
// Destinations are deliberately NOT placed on the globe: most are anycast or
// CDN addresses (1.1.1.1, 8.8.8.8, SaaS edges) whose GeoIP location is
// wherever the registry lives, not where packets go. Their health is shown on
// the agent that probes them instead.

import type { AgentGeo, ConnectivityMatrix, ConnectivityMatrixEntry } from '@/types'
import { severityOf, type LinkStatus } from '@/utils/status'

export interface GlobeNode {
  id: number
  name: string
  geo: AgentGeo
  online: boolean
  /** Worst status across every link this agent originates */
  status: LinkStatus
  /** Outbound destination (non-agent) health */
  destTotal: number
  destIssues: number
  destStatus: LinkStatus
}

export interface GlobeLink {
  /** Stable id: "<lowId>-<highId>" */
  id: string
  a: number
  b: number
  /** a → b, measured by agent a */
  forward?: ConnectivityMatrixEntry
  /** b → a, measured by agent b */
  reverse?: ConnectivityMatrixEntry
  forwardStatus?: LinkStatus
  reverseStatus?: LinkStatus
  worst: LinkStatus
  /** Directions disagree and at least one has an issue */
  asymmetric: boolean
}

export interface GlobeModel {
  nodes: GlobeNode[]
  links: GlobeLink[]
  /** Agents the globe can't place (no NETINFO location yet) */
  unplaced: { id: number; name: string; online: boolean }[]
}

export function entryStatus(e: ConnectivityMatrixEntry): LinkStatus {
  if (e.worst_status) return e.worst_status
  let worst: LinkStatus | undefined
  for (const p of e.probe_status) worst = worstOf(worst, p.status)
  return worst ?? 'unknown'
}

function worstOf(a: LinkStatus | undefined, b: LinkStatus | undefined): LinkStatus {
  if (!a) return b ?? 'unknown'
  if (!b) return a
  return severityOf(b) > severityOf(a) ? b : a
}

function agentIdFromTarget(targetId: string): number | null {
  if (!targetId.startsWith('agent:')) return null
  const id = Number(targetId.slice(6))
  return Number.isFinite(id) ? id : null
}

export function buildGlobeModel(matrix: ConnectivityMatrix): GlobeModel {
  const placed = new Map<number, GlobeNode>()
  const unplaced: GlobeModel['unplaced'] = []

  for (const a of matrix.source_agents) {
    if (a.geo) {
      placed.set(a.id, {
        id: a.id,
        name: a.name,
        geo: a.geo,
        online: a.is_online,
        status: 'unknown',
        destTotal: 0,
        destIssues: 0,
        destStatus: 'unknown',
      })
    } else {
      unplaced.push({ id: a.id, name: a.name, online: a.is_online })
    }
  }

  const links = new Map<string, GlobeLink>()
  // Running worst statuses; undefined until the first sample so "healthy" isn't masked by the initial "unknown"
  const nodeWorst = new Map<number, LinkStatus>()
  const destWorst = new Map<number, LinkStatus>()

  for (const e of matrix.entries) {
    const status = entryStatus(e)
    const src = placed.get(e.source_agent_id)
    if (src) nodeWorst.set(src.id, worstOf(nodeWorst.get(src.id), status))

    const targetAgent = agentIdFromTarget(e.target_id)
    if (targetAgent === null) {
      if (src) {
        src.destTotal++
        if (severityOf(status) >= 2) src.destIssues++
        destWorst.set(src.id, worstOf(destWorst.get(src.id), status))
      }
      continue
    }

    // Agent ↔ agent: only drawable when both ends are placed
    if (targetAgent === e.source_agent_id) continue
    if (!placed.has(e.source_agent_id) || !placed.has(targetAgent)) continue

    const lo = Math.min(e.source_agent_id, targetAgent)
    const hi = Math.max(e.source_agent_id, targetAgent)
    const id = `${lo}-${hi}`
    let link = links.get(id)
    if (!link) {
      link = { id, a: lo, b: hi, worst: 'unknown', asymmetric: false }
      links.set(id, link)
    }
    if (e.source_agent_id === lo) {
      link.forward = e
      link.forwardStatus = status
    } else {
      link.reverse = e
      link.reverseStatus = status
    }
  }

  for (const node of placed.values()) {
    node.status = nodeWorst.get(node.id) ?? 'unknown'
    node.destStatus = destWorst.get(node.id) ?? 'unknown'
  }

  for (const link of links.values()) {
    link.worst = worstOf(link.forwardStatus, link.reverseStatus)
    link.asymmetric = !!(link.forwardStatus && link.reverseStatus
      && severityOf(link.forwardStatus) !== severityOf(link.reverseStatus)
      && (severityOf(link.forwardStatus) >= 2 || severityOf(link.reverseStatus) >= 2))
  }

  const sortedLinks = [...links.values()].sort((x, y) => {
    const d = severityOf(y.worst) - severityOf(x.worst)
    if (d !== 0) return d
    return x.id.localeCompare(y.id)
  })

  return { nodes: [...placed.values()], links: sortedLinks, unplaced }
}
