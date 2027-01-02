// What an alert rule can watch. One list drives the rule form: the options,
// the sentence explaining what each one measures and how it is checked, and
// the comparison a new rule starts with.

export type AlertMetricCategory = 'general' | 'mtr' | 'sysinfo' | 'dns' | 'web' | 'analysis'

export interface AlertMetric {
  value: string
  label: string
  unit: string
  category: AlertMetricCategory
  icon: string
  /** What is measured and when the rule fires. Shown under the condition. */
  hint: string
  /** Comparison a new rule on this metric starts with. */
  operator: 'gt' | 'gte' | 'lt' | 'lte' | 'eq'
  threshold: number
  /**
   * The rule fires when the thing happens; there is no number to compare.
   * The form hides the comparison and the rule is saved as "> 0".
   */
  event?: boolean
}

const SUSTAINED = 'Fires after three results in a row breach it (about three minutes) and clears after three clean ones.'
const TWO_IN_A_ROW = 'Fires after two results in a row breach it.'
const ANALYSIS = 'Checked every five minutes by the workspace analysis; clears when the analysis stops reporting it.'

export const ALERT_METRICS: AlertMetric[] = [
  { value: 'packet_loss', label: 'Packet loss (%)', unit: '%', category: 'general', icon: 'bi-reception-4', operator: 'gt', threshold: 2, hint: `Share of packets lost on ping and simulated-traffic probes, each direction on its own. ${SUSTAINED}` },
  { value: 'latency', label: 'Latency (ms)', unit: 'ms', category: 'general', icon: 'bi-clock-history', operator: 'gt', threshold: 150, hint: `Average round-trip time on ping and simulated-traffic probes. ${SUSTAINED}` },
  { value: 'jitter', label: 'Jitter (ms)', unit: 'ms', category: 'general', icon: 'bi-activity', operator: 'gt', threshold: 30, hint: `Variation in round-trip time. ${SUSTAINED}` },
  { value: 'mos', label: 'Call Quality (MOS, 1-5)', unit: '', category: 'general', icon: 'bi-telephone', operator: 'lt', threshold: 3.6, hint: `Call quality score from simulated voice traffic; lower is worse, and below 3.6 callers notice. ${SUSTAINED}` },
  { value: 'path_silent', label: 'Path Stopped Reporting (minutes)', unit: 'min', category: 'general', icon: 'bi-slash-circle', operator: 'gt', threshold: 10, hint: 'Minutes since a probe direction that was reporting last sent a result. Checked every minute. A slow probe is given three of its own intervals first. If the reporting agent is offline, or all of its paths went quiet together, you get one alert about the agent instead of one per path.' },
  { value: 'offline', label: 'Agent Offline (minutes)', unit: 'min', category: 'general', icon: 'bi-wifi-off', operator: 'gt', threshold: 5, hint: 'Minutes since the agent last checked in with the controller. Checked every minute. Agents that have never connected are ignored.' },

  { value: 'end_hop_loss', label: 'End hop loss (%)', unit: '%', category: 'mtr', icon: 'bi-signpost', operator: 'gt', threshold: 5, hint: `Loss at the destination of a traceroute; 100% when the trace never arrives. ${TWO_IN_A_ROW}` },
  { value: 'end_hop_latency', label: 'End Hop Latency (ms)', unit: 'ms', category: 'mtr', icon: 'bi-signpost-2', operator: 'gt', threshold: 150, hint: `Average delay at the destination of a traceroute. Not checked when the trace never arrives. ${TWO_IN_A_ROW}` },
  { value: 'worst_hop_loss', label: 'Worst hop loss (%)', unit: '%', category: 'mtr', icon: 'bi-exclamation-diamond', operator: 'gt', threshold: 20, hint: `Highest loss at any hop that answered. Routers often rate-limit replies, so this is noisier than end hop loss. ${TWO_IN_A_ROW}` },
  { value: 'route_change', label: 'Route change', unit: '', category: 'mtr', icon: 'bi-shuffle', operator: 'gt', threshold: 0, event: true, hint: 'Fires when a traceroute takes a different path than the one recorded for the probe. Once the new path has held for six hours it becomes the recorded one and the alert clears.' },

  { value: 'cpu_usage', label: 'CPU usage (%)', unit: '%', category: 'sysinfo', icon: 'bi-cpu', operator: 'gt', threshold: 90, hint: `CPU in use between two consecutive system reports. ${SUSTAINED}` },
  { value: 'memory_usage', label: 'Memory usage (%)', unit: '%', category: 'sysinfo', icon: 'bi-memory', operator: 'gt', threshold: 90, hint: `Memory that applications cannot get back; disk cache is not counted. ${SUSTAINED}` },

  { value: 'dns_query_time', label: 'DNS Query Time (ms)', unit: 'ms', category: 'dns', icon: 'bi-globe', operator: 'gt', threshold: 200, hint: `Time the resolver took to answer. ${TWO_IN_A_ROW}` },
  { value: 'dns_query_failure', label: 'DNS query failure', unit: '', category: 'dns', icon: 'bi-x-octagon', operator: 'gt', threshold: 0, event: true, hint: 'Fires when a lookup errors or the resolver answers with anything but success, twice in a row.' },
  { value: 'dns_nxdomain', label: 'DNS NXDOMAIN response', unit: '', category: 'dns', icon: 'bi-question-octagon', operator: 'gt', threshold: 0, event: true, hint: 'Fires when the resolver says the name does not exist, twice in a row.' },

  { value: 'http_status', label: 'HTTP status code', unit: '', category: 'web', icon: 'bi-window', operator: 'gte', threshold: 400, hint: `Status code the site returned. A request that gets no response at all also fires. ${TWO_IN_A_ROW}` },
  { value: 'http_ttfb', label: 'HTTP Time to First Byte (ms)', unit: 'ms', category: 'web', icon: 'bi-hourglass-split', operator: 'gt', threshold: 800, hint: `Time until the first byte of the response. A request that gets no response also fires. ${TWO_IN_A_ROW}` },
  { value: 'http_total_ms', label: 'HTTP Total Time (ms)', unit: 'ms', category: 'web', icon: 'bi-stopwatch', operator: 'gt', threshold: 2000, hint: `Time for the whole request. A request that gets no response also fires. ${TWO_IN_A_ROW}` },
  { value: 'tls_expiry_days', label: 'Certificate Expiry (days left)', unit: 'days', category: 'web', icon: 'bi-shield-lock', operator: 'lt', threshold: 14, hint: 'Days until the certificate a TLS probe sees expires. Fires on the first result under the limit.' },

  { value: 'health_score', label: 'Health score (0-100)', unit: '', category: 'analysis', icon: 'bi-heart-pulse', operator: 'lt', threshold: 70, hint: `Overall workspace health score. ${ANALYSIS}` },
  { value: 'incident_count', label: 'Active incidents', unit: '', category: 'analysis', icon: 'bi-lightning-charge', operator: 'gt', threshold: 0, hint: `Number of warning and critical incidents the analysis currently reports. Informational findings are not counted. ${ANALYSIS}` },
  { value: 'latency_baseline', label: 'Latency regression', unit: '', category: 'analysis', icon: 'bi-graph-up-arrow', operator: 'gt', threshold: 0, event: true, hint: `Fires for each path whose latency has at least doubled against its 7-day average. ${ANALYSIS}` },
  { value: 'loss_baseline', label: 'Loss regression', unit: '', category: 'analysis', icon: 'bi-graph-down-arrow', operator: 'gt', threshold: 0, event: true, hint: `Fires for each path that started losing packets after a clean 7 days. ${ANALYSIS}` },
  { value: 'ip_change', label: 'IP address change', unit: '', category: 'analysis', icon: 'bi-globe2', operator: 'gt', threshold: 0, event: true, hint: `Fires when an agent's public address changes. Clears about an hour later. ${ANALYSIS}` },
  { value: 'isp_change', label: 'ISP provider change', unit: '', category: 'analysis', icon: 'bi-building', operator: 'gt', threshold: 0, event: true, hint: `Fires when an agent's provider changes, as on a WAN failover. Clears about an hour later. ${ANALYSIS}` },
]

