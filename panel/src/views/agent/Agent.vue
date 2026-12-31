<script lang="ts" setup>
import { trafficSample, pingSample, reversePathStatus, type ReversePathStats } from '@/utils/pathSamples';
import {onMounted, onUnmounted, reactive, computed, ref, watch} from "vue";
import type { HealthVector } from "@/components/analysis/types";
import type {
  Agent,
  CPUTimes,
  HostInfo,
  HostMemoryInfo,
  NetInfoPayload,
  OSInfo,
  OUIEntry,
  Probe,
  ProbeData,
  ProbeType,
  SysInfoPayload,
  Target,
  Workspace,
  PingResult,
  Role
} from "@/types";
import {usePermissions} from "@/composables/usePermissions";
import {useWebSocket, type ProbeDataEvent} from "@/composables/useWebSocket";
import {useAgentStatus, type AgentStatusTier} from "@/composables/useAgentStatus";
import core from "@/core";
import {toast} from "@/composables/useToast";
import {useQueryState} from "@/composables/useQueryState";
import TabBar, {tabPanelAttrs} from "@/components/ui/TabBar.vue";
import {errorMessage} from "@/utils/errors";
import {saveBlob} from "@/utils/download";
import Title from "@/components/Title.vue";
import Chart from "@/components/Chart.vue"
import ElementLink from "@/components/ElementLink.vue";
import Element from "@/components/Element.vue";
import List from "@/components/List.vue";
import {since} from "@/time";
import ElementPair from "@/components/ElementPair.vue";
import FillChart from "@/components/FillChart.vue";
import ElementExpand from "@/components/ElementExpand.vue";
import {AgentService, ProbeService, WorkspaceService, ProbeDataService, OUIService, ReportService} from "@/services/apiService";
import {primaryProbe, groupProbesByTarget, groupReverseProbesByOwner, type TargetGroupKind, type ProbeGroupByTarget} from "@/utils/probeGrouping";
import ShareAgentModal from "@/components/ShareAgentModal.vue";
import VoiceReportModal from "@/components/VoiceReportModal.vue";
import DnsDashboard from "@/views/agent/DNS.vue";
import WebDashboard from "@/views/agent/Web.vue";
import AgentHeader from "@/components/agent/AgentHeader.vue";
import QuickStatsBar from "@/components/agent/QuickStatsBar.vue";
import UninitializedState from "@/components/agent/UninitializedState.vue";
import OverviewTab from "@/components/agent/OverviewTab.vue";
import ProbesTab from "@/components/agent/ProbesTab.vue";
import SystemTab from "@/components/agent/SystemTab.vue";
import VerdictBanner from "@/components/ui/VerdictBanner.vue";
import {summariseTargets} from "@/utils/metricGuide";
import {STATUS_ICON, STATUS_LABEL, severityOf, type LinkStatus} from "@/utils/status";

interface OrganizedProbe {
  key: string;
  probes: Probe[];
}

interface CpuUsage {
  idle: number
  system: number
  user: number
}

interface MemoryUsage {
  used: number
  free: number
  total: number
}

interface SystemData {
  cpu: CpuUsage
  ram: MemoryUsage
  virtual: MemoryUsage
}

interface LoadingState {
  agent: boolean
  workspace: boolean
  probes: boolean
  systemInfo: boolean
  networkInfo: boolean
}

interface ProbeGroupStats {
  lastRun?: string
  successRate?: number
  avgResponseTime?: number
  status?: 'healthy' | 'warning' | 'critical' | 'unknown'
  isLoading?: boolean
  hasData?: boolean
}

interface PingStats {
  probeId: number
  successRate: number
  avgResponseTime: number
  lastRun: string
  status: 'healthy' | 'warning' | 'critical' | 'unknown'
  // 'trafficsim' stats are preferred (real UDP path quality incl. return path);
  // 'ping' is the fallback when no TrafficSim data exists for the probe.
  source?: 'trafficsim' | 'ping'
  // Per-direction TrafficSim samples keyed by reporting agent ID, so live
  // updates can refresh one direction and recombine.
  directions?: Record<number, { successRate: number; rtt: number; lastRun: string }>
}

// Loading state management
const loadingState = reactive<LoadingState>({
  agent: true,
  workspace: true,
  probes: true,
  systemInfo: true,
  networkInfo: true
})

// Active tab for the new layout
const AGENT_TABS = ['overview', 'probes', 'system', 'dns', 'web'] as const
type AgentTab = typeof AGENT_TABS[number]
// URL-backed (?tab=) so refresh / shared links land on the same tab.
const activeTab = useQueryState<AgentTab>('tab', 'overview', { allowed: AGENT_TABS })

// Overall loading computed
const isInitializing = computed(() => {
  return loadingState.agent || loadingState.workspace
})

const isLoadingData = computed(() => {
  return loadingState.systemInfo || loadingState.networkInfo || loadingState.probes
})

// Data ready states
const hasSystemData = computed(() => {
  return state.systemInfo && state.systemInfo.hostInfo && !loadingState.systemInfo
})

const hasNetworkData = computed(() => {
  return state.networkInfo && state.networkInfo.public_address && !loadingState.networkInfo
})

// Interface/route data checks (with nil safety)
const hasP11Interfaces = computed(() => {
  return state.networkInfo?.interfaces && state.networkInfo.interfaces.length > 0
})

const hasP11Routes = computed(() => {
  return state.networkInfo?.routes && state.networkInfo.routes.length > 0
})

// Error states
const errors = reactive({
  agent: null as string | null,
  workspace: null as string | null,
  probes: null as string | null,
  systemInfo: null as string | null,
  networkInfo: null as string | null
})

// Agent status composable for consistent status logic
const agentStatus = useAgentStatus();

// Computed properties for agent status using shared composable
const currentAgentStatus = computed(() => {
  if (!state.agent.id || loadingState.agent) return 'offline';
  return agentStatus.getAgentStatus(state.agent);
});

const isOnline = computed(() => {
  return currentAgentStatus.value === 'online';
});

const isStale = computed(() => {
  return currentAgentStatus.value === 'stale';
});

const cpuUsagePercent = computed(() => {
  if (!hasSystemData.value || !state.systemData?.cpu) return 0;
  return ((state.systemData.cpu.user + state.systemData.cpu.system) * 100).toFixed(1);
});

const memoryUsagePercent = computed(() => {
  if (!hasSystemData.value || !state.systemData?.ram) return 0;
  return (state.systemData.ram.used * 100).toFixed(1);
});

// Status level based on usage percentage
const cpuStatusLevel = computed(() => {
  const value = parseFloat(cpuUsagePercent.value as string) || 0;
  if (value >= 90) return 'critical';
  if (value >= 70) return 'warning';
  return 'healthy';
});

const memoryStatusLevel = computed(() => {
  const value = parseFloat(memoryUsagePercent.value as string) || 0;
  if (value >= 90) return 'critical';
  if (value >= 70) return 'warning';
  return 'healthy';
});

// Circular progress ring calculations (circumference = 2 * PI * radius)
// Copy to clipboard helper

// Copy to clipboard helper
const copiedField = ref<string | null>(null);
async function copyToClipboard(text: string, fieldName: string) {
  try {
    await navigator.clipboard.writeText(text);
    copiedField.value = fieldName;
    setTimeout(() => {
      copiedField.value = null;
    }, 2000);
  } catch (err) {
    console.error('Failed to copy:', err);
  }
}

function roundTo(value: number): number {
  return Math.round(value * 1000) / 1000
}

// Computed property for active probes count
const activeProbesCount = computed(() => {
  return state.activeProbes || 0;
});

// Computed property for total probes count
const totalProbesCount = computed(() => {
  return state.totalProbes || 0;
});

// Computed property for probe statistics
const probeStats = computed(() => {
  return {
    active: state.activeProbes || 0,
    total: state.totalProbes || 0,
    percentage: state.totalProbes > 0
        ? Math.round((state.activeProbes / state.totalProbes) * 100)
        : 0,
    targets: state.totalTargets || 0,
    byType: state.totalsByType || {}
  };
});

// ========== Agent Health Score ==========
// Track previous score for trend detection
const previousHealthScore = ref<number | null>(null);
const previousHealthTimestamp = ref<number>(0);

function statusToScore(status?: string): number {
  switch (status) {
    case 'healthy': return 95;
    case 'warning': return 75;
    case 'critical': return 40;
    default: return 50;
  }
}

function scoreToGrade(score: number): string {
  if (score >= 90) return 'A';
  if (score >= 80) return 'B';
  if (score >= 70) return 'C';
  if (score >= 60) return 'D';
  return 'F';
}

function scoreToStatus(score: number): 'healthy' | 'degraded' | 'outage' | 'unknown' {
  if (score >= 90) return 'healthy';
  if (score >= 70) return 'degraded';
  return 'outage';
}

// The controller's score for this agent: the same number the workspace health
// view and reports show. It weighs loss, latency, call quality and whether
// traceroutes arrive, and is limited by the agent's worst path.
const controllerHealth = ref<HealthVector | null>(null);
let controllerHealthTimer: ReturnType<typeof setInterval> | null = null;
async function loadControllerHealth(workspaceID: string, agentID: string) {
  try {
    const wa = await ProbeDataService.workspaceAnalysis(workspaceID, { lookback: 60 });
    const mine = (wa?.agents ?? []).find((a: { agent_id: number }) => String(a.agent_id) === String(agentID));
    controllerHealth.value = mine?.health ?? null;
  } catch {
    controllerHealth.value = null; // fall back to the success-rate average below
  }
}
onUnmounted(() => { if (controllerHealthTimer) clearInterval(controllerHealthTimer); });

const scoredByController = computed(() => {
  const h = controllerHealth.value;
  return !!h && !!h.grade && h.grade !== 'unknown';
});

const agentHealthSummary = computed(() => (scoredByController.value ? controllerHealth.value!.summary ?? '' : ''));

