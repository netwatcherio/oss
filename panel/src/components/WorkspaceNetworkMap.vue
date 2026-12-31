<template>
  <div class="workspace-network-map-container">
    <div class="map-header">
      <h3 class="map-title">
        <i class="bi bi-diagram-3"></i>
        Network Topology Map
        <span v-if="isLive" class="live-badge" :class="{ pulse: isPulsing }">
          <i class="bi bi-broadcast"></i> Live
        </span>
        <span v-if="graphStats" class="graph-stats">
          <span class="stat" title="Agents"><i class="bi bi-hdd-network"></i> {{ graphStats.agentCount }}</span>
          <span class="stat" title="Hops"><i class="bi bi-arrow-down-up"></i> {{ graphStats.hopCount }}</span>
          <span class="stat" title="Destinations"><i class="bi bi-geo-alt"></i> {{ graphStats.destCount }}</span>
          <span class="stat" title="Avg Latency"><i class="bi bi-clock"></i> {{ graphStats.avgLatency.toFixed(0) }}ms</span>
        </span>
      </h3>
      <div class="controls">
        <button @click="refreshData" class="control-btn" :disabled="loading" title="Refresh (R)">
          <i class="bi bi-arrow-clockwise" :class="{ 'spin': loading }"></i>
          Refresh
        </button>
        <button @click="zoomIn" class="control-btn" title="Zoom In (+)" aria-label="Zoom In (+)">
          <i class="bi bi-plus-lg"></i>
        </button>
        <button @click="zoomOut" class="control-btn" title="Zoom Out (-)" aria-label="Zoom Out (-)">
          <i class="bi bi-dash-lg"></i>
        </button>
        <button @click="fitToScreen" class="control-btn" title="Fit to Screen (F)" aria-label="Fit to Screen (F)">
          <i class="bi bi-arrows-fullscreen"></i>
        </button>
        <button @click="toggleFullscreen" class="control-btn" title="Fullscreen (Shift+F)" aria-label="Fullscreen (Shift+F)">
          <i :class="isFullscreen ? 'bi bi-fullscreen-exit' : 'bi bi-fullscreen'"></i>
        </button>
        <div class="control-divider"></div>
        <button @click="exportSVG" class="control-btn" title="Export SVG">
          <i class="bi bi-download"></i>
          SVG
        </button>
        <button @click="exportPNG" class="control-btn" title="Export PNG">
          <i class="bi bi-image"></i>
          PNG
        </button>
        <div class="control-divider"></div>
        <button @click="resetView" class="control-btn" title="Reset Zoom" aria-label="Reset Zoom">
          <i class="bi bi-aspect-ratio"></i>
        </button>
        <div class="layout-toggle">
          <button 
            @click="layoutMode = 'force'; updateLayout()" 
            class="layout-btn" 
            :class="{ active: layoutMode === 'force' }"
          >
            <i class="bi bi-stars"></i> Force
          </button>
          <button 
            @click="layoutMode = 'hierarchical'; updateLayout()"
            class="layout-btn"
            :class="{ active: layoutMode === 'hierarchical' }"
          >
            <i class="bi bi-diagram-3"></i> Hierarchical
          </button>
          <button 
            @click="layoutMode = 'concentric'; updateLayout()"
            class="layout-btn"
            :class="{ active: layoutMode === 'concentric' }"
          >
            <i class="bi bi-bullseye"></i> Concentric
          </button>
        </div>
        <select v-model="colorMode" class="control-select">
          <option value="combined">Combined Metrics</option>
          <option value="latency">Latency Only</option>
          <option value="packetLoss">Packet Loss Only</option>
        </select>
        <select v-model="selectedLookback" class="control-select" @change="refreshData">
          <option :value="60">Last Hour</option>
          <option :value="360">Last 6 Hours</option>
          <option :value="720">Last 12 Hours</option>
          <option :value="1440">Last 24 Hours</option>
        </select>
      </div>
    </div>
    
    <div v-if="loading && !mapData" class="loading-state">
      <div class="spinner"></div>
      <p>Loading network topology...</p>
    </div>
    
    <div v-else-if="!mapData || mapData.nodes.length === 0" class="empty-state">
      <i class="bi bi-diagram-3"></i>
      <h5>No Network Data Available</h5>
      <p>Ensure agents have active MTR or PING probes configured.</p>
    </div>
    
    <div v-else class="map-content">
      <div class="map-stage">
        <div class="map-overlay">
          <div class="map-search">
            <i class="bi bi-search"></i>
            <input
              ref="searchInputRef"
              v-model="mapSearch"
              type="search"
              placeholder="Find agent, hop or destination…  ( / )"
              aria-label="Find a node on the map"
              @keydown.enter.prevent="focusNextMatch"
              @keydown.escape="mapSearch = ''"
            />
            <span v-if="mapSearch" class="match-count">{{ searchMatches.length ? `${searchIndex + 1}/${searchMatches.length}` : 'No match' }}</span>
            <ul v-if="mapSearch && searchMatches.length && showSuggestions" class="search-suggestions" role="listbox">
              <li
                v-for="(n, i) in searchMatches.slice(0, 8)"
                :key="n.id"
                role="option"
                :class="{ active: i === searchIndex }"
                @mousedown.prevent="focusMatch(i)"
              >
                <i :class="n.type === 'agent' ? 'bi bi-hdd-network' : n.type === 'destination' ? 'bi bi-geo-alt' : 'bi bi-circle'"></i>
                <span class="sugg-name">{{ n.hostname || n.label || n.ip }}</span>
                <span v-if="n.ip && (n.hostname || n.label) !== n.ip" class="sugg-ip">{{ n.ip }}</span>
              </li>
            </ul>
          </div>
          <button
            class="overlay-toggle"
            :class="{ active: issuesOnly }"
            :disabled="!hasIssues && !issuesOnly"
            :title="hasIssues ? 'Show only paths through degraded or critical nodes' : 'No degraded or critical nodes in this window'"
            @click="issuesOnly = !issuesOnly"
          >
            <i class="bi bi-exclamation-triangle"></i> Issues only
            <span v-if="hasIssues" class="issue-count">{{ issueNodeCount }}</span>
          </button>
        </div>
        <div ref="containerRef" class="network-map"></div>
        <div class="map-hint">Scroll to zoom · drag to pan · click a node to trace its paths · zoom in for hop labels</div>
      </div>
      <div class="map-legend" aria-label="Map legend">
        <span class="legend-group">
          <span class="legend-item"><span class="lg-dot" style="background:var(--nw-accent-solid)"></span>Agent</span>
          <span class="legend-item"><span class="lg-dot" style="background:var(--nw-status-unknown)"></span>Agent offline</span>
          <span class="legend-item"><span class="lg-square" style="background:var(--bs-secondary-color)"></span>Destination</span>
          <span class="legend-item"><span class="lg-dot small"></span>Hop</span>
          <span class="legend-item"><span class="lg-dot small shared"></span>Shared hop</span>
        </span>
        <span class="legend-group">
          <span class="legend-title">{{ colorMode === 'latency' ? 'Latency' : colorMode === 'packetLoss' ? 'Packet loss' : 'Health' }}</span>
          <span v-for="item in legendItems" :key="item.label" class="legend-item">
            <span class="lg-swatch" :style="{ background: item.color }"></span>{{ item.label }}
          </span>
        </span>
      </div>
      
      <!-- Destination Summary Panel -->
      <div v-if="mapData?.destinations?.length" class="destinations-panel">
        <div class="panel-header-row">
          <h5 class="panel-title">
            <i class="bi bi-geo-alt"></i>
            Destination Overview
            <span class="dest-count">({{ filteredDestinations.length }} of {{ mapData.destinations.length }})</span>
          </h5>
          <div class="dest-filters">
            <select v-model="statusFilter" class="dest-status-filter">
              <option value="all">All Status</option>
              <option value="healthy">Healthy</option>
              <option value="degraded">Degraded</option>
              <option value="critical">Critical</option>
            </select>
            <div class="dest-search">
              <i class="bi bi-search"></i>
              <input 
                v-model="destinationSearch" 
                type="text" 
                placeholder="Search targets..." 
                class="dest-search-input"
              />
              <button v-if="destinationSearch" @click="destinationSearch = ''" class="dest-search-clear">
                <i class="bi bi-x"></i>
              </button>
            </div>
          </div>
        </div>
        <div class="destinations-table-wrapper">
          <table class="destinations-table">
            <thead>
              <tr>
                <th style="width: 30px;"></th>
                <th>Target</th>
                <th>Agents</th>
                <th>Hops</th>
                <th>Latency</th>
                <th>Loss</th>
                <th>Probes</th>
                <th>Endpoints</th>
              </tr>
            </thead>
            <tbody>
              <template v-for="dest in filteredDestinations" :key="dest.target">
              <tr 
                  @click="toggleExpand(dest.target)"
                  class="dest-row expandable"
                  :class="{ expanded: expandedDest === dest.target }"
              >
                <td>
                  <span class="expand-icon" :class="{ rotated: expandedDest === dest.target }">
                    <i class="bi bi-chevron-right"></i>
                  </span>
                  <span class="status-indicator" :class="'status-' + dest.status">
                    <i :class="getStatusIcon(dest.status)"></i>
                  </span>
                </td>
                <td class="target-cell">
                  <span v-if="isAgentTarget(dest.target)" class="agent-badge-inline">
                    <i class="bi bi-hdd-network"></i> {{ getDestinationLabel(dest.target) }}
                  </span>
                  <template v-else>
                    <div class="target-name">{{ dest.hostname || dest.target }}</div>
                    <div v-if="dest.hostname && dest.hostname !== dest.target" class="target-ip">{{ dest.target }}</div>
                  </template>
                  <span v-if="dest.has_bidirectional" class="bidir-badge" title="Bidirectional probes exist">
                    <i class="bi bi-arrow-left-right"></i>
                  </span>
                </td>
                <td class="text-center">{{ dest.agent_count }}</td>
                <td class="text-center">{{ dest.hop_count || '-' }}</td>
                <td :class="getLatencyClass(dest.avg_latency)">
                  {{ dest.avg_latency?.toFixed(1) || '0' }} ms
                </td>
                <td :class="getPacketLossClass(dest.packet_loss)">
                  {{ dest.packet_loss?.toFixed(1) || '0' }}%
                </td>
                <td>
                  <span v-for="pt in dest.probe_types" :key="pt" 
                        class="probe-badge" :class="'probe-' + pt.toLowerCase()"
                        :title="probeTypeTitle(pt)">
                    {{ pt }}
                  </span>
                </td>
                <td class="text-center">
                  {{ dest.expanded_endpoints?.length || 0 }}
                  <button
                    class="locate-btn"
                    title="Show on map"
                    aria-label="Show on map"
                    @click.stop="highlightDestination(dest.target)"
                  ><i class="bi bi-crosshair"></i></button>
                </td>
              </tr>
              <!-- Expanded endpoint details row -->
              <tr v-if="expandedDest === dest.target && dest.expanded_endpoints?.length" 
                  class="endpoint-detail-row">
                <td colspan="8">
                  <div class="endpoint-detail-content">
                    <div class="endpoint-detail-header">
                      <span class="col-agent">Agent</span>
                      <span class="col-target">Target</span>
                      <span class="col-probe">MTR</span>
                      <span class="col-probe">PING</span>
                      <span class="col-probe">TRAFFICSIM</span>
                      <span class="col-latency">Latency</span>
                      <span class="col-loss">Loss</span>
                      <span class="col-bidir">Bidir</span>
                    </div>
                    <div v-for="(ep, idx) in dest.expanded_endpoints" :key="idx" 
                         class="endpoint-detail-item"
                         :class="{ 'bidirectional': ep.is_bidirectional }">
                      <span class="col-agent">
                        <i class="bi bi-hdd-network"></i> {{ ep.agent_name || `Agent #${ep.agent_id}` }}
                      </span>
                      <span class="col-target">
                        <template v-if="ep.target_agent_id">
                          <i class="bi bi-arrow-right"></i> {{ ep.target_agent_name || `Agent #${ep.target_agent_id}` }}
                        </template>
                        <template v-else>
                          {{ ep.target }}
                        </template>
                      </span>
                      <span class="col-probe">
                        <i v-if="ep.has_mtr" class="bi bi-check-circle-fill text-success" title="MTR enabled"></i>
                        <i v-else class="bi bi-dash-circle text-muted" title="MTR not enabled"></i>
                      </span>
                      <span class="col-probe">
                        <i v-if="ep.has_ping" class="bi bi-check-circle-fill text-success" title="PING enabled"></i>
                        <i v-else class="bi bi-dash-circle text-muted" title="PING not enabled (ICMP often blocked)"></i>
                      </span>
                      <span class="col-probe">
                        <i v-if="ep.has_trafficsim" class="bi bi-check-circle-fill text-success" title="TrafficSim enabled"></i>
                        <i v-else class="bi bi-dash-circle text-muted" title="TrafficSim not enabled (target has no server)"></i>
                      </span>
                      <span class="col-latency" :class="getLatencyClass(ep.avg_latency)">
                        {{ ep.avg_latency?.toFixed(1) || '0' }} ms
                      </span>
                      <span class="col-loss" :class="getPacketLossClass(ep.packet_loss)">
                        {{ ep.packet_loss?.toFixed(1) || '0' }}%
                      </span>
                      <span class="col-bidir">
                        <i v-if="ep.is_bidirectional" class="bi bi-arrow-left-right text-success" title="Bidirectional"></i>
                        <i v-else class="bi bi-dash text-muted"></i>
                      </span>
                    </div>
                  </div>
                </td>
              </tr>
              </template>
            </tbody>
          </table>
        </div>
      </div>
    </div>
    
    <div v-if="selectedNode" class="node-detail-panel" :class="{ minimized: panelMinimized }">
      <div class="panel-header">
        <h4 v-show="!panelMinimized">{{ selectedNode.hostname || selectedNode.label || selectedNode.ip || 'Unknown' }}</h4>
        <div class="panel-controls">
          <button class="panel-btn" @click="panelLocked = !panelLocked" :class="{ active: panelLocked }" title="Lock panel" aria-label="Lock panel">
            <i :class="panelLocked ? 'bi bi-lock-fill' : 'bi bi-unlock'"></i>
          </button>
          <button class="panel-btn" @click="panelMinimized = !panelMinimized" title="Minimize" aria-label="Minimize">
            <i :class="panelMinimized ? 'bi bi-chevron-expand' : 'bi bi-dash-lg'"></i>
          </button>
          <button class="panel-btn close" @click="closePanel" title="Close" aria-label="Close">
            <i class="bi bi-x-lg"></i>
          </button>
        </div>
      </div>
      <div v-show="!panelMinimized" class="panel-content">
        <div class="detail-row" v-if="selectedNode.type">
          <span class="label">Type:</span>
          <span class="value badge" :class="'badge-' + selectedNode.type">{{ selectedNode.type }}</span>
        </div>
        <div class="detail-row" v-if="selectedNode.ip">
          <span class="label">IP:</span>
          <span class="value mono">{{ selectedNode.ip }}</span>
        </div>
        <div class="detail-row" v-if="selectedNode.hostname">
          <span class="label">Hostname:</span>
          <span class="value">{{ selectedNode.hostname }}</span>
        </div>
        <div class="detail-row" v-if="selectedNode.hop_number">
          <span class="label">Hop:</span>
          <span class="value">#{{ selectedNode.hop_number }}</span>
        </div>
        <div class="detail-row">
          <span class="label">Avg Latency:</span>
          <span class="value" :class="getLatencyClass(selectedNode.avg_latency)">
            {{ selectedNode.avg_latency?.toFixed(2) || '0' }} ms
          </span>
        </div>
        <div class="detail-row">
          <span class="label">Packet Loss:</span>
          <span class="value" :class="getPacketLossClass(selectedNode.packet_loss)">
            {{ selectedNode.packet_loss?.toFixed(1) || '0' }}%
          </span>
        </div>
        <div class="detail-row" v-if="selectedNode.path_count">
          <span class="label">Paths:</span>
          <span class="value">{{ selectedNode.path_count }}</span>
        </div>
        <div class="detail-section" v-if="aggregatedRoutes.length > 0">
          <span class="section-title"><i class="bi bi-arrow-right-circle"></i> Routes through this node</span>
          <div class="routes-list">
            <div v-for="{ route, count } in aggregatedRoutes" :key="route" class="route-item">
              <span class="route-path">{{ route }}</span>
              <span v-if="count > 1" class="route-count">×{{ count }}</span>
            </div>
            <div v-if="selectedNode.path_ids && selectedNode.path_ids.length > aggregatedRoutes.length" class="route-item text-muted">
              <i class="bi bi-three-dots"></i> {{ selectedNode.path_ids.length - aggregatedRoutes.length }} more routes
            </div>
          </div>
        </div>
        <div class="detail-section" v-if="selectedNode.shared_agents && selectedNode.shared_agents.length > 1">
          <span class="section-title"><i class="bi bi-share"></i> Shared by {{ selectedNode.shared_agents.length }} agents</span>
          <div class="shared-agents">
            <span v-for="(agentId, index) in selectedNode.shared_agents" :key="agentId" class="agent-badge">
              {{ getAgentName(agentId) }}<span v-if="index < selectedNode.shared_agents.length - 1">, </span>
            </span>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<script lang="ts" setup>
