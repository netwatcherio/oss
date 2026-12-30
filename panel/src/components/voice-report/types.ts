// panel/src/components/voice-report/types.ts
//
// TypeScript mirror of the controller's `probe.VoiceQualitySummary`,
// `probe.VoicePairSummary`, `probe.VoicePathMetrics`, and friends —
// the JSON shape the live voice report view consumes.
//
// The backend builds these structs in `controller/internal/probe/analysis.go`
// (and the report-data builder we'll add in wave 3). The frontend
// renders them with the same field names so the template's `REPORT_DATA`
// shape stays drop-in compatible.

export type MosGrade =
  | 'excellent'
  | 'good'
  | 'fair'
  | 'poor'
  | 'critical'
  | 'unknown';

export type VoicePathDirection = 'forward' | 'return';

export type CongestionLevel = 'none' | 'mild' | 'moderate' | 'severe';

export interface VoicePathMetrics {
  direction: VoicePathDirection;
  target_agent_id: number;
  target_agent_name: string;
  source_agent_id: number;
  source_agent_name: string;
  probe_id: number;
  probe_type: string;
  mos_score: number;
  avg_latency_ms: number;
  p95_latency_ms: number;
  median_latency_ms: number;
  jitter_avg_ms: number;
  jitter_median_ms?: number;
  jitter_p95_ms?: number;
  packet_loss_pct: number;
  out_of_sequence_pct: number;
  duplicate_pct: number;
  sample_count: number;
  mos_contributing_factors?: string[];
  congestion_level: CongestionLevel;
  max_consecutive_loss?: number;
  total_bursts?: number;
  total_packets?: number;
  lost_packets?: number;
  /** Share of the window, from this direction's first result, in which it reported. */
  coverage_pct?: number;
}

export interface VoiceBucket {
  timestamp: string;
  forward: number;
  return: number;
  latency_ms: number;
  jitter_ms: number;
  loss_pct: number;
}

export interface VoiceTrends {
  bucket_minutes: number;
  forward: VoiceBucket[];
  return: VoiceBucket[];
  combined: VoiceBucket[];
  issue_buckets?: string[];
}

export interface BaselineDelta {
  from: string;
  to: string;
  mos_delta: number;
  latency_delta_ms: number;
  jitter_delta_ms: number;
  loss_delta_pct: number;
  sample_count: number;
  baseline_samples: number;
  trend: 'improving' | 'stable' | 'worsening' | 'unknown';
  percent_change?: number;
}

export interface VoiceThresholds {
  warning_jitter_ms: number;
  critical_jitter_ms: number;
  jitter_spike_multiplier: number;
  warning_loss_pct: number;
  critical_loss_pct: number;
  new_loss_baseline_max_pct: number;
  new_loss_current_min_pct: number;
  asymmetry_mos_ratio_min: number;
  asymmetry_min_forward_mos: number;
  latency_only_min_ms: number;
  latency_only_max_loss_pct: number;
  latency_only_max_mos: number;
  out_of_sequence_pct: number;
  excellent_mos: number;
  good_mos: number;
  fair_mos: number;
  poor_mos: number;
  congestion_jitter_ms: number;
  congestion_loss_pct: number;
  congestion_latency_ms: number;
  codec: string;
}

export interface RouteSignal {
  probe_id: number;
  probe_type: string;
  type: string; // route_change, hop_count_change, isp_change, ip_change
  severity: string;
  title: string;
  evidence: string;
  detected_at: string;
}

export interface VoiceQualityIssue {
  id: string;
  severity: 'info' | 'warning' | 'critical';
  title: string;
  category:
    | 'jitter_spike'
    | 'packet_loss'
    | 'latency_degradation'
    | 'asymmetry'
    | 'out_of_order'
    | 'burst_loss'
    | string;
  affected_path: VoicePathDirection;
  target_agent_name: string;
  suspected_cause: string;
  evidence: string[];
  time_pattern: string;
  first_detected?: string;
  last_detected?: string;
  mos_degradation: number;
  mos_before: number;
  mos_after: number;
  recommendations: string[];
  // Heuristic enrichment fields populated by the new detectors.
  loss_pattern?: string;
  likely_hop?: number;
  hop_evidence?: string;
  duration_buckets?: number;
  total_buckets?: number;
  /** Still happening at the end of the window. */
  ongoing?: boolean;
  /** The stretches of time behind an incident finding, oldest first. */
  episodes?: VoiceEpisode[];
  /** What the evidence says was behind an incident, and its short name. */
  cause?: string;
  cause_label?: string;
  probe_id?: number;
  reporter_agent_id?: number;
  /** Alerts raised for this incident. */
  alert_ids?: number[];
  /** Why no alert was raised: no rule watches for it, or one did not fire. */
  alert_gap?: 'no_rule' | 'rule_did_not_fire' | string;
  alert_hint?: string;
}

// One stretch of time in which a direction was silent or over a threshold.
export interface VoiceEpisode {
  kind: 'outage' | 'loss_episode' | 'jitter_episode' | 'latency_episode' | string;
  start: string;
  end: string;
  ongoing?: boolean;
  peak?: number;
  avg?: number;
  severity: 'info' | 'warning' | 'critical';
  cause?: string;
}

// An alert rule firing recorded during the report window.
export interface VoiceReportAlert {
  id: number;
  triggered_at: string;
  resolved_at?: string;
  status: 'active' | 'acknowledged' | 'resolved' | string;
  severity: 'warning' | 'critical' | string;
  metric: string;
  value: number;
  threshold: number;
  message?: string;
  probe_id?: number;
  probe_type?: string;
  probe_target?: string;
  agent_id?: number;
  agent_name?: string;
  /** The incident in this report the alert was raised for, if any. */
  incident_id?: string;
  incident_title?: string;
}