const agentHealthScore = computed(() => {
  if (loadingState.agent) return null;
  if (!isOnline.value) return 0;
  if (scoredByController.value) return Math.round(controllerHealth.value!.overall_health);

  const groupKeys = Object.keys(state.groupStats);
  const groupsWithData = groupKeys.filter(key => state.groupStats[key].hasData);

  if (groupsWithData.length === 0) {
    // No probe data yet — return unknown state
    return null;
  }

  let totalScore = 0;
  groupsWithData.forEach(key => {
    const stats = state.groupStats[key];
    if (stats.successRate !== undefined) {
      totalScore += stats.successRate;
    } else {
      totalScore += statusToScore(stats.status);
    }
  });

  return Math.round(totalScore / groupsWithData.length);
});

const agentHealthGrade = computed(() => {
  const score = agentHealthScore.value;
  if (score === null) return '—';
  if (scoredByController.value && isOnline.value) return controllerHealth.value!.grade;
  return scoreToGrade(score);
});

const agentHealthStatus = computed((): 'healthy' | 'degraded' | 'outage' | 'unknown' => {
  if (loadingState.agent) return 'unknown';
  if (!isOnline.value) return 'outage';
  const score = agentHealthScore.value;
  if (score === null) return 'unknown';
  if (scoredByController.value) {
    // Controller grades: excellent/good are healthy, fair is degraded, poor/critical an outage.
    return score >= 75 ? 'healthy' : score >= 55 ? 'degraded' : 'outage';
  }
  return scoreToStatus(score);
});

const agentHealthTrend = computed((): 'improving' | 'degrading' | 'stable' => {
  const score = agentHealthScore.value;
  const prev = previousHealthScore.value;
  if (score === null || prev === null) return 'stable';
  if (score > prev + 2) return 'improving';
  if (score < prev - 2) return 'degrading';
  return 'stable';
});

// ── "What this agent sees": one sentence, plus a chip per target ──────────
const groupLabel = (g: { kind: string; id: string | number; label: string }) =>
  g.kind === 'host' ? g.label
  : g.kind === 'agent' ? (state.agentNames[Number(g.id)] || `Agent #${g.id}`)
  : 'Local checks';

const targetChips = computed(() => state.targetGroups.map(g => {
  const st = state.groupStats[g.key];
  const status: LinkStatus = !st?.hasData ? 'unknown'
    : st.status === 'critical' ? 'critical'
    : st.status === 'warning' ? 'degraded'
    : st.status === 'healthy' ? 'healthy' : 'unknown';
  return {
    key: g.key,
    label: groupLabel(g),
    status,
    latency: st?.hasData && st.avgResponseTime !== undefined ? `${Math.round(st.avgResponseTime)} ms` : '',
    to: `/workspaces/${state.workspace.id}/agents/${state.agent.id}/probes/${primaryProbe(g.probes)?.id || ''}`,
  };
}));

// Paths other agents test toward this one count too: they are part of how
// this agent is doing, and the controller's score already includes them. An
// agent this one also tests is left out, since that path is counted above.
const inboundChips = computed(() => {
  const owned = new Set(state.targetGroups.filter(g => g.kind === 'agent').map(g => Number(g.id)));
  return state.reverseGroups
    .filter(g => g.reverseOwner && !owned.has(g.reverseOwner.agentId))
    .map(g => {
      const st = state.reverseStats[g.key];
      const path = reversePathStatus(st);
      const status: LinkStatus = path === 'warning' ? 'degraded' : path;
      const rtt = st?.inbound?.rtt ?? st?.outbound?.rtt;
      return {
        key: g.key,
        label: g.reverseOwner!.agentName,
        status,
        latency: rtt !== undefined ? `${Math.round(rtt)} ms` : '',
        to: `/workspaces/${g.reverseOwner!.workspaceId}/agents/${g.reverseOwner!.agentId}/probes/${primaryProbe(g.probes)?.id || ''}`,
      };
    });
});

const allChips = computed(() =>
  [...targetChips.value, ...inboundChips.value].sort((a, b) => severityOf(b.status) - severityOf(a.status)));

const targetVerdict = computed(() => {
  const chips = allChips.value;
  const name = state.agent.name || 'This agent';
  if (!isOnline.value && state.agent.initialized) {
    return {
      status: 'critical' as LinkStatus,
      headline: `${name} is offline`,
      detail: `It last reported ${agentStatus.getLastSeenText(state.agent).toLowerCase()}, so nothing is being measured from here right now. Figures on this page are from before it disconnected. Check that the host is up and the agent service is running.`,
    };
  }
  const count = (s: LinkStatus) => chips.filter(c => c.status === s).length;
  return summariseTargets(
    { total: chips.length, critical: count('critical'), degraded: count('degraded'), unknown: count('unknown') },
    chips.filter(c => c.status === 'critical' || c.status === 'degraded').map(c => c.label),
  );
});

// Update previous score whenever it changes (with debounce to avoid jitter)
let healthScoreUpdateTimeout: ReturnType<typeof setTimeout> | null = null;
watch(agentHealthScore, (newScore) => {
  if (newScore === null) return;
  if (healthScoreUpdateTimeout) clearTimeout(healthScoreUpdateTimeout);
  healthScoreUpdateTimeout = setTimeout(() => {
    previousHealthScore.value = newScore;
    previousHealthTimestamp.value = Date.now();
  }, 5000);
});

// Function to get active probes by type
function getActiveProbesByType(type: string): number {
  return state.totalsByType[type]?.enabled || 0;
}

// Function to get total probes by type
function getTotalProbesByType(type: string): number {
  return state.totalsByType[type]?.probes || 0;
}

function updateSystemData(info: SysInfoPayload): SystemData {
  // Guard against missing data (e.g., agent is offline)
  if (!info?.CPUTimes || !info?.memoryInfo) {
    return {
      cpu: { idle: 0, system: 0, user: 0 },
      ram: { used: 0, free: 0, total: 0 },
      virtual: { used: 0, free: 0, total: 0 }
    } as SystemData;
  }
  
  let cpuCapacity: number = (info.CPUTimes.idle || 0) + (info.CPUTimes.system || 0) + (info.CPUTimes.user || 0);
  // Avoid division by zero
  if (cpuCapacity === 0) cpuCapacity = 1;
  
  let ramCapacity: number = info.memoryInfo.total_bytes || 1;
  let virtualCapacity: number = info.memoryInfo.virtual_total_bytes || 1;
  
  return {
    cpu: {
      idle: roundTo((info.CPUTimes.idle || 0) / cpuCapacity),
      system: roundTo((info.CPUTimes.system || 0) / cpuCapacity),
      user: roundTo((info.CPUTimes.user || 0) / cpuCapacity),
    },
    ram: {
      used: roundTo((info.memoryInfo.used_bytes || 0) / ramCapacity),
      free: roundTo((info.memoryInfo.available_bytes || 0) / ramCapacity),
      total: roundTo((info.memoryInfo.total_bytes || 0) / ramCapacity),
    },
    virtual: {
      used: roundTo((info.memoryInfo.virtual_used_bytes || 0) / ramCapacity),
      free: roundTo((info.memoryInfo.virtual_free_bytes || 0) / virtualCapacity),
      total: roundTo((info.memoryInfo.virtual_total_bytes || 0) / virtualCapacity),
    }
  } as SystemData
}

// OUI vendor cache: MAC -> vendor name
const ouiCache = reactive<Record<string, string>>({});

async function getVendorFromMac(macAddress: string): Promise<string> {
  if (!macAddress) return 'Unknown';
  
  const normalizedMac = macAddress.replace(/[:-]/g, '').toUpperCase();
  
  // Check cache first
  if (ouiCache[normalizedMac]) {
    return ouiCache[normalizedMac];
  }
  
  // Mark as loading
  ouiCache[normalizedMac] = 'Looking up...';
  
  try {
    const result = await OUIService.lookup(macAddress);
    ouiCache[normalizedMac] = result.found ? result.vendor : 'Unknown Vendor';
  } catch (err) {
    ouiCache[normalizedMac] = 'Unknown Vendor';
  }
  
  return ouiCache[normalizedMac];
}

// Computed for synchronous template access (uses cache)
function getVendorSync(macAddress: string): string {
  if (!macAddress) return 'Unknown';
  const normalizedMac = macAddress.replace(/[:-]/g, '').toUpperCase();
  return ouiCache[normalizedMac] || 'Loading...';
}



// Calculate probe health status based on metrics
function calculateProbeStatus(successRate: number, avgResponseTime: number): 'healthy' | 'warning' | 'critical' | 'unknown' {
  if (successRate >= 95 && avgResponseTime < 100) return 'healthy';
  if (successRate >= 80 && avgResponseTime < 200) return 'warning';
  if (successRate < 80 || avgResponseTime >= 200) return 'critical';
  return 'unknown';
}

// Parse a raw TrafficSim payload into a direction sample
function trafficSimDirectionSample(payload: any, lastRun: string): { successRate: number; rtt: number; lastRun: string } | null {
  const total = Number(payload?.totalPackets) || 0;
  if (total <= 0) return null;
  const lost = Number(payload?.lostPackets) || 0;
  return {
    successRate: ((total - lost) / total) * 100,
    rtt: Number(payload?.averageRTT) || 0,
    lastRun
  };
}

// Combine per-direction TrafficSim samples into a single probe stat.
// Success rate = worst direction (a path is only as usable as its worse
// direction); RTT = average across directions; lastRun = most recent.
function combineTrafficSimDirections(probeId: number, directions: Record<number, { successRate: number; rtt: number; lastRun: string }>): PingStats {
  const dirs = Object.values(directions);
  const successRate = Math.min(...dirs.map(d => d.successRate));
  const avgResponseTime = dirs.reduce((s, d) => s + d.rtt, 0) / dirs.length;
  const lastRun = dirs.map(d => d.lastRun).sort().pop() || '';
  return {
    probeId,
    successRate,
    avgResponseTime,
    lastRun,
    status: calculateProbeStatus(successRate, avgResponseTime),
    source: 'trafficsim',
    directions
  };
}

