// View model for the route analysis page: turns the controller's per-agent
// route list into lanes that can be drawn, grouped and summarised.

import type {
  AgentRouteInfo,
  ProbeRouteInfo,
  RouteIncident,
  SharedAsnInfo,
  SharedHopInfo,
  WorkspaceRouteAnalysis,
} from '../types'

export type Tone = 'ok' | 'warn' | 'bad' | 'muted'
export type LaneStatus = 'loss' | 'slow' | 'no_answer' | 'unstable' | 'changed' | 'ok'

export interface LaneHop {
  /** Position in the trace, from 1 */
  n: number
  ip: string
  label: string
  silent: boolean
  final: boolean
  latency: number | null
  loss: number | null
  /** Latency added since the slowest hop before this one */
  added: number | null
  /** Loss here that later hops do not show is the router ignoring probes, not packets dropped */
  lossCarried: boolean
  tone: Tone
  isAgent: boolean
  agentId?: number
  asn?: number
  network?: string
  /** Other agents whose routes cross this address */
  sharedWith: string[]
}

export interface Lane {
  key: string
  agentId: number
  agentName: string
  probeId: number
  target: string
  targetAgentId?: number
  hops: LaneHop[]
  /** Length of the trace, silent hops included */
  hopCount: number
  reached: boolean
  lastReplyHop: number
  endLatency: number | null
  endLoss: number | null
  stability: number | null
  changed: boolean
  changedAt?: string
  traceCount: number
  /** Networks crossed, in order, without repeats */
  networks: string[]
  status: LaneStatus
  tone: Tone
  /** One sentence saying what is notable about this route */
  note: string
  route: ProbeRouteInfo
}

export interface LaneGroup {
  key: string
  title: string
  subtitle: string
  lanes: Lane[]
  problems: number
  noAnswer: number
  medianLatency: number | null
  maxLatency: number
  maxHops: number
}

// Thresholds match the rest of the panel: under 50 ms is fine, over 150 ms is poor.
export const SLOW_MS = 150
export const WARN_MS = 50
// A single hop adding this much is where the delay comes from.
const ADDED_WARN_MS = 40
const ADDED_BAD_MS = 100
const UNSTABLE_PCT = 70

const STATUS_RANK: Record<LaneStatus, number> = {
  loss: 5,
  slow: 4,
  no_answer: 3,
  unstable: 2,
  changed: 2,
  ok: 0,
}

function num(v: unknown): number | null {
  return typeof v === 'number' && Number.isFinite(v) ? v : null
}

/** Trim the legal clutter from a network name so several fit on one line. */
export function shortNetwork(org: string | undefined, asn?: number): string {
  if (!org) return asn ? `AS${asn}` : ''
  const cleaned = org
    .replace(/[,.]?\s+(inc|llc|ltd|corp|corporation|communications|co|gmbh|s\.a\.|limited)\.?$/i, '')
    .replace(/-AS(-?\d+)?$|-\d+$/i, '')
    .trim()
  return cleaned.length > 22 ? `${cleaned.slice(0, 21)}…` : cleaned
}