import { ref, shallowRef, onMounted, watch, onUnmounted, computed } from 'vue';
import * as d3 from 'd3';
import type { NetworkMapNode, NetworkMapEdge, NetworkMapData, DestinationSummary, EndpointInfo } from '@/types';
import { useWebSocket } from '@/composables/useWebSocket';
import request from '@/services/request';
import { statusColor as themeStatusColor, type LinkStatus } from '@/utils/status';
import { cssVar } from '@/utils/tokens';
import { themeService } from '@/services/themeService';

const props = defineProps<{
  workspaceId: number;
  initialData?: NetworkMapData;
}>();

const emit = defineEmits<{
  (e: 'node-select', node: NetworkMapNode): void;
  (e: 'refresh'): void;
}>();

const containerRef = ref<HTMLElement | null>(null);
const colorMode = ref<'combined' | 'latency' | 'packetLoss'>('combined');
const layoutMode = ref<'force' | 'hierarchical' | 'concentric'>('hierarchical');
const selectedLookback = ref<number>(60);
const loading = ref(false);
const statusFilter = ref<'all' | 'healthy' | 'degraded' | 'critical'>('all');
// shallowRef: the payload is replaced wholesale, never edited in place, and
// can hold thousands of hop nodes that don't need deep reactivity.
const mapData = shallowRef<NetworkMapData | null>(props.initialData || null);
const selectedNode = ref<NetworkMapNode | null>(null);
const isPulsing = ref(false);
const isLive = ref(false);
const panelLocked = ref(false);
const panelMinimized = ref(false);
const expandedDest = ref<string | null>(null);
const isFullscreen = ref(false);
const destinationSearch = ref('');
const mapSearch = ref('');
const searchIndex = ref(0);
const showSuggestions = ref(true);
const searchInputRef = ref<HTMLInputElement | null>(null);
const issuesOnly = ref(false);

// Bumped on theme change so token-derived legend colours are re-read
const themeTick = ref(0);
const legendItems = computed(() => {
  void themeTick.value;
  return legendFor(colorMode.value);
});

const issueNodeCount = computed(() =>
  (mapData.value?.nodes ?? []).filter(n => n.status === 'degraded' || n.status === 'critical').length
);
const hasIssues = computed(() => issueNodeCount.value > 0);

// Same matching as the visualization: name, hostname or IP, agents first.
const searchMatches = computed(() => {
  const q = mapSearch.value.trim().toLowerCase();
  if (!q) return [];
  const rank = { agent: 0, destination: 1, hop: 2 } as const;
  return (mapData.value?.nodes ?? [])
    .filter(n => [n.label, n.hostname, n.ip].some(v => v && v.toLowerCase().includes(q)))
    .sort((a, b) => rank[a.type] - rank[b.type]);
});
watch(mapSearch, () => { searchIndex.value = 0; showSuggestions.value = true; });

const focusMatch = (i: number) => {
  const node = searchMatches.value[i];
  if (!node || !visualization) return;
  searchIndex.value = i;
  showSuggestions.value = false;
  panelLocked.value = false;
  visualization.focusNode(node.id);
};
const focusNextMatch = () => {
  if (!searchMatches.value.length) return;
  // First Enter focuses the highlighted suggestion; later ones cycle
  const next = showSuggestions.value ? searchIndex.value : (searchIndex.value + 1) % searchMatches.value.length;
  focusMatch(next);
};

watch(issuesOnly, on => visualization?.setIssuesOnly(on));

let visualization: WorkspaceNetworkVisualization | null = null;

const closePanel = () => {
  selectedNode.value = null;
  panelLocked.value = false;
  panelMinimized.value = false;
};

const toggleExpand = (target: string) => {
  expandedDest.value = expandedDest.value === target ? null : target;
};

// WebSocket subscription for live updates
const { subscribe, connected } = useWebSocket();

const fetchMapData = async () => {
  loading.value = true;
  try {
    const response = await request.get<NetworkMapData>(
      `/workspaces/${props.workspaceId}/network-map?lookback=${selectedLookback.value}`
    );
    // The mapData watcher (flush: 'post') renders once the DOM is updated
    mapData.value = response.data;
  } catch (err) {
    console.error('[WorkspaceNetworkMap] Fetch error:', err);
  } finally {
    loading.value = false;
  }
};

const refreshData = () => {
  fetchMapData();
  emit('refresh');
};

// Live updates can arrive in bursts (one per agent report); apply at most
// one per second, always the latest.
let pendingUpdate: NetworkMapData | null = null;
let updateTimer: ReturnType<typeof setTimeout> | null = null;
const handleNetworkMapUpdate = (data: NetworkMapData) => {
  if (data.workspace_id !== props.workspaceId) return;
  pendingUpdate = data;
  if (updateTimer) return;
  updateTimer = setTimeout(() => {
    updateTimer = null;
    if (!pendingUpdate) return;
    mapData.value = pendingUpdate;
    pendingUpdate = null;
    isPulsing.value = true;
    setTimeout(() => { isPulsing.value = false; }, 500);
  }, 1000);
};

const resetView = () => {
  visualization?.resetZoom();
};

const zoomIn = () => {
  visualization?.zoomIn();
};

const zoomOut = () => {
  visualization?.zoomOut();
};

const fitToScreen = () => {
  visualization?.fitToScreen();
};

const toggleFullscreen = async () => {
  try {
    if (!document.fullscreenElement) {
      await containerRef.value?.closest('.workspace-network-map-container')?.requestFullscreen();
      isFullscreen.value = true;
    } else {
      await document.exitFullscreen();
      isFullscreen.value = false;
    }
  } catch (err) {
    console.error('[WorkspaceNetworkMap] Fullscreen error:', err);
  }
};

const exportSVG = () => {
  visualization?.exportSVG();
};

const exportPNG = () => {
  visualization?.exportPNG();
};

const updateLayout = () => {
  if (visualization) {
    visualization.setLayout(layoutMode.value);
  }
};

const createVisualization = () => {
  if (!containerRef.value || !mapData.value || mapData.value.nodes.length === 0) return;

  // Carry node positions and the zoom/pan transform over to the new
  // visualization so a data refresh doesn't reset the user's view.
  const snapshot = visualization?.snapshot();
  if (visualization) {
    visualization.destroy();
  }

  visualization = new WorkspaceNetworkVisualization(
    containerRef.value,
    mapData.value,
    colorMode.value,
    layoutMode.value,
    (node) => {
      // Respect panel lock - don't change selection when locked
      if (panelLocked.value) return;
      
      selectedNode.value = node;
      emit('node-select', node);
      // Highlight paths through this node
      if (visualization) {
        visualization.highlightPath(node.id);
      }
    },
    snapshot
  );
  renderedColorMode = colorMode.value;
  if (issuesOnly.value) visualization.setIssuesOnly(true);
  if (selectedNode.value) visualization.highlightPath(selectedNode.value.id);
};

let renderedColorMode: string | null = null;

// Re-render when data or colour mode change. When only metric values
// changed (same nodes, edges and statuses), patch the data in place
// instead of tearing down and re-running the force layout.
const renderMap = () => {
  const data = mapData.value;
  if (
    visualization && data &&
    visualization.isMountedIn(containerRef.value) &&
    visualization.canUpdateInPlace(data)
  ) {
    visualization.updateInPlace(data);
    // Metric colours may have moved even when structure didn't
    visualization.setColorMode(colorMode.value);
    renderedColorMode = colorMode.value;
    return;
  }
  createVisualization();
};