// Fetch TrafficSim-based stats for an AGENT probe: forward (this agent) and
// return path (target agent reports under the SAME probe ID).
async function fetchTrafficSimStat(workspaceId: string, agentId: string, probe: Probe): Promise<PingStats | null> {
  const readDirection = async (reporterId: string | number) => {
    try {
      const latest = await ProbeDataService.latest(workspaceId, {
        type: 'TRAFFICSIM',
        agentId: String(reporterId),
        probeId: probe.id
      });
      if (!latest?.payload) return null;
      return trafficSimDirectionSample(latest.payload, latest.created_at);
    } catch {
      return null; // no data for this direction yet
    }
  };

  const targetAgentId = (probe.targets || []).find(t => t.agent_id != null)?.agent_id;
  const [fwd, rev] = await Promise.all([
    readDirection(agentId),
    targetAgentId != null ? readDirection(targetAgentId) : Promise.resolve(null)
  ]);
  if (!fwd && !rev) return null;

  const directions: Record<number, { successRate: number; rtt: number; lastRun: string }> = {};
  if (fwd) directions[Number(agentId)] = fwd;
  if (rev && targetAgentId != null) directions[Number(targetAgentId)] = rev;
  return combineTrafficSimDirections(probe.id, directions);
}

// The newest result per (type, probe, reporting agent) for a set of probes in
// one request. null means the controller has no batch route, so the caller
// falls back to one request per result.
async function latestRows(workspaceId: number | string, probeIds: number[]): Promise<ProbeData[] | null> {
  try {
    return await ProbeDataService.latestBatch(workspaceId, probeIds, ['TRAFFICSIM', 'PING']);
  } catch {
    return null;
  }
}

function sampleFrom(rows: ProbeData[], probeId: number, reporter: number, type: 'TRAFFICSIM' | 'PING') {
  const row = rows.find(r => r.probe_id === probeId && r.agent_id === reporter && r.type === type);
  if (!row?.payload) return null;
  return type === 'TRAFFICSIM' ? trafficSample(row.payload, row.created_at) : pingSample(row.payload, row.created_at);
}

// Latest results for probes other agents run toward this one. Both directions
// are stored under the owner's probe ID: the owner reports its tests toward
// this agent, and this agent reports the return path.
async function loadReverseStats(groups: ProbeGroupByTarget[], thisAgentId: string) {
  for (const g of groups) state.reverseStats[g.key] = { isLoading: true };

  // One request per owning workspace covers every card.
  const byWorkspace = new Map<number, ProbeGroupByTarget[]>();
  for (const g of groups) {
    if (!g.reverseOwner || !primaryProbe(g.probes)) { state.reverseStats[g.key] = {}; continue; }
    const list = byWorkspace.get(g.reverseOwner.workspaceId) ?? [];
    list.push(g);
    byWorkspace.set(g.reverseOwner.workspaceId, list);
  }
  const pending: ProbeGroupByTarget[] = [];
  await Promise.all([...byWorkspace].map(async ([wsId, list]) => {
    const rows = await latestRows(wsId, list.map(g => primaryProbe(g.probes)!.id));
    if (!rows) { pending.push(...list); return; }
    for (const g of list) {
      const probeId = primaryProbe(g.probes)!.id;
      const pick = (reporter: number | string) =>
        sampleFrom(rows, probeId, Number(reporter), 'TRAFFICSIM') ?? sampleFrom(rows, probeId, Number(reporter), 'PING');
      state.reverseStats[g.key] = {
        inbound: pick(g.reverseOwner!.agentId),
        outbound: g.reverseOwner!.bidirectional ? pick(thisAgentId) : null,
      };
    }
  }));

  // A controller without the batch route: ask per card, as before.
  await Promise.all(pending.map(async (g) => {
    const owner = g.reverseOwner;
    const probe = primaryProbe(g.probes);
    if (!owner || !probe) { state.reverseStats[g.key] = {}; return; }
    const read = async (reporterId: number | string) => {
      for (const type of ['TRAFFICSIM', 'PING'] as const) {
        try {
          const latest = await ProbeDataService.latest(String(owner.workspaceId), { type, agentId: String(reporterId), probeId: probe.id });
          const sample = latest?.payload
            ? (type === 'TRAFFICSIM' ? trafficSample(latest.payload, latest.created_at) : pingSample(latest.payload, latest.created_at))
            : null;
          if (sample) return sample;
        } catch { /* nothing of this type from this agent yet */ }
      }
      return null;
    };
    const [inbound, outbound] = await Promise.all([
      read(owner.agentId),
      owner.bidirectional ? read(thisAgentId) : Promise.resolve(null),
    ]);
    state.reverseStats[g.key] = { inbound, outbound };
  }));
}

// Fetch real probe statistics using the latest endpoint. AGENT probes prefer
// TrafficSim stats (forward + return path); PING is the fallback when no
// TrafficSim data exists (target has no server, probe type is PING, etc.).
async function fetchPingStats(workspaceId: string, agentId: string, probes: Probe[]): Promise<PingStats[]> {
  // Include PING probes and AGENT probes (which expand to include PING)
  const pingProbes = probes.filter(p => (p.type === 'PING' || p.type === 'AGENT') && p.enabled);
  if (pingProbes.length === 0) return [];

  // One request for every card, where the per-probe path below makes up to
  // three requests per probe.
  const rows = await latestRows(workspaceId, pingProbes.map(p => p.id));
  if (rows) {
    const stats: PingStats[] = [];
    for (const probe of pingProbes) {
      if (probe.type === 'AGENT') {
        const directions: Record<number, { successRate: number; rtt: number; lastRun: string }> = {};
        const targetAgentId = (probe.targets || []).find(t => t.agent_id != null)?.agent_id;
        for (const reporter of [Number(agentId), targetAgentId]) {
          if (reporter == null) continue;
          const s = sampleFrom(rows, probe.id, Number(reporter), 'TRAFFICSIM');
          if (s) directions[Number(reporter)] = s;
        }
        if (Object.keys(directions).length) { stats.push(combineTrafficSimDirections(probe.id, directions)); continue; }
      }
      const ping = sampleFrom(rows, probe.id, Number(agentId), 'PING');
      if (ping) {
        stats.push({
          probeId: probe.id,
          successRate: ping.successRate,
          avgResponseTime: ping.rtt,
          lastRun: ping.lastRun,
          status: calculateProbeStatus(ping.successRate, ping.rtt),
          source: 'ping',
        });
      }
    }
    return stats;
  }

  try {
    // Fetch latest data for all ping probes in parallel
    const statsPromises = pingProbes.map(async (probe) => {
      // Prefer TrafficSim for AGENT probes — real UDP path quality, both directions
      if (probe.type === 'AGENT') {
        const tsStat = await fetchTrafficSimStat(workspaceId, agentId, probe);
        if (tsStat) return tsStat;
      }

      try {
        // Get the latest ping data for this probe
        const latestData = await ProbeDataService.latest(
            workspaceId,
            {
              type: 'PING',
              agentId: agentId,
              probeId: probe.id
            }
        );

        if (!latestData || !latestData.payload) {
          return null;
        }

        // Extract ping result from the latest data
        const pingResult = latestData.payload as PingResult;

        // Calculate success rate from the ping result
        const successRate = pingResult.packets_sent > 0
            ? (pingResult.packets_recv / pingResult.packets_sent) * 100
            : 0;

        const avgResponseTime = pingResult.avg_rtt / 1000000 || 0;
        const lastRun = latestData.created_at;
        const status = calculateProbeStatus(successRate, avgResponseTime);

        return {
          probeId: probe.id,
          successRate,
          avgResponseTime,
          lastRun,
          status,
          source: 'ping'
        } as PingStats;
      } catch (err) {
        // 404 means no data yet for this probe
        console.debug(`No ping data yet for probe ${probe.id}`);
        return null;
      }
    });

    const results = await Promise.all(statsPromises);
    return results.filter(r => r !== null) as PingStats[];
  } catch (err) {
    console.error('Failed to fetch ping stats:', err);
    return [];
  }
}

// Aggregate stats for a probe group
function aggregateGroupStats(group: ProbeGroupByTarget, pingStats: PingStats[]): ProbeGroupStats {
  // Check if this group has any ping or agent probes (AGENT expands to include PING)
  const hasPingProbes = group.probes.some(p => p.type === 'PING');
  const hasAgentProbes = group.probes.some(p => p.type === 'AGENT');

  if (!hasPingProbes && !hasAgentProbes) {
    return {
      hasData: false,
      status: 'unknown',
      isLoading: false
    };
  }

  const groupPingStats = pingStats.filter(stat =>
      group.probes.some(p => p.id === stat.probeId)
  );

  if (groupPingStats.length === 0) {
    return {
      hasData: false,
      status: 'unknown',
      isLoading: false
    };
  }

  // Calculate weighted averages
  const totalSuccessRate = groupPingStats.reduce((sum, stat) => sum + stat.successRate, 0);
  const totalResponseTime = groupPingStats.reduce((sum, stat) => sum + stat.avgResponseTime, 0);
  const avgSuccessRate = totalSuccessRate / groupPingStats.length;
  const avgResponseTime = totalResponseTime / groupPingStats.length;

  // Get the most recent run time
  const lastRun = groupPingStats
      .map(stat => new Date(stat.lastRun))
      .sort((a, b) => b.getTime() - a.getTime())[0]
      .toISOString();

  // Determine overall status (use worst status in group)
  const statuses = groupPingStats.map(s => s.status);
  let overallStatus: 'healthy' | 'warning' | 'critical' | 'unknown' = 'healthy';
  if (statuses.includes('critical')) overallStatus = 'critical';
  else if (statuses.includes('warning')) overallStatus = 'warning';
  else if (statuses.includes('unknown')) overallStatus = 'unknown';

  return {
    lastRun,
    successRate: avgSuccessRate,
    avgResponseTime,
    status: overallStatus,
    hasData: true,
    isLoading: false
  };
}

// Initialize placeholder stats for loading state
function initializeGroupStats(group: ProbeGroupByTarget): ProbeGroupStats {
  // This is just a placeholder while real stats are loading
  return {
    isLoading: true,
    status: 'unknown'
  };
}

function getStatusColor(status?: string): string {
  switch (status) {
    case 'healthy':
      return 'text-success';
    case 'warning':
      return 'text-warning';
    case 'critical':
      return 'text-danger';
    default:
      return 'text-muted';
  }
}

function getStatusIcon(status?: string): string {
  switch (status) {
    case 'healthy':
      return 'bi-check-circle-fill';
    case 'warning':
      return 'bi-exclamation-triangle-fill';
    case 'critical':
      return 'bi-x-circle-fill';
    default:
      return 'bi-question-circle';
  }
}