export function buildLane(
  agent: Pick<AgentRouteInfo, 'agent_id' | 'agent_name'>,
  route: ProbeRouteInfo,
  sharedBy: Record<string, string[]> = {},
): Lane {
  const details = route.latest_hops_detail?.length
    ? route.latest_hops_detail
    : (route.latest_hops || [])
        .filter(ip => ip && ip !== '*' && ip !== '???')
        .map(ip => ({ ip, is_agent: false, is_final_hop: false }) as NonNullable<ProbeRouteInfo['latest_hops_detail']>[number])
  const inter = route.intermediate_hops || []

  const endLatency = num(route.avg_end_hop_latency)
  const endLoss = num(route.avg_end_hop_loss)
  // Newer controllers say whether the trace arrived. Older ones report a
  // dead end as total loss with no latency.
  const reached = route.hop_count != null
    ? !!route.reached
    : !(endLatency == null && (endLoss ?? 0) >= 99.5)

  const answered: LaneHop[] = []
  let prevN = 0
  details.forEach((d, i) => {
    const m = inter[i]?.ip === d.ip ? inter[i] : inter.find(h => h.ip === d.ip)
    const isLastAnswered = i === details.length - 1
    const final = reached && isLastAnswered
    let n = d.hop ?? (m && !final ? m.hop_index + 1 : prevN + 1)
    if (n <= prevN) n = prevN + 1
    prevN = n
    const latency = num(d.latency) ?? (final ? endLatency : num(m?.latency))
    const loss = num(d.loss) ?? (final ? endLoss : num(m?.loss))
    answered.push({
      n,
      ip: d.ip,
      label: d.hostname || d.ip,
      silent: false,
      final,
      latency: final && endLatency != null ? endLatency : latency,
      loss: final && endLoss != null ? endLoss : loss,
      added: null,
      lossCarried: true,
      tone: 'ok',
      isAgent: !!d.is_agent,
      agentId: d.agent_id || undefined,
      asn: d.asn,
      network: shortNetwork(d.asn_org, d.asn) || undefined,
      sharedWith: (sharedBy[d.ip] || []).filter(name => name !== agent.agent_name),
    })
  })

  // Where the delay is added, and whether loss carries on to later hops.
  let slowestSoFar = 0
  answered.forEach((h, i) => {
    if (h.latency != null) {
      h.added = Math.max(0, h.latency - slowestSoFar)
      slowestSoFar = Math.max(slowestSoFar, h.latency)
    }
    if (h.loss != null && h.loss > 0) {
      const later = answered.slice(i + 1)
      h.lossCarried = later.length === 0
        ? true
        : later.some(l => (l.loss ?? 0) >= h.loss! * 0.5)
    }
    if (h.loss != null && h.loss > 0 && !h.lossCarried) h.tone = 'muted'
    else if ((h.loss ?? 0) > 3 || (h.added ?? 0) >= ADDED_BAD_MS) h.tone = 'bad'
    else if ((h.loss ?? 0) > 0 || (h.added ?? 0) >= ADDED_WARN_MS) h.tone = 'warn'
  })

  // Put the routers that did not answer back in their places.
  const hops: LaneHop[] = []
  let expected = 1
  for (const h of answered) {
    for (; expected < h.n; expected++) hops.push(silentHop(expected))
    hops.push(h)
    expected = h.n + 1
  }

  const lastReplyHop = answered.length ? answered[answered.length - 1]!.n : 0
  const hopCount = Math.max(route.hop_count ?? 0, lastReplyHop)
  const stability = num(route.route_stability_pct)

  const networks: string[] = []
  for (const h of answered) {
    if (h.network && networks[networks.length - 1] !== h.network) networks.push(h.network)
  }

  let status: LaneStatus = 'ok'
  if (!reached) status = 'no_answer'
  else if ((endLoss ?? 0) >= 1) status = 'loss'
  else if ((endLatency ?? 0) > SLOW_MS) status = 'slow'
  else if (route.has_route_change) status = 'changed'
  else if (stability != null && stability < UNSTABLE_PCT) status = 'unstable'

  const tone: Tone =
    status === 'loss' ? ((endLoss ?? 0) > 3 ? 'bad' : 'warn')
    : status === 'slow' ? 'bad'
    : status === 'no_answer' ? 'muted'
    : status === 'ok' ? 'ok'
    : 'warn'

  const lane: Lane = {
    key: `${agent.agent_id}-${route.probe_id}`,
    agentId: agent.agent_id,
    agentName: agent.agent_name,
    probeId: route.probe_id,
    target: route.target || 'Unknown destination',
    targetAgentId: route.target_agent_id || undefined,
    hops,
    hopCount,
    reached,
    lastReplyHop,
    endLatency: reached ? endLatency : null,
    endLoss: reached ? endLoss : null,
    stability,
    changed: !!route.has_route_change,
    changedAt: route.route_changed_at,
    traceCount: route.trace_count || 0,
    networks,
    status,
    tone,
    note: '',
    route,
  }
  lane.note = laneNote(lane)
  return lane
}

function silentHop(n: number): LaneHop {
  return {
    n, ip: '', label: 'No reply', silent: true, final: false, latency: null, loss: null,
    added: null, lossCarried: false, tone: 'muted', isAgent: false, sharedWith: [],
  }
}

/** The hop that adds the most delay, when one hop clearly stands out. */
export function slowestStep(lane: Lane): LaneHop | null {
  let worst: LaneHop | null = null
  for (const h of lane.hops) {
    if (h.added != null && h.added >= ADDED_WARN_MS && (!worst || h.added > worst.added!)) worst = h
  }
  return worst
}