const getLatencyClass = (latency: number) => {
  if (latency < 20) return 'text-success';
  if (latency < 50) return 'text-warning';
  return 'text-danger';
};

const getPacketLossClass = (loss: number) => {
  if (loss < 1) return 'text-success';
  if (loss < 5) return 'text-warning';
  return 'text-danger';
};

const getStatusIcon = (status: string) => {
  switch (status) {
    case 'healthy': return 'bi bi-check-circle-fill text-success';
    case 'degraded': return 'bi bi-exclamation-triangle-fill text-warning';
    case 'critical': return 'bi bi-x-circle-fill text-danger';
    default: return 'bi bi-question-circle text-muted';
  }
};

const highlightDestination = (target: string) => {
  const destNode = mapData.value?.nodes.find(n => n.id === target || n.ip === target || n.label === target || n.hostname === target);
  if (!destNode || !visualization) return;
  panelLocked.value = false;
  visualization.focusNode(destNode.id);
  containerRef.value?.scrollIntoView({ behavior: 'smooth', block: 'center' });
};

// Debounce function for resize
let resizeTimeout: ReturnType<typeof setTimeout> | null = null;
const handleResize = () => {
  if (resizeTimeout) clearTimeout(resizeTimeout);
  resizeTimeout = setTimeout(() => {
    if (visualization && containerRef.value) {
      visualization.resize(containerRef.value.clientWidth);
    }
  }, 200);
};

let themeUnsubscribe: (() => void) | null = null;

onMounted(async () => {
  // Draw any initial data straight away instead of waiting on the fetch
  if (mapData.value) renderMap();
  await fetchMapData();
  
  // Add resize listener for responsive visualization
  window.addEventListener('resize', handleResize);
  
  // Keyboard shortcuts
  window.addEventListener('keydown', handleKeydown);
  
  // Fullscreen change listener
  document.addEventListener('fullscreenchange', () => {
    isFullscreen.value = !!document.fullscreenElement;
  });
  
  // Re-read token colours when the theme flips (labels use CSS vars and need nothing)
  themeUnsubscribe = themeService.onThemeChange(() => {
    requestAnimationFrame(() => {
      themeTick.value++;
      visualization?.restyle();
    });
  });

  // Subscribe to workspace updates
  if (props.workspaceId) {
    subscribe(props.workspaceId, 0, (data: any) => {
      if (data.event === 'network_map_update') {
        handleNetworkMapUpdate(data.data);
      }
    });
    isLive.value = true;
  }
});

const handleKeydown = (e: KeyboardEvent) => {
  // Ignore if user is typing in an input
  if (e.target instanceof HTMLInputElement || e.target instanceof HTMLTextAreaElement) return;
  
  if (e.key === '/' && !e.ctrlKey && !e.metaKey) {
    e.preventDefault();
    searchInputRef.value?.focus();
    return;
  }
  switch (e.key.toLowerCase()) {
    case 'r':
      if (!e.ctrlKey && !e.metaKey) {
        refreshData();
      }
      break;
    case 'escape':
      closePanel();
      visualization?.clearHighlight();
      break;
    case '+':
    case '=':
      zoomIn();
      break;
    case '-':
      zoomOut();
      break;
    case 'f':
      if (e.shiftKey) {
        toggleFullscreen();
      } else {
        fitToScreen();
      }
      break;
  }
};

onUnmounted(() => {
  themeUnsubscribe?.();
  window.removeEventListener('resize', handleResize);
  window.removeEventListener('keydown', handleKeydown);
  if (resizeTimeout) clearTimeout(resizeTimeout);
  if (updateTimer) clearTimeout(updateTimer);
  visualization?.destroy();
});

// flush: 'post' so the container exists before rendering; one render per
// change (previously each update rendered twice: once explicitly and once
// from a deep watcher).
watch([colorMode, mapData], renderMap, { flush: 'post' });

watch(connected, (val) => {
  isLive.value = val;
});

// Clear highlight when node is deselected
watch(selectedNode, (node) => {
  if (!node && visualization) {
    visualization.clearHighlight();
  }
});

// Refresh data when workspaceId changes (tab switch scenario)
watch(() => props.workspaceId, (newId, oldId) => {
  if (newId && newId !== oldId) {
    fetchMapData();
  }
}, { immediate: false });

// Helper functions for route display
const formatPathId = (pathId: string): string => {
  // Format: "agentId:target" -> "Agent Name → Target Name"
  const parts = pathId.split(':');
  if (parts.length >= 2) {
    const agentId = parseInt(parts[0]);
    const target = parts.slice(1).join(':'); // Handle IPv6 or "agent:X"
    const agentName = getAgentName(agentId);
    // Resolve target - if it's "agent:X", convert to agent name
    const targetLabel = getDestinationLabel(target);
    return `${agentName} → ${targetLabel}`;
  }
  return pathId;
};

const getAgentName = (agentId: number): string => {
  // Try to find agent name in map data
  const agentNode = mapData.value?.nodes.find(
    n => n.type === 'agent' && n.id === `agent:${agentId}`
  );
  return agentNode?.label || `Agent ${agentId}`;
};

// Get display label for destination target (resolves agent:ID to agent name)
const getDestinationLabel = (target: string): string => {
  if (target.startsWith('agent:')) {
    const agentId = parseInt(target.substring(6), 10);
    return getAgentName(agentId);
  }
  return target;
};

// Tooltip text for probe-type pills in the destinations table. The pill
// lights up based on either data presence OR AGENT-probe expansion, so
// the hover text explains that to the user.
const probeTypeTitle = (pt: string): string => {
  switch (pt) {
    case 'MTR':
      return 'MTR enabled (traceroute + packet loss)';
    case 'PING':
      return 'PING enabled (ICMP latency — may be blocked upstream)';
    case 'TRAFFICSIM':
      return 'TrafficSim enabled (continuous packet stream)';
    default:
      return `${pt} enabled`;
  }
};

// Aggregate and deduplicate routes for display
const aggregatedRoutes = computed(() => {
  if (!selectedNode.value?.path_ids) return [];
  
  // Count occurrences of each formatted path
  const routeCounts = new Map<string, number>();
  for (const pathId of selectedNode.value.path_ids) {
    const formatted = formatPathId(pathId);
    routeCounts.set(formatted, (routeCounts.get(formatted) || 0) + 1);
  }
  
  // Convert to array and sort by count (descending)
  return Array.from(routeCounts.entries())
    .map(([route, count]) => ({ route, count }))
    .sort((a, b) => b.count - a.count)
    .slice(0, 8); // Show top 8 unique routes
});

// Get displayed endpoints for a destination (first 3)
const getDisplayedEndpoints = (dest: DestinationSummary): EndpointInfo[] => {
  if (!dest.endpoints?.length) {
    return [];
  }
  return dest.endpoints.slice(0, 3);
};

// Check if destination target is an agent
const isAgentTarget = (target: string): boolean => {
  return target.startsWith('agent:');
};

// Filtered destinations based on search and status
const filteredDestinations = computed(() => {
  if (!mapData.value?.destinations) return [];
  
  let results = mapData.value.destinations;
  
  // Filter by status if not 'all'
  if (statusFilter.value !== 'all') {
    results = results.filter(dest => dest.status === statusFilter.value);
  }
  
  // Filter by search term
  if (destinationSearch.value.trim()) {
    const search = destinationSearch.value.toLowerCase().trim();
    results = results.filter(dest => {
      const targetMatch = dest.target.toLowerCase().includes(search);
      const hostnameMatch = dest.hostname?.toLowerCase().includes(search);
      return targetMatch || hostnameMatch;
    });
  }
  
  return results;
});

// Graph statistics
const graphStats = computed(() => {
  if (!mapData.value) return null;
  const nodes = mapData.value.nodes;
  const edges = mapData.value.edges;
  
  const agentCount = nodes.filter(n => n.type === 'agent').length;
  const hopCount = nodes.filter(n => n.type === 'hop').length;
  const destCount = nodes.filter(n => n.type === 'destination').length;
  
  const avgLatency = nodes.length > 0 
    ? nodes.reduce((sum, n) => sum + (n.avg_latency || 0), 0) / nodes.length 
    : 0;
  
  return {
    agentCount,
    hopCount,
    destCount,
    nodeCount: nodes.length,
    edgeCount: edges.length,
    avgLatency
  };
});

// Expose refresh method for parent components
defineExpose({
  refresh: fetchMapData
});

// ---- Map colour scales -----------------------------------------------------
// Five-step grades shared by nodes, links and the HTML legend. Thresholds
// are for round-trip latency (ms) and packet loss (%); loss bands are tight
// because a few percent loss is already audible on voice.
const GRADE_COLORS = ['#22c55e', '#84cc16', '#eab308', '#f97316', '#ef4444'];
const LATENCY_STEPS = [30, 80, 150, 250];
const LOSS_STEPS = [0.5, 2, 5, 10];
const STATUS_FALLBACK: Record<string, string> = {
  healthy: '#22c55e', degraded: '#f59e0b', critical: '#ef4444', unknown: '#94a3b8',
};
/** Token colours used by the D3 renderer; read at render time so they follow the theme. */
const unknownColor = () => cssVar('--nw-status-unknown', '#94a3b8');

function gradeIndex(value: number | undefined, steps: number[]): number {
  const v = value || 0;
  const i = steps.findIndex(s => v < s);
  return i === -1 ? steps.length : i;
}
function latencyColor(ms: number | undefined) { return GRADE_COLORS[gradeIndex(ms, LATENCY_STEPS)]!; }
function lossColor(pct: number | undefined) { return GRADE_COLORS[gradeIndex(pct, LOSS_STEPS)]!; }
/** Theme status tokens (same colours as the matrix / globe), with fallbacks. */
function statusColor(status: string | undefined): string {
  const key = status && status in STATUS_FALLBACK ? status : 'unknown';
  return themeStatusColor(key as LinkStatus) || STATUS_FALLBACK[key]!;
}

function fmtBand(lo: number | null, hi: number | null, unit: string) {
  if (lo === null) return `< ${hi}${unit}`;
  if (hi === null) return `≥ ${lo}${unit}`;
  return `${lo}–${hi}${unit}`;
}
/** Legend rows for the current colour mode (rendered as HTML by the component). */
function legendFor(mode: 'combined' | 'latency' | 'packetLoss'): { color: string; label: string }[] {
  if (mode === 'combined') {
    return [
      { color: statusColor('healthy'), label: 'Healthy' },
      { color: statusColor('degraded'), label: 'Degraded' },
      { color: statusColor('critical'), label: 'Critical' },
      { color: statusColor('unknown'), label: 'No data' },
    ];
  }
  const steps = mode === 'latency' ? LATENCY_STEPS : LOSS_STEPS;
  const unit = mode === 'latency' ? 'ms' : '%';
  return GRADE_COLORS.map((color, i) => ({
    color,
    label: fmtBand(i === 0 ? null : steps[i - 1]!, i === steps.length ? null : steps[i]!, unit),
  }));
}

function truncate(text: string, max: number) {
  return text.length > max ? text.slice(0, max - 1) + '…' : text;
}
function escapeHtml(text: string) {
  return String(text).replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]!));
}

interface MapSnapshot {
  positions: Map<string, { x: number; y: number }>;
  transform: d3.ZoomTransform;
}

// D3 Visualization Class
class WorkspaceNetworkVisualization {
  private container: HTMLElement;
  private svg!: d3.Selection<SVGSVGElement, unknown, null, undefined>;
  private g!: d3.Selection<SVGGElement, unknown, null, undefined>;
  private simulation!: d3.Simulation<D3Node, D3Link>;
  private zoom!: d3.ZoomBehavior<SVGSVGElement, unknown>;
  private tooltip!: d3.Selection<HTMLDivElement, unknown, null, undefined>;
  private nodes: D3Node[] = [];
  private links: D3Link[] = [];
  private width: number;
  private height: number;
  private nodeRadius = 14;
  private margin = { top: 30, right: 20, bottom: 50, left: 20 };
  private onNodeClick?: (node: NetworkMapNode) => void;
  private signature = '';
  private linkSelection?: d3.Selection<SVGLineElement, D3Link, SVGGElement, unknown>;
  private nodeSelection?: d3.Selection<SVGGElement, D3Node, SVGGElement, unknown>;
  /** Nodes/edges on the highlighted paths; null = nothing highlighted */
  private highlight: { nodes: Set<string>; edges: Set<string> } | null = null;
  /** When set, only paths touching a degraded/critical node are shown */
  private issuesOnly = false;
  private zoomedIn = false;

