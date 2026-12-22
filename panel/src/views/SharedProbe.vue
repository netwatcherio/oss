<script lang="ts" setup>
import { ref, onMounted, onUnmounted, computed, reactive, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import { PublicShareService } from '@/services/apiService';
import { since } from '@/time';
import { toast } from '@/composables/useToast';
import LatencyGraph from '@/components/PingGraph.vue';
import TrafficSimGraph from '@/components/TrafficSimGraph.vue';
import MosGraph from '@/components/MosGraph.vue';
import NetworkMap from '@/components/NetworkMap.vue';
import MtrTable from '@/components/MtrTable.vue';
import MtrSummary from '@/components/MtrSummary.vue';
import MtrDetailModal from '@/components/MtrDetailModal.vue';
import VueDatePicker from '@vuepic/vue-datepicker';
import '@vuepic/vue-datepicker/dist/main.css';
import { themeService, type Theme } from '@/services/themeService';
import type { PingResult, MtrResult, TrafficSimResult, ProbeData, Probe } from '@/types';
import { findProbesByInitialTarget } from '@/utils/probeGrouping';
import { addProbeDataUnique, memoByRows } from '@/utils/probeData';
import { SharedWebSocketService } from '@/services/sharedWebSocketService';
import type { ProbeDataPayload } from '@/composables/useSharedWebSocket';

const route = useRoute();
const router = useRouter();

const token = computed(() => route.params.token as string);
const probeId = computed(() => Number(route.params.probeId));

// Session storage key for password
const getSessionKey = () => `share_password_${token.value}`;

// One toast for any failed data fetch; identical toasts collapse.
function notifyDataLoadFailure() {
    toast.warning("Some probe data couldn't be loaded, so charts may be incomplete. Try reloading the page.", { title: 'Partial data' });
}

// Theme detection for date picker and toggle
const isDark = ref(themeService.getTheme() === 'dark');
const currentTheme = ref<Theme>(themeService.getTheme());
let themeUnsubscribe: (() => void) | null = null;

function toggleTheme() {
    themeService.toggle();
}

// State
const loading = ref(true);
const error = ref<string | null>(null);
const requiresPassword = ref(false);
const passwordInput = ref('');
const passwordError = ref<string | null>(null);
const authenticatedPassword = ref<string | null>(null);

// Agent/Probe data
const agent = ref<any>(null);
const probe = ref<any>(null);
const probeAgent = ref<any>(null);  // Target agent for AGENT probes
const probes = ref<any[]>([]);  // All probes for context

// Probe data
const state = reactive({
    pingData: [] as ProbeData[],
    mtrData: [] as ProbeData[],
    trafficSimData: [] as ProbeData[],
    matchingProbes: [] as Probe[],  // All probes sharing the same target (like Probe.vue)
    timeRange: [new Date(Date.now() - 3*60*60*1000), new Date()] as [Date, Date],
    title: '' as string,
    ready: false,
    aggregationBucketSec: 0,  // Current aggregation bucket size (0 = no aggregation)
    // AGENT probe bidirectional support (matching Probe.vue)
    isAgentProbe: false,
    reciprocalProbe: null as any,
    selectedDirection: 0,  // 0 = forward, 1 = reverse
    agentPairData: [] as Array<{
        direction: 'forward' | 'reverse';
        probeId: number;
        sourceAgentId: number;
        targetAgentId: number;
        sourceAgentName: string;
        targetAgentName: string;
        pingData: ProbeData[];
        mtrData: ProbeData[];
        trafficSimData: ProbeData[];
    }>,
    // Data from the reciprocal probe (a different probe_id, owned by the
    // target agent). Stored separately because rebuildAgentPairData filters
    // by mainProbeId — reciprocal data would otherwise be dropped. Merged
    // into the reverse pair by buildAgentPairData.
    reciprocalData: { pingData: [] as ProbeData[], mtrData: [] as ProbeData[], trafficSimData: [] as ProbeData[] },
    // Per-type loading states for independent reload
    loadingPing: false,
    loadingMtr: false,
    loadingTrafficSim: false,
});

// Computed: get the active direction's data for AGENT probes
const activePingData = computed(() => {
    if (state.isAgentProbe && state.agentPairData.length > 0) {
        const pair = state.agentPairData[state.selectedDirection] || state.agentPairData[0];
        return pair?.pingData || [];
    }
    return state.pingData;
});

const activeMtrData = computed(() => {
    if (state.isAgentProbe && state.agentPairData.length > 0) {
        const pair = state.agentPairData[state.selectedDirection] || state.agentPairData[0];
        return pair?.mtrData || [];
    }
    return state.mtrData;
});

const activeTrafficSimData = computed(() => {
    if (state.isAgentProbe && state.agentPairData.length > 0) {
        const pair = state.agentPairData[state.selectedDirection] || state.agentPairData[0];
        return pair?.trafficSimData || [];
    }
    return state.trafficSimData;
});

// MTR Modal state (matching Probe.vue)
const showMtrModal = ref(false);
const selectedNode = ref<{ id: string; hostname?: string; ip?: string; hopNumber: number } | null>(null);
const showAllTraces = ref(false);  // For "View All Traces" modal

const onNodeSelect = (node: any) => {
    selectedNode.value = node;
    showMtrModal.value = true;
};

const closeMtrModal = () => {
    showMtrModal.value = false;
    selectedNode.value = null;
    showAllTraces.value = false;
};

// Handler for MtrSummary's "View All Traces" button
const onShowAllTraces = () => {
    selectedNode.value = null;  // Clear node to show all traces
    showAllTraces.value = true;
    showMtrModal.value = true;
};

// MTR Pagination state (matching Probe.vue)
const mtrPage = ref(1);
const mtrPageSize = 10;

// Filter for notable MTR results (triggered, route changes, high loss)
const getNotableMtrResults = (mtrData: ProbeData[]): ProbeData[] => {
    // Return all for now - could filter to only notable traces
    return [...mtrData].sort((a, b) => 
        new Date(b.created_at).getTime() - new Date(a.created_at).getTime()
    );
};

const getPaginatedMtrResults = (mtrData: ProbeData[], page: number) => {
    const notable = getNotableMtrResults(mtrData);
    const start = (page - 1) * mtrPageSize;
    const end = page * mtrPageSize;
    return {
        items: notable.slice(start, end),
        total: notable.length,
        currentPage: page,
        totalPages: Math.ceil(notable.length / mtrPageSize),
        hasNext: end < notable.length,
        hasPrev: page > 1
    };
};

const goToMtrPage = (page: number) => {
    mtrPage.value = page;
};

// Transform MTR data for NetworkMap component
function transformMtrDataMultiRaw(rows: ProbeData[]): MtrResult[] {
    return rows.map((r) => r.payload as MtrResult).filter(Boolean);
}
const transformMtrDataMulti = memoByRows(transformMtrDataMultiRaw);

// Helper: format date to RFC3339
function toRFC3339(v?: Date | string | number): string {
    return v instanceof Date ? v.toISOString() : typeof v === 'number' ? new Date(v).toISOString() : v || '';
}

// Transform PING data for graph
function transformPingDataMultiRaw(rows: ProbeData[]): PingResult[] {
    return rows.map((r) => {
        const p = r.payload as any;
        if (!p) return null;
        
        const isAggregated = 'avgLatency' in p || 'minLatency' in p || 'latency' in p;
        
        if (isAggregated) {
            const MS_TO_NS = 1e6;
            return {
                start_timestamp: new Date(r.created_at),
                stop_timestamp: new Date(r.created_at),
                packets_recv: p.packetsRecv || 0,
                packets_sent: p.packetsSent || 0,
                packets_recv_duplicates: 0,
                packet_loss: p.packetLoss || 0,
                addr: '',
                min_rtt: (p.minLatency || 0) * MS_TO_NS,
                max_rtt: (p.maxLatency || 0) * MS_TO_NS,
                avg_rtt: (p.avgLatency || p.latency || 0) * MS_TO_NS,
                std_dev_rtt: 0
            } as PingResult;
        } else {
            return p as PingResult;
        }
    }).filter(Boolean) as PingResult[];
}
const transformPingDataMulti = memoByRows(transformPingDataMultiRaw);

// Transform MTR data
function transformMtrData(data: ProbeData): MtrResult {
    return data.payload as MtrResult;
}

// Transform TrafficSim data (kept in sync with Probe.vue's normalization).
// Raw agent cycles emit "MOS"/"RFactor"/"timestamp"/"outOfOrder"; controller
// aggregated buckets emit "mos"/"rFactor"/"reportTime"/"outOfSequence".
// Legacy (non-VoIP) rows omit the VoIP fields — left undefined so the graph
// falls back to its client-side MOS estimate.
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
            mosScore: p?.mosScore ?? p?.mos ?? p?.MOS,
            mos: p?.mos ?? p?.MOS,
            rFactor: p?.rFactor ?? p?.RFactor,
            mosQuality: p?.mosQuality,
            lostPackets: p?.lostPackets ?? 0,
            totalPackets: p?.totalPackets ?? 0,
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
            reportTime: p?.timestamp ?? p?.reportTime ?? r.created_at,
        };
    }).sort((a, b) => new Date(a.reportTime).getTime() - new Date(b.reportTime).getTime());
}
const transformToTrafficSimResult = memoByRows(transformToTrafficSimResultRaw);

// Calculate aggregation bucket size based on time range (matching Probe.vue logic)
// Goal: aim for ~500 data points regardless of time range
function calculateAggregateBucket(from: Date, to: Date): number {
    const rangeMs = to.getTime() - from.getTime();
    const rangeSec = rangeMs / 1000;
    const targetPoints = 500;
    
    if (rangeSec <= 60) return 0; // No aggregation for < 1 minute
    
    const idealBucket = Math.ceil(rangeSec / targetPoints);
    
    // Round to nice intervals
    if (idealBucket <= 10) return 10;
    if (idealBucket <= 30) return 30;
    if (idealBucket <= 60) return 60;
    if (idealBucket <= 120) return 120;
    if (idealBucket <= 300) return 300;
    if (idealBucket <= 600) return 600;
    if (idealBucket <= 1800) return 1800;
    if (idealBucket <= 3600) return 3600;
    if (idealBucket <= 7200) return 7200;
    if (idealBucket <= 14400) return 14400;
    if (idealBucket <= 21600) return 21600;
    return Math.ceil(idealBucket / 21600) * 21600;
}