function laneNote(lane: Lane): string {
  switch (lane.status) {
    case 'no_answer':
      return lane.lastReplyHop
        ? `The destination did not answer the trace. The last reply came from hop ${lane.lastReplyHop}. Many hosts ignore traceroute, so check ping before treating this as down.`
        : 'Nothing answered the trace.'
    case 'loss': {
      const first = lane.hops.find(h => !h.silent && h.lossCarried && (h.loss ?? 0) > 0)
      const where = first && !first.final ? ` Loss first shows at hop ${first.n} (${first.label}).` : ''
      return `${fmtPct(lane.endLoss)} of packets are lost on the way.${where}`
    }
    case 'slow': {
      const step = slowestStep(lane)
      return step
        ? `Slow: most of the delay is added at hop ${step.n} (${step.label}, +${Math.round(step.added!)} ms).`
        : 'Slow, with the delay spread along the path.'
    }
    case 'changed':
      return describeChange(lane.stability)
    case 'unstable':
      return `Only ${Math.round(lane.stability!)}% of traces took the same path. That is usually load balancing, not a fault.`
    default:
      return ''
  }
}

/** Say what kind of route change this is from how steady the new path has been. */
export function describeChange(stabilityPct: number | null | undefined): string {
  if (stabilityPct == null) return 'The path differs from the baseline.'
  if (stabilityPct >= 90) return 'Settled on a different path from the baseline.'
  if (stabilityPct < 50) return 'Keeps switching between paths. That is usually load balancing, not a fault.'
  return 'Mostly on a different path from the baseline, with some switching.'
}

export function fmtMs(v: number | null | undefined): string {
  if (v == null) return '—'
  return v < 10 ? `${v.toFixed(1)} ms` : `${Math.round(v)} ms`
}

export function fmtPct(v: number | null | undefined): string {
  if (v == null) return '—'
  if (v === 0) return '0%'
  return v < 10 ? `${v.toFixed(1)}%` : `${Math.round(v)}%`
}

export function buildLanes(analysis: WorkspaceRouteAnalysis): Lane[] {
  const sharedBy: Record<string, string[]> = {}
  for (const sh of analysis.shared_hops || []) sharedBy[sh.hop_ip] = sh.agent_names || []
  const lanes: Lane[] = []
  for (const agent of analysis.agents || []) {
    for (const route of agent.routes || []) lanes.push(buildLane(agent, route, sharedBy))
  }
  return lanes
}

function median(values: number[]): number | null {
  if (!values.length) return null
  const s = [...values].sort((a, b) => a - b)
  const mid = s.length >> 1
  return s.length % 2 ? s[mid]! : (s[mid - 1]! + s[mid]!) / 2
}

export function sortLanes(lanes: Lane[]): Lane[] {
  return [...lanes].sort((a, b) =>
    STATUS_RANK[b.status] - STATUS_RANK[a.status]
    || (b.endLoss ?? 0) - (a.endLoss ?? 0)
    || (b.endLatency ?? 0) - (a.endLatency ?? 0)
    || a.agentName.localeCompare(b.agentName))
}

export function groupLanes(
  lanes: Lane[],
  by: 'target' | 'agent',
  agents: AgentRouteInfo[] = [],
): LaneGroup[] {
  const agentById = new Map(agents.map(a => [a.agent_id, a]))
  const buckets = new Map<string, Lane[]>()
  for (const lane of lanes) {
    const key = by === 'target' ? `t:${lane.target}` : `a:${lane.agentId}`
    const list = buckets.get(key)
    if (list) list.push(lane)
    else buckets.set(key, [lane])
  }
  const groups: LaneGroup[] = []
  for (const [key, list] of buckets) {
    const sorted = sortLanes(list)
    const latencies = sorted.map(l => l.endLatency).filter((v): v is number => v != null)
    const first = sorted[0]!
    let subtitle: string
    if (by === 'target') {
      subtitle = `${sorted.length} ${sorted.length === 1 ? 'agent' : 'agents'}`
    } else {
      const a = agentById.get(first.agentId)
      subtitle = [`${sorted.length} ${sorted.length === 1 ? 'destination' : 'destinations'}`, a?.isp ? shortNetwork(a.isp) : '', a?.public_ip]
        .filter(Boolean).join(' · ')
    }
    groups.push({
      key,
      title: by === 'target' ? first.target : first.agentName,
      subtitle,
      lanes: sorted,
      problems: sorted.filter(l => l.status === 'loss' || l.status === 'slow').length,
      noAnswer: sorted.filter(l => l.status === 'no_answer').length,
      medianLatency: median(latencies),
      maxLatency: Math.max(0, ...sorted.flatMap(l => l.hops.map(h => h.latency ?? 0))),
      maxHops: Math.max(1, ...sorted.map(l => l.reached ? l.lastReplyHop : l.lastReplyHop + 2)),
    })
  }
  // Groups with real problems first, then the busiest.
  return groups.sort((a, b) =>
    b.problems - a.problems
    || b.lanes.length - a.lanes.length
    || a.title.localeCompare(b.title))
}