export const ALERT_METRIC_GROUPS: { category: AlertMetricCategory; label: string }[] = [
  { category: 'general', label: 'Paths and agents' },
  { category: 'mtr', label: 'Traceroute' },
  { category: 'sysinfo', label: 'System resources' },
  { category: 'dns', label: 'DNS' },
  { category: 'web', label: 'HTTP and certificates' },
  { category: 'analysis', label: 'Workspace analysis' },
]

export function alertMetric(value: string | undefined): AlertMetric | undefined {
  return ALERT_METRICS.find((m) => m.value === value)
}

const OPERATOR_SIGN: Record<string, string> = { gt: '>', gte: '≥', lt: '<', lte: '≤', eq: '=' }

/** A rule condition as a reader would say it: "Packet Loss (%) > 2", "Route change". */
export function describeCondition(metric: string | undefined, operator: string | undefined, threshold: number | undefined): string {
  const m = alertMetric(metric)
  if (m?.event) return m.label
  // The unit follows the number, so the label does not need to repeat it.
  const label = m ? (m.unit ? m.label.replace(/\s*\([^)]*\)$/, '') : m.label) : (metric ?? '')
  const unit = !m?.unit ? '' : m.unit === '%' ? '%' : ` ${m.unit}`
  return `${label} ${OPERATOR_SIGN[operator ?? ''] ?? operator ?? ''} ${threshold ?? ''}${unit}`.trim()
}

/**
 * What a rule on this metric can be narrowed to. Path metrics come from one
 * probe's results, so they can be limited to an agent or a single probe.
 * Agent metrics describe the agent itself. Workspace metrics come from the
 * analysis of the whole workspace and cannot be narrowed.
 */
export type AlertScopeKind = 'path' | 'agent' | 'workspace'

const AGENT_METRICS = ['offline', 'cpu_usage', 'memory_usage']

export function metricScope(metric: string): AlertScopeKind {
  if (AGENT_METRICS.includes(metric)) return 'agent'
  if (alertMetric(metric)?.category === 'analysis') return 'workspace'
  return 'path'
}

/** Which part of the workspace a rule covers, for the rule list. */
export function describeScope(
  rule: { metric: string; agent_id?: number | null; probe_id?: number | null },
  agentName: (id: number) => string | undefined,
  probeName: (id: number) => string | undefined,
): string {
  const kind = metricScope(rule.metric)
  const agent = rule.agent_id ? agentName(rule.agent_id) ?? `agent #${rule.agent_id}` : ''
  if (kind === 'path' && rule.probe_id) {
    const probe = probeName(rule.probe_id) ?? `probe #${rule.probe_id}`
    return agent ? `${probe} on ${agent}` : probe
  }
  if (kind !== 'workspace' && agent) return agent
  return kind === 'path' ? 'All probes' : kind === 'agent' ? 'All agents' : 'Whole workspace'
}

/** How long a cleared alert stays quiet before the rule may raise it again. */
export function describeCooldown(minutes: number | undefined): string {
  if (!minutes) return 'Re-alerts immediately'
  if (minutes % 60 === 0) return `Re-alerts after ${minutes / 60} h`
  return `Re-alerts after ${minutes} min`
}
