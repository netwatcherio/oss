<script lang="ts" setup>
import {nextTick, onMounted, onUnmounted, reactive, ref, watch, computed} from "vue";
import core from "@/core";
import type {Agent, MtrResult, PingResult, Probe, ProbeData, ProbeType, TrafficSimResult, Workspace,} from "@/types";
import Title from "@/components/Title.vue";
import {AsciiTable3} from "@/lib/ascii-table3/ascii-table3";
import LatencyGraph from "@/components/PingGraph.vue";
import TrafficSimGraph from "@/components/TrafficSimGraph.vue";
import MosGraph from "@/components/MosGraph.vue";
import NetworkMap from "@/components/NetworkMap.vue";
import MtrTable from "@/components/MtrTable.vue";
import MtrSummary from "@/components/MtrSummary.vue";
import MtrDetailModal from "@/components/MtrDetailModal.vue";
import ProbeAnalysisView from "@/components/analysis/ProbeAnalysisView.vue";
import ProbeHealthPopup from "@/components/analysis/ProbeHealthPopup.vue";
import ServiceResults from "@/components/ServiceResults.vue";
import StateBlock from "@/components/ui/StateBlock.vue";
import VueDatePicker from '@vuepic/vue-datepicker';
import '@vuepic/vue-datepicker/dist/main.css';
import { themeService } from '@/services/themeService';
import { toast } from "@/composables/useToast";
import { useServiceData } from "@/composables/useServiceData";
import { isServiceType, targetTitle } from "@/utils/serviceResults";

// NEW: API services wired to your new endpoints
import {AgentService, ProbeDataService, ProbeService, WorkspaceService} from "@/services/apiService";
import {findMatchingProbesByProbeId, findProbesByInitialTarget, pairProbeIds} from "@/utils/probeGrouping";
import {addProbeDataUnique, addProbeDataUniqueMany, memoByRows} from "@/utils/probeData";
import ProbeVerdict from "@/components/ProbeVerdict.vue";
import ChartRangeBar from "@/components/ChartRangeBar.vue";
import { bucketSecFor, clampRange, planLoad, sameRange, type LoadedWindow, type TimeRange } from "@/utils/timeRange";
import {PROBE_TYPES, VOICE_QUALITY_WHAT, describeProbes} from "@/utils/metricGuide";

// WebSocket for real-time updates
import { useProbeSubscription, type ProbeDataEvent } from "@/composables/useWebSocket";

// Ref for active tab to trigger NetworkMap updates
const activeTabIndex = ref(0);

// Theme detection for date picker
const isDark = ref(themeService.getTheme() === 'dark');

// Modal state for MTR detail view
const showMtrModal = ref(false);
const showAnalysisModal = ref(false);
const selectedNode = ref<{ id: string; hostname?: string; ip?: string; hopNumber: number } | null>(null);

const onNodeSelect = (node: any) => {
  selectedNode.value = node;
  showMtrModal.value = true;
};

const closeMtrModal = () => {
  showMtrModal.value = false;
  selectedNode.value = null;
  state.selectedMtrData = [];  // Clear so modal falls back to state.mtrData for non-AGENT
};

// Reactive state to hold parsed groups and UI data
const state = reactive({
  probes: [] as Probe[],
  workspace: {} as Workspace,
  agent: {} as Agent,
  similarProbes: [] as Probe[],
  // Parsed ProbeData by type
  pingData: [] as ProbeData[],
  probe: {} as Probe,
  mtrData: [] as ProbeData[],
  rperfData: [] as ProbeData[],
  trafficSimData: [] as ProbeData[],
  probeData: [] as ProbeData[],
  // Additional sections from AgentProbe
  availableTargets: [] as Array<{agent:string,group:string}>,
  summary: {
    totalDataPoints: 0,
    reportingAgents: [] as string[],
    targetAgents: [] as string[],
    probeTypes: [] as string[],
    dataCountByType: {} as Record<string,number>
  },
  timeRange: [new Date(Date.now() - 3*60*60*1000), new Date()] as [Date, Date],
  title: "",
  ready: false,
  loading: true,
  probeAgent: {} as Agent,
  table: {} as string,
  pingGraph: {} as any,
  target: "" as string,
  checks: [] as Probe[],
  // New state for agent probe groupings
  agentPairData: [] as Array<{
    direction: 'forward' | 'reverse',
    probeId: number,
    sourceAgentId: number,
    targetAgentId: number,
    sourceAgentName: string,
    targetAgentName: string,
    pingData: ProbeData[],
    mtrData: ProbeData[],
    trafficSimData: ProbeData[],
    rperfData: ProbeData[]
  }>,
  isAgentProbe: false,
  reciprocalProbe: null as Probe | null,  // The reverse AGENT probe if it exists
  selectedDirection: 0 as number,  // Index of selected direction tab
  selectedMtrData: [] as ProbeData[],  // MTR data for modal display (used by AGENT probe View All)
  rawGroups: {} as any,
  aggregationBucketSec: 0,  // Current aggregation bucket size (0 = no aggregation)
  // Per-type loading states for independent reload
  loadingPing: false,
  loadingMtr: false,
  loadingTrafficSim: false,
});

// Pagination state for MTR results
const mtrPage = ref(1);
const mtrPageSize = 10;
const agentMtrPages = reactive<Record<number, number>>({});  // Per-agent-pair pagination

const getPaginatedMtrResults = (mtrData: ProbeData[], page: number) => {
  const notable = getNotableMtrResults(mtrData);
  const start = (page - 1) * mtrPageSize;
  const end = page * mtrPageSize;
  return {
    items: notable.slice(start, end),  // Show only current page
    total: notable.length,
    currentPage: page,
    totalPages: Math.ceil(notable.length / mtrPageSize),
    hasNext: end < notable.length,
    hasPrev: page > 1
  };
};

const goToMtrPage = (page: number, pairIndex?: number) => {
  if (pairIndex !== undefined) {
    agentMtrPages[pairIndex] = page;
  } else {
    mtrPage.value = page;
  }
};

const router = core.router();

// Helper to read initial time range from URL query params (e.g., from alert navigation)
const getInitialTimeRange = (): [Date, Date] => {
  const query = router.currentRoute.value.query;
  const fromParam = query.from as string;
  const toParam = query.to as string;
  
  if (fromParam && toParam) {
    const from = new Date(fromParam);
    const to = new Date(toParam);
    // Validate parsed dates
    if (!isNaN(from.getTime()) && !isNaN(to.getTime())) {
      console.debug('[Probe] Using time range from URL:', from.toISOString(), 'to', to.toISOString());
      return [from, to];
    }
  }
  // Default: last 3 hours
  return [new Date(Date.now() - 3 * 60 * 60 * 1000), new Date()];
};

// ---------- Small utils ----------
// One toast for any failed data fetch on this page. useToast collapses
// identical messages, so parallel failures don't stack up.
function notifyDataLoadFailure() {
  toast.warning("Some probe data couldn't be loaded, so charts may be incomplete. Try reloading or narrowing the time range.", { title: 'Partial data' });
}

const toRFC3339 = (v?: Date | string | number) =>
    v instanceof Date ? v.toISOString() : typeof v === "number" ? new Date(v).toISOString() : v;


function onTabChange(index: number) {
  activeTabIndex.value = index;
  nextTick(() => window.dispatchEvent(new Event('resize')));
}

function generateTable(probeData: ProbeData) {
  // NEW: payload holds the typed body
  const mtrCalculate = (probeData as any).payload;

  if (!mtrCalculate?.report?.info?.target) return "No MTR payload";
  if (!mtrCalculate?.report?.hops) return "No MTR hops data";
  const title =
      `${mtrCalculate.report.info.target.hostname} (${mtrCalculate.report.info.target.ip}) - ` +
      new Date(mtrCalculate.stopTimestamp || probeData.created_at || (probeData as any).createdAt).toISOString();

  const table = new AsciiTable3(title);
  table.setHeading('Hop', 'Host', 'Loss%', 'Snt', 'Recv', 'Avg', 'Best', 'Worst', 'StDev');

  const seenIPs = new Map<string, number>();

  (mtrCalculate.report.hops as any[]).forEach((hop: any, hopIndex: number) => {
    if (!hop.hosts || hop.hosts.length === 0) {
      table.addRow(hopIndex.toString(), '*','*','*','*','*','*','*','*');
    } else {
      hop.hosts.forEach((host: any, hostIndex: number) => {
        const hostDisplay = `${host.hostname} (${host.ip})`;
        let hopDisplay = hopIndex.toString();
        let prefix = '    ';

        if (seenIPs.has(host.ip)) {
          const occurrences = seenIPs.get(host.ip)!;
          prefix = '|   ';
          hopDisplay = "+-> " + hopDisplay;
          seenIPs.set(host.ip, occurrences + 1);
        } else {
          seenIPs.set(host.ip, 1);
        }

        if (hostIndex !== 0) hopDisplay = prefix + hopDisplay;

        table.addRow(
            hopDisplay,
            hostDisplay,
            hop.loss_pct,
            hop.sent?.toString?.() ?? '',
            hop.recv?.toString?.() ?? '',
            hop.avg,
            hop.best,
            hop.worst,
            hop.stddev
        );
      });
    }
  });

  table.setStyle("unicode-single");
  return table.toString();
}

// --------- Adapters for graphs (expecting your components’ input shapes) ---------

// PING: flatten rows -> PingResult[]
// Handles both raw (snake_case, nanoseconds) and aggregated (camelCase, milliseconds) formats
function transformPingDataMultiRaw(rows: ProbeData[]): PingResult[] {
  return rows.map((r) => {
    const p = r.payload as any;
    if (!p) return null;
    
    // Check if this is aggregated data (camelCase fields, values in ms)
    // or raw data (snake_case fields, values in nanoseconds)
    const isAggregated = 'avgLatency' in p || 'minLatency' in p || 'latency' in p;
    
    if (isAggregated) {
      // Aggregated format: camelCase fields, values already in milliseconds
      // Convert to PingResult format expected by PingGraph (snake_case, nanoseconds)
      const MS_TO_NS = 1e6;
      return {
        start_timestamp: new Date(r.created_at),
        stop_timestamp: new Date(r.created_at),
        packets_recv: p.packetsRecv || 0,
        packets_sent: p.packetsSent || 0,
        packets_recv_duplicates: 0,
        packet_loss: p.packetLoss || 0,
        addr: '',
        min_rtt: (p.minLatency || 0) * MS_TO_NS,  // Convert ms back to ns
        max_rtt: (p.maxLatency || 0) * MS_TO_NS,
        avg_rtt: (p.avgLatency || p.latency || 0) * MS_TO_NS,
        std_dev_rtt: 0
      } as PingResult;
    } else {
      // Raw format: snake_case fields, values in nanoseconds - use as-is
      return p as PingResult;
    }
  }).filter(Boolean) as PingResult[];
}
const transformPingDataMulti = memoByRows(transformPingDataMultiRaw);

// MTR: a single MTR payload -> MtrResult (for title/accordion)
function transformMtrData(data: ProbeData): MtrResult {
  return data.payload as MtrResult;
}

// MTR: multiple rows -> MtrResult[]
function transformMtrDataMultiRaw(rows: ProbeData[]): MtrResult[] {
  return rows.map(r => transformMtrData((r as any)));
}
const transformMtrDataMulti = memoByRows(transformMtrDataMultiRaw);

// MTR: format timestamp for accordion header
function formatMtrTimestamp(mtr: ProbeData): string {
  const payload = mtr.payload as MtrResult;
  const timestamp = payload?.stop_timestamp || mtr.created_at;
  try {
    return new Date(timestamp).toLocaleString();
  } catch {
    return 'Unknown time';
  }
}

// MTR: get route signature for comparison
function getMtrRouteSignature(mtr: ProbeData): string {
  const payload = mtr.payload as MtrResult;
  if (!payload?.report?.hops) return '';
  return payload.report.hops
    .map(hop => hop.hosts?.[0]?.ip || '*')
    .join('->');
}

// MTR: check if trace has notable packet loss (>1% on any known hop)
function hasHighLoss(mtr: ProbeData): boolean {
  const payload = mtr.payload as MtrResult;
  if (!payload?.report?.hops) return false;
  return payload.report.hops.some(hop => {
    // Skip unknown hops (no hosts = "*" row)
    if (!hop.hosts || hop.hosts.length === 0) return false;
    // loss_pct can be "5.0%" or "5.0" - strip % if present
    const lossStr = String(hop.loss_pct || '0').replace('%', '').trim();
    const loss = parseFloat(lossStr);
    return !isNaN(loss) && loss > 1; // >1% to avoid noise
  });
}