export interface RouteSummary {
  routes: number
  agents: number
  targets: number
  loss: number
  slow: number
  noAnswer: number
  changed: number
  sentence: string
}

export function summarise(lanes: Lane[]): RouteSummary {
  const count = (s: LaneStatus) => lanes.filter(l => l.status === s).length
  const s: RouteSummary = {
    routes: lanes.length,
    agents: new Set(lanes.map(l => l.agentId)).size,
    targets: new Set(lanes.map(l => l.target)).size,
    loss: count('loss'),
    slow: count('slow'),
    noAnswer: count('no_answer'),
    changed: lanes.filter(l => l.changed).length,
    sentence: '',
  }
  if (!s.routes) {
    s.sentence = 'No traceroute results in this period.'
    return s
  }
  const parts: string[] = []
  if (s.loss) parts.push(`${s.loss} ${s.loss === 1 ? 'is' : 'are'} losing packets`)
  if (s.slow) parts.push(`${s.slow} ${s.slow === 1 ? 'is' : 'are'} slow`)
  if (s.changed) parts.push(`${s.changed} changed path`)
  if (s.noAnswer) parts.push(`${s.noAnswer} got no answer from the destination`)
  const head = `${s.routes} ${s.routes === 1 ? 'route' : 'routes'} from ${s.agents} ${s.agents === 1 ? 'agent' : 'agents'} to ${s.targets} ${s.targets === 1 ? 'destination' : 'destinations'}.`
  if (!parts.length) s.sentence = `${head} All of them arrive without loss.`
  else {
    const list = parts.length > 1 ? `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}` : parts[0]!
    s.sentence = `${head} ${list.charAt(0).toUpperCase()}${list.slice(1)}.`
  }
  return s
}

export interface SharedRow {
  key: string
  kind: 'network' | 'router'
  name: string
  detail: string
  agentCount: number
  agentNames: string[]
  latency: number | null
  loss: number | null
  hasIssues: boolean
}

/** Networks and routers that several agents depend on, most shared first. */
export function sharedRows(asns: SharedAsnInfo[] = [], hops: SharedHopInfo[] = []): SharedRow[] {
  const rows: SharedRow[] = [
    ...asns.map(a => ({
      key: `asn-${a.asn}`,
      kind: 'network' as const,
      name: shortNetwork(a.asn_org, a.asn) || `AS${a.asn}`,
      detail: `AS${a.asn} · ${a.hop_ips?.length || 0} ${a.hop_ips?.length === 1 ? 'router' : 'routers'}`,
      agentCount: a.agent_count,
      agentNames: a.agent_names || [],
      latency: num(a.avg_latency_ms),
      loss: num(a.avg_loss_pct),
      hasIssues: !!a.has_issues,
    })),
    ...hops.map(h => ({
      key: `hop-${h.hop_ip}`,
      kind: 'router' as const,
      name: h.hop_hostname || h.hop_ip,
      detail: h.hop_hostname ? h.hop_ip : '',
      agentCount: h.agent_names?.length || h.hop_count,
      agentNames: h.agent_names || [],
      latency: num(h.avg_latency),
      loss: num(h.avg_loss),
      hasIssues: !!h.has_issues,
    })),
  ]
  return rows.sort((a, b) => b.agentCount - a.agentCount || a.name.localeCompare(b.name))
}

export function matchesQuery(lane: Lane, query: string): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  return lane.agentName.toLowerCase().includes(q)
    || lane.target.toLowerCase().includes(q)
    || lane.networks.some(n => n.toLowerCase().includes(q))
    || lane.hops.some(h => h.ip.includes(q) || h.label.toLowerCase().includes(q))
}

export function isProblem(lane: Lane): boolean {
  return lane.status !== 'ok'
}

export function incidentIcon(type: RouteIncident['type']): string {
  return type === 'ip_change' ? 'bi-globe2' : type === 'isp_change' ? 'bi-building' : 'bi-shuffle'
}
