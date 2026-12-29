// Pure helpers for the health mesh view: the paths agents test toward each
// other, folded into pairs so both directions sit side by side, and into one
// row per agent so it is clear which end a failure belongs to.

import type { AgentMeshLink, AgentMeshNode, MeshFault, WorkspaceHealthMesh } from './types'

export type Tone = 'good' | 'fair' | 'poor' | 'critical' | 'nodata'

/** Under this score a path needs attention. */
export const TROUBLED = 55
/** Two directions this far apart are worth pointing out. */
export const DIFFER_BY = 25

export function toneOf(grade: string | undefined): Tone {
  switch (grade) {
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

export function linkKey(l: AgentMeshLink): string {
  return `${l.source_agent_id}-${l.target_agent_id}`
}

export function pairKeyOf(l: AgentMeshLink): string {
  const [lo, hi] = [l.source_agent_id, l.target_agent_id].sort((x, y) => x - y)
  return `${lo}-${hi}`
}

export interface MeshPair {
  key: string
  a: { id: number; name: string }
  b: { id: number; name: string }
  /** a to b, and b to a. Either can be missing when only one end tests the other. */
  ab?: AgentMeshLink
  ba?: AgentMeshLink
  worst: number
  troubled: boolean
  /** Both directions are tested and they disagree. */
  differ: boolean
  /** The agent a failure on this pair belongs to, when that is known. */
  faultAgent?: string
  faultAgentId?: number
}

export function faultAgentOf(l: AgentMeshLink | undefined): string | undefined {
  if (!l?.fault_at) return undefined
  return l.fault_at === 'source' ? l.source_agent_name : l.target_agent_name
}

function faultAgentIdOf(l: AgentMeshLink | undefined): number | undefined {
  if (!l?.fault_at) return undefined
  return l.fault_at === 'source' ? l.source_agent_id : l.target_agent_id
}

/** One row per pair of agents, worst first. */
export function buildPairs(links: AgentMeshLink[]): MeshPair[] {
  const pairs = new Map<string, MeshPair>()
  for (const l of links) {
    const key = pairKeyOf(l)
    const forward = l.source_agent_id < l.target_agent_id
    let p = pairs.get(key)
    if (!p) {
      p = {
        key,
        a: forward ? { id: l.source_agent_id, name: l.source_agent_name } : { id: l.target_agent_id, name: l.target_agent_name },
        b: forward ? { id: l.target_agent_id, name: l.target_agent_name } : { id: l.source_agent_id, name: l.source_agent_name },
        worst: 100, troubled: false, differ: false,
      }
      pairs.set(key, p)
    }
    if (forward) p.ab = l
    else p.ba = l
  }
  for (const p of pairs.values()) {
    const scores = [p.ab, p.ba].filter(Boolean).map(l => l!.health.overall_health)
    p.worst = Math.min(...scores)
    p.troubled = p.worst < TROUBLED
    if (p.ab && p.ba) {
      const [x, y] = [p.ab.health.overall_health, p.ba.health.overall_health]
      p.differ = Math.abs(x - y) >= DIFFER_BY || (x < TROUBLED) !== (y < TROUBLED)
    }
    p.faultAgent = faultAgentOf(p.ab) || faultAgentOf(p.ba)
    p.faultAgentId = faultAgentIdOf(p.ab) ?? faultAgentIdOf(p.ba)
  }
  return [...pairs.values()].sort((x, y) => x.worst - y.worst || x.a.name.localeCompare(y.a.name) || x.b.name.localeCompare(y.b.name))
}

export interface AgentRow {
  node: AgentMeshNode
  tone: Tone
  /** Paths this agent tests, and paths that test it, each worst first. */
  out: AgentMeshLink[]
  in: AgentMeshLink[]
}

/** Agents that take part in the mesh, worst first; unscored ones last. */
export function agentRows(mesh: WorkspaceHealthMesh | null): AgentRow[] {
  if (!mesh) return []
  const byScore = (x: AgentMeshLink, y: AgentMeshLink) => x.health.overall_health - y.health.overall_health
  const rows: AgentRow[] = []
  for (const node of mesh.nodes) {
    const out = mesh.links.filter(l => l.source_agent_id === node.agent_id).sort(byScore)
    const inbound = mesh.links.filter(l => l.target_agent_id === node.agent_id).sort(byScore)
    if (!out.length && !inbound.length) continue
    rows.push({ node, tone: toneOf(node.health.grade), out, in: inbound })
  }
  const tier = (r: AgentRow) => (r.tone === 'nodata' ? 1 : 0)
  return rows.sort((x, y) => tier(x) - tier(y) || x.node.health.overall_health - y.node.health.overall_health || x.node.agent_name.localeCompare(y.node.agent_name))
}

/** True when the path fails because of the end that is not `agentId`. */
export function faultIsElsewhere(l: AgentMeshLink, agentId: number): boolean {
  if (!l.fault_at) return false
  const atFault = l.fault_at === 'source' ? l.source_agent_id : l.target_agent_id
  return atFault !== agentId
}

export type PairFilter = 'all' | 'attention' | 'differ'

export function filterPairs(pairs: MeshPair[], opts: { mode: PairFilter; agentId: number | null; q: string }): MeshPair[] {
  const q = opts.q.trim().toLowerCase()
  return pairs.filter(p => {
    if (opts.agentId != null && p.a.id !== opts.agentId && p.b.id !== opts.agentId) return false
    if (opts.mode === 'attention' && !p.troubled) return false
    if (opts.mode === 'differ' && !p.differ) return false
    if (q && !p.a.name.toLowerCase().includes(q) && !p.b.name.toLowerCase().includes(q)) return false
    return true
  })
}

export function probeLabel(type: string): string {
  switch (type) {
    case 'TRAFFICSIM': return 'Traffic test'
    case 'PING': return 'Ping'
    case 'MTR': return 'Traceroute'
    default: return type
  }
}

export function fmtMs(v: number): string {
  if (!(v > 0)) return '—'
  return v >= 100 ? `${Math.round(v)} ms` : `${v.toFixed(1)} ms`
}

export function fmtLoss(v: number): string {
  if (!(v > 0)) return '0%'
  if (v >= 99.95) return '100%'
  return v < 1 ? `${v.toFixed(2)}%` : `${v.toFixed(1)}%`
}

/** The two figures shown beside a direction's score. */
export function linkFigures(l: AgentMeshLink): string {
  if (l.metrics.packet_loss >= 99.95) return 'nothing gets through'
  return `${fmtMs(l.metrics.avg_latency)} · ${fmtLoss(l.metrics.packet_loss)} loss`
}

/** Which measurement the score rests on, and what traceroute added. */
export function linkBasis(l: AgentMeshLink): string {
  const others = l.probe_types.filter(t => t !== l.base_source)
  let s = `Scored from the ${probeLabel(l.base_source).toLowerCase()}`
  if (l.base_source === 'PING') s += ', because no traffic test runs on this path'
  if (l.base_source === 'MTR') s += ', the only test on this path'
  s += '.'
  if (l.mtr_penalty > 0) {
    s += ` Traceroute shows loss or jitter along the way, which takes off ${l.mtr_penalty.toFixed(1)} points.`
  } else if (l.base_source !== 'MTR' && others.includes('MTR')) {
    s += ' Traceroute adds nothing against it.'
  }
  return s
}

/** Why a failing path is charged to one end. */
export function faultNote(l: AgentMeshLink): string {
  const who = faultAgentOf(l)
  if (!who) return ''
  const other = l.fault_at === 'source' ? l.target_agent_name : l.source_agent_name
  // An outage charged to one end means that end is offline.
  if (l.outage) return `Counted against ${who} only: it is offline, and ${other} is not at fault for that.`
  return `Counted against ${who} only: its other paths fail too, while ${other}'s other paths work.`
}

export interface MeshCounts { agents: number; paths: number; pairs: number; troubled: number; differ: number }

export function countMesh(mesh: WorkspaceHealthMesh | null, pairs: MeshPair[]): MeshCounts {
  return {
    agents: (mesh?.nodes ?? []).filter(n => n.link_count > 0).length,
    paths: mesh?.links.length ?? 0,
    pairs: pairs.length,
    troubled: pairs.filter(p => p.troubled).length,
    differ: pairs.filter(p => p.differ).length,
  }
}

export type PairRow =
  | { kind: 'pair'; key: string; pair: MeshPair }
  | { kind: 'fold'; key: string; agentId: number; agentName: string; count: number }

/**
 * The pair list with each faulty agent's pairs folded into one row, placed
 * where the first of them would have been. A fault that touches one pair
 * only is left as it is.
 */
export function foldFaultPairs(pairs: MeshPair[]): PairRow[] {
  const perAgent = new Map<number, number>()
  for (const p of pairs) if (p.faultAgentId != null) perAgent.set(p.faultAgentId, (perAgent.get(p.faultAgentId) || 0) + 1)
  const done = new Set<number>()
  const rows: PairRow[] = []
  for (const p of pairs) {
    const id = p.faultAgentId
    if (id == null || (perAgent.get(id) || 0) < 2) {
      rows.push({ kind: 'pair', key: p.key, pair: p })
    } else if (!done.has(id)) {
      done.add(id)
      rows.push({ kind: 'fold', key: `fold-${id}`, agentId: id, agentName: p.faultAgent!, count: perAgent.get(id)! })
    }
  }
  return rows
}

/** What is failing at an agent, in the direction it fails. */
export function faultSentence(f: MeshFault, offline = false): string {
  if (offline) {
    const n = f.failing
    return `It is offline, so the ${n === 1 ? 'one path' : `${n} paths`} it shares ${n === 1 ? 'has' : 'have'} stopped working: nothing reaches it, and it is not testing outward.`
  }
  const inF = f.in_failing ?? 0
  const outF = f.out_failing ?? 0
  const agents = (n: number | undefined) => `${n} ${n === 1 ? 'agent' : 'agents'}`
  if (inF && !outF) {
    return `${inF} of the ${agents(f.in_total)} that test it cannot get through, while they reach their other peers. Its own tests outward are not affected.`
  }
  if (outF && !inF) {
    return `It cannot get through to ${outF} of the ${agents(f.out_total)} it tests, while other agents reach them.`
  }
  return `${f.failing} of the ${f.total} paths it shares are failing, in both directions, while the agents at the other end reach their other peers.`
}