const router = core.router()

let state = reactive({
  workspace: {} as Workspace & { my_role?: Role },
  probes: [] as Probe[],

  // group-driven UI
  // grouped by target (type-agnostic)
  targetGroups: [] as ProbeGroupByTarget[],
  targetGroupsByKey: {} as Record<string, ProbeGroupByTarget>,
  groupKinds: [] as TargetGroupKind[],

  // reverse-probe groups (probes owned by OTHER agents targeting this one)
  reverseGroups: [] as ProbeGroupByTarget[],

  // Group stats
  groupStats: {} as Record<string, ProbeGroupStats>,
  reverseStats: {} as Record<string, ReversePathStats>,
  pingStats: [] as PingStats[],
  loadingPingStats: true,

  // totals for badges
  totalProbes: 0,
  activeProbes: 0,
  totalTargets: 0,
  totalsByType: {} as Record<string, { probes: number; enabled: number; targets: number }>,

  ready: false,
  agent: {} as Agent,
  agents: [] as Agent[],
  agentNames: {} as Record<number, string>,  // Cache of agent ID → name for target display
  targetAgents: {} as Record<number, Agent>,  // Full agent objects for target status checks
  networkInfo: {} as NetInfoPayload,
  systemInfo: {} as SysInfoPayload,
  systemData: {} as SystemData,
  hasData: false,
  // Pending PIN for uninitialized agents
  pendingPin: '',
  loadingPendingPin: false,
})

// Permissions based on user's role in this workspace
const permissions = computed(() => usePermissions(state.workspace.my_role));

// Real-time data state
const liveUpdating = ref(false);

// Share modal state
const showShareModal = ref(false);
const showVoiceReportModal = ref(false);
const isGeneratingReport = ref(false);
const lastLiveUpdate = ref<Date | null>(null);

// Download voice quality report
async function downloadAgentReport(
  timeRange: number | { from: Date; to: Date },
  sections: string = ""
) {
  isGeneratingReport.value = true;
  try {
    const blob = await AgentService.downloadAgentReport(state.agent.id, timeRange, sections);
    saveBlob(blob, `agent-${state.agent.id}-voice-quality.pdf`);
  } catch (err) {
    console.error("Failed to download agent report:", err);
    toast.error(errorMessage(err, "Failed to download voice quality report. Please try again."));
  } finally {
    isGeneratingReport.value = false;
    showVoiceReportModal.value = false;
  }
}

// Open the live voice report view in the panel. Same modal's "View"
// button routes here so users can preview without triggering a PDF
// download.
function viewLiveAgentReport() {
  showVoiceReportModal.value = false;
  router.push({
    name: 'agentVoiceReport',
    params: { wID: state.workspace.id, aID: state.agent.id },
  });
}

// Get workspace/agent IDs as refs for the WebSocket composable
const workspaceIdRef = computed(() => state.workspace.id);

// WebSocket for real-time updates - subscribe to all probes in workspace (probeId=0)
const { connected: wsConnected, subscribe: wsSubscribe } = useWebSocket({ autoConnect: true });

// Handle real-time probe data updates
function handleLiveProbeData(data: ProbeDataEvent) {
  // Only process data for this agent
  if (data.agent_id !== state.agent.id) return;

  liveUpdating.value = true;
  lastLiveUpdate.value = new Date();

  // Live data means the agent is checked in right now.
  state.agent.last_seen_at = new Date().toISOString();

  // Handle different probe types
  switch (data.type) {
    case 'SYSINFO':
      const sysPayload = data.payload as unknown as SysInfoPayload;
      if (sysPayload) {
        state.systemInfo = sysPayload;
        state.systemData = updateSystemData(sysPayload);
        state.hasData = true;
        loadingState.systemInfo = false;
        // Trigger OUI lookups for MACs
        if (sysPayload.hostInfo?.mac) {
          sysPayload.hostInfo.mac.forEach(mac => getVendorFromMac(mac));
        }
      }
      break;

    case 'NETINFO':
      const netPayload = data.payload as unknown as NetInfoPayload;
      if (netPayload) {
        state.networkInfo = netPayload;
        loadingState.networkInfo = false;
        // Trigger OUI lookups for interface MACs
        if (netPayload.interfaces) {
          netPayload.interfaces.forEach(iface => {
            if (iface.mac) getVendorFromMac(iface.mac);
          });
        }
      }
      break;

    case 'PING':
      // Update ping stats for the relevant probe
      const pingPayload = data.payload as unknown as PingResult;
      if (pingPayload && data.probe_id) {
        const existingIdx = state.pingStats.findIndex(s => s.probeId === data.probe_id);

        // TrafficSim-sourced stats are preferred — don't clobber them with PING
        if (existingIdx >= 0 && state.pingStats[existingIdx].source === 'trafficsim') {
          break;
        }

        const successRate = pingPayload.packets_sent > 0
          ? (pingPayload.packets_recv / pingPayload.packets_sent) * 100
          : 0;
        const avgResponseTime = pingPayload.avg_rtt / 1000000 || 0;
        const newStat: PingStats = {
          probeId: data.probe_id,
          successRate,
          avgResponseTime,
          lastRun: data.created_at,
          status: calculateProbeStatus(successRate, avgResponseTime),
          source: 'ping'
        };

        if (existingIdx >= 0) {
          state.pingStats[existingIdx] = newStat;
        } else {
          state.pingStats.push(newStat);
        }

        // Re-aggregate group stats
        state.targetGroups.forEach(group => {
          const stats = aggregateGroupStats(group, state.pingStats);
          state.groupStats[group.key] = { ...stats, isLoading: false };
        });
      }
      break;

    case 'TRAFFICSIM': {
      // Update the matching direction of a TrafficSim-sourced stat and recombine.
      // Forward rows are reported by this agent, return-path rows by the target
      // agent — both under the same probe ID.
      if (!data.probe_id || data.agent_id == null) break;
      const sample = trafficSimDirectionSample(data.payload as any, data.created_at);
      if (!sample) break;

      const idx = state.pingStats.findIndex(s => s.probeId === data.probe_id);
      const directions = (idx >= 0 && state.pingStats[idx].source === 'trafficsim' && state.pingStats[idx].directions)
        ? { ...state.pingStats[idx].directions }
        : {};
      directions[data.agent_id] = sample;
      const newStat = combineTrafficSimDirections(data.probe_id, directions);

      if (idx >= 0) {
        state.pingStats[idx] = newStat;
      } else {
        state.pingStats.push(newStat);
      }

      // Re-aggregate group stats
      state.targetGroups.forEach(group => {
        const stats = aggregateGroupStats(group, state.pingStats);
        state.groupStats[group.key] = { ...stats, isLoading: false };
      });
      break;
    }
  }

  // Clear the live updating indicator after a short delay
  setTimeout(() => {
    liveUpdating.value = false;
  }, 500);
}

// Subscribe to workspace updates when workspace ID is available
watch(workspaceIdRef, (wsId) => {
  if (wsId) {
    wsSubscribe(wsId, 0, handleLiveProbeData);
  }
}, { immediate: true });