export interface AgentRef {
  id: number;
  name: string;
  ip?: string;
  location?: string;
}

export interface TargetRef {
  name: string;
  host?: string;
  ip?: string;
  agent_id?: number;
  agent_name?: string;
}

export interface VoicePairSummary {
  id: string;
  agent: AgentRef;
  target: TargetRef;
  forward?: VoicePathMetrics;
  reverse?: VoicePathMetrics;
  issues: VoiceQualityIssue[];
  baseline?: BaselineDelta;
  trends?: VoiceTrends;
  route_signals?: RouteSignal[];
  thresholds: VoiceThresholds;
  overall_mos: number;
  overall_grade: MosGrade;
  recommendation?: string;
  time_pattern?: string;
}

// ---- Top-level report shapes (per the HTML templates) ----

// Probe → panel wire format. The panel consumes this shape from
//   GET /agents/{id}/reports/agent_detail/data
//   GET /probes/{id}/reports/voice/data
//   GET /workspaces/{id}/reports/voice/data
export interface VoiceReportMeta {
  report_id: string;
  generated_at: string;
  view_mode: 'probe' | 'agent' | 'workspace' | 'multi' | 'empty';
  agent?: AgentRef;
  target?: TargetRef;
  workspace?: {
    id: number;
    name: string;
  };
  test?: {
    type: string;
    codec: string;
    duration: string;
    interval: string;
    packets_sent: number;
    dscp: string;
    payload_size: string;
  };
  window?: string;
  /** The report window as RFC3339 times. */
  window_from?: string;
  window_to?: string;
}

// VoiceCommonFailure is one row in the workspace "common failures"
// block. Each entry is one issue category (jitter_spike,
// packet_loss, etc.) ranked by occurrence count across all
// agents in the window. The "X of N agents are seeing this
// pattern" framing is the operationally useful one — operators
// don't need to scan every agent's issue list to know whether
// jitter is broadly elevated.
export interface VoiceCommonFailure {
  category: string;
  title: string;
  count: number;
  critical_count: number;
  warning_count: number;
  affected_agents: VoiceCommonFailureAgent[];
  sample_issue?: VoiceQualityIssue;
}

export interface VoiceCommonFailureAgent {
  agent_id: number;
  agent_name: string;
  pair_id?: string;
  target_name?: string;
  probe_id?: number;
  severity: string;
  mos_impact: number;
}

// VoiceReportHeatmapRow is one agent's row in the workspace
// heatmap (forward + reverse MOS / grade).
export interface VoiceReportHeatmapRow {
  agent_id: number;
  agent_name: string;
  forward_mos?: number;
  reverse_mos?: number;
  forward_grade?: MosGrade;
  reverse_grade?: MosGrade;
}

export interface VoiceReportSummary {
  mos: number;
  r_factor: number;
  grade: string;
  verdict_title: string;
  verdict_text: string;
  /** Incident findings in the window, and how many are still happening. */
  incident_count?: number;
  ongoing_count?: number;
  /** How many of those incidents raised no alert. */
  unalerted_count?: number;
  /** Voice probes set up on or toward the agent, with or without results. */
  configured_probes?: number;
}

export interface VoiceReportMetrics {
  latency: { min: number; avg: number; max: number; stddev: number; unit: string };
  jitter: { min: number; avg: number; max: number; stddev: number; unit: string };
  one_way_up?: { min: number; avg: number; max: number; stddev: number; unit: string };
  one_way_down?: { min: number; avg: number; max: number; stddev: number; unit: string };
  packets: {
    sent: number;
    received: number;
    lost: number;
    loss_pct: number;
    duplicates: number;
    dup_pct: number;
    out_of_order: number;
    ooo_pct: number;
    discarded_jitter_buffer: number;
    discard_pct: number;
  };
}

export interface VoiceReportQualityRow {
  component: string;
  value: string;
  note: string;
}

export interface VoiceReportTracerouteHop {
  hop: number;
  host: string;
  ip: string;
  asn?: string;
  loss: number;
  sent: number;
  last: number;
  avg: number;
  best: number;
  worst: number;
  stdev: number;
}

export interface VoiceReportData {
  meta: VoiceReportMeta;
  summary: VoiceReportSummary;
  thresholds: VoiceThresholds;
  metrics?: VoiceReportMetrics;
  quality?: VoiceReportQualityRow[];
  pairs?: VoicePairSummary[];
  timeseries?: {
    rtt?: number[];
    jitter?: number[];
    loss_per_interval?: number[];
    forward_mos?: VoiceBucket[];
    reverse_mos?: VoiceBucket[];
  };
  traceroute?: {
    protocol: string;
    hops: VoiceReportTracerouteHop[];
    note?: string;
  };
  traceroute_reverse?: {
    protocol: string;
    hops: VoiceReportTracerouteHop[];
    note?: string;
  };
  // Workspace-level rollup fields (only set on per-workspace reports):
  top_issues?: VoiceQualityIssue[];
  heatmap?: VoiceReportHeatmapRow[];
  issues?: VoiceQualityIssue[];
  // Recurring failure patterns across all agents in the window.
  common_failures?: VoiceCommonFailure[];
  // Alert rule firings recorded for this agent or probe during the window.
  alerts?: VoiceReportAlert[];
}