// MTR: check if trace has high latency (>150ms avg on any known hop)
function hasHighLatency(mtr: ProbeData): boolean {
  const payload = mtr.payload as MtrResult;
  if (!payload?.report?.hops) return false;
  return payload.report.hops.some(hop => {
    // Skip unknown hops
    if (!hop.hosts || hop.hosts.length === 0) return false;
    // avg can be "45.2 ms" or "45.2" - extract number
    const avgStr = String(hop.avg || '0').replace(/[^\d.]/g, '');
    const avg = parseFloat(avgStr);
    return !isNaN(avg) && avg > 150; // >150ms is high
  });
}

// MTR: filter to only notable results (triggered, high loss, route changes)
function getNotableMtrResults(mtrData: ProbeData[]): { data: ProbeData; reason: string }[] {
  if (!mtrData || mtrData.length === 0) return [];
  
  // Sort by timestamp
  const sorted = [...mtrData].sort((a, b) => {
    const timeA = new Date(a.payload?.stop_timestamp || a.created_at).getTime();
    const timeB = new Date(b.payload?.stop_timestamp || b.created_at).getTime();
    return timeB - timeA;
  });
  
  const notable: { data: ProbeData; reason: string }[] = [];
  let prevSignature = '';
  
  // Process in reverse (oldest first) to detect route changes properly
  for (let i = sorted.length - 1; i >= 0; i--) {
    const mtr = sorted[i];
    const reasons: string[] = [];
    
    // Check if triggered
    if (mtr.triggered) reasons.push('triggered');
    
    // Check packet loss (any loss is notable)
    if (hasHighLoss(mtr)) reasons.push('packet-loss');
    
    // Check high latency
    if (hasHighLatency(mtr)) reasons.push('high-latency');
    
    // Check route change
    const signature = getMtrRouteSignature(mtr);
    if (prevSignature && signature !== prevSignature) reasons.push('route-change');
    prevSignature = signature;
    
    if (reasons.length > 0) {
      notable.push({ data: mtr, reason: reasons.join(',') });
    }
  }
  
  // Return in newest-first order
  return notable.reverse();
}

// TRAFFICSIM: normalize series to match TrafficSimGraph component expectations
function transformToTrafficSimResultRaw(rows: ProbeData[]): TrafficSimResult[] {
  return rows.map((r) => {
    const p = r.payload as any;
    return {
      averageRTT: p?.averageRTT ?? 0,
      medianRTT: p?.medianRTT,
      p95RTT: p?.p95RTT,
      p99RTT: p?.p99RTT,
      minRTT: p?.minRTT ?? 0,
      maxRTT: p?.maxRTT ?? 0,
      jitterAvg: p?.jitterAvg ?? p?.stdDevRTT,
      jitterMedian: p?.jitterMedian,
      jitterP95: p?.jitterP95,
      rfc3550Jitter: p?.rfc3550Jitter,
      // Raw agent cycles emit "MOS"/"RFactor"; controller-aggregated buckets emit
      // "mos"/"rFactor". Legacy (non-VoIP) rows have neither — leave undefined so
      // the graph falls back to its client-side MOS estimate.
      mosScore: p?.mosScore ?? p?.mos ?? p?.MOS,
      mos: p?.mos ?? p?.MOS,
      rFactor: p?.rFactor ?? p?.RFactor,
      mosQuality: p?.mosQuality,
      lostPackets: p?.lostPackets ?? 0,
      totalPackets: p?.totalPackets ?? 0,
      receivedPackets: p?.receivedPackets,
      // Raw rows use "outOfOrder", aggregated buckets use "outOfSequence"
      outOfSequence: p?.outOfOrder ?? p?.outOfSequence ?? 0,
      outOfOrderPercent: p?.outOfOrderPercent,
      duplicates: p?.duplicates ?? 0,
      duplicatePercent: p?.duplicatePercent,
      networkEfficiency: p?.networkEfficiency,
      latencyQuality: p?.latencyQuality,
      latencyQualityScore: p?.latencyQualityScore,
      jitterQualityScore: p?.jitterQualityScore,
      lossQualityScore: p?.lossQualityScore,
      networkHealthScore: p?.networkHealthScore,
      cycleDurationMs: p?.cycleDurationMs,
      packetsPerSecond: p?.packetsPerSecond,
      oneWayLatency: p?.oneWayLatency,
      delayImp: p?.delayImp,
      lossImp: p?.lossImp,
      playoutBufferMin: p?.playoutBufferMin,
      playoutBufferMax: p?.playoutBufferMax,
      maxConsecutiveLoss: p?.maxConsecutiveLoss,
      totalBursts: p?.totalBursts,
      dscpValue: p?.dscpValue,
      payloadSize: p?.payloadSize,
      intervalMs: p?.intervalMs,
      estimatedBandwidthKbps: p?.estimatedBandwidthKbps,
      // Raw rows carry "timestamp", aggregated buckets carry "reportTime";
      // fall back to the row's created_at (bucket time) either way.
      reportTime: p?.timestamp ?? p?.reportTime ?? r.created_at,
    };
  }).sort((a, b) => new Date(a.reportTime).getTime() - new Date(b.reportTime).getTime());
}
const transformToTrafficSimResult = memoByRows(transformToTrafficSimResultRaw);

// ---------- Agent pair parsing (kept; expects grouped data if you add that later) ----------
async function parseAgentPairData(groups: any) {
  const agentPairs: typeof state.agentPairData = [];
  const nameCache: Record<string,string> = {};
  const getName = async (wid: number|string, aid: string) => {
    if (nameCache[aid]) return nameCache[aid];
    try {
      const a = await AgentService.get(wid, aid);
      nameCache[aid] = a.name || String(a.id);
      return nameCache[aid];
    } catch { return aid; }
  };
  const wid = currentWorkspaceId();

  for (const [sourceAgentId, targetAgents] of Object.entries(groups || {})) {
    for (const [targetAgentId, probeTypes] of Object.entries(targetAgents as any)) {
      const pair = {
        direction: 'forward' as const,
        probeId: 0,  // Will be populated from actual probe if needed
        sourceAgentId: Number(sourceAgentId), 
        targetAgentId: Number(targetAgentId),
        sourceAgentName: await getName(wid, sourceAgentId),
        targetAgentName: await getName(wid, targetAgentId),
        pingData: [] as ProbeData[], mtrData: [] as ProbeData[], trafficSimData: [] as ProbeData[], rperfData: [] as ProbeData[]
      };
      for (const [t, arr] of Object.entries(probeTypes as any)) {
        if (t === "PING") pair.pingData = arr as ProbeData[];
        if (t === "MTR") pair.mtrData = arr as ProbeData[];
        if (t === "TRAFFICSIM") pair.trafficSimData = arr as ProbeData[];
        if (t === "RPERF") pair.rperfData = arr as ProbeData[];
      }
      agentPairs.push(pair);
    }
  }
  return agentPairs;
}

// ---------- Data loader (new services + new data model) ----------

function currentWorkspaceId(): number {
  // route param name choices: workspaceId OR wid; support both
  const p = router.currentRoute.value.params;
  return Number(p["workspaceId"] ?? p["wid"] ?? 0);
}
function currentAgentId(): number {
  const p = router.currentRoute.value.params;
  return Number(p["agentId"] ?? p["aid"] ?? 0);
}
function currentProbeId(): number {
  const p = router.currentRoute.value.params;
  return Number(p["probeId"] ?? p["idParam"] ?? 0);
}

let agentID = router.currentRoute.value.params["aID"] as string
let workspaceID = router.currentRoute.value.params["wID"] as string
let probeID = (router.currentRoute.value.params["pID"] as string)
    || (router.currentRoute.value.params["idParam"] as string) // fallback if needed
if (!agentID || !workspaceID || !probeID) {
  // early exit — nothing to load
}