onMounted(async () => {
  let agentID = router.currentRoute.value.params["aID"] as string
  let workspaceID = router.currentRoute.value.params["wID"] as string
  if (!agentID || !workspaceID) return

  // Health score from the controller (non-blocking, refreshed each minute)
  loadControllerHealth(workspaceID, agentID);
  controllerHealthTimer = setInterval(() => loadControllerHealth(workspaceID, agentID), 60_000);

  // Load OUI vendor info for system MACs (non-blocking)
  if (state.systemInfo?.hostInfo?.mac) {
    state.systemInfo.hostInfo.mac.forEach(mac => getVendorFromMac(mac));
  }

  // Load workspace and agent info first (required for page title)
  try {
    const [workspaceRes, agentRes] = await Promise.all([
      WorkspaceService.get(workspaceID),
      AgentService.get(workspaceID, agentID)
    ]);

    state.workspace = workspaceRes as Workspace;
    state.agent = agentRes as Agent;
    loadingState.workspace = false;
    loadingState.agent = false;

    // If agent is not initialized, fetch pending PIN
    if (!state.agent.initialized) {
      state.loadingPendingPin = true;
      try {
        const pinResult = await AgentService.getPendingPin(workspaceID, agentID);
        state.pendingPin = pinResult.pin || '';
      } catch (err) {
        console.debug('No pending PIN available');
      } finally {
        state.loadingPendingPin = false;
      }
    }
  } catch (err) {
    console.error('Failed to load workspace/agent:', err);
    errors.workspace = 'Failed to load workspace';
    errors.agent = 'Failed to load agent';
    loadingState.workspace = false;
    loadingState.agent = false;
  }

  // Load system data in parallel (non-blocking)
  ProbeService.sysInfo(workspaceID, agentID)
      .then(res => {
        let pD = res as ProbeData
        // Guard against empty/null payload (agent offline or no data yet)
        if (!pD?.payload) {
          console.debug('No system info data available (agent may be offline)');
          return;
        }
        state.systemInfo = pD.payload as SysInfoPayload
        state.systemData = updateSystemData(state.systemInfo)
        state.hasData = true
        // Trigger OUI lookups for MACs
        if (state.systemInfo?.hostInfo?.mac) {
          state.systemInfo.hostInfo.mac.forEach(mac => getVendorFromMac(mac));
        }
      })
      .catch(err => {
        console.error('Failed to load system info:', err);
        errors.systemInfo = 'Failed to load system information';
      })
      .finally(() => {
        loadingState.systemInfo = false;
      });

  ProbeService.netInfo(workspaceID, agentID)
      .then(res => {
        let pD = res as ProbeData
        state.networkInfo = pD.payload as NetInfoPayload
        // Trigger OUI lookups for interface MACs
        if (state.networkInfo?.interfaces) {
          state.networkInfo.interfaces.forEach(iface => {
            if (iface.mac) getVendorFromMac(iface.mac);
          });
        }
      })
      .catch(err => {
        console.error('Failed to load network info:', err);
        errors.networkInfo = 'Failed to load network information';
      })
      .finally(() => {
        loadingState.networkInfo = false;
      });

  // Load & group probes
  ProbeService.list(workspaceID, agentID)
      .then(async (res) => {
        const pL = res as Probe[];
        state.probes = pL;

        // Exclude DNS, HTTP, and TLS probes from the normal probe list — they have dedicated tabs
        const nonDnsProbes = pL.filter(p => p.type !== 'DNS' && p.type !== 'HTTP' && p.type !== 'TLS');
        const grouped = groupProbesByTarget(nonDnsProbes, { excludeDefaults: true, excludeServers: true });

        state.targetGroups = grouped.groups;
        state.targetGroupsByKey = grouped.byKey;
        state.groupKinds = grouped.kinds;

        state.totalProbes = grouped.totals.probes;
        state.activeProbes = grouped.totals.enabled;
        state.totalTargets = grouped.totals.targets;
        state.totalsByType = grouped.totals.byType;

        // Initialize loading states for each group
        grouped.groups.forEach(group => {
          state.groupStats[group.key] = initializeGroupStats(group);
        });

        // Lookup agent names and store full agent objects for agent-type groups
        const agentGroups = grouped.groups.filter(g => g.kind === 'agent');
        for (const g of agentGroups) {
          const targetAgentId = Number(g.id);
          if (targetAgentId && !state.agentNames[targetAgentId]) {
            try {
              const targetAgent = await AgentService.get(workspaceID, targetAgentId) as Agent;
              state.agentNames[targetAgentId] = targetAgent.name || `Agent #${targetAgentId}`;
              state.targetAgents[targetAgentId] = targetAgent;
            } catch {
              state.agentNames[targetAgentId] = `Agent #${targetAgentId}`;
            }
          }
        }

        // Fetch ping statistics if there are ping or agent probes
        const hasPingProbes = pL.some(p => p.type === 'PING' || p.type === 'AGENT');
        if (hasPingProbes) {
          state.loadingPingStats = true;
          try {
            const pingStats = await fetchPingStats(workspaceID, agentID, pL);
            state.pingStats = pingStats;

            // Update group stats with real data
            grouped.groups.forEach(group => {
              const stats = aggregateGroupStats(group, pingStats);
              state.groupStats[group.key] = {
                ...stats,
                isLoading: false
              };
            });
          } catch (err) {
            console.error('Failed to load ping statistics:', err);
            // Set all groups to error state
            grouped.groups.forEach(group => {
              state.groupStats[group.key] = {
                isLoading: false,
                hasData: false,
                status: 'unknown'
              };
            });
          } finally {
            state.loadingPingStats = false;
          }
        } else {
          // No ping probes, set all groups to no data
          grouped.groups.forEach(group => {
            state.groupStats[group.key] = {
              isLoading: false,
              hasData: false,
              status: 'unknown'
            };
          });
          state.loadingPingStats = false;
        }
      })
      .catch(err => {
        console.error('Failed to load probes:', err);
        errors.probes = 'Failed to load probes';
        state.loadingPingStats = false;
      })
      .finally(() => {
        loadingState.probes = false;
      });

  // Fetch reverse probes (other agents' AGENT probes targeting this one) in
  // parallel. Failures here MUST NOT block the owned-probe load above, hence a
  // separate .then/.catch chain instead of chaining.
  ProbeService.listReverse(workspaceID, agentID)
      .then((rvList) => {
        state.reverseGroups = groupReverseProbesByOwner(rvList || []);
        void loadReverseStats(state.reverseGroups, agentID);
      })
      .catch(err => {
        console.warn('Failed to load reverse probes:', err);
        state.reverseGroups = [];
      });

  state.ready = true;
})

</script>

<template>
  <div class="container-fluid">
    <AgentHeader
      :agent="state.agent"
      :workspace="state.workspace"
      :permissions="permissions"
      :is-initializing="isInitializing"
      :current-status="currentAgentStatus"
      :ws-connected="wsConnected"
      :live-updating="liveUpdating"
      :is-generating-report="isGeneratingReport"
      @share="showShareModal = true"
      @edit-probes="null"
      @add-probe="null"
      @voice-report="showVoiceReportModal = true"
    />

    <QuickStatsBar
      :loading-state="loadingState"
      :system-info="state.systemInfo"
      :system-data="state.systemData"
      :total-probes="totalProbesCount"
      :target-groups-length="state.targetGroups.length"
      :health-score="agentHealthScore"
      :health-grade="agentHealthGrade"
      :health-status="agentHealthStatus"
      :health-trend="agentHealthTrend"
      :health-summary="agentHealthSummary"
    />


    <!-- What this agent sees: one sentence and a chip per target -->
    <VerdictBanner
      v-if="state.agent.initialized && !loadingState.agent && !loadingState.probes"
      class="mt-3 mb-3"
      :status="targetVerdict.status"
      :headline="targetVerdict.headline"
      :detail="targetVerdict.detail"
      :context="`Measured from ${state.agent.name}${state.agent.location ? ' · ' + state.agent.location : ''}`"
    >
      <ul v-if="allChips.length" class="target-chips" aria-label="Monitored paths">
        <li v-for="c in allChips" :key="c.key">
          <router-link :to="c.to" class="target-chip" :class="`target-chip--${c.status}`">
            <i class="bi" :class="STATUS_ICON[c.status]" aria-hidden="true"></i>
            <span class="target-chip__name">{{ c.label }}</span>
            <span v-if="c.latency" class="target-chip__value">{{ c.latency }}</span>
            <span class="visually-hidden">{{ STATUS_LABEL[c.status] }}</span>
          </router-link>
        </li>
      </ul>
    </VerdictBanner>

    <!-- Error Messages -->
    <div v-if="Object.values(errors).some(e => e !== null)" class="alert alert-warning mt-3">
      <i class="bi bi-exclamation-triangle"></i>
      <strong>Some data could not be loaded:</strong>
      <ul class="mb-0 mt-2">
        <template v-for="(error, key) in errors" :key="key">
          <li v-if="error">{{ error }}</li>
        </template>
      </ul>
    </div>

    <!-- Main Content -->
    <UninitializedState
      v-if="!state.agent.initialized && !loadingState.agent"
      :agent="state.agent"
      :workspace="state.workspace"
      :pending-pin="state.pendingPin"
      :is-loading-pin="state.loadingPendingPin"
    />

    <div v-else class="agent-content">
      <!-- Tab Navigation -->
      <TabBar
        v-model="activeTab"
        id-prefix="agent"
        aria-label="Agent sections"
        :tabs="[
          { id: 'overview', label: 'Overview', icon: 'bi-grid-3x3-gap' },
          { id: 'probes', label: 'Probes', icon: 'bi-diagram-2', badge: loadingState.probes ? null : totalProbesCount },
          { id: 'system', label: 'System', icon: 'bi-cpu' },
          { id: 'dns', label: 'DNS', icon: 'bi-globe2' },
          { id: 'web', label: 'Web', icon: 'bi-globe' },
        ]"
      />

      <!-- OVERVIEW TAB -->
      <OverviewTab
        v-show="activeTab === 'overview'"
        v-bind="tabPanelAttrs('agent', 'overview')"
        :agent="state.agent"
        :workspace-id="state.workspace.id"
        :loading-state="{ systemInfo: loadingState.systemInfo, networkInfo: loadingState.networkInfo }"
        :system-info="state.systemInfo"
        :network-info="state.networkInfo"
        :is-online="isOnline"
        :oui-cache="ouiCache"
      />

      <!-- PROBES TAB -->
      <ProbesTab
        v-show="activeTab === 'probes'"
        v-bind="tabPanelAttrs('agent', 'probes')"
        :loading-probes="loadingState.probes"
        :total-probes="totalProbesCount"
        :target-groups="state.targetGroups"
        :reverse-groups="state.reverseGroups"
        :reverse-stats="state.reverseStats"
        :group-stats="state.groupStats"
        :target-agents="state.targetAgents"
        :agent-names="state.agentNames"
        :workspace-id="state.workspace.id"
        :agent-id="state.agent.id"
      />

      <!-- DNS TAB - Dedicated DNS Monitoring Dashboard -->
      <div v-show="activeTab === 'dns'" class="tab-panel" v-bind="tabPanelAttrs('agent', 'dns')">
        <DnsDashboard
          v-if="state.workspace.id && state.agent.id"
          :workspace-id="String(state.workspace.id)"
          :agent-id="String(state.agent.id)"
        />
      </div>

      <!-- WEB TAB - Dedicated HTTP/TLS Monitoring Dashboard -->
      <div v-show="activeTab === 'web'" class="tab-panel" v-bind="tabPanelAttrs('agent', 'web')">
        <WebDashboard
          v-if="state.workspace.id && state.agent.id"
          :workspace-id="String(state.workspace.id)"
          :agent-id="String(state.agent.id)"
        />
      </div>

      <!-- SYSTEM TAB -->
      <SystemTab
        v-show="activeTab === 'system'"
        v-bind="tabPanelAttrs('agent', 'system')"
        :loading-state="{ systemInfo: loadingState.systemInfo, networkInfo: loadingState.networkInfo, agent: loadingState.agent }"
        :system-info="state.systemInfo"
        :system-data="state.systemData"
        :network-info="state.networkInfo"
        :agent="state.agent"
        :is-online="isOnline"
        :cpu-usage-percent="String(cpuUsagePercent)"
        :memory-usage-percent="String(memoryUsagePercent)"
        :cpu-status-level="cpuStatusLevel"
        :memory-status-level="memoryStatusLevel"
      />
    </div>
  </div>

  <!-- Share Agent Modal -->
  <ShareAgentModal
      v-if="showShareModal && state.agent.id && state.workspace.id"
      :workspace-id="state.workspace.id"
      :agent-id="state.agent.id"
      :agent-name="state.agent.name || 'Agent'"
      @close="showShareModal = false"
  />

  <!-- Voice Report Modal -->
<VoiceReportModal
      v-if="showVoiceReportModal"
      :agent-id="state.agent.id"
      :agent-name="state.agent.name"
      @close="showVoiceReportModal = false"
      @generate="downloadAgentReport"
      @view="viewLiveAgentReport"
  />
</template>