// Check if probe has data of type
function containsProbeType(type: string): boolean {
    switch(type) {
        case 'PING': return state.pingData.length > 0;
        case 'MTR': return state.mtrData.length > 0;
        case 'TRAFFICSIM': return state.trafficSimData.length > 0;
        default: return false;
    }
}

// Helper to parse ProbeData response (extracted for use in reload functions)
function parseDataResult(dataResult: { data: any[] }, targetProbeId: number): ProbeData[] {
    const result: ProbeData[] = [];
    for (const item of (dataResult.data || [])) {
        const payload = typeof item.payload === 'string' ? JSON.parse(item.payload) : item.payload;
        result.push({
            id: item.created_at,
            probe_id: item.probe_id || targetProbeId,
            probe_agent_id: item.probe_agent_id || 0,
            agent_id: item.agent_id || 0,
            triggered: item.triggered || false,
            triggered_reason: item.triggered_reason || '',
            type: item.type,
            payload: payload,
            created_at: item.created_at,
            received_at: item.received_at || item.created_at,
        });
    }
    return result;
}

// Load shared agent info first
async function loadShareInfo(): Promise<boolean> {
    try {
        const info = await PublicShareService.getInfo(token.value);
        
        if (info.expired) {
            error.value = 'This share link has expired.';
            return false;
        }
        
        if (info.has_password) {
            // Check if we have a cached password in sessionStorage
            const cachedPassword = sessionStorage.getItem(getSessionKey());
            if (cachedPassword) {
                // Try to use cached password
                try {
                    const result = await PublicShareService.getAgent(token.value, cachedPassword);
                    agent.value = result.agent;
                    probes.value = result.probes || [];
                    authenticatedPassword.value = cachedPassword;
                    return true;
                } catch {
                    // Cached password invalid, clear it
                    sessionStorage.removeItem(getSessionKey());
                }
            }
            requiresPassword.value = true;
            return false;
        }
        
        return true;
    } catch (err: any) {
        error.value = err.message || 'Failed to access shared link';
        return false;
    }
}

// Submit password
async function submitPassword() {
    passwordError.value = null;
    try {
        const result = await PublicShareService.getAgent(token.value, passwordInput.value);
        agent.value = result.agent;
        probes.value = result.probes || [];
        authenticatedPassword.value = passwordInput.value;
        requiresPassword.value = false;
        
        // Cache password in sessionStorage for this session
        sessionStorage.setItem(getSessionKey(), passwordInput.value);
        
        // Now load probe data
        await loadProbeData();
    } catch (err: any) {
        if (err.message === 'INVALID_PASSWORD') {
            passwordError.value = 'Incorrect password. Please try again.';
        } else {
            error.value = err.message || 'Failed to access shared agent';
        }
    }
}

// Load probe and its data
async function loadProbeData() {
    loading.value = true;
    state.ready = false;
    
    // Reset data arrays to prevent duplicates on reload
    state.pingData = [];
    state.mtrData = [];
    state.trafficSimData = [];
    state.matchingProbes = [];
    state.agentPairData = [];
    
    try {
        // Load agent and probes info if not already loaded
        if (!agent.value) {
            const result = await PublicShareService.getAgent(
                token.value, 
                authenticatedPassword.value || undefined
            );
            agent.value = result.agent;
            probes.value = result.probes || [];
        }
        
        // Find the specific probe
        probe.value = probes.value.find(p => p.id === probeId.value);
        if (!probe.value) {
            error.value = 'Probe not found';
            return;
        }
        
        // Determine title based on probe target
        const firstTarget = probe.value.targets?.[0];
        if (firstTarget?.agent_id) {
            // AGENT probe - try to get target agent name
            try {
                const targetAgent = await PublicShareService.getAgentName(
                    token.value, 
                    firstTarget.agent_id, 
                    authenticatedPassword.value || undefined
                );
                probeAgent.value = targetAgent;
                state.title = targetAgent.name || `Agent #${firstTarget.agent_id}`;
            } catch {
                state.title = `Agent #${firstTarget.agent_id}`;
            }
        } else if (firstTarget?.target) {
            state.title = String(firstTarget.target).split(':')[0] || firstTarget.target;
        } else {
            state.title = `${probe.value.type} #${probe.value.id}`;
        }
        
        // Detect AGENT probe type (matching Probe.vue logic)
        state.isAgentProbe = probe.value?.type === 'AGENT';
        state.reciprocalProbe = null;
        state.agentPairData = [];
        
        // For AGENT probes, find reciprocal probe from the loaded probes list
        if (state.isAgentProbe && firstTarget?.agent_id) {
            const targetAgentId = firstTarget.agent_id;
            const sourceAgentId = probe.value.agent_id || agent.value?.id;
            // Find AGENT probe that targets the agent this link is for (reverse direction)
            // Must be: owned by target agent AND targeting our source agent
            const reciprocal = probes.value.find(p => 
                p.type === 'AGENT' && 
                p.id !== probe.value.id &&
                p.agent_id === targetAgentId &&  // Probe owned by target agent
                p.targets?.some((t: any) => t.agent_id === sourceAgentId)  // AND targets our source agent
            );
            if (reciprocal) {
                state.reciprocalProbe = reciprocal;
                console.debug('[SharedProbe] Found reciprocal AGENT probe:', reciprocal.id);
            }
        }
        
        // Find all probes that share the same target (like Probe.vue does)
        // This ensures MTR+PING probes targeting the same host are all loaded
        state.matchingProbes = findProbesByInitialTarget(probe.value, probes.value);
        console.debug(`[SharedProbe] Found ${state.matchingProbes.length} matching probes:`, state.matchingProbes.map(p => `${p.type}#${p.id}`));
        
        // Load probe data with aggregation based on time range
        const [from, to] = state.timeRange;
        const aggregateSec = calculateAggregateBucket(from, to);
        state.aggregationBucketSec = aggregateSec;
        console.debug(`[SharedProbe] Loading data: aggregateSec=${aggregateSec}`);
        
        const baseParams = {
            from: toRFC3339(from),
            to: toRFC3339(to),
            password: authenticatedPassword.value || undefined
        };
        
        // Helper to parse ProbeData response
        const parseDataResult = (dataResult: { data: any[] }, targetProbeId: number): ProbeData[] => {
            const result: ProbeData[] = [];
            for (const item of (dataResult.data || [])) {
                const payload = typeof item.payload === 'string' ? JSON.parse(item.payload) : item.payload;
                result.push({
                    id: item.created_at,
                    probe_id: item.probe_id || targetProbeId,
                    probe_agent_id: item.probe_agent_id || 0,
                    agent_id: item.agent_id || 0,
                    triggered: item.triggered || false,
                    triggered_reason: item.triggered_reason || '',
                    type: item.type,
                    payload: payload,
                    created_at: item.created_at,
                    received_at: item.received_at || item.created_at,
                });
            }
            return result;
        };
        
        // For AGENT probes, fetch each sub-type IN PARALLEL (performance improvement)
        if (state.isAgentProbe) {
            const pingAgg = aggregateSec > 0;
            const trafficAgg = aggregateSec > 0;
            
            // Fetch all three types in parallel using Promise.allSettled
            const [pingResult, mtrResult, trafficResult] = await Promise.allSettled([
                PublicShareService.getProbeData(token.value, probeId.value, {
                    ...baseParams,
                    type: 'PING',
                    aggregate: pingAgg ? aggregateSec : undefined,
                    limit: pingAgg ? undefined : 300,
                }),
                PublicShareService.getProbeData(token.value, probeId.value, {
                    ...baseParams,
                    type: 'MTR',
                    limit: 300,
                }),
                PublicShareService.getProbeData(token.value, probeId.value, {
                    ...baseParams,
                    type: 'TRAFFICSIM',
                    aggregate: trafficAgg ? aggregateSec : undefined,
                    limit: trafficAgg ? undefined : 300,
                }),
            ]);
            
            // Process results - failures don't block other types
            if (pingResult.status === 'fulfilled') {
                state.pingData = parseDataResult(pingResult.value, probeId.value);
                console.debug(`[SharedProbe] PING: ${state.pingData.length} ${pingAgg ? 'aggregated' : 'raw'} rows`);
            } else {
                console.warn('[SharedProbe] Failed to fetch PING:', pingResult.reason);
                notifyDataLoadFailure();
            }
            
            if (mtrResult.status === 'fulfilled') {
                state.mtrData = parseDataResult(mtrResult.value, probeId.value);
                console.debug(`[SharedProbe] MTR: ${state.mtrData.length} raw rows`);
            } else {
                console.warn('[SharedProbe] Failed to fetch MTR:', mtrResult.reason);
                notifyDataLoadFailure();
            }
            
            if (trafficResult.status === 'fulfilled') {
                state.trafficSimData = parseDataResult(trafficResult.value, probeId.value);
                console.debug(`[SharedProbe] TRAFFICSIM: ${state.trafficSimData.length} ${trafficAgg ? 'aggregated' : 'raw'} rows`);
            } else {
                console.warn('[SharedProbe] Failed to fetch TRAFFICSIM:', trafficResult.reason);
                notifyDataLoadFailure();
            }
        } else {
            // Non-AGENT probes: fetch ALL matching probes IN PARALLEL
            // This mirrors Probe.vue behavior where multiple probe types share a view
            const useAgg = aggregateSec > 0;
            
            // Build fetch promises for all matching probes
            const fetchPromises = state.matchingProbes.map(p => {
                const currentProbeId = p.id;
                const probeType = p.type as string;
                
                if (probeType === 'PING') {
                    return PublicShareService.getProbeData(token.value, currentProbeId, {
                        ...baseParams,
                        type: 'PING',
                        aggregate: useAgg ? aggregateSec : undefined,
                        limit: useAgg ? undefined : 500,
                    }).then(result => ({ type: 'PING', probeId: currentProbeId, result }));
                } else if (probeType === 'MTR') {
                    return PublicShareService.getProbeData(token.value, currentProbeId, {
                        ...baseParams,
                        type: 'MTR',
                        limit: 300,
                    }).then(result => ({ type: 'MTR', probeId: currentProbeId, result }));
                } else if (probeType === 'TRAFFICSIM') {
                    return PublicShareService.getProbeData(token.value, currentProbeId, {
                        ...baseParams,
                        type: 'TRAFFICSIM',
                        aggregate: useAgg ? aggregateSec : undefined,
                        limit: useAgg ? undefined : 500,
                    }).then(result => ({ type: 'TRAFFICSIM', probeId: currentProbeId, result }));
                } else {
                    // Fallback for other probe types
                    return PublicShareService.getProbeData(token.value, currentProbeId, {
                        ...baseParams,
                        limit: 500,
                    }).then(result => ({ type: 'OTHER', probeId: currentProbeId, result }));
                }
            });
            
            // Execute all fetches in parallel
            const results = await Promise.allSettled(fetchPromises);
            
            // Process results
            for (const result of results) {
                if (result.status === 'fulfilled') {
                    const { type, probeId: fetchedProbeId, result: dataResult } = result.value;
                    const rows = parseDataResult(dataResult, fetchedProbeId);
                    
                    if (type === 'PING') {
                        state.pingData.push(...rows);
                        console.debug(`[SharedProbe] PING#${fetchedProbeId}: ${rows.length} ${useAgg ? 'aggregated' : 'raw'} rows`);
                    } else if (type === 'MTR') {
                        state.mtrData.push(...rows);
                        console.debug(`[SharedProbe] MTR#${fetchedProbeId}: ${rows.length} raw rows`);
                    } else if (type === 'TRAFFICSIM') {
                        state.trafficSimData.push(...rows);
                        console.debug(`[SharedProbe] TRAFFICSIM#${fetchedProbeId}: ${rows.length} ${useAgg ? 'aggregated' : 'raw'} rows`);
                    } else {
                        // Fallback: distribute by type
                        state.pingData.push(...rows.filter(d => d.type === 'PING'));
                        state.mtrData.push(...rows.filter(d => d.type === 'MTR'));
                        state.trafficSimData.push(...rows.filter(d => d.type === 'TRAFFICSIM'));
                    }
                } else {
                    console.warn(`[SharedProbe] Failed to fetch probe data:`, result.reason);
                    notifyDataLoadFailure();
                }
            }
            
            console.debug(`[SharedProbe] Total loaded: PING=${state.pingData.length}, MTR=${state.mtrData.length}, TRAFFICSIM=${state.trafficSimData.length}`);
        }
        
        // For AGENT probes, also load reverse direction and build agentPairData
        if (state.isAgentProbe && firstTarget?.agent_id) {
            // Reset reciprocal data; loadProbeData repopulates it below.
            state.reciprocalData = { pingData: [], mtrData: [], trafficSimData: [] };

            // If reciprocal probe exists, load its data IN PARALLEL (reverse: target → source)
            if (state.reciprocalProbe) {
                try {
                    const recipProbeId = state.reciprocalProbe.id;
                    const pingAgg = aggregateSec > 0;
                    const trafficAgg = aggregateSec > 0;

                    // Fetch all three types in parallel
                    const [pingResult, mtrResult, trafficResult] = await Promise.allSettled([
                        PublicShareService.getProbeData(token.value, recipProbeId, {
                            ...baseParams,
                            type: 'PING',
                            aggregate: pingAgg ? aggregateSec : undefined,
                            limit: pingAgg ? undefined : 300,
                        }),
                        PublicShareService.getProbeData(token.value, recipProbeId, {
                            ...baseParams,
                            type: 'MTR',
                            limit: 300,
                        }),
                        PublicShareService.getProbeData(token.value, recipProbeId, {
                            ...baseParams,
                            type: 'TRAFFICSIM',
                            aggregate: trafficAgg ? aggregateSec : undefined,
                            limit: trafficAgg ? undefined : 300,
                        }),
                    ]);

                    // Process results
                    const recipPing = pingResult.status === 'fulfilled'
                        ? parseDataResult(pingResult.value, recipProbeId) : [];
                    const recipMtr = mtrResult.status === 'fulfilled'
                        ? parseDataResult(mtrResult.value, recipProbeId) : [];
                    const recipTraffic = trafficResult.status === 'fulfilled'
                        ? parseDataResult(trafficResult.value, recipProbeId) : [];

                    if (pingResult.status === 'fulfilled') {
                        console.debug(`[SharedProbe] Reverse PING: ${recipPing.length} ${pingAgg ? 'aggregated' : 'raw'} rows`);
                    }
                    if (mtrResult.status === 'fulfilled') {
                        console.debug(`[SharedProbe] Reverse MTR: ${recipMtr.length} raw rows`);
                    }
                    if (trafficResult.status === 'fulfilled') {
                        console.debug(`[SharedProbe] Reverse TRAFFICSIM: ${recipTraffic.length} ${trafficAgg ? 'aggregated' : 'raw'} rows`);
                    }

                    // Store reciprocal data separately so it survives rebuildAgentPairData
                    // (which filters by mainProbeId and would otherwise drop it).
                    state.reciprocalData = {
                        pingData: recipPing,
                        mtrData: recipMtr,
                        trafficSimData: recipTraffic,
                    };
                    console.debug('[SharedProbe] Loaded reverse direction data');
                } catch (err) {
                    console.warn('[SharedProbe] Failed to load reciprocal probe data:', err);
                    notifyDataLoadFailure();
                }
            }

            // Build agentPairData with bidirectional detection (forward/reverse
            // split by agent_id) and merge reciprocal probe data into reverse.
            // Single source of truth — same helper rebuildAgentPairData uses.
            state.agentPairData = buildAgentPairData();
            if (state.selectedDirection >= state.agentPairData.length) {
                state.selectedDirection = 0;
            }
        }
        
        state.ready = true;
        
        // Connect to WebSocket for real-time updates (after initial data load)
        connectWebSocket();
    } catch (err: any) {
        if (err.message === 'PASSWORD_REQUIRED') {
            requiresPassword.value = true;
        } else {
            error.value = err.message || 'Failed to load probe data';
        }
    } finally {
        loading.value = false;
    }
}