  constructor(
    container: HTMLElement,
    data: NetworkMapData,
    private colorMode: 'combined' | 'latency' | 'packetLoss',
    private layoutMode: 'force' | 'hierarchical' | 'concentric',
    onNodeClick?: (node: NetworkMapNode) => void,
    snapshot?: MapSnapshot
  ) {
    this.container = container;
    this.onNodeClick = onNodeClick;
    // Use full container width (no cap) for responsiveness
    this.width = container.clientWidth - this.margin.left - this.margin.right;
    this.height = 550 - this.margin.top - this.margin.bottom;

    this.processData(data);
    this.signature = WorkspaceNetworkVisualization.renderSignature(data);
    // Start force-layout nodes where they were last time so a refresh
    // settles quickly instead of re-exploding from the centre.
    if (snapshot) {
      for (const n of this.nodes) {
        const pos = snapshot.positions.get(n.id);
        if (pos) { n.x = pos.x; n.y = pos.y; }
      }
    }
    this.initializeSVG();
    this.createVisualization();
    if (snapshot) {
      this.svg.call(this.zoom.transform as any, snapshot.transform);
      if (this.layoutMode === 'force' && snapshot.positions.size > 0) {
        this.simulation.alpha(0.15);
      }
    } else if (this.isFixedLayout) {
      // First render: frame the whole graph
      this.fitToScreen(0);
    } else {
      this.simulation.on('end.fit', () => {
        this.simulation.on('end.fit', null);
        this.fitToScreen();
      });
    }
  }

  /** Everything that affects what is drawn (not tooltip-only metrics). */
  static renderSignature(data: NetworkMapData): string {
    const nodes = data.nodes.map(n =>
      `${n.id}|${n.type}|${n.status}|${n.is_online}|${n.shared_agents?.length ?? 0}|${n.label ?? ''}|${n.hostname ?? ''}|${n.ip ?? ''}`
    );
    const edges = data.edges.map(e => `${e.source}>${e.target}`);
    return nodes.join(';') + '#' + edges.join(';');
  }

  /** False once the container element has been re-created by Vue. */
  isMountedIn(el: HTMLElement | null): boolean {
    return !!el && el === this.container && el.isConnected;
  }

  canUpdateInPlace(data: NetworkMapData): boolean {
    return WorkspaceNetworkVisualization.renderSignature(data) === this.signature;
  }

  /** Swap in fresh metrics (read by tooltips / panels) without re-rendering. */
  updateInPlace(data: NetworkMapData) {
    const byId = new Map(data.nodes.map(n => [n.id, n]));
    for (const n of this.nodes) {
      const next = byId.get(n.id);
      if (!next) continue;
      const { x, y, vx, vy, fx, fy } = n;
      Object.assign(n, next, { x, y, vx, vy, fx, fy });
    }
    const edgeKey = (s: unknown, t: unknown) =>
      `${typeof s === 'string' ? s : (s as D3Node).id}>${typeof t === 'string' ? t : (t as D3Node).id}`;
    const edgeByKey = new Map(data.edges.map(e => [edgeKey(e.source, e.target), e]));
    for (const l of this.links) {
      const next = edgeByKey.get(edgeKey(l.source, l.target));
      if (!next) continue;
      const { source, target } = l;
      Object.assign(l, next, { source, target });
    }
  }

  /** Current node positions and zoom transform, for carrying across rebuilds. */
  snapshot(): MapSnapshot {
    const positions = new Map<string, { x: number; y: number }>();
    for (const n of this.nodes) {
      if (n.x !== undefined && n.y !== undefined) positions.set(n.id, { x: n.x, y: n.y });
    }
    const svgNode = this.svg?.node();
    return { positions, transform: svgNode ? d3.zoomTransform(svgNode) : d3.zoomIdentity };
  }

  private processData(data: NetworkMapData) {
    // Convert to D3-compatible nodes
    this.nodes = data.nodes.map(n => ({
      ...n,
      id: n.id,
      x: undefined,
      y: undefined,
      fx: undefined,
      fy: undefined,
    }));

    // Convert links with source/target references
    this.links = data.edges.map(e => ({
      ...e,
      source: e.source,
      target: e.target,
    }));
  }

  private initializeSVG() {
    d3.select(this.container).selectAll('*').remove();

    const totalWidth = this.width + this.margin.left + this.margin.right;
    const totalHeight = this.height + this.margin.top + this.margin.bottom;
    
    this.svg = d3.select(this.container)
      .append('svg')
      .attr('width', '100%')  // Responsive width
      .attr('height', totalHeight)
      .attr('viewBox', `0 0 ${totalWidth} ${totalHeight}`)
      .attr('preserveAspectRatio', 'xMidYMid meet');

    // Add defs for gradients
    const defs = this.svg.append('defs');
    
    // Agent gradient
    const agentGrad = defs.append('linearGradient')
      .attr('id', 'agent-gradient')
      .attr('x1', '0%').attr('y1', '0%')
      .attr('x2', '0%').attr('y2', '100%');
    agentGrad.append('stop').attr('offset', '0%').attr('stop-color', 'var(--bs-primary)');
    agentGrad.append('stop').attr('offset', '100%').attr('stop-color', 'color-mix(in srgb, var(--bs-primary) 70%, black)');

    this.g = this.svg.append('g')
      .attr('transform', `translate(${this.margin.left},${this.margin.top})`);

    // Tooltip
    this.tooltip = d3.select(this.container)
      .append('div')
      .attr('class', 'network-tooltip')
      .style('position', 'absolute')
      .style('visibility', 'hidden')
      .style('background', 'var(--bs-body-bg)')
      .style('color', 'var(--bs-body-color)')
      .style('padding', '12px')
      .style('border-radius', '8px')
      .style('font-size', '13px')
      .style('pointer-events', 'none')
      .style('z-index', '1000')
      .style('box-shadow', '0 4px 12px rgba(var(--bs-dark-rgb), 0.15)');

    // Zoom
    this.zoom = d3.zoom<SVGSVGElement, unknown>()
      .scaleExtent([0.3, 4])
      .on('zoom', (event) => {
        this.g.attr('transform', event.transform);
        // Semantic zoom: hop labels appear once there's room for them
        const zoomedIn = event.transform.k >= 1.6;
        if (zoomedIn !== this.zoomedIn) {
          this.zoomedIn = zoomedIn;
          this.reapplyEmphasis();
        }
      });

    this.svg.call(this.zoom);
  }