<style scoped>
/* .agent-content already spaces its children; the tab bar's own margin doubled it. */
.agent-content > .nw-tabs { margin-bottom: 0; }

/* Target chips inside the "what this agent sees" banner */
.target-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin: 0.75rem 0 0;
  padding: 0;
  list-style: none;
}
.target-chip {
  --tone: var(--nw-status-unknown-fg);
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.25rem 0.625rem;
  border: 1px solid var(--nw-border);
  border-radius: 999px;
  background: var(--nw-surface-sunken);
  color: var(--nw-text);
  font-size: 0.8rem;
  text-decoration: none;
}
.target-chip:hover { border-color: var(--nw-border-strong); background: var(--nw-surface-hover); }
.target-chip:focus-visible { outline: 2px solid var(--nw-accent-ring); outline-offset: 1px; }
.target-chip .bi { color: var(--tone); }
.target-chip--healthy { --tone: var(--nw-status-healthy-fg); }
.target-chip--degraded { --tone: var(--nw-status-degraded-fg); }
.target-chip--critical { --tone: var(--nw-status-critical-fg); }
.target-chip__name { font-weight: 600; }
.target-chip__value { color: var(--nw-text-muted); font-variant-numeric: tabular-nums; }

/* Loading States */
.skeleton {
  position: relative;
  overflow: hidden;
}

.skeleton-text {
  display: inline-block;
  background: var(--nw-surface-active);
  border-radius: 4px;
  position: relative;
  overflow: hidden;
}

.skeleton-text::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

.skeleton-box {
  background: var(--nw-surface-active);
  position: relative;
  overflow: hidden;
}

.skeleton-box::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

@keyframes skeleton-shimmer {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(100%);
  }
}

.probe-title-skeleton {
  width: 150px;
  height: 20px;
  margin-bottom: 0.5rem;
}

.probe-type-skeleton {
  width: 60px;
  height: 18px;
}

.probe-stat-skeleton {
  width: 80px;
  height: 16px;
}

.stat-item.loading .stat-value {
  min-width: 60px;
}

.info-card.loading .info-value .skeleton-text {
  float: right;
}

.mac-item.skeleton {
  background: transparent;
}

/* Status Badge */
.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.375rem 0.875rem;
  border-radius: 999px;
  font-size: 0.875rem;
  font-weight: 500;
}

.status-badge.online {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy-fg);
}

.status-badge.stale {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
}

.status-badge.offline {
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical-fg);
}

.status-badge.loading {
  background: var(--nw-status-unknown-soft);
  color: var(--nw-text-muted);
}

.status-badge.live {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy-fg);
  transition: all 0.3s ease;
}

.status-badge.live.pulse {
  background: var(--nw-status-healthy);
  color: white;
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--nw-status-healthy) 30%, transparent);
}

.status-badge.live i {
  font-size: 0.75rem;
}

@keyframes live-pulse {
  0% { box-shadow: 0 0 0 0 color-mix(in srgb, var(--nw-status-healthy) 40%, transparent); }
  70% { box-shadow: 0 0 0 8px transparent; }
  100% { box-shadow: 0 0 0 0 transparent; }
}

.status-badge i {
  font-size: 0.5rem;
}

/* Mobile-first Quick Stats */
.quick-stats {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 0.75rem;
  margin-bottom: 1.5rem;
}

@media (min-width: 640px) {
  .quick-stats {
    grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
    gap: 1rem;
  }
}

.stat-item {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  padding: 1rem;
  display: flex;
  align-items: center;
  gap: 0.75rem;
  transition: all 0.2s;
}

@media (min-width: 640px) {
  .stat-item {
    padding: 1.25rem;
    gap: 1rem;
  }
}

.stat-item:hover:not(.loading) {
  transform: translateY(-2px);
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
}

@media (prefers-reduced-motion: reduce) {
  .stat-item:hover:not(.loading) {
    transform: none;
  }
}

.stat-icon {
  width: 3rem;
  height: 3rem;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.5rem;
}

.stat-icon.cpu {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.stat-icon.memory {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

.stat-icon.network {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded);
}

.stat-icon.uptime {
  background: var(--nw-status-blocked-soft);
  color: var(--nw-status-blocked);
}

.stat-content {
  flex: 1;
}

.stat-value {
  font-size: 1.5rem;
  font-weight: 700;
  color: var(--nw-text);
  line-height: 1;
}

.stat-label {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  margin-top: 0.25rem;
}

/* Content Sections */
.agent-content {
  display: flex;
  flex-direction: column;
  gap: 1.5rem;
}

.content-section {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 8px;
  overflow: hidden;
}

.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 1.25rem;
  border-bottom: 1px solid var(--nw-border);
}

.section-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  color: var(--nw-text);
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.section-title i {
  color: var(--nw-text-muted);
}

/* Content Sections */
.agent-content {
  display: flex;
  flex-direction: column;
  gap: 1.5rem;
}

.content-section {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  overflow: hidden;
}

.section-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 1rem;
  border-bottom: 1px solid var(--bs-border-color);
  background: var(--bs-tertiary-bg);
  flex-wrap: wrap;
  gap: 0.75rem;
}

@media (min-width: 640px) {
  .section-header {
    padding: 1.25rem;
  }
}

.section-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  color: var(--bs-body-color);
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.section-title i {
  color: var(--bs-secondary-color);
}

/* Probes Grid - mobile first (defined in responsive section above) */
.probe-card {
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  transition: all 0.2s;
  overflow: hidden;
  background: var(--bs-body-bg);
}

.probe-card:hover:not(.skeleton) {
  border-color: var(--nw-accent);
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
  transform: translateY(-2px);
}

.probe-card.has-issues {
  border-color: var(--nw-status-critical-soft);
  background: var(--nw-status-critical-soft);
}

.probe-card.has-issues:hover {
  border-color: var(--nw-status-critical);
}

.probe-link {
  display: flex;
  align-items: flex-start;
  gap: 1rem;
  padding: 1rem;
  text-decoration: none;
  color: inherit;
  min-height: 120px;
}

.probe-header {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 0.5rem;
}

.probe-icon {
  width: 2.5rem;
  height: 2.5rem;
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.125rem;
}

.probe-status {
  font-size: 0.875rem;
}

.probe-content {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.probe-title {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
  color: var(--nw-text);
  line-height: 1.4;
}

.probe-types {
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem;
}

.probe-type-badge {
  display: inline-block;
  padding: 0.125rem 0.5rem;
  background: var(--nw-status-unknown-soft);
  color: var(--nw-text-muted);
  border-radius: 4px;
  font-size: 0.75rem;
  font-weight: 500;
}

.probe-type-badge.inactive {
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical-fg);
}

.probe-stats {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
  margin-top: 0.5rem;
}

.probe-stat {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.813rem;
  color: var(--nw-text-muted);
}

.probe-stat i {
  font-size: 0.75rem;
  width: 1rem;
}

.probe-arrow {
  color: var(--nw-text-subtle);
  margin-top: 0.25rem;
}

/* Info Grid */
.info-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(350px, 1fr));
  gap: 1.5rem;
}

.info-card {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 8px;
  overflow: hidden;
}

.card-header {
  padding: 1.25rem;
  border-bottom: 1px solid var(--nw-border);
  background: var(--nw-surface-sunken);
}