async function reloadData() {
  state.loading = true;
  state.ready = false;

  // reset buckets
  state.pingData = [];
  state.mtrData = [];
  state.rperfData = [];
  state.trafficSimData = [];
  state.probeData = [];
  state.similarProbes = [];
  state.agentPairData = [];
  state.isAgentProbe = false;
  (state as any).similarByHost = [];
  (state as any).similarByAgent = [];
  (state as any).matchedGroupKeys = [];

  try {
    if (!workspaceID || !probeID) {
      state.ready = false;
      return;
    }

    // 1) Load workspace & agent metadata in parallel (non-fatal if they fail)
    const [wsRes, agRes] = await Promise.allSettled([
      WorkspaceService.get(workspaceID),
      AgentService.get(workspaceID, agentID),
    ]);
    if (wsRes.status === "fulfilled") state.workspace = wsRes.value as Workspace;
    if (agRes.status === "fulfilled") state.agent = agRes.value as Agent;

    // 2+3) Load the main probe and the agent's probe list in parallel
    const [probeRes, allProbesRes] = await Promise.all([
      ProbeService.get(workspaceID, agentID, probeID),
      ProbeService.list(workspaceID, agentID),
    ]);
    state.probe = probeRes as Probe;
    const allProbes = allProbesRes as Probe[];
    state.probes = findProbesByInitialTarget(state.probe, allProbes);
    // Probes without a literal or agent target have nothing to match on.
    if (!state.probes.length) state.probes = [state.probe];
    console.debug("probes:", state.probes);
    
    // 4) Get first target early for multiple uses
    const firstTarget = (state.probe?.targets?.[0] ?? {}) as any;
    
    // 3a) Detect if this is an AGENT probe type for bidirectional display
    state.isAgentProbe = state.probe?.type === 'AGENT';
    state.reciprocalProbe = null;
    
    // 3b/5) The reciprocal-probe lookup, the title's target agent and the
    // series data are independent — load them concurrently instead of as
    // a waterfall.
    const findReciprocal = async () => {
      // 3b) If AGENT probe, look for reciprocal probe (B→A when we have A→B)
      if (state.isAgentProbe && firstTarget?.agent_id) {
        const targetAgentId = firstTarget.agent_id as number;
        try {
          // Get probes from the target agent
          const targetAgentProbes = (await ProbeService.list(workspaceID, String(targetAgentId))) as Probe[];
          // Find AGENT probe that targets our agent
          const reciprocal = targetAgentProbes.find(p => 
            p.type === 'AGENT' && 
            p.targets?.some(t => t.agent_id === Number(agentID))
          );
          if (reciprocal) {
            state.reciprocalProbe = reciprocal;
            console.debug("Found reciprocal AGENT probe:", reciprocal.id);
          }
        } catch (e) {
          console.debug("No reciprocal probe found:", e);
        }
      }
    };
    const loadTitle = async () => {
      // 5) Title from first target (agent ref vs literal)
      if (firstTarget.agent_id != null) {
        try {
          const targ = (await AgentService.get(workspaceID, firstTarget.agent_id as number)) as Agent;
          state.probeAgent = targ;
          state.title = targ.name || `agent:${(targ as any).id}`;
        } catch {
          state.title = `${state.probe.type} #${state.probe.id}`;
        }
      } else if (firstTarget.target) {
        state.title = targetTitle(String(firstTarget.target));
      } else {
        state.title = `${state.probe.type} #${state.probe.id}`;
      }
    };
    await Promise.all([findReciprocal(), loadTitle(), loadProbeData()]);

    // 6) For AGENT probes, build agentPairData from collected data
    if (state.isAgentProbe && firstTarget?.agent_id != null) {
      const targetAgentId = firstTarget.agent_id as number;
      const sourceAgentId = Number(agentID);
      
      // Get agent names
      let sourceAgentName = state.agent?.name || `Agent ${sourceAgentId}`;
      let targetAgentName = state.probeAgent?.name || `Agent ${targetAgentId}`;
      
      // Filter data by probe_id to ensure each direction only shows its own probe's data
      // This prevents data from other probes with the same target from mixing in
      const mainProbeId = state.probe.id;

      // For bidirectional probes (same probe_id for both directions):
      // - Forward data has agent_id === sourceAgentId
      // - Reverse data has agent_id === targetAgentId
      // Check if we have bidirectional data (any type with same probe_id, different agent_id)
      const allTrafficSimData = state.trafficSimData.filter(d => d.probe_id === mainProbeId);
      const forwardTrafficSimData = allTrafficSimData.filter(d => d.agent_id === sourceAgentId);
      const reverseTrafficSimData = allTrafficSimData.filter(d => d.agent_id === targetAgentId);

      // Separate ping and traceroute probes toward the same agent belong to
      // this path too. See pairProbeIds.
      const related = pairProbeIds(state.probe, state.probes, targetAgentId);
      const allPingData = state.pingData.filter(d => related.has(d.probe_id));
      const forwardPingData = allPingData.filter(d => d.agent_id === sourceAgentId);
      const reversePingData = allPingData.filter(d => d.agent_id === targetAgentId);

      const allMtrData = state.mtrData.filter(d => related.has(d.probe_id));
      const forwardMtrData = allMtrData.filter(d => d.agent_id === sourceAgentId);
      const reverseMtrData = allMtrData.filter(d => d.agent_id === targetAgentId);

      // Check if we have ANY bidirectional data
      const hasBidirectionalData = reverseTrafficSimData.length > 0 || reversePingData.length > 0 || reverseMtrData.length > 0;

      const forwardRperfData = state.rperfData.filter(d => d.probe_id === mainProbeId);

      // Build the agent pair data with filtered data
      state.agentPairData = [{
        direction: 'forward' as const,
        probeId: state.probe.id,
        sourceAgentId: sourceAgentId,
        targetAgentId: targetAgentId,
        sourceAgentName: sourceAgentName,
        targetAgentName: targetAgentName,
        pingData: forwardPingData,
        mtrData: forwardMtrData,
        trafficSimData: forwardTrafficSimData,
        rperfData: forwardRperfData
      }];

      // If we have bidirectional data, add reverse direction
      if (hasBidirectionalData) {
        // For new bidirectional system, reverse data is filtered by agent_id
        const reverseRperfData = state.rperfData.filter(d => d.probe_id === mainProbeId && d.agent_id === targetAgentId);

        state.agentPairData.push({
          direction: 'reverse' as const,
          probeId: state.probe.id,
          sourceAgentId: targetAgentId,
          targetAgentId: sourceAgentId,
          sourceAgentName: targetAgentName,
          targetAgentName: sourceAgentName,
          pingData: reversePingData,
          mtrData: reverseMtrData,
          trafficSimData: reverseTrafficSimData,
          rperfData: reverseRperfData
        });
      }
      
      // If reciprocal probe exists, load its data too for in-page direction switching
      if (state.reciprocalProbe) {
        try {
          // Set by an earlier step of this load, which the compiler does not follow.
          const recipProbe: Probe = state.reciprocalProbe;
          const [fromTime, toTime] = state.timeRange;
          
          // Calculate aggregation (same logic as loadProbeData - target 500 points)
          const rangeMs = new Date(toTime).getTime() - new Date(fromTime).getTime();
          const rangeSec = rangeMs / 1000;
          const targetPoints = 500;
          let recipAggregateSec = 0;
          
          if (rangeSec > 60) {
            const idealBucket = Math.ceil(rangeSec / targetPoints);
            // Extended bucket sizes for large time ranges (matching loadProbeData)
            if (idealBucket <= 10) recipAggregateSec = 10;
            else if (idealBucket <= 30) recipAggregateSec = 30;
            else if (idealBucket <= 60) recipAggregateSec = 60;
            else if (idealBucket <= 120) recipAggregateSec = 120;
            else if (idealBucket <= 300) recipAggregateSec = 300;
            else if (idealBucket <= 600) recipAggregateSec = 600;
            else if (idealBucket <= 1800) recipAggregateSec = 1800;
            else if (idealBucket <= 3600) recipAggregateSec = 3600;
            else if (idealBucket <= 7200) recipAggregateSec = 7200;   // 2 hour buckets
            else if (idealBucket <= 14400) recipAggregateSec = 14400; // 4 hour buckets
            else if (idealBucket <= 21600) recipAggregateSec = 21600; // 6 hour buckets
            else recipAggregateSec = Math.ceil(idealBucket / 21600) * 21600;
          }
          
          const recipType = recipProbe.type as string;
          
          // For AGENT probes, fetch each sub-type separately (same as loadProbeData)
          if (recipType === 'AGENT') {
            let recipPing: ProbeData[] = [];
            let recipMtr: ProbeData[] = [];
            let recipTraffic: ProbeData[] = [];
            
            // PING / MTR / TRAFFICSIM are independent — fetch in parallel
            const pingAgg = recipAggregateSec > 0;
            const trafficAgg = recipAggregateSec > 0;
            const range = { from: toRFC3339(fromTime), to: toRFC3339(toTime) };
            const fetchType = async (type: 'PING' | 'MTR' | 'TRAFFICSIM', agg: boolean): Promise<ProbeData[]> => {
              try {
                const rows = await ProbeDataService.byProbe(
                  workspaceID, recipProbe.id,
                  { ...range, limit: agg ? undefined : 300, aggregate: agg ? recipAggregateSec : undefined, type }
                ) as ProbeData[];
                console.debug(`[Reciprocal ${recipProbe.id}] AGENT->${type}: Fetched ${rows.length} ${agg ? 'aggregated' : 'raw'} rows`);
                return rows;
              } catch (err) {
                console.warn(`[Reciprocal ${recipProbe.id}] Failed to fetch ${type}:`, err);
                notifyDataLoadFailure();
                return [];
              }
            };
            // MTR is never aggregated (hop data)
            [recipPing, recipMtr, recipTraffic] = await Promise.all([
              fetchType('PING', pingAgg),
              fetchType('MTR', false),
              fetchType('TRAFFICSIM', trafficAgg),
            ]);
            
            // Add reverse direction to agentPairData
            state.agentPairData.push({
              direction: 'reverse' as const,
              probeId: recipProbe.id,
              sourceAgentId: targetAgentId,
              targetAgentId: sourceAgentId,
              sourceAgentName: targetAgentName,
              targetAgentName: sourceAgentName,
              pingData: recipPing,
              mtrData: recipMtr,
              trafficSimData: recipTraffic,
              rperfData: []
            });
            
            console.debug("Loaded reciprocal probe data:", recipPing.length, "ping,", recipMtr.length, "mtr,", recipTraffic.length, "trafficsim");
          } else {
            // Non-AGENT: use original logic
            // Only aggregate PING and TRAFFICSIM - MTR needs all hop data
            const useRecipAgg = recipAggregateSec > 0 && (recipType === 'PING' || recipType === 'TRAFFICSIM');
            
            const recipData = await ProbeDataService.byProbe(
              workspaceID, 
              recipProbe.id, 
              { 
                from: toRFC3339(fromTime), 
                to: toRFC3339(toTime), 
                // When aggregated, don't limit - bucket size controls volume
                // For non-aggregated (including MTR), limit for pagination
                limit: useRecipAgg ? undefined : 300,
                aggregate: useRecipAgg ? recipAggregateSec : undefined,
                type: useRecipAgg ? recipType : undefined
              }
            ) as ProbeData[];
            
            // Sort reciprocal data by type
            const recipPing = recipData.filter(d => d.type === 'PING');
            const recipMtr = recipData.filter(d => d.type === 'MTR');
            const recipTraffic = recipData.filter(d => d.type === 'TRAFFICSIM');
            const recipRperf = recipData.filter(d => d.type === 'RPERF');
            
            // Add reverse direction to agentPairData
            state.agentPairData.push({
              direction: 'reverse' as const,
              probeId: recipProbe.id,
              sourceAgentId: targetAgentId,
              targetAgentId: sourceAgentId,
              sourceAgentName: targetAgentName,
              targetAgentName: sourceAgentName,
              pingData: recipPing,
              mtrData: recipMtr,
              trafficSimData: recipTraffic,
              rperfData: recipRperf
            });
            
            console.debug("Loaded reciprocal probe data:", recipPing.length, "ping,", recipMtr.length, "mtr,", recipTraffic.length, "trafficsim");
          }
        } catch (e) {
          console.error("Failed to load reciprocal probe data:", e);
        }
      }
      
      console.debug("Built agentPairData:", state.agentPairData.length, "pairs with",
        state.pingData.length, "ping,", state.mtrData.length, "mtr,",
        state.trafficSimData.length, "trafficsim");

      // Keep the selected direction tab in range after a rebuild (e.g. time-range
      // change that no longer has reverse data)
      if (state.selectedDirection >= state.agentPairData.length) {
        state.selectedDirection = 0;
      }
    }

    state.ready = true;
  } catch (e) {
    console.error(e);
    state.ready = false;
  } finally {
    state.loading = false;
    console.debug("pingData len:", state.pingData.length);
  }
}

// ---------- Incremental data loading (time-range buttons) ----------
//
// When the user clicks a 1H/6H/24H/7D/All button in the trafficsim graph, the
// page-level state.timeRange changes. The naive approach — calling
// reloadData() — clears every data array and re-fetches the whole range from
// scratch, which the user perceives as a "page reload".
//
// loadMissingTrafficSimData(from, to) keeps the existing state.trafficSimData
// in place, computes the *gap* between the new range and the data we already
// hold, fetches only that gap, and merges by probe_id/agent_id/created_at
// (via addProbeDataUnique). agentPairData is rebuilt from the new combined
// set so any chart bound to a forward/reverse direction picks up the change.
//
// PING/MTR/RPERF are intentionally left alone here — the time-range buttons
// only live in the trafficsim graph, and the live websocket already keeps
// those arrays fresh. If the user ever wires a PING-range picker, the same
// pattern applies.
// Pick an aggregation bucket that targets ~500 points across the [from, to]
// window. 0 means "no aggregation" (raw rows). Shared by loadProbeData (full
// load) and the loadMissing*Data helpers (incremental per-gap loads).
function computeAggregationBucketSec(from: Date, to: Date): number {
  return bucketSecFor(from, to);
}

// What the ping and traffic series on screen were loaded as: the window and
// the bucket size. A new range is compared against this to decide between
// leaving the data alone, filling its edges, or fetching it again at the
// bucket size the new range needs.
let loadedWindow: LoadedWindow | null = null;
let seriesLoadSeq = 0;

// Buckets for a gap-fill: the same size as the data already on screen, so
// the line keeps one level of detail from end to end.
function computeGapAggregationSec(_gapFrom: Date, _gapTo: Date): number {
  return loadedWindow?.bucketSec ?? state.aggregationBucketSec;
}

function dataRangeMs(arr: { created_at?: string }[]): [number, number] | null {
  if (arr.length === 0) return null;
  let lo = Infinity;
  let hi = -Infinity;
  for (const d of arr) {
    const t = new Date(d.created_at ?? '').getTime();
    if (Number.isNaN(t)) continue;
    if (t < lo) lo = t;
    if (t > hi) hi = t;
  }
  if (!Number.isFinite(lo) || !Number.isFinite(hi)) return null;
  return [lo, hi];
}

// Build the gap list for an incremental load. Returns the new (from, to)
// ranges we don't already have data for.
function computeGapsForRange(
  arr: { created_at?: string }[],
  from: Date,
  to: Date
): Array<{ from: Date; to: Date }> {
  const existing = dataRangeMs(arr);
  if (!existing) return [{ from, to }];
  const [lo, hi] = existing;
  const gaps: Array<{ from: Date; to: Date }> = [];
  if (from.getTime() < lo) gaps.push({ from, to: new Date(lo) });
  if (to.getTime() > hi) gaps.push({ from: new Date(hi), to });
  return gaps;
}

async function loadMissingTrafficSimData(from: Date, to: Date): Promise<void> {
  if (!workspaceID || !state.probes?.length) return;
  state.loadingTrafficSim = true;
  try {
    const gaps = computeGapsForRange(state.trafficSimData as any, from, to);
    if (gaps.length === 0) {
      console.debug('[Probe] No missing trafficsim data; skipping fetch');
      return;
    }

    const tasks: Promise<void>[] = [];
    for (const gap of gaps) {
      const aggregateSec = computeGapAggregationSec(gap.from, gap.to);
      const useAgg = aggregateSec > 0;
      for (const p of state.probes) {
        const probeType = p.type as string;
        const fetchAndMerge = async (subType: string) => {
          try {
            const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
              from: toRFC3339(gap.from),
              to: toRFC3339(gap.to),
              limit: useAgg ? undefined : 300,
              asc: false,
              aggregate: useAgg ? aggregateSec : undefined,
              type: subType,
            });
            addProbeDataUniqueMany(state.probeData, rows);
            addProbeDataUniqueMany(state.trafficSimData, rows);
            console.debug(`[Probe ${p.id}] Incremental ${subType} gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
          } catch (err) {
            console.warn(`[Probe ${p.id}] Incremental ${subType} fetch failed:`, err);
            notifyDataLoadFailure();
          }
        };
        if (probeType === 'AGENT') {
          tasks.push(fetchAndMerge('TRAFFICSIM'));
        } else if (probeType === 'TRAFFICSIM') {
          tasks.push(fetchAndMerge('TRAFFICSIM'));
        }
      }
    }
    await Promise.allSettled(tasks);
    rebuildAgentPairData();
  } finally {
    state.loadingTrafficSim = false;
  }
}

async function loadMissingPingData(from: Date, to: Date): Promise<void> {
  if (!workspaceID || !state.probes?.length) return;
  state.loadingPing = true;
  try {
    const gaps = computeGapsForRange(state.pingData as any, from, to);
    if (gaps.length === 0) {
      console.debug('[Probe] No missing ping data; skipping fetch');
      return;
    }

    const tasks: Promise<void>[] = [];
    for (const gap of gaps) {
      const aggregateSec = computeGapAggregationSec(gap.from, gap.to);
      const useAgg = aggregateSec > 0;
      for (const p of state.probes) {
        const probeType = p.type as string;
        const fetchAndMerge = async (subType: string) => {
          try {
            const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
              from: toRFC3339(gap.from),
              to: toRFC3339(gap.to),
              limit: useAgg ? undefined : 300,
              asc: false,
              aggregate: useAgg ? aggregateSec : undefined,
              type: subType,
            });
            addProbeDataUniqueMany(state.probeData, rows);
            addProbeDataUniqueMany(state.pingData, rows);
            console.debug(`[Probe ${p.id}] Incremental ${subType} gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
          } catch (err) {
            console.warn(`[Probe ${p.id}] Incremental ${subType} fetch failed:`, err);
            notifyDataLoadFailure();
          }
        };
        if (probeType === 'AGENT') {
          tasks.push(fetchAndMerge('PING'));
        } else if (probeType === 'PING') {
          tasks.push(fetchAndMerge('PING'));
        }
      }
    }
    await Promise.allSettled(tasks);
    rebuildAgentPairData();
  } finally {
    state.loadingPing = false;
  }
}