  private createVisualization() {
    this.simulation = d3.forceSimulation<D3Node>(this.nodes)
      .force('link', d3.forceLink<D3Node, D3Link>(this.links)
        .id(d => d.id)
        .distance(50))
      .force('charge', d3.forceManyBody().strength(-120))
      .force('collision', d3.forceCollide(this.nodeRadius + 4))
      .force('center', d3.forceCenter(this.width / 2, this.height / 2))
      .stop();

    if (this.layoutMode === 'hierarchical') {
      this.applyHierarchicalLayout();
    } else if (this.layoutMode === 'concentric') {
      this.applyConcentricLayout();
    }

    // Links: colour follows the selected metric, width the number of paths
    this.linkSelection = this.g.append('g')
      .attr('class', 'links')
      .selectAll<SVGLineElement, D3Link>('line')
      .data(this.links)
      .enter()
      .append('line')
      .attr('stroke-linecap', 'round');
    this.styleLinks();

    // Nodes
    const nodeSelection = this.g.append('g')
      .attr('class', 'nodes')
      .selectAll<SVGGElement, D3Node>('g')
      .data(this.nodes)
      .enter()
      .append('g')
      .attr('class', 'node')
      .attr('tabindex', 0)
      .attr('role', 'button')
      .attr('aria-label', d => `${d.type} ${d.hostname || d.label || d.ip || ''}`.trim())
      .call(this.createDragBehavior());
    this.nodeSelection = nodeSelection;

    // Shapes by node type. Every node gets a .shape element so recolouring
    // (colour mode) can update it in place.
    nodeSelection.each((d, i, nodes) => {
      const nodeEl = nodes[i];
      if (!nodeEl) return;
      const node = d3.select(nodeEl);

      if (d.type === 'agent') {
        node.append('circle')
          .attr('class', 'shape')
          .attr('r', 10)
          .attr('stroke-width', 2);
        node.append('text')
          .attr('class', 'agent-label map-label')
          .attr('dy', 24)
          .attr('text-anchor', 'middle')
          .style('font-size', '10px')
          .style('font-weight', '600')
          .style('pointer-events', 'none')
          .text(d.label || 'Agent');
        if (d.ip) {
          node.append('text')
            .attr('class', 'agent-ip map-label map-label-muted')
            .attr('dy', 36)
            .attr('text-anchor', 'middle')
            .style('font-size', '8px')
            .style('pointer-events', 'none')
            .text(d.ip.length > 15 ? d.ip.slice(0, 15) + '…' : d.ip);
        }
      } else if (d.type === 'destination') {
        node.append('rect')
          .attr('class', 'shape')
          .attr('width', 14)
          .attr('height', 14)
          .attr('x', -7)
          .attr('y', -7)
          .attr('rx', 2)
          .attr('stroke-width', 2);
        node.append('text')
          .attr('class', 'map-label')
          .attr('x', 14)
          .attr('dy', 4)
          .attr('text-anchor', 'start')
          .style('font-size', '11px')
          .style('pointer-events', 'none')
          .text(truncate(d.hostname || d.label || d.ip || '', 28));
        if (d.ip && d.hostname && d.hostname !== d.ip) {
          node.append('text')
            .attr('class', 'map-label map-label-muted')
            .attr('x', 14)
            .attr('dy', 16)
            .attr('text-anchor', 'start')
            .style('font-size', '9px')
            .style('pointer-events', 'none')
            .text(d.ip);
        }
      } else {
        const isShared = (d.shared_agents?.length || 0) > 1;
        node.append('circle')
          .attr('class', 'shape')
          .attr('r', isShared ? 7 : 5)
          .attr('stroke-width', isShared ? 2 : 1);
        // Hop label: hidden until zoomed in (or the hop is highlighted)
        // Alternate above/below by hop number so neighbouring labels in a
        // chain don't run into each other
        node.append('text')
          .attr('class', 'hop-label map-label map-label-muted')
          .attr('dy', (d.hop_number || 0) % 2 ? -10 : 18)
          .attr('text-anchor', 'middle')
          .style('font-size', '9px')
          .style('pointer-events', 'none')
          .style('display', 'none')
          .text(truncate(d.hostname || d.ip || (d.hop_number ? `hop ${d.hop_number}` : '?'), 20));
      }
    });
    this.styleNodes();

    // Interactions
    nodeSelection
      .style('cursor', 'pointer')
      .on('mouseenter', (event, d) => this.showTooltip(event, d))
      .on('mousemove', (event) => this.moveTooltip(event))
      .on('mouseleave', () => this.hideTooltip())
      .on('click', (event, d) => {
        event.stopPropagation();
        if (this.onNodeClick) this.onNodeClick(d as NetworkMapNode);
      })
      .on('keydown', (event: KeyboardEvent, d) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault();
          event.stopPropagation();
          if (this.onNodeClick) this.onNodeClick(d as NetworkMapNode);
        }
      })
      .on('dblclick', (event, d) => {
        event.stopPropagation();
        this.centerOnNode(d);
      });

    // Click on background to deselect
    this.svg.on('click', () => {
      this.onNodeClick?.(null as any);
    });

    // Force layout is the only one that needs the simulation; the
    // hierarchical and concentric layouts pin every node, so running the
    // simulation there just rewrote every element ~300 times for nothing.
    this.simulation.on('tick', () => this.renderPositions());
    if (this.layoutMode === 'force') {
      this.simulation.alpha(1).restart();
    } else {
      this.renderPositions();
    }
  }

  /** Write current node/link positions to the DOM. */
  private renderPositions() {
    this.linkSelection
      ?.attr('x1', d => (d.source as D3Node).x ?? 0)
      .attr('y1', d => (d.source as D3Node).y ?? 0)
      .attr('x2', d => (d.target as D3Node).x ?? 0)
      .attr('y2', d => (d.target as D3Node).y ?? 0);
    this.nodeSelection?.attr('transform', d => `translate(${d.x ?? 0},${d.y ?? 0})`);
  }

  private get isFixedLayout() {
    return this.layoutMode !== 'force';
  }

  private baseLinkWidth(d: D3Link) {
    return Math.min(6, 1 + Math.sqrt(d.path_count || 1));
  }

  private styleLinks() {
    this.linkSelection
      ?.attr('stroke', d => this.getEdgeColor(d))
      .attr('stroke-opacity', 0.55)
      .attr('stroke-width', d => this.baseLinkWidth(d));
  }

  private styleNodes() {
    const accent = cssVar('--nw-accent', '#206bc4');
    const accentFg = cssVar('--nw-accent-fg', '#1a569d');
    const muted = cssVar('--nw-text-muted', '#64748b');
    this.nodeSelection?.select<SVGElement>('.shape')
      .attr('fill', d => this.getNodeColor(d))
      .attr('stroke', d => {
        if (d.type === 'agent') return d.is_online ? accentFg : muted;
        if (d.type === 'hop') return (d.shared_agents?.length || 0) > 1 ? accent : this.getNodeColor(d);
        return d3.color(this.getNodeColor(d))?.darker(0.6).formatHex() ?? muted;
      });
  }

  /** Re-read theme tokens after a light/dark switch, without rebuilding the graph. */
  public restyle() {
    this.styleNodes();
    this.styleLinks();
    this.reapplyEmphasis();
  }

  /** Recolour for a new colour mode without rebuilding. */
  public setColorMode(mode: 'combined' | 'latency' | 'packetLoss') {
    this.colorMode = mode;
    this.styleNodes();
    this.styleLinks();
    this.reapplyEmphasis();
  }

  private applyHierarchicalLayout() {
    const agentNodes = this.nodes.filter(n => n.type === 'agent');
    const hopNodes = this.nodes.filter(n => n.type === 'hop');
    const destNodes = this.nodes.filter(n => n.type === 'destination');

    // Build adjacency list for BFS depth calculation
    const adjacency = new Map<string, Set<string>>();
    this.links.forEach(link => {
      const sourceId = typeof link.source === 'string' ? link.source : (link.source as D3Node).id;
      const targetId = typeof link.target === 'string' ? link.target : (link.target as D3Node).id;
      if (!adjacency.has(sourceId)) adjacency.set(sourceId, new Set());
      if (!adjacency.has(targetId)) adjacency.set(targetId, new Set());
      adjacency.get(sourceId)!.add(targetId);
      adjacency.get(targetId)!.add(sourceId);
    });

    // BFS from agents to calculate depth (layer) for each node
    const nodeDepth = new Map<string, number>();
    const queue: { id: string; depth: number }[] = [];
    
    // Start BFS from all agents (layer 0)
    agentNodes.forEach(n => {
      nodeDepth.set(n.id, 0);
      queue.push({ id: n.id, depth: 0 });
    });

    while (queue.length > 0) {
      const { id, depth } = queue.shift()!;
      const neighbors = adjacency.get(id) || new Set();
      neighbors.forEach(neighborId => {
        if (!nodeDepth.has(neighborId)) {
          nodeDepth.set(neighborId, depth + 1);
          queue.push({ id: neighborId, depth: depth + 1 });
        }
      });
    }

    // Find max depth for scaling
    const maxDepth = Math.max(...Array.from(nodeDepth.values()), 1);
    const layerWidth = (this.width - 200) / (maxDepth + 1);

    // Group nodes by depth layer
    const nodesByLayer: Map<number, D3Node[]> = new Map();
    this.nodes.forEach(node => {
      let depth = nodeDepth.get(node.id) ?? 0;
      // Force destinations to rightmost layer
      if (node.type === 'destination') {
        depth = maxDepth;
      }
      if (!nodesByLayer.has(depth)) nodesByLayer.set(depth, []);
      nodesByLayer.get(depth)!.push(node);
    });

    // Order each layer by the average position of its neighbours in the
    // previous layer (one barycentre pass) to cut down on crossing lines.
    const orderIndex = new Map<string, number>();
    const depths = Array.from(nodesByLayer.keys()).sort((a, b) => a - b);
    for (const depth of depths) {
      const layer = nodesByLayer.get(depth)!;
      if (depth === depths[0]) {
        layer.sort((a, b) => (a.label || '').localeCompare(b.label || ''));
      } else {
        const bary = new Map<string, number>();
        for (const n of layer) {
          const ns = Array.from(adjacency.get(n.id) || []).map(id => orderIndex.get(id)).filter((v): v is number => v !== undefined);
          bary.set(n.id, ns.length ? ns.reduce((a, b) => a + b, 0) / ns.length : Number.MAX_SAFE_INTEGER);
        }
        layer.sort((a, b) => bary.get(a.id)! - bary.get(b.id)!);
      }
      layer.forEach((n, i) => orderIndex.set(n.id, i / Math.max(1, layer.length - 1)));
    }

    // Position all nodes with fixed positions (rigid layout). Layers with
    // many hops get at least MIN_ROW px per node and overflow vertically;
    // fit-to-screen / zoom handle the rest instead of stacking nodes.
    const MIN_ROW = 26;
    nodesByLayer.forEach((layerNodes, depth) => {
      const xPos = 50 + layerWidth * depth;
      const ySpacing = Math.max(MIN_ROW, this.height / (layerNodes.length + 1));
      const yOffset = (this.height - ySpacing * (layerNodes.length + 1)) / 2;
      
      layerNodes.forEach((node, i) => {
        node.fx = xPos;
        node.fy = yOffset + ySpacing * (i + 1);
        node.x = node.fx;
        node.y = node.fy;
      });
    });

    // Destinations get extra right margin for labels. x must follow fx:
    // fixed layouts render positions directly (no simulation tick).
    destNodes.forEach(node => {
      node.fx = this.width - 120;
      node.x = node.fx;
    });

    // Minimal simulation forces - nodes are fixed, just need links to render
    this.simulation
      .force('link', d3.forceLink<D3Node, D3Link>(this.links).id(d => d.id).distance(40).strength(0.1))
      .force('charge', null)  // Disable charge in rigid mode
      .force('collision', null);  // Disable collision in rigid mode
  }

  private applyConcentricLayout() {
    const centerX = this.width / 2;
    const centerY = this.height / 2;
    
    // Layout: agents on LEFT, destinations on RIGHT, hops in CENTER rings
    const sideMargin = 80;  // Space for agent/destination columns on sides
    const nodeSpacing = 45; // Vertical spacing between nodes in columns
    
    // Separate nodes by type
    const agentNodes = this.nodes.filter(n => n.type === 'agent');
    const destNodes = this.nodes.filter(n => n.type === 'destination');
    const hopNodes = this.nodes.filter(n => n.type === 'hop');
    
    // Position agents in a column on the LEFT
    agentNodes.sort((a, b) => (b.path_count || 0) - (a.path_count || 0));
    const agentColumnHeight = (agentNodes.length - 1) * nodeSpacing;
    const agentStartY = centerY - agentColumnHeight / 2;
    agentNodes.forEach((node, i) => {
      node.fx = sideMargin;
      node.fy = agentStartY + i * nodeSpacing;
      node.x = node.fx;
      node.y = node.fy;
    });
    
    // Position destinations in a column on the RIGHT
    destNodes.sort((a, b) => (b.path_count || 0) - (a.path_count || 0));
    const destColumnHeight = (destNodes.length - 1) * nodeSpacing;
    const destStartY = centerY - destColumnHeight / 2;
    destNodes.forEach((node, i) => {
      node.fx = this.width - sideMargin;
      node.fy = destStartY + i * nodeSpacing;
      node.x = node.fx;
      node.y = node.fy;
    });
    
    // Center area for hop rings
    const circleRadius = Math.min((this.width - sideMargin * 2 - 60) / 2, this.height / 2 - 40);
    
    // Position hops in concentric rings in the center
    if (hopNodes.length > 0) {
      // Build adjacency for BFS depth from agents
      const adjacency = new Map<string, Set<string>>();
      this.links.forEach(link => {
        const sourceId = typeof link.source === 'string' ? link.source : (link.source as D3Node).id;
        const targetId = typeof link.target === 'string' ? link.target : (link.target as D3Node).id;
        if (!adjacency.has(sourceId)) adjacency.set(sourceId, new Set());
        if (!adjacency.has(targetId)) adjacency.set(targetId, new Set());
        adjacency.get(sourceId)!.add(targetId);
        adjacency.get(targetId)!.add(sourceId);
      });

      // BFS from agents
      const nodeDepth = new Map<string, number>();
      const queue: { id: string; depth: number }[] = [];
      agentNodes.forEach(n => {
        nodeDepth.set(n.id, 0);
        queue.push({ id: n.id, depth: 0 });
      });
      while (queue.length > 0) {
        const { id, depth } = queue.shift()!;
        const neighbors = adjacency.get(id) || new Set();
        neighbors.forEach(neighborId => {
          if (!nodeDepth.has(neighborId)) {
            nodeDepth.set(neighborId, depth + 1);
            queue.push({ id: neighborId, depth: depth + 1 });
          }
        });
      }

      // Group hops by depth
      const hopsByDepth = new Map<number, D3Node[]>();
      hopNodes.forEach(node => {
        const depth = nodeDepth.get(node.id) ?? 1;
        if (!hopsByDepth.has(depth)) hopsByDepth.set(depth, []);
        hopsByDepth.get(depth)!.push(node);
      });
      
      // Sort depths: closest to agents on outer ring, furthest in center
      const hopDepths = Array.from(hopsByDepth.keys()).sort((a, b) => a - b);
      const ringCount = hopDepths.length || 1;
      const ringSpacing = Math.min(circleRadius / (ringCount + 0.5), 40);
      
      // Position hops on rings - closest (low depth) at OUTER, furthest at center
      hopDepths.forEach((depth, depthIndex) => {
        const layerHops = hopsByDepth.get(depth) || [];
        layerHops.sort((a, b) => (b.path_count || 0) - (a.path_count || 0));
        
        // Outer rings for closest hops (low depth), inner for furthest
        const radius = circleRadius - (ringSpacing * depthIndex);
        const angleStep = (2 * Math.PI) / Math.max(layerHops.length, 1);
        
        layerHops.forEach((node, i) => {
          const angle = angleStep * i - Math.PI / 2; // Start from top
          node.fx = centerX + radius * Math.cos(angle);
          node.fy = centerY + radius * Math.sin(angle);
          node.x = node.fx;
          node.y = node.fy;
        });
      });
    }

    // Update simulation forces
    this.simulation
      .force('link', d3.forceLink<D3Node, D3Link>(this.links).id(d => d.id).distance(50).strength(0.05))
      .force('charge', null)
      .force('collision', null);
  }

  private createDragBehavior() {
    return d3.drag<SVGGElement, D3Node>()
      .on('start', (event, d) => {
        if (!this.isFixedLayout && !event.active) this.simulation.alphaTarget(0.3).restart();
        d.fx = d.x;
        d.fy = d.y;
      })
      .on('drag', (event, d) => {
        d.fx = event.x;
        d.fy = event.y;
        if (this.isFixedLayout) {
          // Pinned layouts: move the node directly, no simulation needed
          d.x = event.x;
          d.y = event.y;
          this.renderPositions();
        }
      })
      .on('end', (event, d) => {
        if (!this.isFixedLayout && !event.active) this.simulation.alphaTarget(0);
        if (this.layoutMode === 'force') {
          d.fx = null;
          d.fy = null;
        }
      });
  }

  private getNodeLabel(node: D3Node): string {
    if (node.type === 'agent') {
      return node.is_online ? '●' : '○';
    }
    if (node.type === 'destination') {
      return '◎';
    }
    if (!node.ip) return '?';
    return `${node.hop_number || ''}`;
  }

  private getNodeColor(node: D3Node): string {
    if (node.type === 'agent') {
      return node.is_online ? cssVar('--nw-accent', '#206bc4') : unknownColor();
    }
    if (node.type === 'destination' && node.is_online === false) return unknownColor();
    // Combined uses the backend's health status; the metric modes grade the
    // node's own latency / loss so the selector actually changes the map.
    switch (this.colorMode) {
      case 'latency':
        return node.ip || node.type === 'destination' ? latencyColor(node.avg_latency) : unknownColor();
      case 'packetLoss':
        return node.ip || node.type === 'destination' ? lossColor(node.packet_loss) : unknownColor();
      default:
        return statusColor(node.status);
    }
  }

  private getEdgeColor(edge: D3Link): string {
    switch (this.colorMode) {
      case 'latency':
        return latencyColor(edge.avg_latency);
      case 'packetLoss':
        return lossColor(edge.packet_loss);
      default: {
        // Combined: the worse of the two grades
        const li = gradeIndex(edge.avg_latency, LATENCY_STEPS);
        const pi = gradeIndex(edge.packet_loss, LOSS_STEPS);
        return GRADE_COLORS[Math.max(li, pi)]!;
      }
    }
  }

  private showTooltip(event: MouseEvent, d: D3Node) {
    const typeLabels: Record<string, string> = {
      agent: '📡 Agent',
      hop: '🔗 Network Hop',
      destination: '🎯 Destination',
    };

    // Hostnames come from reverse DNS, which a remote network controls:
    // escape everything interpolated into the tooltip HTML.
    const html = `
      <strong>${typeLabels[d.type || 'hop']}</strong><br/>
      ${d.label ? `<span style="color:var(--bs-secondary-color)">Label:</span> ${escapeHtml(d.label)}<br/>` : ''}
      ${d.ip ? `<span style="color:var(--bs-secondary-color)">IP:</span> ${escapeHtml(d.ip)}<br/>` : ''}
      ${d.hostname ? `<span style="color:var(--bs-secondary-color)">Host:</span> ${escapeHtml(d.hostname)}<br/>` : ''}
      ${d.status ? `<span style="color:var(--bs-secondary-color)">Status:</span> ${escapeHtml(d.status)}<br/>` : ''}
      ${d.hop_number ? `<span style="color:var(--bs-secondary-color)">Hop:</span> #${d.hop_number}<br/>` : ''}
      <span style="color:var(--bs-secondary-color)">Latency:</span> ${(d.avg_latency || 0).toFixed(2)} ms<br/>
      <span style="color:var(--bs-secondary-color)">Packet Loss:</span> ${(d.packet_loss || 0).toFixed(1)}%<br/>
      ${d.path_count ? `<span style="color:var(--bs-secondary-color)">Paths:</span> ${d.path_count}` : ''}
    `;

    this.tooltip.html(html).style('visibility', 'visible');
    this.moveTooltip(event);
  }

  private moveTooltip(event: MouseEvent) {
    const rect = this.container.getBoundingClientRect();
    this.tooltip
      .style('left', `${event.clientX - rect.left + 15}px`)
      .style('top', `${event.clientY - rect.top - 10}px`);
  }

  private hideTooltip() {
    this.tooltip.style('visibility', 'hidden');
  }

  public setLayout(mode: 'force' | 'hierarchical' | 'concentric') {
    this.layoutMode = mode;
    if (mode === 'force') {
      this.nodes.forEach(node => {
        node.fx = null;
        node.fy = null;
      });
      this.simulation
        .force('link', d3.forceLink<D3Node, D3Link>(this.links).id(d => d.id).distance(50))
        .force('charge', d3.forceManyBody().strength(-120))
        .force('collision', d3.forceCollide(this.nodeRadius + 4))
        .force('center', d3.forceCenter(this.width / 2, this.height / 2));
      this.simulation.on('end.fit', () => {
        this.simulation.on('end.fit', null);
        this.fitToScreen();
      });
      this.simulation.alpha(1).restart();
      return;
    }
    this.simulation.stop();
    if (mode === 'hierarchical') this.applyHierarchicalLayout();
    else this.applyConcentricLayout();
    // Animate nodes to their new pinned positions
    this.linkSelection?.transition().duration(450)
      .attr('x1', d => (d.source as D3Node).x ?? 0)
      .attr('y1', d => (d.source as D3Node).y ?? 0)
      .attr('x2', d => (d.target as D3Node).x ?? 0)
      .attr('y2', d => (d.target as D3Node).y ?? 0);
    this.nodeSelection?.transition().duration(450)
      .attr('transform', d => `translate(${d.x ?? 0},${d.y ?? 0})`);
    this.fitToScreen();
  }

  public resetZoom() {
    this.svg.transition()
      .duration(750)
      .call(this.zoom.transform, d3.zoomIdentity);
  }

  public zoomIn() {
    this.svg.transition()
      .duration(300)
      .call(this.zoom.scaleBy, 1.3);
  }

  public zoomOut() {
    this.svg.transition()
      .duration(300)
      .call(this.zoom.scaleBy, 0.7);
  }

  public fitToScreen(duration = 750) {
    if (this.nodes.length === 0) return;

    // Frame what is actually drawn (labels included), not just node
    // centres — centre-based bounds clipped agent and destination labels.
    const padding = 24;
    let minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
    const content = this.g.select<SVGGElement>('.nodes').node();
    const linksEl = this.g.select<SVGGElement>('.links').node();
    try {
      for (const el of [content, linksEl]) {
        if (!el) continue;
        const bb = el.getBBox();
        if (!bb.width && !bb.height) continue;
        minX = Math.min(minX, bb.x); maxX = Math.max(maxX, bb.x + bb.width);
        minY = Math.min(minY, bb.y); maxY = Math.max(maxY, bb.y + bb.height);
      }
    } catch {
      // getBBox throws when not rendered (e.g. hidden tab); fall back below
    }
    if (!isFinite(minX)) {
      const placed = this.nodes.filter(n => n.x !== undefined && n.y !== undefined);
      if (placed.length === 0) return;
      for (const n of placed) {
        minX = Math.min(minX, n.x!); maxX = Math.max(maxX, n.x!);
        minY = Math.min(minY, n.y!); maxY = Math.max(maxY, n.y!);
      }
    }

    const graphWidth = maxX - minX + padding * 2;
    const graphHeight = maxY - minY + padding * 2;
    const viewWidth = this.width + this.margin.left + this.margin.right;
    const viewHeight = this.height + this.margin.top + this.margin.bottom;

    // Keep clear of the search/filter overlay along the top edge
    const topInset = 48;
    const usableHeight = viewHeight - topInset;
    const scale = Math.min(viewWidth / graphWidth, usableHeight / graphHeight, 2);
    // The zoom transform applies to this.g, whose own content coordinates
    // are what getBBox reports.
    const centerX = (minX + maxX) / 2;
    const centerY = (minY + maxY) / 2;
    const tx = viewWidth / 2 - scale * centerX;
    const ty = topInset + usableHeight / 2 - scale * centerY;

    const t = d3.zoomIdentity.translate(tx, ty).scale(scale);
    if (duration > 0) {
      this.svg.transition().duration(duration).call(this.zoom.transform, t);
    } else {
      this.svg.call(this.zoom.transform as any, t);
    }
  }

  public centerOnNode(node: D3Node) {
    if (node.x === undefined || node.y === undefined) return;
    
    const viewWidth = this.width + this.margin.left + this.margin.right;
    const viewHeight = this.height + this.margin.top + this.margin.bottom;
    
    // Keep the user's zoom if they're already zoomed in further
    const scale = Math.max(1.5, d3.zoomTransform(this.svg.node()!).k);
    const tx = viewWidth / 2 - node.x * scale;
    const ty = viewHeight / 2 - node.y * scale;

    this.svg.transition()
      .duration(500)
      .call(
        this.zoom.transform,
        d3.zoomIdentity.translate(tx, ty).scale(scale)
      );
  }

  public exportSVG() {
    const svgData = new XMLSerializer().serializeToString(this.svg.node()!);
    const svgBlob = new Blob([svgData], { type: 'image/svg+xml;charset=utf-8' });
    const url = URL.createObjectURL(svgBlob);
    
    const link = document.createElement('a');
    link.href = url;
    link.download = `network-map-${Date.now()}.svg`;
    document.body.appendChild(link);
    link.click();
    document.body.removeChild(link);
    URL.revokeObjectURL(url);
  }

  public exportPNG() {
    const svgNode = this.svg.node()!;
    const svgData = new XMLSerializer().serializeToString(svgNode);
    const canvas = document.createElement('canvas');
    const ctx = canvas.getContext('2d')!;
    
    const svgWidth = this.width + this.margin.left + this.margin.right;
    const svgHeight = this.height + this.margin.top + this.margin.bottom + 40; // Extra for legend
    
    canvas.width = svgWidth * 2; // 2x for retina
    canvas.height = svgHeight * 2;
    ctx.scale(2, 2);
    
    const img = new Image();
    const svgBlob = new Blob([svgData], { type: 'image/svg+xml;charset=utf-8' });
    const url = URL.createObjectURL(svgBlob);
    
    img.onload = () => {
      ctx.fillStyle = cssVar('--nw-bg', '#f1f5f9');
      ctx.fillRect(0, 0, canvas.width, canvas.height);
      ctx.drawImage(img, 0, 0);
      URL.revokeObjectURL(url);
      
      canvas.toBlob(blob => {
        if (!blob) return;
        const pngUrl = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = pngUrl;
        link.download = `network-map-${Date.now()}.png`;
        document.body.appendChild(link);
        link.click();
        document.body.removeChild(link);
        URL.revokeObjectURL(pngUrl);
      }, 'image/png');
    };
    
    img.src = url;
  }

  public destroy() {
    this.simulation.stop();
    d3.select(this.container).selectAll('*').remove();
  }

  public resize(newWidth: number) {
    const adjustedWidth = newWidth - this.margin.left - this.margin.right;
    if (Math.abs(adjustedWidth - this.width) < 50) return; // Skip small changes
    
    this.width = adjustedWidth;
    const totalWidth = this.width + this.margin.left + this.margin.right;
    const totalHeight = this.height + this.margin.top + this.margin.bottom;
    
    // Update SVG viewBox
    this.svg
      .attr('viewBox', `0 0 ${totalWidth} ${totalHeight}`);
    
    // Update simulation center force
    this.simulation.force('center', d3.forceCenter(this.width / 2, this.height / 2));
    
    // Re-apply layout if hierarchical or concentric
    if (this.layoutMode === 'hierarchical') {
      this.applyHierarchicalLayout();
      this.renderPositions();
    } else if (this.layoutMode === 'concentric') {
      this.applyConcentricLayout();
      this.renderPositions();
    } else {
      this.simulation.alpha(0.3).restart();
    }
  }

  public highlightPath(targetId: string) {
    // Find the clicked node and get its path_ids
    const clickedNode = this.nodes.find(n => n.id === targetId);
    const relevantPathIds = new Set<string>(clickedNode?.path_ids || []);
    
    // Build set of agent node IDs for checking if target is an agent
    const agentNodeIds = new Set<string>();
    const agentIPs = new Set<string>();
    this.nodes.filter(n => n.type === 'agent').forEach(n => {
      agentNodeIds.add(n.id);
      if (n.ip) agentIPs.add(n.ip);
    });
    
    // Special handling for AGENT nodes - ONLY show agent-to-agent paths
    // path_id format is "sourceAgentId:target" (e.g., "1:google.com", "3:agent:1")
    if (clickedNode?.type === 'agent' && clickedNode.agent_id) {
      const agentId = clickedNode.agent_id;
      this.links.forEach(link => {
        (link.path_ids || []).forEach(pathId => {
          const [sourceAgentStr, ...targetParts] = pathId.split(':');
          const sourceAgentId = parseInt(sourceAgentStr, 10);
          const pathTarget = targetParts.join(':'); // rejoin in case target has ':' like "agent:3"
          
          // Check if this path's target is an agent (agent-to-agent only)
          const targetIsAgent = pathTarget.startsWith('agent:') || agentIPs.has(pathTarget);
          
          if (targetIsAgent) {
            // Include paths ORIGINATING from this agent to another agent
            if (sourceAgentId === agentId) {
              relevantPathIds.add(pathId);
            }
            // Include paths TARGETING this agent (reverse direction)
            if (pathTarget === targetId || pathTarget === `agent:${agentId}`) {
              relevantPathIds.add(pathId);
            }
          }
        });
      });
    }
    // For destination nodes - include ALL paths to this destination from any agent
    else if (clickedNode?.type === 'destination') {
      this.links.forEach(link => {
        (link.path_ids || []).forEach(pathId => {
          const [, ...targetParts] = pathId.split(':');
          const pathTarget = targetParts.join(':');
          // Match by ID, label, hostname, or IP
          if (pathTarget === targetId || 
              pathTarget === clickedNode.label ||
              pathTarget === clickedNode.hostname ||
              pathTarget === clickedNode.ip) {
            relevantPathIds.add(pathId);
          }
        });
      });
    }
    
    // If no path_ids found, fall back to showing edges connected directly to this node
    if (relevantPathIds.size === 0) {
      // Fallback: show only edges directly connected to this node
      const connectedEdgeIds = new Set<string>();
      const connectedNodeIds = new Set<string>([targetId]);
      
      this.links.forEach(link => {
        const sourceId = typeof link.source === 'string' ? link.source : (link.source as D3Node).id;
        const targetLinkId = typeof link.target === 'string' ? link.target : (link.target as D3Node).id;
        
        if (sourceId === targetId || targetLinkId === targetId) {
          connectedEdgeIds.add(link.id);
          connectedNodeIds.add(sourceId);
          connectedNodeIds.add(targetLinkId);
        }
      });
      
      this.highlight = { nodes: connectedNodeIds, edges: connectedEdgeIds };
      this.reapplyEmphasis();
      return;
    }
    
    // Collect nodes and edges that belong to the relevant paths
    const connectedNodeIds = new Set<string>([targetId]);
    const connectedEdgeIds = new Set<string>();
    
    // Also add source agents from the relevant path_ids
    relevantPathIds.forEach(pathId => {
      const sourceAgentId = parseInt(pathId.split(':')[0], 10);
      if (!isNaN(sourceAgentId)) {
        connectedNodeIds.add(`agent:${sourceAgentId}`);
      }
    });
    
    this.links.forEach(link => {
      // Check if this edge has ANY path_id that's in our relevant set
      const hasMatchingPath = (link.path_ids || []).some(pid => relevantPathIds.has(pid));
      if (hasMatchingPath) {
        connectedEdgeIds.add(link.id);
        
        const sourceId = typeof link.source === 'string' ? link.source : (link.source as D3Node).id;
        const targetLinkId = typeof link.target === 'string' ? link.target : (link.target as D3Node).id;
        connectedNodeIds.add(sourceId);
        connectedNodeIds.add(targetLinkId);
      }
    });

    this.highlight = { nodes: connectedNodeIds, edges: connectedEdgeIds };
    this.reapplyEmphasis();
  }

  public clearHighlight() {
    this.highlight = null;
    this.reapplyEmphasis();
  }

  /**
   * Apply highlight, issues-only filter and semantic-zoom labels together,
   * so each feature doesn't undo the others' styling.
   */
  private reapplyEmphasis() {
    const hl = this.highlight;
    const visible = this.issuesOnly ? this.issueSubgraph() : null;
    this.nodeSelection
      ?.style('display', d => (visible && !visible.nodes.has(d.id) ? 'none' : null))
      .style('opacity', d => (hl && !hl.nodes.has(d.id) ? 0.15 : 1));
    this.nodeSelection?.select<SVGTextElement>('.hop-label')
      .style('display', d => (this.zoomedIn || (hl && hl.nodes.has(d.id)) ? null : 'none'));
    this.linkSelection
      ?.style('display', d => (visible && !visible.edges.has(d.id) ? 'none' : null))
      .attr('stroke-opacity', d => (hl ? (hl.edges.has(d.id) ? 0.95 : 0.08) : 0.55))
      .attr('stroke-width', d => (hl && hl.edges.has(d.id) ? this.baseLinkWidth(d) + 2 : this.baseLinkWidth(d)));
  }

  /** Nodes and edges on any path that passes through a degraded/critical node. */
  private issueSubgraph(): { nodes: Set<string>; edges: Set<string> } {
    const issuePaths = new Set<string>();
    const nodes = new Set<string>();
    for (const n of this.nodes) {
      if (n.status === 'degraded' || n.status === 'critical') {
        nodes.add(n.id);
        (n.path_ids || []).forEach(p => issuePaths.add(p));
      }
    }
    const edges = new Set<string>();
    for (const l of this.links) {
      if ((l.path_ids || []).some(p => issuePaths.has(p))) {
        edges.add(l.id);
        nodes.add(typeof l.source === 'string' ? l.source : (l.source as D3Node).id);
        nodes.add(typeof l.target === 'string' ? l.target : (l.target as D3Node).id);
      }
    }
    return { nodes, edges };
  }

  public setIssuesOnly(on: boolean) {
    this.issuesOnly = on;
    this.reapplyEmphasis();
  }

  /** Nodes whose name, hostname or IP contains the query (case-insensitive). */
  public findNodes(query: string): D3Node[] {
    const q = query.trim().toLowerCase();
    if (!q) return [];
    const rank = { agent: 0, destination: 1, hop: 2 } as const;
    return this.nodes
      .filter(n => [n.label, n.hostname, n.ip].some(v => v && v.toLowerCase().includes(q)))
      .sort((a, b) => rank[a.type] - rank[b.type]);
  }

  /** Select, highlight and centre a node by id. */
  public focusNode(id: string) {
    const node = this.nodes.find(n => n.id === id);
    if (!node) return;
    this.onNodeClick?.(node as NetworkMapNode);
    this.centerOnNode(node);
  }
}

// D3-specific interfaces
interface D3Node extends d3.SimulationNodeDatum {
  id: string;
  type: 'agent' | 'hop' | 'destination';
  label: string;
  agent_id?: number;
  ip?: string;
  hostname?: string;
  hop_number?: number;
  avg_latency: number;
  packet_loss: number;
  path_count: number;
  is_online?: boolean;
  layer?: number;
  status?: 'healthy' | 'degraded' | 'critical' | 'unknown';
  shared_agents?: number[];
  path_ids?: string[];
  fx?: number | null;
  fy?: number | null;
}

interface D3Link extends d3.SimulationLinkDatum<D3Node> {
  id: string;
  source: string | D3Node;
  target: string | D3Node;
  avg_latency: number;
  packet_loss: number;
  path_count: number;
  path_ids?: string[];
}

</script>

<style scoped>
/* Theme variables - defaults to dark mode */
.workspace-network-map-container {
  --map-bg: var(--bs-body-bg);
  --map-border: var(--bs-border-color);
  --map-header-bg: var(--bs-tertiary-bg);
  --map-title-color: var(--bs-body-color);
  --map-text-muted: var(--bs-secondary-color);
  --map-control-bg: var(--bs-secondary-bg);
  --map-control-text: var(--bs-body-color);
  --map-control-border: var(--bs-border-color);
  --map-control-hover-bg: var(--bs-tertiary-bg);
  --map-panel-bg: var(--bs-body-bg);
  --map-value-color: var(--bs-body-color);
  
  position: relative;
  background: var(--map-bg);
  border-radius: 12px;
  overflow: hidden;
  border: 1px solid var(--map-border);
  margin-bottom: 2rem;
}

/* Light mode overrides - use :root to check document theme */
/* Light mode uses same Bootstrap variables */
:root[data-theme="light"] .workspace-network-map-container {
  --map-bg: var(--bs-body-bg);
  --map-border: var(--bs-border-color);
  --map-header-bg: var(--bs-tertiary-bg);
  --map-title-color: var(--bs-body-color);
  --map-text-muted: var(--bs-secondary-color);
  --map-control-bg: var(--bs-secondary-bg);
  --map-control-text: var(--bs-body-color);
  --map-control-border: var(--bs-border-color);
  --map-control-hover-bg: var(--bs-tertiary-bg);
  --map-panel-bg: var(--bs-body-bg);
  --map-value-color: var(--bs-body-color);
}

.map-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px 20px;
  border-bottom: 1px solid var(--map-border);
  background: var(--map-header-bg);
  flex-wrap: wrap;
  gap: 12px;
}

.map-title {
  margin: 0;
  font-size: 1.1rem;
  font-weight: 600;
  color: var(--map-title-color);
  display: flex;
  align-items: center;
  gap: 10px;
}

.map-title i {
  color: var(--bs-primary);
}

.live-badge {
  font-size: 0.7rem;
  background: var(--bs-success);
  color: var(--bs-white);
  padding: 3px 8px;
  border-radius: 12px;
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.live-badge.pulse {
  animation: badge-pulse 0.5s ease-out;
}

@keyframes badge-pulse {
  0% { transform: scale(1); box-shadow: 0 0 0 0 rgba(var(--bs-success-rgb), 0.7); }
  50% { transform: scale(1.1); box-shadow: 0 0 0 6px rgba(var(--bs-success-rgb), 0); }
  100% { transform: scale(1); }
}

.graph-stats {
  display: inline-flex;
  gap: 12px;
  margin-left: 12px;
  padding-left: 12px;
  border-left: 1px solid var(--bs-border-color);
}

.graph-stats .stat {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
  font-weight: 500;
}

.graph-stats .stat i {
  font-size: 0.7rem;
}

.controls {
  display: flex;
  gap: 8px;
  align-items: center;
  flex-wrap: wrap;
}

.control-btn {
  padding: 8px 14px;
  background: var(--map-control-bg);
  color: var(--map-control-text);
  border: 1px solid var(--map-control-border);
  border-radius: 6px;
  cursor: pointer;
  font-size: 13px;
  transition: all 0.2s;
  display: flex;
  align-items: center;
  gap: 6px;
}

.control-btn:hover:not(:disabled) {
  background: var(--map-control-hover-bg);
  border-color: var(--map-control-border);
}

.control-btn:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.control-btn .spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

.control-select {
  padding: 8px 12px;
  background: var(--map-control-bg);
  color: var(--map-control-text);
  border: 1px solid var(--map-control-border);
  border-radius: 6px;
  font-size: 13px;
  cursor: pointer;
}

.control-select option {
  background: var(--map-control-bg);
  color: var(--map-control-text);
}

.control-divider {
  width: 1px;
  height: 24px;
  background: var(--map-control-border);
  margin: 0 4px;
}

/* Layout toggle segmented control */
.layout-toggle {
  display: flex;
  background: var(--map-control-bg);
  border-radius: 6px;
  padding: 2px;
  border: 1px solid var(--map-control-border);
}

.layout-btn {
  padding: 6px 12px;
  background: transparent;
  color: var(--map-control-text);
  border: none;
  border-radius: 4px;
  cursor: pointer;
  font-size: 12px;
  display: flex;
  align-items: center;
  gap: 4px;
  transition: all 0.2s;
  white-space: nowrap;
}

.layout-btn.active {
  background: var(--bs-primary);
  color: var(--bs-white);
}

.layout-btn:hover:not(.active) {
  background: var(--map-control-hover-bg);
}

.network-map {
  width: 100%;
  height: 550px;
  position: relative;
}

.loading-state, .empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  height: 300px;
  color: var(--map-text-muted);
}

.empty-state i {
  font-size: 3rem;
  margin-bottom: 16px;
  color: var(--map-text-muted);
}

.empty-state h5 {
  color: var(--map-title-color);
}

.spinner {
  width: 40px;
  height: 40px;
  border: 3px solid var(--map-border);
  border-top-color: var(--bs-primary);
  border-radius: 50%;
  animation: spin 1s linear infinite;
  margin-bottom: 16px;
}

.node-detail-panel {
  position: absolute;
  top: 80px;
  right: 20px;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 12px;
  padding: 16px;
  min-width: 240px;
  max-width: 320px;
  box-shadow: 0 8px 32px rgba(var(--bs-dark-rgb), 0.2);
  z-index: 100;
}

.node-detail-panel h4 {
  margin: 0 0 12px 0;
  color: var(--bs-body-color);
  font-size: 1rem;
  padding-right: 24px;
  font-weight: 600;
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.panel-header h4 {
  margin: 0;
  flex: 1;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.node-detail-panel.minimized {
  min-width: auto;
  padding: 8px 12px;
}

.node-detail-panel.minimized .panel-header {
  justify-content: flex-end;
}

.panel-controls {
  display: flex;
  gap: 4px;
  flex-shrink: 0;
}

.panel-btn {
  background: transparent;
  border: 1px solid transparent;
  color: var(--map-text-muted);
  cursor: pointer;
  padding: 4px 6px;
  border-radius: 4px;
  font-size: 14px;
  transition: all 0.2s;
}

.panel-btn:hover {
  color: var(--map-title-color);
  background: var(--bs-tertiary-bg);
}

.panel-btn.active {
  color: var(--bs-primary);
  background: rgba(var(--bs-primary-rgb), 0.15);
}

.panel-btn.close:hover {
  color: var(--bs-danger);
  background: rgba(var(--bs-danger-rgb), 0.15);
}

.panel-content {
  /* Container for minimizable content */
}

.detail-row {
  display: flex;
  justify-content: space-between;
  margin-bottom: 8px;
  font-size: 13px;
}

.detail-row .label {
  color: var(--bs-secondary-color);
}

.detail-row .value {
  color: var(--bs-body-color);
  font-weight: 500;
}

.detail-row .value.mono {
  font-family: monospace;
}

.badge {
  padding: 2px 8px;
  border-radius: 4px;
  font-size: 11px;
  text-transform: uppercase;
}

.badge-agent { background: var(--bs-primary); }
.badge-hop { background: var(--bs-secondary); }
.badge-destination { background: var(--bs-info); }

.text-success { color: var(--bs-success) !important; }
.text-warning { color: var(--bs-warning) !important; }
.text-danger { color: var(--bs-danger) !important; }
.text-muted { color: var(--bs-secondary) !important; }

/* Detail sections */
.detail-section {
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px solid var(--bs-border-color);
}

.section-title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--bs-secondary-color);
  margin-bottom: 8px;
  text-transform: uppercase;
  letter-spacing: 0.3px;
}

.section-title i {
  font-size: 11px;
}

/* Routes list */
.routes-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.route-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 6px 8px;
  background: rgba(var(--bs-primary-rgb), 0.08);
  border-radius: 6px;
  font-size: 12px;
}

.route-path {
  color: var(--bs-body-color);
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
}

.route-count {
  flex-shrink: 0;
  background: rgba(var(--bs-primary-rgb), 0.2);
  color: var(--bs-primary);
  padding: 2px 6px;
  border-radius: 4px;
  font-size: 10px;
  font-weight: 600;
  margin-left: 8px;
}

/* Shared agents */
.shared-agents {
  font-size: 12px;
  color: var(--bs-body-color);
  line-height: 1.6;
}

.agent-badge {
  display: inline;
}

/* Map Content Container */
.map-content {
  display: flex;
  flex-direction: column;
}

/* Map stage: overlay controls sit on top of the SVG */
.map-stage {
  position: relative;
}

.map-overlay {
  position: absolute;
  top: 10px;
  left: 12px;
  z-index: 5;
  display: flex;
  gap: 8px;
  align-items: flex-start;
  pointer-events: none; /* let pan/zoom through the gaps */
}
.map-overlay > * { pointer-events: auto; }

.map-search {
  position: relative;
  display: flex;
  align-items: center;
  gap: 6px;
  min-width: 280px;
  padding: 6px 10px;
  background: var(--map-control-bg);
  border: 1px solid var(--map-control-border);
  border-radius: 6px;
  color: var(--map-control-text);
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.08);
}
.map-search input {
  flex: 1;
  border: none;
  outline: none;
  background: transparent;
  color: inherit;
  font-size: 13px;
  min-width: 0;
}
.map-search:focus-within {
  border-color: var(--bs-primary);
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--bs-primary) 20%, transparent);
}
.match-count {
  font-size: 11px;
  color: var(--bs-secondary-color);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.search-suggestions {
  position: absolute;
  top: calc(100% + 4px);
  left: 0;
  right: 0;
  margin: 0;
  padding: 4px;
  list-style: none;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 6px;
  box-shadow: 0 6px 16px rgba(0, 0, 0, 0.12);
  max-height: 260px;
  overflow-y: auto;
}
.search-suggestions li {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 4px;
  font-size: 12px;
  cursor: pointer;
}
.search-suggestions li:hover,
.search-suggestions li.active {
  background: var(--bs-tertiary-bg);
}
.sugg-name {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.sugg-ip {
  font-family: var(--bs-font-monospace);
  font-size: 11px;
  color: var(--bs-secondary-color);
}

.overlay-toggle {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 7px 12px;
  background: var(--map-control-bg);
  color: var(--map-control-text);
  border: 1px solid var(--map-control-border);
  border-radius: 6px;
  font-size: 13px;
  cursor: pointer;
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.08);
}
.overlay-toggle.active {
  background: color-mix(in srgb, var(--nw-status-degraded) 18%, var(--map-control-bg));
  border-color: var(--nw-status-degraded);
}
.overlay-toggle:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}
.issue-count {
  font-size: 11px;
  padding: 0 6px;
  border-radius: 10px;
  background: var(--nw-status-degraded);
  color: #111;
  font-variant-numeric: tabular-nums;
}

.map-hint {
  position: absolute;
  bottom: 8px;
  right: 12px;
  font-size: 11px;
  color: var(--bs-secondary-color);
  pointer-events: none;
}

.map-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 24px;
  padding: 10px 20px;
  border-top: 1px solid var(--bs-border-color);
  font-size: 12px;
  color: var(--bs-secondary-color);
}
.legend-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 14px;
}
.legend-title {
  font-weight: 600;
  color: var(--bs-body-color);
}
.legend-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  white-space: nowrap;
}
.lg-dot, .lg-square, .lg-swatch {
  display: inline-block;
  flex-shrink: 0;
}
.lg-dot { width: 12px; height: 12px; border-radius: 50%; }
.lg-dot.small { width: 9px; height: 9px; background: var(--nw-status-unknown); }
.lg-dot.small.shared { border: 2px solid var(--nw-accent); width: 11px; height: 11px; }
.lg-square { width: 11px; height: 11px; border-radius: 2px; }
.lg-swatch { width: 18px; height: 8px; border-radius: 4px; }

.locate-btn {
  margin-left: 6px;
  padding: 2px 6px;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--bs-secondary-color);
  cursor: pointer;
}
.locate-btn:hover {
  color: var(--bs-primary);
  border-color: var(--bs-border-color);
}

/* Keyboard focus on map nodes (d3-created, so not scoped) */
/* Map text: token colours with a halo in the map background, so labels stay
   legible over links in both themes and follow theme changes without a redraw. */
.network-map :deep(.map-label) {
  fill: var(--nw-text);
  stroke: var(--nw-bg);
  stroke-width: 3px;
  stroke-linejoin: round;
  paint-order: stroke;
}
.network-map :deep(.map-label-muted) {
  fill: var(--nw-text-muted);
}

.network-map :deep(.node:focus-visible) {
  outline: none;
}
.network-map :deep(.node:focus-visible .shape) {
  stroke: var(--bs-primary);
  stroke-width: 3px;
}

@media (max-width: 640px) {
  .map-search { min-width: 0; width: 60vw; }
  .map-hint { display: none; }
}

/* Destinations Panel */
.destinations-panel {
  border-top: 1px solid var(--bs-border-color);
  padding: 16px 20px;
  background: var(--bs-tertiary-bg);
}

.destinations-panel .panel-title {
  margin: 0;
  font-size: 0.95rem;
  font-weight: 600;
  color: var(--bs-body-color);
  display: flex;
  align-items: center;
  gap: 8px;
}

.panel-header-row {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 12px;
  gap: 16px;
}

.dest-count {
  font-weight: 400;
  font-size: 0.85rem;
  color: var(--bs-secondary-color);
}

.dest-search {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 6px;
  padding: 6px 12px;
}

.dest-search i {
  color: var(--bs-secondary-color);
  font-size: 14px;
}

.dest-search-input {
  border: none;
  background: transparent;
  outline: none;
  color: var(--bs-body-color);
  font-size: 13px;
  width: 180px;
}

.dest-search-input::placeholder {
  color: var(--bs-secondary-color);
}

.dest-search-clear {
  background: transparent;
  border: none;
  color: var(--bs-secondary-color);
  cursor: pointer;
  padding: 0;
  display: flex;
  align-items: center;
  font-size: 14px;
}

.dest-search-clear:hover {
  color: var(--bs-body-color);
}

.dest-filters {
  display: flex;
  align-items: center;
  gap: 12px;
}

.dest-status-filter {
  padding: 6px 12px;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 6px;
  color: var(--bs-body-color);
  font-size: 13px;
  cursor: pointer;
}

.dest-status-filter option {
  background: var(--bs-body-bg);
  color: var(--bs-body-color);
}

.destinations-table-wrapper {
  overflow-x: auto;
}

.destinations-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13px;
}

.destinations-table th,
.destinations-table td {
  padding: 10px 12px;
  text-align: left;
  border-bottom: 1px solid var(--bs-border-color);
}

.destinations-table th {
  color: var(--bs-secondary-color);
  font-weight: 500;
  font-size: 11px;
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.destinations-table tbody tr {
  transition: background 0.2s;
  cursor: pointer;
}

.destinations-table tbody tr:hover {
  background: var(--bs-tertiary-bg);
}

.dest-row .target-cell {
  max-width: 250px;
}

.dest-row .target-name {
  font-weight: 500;
  color: var(--bs-body-color);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.dest-row .target-ip {
  font-family: monospace;
  font-size: 11px;
  color: var(--bs-secondary-color);
}

.status-indicator {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
}

.status-indicator.status-healthy i { color: var(--bs-success); }
.status-indicator.status-degraded i { color: var(--bs-warning); }
.status-indicator.status-critical i { color: var(--bs-danger); }

.probe-badge {
  display: inline-block;
  padding: 2px 6px;
  margin-right: 4px;
  border-radius: 4px;
  font-size: 10px;
  font-weight: 600;
  text-transform: uppercase;
}

.probe-mtr { background: rgba(var(--bs-primary-rgb), 0.2); color: var(--bs-primary); }
.probe-ping { background: rgba(var(--bs-success-rgb), 0.2); color: var(--bs-success); }
.probe-trafficsim { background: rgba(var(--bs-info-rgb), 0.2); color: var(--bs-info); }

.text-center { text-align: center; }

/* Expandable destination rows */
.dest-row.expandable {
  cursor: pointer;
}

.expand-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  margin-right: 8px;
  transition: transform 0.2s;
}

.expand-icon i {
  font-size: 12px;
  color: var(--bs-secondary-color);
}

.expand-icon.rotated {
  transform: rotate(90deg);
}

.bidir-badge {
  display: inline-flex;
  align-items: center;
  margin-left: 6px;
  color: var(--bs-success);
  font-size: 12px;
}

.bidir-badge i {
  font-size: 14px;
}

/* Expanded endpoint details */
.endpoint-detail-row {
  background: var(--bs-tertiary-bg);
}

.endpoint-detail-row td {
  padding: 0;
  border-bottom: 2px solid var(--bs-border-color);
}

.endpoint-detail-content {
  padding: 12px 16px 16px 48px;
}

.endpoint-detail-header {
  display: grid;
  grid-template-columns: 180px 180px 60px 60px 90px 80px 60px 60px;
  gap: 8px;
  padding: 8px 12px;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  color: var(--bs-secondary-color);
  border-bottom: 1px solid var(--bs-border-color);
  margin-bottom: 8px;
}

.endpoint-detail-item {
  display: grid;
  grid-template-columns: 180px 180px 60px 60px 90px 80px 60px 60px;
  gap: 8px;
  padding: 10px 12px;
  font-size: 13px;
  align-items: center;
  border-bottom: 1px solid var(--bs-border-color);
  transition: background 0.15s;
}

.endpoint-detail-item:last-child {
  border-bottom: none;
}

.endpoint-detail-item:hover {
  background: rgba(var(--bs-primary-rgb), 0.05);
}

.endpoint-detail-item.bidirectional {
  background: rgba(var(--bs-success-rgb), 0.05);
}

.col-agent,
.col-target,
.col-latency,
.col-loss {
  display: flex;
  align-items: center;
}

.col-agent i,
.col-target i {
  margin-right: 6px;
  font-size: 12px;
}

.col-probe {
  text-align: center;
}

.col-probe i {
  font-size: 16px;
}

.col-latency,
.col-loss {
  font-family: monospace;
  font-size: 12px;
}

.col-bidir {
  text-align: center;
}

.col-bidir i {
  font-size: 16px;
}

.text-success { color: var(--bs-success); }
.text-muted { color: var(--bs-secondary-color); opacity: 0.5; }
</style>