.card-title {
  margin: 0;
  font-size: 1rem;
  font-weight: 600;
  color: var(--nw-text);
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.card-title i {
  color: var(--nw-text-muted);
}

.card-content {
  padding: 1.25rem;
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.card-footer {
  padding: 1rem 1.25rem;
  border-top: 1px solid var(--nw-border);
  background: var(--nw-surface-sunken);
}

/* Info Rows */
.info-row {
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 1rem;
}

.info-label {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  font-weight: 500;
  min-width: 120px;
}

.info-value {
  font-size: 0.875rem;
  color: var(--nw-text);
  font-family: monospace;
  text-align: right;
  flex: 1;
}

/* Resource Meters */
.resource-meter {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.resource-header {
  display: flex;
  justify-content: space-between;
  font-size: 0.875rem;
  font-weight: 500;
}

.progress {
  height: 0.5rem;
  background: var(--nw-surface-hover);
  border-radius: 999px;
  overflow: hidden;
}

.progress-bar {
  height: 100%;
  transition: width 0.3s ease;
}

.resource-details {
  display: flex;
  justify-content: space-between;
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

/* Memory Details */
.memory-details {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  margin-top: 0.5rem;
}

.detail-row {
  display: flex;
  justify-content: space-between;
  font-size: 0.813rem;
  padding: 0.25rem 0;
}

/* MAC List */
.mac-list {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  margin-top: 0.75rem;
}

.mac-item {
  padding: 0.5rem;
  background: var(--nw-surface-sunken);
  border-radius: 6px;
}

.mac-address {
  font-family: monospace;
  font-size: 0.875rem;
  color: var(--nw-text);
  margin-bottom: 0.25rem;
}

.mac-vendor {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

/* Empty State */
.empty-state {
  text-align: center;
  padding: 4rem 2rem;
  color: var(--nw-text-muted);
}

.empty-state i {
  font-size: 3rem;
  margin-bottom: 1rem;
  display: block;
}

.empty-state h5 {
  color: var(--nw-text);
  margin-bottom: 0.5rem;
}

.empty-state p {
  margin-bottom: 1.5rem;
}

/* Alert */
.alert {
  display: flex;
  align-items: flex-start;
  gap: 0.75rem;
}

.alert i {
  margin-top: 0.125rem;
}

.alert ul {
  padding-left: 1.25rem;
}

/* Text utilities */
.text-muted {
  color: var(--nw-text-muted);
}

.text-success {
  color: var(--nw-status-healthy);
}

.text-warning {
  color: var(--nw-status-degraded);
}

.text-danger {
  color: var(--nw-status-critical);
}

/* Mobile-first Responsive Adjustments */

/* Info grid - single column on mobile */
.info-grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: 1rem;
}

@media (min-width: 768px) {
  .info-grid {
    grid-template-columns: repeat(auto-fit, minmax(350px, 1fr));
    gap: 1.5rem;
  }
}

/* Probes grid - mobile first */
.probes-grid {
  display: grid;
  grid-template-columns: 1fr;
  gap: 1rem;
  padding: 1rem;
}

@media (min-width: 640px) {
  .probes-grid {
    grid-template-columns: repeat(2, 1fr);
    padding: 1.25rem;
  }
}

@media (min-width: 1024px) {
  .probes-grid {
    grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  }
}

/* Info rows - stack on mobile */
.info-row {
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

@media (min-width: 640px) {
  .info-row {
    flex-direction: row;
    justify-content: space-between;
    align-items: flex-start;
    gap: 1rem;
  }
}

.info-label {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  font-weight: 500;
  min-width: auto;
}

@media (min-width: 640px) {
  .info-label {
    min-width: 120px;
  }
}

.info-value {
  font-size: 0.875rem;
  color: var(--nw-text);
  font-family: monospace;
  text-align: left;
  flex: 1;
}

@media (min-width: 640px) {
  .info-value {
    text-align: right;
  }
}

/* Mobile-specific adjustments */
@media (max-width: 576px) {
  .quick-stats {
    grid-template-columns: 1fr;
  }

  .stat-item {
    padding: 0.875rem;
  }
  
  .progress-ring-container {
    width: 56px;
    height: 56px;
  }
  
  .ring-icon {
    font-size: 1rem;
  }
}

/* Spin Animation for Bootstrap Icons */
.spin-animation {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* ========================================
   ENHANCED COMPONENTS
   ======================================== */

/* Circular Progress Ring */
.progress-ring-container {
  position: relative;
  width: 68px;
  height: 68px;
  flex-shrink: 0;
}

.progress-ring {
  transform: rotate(-90deg);
}

.progress-ring-bg {
  stroke: var(--nw-surface-active);
}

.progress-ring-fill {
  stroke-linecap: round;
  transition: stroke-dashoffset 0.5s ease;
}

.progress-ring-fill.healthy {
  stroke: var(--nw-status-healthy);
}

.progress-ring-fill.warning {
  stroke: var(--nw-status-degraded);
}

.progress-ring-fill.critical {
  stroke: var(--nw-status-critical);
}

.ring-icon {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  font-size: 1.25rem;
  color: var(--nw-text-muted);
}

/* Glassmorphism Stat Items */
.stat-item.glass {
  background: color-mix(in srgb, var(--nw-surface) 90%, transparent);
  backdrop-filter: blur(10px);
  border: 1px solid rgba(255, 255, 255, 0.3);
}

.stat-item.status-healthy {
  border-left: 3px solid var(--nw-status-healthy);
}

.stat-item.status-warning {
  border-left: 3px solid var(--nw-status-degraded);
}

.stat-item.status-critical {
  border-left: 3px solid var(--nw-status-critical);
}

/* Stat Breakdown */
.stat-breakdown {
  display: flex;
  gap: 0.75rem;
  margin-top: 0.25rem;
  font-size: 0.75rem;
  color: var(--nw-text-subtle);
}

/* Large Stat Icon */
.stat-icon-large {
  width: 68px;
  height: 68px;
  border-radius: 12px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.75rem;
  flex-shrink: 0;
  position: relative;
}

.stat-icon-large.probes {
  background: linear-gradient(135deg, var(--nw-status-degraded-soft), color-mix(in srgb, var(--nw-status-degraded) 28%, transparent));
  color: var(--nw-status-degraded-fg);
}

.stat-icon-large.uptime {
  background: linear-gradient(135deg, var(--nw-status-blocked-soft), color-mix(in srgb, var(--nw-status-blocked) 24%, transparent));
  color: var(--nw-status-blocked-fg);
}

.stat-badge {
  position: absolute;
  bottom: -4px;
  right: -4px;
  background: var(--nw-status-healthy);
  color: white;
  font-size: 0.625rem;
  padding: 0.125rem 0.375rem;
  border-radius: 999px;
  font-weight: 600;
}

.uptime-value {
  font-size: 1.25rem;
}

/* Copy Button */
.copy-btn {
  background: none;
  border: none;
  padding: 0.25rem 0.5rem;
  cursor: pointer;
  color: var(--nw-text-subtle);
  border-radius: 4px;
  transition: all 0.2s;
}

.copy-btn:hover {
  background: var(--nw-surface-hover);
  color: var(--nw-accent);
}

.copy-btn.copied {
  color: var(--nw-status-healthy);
}

/* Info Value with Copy */
.info-value-with-copy {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  justify-content: flex-end;
}

.ip-value {
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.875rem;
}

/* IP Chips */
.ip-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  justify-content: flex-end;
}

.ip-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.25rem 0.625rem;
  background: var(--ip-chip-bg, var(--nw-status-unknown-soft));
  color: var(--ip-chip-color, var(--nw-text));
  border-radius: 999px;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.75rem;
  cursor: pointer;
  transition: all 0.2s;
}

.ip-chip:hover {
  background: var(--nw-surface-active);
}

.ip-chip.copied {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy-fg);
}

.ip-chip i {
  font-size: 0.625rem;
  opacity: 0.5;
}

.ip-chip.copied i {
  opacity: 1;
}

/* Connection Status */
.connection-status {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.75rem;
}

.status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  animation: pulse-dot 2s ease-in-out infinite;
}

.status-dot.online {
  background: var(--nw-status-healthy);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--nw-status-healthy) 20%, transparent);
}

.status-dot.offline {
  background: var(--nw-status-critical);
  animation: none;
}

.status-text {
  color: var(--nw-text-muted);
  font-weight: 500;
}

@keyframes pulse-dot {
  0%, 100% { transform: scale(1); opacity: 1; }
  50% { transform: scale(1.1); opacity: 0.8; }
}

/* Refresh Indicator */
.refresh-indicator {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  font-size: 0.75rem;
  color: var(--nw-text-subtle);
}

/* Enhanced Resource Meter */
.resource-meter.enhanced {
  padding: 0.75rem;
  background: var(--nw-surface-sunken);
  border-radius: 8px;
  margin-bottom: 0.75rem;
}

.resource-meter.enhanced .resource-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 0.5rem;
}

.resource-label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-weight: 500;
  color: var(--nw-text);
}

.resource-label i {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
}

.resource-value {
  font-weight: 600;
  font-size: 1rem;
}

.status-healthy { color: var(--nw-status-healthy); }
.status-warning { color: var(--nw-status-degraded); }
.status-critical { color: var(--nw-status-critical); }

/* Gradient Progress Bar */
.progress-bar-container {
  margin-bottom: 0.5rem;
}

.progress.gradient {
  height: 8px;
  border-radius: 4px;
  background: var(--nw-surface-active);
  overflow: hidden;
}

.progress.gradient .progress-bar {
  height: 100%;
  border-radius: 4px;
  transition: width 0.5s ease, background 0.3s ease;
}

.progress.gradient .progress-bar.healthy {
  background: linear-gradient(90deg, var(--nw-status-healthy), color-mix(in srgb, var(--nw-status-healthy) 70%, white));
}

.progress.gradient .progress-bar.warning {
  background: linear-gradient(90deg, var(--nw-status-degraded), color-mix(in srgb, var(--nw-status-degraded) 70%, white));
}

.progress.gradient .progress-bar.critical {
  background: linear-gradient(90deg, var(--nw-status-critical), color-mix(in srgb, var(--nw-status-critical) 70%, white));
}

/* Resource Breakdown */
.resource-breakdown {
  display: flex;
  gap: 1rem;
  font-size: 0.75rem;
}

.breakdown-item {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.breakdown-label {
  color: var(--nw-text-subtle);
}

.breakdown-value {
  color: var(--nw-text);
  font-weight: 500;
}

/* OS Info Styling */
.os-value {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  justify-content: flex-end;
}

.os-icon {
  font-size: 1.125rem;
  color: var(--nw-text-muted);
}

.arch-badge {
  display: inline-block;
  padding: 0.125rem 0.5rem;
  background: var(--nw-status-unknown-soft);
  border-radius: 4px;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.75rem;
}

/* Environment Badge */
.env-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.25rem 0.625rem;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 500;
}

.env-badge.physical {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy-fg);
}

.env-badge.virtual {
  background: var(--nw-accent-soft);
  color: var(--nw-accent-fg);
}

/* Location Link */
.location-link {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  color: var(--nw-accent);
  text-decoration: none;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.75rem;
}

.location-link:hover {
  text-decoration: underline;
}

/* Footer Subtle */
.card-footer.subtle {
  background: var(--nw-surface-sunken);
  border-top: 1px solid var(--nw-border);
  padding: 0.75rem 1rem;
}

.footer-info {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.75rem;
  color: var(--nw-text-subtle);
}

/* Interface Cards */
.interfaces-content {
  padding: 0.75rem;
}