async function loadMissingMtrData(from: Date, to: Date): Promise<void> {
  if (!workspaceID || !state.probes?.length) return;
  state.loadingMtr = true;
  try {
    const gaps = computeGapsForRange(state.mtrData as any, from, to);
    if (gaps.length === 0) {
      console.debug('[Probe] No missing mtr data; skipping fetch');
      return;
    }

    const tasks: Promise<void>[] = [];
    for (const gap of gaps) {
      for (const p of state.probes) {
        const probeType = p.type as string;
        const fetchAndMerge = async (subType: string) => {
          try {
            const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
              from: toRFC3339(gap.from),
              to: toRFC3339(gap.to),
              limit: 500,
              asc: false,
              type: subType,
            });
            addProbeDataUniqueMany(state.probeData, rows);
            addProbeDataUniqueMany(state.mtrData, rows);
            console.debug(`[Probe ${p.id}] Incremental ${subType} gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
          } catch (err) {
            console.warn(`[Probe ${p.id}] Incremental ${subType} fetch failed:`, err);
            notifyDataLoadFailure();
          }
        };
        if (probeType === 'AGENT') {
          tasks.push(fetchAndMerge('MTR'));
        } else if (probeType === 'MTR') {
          tasks.push(fetchAndMerge('MTR'));
        }
      }
    }
    await Promise.allSettled(tasks);
    rebuildAgentPairData();
  } finally {
    state.loadingMtr = false;
  }
}

// Re-derive state.agentPairData from the current state.trafficSimData /
// pingData / mtrData / rperfData. Called after incremental loads so any view
// bound to pair.trafficSimData sees the new data.
function rebuildAgentPairData(): void {
  if (!state.isAgentProbe) return;
  const firstTarget = (state.probe?.targets?.[0] ?? {}) as any;
  const targetAgentId = firstTarget?.agent_id as number | undefined;
  if (targetAgentId == null) return;
  const sourceAgentId = Number(agentID);
  const mainProbeId = state.probe?.id;
  if (mainProbeId == null) return;

  const sourceAgentName = state.agent?.name || `Agent ${sourceAgentId}`;
  const targetAgentName = state.probeAgent?.name || `Agent ${targetAgentId}`;

  const allTrafficSimData = state.trafficSimData.filter(d => d.probe_id === mainProbeId);
  const forwardTrafficSimData = allTrafficSimData.filter(d => d.agent_id === sourceAgentId);
  const reverseTrafficSimData = allTrafficSimData.filter(d => d.agent_id === targetAgentId);
  // Ping and traceroute may also come from separate probes this agent runs
  // toward the same agent. They are part of this path, and the health scores
  // count them, so they are shown here too.
  const related = pairProbeIds(state.probe, state.probes, targetAgentId);
  const allPingData = state.pingData.filter(d => related.has(d.probe_id));
  const forwardPingData = allPingData.filter(d => d.agent_id === sourceAgentId);
  const reversePingData = allPingData.filter(d => d.agent_id === targetAgentId);
  const allMtrData = state.mtrData.filter(d => related.has(d.probe_id));
  const forwardMtrData = allMtrData.filter(d => d.agent_id === sourceAgentId);
  const reverseMtrData = allMtrData.filter(d => d.agent_id === targetAgentId);
  const forwardRperfData = state.rperfData.filter(d => d.probe_id === mainProbeId);
  const hasBidirectional = reverseTrafficSimData.length > 0 || reversePingData.length > 0 || reverseMtrData.length > 0;
  const reverseRperfData = state.rperfData.filter(d => d.probe_id === mainProbeId && d.agent_id === targetAgentId);

  state.agentPairData = [{
    direction: 'forward' as const,
    probeId: mainProbeId,
    sourceAgentId,
    targetAgentId,
    sourceAgentName,
    targetAgentName,
    pingData: forwardPingData,
    mtrData: forwardMtrData,
    trafficSimData: forwardTrafficSimData,
    rperfData: forwardRperfData,
  }];
  if (hasBidirectional) {
    state.agentPairData.push({
      direction: 'reverse' as const,
      probeId: mainProbeId,
      sourceAgentId: targetAgentId,
      targetAgentId: sourceAgentId,
      sourceAgentName: targetAgentName,
      targetAgentName: sourceAgentName,
      pingData: reversePingData,
      mtrData: reverseMtrData,
      trafficSimData: reverseTrafficSimData,
      rperfData: reverseRperfData,
    });
  }
  if (state.selectedDirection >= state.agentPairData.length) {
    state.selectedDirection = 0;
  }
}

// ---------- Guards / helpers ----------
function containsProbeType(type: ProbeType): boolean {
  switch(type) {
    case 'PING': return state.pingData.length > 0;
    case 'MTR': return state.mtrData.length > 0;
    case 'RPERF': return state.rperfData.length > 0;
    case 'TRAFFICSIM': return state.trafficSimData.length > 0;
    default: return false;
  }
}

// DNS, HTTP and TLS results. Probes of any type that share the target show on
// one page, so these can sit next to ping and traceroute data.
const service = useServiceData((p, from, to, limit) =>
  ProbeDataService.byProbe(workspaceID, p.id, { from: toRFC3339(from), to: toRFC3339(to), limit, asc: false }),
);

function loadServiceData(): Promise<void> {
  const [from, to] = state.timeRange;
  const shown = state.probes.filter(p => p.enabled || p.id === state.probe?.id);
  return service.load(shown, new Date(from), new Date(to));
}

// The opened probe is itself a DNS/HTTP/TLS one: its results come first.
const serviceFirst = computed(() => isServiceType(state.probe?.type));

// "Ping and traceroute from Office Agent, every 60 s": says what the page is
// measuring before any chart does.
const pageSubtitle = computed(() => {
  const types = state.probes.length ? state.probes.map(p => p.type) : state.probe?.type ? [state.probe.type] : [];
  return describeProbes(types as string[], state.agent?.name, state.probe?.interval_sec);
});

// Ping or traffic charts are on the page, so the range controls apply.
const hasChartSeries = computed(() => state.probes.some(p => ['PING', 'TRAFFICSIM', 'AGENT'].includes(p.type as string)));

const hasNoData = computed(() =>
  !service.hasEntries.value && !state.pingData.length && !state.mtrData.length && !state.trafficSimData.length
);

async function loadProbeData(): Promise<void> {
  const [from, to] = state.timeRange;
  const fromDate = new Date(from);
  const toDate = new Date(to);
  const rangeSec = (toDate.getTime() - fromDate.getTime()) / 1000;
  const rangeHours = rangeSec / 3600;
  const rangeDays = rangeHours / 24;

  // Bucket size shared across the three sub-loads. computeAggregationBucketSec
  // aims for ~500 points regardless of range. 0 = no aggregation (raw rows).
  const aggregateSec = computeAggregationBucketSec(fromDate, toDate);
  state.aggregationBucketSec = aggregateSec;

  console.debug(`[Probe] Loading data: range=${rangeDays.toFixed(1)}d (${rangeHours.toFixed(1)}h), aggregate=${aggregateSec}s`);

  const tasks = state.probes.filter(p => !isServiceType(p.type)).map(async (p) => {
    try {
      const probeType = p.type as string;
      
      // AGENT probes are meta-probes that expand to PING, MTR, and TRAFFICSIM
      // Data is stored with the actual sub-type, not 'AGENT', so we need to fetch each separately
      if (probeType === 'AGENT') {
        // PING, MTR and TRAFFICSIM are independent — fetch them in parallel
        await Promise.all([
          (async () => {
            // Fetch PING data with aggregation for large time ranges
            const pingAgg = aggregateSec > 0;
            try {
              const pingRows = await ProbeDataService.byProbe(
                workspaceID,
                p.id,
                {
                  from,
                  to,
                  limit: pingAgg ? undefined : 300,
                  asc: false,
                  aggregate: pingAgg ? aggregateSec : undefined,
                  type: 'PING'
                }
              );
              console.debug(`[Probe ${p.id}] AGENT->PING: Fetched ${pingRows.length} ${pingAgg ? 'aggregated' : 'raw'} rows`);
              addProbeDataUniqueMany(state.probeData, pingRows);
              addProbeDataUniqueMany(state.pingData, pingRows);
            } catch (err) {
              console.warn(`[Probe ${p.id}] Failed to fetch PING data:`, err);
              notifyDataLoadFailure();
            }
          })(),
          (async () => {
            // Fetch MTR data - raw traces, frontend does intelligent grouping
            try {
              const mtrRows = await ProbeDataService.byProbe(
                workspaceID,
                p.id,
                {
                  from,
                  to,
                  limit: 500,  // Get enough traces for good grouping
                  asc: false,
                  type: 'MTR'
                }
              );
              console.debug(`[Probe ${p.id}] AGENT->MTR: Fetched ${mtrRows.length} raw rows`);
              addProbeDataUniqueMany(state.probeData, mtrRows);
              addProbeDataUniqueMany(state.mtrData, mtrRows);
            } catch (err) {
              console.warn(`[Probe ${p.id}] Failed to fetch MTR data:`, err);
              notifyDataLoadFailure();
            }
          })(),
          (async () => {
            // Fetch TRAFFICSIM data with aggregation for large time ranges
            const trafficAgg = aggregateSec > 0;
            try {
              const trafficRows = await ProbeDataService.byProbe(
                workspaceID,
                p.id,
                {
                  from,
                  to,
                  limit: trafficAgg ? undefined : 300,
                  asc: false,
                  aggregate: trafficAgg ? aggregateSec : undefined,
                  type: 'TRAFFICSIM'
                }
              );
              console.debug(`[Probe ${p.id}] AGENT->TRAFFICSIM: Fetched ${trafficRows.length} ${trafficAgg ? 'aggregated' : 'raw'} rows`);
              addProbeDataUniqueMany(state.probeData, trafficRows);
              addProbeDataUniqueMany(state.trafficSimData, trafficRows);
            } catch (err) {
              console.warn(`[Probe ${p.id}] Failed to fetch TRAFFICSIM data:`, err);
              notifyDataLoadFailure();
            }
          })(),
        ]);

        return; // Done with AGENT probe
      }
      
      // Non-AGENT probes: use original logic
      // Enable aggregation for PING and TRAFFICSIM only (MTR uses frontend grouping)
      const useAggregation = aggregateSec > 0 && (probeType === 'PING' || probeType === 'TRAFFICSIM');
      
      let rows;
      try {
        rows = await ProbeDataService.byProbe(
            workspaceID,
            p.id,
            { 
              from, 
              to, 
              // When aggregated, don't limit - bucket size controls data volume
              // When not aggregated (raw data), limit to avoid huge transfers
              limit: useAggregation ? undefined : 300,
              asc: false,
              aggregate: useAggregation ? aggregateSec : undefined,
              type: useAggregation ? probeType : undefined
            }
        );
        console.debug(`[Probe ${p.id}] Fetched ${rows.length} ${useAggregation ? 'aggregated' : 'raw'} rows (type=${probeType}, bucket=${aggregateSec}s)`);
      } catch (aggErr) {
        // If aggregation fails (e.g., backend not updated), fallback to raw data
        if (useAggregation) {
          console.warn(`Aggregated fetch failed for probe ${p.id}, falling back to raw:`, aggErr);
          rows = await ProbeDataService.byProbe(
              workspaceID,
              p.id,
              { from, to, limit: 300, asc: false }
          );
        } else {
          throw aggErr;
        }
      }

      // common bucket, then per-type buckets (one batched push each)
      addProbeDataUniqueMany(state.probeData, rows);
      const ofType = (t: string) => rows.filter(d => (d as any).type === t);
      addProbeDataUniqueMany(state.pingData, ofType("PING"));
      addProbeDataUniqueMany(state.mtrData, ofType("MTR"));
      if (!(state.probe as any).server) addProbeDataUniqueMany(state.rperfData, ofType("RPERF"));
      addProbeDataUniqueMany(state.trafficSimData, ofType("TRAFFICSIM"));
    } catch (err) {
      console.error(`probe ${p.id} fetch failed:`, err);
    }
  });

  console.debug("loaded probe data");

  // run them all in parallel, but don't throw if one fails
  await Promise.allSettled([...tasks, loadServiceData()]);
  loadedWindow = { fromMs: fromDate.getTime(), toMs: toDate.getTime(), bucketSec: aggregateSec };
}

// Fetch the ping and traffic series again for a whole range at one bucket
// size, then swap them in. The series on screen stay until the new ones
// arrive, so zooming never blanks the charts.
async function reloadSeriesForRange(from: Date, to: Date, bucketSec: number): Promise<void> {
  if (!workspaceID || !state.probes?.length) return;
  const seq = ++seriesLoadSeq;
  state.loadingPing = true;
  state.loadingTrafficSim = true;
  const useAgg = bucketSec > 0;
  const ping: ProbeData[] = [];
  const traffic: ProbeData[] = [];
  let failed = false;
  try {
    const tasks: Promise<void>[] = [];
    for (const p of state.probes) {
      const probeType = p.type as string;
      const fetchInto = async (subType: 'PING' | 'TRAFFICSIM', into: ProbeData[]) => {
        try {
          const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
            from: toRFC3339(from),
            to: toRFC3339(to),
            limit: useAgg ? undefined : 300,
            asc: false,
            aggregate: useAgg ? bucketSec : undefined,
            type: subType,
          });
          into.push(...rows);
        } catch (err) {
          console.warn(`[Probe ${p.id}] ${subType} reload failed:`, err);
          failed = true;
        }
      };
      if (probeType === 'AGENT' || probeType === 'PING') tasks.push(fetchInto('PING', ping));
      if (probeType === 'AGENT' || probeType === 'TRAFFICSIM') tasks.push(fetchInto('TRAFFICSIM', traffic));
    }
    await Promise.allSettled(tasks);
    // A newer range was asked for while this one loaded: drop this result.
    if (seq !== seriesLoadSeq) return;
    if (failed) {
      // Keep what is on screen rather than swapping in a partial set.
      notifyDataLoadFailure();
      return;
    }
    const kept = state.probeData.filter(d => (d as any).type !== 'PING' && (d as any).type !== 'TRAFFICSIM');
    state.probeData = kept;
    addProbeDataUniqueMany(state.probeData, ping);
    addProbeDataUniqueMany(state.probeData, traffic);
    state.pingData = [];
    state.trafficSimData = [];
    addProbeDataUniqueMany(state.pingData, ping);
    addProbeDataUniqueMany(state.trafficSimData, traffic);
    state.aggregationBucketSec = bucketSec;
    loadedWindow = { fromMs: from.getTime(), toMs: to.getTime(), bucketSec };
    rebuildAgentPairData();
  } finally {
    if (seq === seriesLoadSeq) {
      state.loadingPing = false;
      state.loadingTrafficSim = false;
    }
  }
}


// ---------- Per-type reload functions for independent graph refresh ----------
async function reloadPingData() {
  state.loadingPing = true;
  const [from, to] = state.timeRange;
  const aggregateSec = computeAggregationBucketSec(new Date(from), new Date(to));

  try {
    const pingAgg = aggregateSec > 0;
    const newPingData: ProbeData[] = [];

    for (const p of state.probes) {
      try {
        const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
          from: toRFC3339(from), to: toRFC3339(to),
          limit: pingAgg ? undefined : 300, asc: false,
          aggregate: pingAgg ? aggregateSec : undefined, type: 'PING'
        });
        newPingData.push(...rows);
      } catch (err) { console.warn(`[Reload] PING probe ${p.id} failed:`, err); notifyDataLoadFailure(); }
    }

    state.pingData = newPingData;
    state.aggregationBucketSec = aggregateSec;
    if (loadedWindow && loadedWindow.bucketSec !== aggregateSec) loadedWindow = null;
    // Mirror the new data into agentPairData so views bound to pair.pingData
    // pick up the manual refresh too.
    rebuildAgentPairData();
    console.debug(`[Reload] PING: ${newPingData.length} rows`);
  } catch (e) {
    console.error('[Reload] PING failed:', e);
  } finally {
    state.loadingPing = false;
  }
}

async function reloadMtrData() {
  state.loadingMtr = true;
  const [from, to] = state.timeRange;

  try {
    const newMtrData: ProbeData[] = [];

    for (const p of state.probes) {
      try {
        const rows = await ProbeDataService.byProbe(workspaceID, p.id, {
          from: toRFC3339(from), to: toRFC3339(to),
          limit: 500, asc: false, type: 'MTR'
        });
        newMtrData.push(...rows);
      } catch (err) { console.warn(`[Reload] MTR probe ${p.id} failed:`, err); notifyDataLoadFailure(); }
    }

    state.mtrData = newMtrData;
    rebuildAgentPairData();
    console.debug(`[Reload] MTR: ${newMtrData.length} rows`);
  } catch (e) {
    console.error('[Reload] MTR failed:', e);
  } finally {
    state.loadingMtr = false;
  }
}

// Theme subscription for date picker
let themeUnsubscribe: (() => void) | null = null;

// Template ref to the date picker. Used by applyPickerRange to read the
// picker's internalModelValue on events that don't update v-model
// (preset clicks fire `auto-apply`, the "Select" button fires `select-date`).
const datePickerRef = ref<any>(null);

// Bridge for events the picker fires but which don't update v-model
// (auto-apply on preset clicks, select-date on the "Select" button). We
// read the picker's own internal state and re-use onTimeRangeUpdate so URL
// sync + watcher firing stay in one place.
const applyPickerRange = () => {
  const picker = datePickerRef.value;
  if (!picker) return;
  const v = picker.internalModelValue ?? picker.modelValue;
  if (!Array.isArray(v) || v.length !== 2 || !v[0] || !v[1]) return;
  onTimeRangeUpdate([new Date(v[0]), new Date(v[1])]);
};

// "Is anything refreshing right now?" — drives the picker disable, the
// header spinner, and feeds into the per-card overlays alongside the
// per-card loading flags. true on initial load (state.loading) and on any
// time-range-driven refresh while at least one loadMissing*Data / reloadData
// is in flight.
const isRefreshing = computed(() =>
  state.loading ||
  state.loadingTrafficSim ||
  state.loadingPing ||
  state.loadingMtr ||
  service.state.loading
);

// Ranges the user has been at, so a zoom can be undone one step at a time.
const rangeHistory = ref<TimeRange[]>([]);
let steppingBack = false;
function stepBackRange() {
  const prev = rangeHistory.value.pop();
  if (!prev) return;
  steppingBack = true;
  try {
    onTimeRangeUpdate(prev);
  } finally {
    steppingBack = false;
  }
}

// Handler for explicit time range updates from date picker or graph zoom
const onTimeRangeUpdate = (newRange: [Date, Date] | null) => {
  if (!newRange || newRange.length !== 2 || !newRange[0] || !newRange[1]) {
    console.warn('[Probe] Invalid time range update:', newRange);
    return;
  }
  console.debug('[Probe] Time range updated:', newRange[0].toISOString(), 'to', newRange[1].toISOString());

  // Handle 'all' range signal (from TrafficSimGraph)
  const isResetAll = newRange[0].getTime() === 0 && newRange[1].getTime() === 0;

  const previous: TimeRange = [new Date(state.timeRange[0]), new Date(state.timeRange[1])];
  if (isResetAll) {
    // Reset to default: last 3 hours (or let parent decide full range)
    state.timeRange = [new Date(Date.now() - 3 * 60 * 60 * 1000), new Date()];
  } else {
    // Keeps a zoom from going narrower than a minute or past the present.
    state.timeRange = clampRange(new Date(newRange[0]).getTime(), new Date(newRange[1]).getTime());
  }
  if (sameRange(previous, state.timeRange)) return;
  if (!steppingBack) {
    rangeHistory.value.push(previous);
    if (rangeHistory.value.length > 30) rangeHistory.value.shift();
  }

  // Sync to URL so time range is shareable/bookmarkable
  router.push({
    query: {
      ...router.currentRoute.value.query,
      from: state.timeRange[0].toISOString(),
      to: state.timeRange[1].toISOString()
    }
  });
};

onMounted(() => {
  // Apply URL time range if provided (e.g., from alert navigation)
  const urlTimeRange = getInitialTimeRange();
  state.timeRange = urlTimeRange;
  
  console.debug('[Probe] Mounted with initial timeRange:', state.timeRange[0]?.toISOString(), 'to', state.timeRange[1]?.toISOString());
  
  // Subscribe to theme changes for date picker
  themeUnsubscribe = themeService.onThemeChange((theme) => {
    isDark.value = theme === 'dark';
  });
  
  // Load initial data (timeRange is already set in reactive state)
  reloadData();
});

onUnmounted(() => {
  if (themeUnsubscribe) {
    themeUnsubscribe();
    themeUnsubscribe = null;
  }
});

// Debounced watch on timeRange. Two paths:
//   1) First load (no data yet) — full reloadData() so we get metadata, probes,
//      and a baseline dataset in one go.
//   2) Subsequent range changes (e.g. user clicks a preset or the Select
//      button in the date picker, or zooms inside a graph) — incremental
//      fetch for ALL types we display (trafficsim, ping, mtr). Existing data
//      is preserved; only the gap between the new range and what we already
//      hold is fetched. Each loader sets its own loadingX flag for the
//      per-card overlay; isRefreshing() is the OR of all of them.
let timeRangeDebounceTimer: number | null = null;
watch(
  () => [state.timeRange[0]?.getTime(), state.timeRange[1]?.getTime()],
  (newVal, oldVal) => {
    if (!newVal[0] || !newVal[1]) return;
    if (oldVal && newVal[0] === oldVal[0] && newVal[1] === oldVal[1]) return;

    console.debug('[Probe] Time range changed, debouncing...');

    if (timeRangeDebounceTimer) {
      clearTimeout(timeRangeDebounceTimer);
    }

    timeRangeDebounceTimer = window.setTimeout(() => {
      const [fromMs, toMs] = newVal as [number, number];
      const from = new Date(fromMs);
      const to = new Date(toMs);
      const hasAnyData =
        state.trafficSimData.length > 0 ||
        state.pingData.length > 0 ||
        state.mtrData.length > 0;
      // A page with only DNS, HTTP or TLS probes has nothing else to load.
      const onlyService = service.hasEntries.value && state.probes.every(p => isServiceType(p.type));
      if (onlyService) {
        loadServiceData();
      } else if (!hasAnyData) {
        console.debug('[Probe] No data yet — full reloadData()');
        reloadData();
      } else {
        if (service.hasEntries.value) loadServiceData();
        const plan = planLoad(loadedWindow, from, to);
        console.debug(`[Probe] Range [${from.toISOString()}..${to.toISOString()}]: ${plan}`);
        if (plan === 'replace') {
          // The range needs a different bucket size (finer when zooming in,
          // coarser when zooming out). The bucket the charts use for gap
          // detection switches when the new series land, not before.
          Promise.allSettled([
            reloadSeriesForRange(from, to, computeAggregationBucketSec(from, to)),
            loadMissingMtrData(from, to),
          ]).finally(rebuildAgentPairData);
        } else if (plan === 'fill') {
          Promise.allSettled([
            loadMissingTrafficSimData(from, to),
            loadMissingPingData(from, to),
            loadMissingMtrData(from, to),
          ]).finally(() => {
            if (loadedWindow) {
              loadedWindow = {
                fromMs: Math.min(loadedWindow.fromMs, from.getTime()),
                toMs: Math.max(loadedWindow.toMs, to.getTime()),
                bucketSec: loadedWindow.bucketSec,
              };
            }
            rebuildAgentPairData();
          });
        } else {
          loadMissingMtrData(from, to).finally(rebuildAgentPairData);
        }
      }
      timeRangeDebounceTimer = null;
    }, 200);
  }
);

// WebSocket subscription for real-time updates
const workspaceIdRef = ref<number | undefined>(Number(workspaceID) || undefined);
const probeIdRef = ref<number | undefined>(Number(probeID) || undefined);

const isLiveMode = computed(() => {
  if (!state.timeRange?.[1]) return false;
  const diffMs = Date.now() - state.timeRange[1].getTime();
  return diffMs < 5 * 60 * 1000;
});

// Handler for incoming live probe data
const handleLiveProbeData = (data: ProbeDataEvent) => {
  if (!isLiveMode.value) return;
  // Filter: Only accept data for the current probe or its reciprocal
  const mainProbeId = state.probe?.id;
  const recipProbeId = state.reciprocalProbe?.id;
  
  if (data.probe_id !== mainProbeId && data.probe_id !== recipProbeId) {
    // Data is for a different probe, ignore it
    return;
  }
  
  console.debug('[Probe] Live data received:', data.type, data.probe_id);
  
  // Convert WebSocket event to ProbeData format
  const probeData: ProbeData = {
    id: 0, // Will be assigned by addProbeDataUnique
    probe_id: data.probe_id,
    probe_agent_id: (data as any).probe_agent_id || data.agent_id, // Use broadcast field if available
    agent_id: data.agent_id,
    type: data.type as ProbeType,
    payload: data.payload,
    created_at: data.created_at,
    received_at: new Date().toISOString(),
    target: data.target || '',
    triggered: data.triggered || false,
    triggered_reason: '',
  };

  // Add to common bucket
  addProbeDataUnique(state.probeData, probeData);
  service.addLive(probeData);

  // Add to type-specific buckets
  if (data.type === 'PING') addProbeDataUnique(state.pingData, probeData);
  if (data.type === 'MTR') addProbeDataUnique(state.mtrData, probeData);
  if (data.type === 'TRAFFICSIM') addProbeDataUnique(state.trafficSimData, probeData);
  if (data.type === 'RPERF' && !(state.probe as any).server) addProbeDataUnique(state.rperfData, probeData);
  
  // For AGENT probes, route to the correct direction in agentPairData
  if (state.isAgentProbe && state.agentPairData.length > 0) {
    const mainProbeId = state.probe?.id;
    const recipProbeId = state.reciprocalProbe?.id;

    const addToPair = (pair: (typeof state.agentPairData)[0]) => {
      if (data.type === 'PING') addProbeDataUnique(pair.pingData, probeData);
      if (data.type === 'MTR') addProbeDataUnique(pair.mtrData, probeData);
      if (data.type === 'TRAFFICSIM') addProbeDataUnique(pair.trafficSimData, probeData);
    };

    if (data.probe_id === mainProbeId) {
      // New single-probe bidirectional format: forward and reverse rows share the
      // probe ID and are distinguished by the reporting agent (agent_id).
      let pair = state.agentPairData.find(p => p.probeId === mainProbeId && p.sourceAgentId === data.agent_id);
      if (!pair) {
        const forwardPair = state.agentPairData[0];
        if (data.agent_id === forwardPair.targetAgentId) {
          // First reverse-direction row since page load — create the reverse view live
          pair = {
            direction: 'reverse' as const,
            probeId: mainProbeId,
            sourceAgentId: forwardPair.targetAgentId,
            targetAgentId: forwardPair.sourceAgentId,
            sourceAgentName: forwardPair.targetAgentName,
            targetAgentName: forwardPair.sourceAgentName,
            pingData: [], mtrData: [], trafficSimData: [], rperfData: []
          };
          state.agentPairData.push(pair);
        } else {
          pair = forwardPair;
        }
      }
      if (pair) addToPair(pair);
    } else if (pairProbeIds(state.probe, state.probes, state.agentPairData[0]?.targetAgentId).has(data.probe_id)) {
      // A separate ping or traceroute probe toward the same agent.
      const forwardPair = state.agentPairData[0];
      if (forwardPair && data.agent_id === forwardPair.sourceAgentId) addToPair(forwardPair);
    } else if (recipProbeId && data.probe_id === recipProbeId) {
      // Legacy dual-probe format: reverse data lives under the reciprocal probe's ID
      const reversePair = state.agentPairData.find(p => p.probeId === recipProbeId);
      if (reversePair) addToPair(reversePair);
    }
  }
};

// ── AI Analysis popup data ─────────────────────────────────────────────
// Pulls the rich TrafficSim rows (jitter_avg/median/p95, p95RTT, p99RTT, MOS)
// for BOTH directions so the popup shows a quick glance of forward + return
// in a single window. Falls back to the API for probes that don't have
// local TrafficSim data.
const popupForwardRows = computed<TrafficSimResult[]>(() => {
  let rows: ProbeData[] = []
  if (state.isAgentProbe && state.agentPairData.length > 0) {
    // First pair is always the forward direction
    rows = state.agentPairData[0]?.trafficSimData || []
  } else {
    rows = state.trafficSimData
  }
  return transformToTrafficSimResult(rows)
})

const popupReverseRows = computed<TrafficSimResult[]>(() => {
  if (!state.isAgentProbe || state.agentPairData.length < 2) return []
  // Second pair is the reverse direction (target → source)
  return transformToTrafficSimResult(state.agentPairData[1]?.trafficSimData || [])
})

const popupForwardAgentName = computed(() => {
  if (state.isAgentProbe && state.agentPairData.length > 0) {
    return state.agentPairData[0]?.sourceAgentName || state.agent?.name
  }
  return state.agent?.name
})

const popupForwardTarget = computed(() => {
  if (state.isAgentProbe && state.agentPairData.length > 0) {
    return state.agentPairData[0]?.targetAgentName || state.target
  }
  return state.target
})

const popupReverseAgentName = computed(() => {
  if (state.isAgentProbe && state.agentPairData.length > 1) {
    return state.agentPairData[1]?.sourceAgentName
  }
  return state.agent?.name
})

const popupReverseTarget = computed(() => {
  if (state.isAgentProbe && state.agentPairData.length > 1) {
    return state.agentPairData[1]?.targetAgentName
  }
  return state.target
})

const popupTimeRange = computed<[Date, Date] | null>(() => {
  const r = state.timeRange
  if (!r || r.length !== 2) return null
  const [from, to] = r
  if (!(from instanceof Date) || !(to instanceof Date)) return null
  if (isNaN(from.getTime()) || isNaN(to.getTime())) return null
  return [from, to]
})

// Set up WebSocket subscription for this probe
const { connected: wsConnected } = useProbeSubscription(
  workspaceIdRef,
  probeIdRef,
  handleLiveProbeData
);

</script>

<template>
  <div class="container-fluid">
    <Title
        :history="[
        {title: 'Workspaces', link: '/workspaces'},
        {title: state.workspace.name || 'Loading...', link: `/workspaces/${state.workspace.id}`},
        {title: state.agent.name || 'Loading...', link: `/workspaces/${state.workspace.id}/agents/${state.agent.id}`},
      ]"
        :title="state.title"
        :subtitle="pageSubtitle">
      <div v-if="state.ready" class="d-flex gap-2 align-items-center date-picker-wrapper">
        <ProbeHealthPopup
          v-if="state.probe?.id && workspaceIdRef"
          :probe-id="state.probe.id"
          :workspace-id="workspaceIdRef"
          :agent-name="popupForwardAgentName"
          :target="popupForwardTarget"
          :traffic-sim-data="popupForwardRows"
          :reverse-traffic-sim-data="popupReverseRows"
          :reverse-agent-name="popupReverseAgentName"
          :reverse-target="popupReverseTarget"
          :current-time-range="popupTimeRange"
          trigger="click"
          @view-detail="showAnalysisModal = true"
        >
          <template #default="{ show }">
            <button
              class="btn btn-sm ai-analysis-toggle"
              title="AI analysis"
              @click="show"
            >
              <i class="bi bi-cpu me-1"></i>
              AI analysis
            </button>
          </template>
        </ProbeHealthPopup>
        <VueDatePicker
          ref="datePickerRef"
          v-model="state.timeRange"
          @update:model-value="onTimeRangeUpdate"
          @auto-apply="applyPickerRange"
          @select-date="applyPickerRange"
          :disabled="isRefreshing"
          :partial-range="false"
          range
          :dark="isDark"
          :enable-time-picker="true"
          :multi-calendars="true"
          :preset-dates="[
            { label: 'Last hour', value: [new Date(Date.now() - 60*60*1000), new Date()] },
            { label: 'Last 3 hours', value: [new Date(Date.now() - 3*60*60*1000), new Date()] },
            { label: 'Last 6 hours', value: [new Date(Date.now() - 6*60*60*1000), new Date()] },
            { label: 'Last 24 hours', value: [new Date(Date.now() - 24*60*60*1000), new Date()] },
            { label: 'Last 7 days', value: [new Date(Date.now() - 7*24*60*60*1000), new Date()] },
            { label: 'Last 30 days', value: [new Date(Date.now() - 30*24*60*60*1000), new Date()] }
          ]"
          format="MMM dd, yyyy HH:mm"
          preview-format="MMM dd, yyyy HH:mm"
          input-class-name="date-picker-input"
          menu-class-name="date-picker-menu"
          calendar-class-name="date-picker-calendar"
        />
        <div
          v-if="isRefreshing"
          class="spinner-border spinner-border-sm text-primary refresh-spinner"
          role="status"
          title="Refreshing data…"
        >
          <span class="visually-hidden">Refreshing…</span>
        </div>
      </div>
    </Title>
    
    <!-- Direction Selector for AGENT probes with bidirectional data (new single-probe
         format) and/or a reciprocal probe (legacy dual-probe format) -->
    <ChartRangeBar
      v-if="state.ready && hasChartSeries"
      :range="state.timeRange"
      :bucket-sec="state.aggregationBucketSec"
      :loading="isRefreshing"
      :can-go-back="rangeHistory.length > 0"
      @change="onTimeRangeUpdate"
      @back="stepBackRange"
    />

    <div v-if="state.ready && state.isAgentProbe && state.agentPairData.length > 1" class="direction-selector-wrapper mb-3">
      <div class="direction-selector">
        <div class="direction-label">
          <i class="bi bi-arrow-left-right"></i>
          <span>Direction</span>
        </div>
        <div class="direction-buttons" role="group" aria-label="probe direction">
          <button
            v-for="(pair, idx) in state.agentPairData"
            :key="`dir-${idx}`"
            type="button"
            class="direction-btn"
            :class="{ active: state.selectedDirection === idx }"
            @click="state.selectedDirection = idx">
            <i :class="pair.direction === 'forward' ? 'bi bi-arrow-right' : 'bi bi-arrow-left'"></i>
            <span class="agent-name">{{ pair.sourceAgentName }}</span>
            <span class="direction-arrow">→</span>
            <span class="agent-name">{{ pair.targetAgentName }}</span>
            <span v-if="pair.direction === 'reverse' && pair.probeId !== state.probe.id" class="ms-1 badge bg-secondary">reciprocal</span>
          </button>
        </div>
      </div>
    </div>
    
    <div v-if="state.ready" >
    <!-- Summary Card (from AgentProbe) 
    <div class="card mb-3" v-if="state.summary.totalDataPoints > 0">
      <div class="card-body">
        <h5 class="card-title">Summary</h5>
        <p>Total Data Points: {{ state.summary.totalDataPoints }}</p>
        <p>Reporting Agents: {{ state.summary.reportingAgents.join(', ') }}</p>
        <p>Target Agents: {{ state.summary.targetAgents.join(', ') }}</p>
        <p>Probe Types: {{ state.summary.probeTypes.join(', ') }}</p>
        <p>Counts: <span v-for="(count, type) in state.summary.dataCountByType" :key="type">{{ type }}: {{ count }}, </span></p>
      </div>
    </div>-->

    <!-- Available Targets (from AgentProbe) 
    <div class="card mb-3" v-if="state.availableTargets.length > 0">
      <div class="card-body">
        <h5 class="card-title">Available Targets</h5>
        <ul>
          <li v-for="t in state.availableTargets" :key="t.agent + '-' + t.group">
            Agent: {{ t.agent }}, Group: {{ t.group }}
          </li>
        </ul>
      </div>
    </div>-->

    <div class="row">
      <!-- Agent Probe Comparison View -->
      <div v-if="state.isAgentProbe && state.agentPairData.length > 0" class="col-12">
        <!-- Direction content - use v-if for proper D3/NetworkMap rendering -->
        <template v-for="(pair, index) in state.agentPairData" :key="`content-${index}`">
<div v-if="index === state.selectedDirection">
            <ProbeVerdict
              v-if="pair.pingData.length > 0 || pair.trafficSimData.length > 0"
              :target="pair.targetAgentName"
              :source="pair.sourceAgentName"
              :ping-results="transformPingDataMulti(pair.pingData)"
              :traffic-results="transformToTrafficSimResult(pair.trafficSimData)"
              :time-range="state.timeRange"
            />

            <div class="row">
              <!-- Traffic Sim Data (Primary for voice quality) -->
              <div class="col-lg-12 mb-3" v-if="pair.trafficSimData.length > 0">
                <div class="card h-100">
                  <div class="card-header">
                    <h6 class="mb-0">
                      <i class="bi bi-broadcast me-2"></i>
                      Simulated traffic ({{ pair.sourceAgentName }} → {{ pair.targetAgentName }})
                    </h6>
                  </div>
                  <div class="card-body position-relative">
                    <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                      <div class="spinner-border text-primary" role="status">
                        <span class="visually-hidden">Refreshing traffic data…</span>
                      </div>
                    </div>
                    <TrafficSimGraph :traffic-results="transformToTrafficSimResult(pair.trafficSimData)" :intervalSec="state.probe?.interval_sec || 60" :currentTimeRange="state.timeRange" @time-range-change="onTimeRangeUpdate" />
                  </div>
                </div>
              </div>

              <!-- Combined MOS Score Graph (derived from TrafficSim) -->
              <div class="col-lg-12 mb-3" v-if="pair.trafficSimData.length > 0">
                <div class="card h-100">
                  <div class="card-header">
                    <h6 class="mb-0">
                      <i class="bi bi-reception-4 me-2"></i>
                      Voice quality score ({{ pair.sourceAgentName }} → {{ pair.targetAgentName }})
                    </h6>
                  </div>
                  <div class="card-body position-relative">
                    <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                      <div class="spinner-border text-primary" role="status">
                        <span class="visually-hidden">Refreshing voice quality data…</span>
                      </div>
                    </div>
                    <MosGraph
                      :traffic-sim-results="transformToTrafficSimResult(pair.trafficSimData)"
                      :intervalSec="state.probe?.interval_sec || 60"
                      :currentTimeRange="state.timeRange"
                      @time-range-change="onTimeRangeUpdate"
                    />
                  </div>
                </div>
              </div>

              <!-- Ping/Latency Data (shown when configured and either loading or has data) -->
              <div class="col-lg-12 mb-3" v-if="pair.pingData.length > 0 || state.loading || state.loadingPing">
                <div class="card h-100">
                  <div class="card-header d-flex justify-content-between align-items-center">
                    <h6 class="mb-0">
                      <i class="bi bi-speedometer2 me-2"></i>
                      Latency ({{ pair.sourceAgentName }} → {{ pair.targetAgentName }})
                    </h6>
                    <button
                      class="btn btn-sm btn-outline-primary"
                      @click="reloadPingData"
                      :disabled="state.loadingPing"
                      title="Reload latency data" aria-label="Reload latency data"
                    >
                      <i class="bi" :class="state.loadingPing ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                    </button>
                  </div>
                  <div class="card-body position-relative">
                    <div v-if="state.loadingPing" class="graph-loading-overlay" aria-live="polite">
                      <div class="spinner-border text-primary" role="status">
                        <span class="visually-hidden">Refreshing latency data…</span>
                      </div>
                    </div>
                    <div v-if="(state.loading || state.loadingPing) && pair.pingData.length === 0" class="text-center py-4">
                      <div class="spinner-border spinner-border-sm text-primary me-2" role="status"></div>
                      <span class="text-muted">Waiting for latency data…</span>
                    </div>
                    <div v-else-if="pair.pingData.length === 0" class="text-center py-4 text-muted">
                      <i class="bi bi-broadcast-pin fs-1 mb-2 d-block"></i>
                      <p class="mb-0">No latency data available for this direction</p>
                    </div>
                    <LatencyGraph v-else :pingResults="transformPingDataMulti(pair.pingData)" :intervalSec="state.probe?.interval_sec || 60" :aggregationBucketSec="state.aggregationBucketSec" :currentTimeRange="state.timeRange" @time-range-change="onTimeRangeUpdate" />
                  </div>
                </div>
              </div>

              <!-- No data message when none of the probe types have data -->
              <div class="col-lg-12 mb-3" v-if="pair.trafficSimData.length === 0 && pair.pingData.length === 0 && !state.loading && !state.loadingTrafficSim && !state.loadingPing && !state.loadingMtr">
                <div class="card h-100">
                  <div class="card-body text-center py-5">
                    <i class="bi bi-inbox fs-1 text-muted mb-3"></i>
                    <h5 class="text-muted">No data collected</h5>
                    <p class="text-muted">Waiting for probe data to be collected. Try adjusting the time range or check agent connectivity.</p>
                  </div>
                </div>
              </div>

              <!-- MTR Data -->
              <div class="col-12 mb-3">
                <div class="card">
                <div class="card-header d-flex justify-content-between align-items-center">
                  <h6 class="mb-0">
                    <i class="bi bi-diagram-3 me-2"></i>
                    Traceroutes ({{ pair.sourceAgentName }} → {{ pair.targetAgentName }})
                  </h6>
                  <button
                    class="btn btn-sm btn-outline-primary"
                    @click="reloadMtrData"
                    :disabled="state.loadingMtr"
                    title="Reload traceroute data" aria-label="Reload traceroute data"
                  >
                    <i class="bi" :class="state.loadingMtr ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                  </button>
                </div>
                <div class="card-body position-relative">
                  <div v-if="state.loadingMtr" class="graph-loading-overlay" aria-live="polite">
                    <div class="spinner-border text-primary" role="status">
                      <span class="visually-hidden">Refreshing traceroute data…</span>
                    </div>
                  </div>
                  <div v-if="(state.loading || state.loadingMtr) && pair.mtrData.length === 0" class="text-center py-4">
                    <div class="spinner-border spinner-border-sm text-primary me-2" role="status"></div>
                    <span class="text-muted">Loading traceroute data...</span>
                  </div>
                  <div v-else-if="pair.mtrData.length === 0" class="text-center py-4 text-muted">
                    <i class="bi bi-diagram-3 fs-1 mb-2 d-block"></i>
                    <p class="mb-0">No traceroute data available for this direction</p>
                  </div>
                  <template v-else>
                    <!-- Key to force re-render on tab change -->
                    <NetworkMap
                      :key="`mtr-map-${index}-${activeTabIndex}`"
                      :mtrResults="transformMtrDataMulti(pair.mtrData)"
                      @node-select="(node: any) => { state.selectedMtrData = pair.mtrData; onNodeSelect(node); }"
                    />
                    <div class="mtr-help-text">
                      <i class="bi bi-info-circle"></i> Each circle is a hop, coloured by its latency and loss. Click one to see its details.
                    </div>

                    <!-- MTR Summary with route aggregation for AGENT probes -->
                    <MtrSummary
                      :mtr-data="pair.mtrData"
                      @show-all-traces="showMtrModal = true; state.selectedMtrData = pair.mtrData"
                    />
</template>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </template>
      </div>
      
      <!-- No data state for agent probes when no pairs have data -->
      <div v-else-if="state.isAgentProbe && !state.loading && state.agentPairData.length === 0" class="col-12">
        <div class="card mb-3">
          <div class="card-body text-center py-5">
            <i class="bi bi-inbox fs-1 text-muted mb-3"></i>
            <h5 class="text-muted">No agent-to-agent data available</h5>
            <p class="text-muted">Waiting for probe data to be collected. Try adjusting the time range or check agent connectivity.</p>
          </div>
        </div>
      </div>


<!-- Original probe views for non-AGENT probes -->
        <template v-if="!state.isAgentProbe">
          <div v-if="!serviceFirst && (state.pingData.length > 0 || state.trafficSimData.length > 0)" class="col-12">
            <ProbeVerdict
              :target="state.title"
              :source="state.agent?.name"
              :ping-results="transformPingDataMulti(state.pingData)"
              :traffic-results="transformToTrafficSimResult(state.trafficSimData)"
              :time-range="state.timeRange"
            />
          </div>
          <div v-for="e in service.state.entries" :key="e.probe.id" class="col-12" :class="{ 'order-first': serviceFirst }">
            <ServiceResults
              :probe="e.probe" :rows="e.rows" :failed="e.failed" :limited="e.limited"
              :loading="service.state.loading" :time-range="state.timeRange" @retry="loadServiceData"
            />
          </div>

          <div v-if="hasNoData && !isRefreshing" class="col-12">
            <StateBlock
              icon="bi-clock-history" title="No results in this time range"
              message="Pick a longer range, or check that the agent is online."
            />
          </div>

          <!-- TrafficSim Graph (Primary for voice quality) -->
          <div class="col-sm-12" v-if="containsProbeType('TRAFFICSIM') && state.trafficSimData.length > 0">
            <div class="card mb-3">
              <div class="card-header">
                <h5 class="card-title mb-0">Simulated traffic</h5>
                <small class="text-muted">{{ PROBE_TYPES.TRAFFICSIM.what }}</small>
              </div>
              <div class="card-body position-relative">
                <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                  <div class="spinner-border text-primary" role="status">
                    <span class="visually-hidden">Refreshing traffic data…</span>
                  </div>
                </div>
                <TrafficSimGraph :traffic-results="transformToTrafficSimResult(state.trafficSimData)" :intervalSec="state.probe?.interval_sec || 60" :currentTimeRange="state.timeRange" @time-range-change="onTimeRangeUpdate" />
              </div>
            </div>
          </div>

          <!-- Combined MOS Score Graph (derived from TrafficSim) -->
          <div class="col-sm-12" v-if="containsProbeType('TRAFFICSIM') && state.trafficSimData.length > 0">
            <div class="card mb-3">
              <div class="card-body position-relative">
                <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                  <div class="spinner-border text-primary" role="status">
                    <span class="visually-hidden">Refreshing voice quality data…</span>
                  </div>
                </div>
                <div class="d-flex justify-content-between align-items-center mb-1">
                <h5 class="card-title mb-0">Call quality (MOS)</h5>
                <router-link
                  v-if="state.probe?.id"
                  :to="`/workspaces/${state.workspace?.id || currentWorkspaceId()}/probes/${state.probe.id}/voice-report`"
                  class="btn btn-sm btn-outline-primary"
                  title="Open the live voice quality report for this probe"
                >
                  <i class="bi bi-file-earmark-text"></i>
                  View report
                </router-link>
              </div>
                <p class="card-text text-muted">{{ VOICE_QUALITY_WHAT }}</p>
                <MosGraph
                  :traffic-sim-results="transformToTrafficSimResult(state.trafficSimData)"
                  :intervalSec="state.probe?.interval_sec || 60"
                  :currentTimeRange="state.timeRange"
                  @time-range-change="onTimeRangeUpdate"
                />
              </div>
            </div>
          </div>

          <!-- Ping/Latency Graph (shown when configured and either loading or has data) -->
          <div class="col-sm-12" v-if="containsProbeType('PING') && (state.pingData.length > 0 || state.loading || state.loadingPing)">
            <div class="card mb-3">
              <div class="card-header d-flex justify-content-between align-items-center">
                <div>
                  <h5 class="card-title mb-0">Latency</h5>
                  <small class="text-muted">{{ PROBE_TYPES.PING.what }}</small>
                </div>
                <button
                  class="btn btn-sm btn-outline-primary"
                  @click="reloadPingData"
                  :disabled="state.loadingPing"
                  title="Reload latency data" aria-label="Reload latency data"
                >
                  <i class="bi" :class="state.loadingPing ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                </button>
              </div>
              <div class="card-body position-relative">
                <div v-if="state.loadingPing" class="graph-loading-overlay" aria-live="polite">
                  <div class="spinner-border text-primary" role="status">
                    <span class="visually-hidden">Refreshing latency data…</span>
                  </div>
                </div>
                <div v-if="(state.loading || state.loadingPing) && state.pingData.length === 0" class="text-center py-5">
                  <div class="spinner-border text-primary" role="status">
                    <span class="visually-hidden">Loading…</span>
                  </div>
                  <h3 class="mt-3 text-muted">Waiting for latency data…</h3>
                  <p class="text-muted">The probe is configured but no data has been collected yet</p>
                </div>
                <div v-else-if="state.pingData.length === 0" class="text-center py-5">
                  <i class="bi bi-broadcast-pin fs-1 text-muted mb-3"></i>
                  <h5 class="text-muted">No latency data available</h5>
                  <p class="text-muted">No PING data found for the selected time range</p>
                </div>
                <LatencyGraph v-else :pingResults="transformPingDataMulti(state.pingData)" :intervalSec="state.probe?.interval_sec || 60" :aggregationBucketSec="state.aggregationBucketSec" :currentTimeRange="state.timeRange" @time-range-change="onTimeRangeUpdate" />
              </div>
            </div>
          </div>

      <!-- MTR Map and Table -->
      <div class="col-sm-12" v-if="containsProbeType('MTR')">
        <div class="card mb-3">
          <div class="card-body position-relative">
            <div v-if="state.loadingMtr" class="graph-loading-overlay" aria-live="polite">
              <div class="spinner-border text-primary" role="status">
                <span class="visually-hidden">Refreshing traceroute data…</span>
              </div>
            </div>
            <div class="d-flex justify-content-between align-items-start mb-3">
              <div>
                <h5 class="card-title mb-0">Traceroutes</h5>
                <p class="card-text text-muted mb-0">{{ PROBE_TYPES.MTR.what }}</p>
              </div>
            </div>

            <div v-if="(state.loading || state.loadingMtr) && state.mtrData.length === 0" class="text-center py-5">
              <div class="spinner-border text-primary" role="status">
                <span class="visually-hidden">Loading...</span>
              </div>
              <h3 class="mt-3 text-muted">Loading traceroute data...</h3>
              <p class="text-muted">Please wait while we fetch the data</p>
            </div>
            <div v-else-if="state.mtrData.length === 0" class="text-center py-5">
              <i class="bi bi-diagram-3 fs-1 text-muted mb-3"></i>
              <h5 class="text-muted">No traceroute data available</h5>
              <p class="text-muted">No MTR data found for the selected time range</p>
            </div>
            <div v-else>
              <NetworkMap :mtrResults="transformMtrDataMulti(state.mtrData)" @node-select="onNodeSelect" />
              <div class="mtr-help-text">
                <i class="bi bi-info-circle"></i> Each circle is a hop, coloured by its latency and loss. Click one to see its details.
              </div>

              <!-- MTR Summary with route aggregation -->
              <MtrSummary
                :mtr-data="state.mtrData"
                @show-all-traces="showMtrModal = true"
              />
            </div>
          </div>
        </div>
      </div>
      </template>
    </div>
  </div>

  <!-- Loading state for entire page -->
  <div v-else-if="state.loading" class="container-fluid">
    <div class="d-flex justify-content-center align-items-center" style="min-height: 80vh;">
      <div class="text-center">
        <div class="spinner-border text-primary mb-3" style="width: 3rem; height: 3rem;" role="status">
          <span class="visually-hidden">Loading...</span>
        </div>
        <h3 class="text-muted">Loading probe data...</h3>
        <p class="text-muted">Fetching monitoring information</p>
      </div>
    </div>
  </div>
  
  <!-- Error state -->

  <!-- MTR Detail Modal -->
  <MtrDetailModal 
    :visible="showMtrModal" 
    :node="selectedNode" 
    :mtr-results="state.selectedMtrData.length > 0 ? state.selectedMtrData : state.mtrData" 
    @close="closeMtrModal" 
  />

  <!-- AI Analysis Modal -->
  <Transition name="modal-fade">
    <div v-if="showAnalysisModal && state.probe?.id && workspaceIdRef" class="analysis-modal-backdrop" @click.self="showAnalysisModal = false">
      <div class="analysis-modal-container">
        <div class="analysis-modal-header">
          <h3><i class="bi bi-cpu"></i> AI analysis</h3>
          <span class="analysis-modal-subtitle">{{ state.title }}</span>
          <button class="close-btn" @click="showAnalysisModal = false">
            <i class="bi bi-x-lg"></i>
          </button>
        </div>
        <div class="analysis-modal-body">
          <ProbeAnalysisView
            :workspace-id="workspaceIdRef"
            :probe-id="state.probe.id"
            :traffic-sim-data="popupForwardRows"
            :reverse-traffic-sim-data="popupReverseRows"
            :current-time-range="popupTimeRange"
          />
        </div>
      </div>
    </div>
  </Transition>
</div>
</template>

<style lang="scss" scoped>
.container-fluid { 
  padding: 1rem; 
}
.mb-3 { 
  margin-bottom: 1rem; 
}
.check-grid {
  display: grid;
  width: 100%;
  height: 100%;
  grid-template-columns: repeat(6, 1fr);
  grid-template-rows: repeat(12, minmax(8rem, 1fr));
  grid-gap: 0.5rem;
}

/* Loading spinner animation */
.spinner-border {
  animation: spinner-border .75s linear infinite;
}

/* Small header spinner shown next to the date picker while data refreshes. */
.refresh-spinner {
  flex-shrink: 0;
}

/* Overlay placed on top of a card body while its underlying data is being
   refreshed. pointer-events: none so tooltips / hover still work; the
   semi-transparent background makes it obvious the graph is stale without
   fully hiding it. */
.graph-loading-overlay {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgba(255, 255, 255, 0.55);
  border-radius: 0 0 0.5rem 0.5rem;
  z-index: 5;
  pointer-events: none;
  backdrop-filter: blur(1px);
  animation: fade-in 120ms ease-out;
}

@keyframes fade-in {
  from { opacity: 0; }
  to   { opacity: 1; }
}

[data-theme="dark"] .graph-loading-overlay {
  background: rgba(15, 23, 42, 0.55);
}

/* MTR help text */
.mtr-help-text {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-top: 0.75rem;
  padding: 0.5rem 0.75rem;
  background: var(--nw-accent-soft);
  border-radius: 6px;
  color: var(--nw-accent);
  font-size: 0.85rem;
}

/* Custom badge colors */
.badge.bg-orange {
  /* No orange status token; literal brand-orange badge */
  background-color: #f97316 !important;
  color: white;
}

/* Spin animation for reload buttons */
.spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* Direction Selector */
.direction-selector-wrapper {
  padding: 0 0.5rem;
}

.direction-selector {
  display: flex;
  align-items: center;
  gap: 1rem;
  padding: 0.75rem 1rem;
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 8px;
  box-shadow: 0 1px 3px rgba(0, 0, 0, 0.08);
}

.direction-label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--nw-text-muted);
  font-size: 0.875rem;
  font-weight: 500;
  white-space: nowrap;
}

.direction-label i {
  font-size: 1rem;
}

.direction-buttons {
  display: flex;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.direction-btn {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 1rem;
  background: var(--nw-surface-sunken);
  border: 2px solid transparent;
  border-radius: 6px;
  cursor: pointer;
  font-size: 0.875rem;
  font-weight: 500;
  color: var(--nw-text);
  transition: all 0.2s ease;
}

.direction-btn:hover {
  background: var(--nw-accent-soft);
  border-color: color-mix(in srgb, var(--nw-accent) 30%, transparent);
}

.direction-btn.active {
  background: var(--nw-accent-solid);
  border-color: var(--nw-accent);
  color: var(--nw-on-accent);
}

.direction-btn.active .direction-arrow {
  color: color-mix(in srgb, var(--nw-on-accent) 80%, transparent);
}

.direction-btn .agent-name {
  font-weight: 600;
}

.direction-btn .direction-arrow {
  color: var(--nw-text-muted);
  font-weight: 400;
}

.direction-btn i {
  font-size: 0.75rem;
  opacity: 0.7;
}

/* Dark mode: buttons sit one step above the surface */
[data-theme="dark"] .direction-btn {
  background: var(--nw-surface-active);
}

/* Date Picker Styling */
.date-picker-wrapper {
  min-width: 280px;
}

@media (max-width: 575.98px) {
  .date-picker-wrapper { flex-wrap: wrap; min-width: 0; }
}

:global(.date-picker-input) {
  padding: 8px 32px 8px 36px !important; /* room for the calendar and clear icons */
  border-radius: 8px !important;
  border: 1px solid var(--nw-border) !important;
  font-size: 14px !important;
  min-width: 360px;
  background: var(--nw-surface) !important;
  color: var(--nw-text) !important;
  transition: all 0.2s ease !important;
}

:global(.date-picker-input:hover) {
  border-color: var(--nw-accent) !important;
}

:global(.date-picker-input:focus) {
  border-color: var(--nw-accent) !important;
  box-shadow: var(--nw-focus-ring) !important;
  outline: none !important;
}

@media (max-width: 575.98px) {
  :global(.date-picker-input) { min-width: 0; }
}

/* Dark mode date picker input */
:global([data-theme="dark"] .date-picker-input) {
  border-color: var(--nw-border-strong) !important;
}

:global([data-theme="dark"] .date-picker-input:hover) {
  border-color: var(--nw-accent) !important;
}

/* Date picker menu styling */
:global(.dp__menu) {
  border-radius: 12px !important;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.15) !important;
  border: 1px solid var(--nw-border) !important;
}

:global([data-theme="dark"] .dp__menu) {
  border-color: var(--nw-border-strong) !important;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.4) !important;
}

/* Preset dates sidebar */
:global(.dp__preset_ranges) {
  border-right: 1px solid var(--nw-border) !important;
  padding: 8px !important;
}

:global([data-theme="dark"] .dp__preset_ranges) {
  border-right-color: var(--nw-border-strong) !important;
}

:global(.dp__preset_range) {
  padding: 8px 12px !important;
  border-radius: 6px !important;
  margin-bottom: 4px !important;
  font-size: 13px !important;
  transition: all 0.15s ease !important;
}

:global(.dp__preset_range:hover) {
  background: var(--nw-accent-soft) !important;
  color: var(--nw-accent) !important;
}

/* Calendar cells */
:global(.dp__cell_inner) {
  border-radius: 6px !important;
  transition: all 0.15s ease !important;
}

:global(.dp__today) {
  border-color: var(--nw-accent) !important;
}

:global(.dp__active_date),
:global(.dp__range_start),
:global(.dp__range_end) {
  background: var(--nw-accent-solid) !important;
  color: var(--nw-on-accent) !important;
}

:global(.dp__range_between) {
  background: color-mix(in srgb, var(--nw-accent) 15%, transparent) !important;
}

/* AI Analysis Toggle Button */
.ai-analysis-toggle {
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  color: var(--bs-secondary-color);
  font-weight: 500;
  font-size: 0.85rem;
  padding: 0.5rem 1rem;
  border-radius: 0.5rem;
  transition: all 0.2s ease;
  white-space: nowrap;
  cursor: pointer;
  display: flex;
  align-items: center;
  gap: 0.5rem;
}
.ai-analysis-toggle:hover {
  border-color: var(--bs-primary);
  color: var(--bs-primary);
  background: var(--bs-primary-bg-subtle);
}
.ai-analysis-toggle.active {
  background: var(--bs-primary);
  border-color: var(--bs-primary);
  color: var(--bs-white);
}

/* AI Analysis Modal */
.analysis-modal-backdrop {
  position: fixed;
  inset: 0;
  background: rgba(var(--bs-dark-rgb), 0.5);
  backdrop-filter: blur(4px);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 9999;
  padding: 1rem;
}
.analysis-modal-container {
  background: var(--bs-body-bg);
  border-radius: 16px;
  width: 100%;
  max-width: 700px;
  max-height: 85vh;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  box-shadow: 0 24px 64px rgba(var(--bs-dark-rgb), 0.3);
  border: 1px solid var(--bs-border-color);
}
.analysis-modal-header {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 1.25rem 1.5rem;
  border-bottom: 1px solid var(--bs-border-color);
  background: var(--bs-tertiary-bg);
}
.analysis-modal-header h3 {
  margin: 0;
  font-size: 1.15rem;
  font-weight: 600;
  color: var(--bs-body-color);
  display: flex;
  align-items: center;
  gap: 0.5rem;
  white-space: nowrap;
}
.analysis-modal-subtitle {
  font-size: 0.85rem;
  color: var(--bs-secondary-color);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
}
.analysis-modal-header .close-btn {
  background: transparent;
  border: none;
  color: var(--bs-secondary-color);
  padding: 0.5rem;
  cursor: pointer;
  border-radius: 8px;
  transition: all 0.2s;
  margin-left: auto;
  flex-shrink: 0;
  width: 36px;
  height: 36px;
  display: flex;
  align-items: center;
  justify-content: center;
}
.analysis-modal-header .close-btn:hover {
  color: var(--bs-body-color);
  background: var(--bs-secondary-bg);
}
.analysis-modal-body {
  flex: 1;
  overflow-y: auto;
  padding: 1.5rem;
}

/* Modal fade transition */
.modal-fade-enter-active,
.modal-fade-leave-active {
  transition: opacity 0.2s ease;
}
.modal-fade-enter-active .analysis-modal-container,
.modal-fade-leave-active .analysis-modal-container {
  transition: transform 0.2s ease;
}
.modal-fade-enter-from,
.modal-fade-leave-to {
  opacity: 0;
}
.modal-fade-enter-from .analysis-modal-container {
  transform: scale(0.95);
}
.modal-fade-leave-to .analysis-modal-container {
  transform: scale(0.95);
}

/* ===== Theme now uses Bootstrap CSS variables ===== */
/* Light/dark mode handled automatically via Bootstrap variables */
[data-theme="light"] .analysis-modal-header .close-btn:hover {
  color: var(--nw-text);
  background: rgba(0, 0, 0, 0.05);
}

</style>