// ---------- Incremental data loading (time-range buttons) ----------
//
// When the user clicks a 1H/6H/24H/7D/All button in the trafficsim graph, the
// page-level state.timeRange changes. The naive approach — calling
// loadProbeData() — clears every data array and re-fetches from scratch.
//
// loadMissingTrafficSimData(from, to) keeps state.trafficSimData in place,
// computes the gap between the new range and what we already hold, fetches
// only that gap, and merges via addProbeDataUnique. agentPairData is rebuilt
// from the new combined set so any chart bound to a forward/reverse direction
// picks up the change.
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

// Cap an aggregation bucket to the gap size so a 30-minute gap doesn't get
// a 1-hour bucket. Returns 0 if the gap is small enough that raw rows fit.
function computeGapAggregateSec(gapFrom: Date, gapTo: Date): number {
    const full = calculateAggregateBucket(gapFrom, gapTo);
    const gapSec = Math.max(1, (gapTo.getTime() - gapFrom.getTime()) / 1000);
    if (full > 0 && gapSec < full * 4) return 0;
    return full;
}

async function loadMissingTrafficSimData(from: Date, to: Date): Promise<void> {
    if (!probeId.value || !token.value) return;
    state.loadingTrafficSim = true;
    try {
        const gaps = computeGapsForRange(state.trafficSimData, from, to);
        if (gaps.length === 0) {
            console.debug('[SharedProbe] No missing trafficsim data; skipping fetch');
            return;
        }

        const tasks: Promise<void>[] = [];
        for (const gap of gaps) {
            const aggregateSec = computeGapAggregateSec(gap.from, gap.to);
            const useAgg = aggregateSec > 0;
            const queryProbeId = probeId.value;
            tasks.push((async () => {
                try {
                    const resp = await PublicShareService.getProbeData(
                        token.value,
                        queryProbeId,
                        {
                            from: toRFC3339(gap.from),
                            to: toRFC3339(gap.to),
                            type: 'TRAFFICSIM',
                            aggregate: useAgg ? aggregateSec : undefined,
                            limit: useAgg ? undefined : 300,
                            password: authenticatedPassword.value || undefined,
                        }
                    );
                    const rows = parseDataResult(resp, queryProbeId);
                    for (const d of rows) {
                        addProbeDataUnique(state.probeData, d);
                        addProbeDataUnique(state.trafficSimData, d);
                    }
                    console.debug(`[SharedProbe] Incremental TRAFFICSIM gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
                } catch (err) {
                    console.warn('[SharedProbe] Incremental TRAFFICSIM fetch failed:', err);
                    notifyDataLoadFailure();
                }
            })());
        }
        await Promise.allSettled(tasks);
        rebuildAgentPairData();
    } finally {
        state.loadingTrafficSim = false;
    }
}

async function loadMissingPingData(from: Date, to: Date): Promise<void> {
    if (!probeId.value || !token.value) return;
    state.loadingPing = true;
    try {
        const gaps = computeGapsForRange(state.pingData, from, to);
        if (gaps.length === 0) {
            console.debug('[SharedProbe] No missing ping data; skipping fetch');
            return;
        }

        const tasks: Promise<void>[] = [];
        for (const gap of gaps) {
            const aggregateSec = computeGapAggregateSec(gap.from, gap.to);
            const useAgg = aggregateSec > 0;
            const queryProbeId = probeId.value;
            tasks.push((async () => {
                try {
                    const resp = await PublicShareService.getProbeData(
                        token.value,
                        queryProbeId,
                        {
                            from: toRFC3339(gap.from),
                            to: toRFC3339(gap.to),
                            type: 'PING',
                            aggregate: useAgg ? aggregateSec : undefined,
                            limit: useAgg ? undefined : 300,
                            password: authenticatedPassword.value || undefined,
                        }
                    );
                    const rows = parseDataResult(resp, queryProbeId);
                    for (const d of rows) {
                        addProbeDataUnique(state.probeData, d);
                        addProbeDataUnique(state.pingData, d);
                    }
                    console.debug(`[SharedProbe] Incremental PING gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
                } catch (err) {
                    console.warn('[SharedProbe] Incremental PING fetch failed:', err);
                    notifyDataLoadFailure();
                }
            })());
        }
        await Promise.allSettled(tasks);
        rebuildAgentPairData();
    } finally {
        state.loadingPing = false;
    }
}

async function loadMissingMtrData(from: Date, to: Date): Promise<void> {
    if (!probeId.value || !token.value) return;
    state.loadingMtr = true;
    try {
        const gaps = computeGapsForRange(state.mtrData, from, to);
        if (gaps.length === 0) {
            console.debug('[SharedProbe] No missing mtr data; skipping fetch');
            return;
        }

        const tasks: Promise<void>[] = [];
        for (const gap of gaps) {
            const queryProbeId = probeId.value;
            tasks.push((async () => {
                try {
                    const resp = await PublicShareService.getProbeData(
                        token.value,
                        queryProbeId,
                        {
                            from: toRFC3339(gap.from),
                            to: toRFC3339(gap.to),
                            type: 'MTR',
                            limit: 500,
                            password: authenticatedPassword.value || undefined,
                        }
                    );
                    const rows = parseDataResult(resp, queryProbeId);
                    for (const d of rows) {
                        addProbeDataUnique(state.probeData, d);
                        addProbeDataUnique(state.mtrData, d);
                    }
                    console.debug(`[SharedProbe] Incremental MTR gap [${gap.from.toISOString()}..${gap.to.toISOString()}]: +${rows.length} rows`);
                } catch (err) {
                    console.warn('[SharedProbe] Incremental MTR fetch failed:', err);
                    notifyDataLoadFailure();
                }
            })());
        }
        await Promise.allSettled(tasks);
        rebuildAgentPairData();
    } finally {
        state.loadingMtr = false;
    }
}

// Re-derive state.agentPairData from the current state.trafficSimData /
// pingData / mtrData. Called after incremental loads so any view bound to
// pair.trafficSimData sees the new data.
//
// For AGENT probes, this also performs the bidirectional forward/reverse
// split (by agent_id within the main probe_id) and merges any reciprocal
// probe data from state.reciprocalData into the reverse pair.
//
// Single source of truth — loadProbeData() also calls this so the initial
// render of the direction toggle reflects real data, not just whether a
// reciprocal probe exists.
function buildAgentPairData(): typeof state.agentPairData {
    if (!state.isAgentProbe) return [];
    const firstTarget = probe.value?.targets?.[0];
    if (!firstTarget?.agent_id) return [];
    const targetAgentId = firstTarget.agent_id;
    const sourceAgentId = probe.value.agent_id || agent.value?.id;
    if (sourceAgentId == null) return [];
    const mainProbeId = probeId.value;
    if (mainProbeId == null) return [];

    const sourceAgentName = agent.value?.name || `Agent ${sourceAgentId}`;
    const targetAgentName = probeAgent.value?.name || `Agent ${targetAgentId}`;

    const allTrafficSimData = state.trafficSimData.filter(d => d.probe_id === mainProbeId);
    const forwardTrafficSimData = allTrafficSimData.filter(d => d.agent_id === sourceAgentId);
    const reverseTrafficSimData = allTrafficSimData.filter(d => d.agent_id === targetAgentId);
    const allPingData = state.pingData.filter(d => d.probe_id === mainProbeId);
    const forwardPingData = allPingData.filter(d => d.agent_id === sourceAgentId);
    const reversePingData = allPingData.filter(d => d.agent_id === targetAgentId);
    const allMtrData = state.mtrData.filter(d => d.probe_id === mainProbeId);
    const forwardMtrData = allMtrData.filter(d => d.agent_id === sourceAgentId);
    const reverseMtrData = allMtrData.filter(d => d.agent_id === targetAgentId);

    // Reciprocal probe data lives on a different probe_id; the filters above
    // exclude it. Merge it into the reverse pair so the direction toggle and
    // reverse-direction charts see it.
    const mergedReversePingData = [...reversePingData, ...state.reciprocalData.pingData];
    const mergedReverseMtrData = [...reverseMtrData, ...state.reciprocalData.mtrData];
    const mergedReverseTrafficSimData = [...reverseTrafficSimData, ...state.reciprocalData.trafficSimData];
    const hasReverse = mergedReversePingData.length > 0 || mergedReverseMtrData.length > 0 || mergedReverseTrafficSimData.length > 0;

    const result: typeof state.agentPairData = [{
        direction: 'forward' as const,
        probeId: mainProbeId,
        sourceAgentId,
        targetAgentId,
        sourceAgentName,
        targetAgentName,
        pingData: forwardPingData,
        mtrData: forwardMtrData,
        trafficSimData: forwardTrafficSimData,
        rperfData: [],
    }];
    if (hasReverse) {
        result.push({
            direction: 'reverse' as const,
            probeId: mainProbeId,
            sourceAgentId: targetAgentId,
            targetAgentId: sourceAgentId,
            sourceAgentName: targetAgentName,
            targetAgentName: sourceAgentName,
            pingData: mergedReversePingData,
            mtrData: mergedReverseMtrData,
            trafficSimData: mergedReverseTrafficSimData,
            rperfData: [],
        });
    }
    return result;
}

function rebuildAgentPairData(): void {
    state.agentPairData = buildAgentPairData();
    if (state.selectedDirection >= state.agentPairData.length) {
        state.selectedDirection = 0;
    }
}

// WebSocket connection for real-time probe data updates
async function connectWebSocket() {
    try {
        console.debug('[SharedProbe] Connecting WebSocket for real-time updates...');
        await SharedWebSocketService.connect(token.value, authenticatedPassword.value);
        
        // Subscribe to this probe's data (probeId 0 = all probes for this agent)
        SharedWebSocketService.subscribe(probeId.value, handleWebSocketData);
        
        console.debug('[SharedProbe] WebSocket connected, subscribed to probe', probeId.value);
    } catch (err) {
        console.warn('[SharedProbe] WebSocket connection failed, will rely on cached data:', err);
    }
}

const isLiveMode = computed(() => {
    if (!state.timeRange?.[1]) return false;
    const diffMs = Date.now() - state.timeRange[1].getTime();
    return diffMs < 5 * 60 * 1000;
});

// Handle real-time probe data from WebSocket
function handleWebSocketData(data: ProbeDataPayload) {
    if (!state.ready) return;
    if (!isLiveMode.value) return;
    
    // Convert WebSocket payload to ProbeData format
    const probeData: ProbeData = {
        id: 0,
        probe_id: data.probe_id,
        probe_agent_id: data.probe_agent_id || data.agent_id,
        agent_id: data.agent_id,
        created_at: data.created_at,
        received_at: new Date().toISOString(),
        type: data.type as any,
        payload: data.payload,
        triggered: data.triggered || false,
        triggered_reason: '',
    };
    
    console.debug(`[SharedProbe] Real-time ${data.type} data received for probe ${data.probe_id}`);
    
    // Add to appropriate data array based on type
    if (data.type === 'PING') {
        state.pingData.unshift(probeData);
        if (state.pingData.length > 500) state.pingData.pop();
    } else if (data.type === 'MTR') {
        state.mtrData.unshift(probeData);
        if (state.mtrData.length > 500) state.mtrData.pop();
    } else if (data.type === 'TRAFFICSIM') {
        // For AGENT probes, route to the correct direction in agentPairData
        if (state.isAgentProbe && state.agentPairData.length > 0) {
            const mainProbeId = probeId.value;
            const recipProbeId = state.reciprocalProbe?.id;
            
            if (data.probe_id === mainProbeId) {
                // Forward direction - add to agentPairData[0]
                const forwardPair = state.agentPairData[0];
                if (forwardPair) {
                    addProbeDataUnique(forwardPair.trafficSimData, probeData);
                }
            } else if (recipProbeId && data.probe_id === recipProbeId) {
                // Reverse direction - add to agentPairData[1]
                const reversePair = state.agentPairData[1];
                if (reversePair) {
                    addProbeDataUnique(reversePair.trafficSimData, probeData);
                }
            }
        } else {
            // Non-AGENT probes: add to common trafficSimData
            state.trafficSimData.unshift(probeData);
            if (state.trafficSimData.length > 500) state.trafficSimData.pop();
        }
    }
}

// Navigate back to agent
function goBack() {
    router.push({ name: 'sharedAgent', params: { token: token.value } });
}

// Handler for explicit time range updates from date picker or graph zoom
const onTimeRangeUpdate = (newRange: [Date, Date] | null) => {
    if (!newRange || newRange.length !== 2 || !newRange[0] || !newRange[1]) {
        console.warn('[SharedProbe] Invalid time range update:', newRange);
        return;
    }
    console.debug('[SharedProbe] Time range updated:', newRange[0].toISOString(), 'to', newRange[1].toISOString());

    // Handle 'all' range signal (from TrafficSimGraph)
    const isResetAll = newRange[0].getTime() === 0 && newRange[1].getTime() === 0;

    if (isResetAll) {
        // Reset to default: last 3 hours
        state.timeRange = [new Date(Date.now() - 3 * 60 * 60 * 1000), new Date()];
    } else {
        state.timeRange = [new Date(newRange[0]), new Date(newRange[1])];
    }

    // Sync to URL so time range is shareable/bookmarkable
    router.push({
        query: {
            ...route.query,
            from: state.timeRange[0].toISOString(),
            to: state.timeRange[1].toISOString()
        }
    });
};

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

// "Is anything refreshing right now?" — drives the picker disable and the
// header spinner. Per-card overlays use the individual loadingX flags.
const isRefreshing = computed(() =>
    loading.value ||
    state.loadingTrafficSim ||
    state.loadingPing ||
    state.loadingMtr
);

// ---------- Per-type reload functions for independent graph refresh ----------
async function reloadPingData() {
    state.loadingPing = true;
    try {
        const [from, to] = state.timeRange;
        const aggregateSec = calculateAggregateBucket(new Date(from), new Date(to));

        const result = await PublicShareService.getProbeData(token.value, probeId.value, {
            from: from.toISOString(),
            to: to.toISOString(),
            type: 'PING',
            aggregate: aggregateSec > 0 ? aggregateSec : undefined,
            limit: aggregateSec > 0 ? undefined : 300,
        });

        state.pingData = parseDataResult(result, probeId.value);
        state.aggregationBucketSec = aggregateSec;
        rebuildAgentPairData();
        console.debug(`[SharedProbe Reload] PING: ${state.pingData.length} rows`);
    } catch (e) {
        console.error('[SharedProbe Reload] PING failed:', e);
    } finally {
        state.loadingPing = false;
    }
}

async function reloadMtrData() {
    state.loadingMtr = true;
    try {
        const [from, to] = state.timeRange;

        const result = await PublicShareService.getProbeData(token.value, probeId.value, {
            from: from.toISOString(),
            to: to.toISOString(),
            type: 'MTR',
            limit: 500,
        });

        state.mtrData = parseDataResult(result, probeId.value);
        rebuildAgentPairData();
        console.debug(`[SharedProbe Reload] MTR: ${state.mtrData.length} rows`);
    } catch (e) {
        console.error('[SharedProbe Reload] MTR failed:', e);
    } finally {
        state.loadingMtr = false;
    }
}

async function reloadTrafficSimData() {
    state.loadingTrafficSim = true;
    try {
        const [from, to] = state.timeRange;
        const aggregateSec = calculateAggregateBucket(new Date(from), new Date(to));

        const result = await PublicShareService.getProbeData(token.value, probeId.value, {
            from: from.toISOString(),
            to: to.toISOString(),
            type: 'TRAFFICSIM',
            aggregate: aggregateSec > 0 ? aggregateSec : undefined,
            limit: aggregateSec > 0 ? undefined : 300,
        });

        state.trafficSimData = parseDataResult(result, probeId.value);
        state.aggregationBucketSec = aggregateSec;
        rebuildAgentPairData();
        console.debug(`[SharedProbe Reload] TRAFFICSIM: ${state.trafficSimData.length} rows`);
    } catch (e) {
        console.error('[SharedProbe Reload] TRAFFICSIM failed:', e);
    } finally {
        state.loadingTrafficSim = false;
    }
}

// Initial load
onMounted(async () => {
    // Subscribe to theme changes for date picker and toggle
    themeUnsubscribe = themeService.onThemeChange((theme) => {
        isDark.value = theme === 'dark';
        currentTheme.value = theme;
    });
    
    const canProceed = await loadShareInfo();
    if (canProceed) {
        await loadProbeData();
    } else {
        loading.value = false;
    }
});

onUnmounted(() => {
    if (themeUnsubscribe) {
        themeUnsubscribe();
        themeUnsubscribe = null;
    }
    // Disconnect shared WebSocket
    SharedWebSocketService.disconnect();
});

// Debounced watch on timeRange. Same pattern as Probe.vue: first load does
// the full loadProbeData() (which also loads metadata); subsequent range
// changes (e.g. user clicks a preset or the Select button in the date picker,
// or zooms inside a graph) do an incremental fetch for ALL types we display
// (trafficsim, ping, mtr) in parallel. Existing data is preserved; only the
// gap between the new range and what we already hold is fetched.
let timeRangeDebounceTimer: number | null = null;
watch(
    () => [state.timeRange[0]?.getTime(), state.timeRange[1]?.getTime()],
    (newVal, oldVal) => {
        if (!newVal[0] || !newVal[1]) return;
        if (oldVal && newVal[0] === oldVal[0] && newVal[1] === oldVal[1]) return;

        console.debug('[SharedProbe] Time range changed, debouncing...');

        if (timeRangeDebounceTimer) {
            clearTimeout(timeRangeDebounceTimer);
        }

        timeRangeDebounceTimer = window.setTimeout(() => {
            const [fromMs, toMs] = newVal as [number, number];
            const from = new Date(fromMs);
            const to = new Date(toMs);
            // Update aggregation bucket for the new range so the LatencyGraph's
            // gap detection matches the new sampling density.
            state.aggregationBucketSec = calculateAggregateBucket(from, to);
            const hasAnyData =
                state.trafficSimData.length > 0 ||
                state.pingData.length > 0 ||
                state.mtrData.length > 0;
            if (!hasAnyData) {
                console.debug('[SharedProbe] No data yet — full loadProbeData()');
                PublicShareService.clearCache(token.value);
                loadProbeData();
            } else {
                console.debug(`[SharedProbe] Incremental fetch for [${from.toISOString()}..${to.toISOString()}]`);
                Promise.allSettled([
                    loadMissingTrafficSimData(from, to),
                    loadMissingPingData(from, to),
                    loadMissingMtrData(from, to),
                ]).finally(() => {
                    // Safety-net rebuild — each loader calls rebuildAgentPairData
                    // on its own completion; this is the union pass.
                    rebuildAgentPairData();
                });
            }
            timeRangeDebounceTimer = null;
        }, 500);
    },
    { deep: false }
);
</script>

<template>
    <div class="shared-probe-page">
        <!-- Header -->
        <header class="shared-header">
            <div class="header-content">
                <div class="brand">
                    <button class="back-btn" @click="goBack">
                        <i class="bi bi-arrow-left"></i>
                    </button>
                    <i class="bi bi-eye"></i>
                    <span>netwatcher.io</span>
                    <span class="badge">Shared View</span>
                </div>
                <div class="header-actions">
                    <button class="theme-toggle-btn" @click="toggleTheme" :title="currentTheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'" :aria-label="currentTheme === 'dark' ? 'Switch to light mode' : 'Switch to dark mode'">
                        <i :class="currentTheme === 'dark' ? 'bi bi-sun' : 'bi bi-moon'"></i>
                    </button>
                </div>
            </div>
        </header>
        
        <main class="shared-main">
            <!-- Loading State -->
            <div v-if="loading" class="loading-state">
                <i class="bi bi-arrow-repeat spin"></i>
                <p>Loading probe data...</p>
            </div>
            
            <!-- Error State -->
            <div v-else-if="error" class="error-state">
                <i class="bi bi-exclamation-triangle"></i>
                <p>{{ error }}</p>
                <button @click="goBack" class="back-link">
                    <i class="bi bi-arrow-left"></i> Back to Agent
                </button>
            </div>
            
            <!-- Password Required -->
            <div v-else-if="requiresPassword" class="password-state">
                <div class="password-card">
                    <div class="password-icon">
                        <i class="bi bi-lock"></i>
                    </div>
                    <h2>Password Required</h2>
                    <p>This shared page is password protected.</p>
                    
                    <form @submit.prevent="submitPassword" class="password-form">
                        <input 
                            type="password" 
                            v-model="passwordInput"
                            placeholder="Enter password"
                            class="password-input"
                            autofocus
                        />
                        <div v-if="passwordError" class="password-error">
                            <i class="bi bi-exclamation-circle"></i>
                            {{ passwordError }}
                        </div>
                        <button type="submit" class="password-submit">
                            <i class="bi bi-unlock"></i>
                            Unlock
                        </button>
                    </form>
                </div>
            </div>
            
            <!-- Probe Content -->
            <div v-else-if="state.ready" class="probe-content">
                <!-- Probe Header -->
                <div class="probe-header-section">
                    <div class="probe-title-row">
                        <div class="probe-icon" :class="probe?.type?.toLowerCase()">
                            <i :class="probe?.type === 'AGENT' ? 'bi bi-robot' : 
                                       probe?.type === 'PING' ? 'bi bi-broadcast-pin' :
                                       probe?.type === 'MTR' ? 'bi bi-diagram-2' :
                                       probe?.type === 'TRAFFICSIM' ? 'bi bi-speedometer' : 'bi bi-cpu'"></i>
                        </div>
                        <div class="probe-title-info">
                            <h1>{{ state.title }}</h1>
                            <div class="probe-meta">
                                <span class="probe-type-badge" :class="probe?.type?.toLowerCase()">
                                    {{ probe?.type }}
                                </span>
                                <span class="probe-interval" v-if="probe?.interval_sec">
                                    <i class="bi bi-clock"></i> {{ probe.interval_sec }}s interval
                                </span>
                            </div>
                        </div>
                    </div>
                    
                    <!-- Agent Info (for AGENT probes) -->
                    <div v-if="probeAgent" class="agent-context">
                        <span class="context-label">Target:</span>
                        <span class="context-value">{{ probeAgent.name }}</span>
                        <span v-if="probeAgent.location" class="context-location">
                            <i class="bi bi-geo-alt"></i> {{ probeAgent.location }}
                        </span>
                    </div>
                    
                    <!-- Date Range Picker -->
                    <div class="date-picker-wrapper">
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
                                { label: 'Last Hour', value: [new Date(Date.now() - 60*60*1000), new Date()] },
                                { label: 'Last 3 Hours', value: [new Date(Date.now() - 3*60*60*1000), new Date()] },
                                { label: 'Last 6 Hours', value: [new Date(Date.now() - 6*60*60*1000), new Date()] },
                                { label: 'Last 24 Hours', value: [new Date(Date.now() - 24*60*60*1000), new Date()] },
                                { label: 'Last 7 Days', value: [new Date(Date.now() - 7*24*60*60*1000), new Date()] },
                                { label: 'Last 30 Days', value: [new Date(Date.now() - 30*24*60*60*1000), new Date()] }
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
                </div>
                
                <!-- Direction Toggle for AGENT probes -->
                <div v-if="state.isAgentProbe && state.agentPairData.length > 1" class="direction-toggle">
                    <div class="direction-label">
                        <i class="bi bi-arrow-left-right"></i>
                        <span>Direction</span>
                    </div>
                    <div class="direction-buttons">
                        <button 
                            type="button" 
                            class="direction-btn"
                            :class="{ active: state.selectedDirection === 0 }"
                            @click="state.selectedDirection = 0">
                            <i class="bi bi-arrow-right"></i>
                            <span class="agent-name">{{ agent?.name || 'Source' }}</span>
                            <span class="direction-arrow">→</span>
                            <span class="agent-name">{{ probeAgent?.name || 'Target' }}</span>
                        </button>
                        <button 
                            type="button" 
                            class="direction-btn"
                            :class="{ active: state.selectedDirection === 1 }"
                            @click="state.selectedDirection = 1">
                            <i class="bi bi-arrow-left"></i>
                            <span class="agent-name">{{ probeAgent?.name || 'Target' }}</span>
                            <span class="direction-arrow">→</span>
                            <span class="agent-name">{{ agent?.name || 'Source' }}</span>
                        </button>
                    </div>
                </div>
                
                <!-- Data Tabs (for AGENT probes, use selected direction's data) -->
                <!-- Order matches Probe.vue: Latency → TrafficSim → MOS → MTR -->
                <div class="data-tabs">
                    <!-- TrafficSim Data (Primary for voice quality) -->
                    <div v-if="containsProbeType('TRAFFICSIM') || state.isAgentProbe" class="data-section">
                        <div class="section-header">
                            <h2><i class="bi bi-speedometer"></i> Traffic Simulation</h2>
                            <button
                                class="reload-btn"
                                @click="reloadTrafficSimData"
                                :disabled="state.loadingTrafficSim"
                                title="Reload traffic simulation data" aria-label="Reload traffic simulation data"
                            >
                                <i class="bi" :class="state.loadingTrafficSim ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                            </button>
                        </div>
                        <div v-if="(loading || state.loadingTrafficSim) && activeTrafficSimData.length === 0" class="loading-state">
                            <div class="spinner-border text-primary" role="status">
                                <span class="visually-hidden">Loading...</span>
                            </div>
                            <span>Loading traffic simulation data...</span>
                        </div>
                        <div v-else-if="activeTrafficSimData.length === 0" class="empty-state">
                            <i class="bi bi-broadcast"></i>
                            <p>No traffic simulation data available for this time range</p>
                        </div>
                        <div v-else class="graph-container position-relative">
                            <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Refreshing traffic data…</span>
                                </div>
                            </div>
                            <TrafficSimGraph
                                :trafficResults="transformToTrafficSimResult(activeTrafficSimData)"
                                :currentTimeRange="state.timeRange"
                                @time-range-change="onTimeRangeUpdate"
                            />
                        </div>
                    </div>

                    <!-- MOS Graph (Voice Quality - derived from TrafficSim) -->
                    <div v-if="activeTrafficSimData.length > 0" class="data-section">
                        <h2><i class="bi bi-telephone"></i> Voice Quality (MOS)</h2>
                        <div class="graph-container position-relative">
                            <div v-if="state.loadingTrafficSim" class="graph-loading-overlay" aria-live="polite">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Refreshing voice quality data…</span>
                                </div>
                            </div>
                            <MosGraph
                                :trafficSimResults="transformToTrafficSimResult(activeTrafficSimData)"
                                :intervalSec="state.aggregationBucketSec || 60"
                                :currentTimeRange="state.timeRange"
                                @time-range-change="onTimeRangeUpdate"
                            />
                        </div>
                    </div>

                    <!-- PING/Latency Data (shown when configured and either loading or has data) -->
                    <div v-if="(containsProbeType('PING') || state.isAgentProbe) && (activePingData.length > 0 || loading || state.loadingPing)" class="data-section">
                        <div class="section-header">
                            <h2><i class="bi bi-broadcast-pin"></i> Latency</h2>
                            <button
                                class="reload-btn"
                                @click="reloadPingData"
                                :disabled="state.loadingPing"
                                title="Reload latency data" aria-label="Reload latency data"
                            >
                                <i class="bi" :class="state.loadingPing ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                            </button>
                        </div>
                        <div class="graph-container position-relative">
                            <div v-if="state.loadingPing" class="graph-loading-overlay" aria-live="polite">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Refreshing latency data…</span>
                                </div>
                            </div>
                            <div v-if="(loading || state.loadingPing) && activePingData.length === 0" class="loading-state">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Loading…</span>
                                </div>
                                <span>Waiting for latency data…</span>
                            </div>
                            <div v-else-if="activePingData.length === 0" class="empty-state">
                                <i class="bi bi-broadcast-pin"></i>
                                <p>No latency data available for this time range</p>
                            </div>
                            <LatencyGraph
                                v-else
                                :pingResults="transformPingDataMulti(activePingData)"
                                :aggregationBucketSec="state.aggregationBucketSec"
                                :currentTimeRange="state.timeRange"
                                @time-range-change="onTimeRangeUpdate"
                            />
                        </div>
                    </div>

                    <!-- MTR Data -->
                    <div v-if="containsProbeType('MTR') || state.isAgentProbe" class="data-section">
                        <div class="section-header">
                            <h2><i class="bi bi-diagram-2"></i> Route Trace</h2>
                            <button
                                class="reload-btn"
                                @click="reloadMtrData"
                                :disabled="state.loadingMtr"
                                title="Reload traceroute data" aria-label="Reload traceroute data"
                            >
                                <i class="bi" :class="state.loadingMtr ? 'bi-arrow-repeat spin' : 'bi-arrow-clockwise'"></i>
                            </button>
                        </div>
                        <div class="graph-container position-relative">
                            <div v-if="state.loadingMtr" class="graph-loading-overlay" aria-live="polite">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Refreshing traceroute data…</span>
                                </div>
                            </div>
                            <div v-if="(loading || state.loadingMtr) && activeMtrData.length === 0" class="loading-state">
                                <div class="spinner-border text-primary" role="status">
                                    <span class="visually-hidden">Loading...</span>
                                </div>
                                <span>Loading traceroute data...</span>
                            </div>
                            <div v-else-if="activeMtrData.length === 0" class="empty-state">
                                <i class="bi bi-diagram-3"></i>
                                <p>No traceroute data available for this time range</p>
                            </div>
                            <template v-else>
                                <!-- Network Map Visualization -->
                                <div class="network-map-container">
                                    <h3 class="subsection-title"><i class="bi bi-bezier2"></i> Network Path</h3>
                                    <NetworkMap
                                        :mtrResults="transformMtrDataMulti(activeMtrData)"
                                        @node-select="onNodeSelect"
                                    />
                                    <div class="mtr-help-text">
                                        <i class="bi bi-info-circle"></i> Click on any node in the map to view detailed traceroute data
                                    </div>
                                </div>

                                <!-- MTR Summary with @show-all-traces handler -->
                                <MtrSummary
                                    :mtrData="activeMtrData"
                                    @show-all-traces="onShowAllTraces"
                                />

                                <!-- Paginated MTR Results -->
                                <div class="mtr-results">
                                    <div class="mtr-results-header">
                                        <h3>Recent Traces</h3>
                                        <span class="mtr-count">{{ getPaginatedMtrResults(activeMtrData, mtrPage).total }} total</span>
                                    </div>

                                    <div v-for="(mtr, idx) in getPaginatedMtrResults(activeMtrData, mtrPage).items" :key="idx" class="mtr-item">
                                        <div class="mtr-header">
                                            <span class="mtr-time">
                                                {{ new Date(mtr.created_at).toLocaleString() }}
                                            </span>
                                        </div>
                                        <MtrTable :probeData="mtr" />
                                    </div>

                                    <!-- Pagination Controls -->
                                    <div v-if="getPaginatedMtrResults(activeMtrData, mtrPage).totalPages > 1" class="mtr-pagination">
                                        <button
                                            class="pagination-btn"
                                            :disabled="!getPaginatedMtrResults(activeMtrData, mtrPage).hasPrev"
                                            @click="goToMtrPage(mtrPage - 1)"
                                        >
                                            <i class="bi bi-chevron-left"></i> Previous
                                        </button>
                                        <span class="pagination-info">
                                            Page {{ getPaginatedMtrResults(activeMtrData, mtrPage).currentPage }}
                                            of {{ getPaginatedMtrResults(activeMtrData, mtrPage).totalPages }}
                                        </span>
                                        <button
                                            class="pagination-btn"
                                            :disabled="!getPaginatedMtrResults(activeMtrData, mtrPage).hasNext"
                                            @click="goToMtrPage(mtrPage + 1)"
                                        >
                                            Next <i class="bi bi-chevron-right"></i>
                                        </button>
                                    </div>
                                </div>
                            </template>
                        </div>
                    </div>

                    <!-- No Data -->
                    <div v-if="!loading && !containsProbeType('PING') && !containsProbeType('MTR') && !containsProbeType('TRAFFICSIM') && !state.isAgentProbe" class="no-data">
                        <i class="bi bi-inbox"></i>
                        <p>No data available for this probe in the selected time range.</p>
                    </div>
                </div>
            </div>
        </main>
        
        <!-- Footer -->
        <footer class="shared-footer">
            <p>
                <i class="bi bi-info-circle"></i>
                Shared via netwatcher.io • Read-only view
            </p>
        </footer>
        
        <!-- MTR Detail Modal -->
        <MtrDetailModal
            :visible="showMtrModal"
            :node="selectedNode"
            :mtrResults="activeMtrData"
            @close="closeMtrModal"
        />
    </div>
</template>

<style scoped>
.shared-probe-page {
    min-height: 100vh;
    background: var(--bs-body-bg);
    color: var(--bs-body-color);
}

.shared-header {
    background: var(--bs-tertiary-bg);
    border-bottom: 1px solid var(--bs-border-color);
    padding: 1rem 1.5rem;
    position: sticky;
    top: 0;
    z-index: 100;
    backdrop-filter: blur(10px);
}

.header-content {
    max-width: 1400px;
    margin: 0 auto;
    display: flex;
    align-items: center;
    justify-content: space-between;
}

.brand {
    display: flex;
    align-items: center;
    gap: 0.75rem;
    font-size: 1.25rem;
    font-weight: 600;
}

.back-btn {
    background: var(--bs-secondary-bg);
    border: none;
    color: var(--bs-body-color);
    padding: 0.5rem 0.75rem;
    border-radius: 6px;
    cursor: pointer;
    transition: all 0.2s;
    margin-right: 0.5rem;
}

.back-btn:hover {
    background: var(--bs-tertiary-bg);
}

.badge {
    background: var(--bs-primary);
    color: var(--bs-white);
    padding: 0.25rem 0.75rem;
    border-radius: 4px;
    font-size: 0.75rem;
    font-weight: 600;
}

.header-actions {
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.theme-toggle-btn {
    display: flex;
    align-items: center;
    justify-content: center;
    width: 2.5rem;
    height: 2.5rem;
    border: none;
    background: var(--bs-secondary-bg);
    color: var(--bs-body-color);
    border-radius: 8px;
    cursor: pointer;
    transition: all 0.2s;
}

.theme-toggle-btn:hover {
    background: var(--bs-tertiary-bg);
}

.theme-toggle-btn i {
    font-size: 1.125rem;
}

.shared-main {
    max-width: 1400px;
    margin: 0 auto;
    padding: 2rem 1.5rem;
}

/* Loading State */
.loading-state {
    text-align: center;
    padding: 4rem 2rem;
}

.loading-state i {
    font-size: 2.5rem;
    margin-bottom: 1rem;
}

.spin {
    animation: spin 1s linear infinite;
}

@keyframes spin {
    from { transform: rotate(0deg); }
    to { transform: rotate(360deg); }
}

/* Section header with reload button */
.section-header {
    display: flex;
    justify-content: space-between;
    align-items: center;
    margin-bottom: 1rem;
}

.section-header h2 {
    margin: 0;
}

.reload-btn {
    background: rgba(var(--bs-primary-rgb), 0.1);
    border: 1px solid rgba(var(--bs-primary-rgb), 0.3);
    color: var(--bs-primary);
    padding: 0.4rem 0.6rem;
    border-radius: 6px;
    cursor: pointer;
    transition: all 0.2s ease;
    font-size: 0.9rem;
}

.reload-btn:hover:not(:disabled) {
    background: rgba(var(--bs-primary-rgb), 0.2);
    border-color: rgba(var(--bs-primary-rgb), 0.5);
}

.reload-btn:disabled {
    opacity: 0.6;
    cursor: not-allowed;
}

/* Error State */
.error-state {
    text-align: center;
    padding: 4rem 2rem;
}

.error-state i {
    font-size: 3rem;
    color: var(--bs-danger);
    margin-bottom: 1rem;
}

.back-link {
    display: inline-flex;
    align-items: center;
    gap: 0.5rem;
    margin-top: 1rem;
    padding: 0.75rem 1.5rem;
    background: rgba(var(--bs-primary-rgb), 0.2);
    color: var(--bs-primary);
    border: none;
    border-radius: 8px;
    cursor: pointer;
    transition: all 0.2s;
}

.back-link:hover {
    background: rgba(var(--bs-primary-rgb), 0.3);
}

/* Password State */
.password-state {
    display: flex;
    justify-content: center;
    padding: 4rem 1rem;
}

.password-card {
    background: var(--bs-secondary-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 12px;
    padding: 2.5rem;
    text-align: center;
    max-width: 400px;
    width: 100%;
}

.password-icon {
    width: 64px;
    height: 64px;
    background: rgba(var(--bs-primary-rgb), 0.2);
    border-radius: 50%;
    display: flex;
    align-items: center;
    justify-content: center;
    margin: 0 auto 1.5rem;
}

.password-icon i {
    font-size: 1.75rem;
    color: var(--bs-primary);
}

.password-form {
    margin-top: 1.5rem;
}

.password-input {
    width: 100%;
    padding: 0.875rem 1rem;
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 8px;
    color: var(--bs-body-color);
    font-size: 1rem;
}

.password-error {
    color: var(--bs-danger);
    font-size: 0.875rem;
    margin-top: 0.75rem;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.375rem;
}

.password-submit {
    width: 100%;
    padding: 0.875rem;
    background: var(--bs-primary);
    border: none;
    border-radius: 8px;
    color: var(--bs-white);
    font-weight: 600;
    cursor: pointer;
    margin-top: 1rem;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    transition: all 0.2s;
}

.password-submit:hover {
    transform: translateY(-2px);
    box-shadow: 0 4px 12px rgba(var(--bs-primary-rgb), 0.4);
}

/* Probe Content */
.probe-content {
    display: flex;
    flex-direction: column;
    gap: 2rem;
}

.probe-header-section {
    background: var(--bs-secondary-bg);
    border: 1px solid var(--bs-border-color);
    border-radius: 12px;
    padding: 1.5rem;
}

.date-picker-wrapper {
    margin-top: 1rem;
    display: flex;
    gap: 0.5rem;
    align-items: center;
}

.date-picker-wrapper :deep(.dp__input) {
    background: var(--bs-body-bg);
    border: 1px solid var(--bs-border-color);
    color: #e2e8f0;
    border-radius: 8px;
    padding: 0.5rem 1rem;
    font-size: 0.875rem;
}

.date-picker-wrapper :deep(.dp__input:hover) {
    border-color: rgba(59, 130, 246, 0.5);
}

.date-picker-wrapper :deep(.dp__input_icon) {
    color: #94a3b8;
}

.probe-title-row {
    display: flex;
    align-items: flex-start;
    gap: 1rem;
}

.probe-icon {
    width: 56px;
    height: 56px;
    background: rgba(59, 130, 246, 0.2);
    color: #93c5fd;
    border-radius: 12px;
    display: flex;
    align-items: center;
    justify-content: center;
    font-size: 1.5rem;
    flex-shrink: 0;
}

.probe-icon.agent { background: rgba(var(--bs-danger-rgb), 0.2); color: var(--bs-danger); }
.probe-icon.ping { background: rgba(var(--bs-success-rgb), 0.2); color: var(--bs-success); }
.probe-icon.mtr { background: rgba(var(--bs-primary-rgb), 0.2); color: var(--bs-primary); }
.probe-icon.trafficsim { background: rgba(var(--bs-info-rgb), 0.2); color: var(--bs-info); }

.probe-title-info h1 {
    margin: 0 0 0.5rem;
    font-size: 1.5rem;
    font-weight: 600;
}

.probe-meta {
    display: flex;
    align-items: center;
    gap: 1rem;
    flex-wrap: wrap;
}

.probe-type-badge {
    display: inline-block;
    padding: 0.25rem 0.75rem;
    background: rgba(243, 244, 246, 0.15);
    color: #9ca3af;
    border-radius: 4px;
    font-size: 0.75rem;
    font-weight: 600;
    text-transform: uppercase;
}

.probe-type-badge.ping { background: rgba(var(--bs-success-rgb), 0.2); color: var(--bs-success); }
.probe-type-badge.mtr { background: rgba(var(--bs-primary-rgb), 0.2); color: var(--bs-primary); }
.probe-type-badge.trafficsim { background: rgba(var(--bs-info-rgb), 0.2); color: var(--bs-info); }
.probe-type-badge.agent { background: rgba(var(--bs-danger-rgb), 0.2); color: var(--bs-danger); }

.probe-interval {
    font-size: 0.875rem;
    color: #9ca3af;
    display: flex;
    align-items: center;
    gap: 0.375rem;
}

.agent-context {
    margin-top: 1rem;
    padding-top: 1rem;
    border-top: 1px solid rgba(255, 255, 255, 0.1);
    display: flex;
    align-items: center;
    gap: 0.75rem;
    flex-wrap: wrap;
}

.context-label {
    color: #9ca3af;
    font-size: 0.875rem;
}

.context-value {
    font-weight: 600;
}

.context-location {
    color: #9ca3af;
    font-size: 0.875rem;
    display: flex;
    align-items: center;
    gap: 0.25rem;
}

/* Data Sections */
.data-tabs {
    display: flex;
    flex-direction: column;
    gap: 2rem;
}

.data-section {
    background: rgba(255, 255, 255, 0.03);
    border: 1px solid rgba(255, 255, 255, 0.1);
    border-radius: 12px;
    padding: 1.5rem;
}

.data-section h2 {
    font-size: 1.125rem;
    font-weight: 600;
    margin: 0 0 1rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.graph-container {
    background: rgba(0, 0, 0, 0.2);
    border-radius: 8px;
    padding: 1rem;
    min-height: 300px;
}

/* Small header spinner shown next to the date picker while data refreshes. */
.refresh-spinner {
    flex-shrink: 0;
}

/* Overlay placed on top of a graph container while its underlying data is
   being refreshed. pointer-events: none so tooltips / hover still work. */
.graph-loading-overlay {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    background: rgba(15, 23, 42, 0.55);
    border-radius: 8px;
    z-index: 5;
    pointer-events: none;
    backdrop-filter: blur(1px);
    animation: fade-in 120ms ease-out;
}

@keyframes fade-in {
    from { opacity: 0; }
    to   { opacity: 1; }
}

[data-theme="light"] .graph-loading-overlay {
    background: rgba(255, 255, 255, 0.55);
}

.stats-summary {
    display: flex;
    gap: 1rem;
    margin-top: 1rem;
    flex-wrap: wrap;
}

.stat-card {
    background: rgba(0, 0, 0, 0.2);
    border-radius: 8px;
    padding: 1rem;
    min-width: 120px;
}

.stat-label {
    font-size: 0.75rem;
    color: #9ca3af;
    text-transform: uppercase;
    margin-bottom: 0.25rem;
}

.stat-value {
    font-size: 1.25rem;
    font-weight: 600;
}

/* MTR Results */
.mtr-results h3 {
    font-size: 1rem;
    font-weight: 500;
    margin: 1.5rem 0 1rem;
    color: #9ca3af;
}

.mtr-item {
    margin-bottom: 1.5rem;
}

.mtr-header {
    margin-bottom: 0.5rem;
}

.mtr-time {
    font-size: 0.875rem;
    color: #9ca3af;
}

/* No Data */
.no-data {
    text-align: center;
    padding: 3rem;
    color: #9ca3af;
}

.no-data i {
    font-size: 2.5rem;
    margin-bottom: 1rem;
    display: block;
}

/* Footer */
.shared-footer {
    margin-top: 3rem;
    padding: 1.5rem;
    text-align: center;
    border-top: 1px solid rgba(255, 255, 255, 0.1);
}

.shared-footer p {
    color: #666;
    font-size: 0.875rem;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
}

/* Direction Toggle for AGENT probes */
.direction-toggle {
    display: flex;
    align-items: center;
    gap: 1rem;
    padding: 1rem 1.25rem;
    background: rgba(255, 255, 255, 0.02);
    border: 1px solid rgba(255, 255, 255, 0.1);
    border-radius: 12px;
    margin-bottom: 1.5rem;
}

.direction-label {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    color: #9ca3af;
    font-size: 0.875rem;
    font-weight: 500;
}

.direction-buttons {
    display: flex;
    gap: 0.5rem;
    flex: 1;
}

.direction-btn {
    flex: 1;
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 0.5rem;
    padding: 0.75rem 1rem;
    background: rgba(255, 255, 255, 0.05);
    border: 1px solid rgba(255, 255, 255, 0.1);
    border-radius: 8px;
    color: #9ca3af;
    font-size: 0.85rem;
    cursor: pointer;
    transition: all 0.2s;
}

.direction-btn:hover {
    background: rgba(255, 255, 255, 0.08);
    border-color: rgba(255, 255, 255, 0.2);
}

.direction-btn.active {
    background: rgba(59, 130, 246, 0.15);
    border-color: rgba(59, 130, 246, 0.4);
    color: #93c5fd;
}

.direction-btn .agent-name {
    font-weight: 500;
    max-width: 120px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
}

.direction-btn .direction-arrow {
    color: #6b7280;
    font-weight: 600;
}

/* Subsection titles */
.subsection-title {
    font-size: 1rem;
    font-weight: 500;
    color: #94a3b8;
    margin: 1.5rem 0 1rem;
    display: flex;
    align-items: center;
    gap: 0.5rem;
}

.subsection-title i {
    color: #3b82f6;
}

/* Network Map Container */
.network-map-container {
    background: rgba(0, 0, 0, 0.2);
    border-radius: 12px;
    padding: 1rem;
    margin-bottom: 1.5rem;
}

/* MTR Results Header */
.mtr-results-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 1rem;
}

.mtr-results-header h3 {
    font-size: 1rem;
    font-weight: 500;
    margin: 0;
}

.mtr-count {
    font-size: 0.8rem;
    color: #6b7280;
    background: rgba(255, 255, 255, 0.05);
    padding: 0.25rem 0.75rem;
    border-radius: 999px;
}

/* MTR Pagination */
.mtr-pagination {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 1rem;
    margin-top: 1.5rem;
    padding-top: 1rem;
    border-top: 1px solid rgba(255, 255, 255, 0.1);
}

.pagination-btn {
    display: flex;
    align-items: center;
    gap: 0.375rem;
    padding: 0.5rem 1rem;
    background: rgba(255, 255, 255, 0.05);
    border: 1px solid rgba(255, 255, 255, 0.1);
    border-radius: 6px;
    color: #94a3b8;
    font-size: 0.85rem;
    cursor: pointer;
    transition: all 0.2s;
}

.pagination-btn:hover:not(:disabled) {
    background: rgba(59, 130, 246, 0.15);
    border-color: rgba(59, 130, 246, 0.3);
    color: #93c5fd;
}

.pagination-btn:disabled {
    opacity: 0.4;
    cursor: not-allowed;
}

.pagination-info {
    font-size: 0.85rem;
    color: #6b7280;
}

/* Loading and Empty States */
.loading-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 3rem 1rem;
    color: #94a3b8;
    gap: 1rem;
}

.loading-state .spinner-border {
    width: 2rem;
    height: 2rem;
    border-width: 0.2em;
}

.empty-state {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    padding: 3rem 1rem;
    color: #64748b;
    text-align: center;
}

.empty-state i {
    font-size: 2.5rem;
    margin-bottom: 0.75rem;
    opacity: 0.5;
}

.empty-state p {
    margin: 0;
    font-size: 0.9rem;
}

/* MTR Help Text */
.mtr-help-text {
    display: flex;
    align-items: center;
    gap: 0.5rem;
    margin-top: 0.75rem;
    padding: 0.5rem 0.75rem;
    font-size: 0.8rem;
    color: #64748b;
    background: rgba(59, 130, 246, 0.05);
    border-radius: 6px;
}

.mtr-help-text i {
    color: #3b82f6;
}

/* Light Theme Support - Comprehensive */
[data-theme="light"] .shared-probe-page {
    background: linear-gradient(135deg, #f8fafc 0%, #e2e8f0 100%);
    color: #1f2937;
}

[data-theme="light"] .shared-header {
    background: rgba(255, 255, 255, 0.95);
    border-bottom-color: #e5e7eb;
}

[data-theme="light"] .brand {
    color: #1f2937;
}

[data-theme="light"] .back-btn {
    background: rgba(0, 0, 0, 0.05);
    color: #6b7280;
}

[data-theme="light"] .back-btn:hover {
    background: rgba(0, 0, 0, 0.1);
    color: #1f2937;
}

[data-theme="light"] .theme-toggle-btn {
    background: rgba(0, 0, 0, 0.05);
    color: #6b7280;
}

[data-theme="light"] .theme-toggle-btn:hover {
    background: rgba(0, 0, 0, 0.1);
    color: #1f2937;
}

[data-theme="light"] .loading-state,
[data-theme="light"] .error-state {
    color: #6b7280;
}

[data-theme="light"] .error-state i {
    color: #ef4444;
}

[data-theme="light"] .back-link {
    background: rgba(59, 130, 246, 0.1);
    color: #2563eb;
}

[data-theme="light"] .back-link:hover {
    background: rgba(59, 130, 246, 0.15);
}

[data-theme="light"] .password-card {
    background: rgba(255, 255, 255, 0.95);
    border-color: #e5e7eb;
    box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.05);
}

[data-theme="light"] .password-card h2 {
    color: #1f2937;
}

[data-theme="light"] .password-card p {
    color: #6b7280;
}

[data-theme="light"] .password-icon {
    background: rgba(59, 130, 246, 0.1);
}

[data-theme="light"] .password-icon i {
    color: #2563eb;
}

[data-theme="light"] .password-input {
    background: #f9fafb;
    border-color: #d1d5db;
    color: #1f2937;
}

[data-theme="light"] .password-input:focus {
    border-color: #3b82f6;
    background: white;
}

[data-theme="light"] .password-error {
    color: #dc2626;
}

[data-theme="light"] .probe-header-section {
    background: rgba(255, 255, 255, 0.9);
    border-color: #e5e7eb;
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
}

[data-theme="light"] .probe-title-info h1 {
    color: #1f2937;
}

[data-theme="light"] .probe-icon {
    background: rgba(59, 130, 246, 0.1);
    color: #2563eb;
}

[data-theme="light"] .probe-icon.agent { background: rgba(var(--bs-danger-rgb), 0.1); color: var(--bs-danger); }
[data-theme="light"] .probe-icon.ping { background: rgba(var(--bs-success-rgb), 0.1); color: var(--bs-success); }
[data-theme="light"] .probe-icon.mtr { background: rgba(var(--bs-primary-rgb), 0.1); color: var(--bs-primary); }
[data-theme="light"] .probe-icon.trafficsim { background: rgba(var(--bs-info-rgb), 0.1); color: var(--bs-info); }

[data-theme="light"] .probe-type-badge {
    background: rgba(107, 114, 128, 0.1);
    color: #6b7280;
}

[data-theme="light"] .probe-type-badge.ping { background: rgba(var(--bs-success-rgb), 0.1); color: var(--bs-success); }
[data-theme="light"] .probe-type-badge.mtr { background: rgba(var(--bs-primary-rgb), 0.1); color: var(--bs-primary); }
[data-theme="light"] .probe-type-badge.trafficsim { background: rgba(var(--bs-info-rgb), 0.1); color: var(--bs-info); }
[data-theme="light"] .probe-type-badge.agent { background: rgba(var(--bs-danger-rgb), 0.1); color: var(--bs-danger); }

[data-theme="light"] .probe-interval {
    color: #6b7280;
}

[data-theme="light"] .agent-context {
    border-top-color: #e5e7eb;
}

[data-theme="light"] .context-label {
    color: #6b7280;
}

[data-theme="light"] .context-value {
    color: #1f2937;
}

[data-theme="light"] .context-location {
    color: #6b7280;
}

[data-theme="light"] .date-picker-wrapper :deep(.dp__input) {
    background: rgba(0, 0, 0, 0.02);
    border-color: #d1d5db;
    color: #1f2937;
}

[data-theme="light"] .date-picker-wrapper :deep(.dp__input:hover) {
    border-color: #3b82f6;
}

[data-theme="light"] .date-picker-wrapper :deep(.dp__input_icon) {
    color: #6b7280;
}

[data-theme="light"] .direction-toggle {
    background: rgba(255, 255, 255, 0.9);
    border-color: #e5e7eb;
}

[data-theme="light"] .direction-label {
    color: #6b7280;
}

[data-theme="light"] .direction-btn {
    background: rgba(0, 0, 0, 0.02);
    border-color: #e5e7eb;
    color: #6b7280;
}

[data-theme="light"] .direction-btn:hover {
    background: rgba(0, 0, 0, 0.05);
    border-color: #d1d5db;
}

[data-theme="light"] .direction-btn.active {
    background: rgba(59, 130, 246, 0.1);
    border-color: rgba(59, 130, 246, 0.3);
    color: #2563eb;
}

[data-theme="light"] .direction-btn .direction-arrow {
    color: #9ca3af;
}

[data-theme="light"] .data-section {
    background: rgba(255, 255, 255, 0.9);
    border-color: #e5e7eb;
    box-shadow: 0 1px 3px rgba(0, 0, 0, 0.05);
}

[data-theme="light"] .data-section h2 {
    color: #1f2937;
}

[data-theme="light"] .graph-container {
    background: rgba(0, 0, 0, 0.02);
}

[data-theme="light"] .stat-card {
    background: rgba(0, 0, 0, 0.02);
}

[data-theme="light"] .stat-label {
    color: #6b7280;
}

[data-theme="light"] .stat-value {
    color: #1f2937;
}

[data-theme="light"] .subsection-title {
    color: #6b7280;
}

[data-theme="light"] .network-map-container {
    background: rgba(0, 0, 0, 0.02);
}

[data-theme="light"] .mtr-results-header h3 {
    color: #1f2937;
}

[data-theme="light"] .mtr-count {
    background: rgba(0, 0, 0, 0.05);
    color: #6b7280;
}

[data-theme="light"] .mtr-time {
    color: #6b7280;
}

[data-theme="light"] .mtr-pagination {
    border-top-color: #e5e7eb;
}

[data-theme="light"] .pagination-btn {
    background: rgba(0, 0, 0, 0.02);
    border-color: #e5e7eb;
    color: #6b7280;
}

[data-theme="light"] .pagination-btn:hover:not(:disabled) {
    background: rgba(59, 130, 246, 0.1);
    border-color: rgba(59, 130, 246, 0.3);
    color: #2563eb;
}

[data-theme="light"] .pagination-info {
    color: #6b7280;
}

[data-theme="light"] .no-data {
    color: #9ca3af;
}

[data-theme="light"] .empty-state {
    color: #6b7280;
}

[data-theme="light"] .loading-state {
    color: #6b7280;
}

[data-theme="light"] .mtr-help-text {
    background: rgba(59, 130, 246, 0.05);
    color: #6b7280;
}

[data-theme="light"] .shared-footer {
    border-top-color: #e5e7eb;
}

[data-theme="light"] .shared-footer p {
    color: #9ca3af;
}
</style>