.interfaces-list {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.interface-item {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.75rem;
  background: var(--nw-surface-sunken);
  border-radius: 8px;
  cursor: pointer;
  transition: all 0.2s;
}

.interface-item:hover {
  background: var(--nw-surface-hover);
}

.interface-item.copied {
  background: var(--nw-status-healthy-soft);
}

.interface-icon {
  width: 40px;
  height: 40px;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.125rem;
  flex-shrink: 0;
}

.interface-icon.ethernet {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.interface-icon.wifi {
  background: var(--nw-status-healthy-soft);
  color: var(--nw-status-healthy);
}

.interface-icon.loopback {
  background: var(--nw-status-unknown-soft);
  color: var(--nw-text-muted);
}

.interface-icon.virtual {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
}

.interface-icon.vpn {
  background: var(--nw-status-blocked-soft);
  color: var(--nw-status-blocked-fg);
}

.interface-icon.other {
  background: var(--nw-status-unknown-soft);
  color: var(--nw-text-muted);
}

.interface-info {
  flex: 1;
  min-width: 0;
}

.interface-name {
  font-weight: 600;
  color: var(--nw-text);
  font-size: 0.875rem;
}

.interface-mac {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.125rem;
}

.interface-mac code {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
  background: none;
  padding: 0;
}

.vendor-name {
  font-size: 0.75rem;
  color: var(--nw-text-subtle);
}

.copy-indicator {
  color: var(--nw-text-subtle);
  font-size: 0.875rem;
}

.interface-item.copied .copy-indicator {
  color: var(--nw-status-healthy);
}

.empty-interfaces {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 0.5rem;
  padding: 2rem;
  color: var(--nw-text-subtle);
}

.empty-interfaces i {
  font-size: 1.5rem;
}

/* Enhanced Interface Display */
.p11-interfaces .interface-item.p11 {
  padding: 0.875rem;
  border-radius: 0.5rem;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
}

.interface-item.p11.is-default {
  background: linear-gradient(135deg, var(--nw-accent-soft), var(--nw-status-blocked-soft));
  border-color: color-mix(in srgb, var(--nw-accent) 30%, transparent);
}

.interface-details {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 0.25rem;
}

.interface-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.interface-ips {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

.ip-badge {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
  padding: 0.125rem 0.375rem;
  border-radius: 0.25rem;
  font-family: monospace;
}

.interface-gateway {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

/* Routing Table Styles */
.routes-content {
  padding: 0;
  overflow-x: auto;
}

.routes-table {
  width: 100%;
  min-width: 400px;
  font-size: 0.8125rem;
  border-collapse: collapse;
}

.routes-table th,
.routes-table td {
  padding: 0.5rem 0.75rem;
  text-align: left;
  border-bottom: 1px solid var(--nw-border);
}

.routes-table th {
  background: var(--nw-surface-sunken);
  font-weight: 600;
  color: var(--nw-text-muted);
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.routes-table tr.default-route {
  background: var(--nw-accent-soft);
}

.routes-table code {
  background: var(--nw-surface-hover);
  padding: 0.125rem 0.25rem;
  border-radius: 0.25rem;
  font-size: 0.75rem;
}

.routes-more {
  padding: 0.5rem 0.75rem;
  text-align: center;
  color: var(--nw-text-subtle);
  font-size: 0.75rem;
  background: var(--nw-surface-sunken);
}

/* Light Mode Improvements for Interface Display */
.p11-interfaces .interface-item.p11 {
  padding: 0.875rem;
  border-radius: 0.5rem;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
}

.interface-item.p11.is-default {
  background: linear-gradient(135deg, var(--nw-accent-soft), var(--nw-status-blocked-soft));
  border-color: color-mix(in srgb, var(--nw-accent) 25%, transparent);
}

.interface-name {
  font-weight: 600;
  color: var(--nw-text);
}

.interface-mac code {
  color: var(--nw-text);
  background: var(--nw-surface-hover);
  padding: 0.125rem 0.25rem;
  border-radius: 0.25rem;
}

.vendor-name {
  color: var(--nw-text-muted);
}

.ip-badge {
  background: var(--nw-accent-soft);
  color: var(--nw-accent-fg);
  padding: 0.125rem 0.5rem;
  border-radius: 0.25rem;
  font-family: 'JetBrains Mono', monospace;
  font-size: 0.75rem;
}

.interface-gateway {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

.routes-table th {
  background: var(--nw-surface-sunken);
  color: var(--nw-text-muted);
}

.routes-table td {
  color: var(--nw-text);
}

.routes-table code {
  background: var(--nw-surface-hover);
  color: var(--nw-accent-fg);
}

/* Enhanced card styling */
.info-card.enhanced {
  overflow: hidden;
}

.info-card.enhanced .card-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
}

.info-label i {
  margin-right: 0.5rem;
  color: var(--nw-text-subtle);
  font-size: 0.875rem;
}

/* ========================================
   DARK MODE STYLES
   Colours come from --nw-* tokens, which switch with the theme. The rules
   left here exist because the light rule reads a Bootstrap variable
   (--bs-body-bg is the page background, not a card surface), or because
   dark mode needs a different treatment.
   ======================================== */

[data-theme="dark"] .stat-item {
  background: var(--nw-surface);
}

[data-theme="dark"] .stat-item:hover:not(.loading) {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.3);
}

/* Restated: the dark .stat-item rule above ties on specificity and comes later */
[data-theme="dark"] .stat-item.glass {
  background: color-mix(in srgb, var(--nw-surface) 90%, transparent);
  border-color: var(--nw-border);
}

[data-theme="dark"] .content-section {
  background: var(--nw-surface);
}

[data-theme="dark"] .probe-card {
  background: var(--nw-surface);
}

[data-theme="dark"] .probe-card:hover:not(.skeleton) {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.3);
}

/* Restated: the dark .probe-card rule above ties on specificity and comes later */
[data-theme="dark"] .probe-card.has-issues {
  border-color: var(--nw-status-critical-soft);
  background: var(--nw-status-critical-soft);
}

[data-theme="dark"] .skeleton-text::after {
  background: linear-gradient(90deg, transparent, rgba(255, 255, 255, 0.1), transparent);
}

[data-theme="dark"] hr {
  border-color: var(--nw-border);
}
</style>

<!-- Unscoped dark mode overrides for agent view cards -->
<style>
[data-theme="dark"] .resource-meter.enhanced {
  background: var(--nw-surface) !important;
}

[data-theme="dark"] .resource-label {
  color: var(--nw-text) !important;
}

[data-theme="dark"] .progress.gradient {
  background: var(--nw-surface-active) !important;
}

[data-theme="dark"] .resource-breakdown {
  background: transparent !important;
}

[data-theme="dark"] .breakdown-label {
  color: var(--nw-text-muted) !important;
}

[data-theme="dark"] .breakdown-value {
  color: var(--nw-text) !important;
}

[data-theme="dark"] .resource-value {
  color: var(--nw-text) !important;
}

[data-theme="dark"] .memory-details {
  background: var(--nw-surface) !important;
}

[data-theme="dark"] .memory-details .detail-row {
  color: var(--nw-text) !important;
  border-color: var(--nw-border) !important;
}

[data-theme="dark"] .interface-item {
  background: var(--nw-surface) !important;
}

[data-theme="dark"] .interface-item:hover {
  background: var(--nw-surface-active) !important;
}

/* Architecture and Environment badges */
[data-theme="dark"] .arch-badge {
  background: var(--nw-surface-active) !important;
  color: var(--nw-text) !important;
}

[data-theme="dark"] .env-badge {
  background: var(--nw-surface-active) !important;
  color: var(--nw-text) !important;
}

[data-theme="dark"] .env-badge.physical {
  background: var(--nw-status-healthy-soft) !important;
  color: var(--nw-status-healthy) !important;
}

[data-theme="dark"] .env-badge.virtual {
  background: var(--nw-accent-soft) !important;
  color: var(--nw-accent) !important;
}

/* OS icon and value */
[data-theme="dark"] .os-icon {
  color: var(--nw-accent) !important;
}

[data-theme="dark"] .os-value {
  color: var(--nw-text) !important;
}

[data-theme="dark"] .os-value small {
  color: var(--nw-text-muted) !important;
}

/* Dark Mode Overrides for Interface Display */
[data-theme="dark"] .p11-interfaces .interface-item.p11 {
  background: rgba(255, 255, 255, 0.05) !important;
  border-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .interface-item.p11.is-default {
  background: linear-gradient(135deg, color-mix(in srgb, var(--nw-accent) 20%, transparent), color-mix(in srgb, var(--nw-status-blocked) 15%, transparent)) !important;
  border-color: color-mix(in srgb, var(--nw-accent) 40%, transparent) !important;
}

[data-theme="dark"] .interface-name {
  color: var(--nw-text) !important;
}

[data-theme="dark"] .interface-mac code {
  color: var(--nw-text) !important;
  background: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .vendor-name {
  color: var(--nw-text-muted) !important;
}

[data-theme="dark"] .interface-ips {
  color: var(--nw-text-muted) !important;
}

[data-theme="dark"] .ip-badge {
  background: color-mix(in srgb, var(--nw-accent) 25%, transparent) !important;
  color: var(--nw-accent-fg) !important;
}

[data-theme="dark"] .interface-gateway {
  color: var(--nw-text-muted) !important;
}

[data-theme="dark"] .routes-table th {
  background: rgba(255, 255, 255, 0.05) !important;
  color: var(--nw-text-muted) !important;
  border-bottom-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .routes-table td {
  color: var(--nw-text) !important;
  border-bottom-color: rgba(255, 255, 255, 0.05) !important;
}

[data-theme="dark"] .routes-table tr.default-route {
  background: color-mix(in srgb, var(--nw-accent) 15%, transparent) !important;
}

[data-theme="dark"] .routes-table code {
  background: rgba(255, 255, 255, 0.1) !important;
  color: var(--nw-accent-fg) !important;
}

[data-theme="dark"] .routes-more {
  color: var(--nw-text-subtle) !important;
  background: rgba(255, 255, 255, 0.02) !important;
}

/* Agent Tabs */
.tab-panel { animation: fade-in 0.2s ease-out; }
@keyframes fade-in { from { opacity: 0; transform: translateY(4px); } to { opacity: 1; transform: translateY(0); } }

/* Overview Stats */
.overview-stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 1rem; margin-bottom: 1.5rem; }
.stat-card { display: flex; align-items: center; gap: 0.75rem; padding: 1rem; background: var(--bs-body-bg); border: 1px solid var(--bs-border-color); border-radius: 12px; transition: all 0.2s; }
.stat-card:hover { transform: translateY(-2px); box-shadow: 0 4px 12px rgba(0,0,0,0.08); }
.stat-card.online { border-left: 3px solid var(--bs-success); }
.stat-card.offline { border-left: 3px solid var(--bs-danger); }
.stat-icon { width: 40px; height: 40px; display: flex; align-items: center; justify-content: center; background: var(--bs-secondary-bg); border-radius: 10px; color: var(--bs-primary); font-size: 1.25rem; }
.stat-card.online .stat-icon { background: rgba(var(--bs-success-rgb), 0.1); color: var(--bs-success); }
.stat-card.offline .stat-icon { background: rgba(var(--bs-danger-rgb), 0.1); color: var(--bs-danger); }
.stat-info { display: flex; flex-direction: column; min-width: 0; }
.stat-value { font-weight: 600; font-size: 0.95rem; color: var(--bs-body-color); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.stat-label { font-size: 0.75rem; color: var(--bs-secondary-color); text-transform: uppercase; letter-spacing: 0.5px; }

@media (max-width: 640px) { .overview-stats { grid-template-columns: repeat(2, 1fr); } }
</style>