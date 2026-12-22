<script lang="ts" setup>
import {onMounted, onUnmounted, reactive, computed, ref} from "vue";
import { useRouter } from "vue-router";
import type {
  Agent,
  Probe,
  ProbeData,
  ProbeDataRequest,
  Workspace,
  SpeedTestPLoss, 
  SpeedTestResult, 
  SpeedTestServer, 
  SpeedTestTestDuration
} from "@/types";
import core from "@/core";
import Title from "@/components/Title.vue";
import VueDatePicker from '@vuepic/vue-datepicker';
import '@vuepic/vue-datepicker/dist/main.css'
import { AgentService, WorkspaceService, ProbeService, ProbeDataService, SpeedtestService, type SpeedtestQueueItem } from "@/services/apiService";
import { websocketService, type SpeedtestUpdateEvent } from "@/services/websocketService";

// Cleanup functions for WebSocket subscriptions
let unsubscribeSpeedtest: (() => void) | null = null;
let unsubscribeWs: (() => void) | null = null;

// Reactive now for live countdown updates
const now = ref(new Date());
let countdownInterval: ReturnType<typeof setInterval> | null = null;


const router = useRouter();

const state = reactive({
  site: {} as Workspace,
  ready: false,
  loading: true,
  agent: {} as Agent,
  probe: {} as Probe,
  title: "Speedtests",
  speedtestProbe: {} as Probe,
  speedtestData: [] as SpeedTestResult[],
  speedtestServerProbe: {} as Probe,
  selectedTest: null as SpeedTestResult | null,
  expandedTests: new Set<string>(),
  pendingTest: null as { target: string, time: Date } | null,
  pendingItems: [] as SpeedtestQueueItem[],
  cancellingIds: new Set<number>(),
})

// Computed properties
const latestTest = computed(() => {
  if (state.speedtestData.length === 0) return null;
  return state.speedtestData[0];
});

const averageDownload = computed(() => {
  if (state.speedtestData.length === 0) return 0;
  const sum = state.speedtestData.reduce((acc, test) => acc + (test.test_data[0]?.dl_speed || 0), 0);
  return ((sum / state.speedtestData.length) * 8 / 1048576).toFixed(1); // Convert MiB/s to Mb/s
});

const averageUpload = computed(() => {
  if (state.speedtestData.length === 0) return 0;
  const sum = state.speedtestData.reduce((acc, test) => acc + (test.test_data[0]?.ul_speed || 0), 0);
  return ((sum / state.speedtestData.length) * 8 / 1048576).toFixed(1); // Convert MiB/s to Mb/s
});

const averageLatency = computed(() => {
  if (state.speedtestData.length === 0) return 0;
  const sum = state.speedtestData.reduce((acc, test) => acc + (test.test_data[0]?.latency || 0), 0);
  return (sum / state.speedtestData.length / 1000000).toFixed(1);
});

function convertToSpeedTestResult(data: any): SpeedTestResult {
  // Handle new direct format from queue system (payload is the data object)
  // Format: { test_data: [...], timestamp: "..." }
  if (data && data.test_data && Array.isArray(data.test_data)) {
    return {
      test_data: data.test_data.map((server: any) => ({
        url: server.url || '',
        lat: server.lat || '',
        lon: server.lon || '',
        name: server.name || '',
        country: server.country || '',
        sponsor: server.sponsor || '',
        id: server.id || '',
        host: server.host || '',
        distance: Number(server.distance) || 0,
        latency: Number(server.latency) || 0,
        max_latency: Number(server.max_latency) || 0,
        min_latency: Number(server.min_latency) || 0,
        jitter: Number(server.jitter) || 0,
        dl_speed: Number(server.dl_speed) || 0,
        ul_speed: Number(server.ul_speed) || 0,
        test_duration: server.test_duration ? {
          ping: server.test_duration.ping,
          download: server.test_duration.download,
          upload: server.test_duration.upload,
          total: server.test_duration.total,
        } : undefined,
        packet_loss: server.packet_loss ? {
          sent: server.packet_loss.sent || 0,
          dup: server.packet_loss.dup || 0,
          max: server.packet_loss.max || 0,
        } : undefined,
      })) as SpeedTestServer[],
      timestamp: new Date(data.timestamp),
    };
  }

  // Handle legacy Key/Value format from old ClickHouse data
  const result: SpeedTestResult = {
    test_data: [],
    timestamp: new Date(data.createdAt)
  };

  const dataArray = data;
  if (!dataArray || !Array.isArray(dataArray)) {
    throw new Error("Invalid data structure");
  }

  const testDataItem = dataArray.find(item => item.Key === "testdata");
  if (!testDataItem || !Array.isArray(testDataItem.Value)) {
    throw new Error("Invalid testdata structure");
  }

  testDataItem.Value.forEach((serverData: any[]) => {
    const server = convertToSpeedTestServer(serverData);
    result.test_data.push(server);
  });

  const timestampItem = dataArray.find(item => item.Key === "timestamp");
  if (timestampItem && timestampItem.Value) {
    result.timestamp = new Date(timestampItem.Value);
  }

  return result;
}

function convertToSpeedTestServer(data: Array<{ Key: string; Value: any }>): SpeedTestServer {
  const result: Partial<SpeedTestServer> = {};

  for (const item of data) {
    switch (item.Key) {
      case 'url':
      case 'lat':
      case 'lon':
      case 'name':
      case 'country':
      case 'sponsor':
      case 'id':
      case 'host':
        result[item.Key] = item.Value as string;
        break;
      case 'distance':
      case 'latency':
      case 'max_latency':
      case 'min_latency':
      case 'jitter':
      case 'dl_speed':
      case 'ul_speed':
        result[item.Key] = Number(item.Value);
        break;
      case 'test_duration':
        result.test_duration = convertTestDuration(item.Value);
        break;
      case 'packet_loss':
        result.packet_loss = convertPacketLoss(item.Value);
        break;
    }
  }

  return result as SpeedTestServer;
}

function convertTestDuration(data: Array<{ Key: string; Value: number }>): SpeedTestTestDuration {
  const result: SpeedTestTestDuration = {};
  for (const item of data) {
    result[item.Key as keyof SpeedTestTestDuration] = Number(item.Value);
  }
  return result;
}

function convertPacketLoss(data: Array<{ Key: string; Value: number }>): SpeedTestPLoss {
  const result: SpeedTestPLoss = { sent: 0, dup: 0, max: 0 };
  for (const item of data) {
    result[item.Key as keyof SpeedTestPLoss] = Number(item.Value);
  }
  return result;
}

function formatSpeed(speed: number): string {
  // Convert from MiB/s to Mb/s (1 MiB = 8.388608 Mb)
  return (speed * 8 / 1048576).toFixed(1);
}

function formatLatency(latency: number): string {
  return (latency / 1000000).toFixed(1);
}

function formatDuration(duration: number): string {
  return (duration / 1000000000).toFixed(1);
}

function formatDate(date: Date): string {
  return new Intl.DateTimeFormat('en-US', {
    dateStyle: 'medium',
    timeStyle: 'short'
  }).format(date);
}

function getSpeedClass(speed: number): string {
  // Convert MiB/s to Mb/s for classification
  const mbps = speed * 8 / 1048576;
  if (mbps >= 100) return 'excellent';
  if (mbps >= 50) return 'good';
  if (mbps >= 25) return 'fair';
  return 'poor';
}

function getLatencyClass(latency: number): string {
  const ms = latency / 1000000;
  if (ms <= 20) return 'excellent';
  if (ms <= 50) return 'good';
  if (ms <= 100) return 'fair';
  return 'poor';
}

function toggleTest(testId: string) {
  if (state.expandedTests.has(testId)) {
    state.expandedTests.delete(testId);
  } else {
    state.expandedTests.add(testId);
  }
}

function isExpanded(testId: string): boolean {
  return state.expandedTests.has(testId);
}

function formatTimeUntil(date: Date): string {
  const now = new Date();
  const diff = date.getTime() - now.getTime();
  
  if (diff <= 0) return 'Starting soon...';
  
  const minutes = Math.floor(diff / 60000);
  const hours = Math.floor(minutes / 60);
  const days = Math.floor(hours / 24);
  
  if (days > 0) return `in ${days} day${days > 1 ? 's' : ''}`;
  if (hours > 0) return `in ${hours} hour${hours > 1 ? 's' : ''}`;
  if (minutes > 0) return `in ${minutes} minute${minutes > 1 ? 's' : ''}`;
  return 'in less than a minute';
}

function formatTimeRemaining(expiresAt: string): string {
  const expires = new Date(expiresAt);
  const diff = expires.getTime() - now.value.getTime();
  
  if (diff <= 0) return 'Expired';
  
  const minutes = Math.floor(diff / 60000);
  const seconds = Math.floor((diff % 60000) / 1000);
  
  if (minutes > 0) return `${minutes}m ${seconds}s`;
  return `${seconds}s`;
}

async function cancelQueueItem(itemId: number) {
  const workspaceId = router.currentRoute.value.params["wID"] as string;
  const agentId = router.currentRoute.value.params["aID"] as string;
  if (!workspaceId || !agentId) return;
  
  state.cancellingIds.add(itemId);
  try {
    await SpeedtestService.cancelQueueItem(workspaceId, agentId, itemId);
    state.pendingItems = state.pendingItems.filter(item => item.id !== itemId);
  } catch (error) {
    console.error('Failed to cancel queue item:', error);
  } finally {
    state.cancellingIds.delete(itemId);
  }
}

onMounted(async () => {
  const workspaceId = router.currentRoute.value.params["wID"] as string;
  const agentId = router.currentRoute.value.params["aID"] as string;
  if (!workspaceId || !agentId) return;

  try {
    // Load workspace
    const workspace = await WorkspaceService.get(workspaceId) as Workspace;
    state.site = workspace;

    // Load agent
    const agent = await AgentService.get(workspaceId, agentId) as Agent;
    state.agent = agent;

    // Load probes for this agent
    const probes = await ProbeService.list(workspaceId, agentId) as Probe[];
    
    for (const probe of probes) {
      if (probe.type === "SPEEDTEST") {
        state.speedtestProbe = probe;
        
        // Check if there's a pending test (using metadata instead of config)
        const pendingTarget = probe.metadata?.pending_target as string | undefined;
        if (pendingTarget && pendingTarget !== "ok") {
          state.pendingTest = {
            target: pendingTarget,
            time: probe.metadata?.pending_time ? new Date(probe.metadata.pending_time as string) : new Date()
          };
        }
      } else if (probe.type === "SPEEDTEST_SERVERS") {
        state.speedtestServerProbe = probe;
      }
    }

    // Load speedtest data using agent ID + type query (works for both old and new data)
    // This bypasses the broken probe_id in historical ClickHouse records
    try {
      const probeData = await ProbeDataService.speedtestsByAgent(workspaceId, agentId, 25) as ProbeData[];
      console.debug('[Speedtest] Loaded probeData:', probeData?.length ?? 0, 'items for agent', agentId);
      if (probeData && Array.isArray(probeData)) {
        for (const data of probeData) {
          try {
            const convD = convertToSpeedTestResult(data.payload);
            state.speedtestData.push(convD);
          } catch (e) {
            console.error('[Speedtest] Conversion error:', e, 'for payload:', data.payload);
          }
        }
      }
    } catch (err) {
      console.error('[Speedtest] Failed to load speedtest data:', err);
    }

    // Load pending queue items
    try {
      const queueRes = await SpeedtestService.listQueue(workspaceId, agentId, 'pending');
      state.pendingItems = queueRes.data || [];
    } catch (e) {
      // Queue API might not have data yet, ignore
      console.debug('Queue fetch error:', e);
    }

    state.ready = true;
    state.loading = false;

    // Subscribe to WebSocket speedtest updates for real-time refresh
    const wsId = parseInt(workspaceId, 10);
    const aId = parseInt(agentId, 10);
    if (!isNaN(wsId) && !isNaN(aId)) {
      // Connect to WebSocket if not already connected
      websocketService.connect();
      
      // Subscribe to workspace for receiving broadcasts (probeId=0 means workspace-wide)
      unsubscribeWs = websocketService.subscribe(wsId, 0, () => {});  // Handler not used for speedtests, just need the subscription
      
      // Register handler for speedtest updates for this agent
      unsubscribeSpeedtest = websocketService.onSpeedtestUpdate(wsId, aId, async (update: SpeedtestUpdateEvent) => {
        console.debug('[Speedtest] WebSocket update:', update);
        
        // Remove from pending items if completed or failed
        if (update.status === 'completed' || update.status === 'failed') {
          state.pendingItems = state.pendingItems.filter(item => item.id !== update.queue_id);
          
          // Reload speedtest data to show the new result
          if (update.status === 'completed') {
            try {
              const probeData = await ProbeDataService.speedtestsByAgent(workspaceId, agentId, 25) as ProbeData[];
              state.speedtestData = [];
              for (const data of probeData) {
                try {
                  const convD = convertToSpeedTestResult(data.payload);
                  state.speedtestData.push(convD);
                } catch (e) {
                  console.error('[Speedtest] Conversion error:', e);
                }
              }
            } catch (err) {
              console.error('[Speedtest] Failed to reload data:', err);
            }
          }
        }
      });
    }
  } catch (error) {
    console.error('Error loading speedtest data:', error);
    state.ready = true; // Still show the page to allow running tests
    state.loading = false;
  }

  // Start countdown interval for live timer updates (every second)
  countdownInterval = setInterval(() => {
    now.value = new Date();
  }, 1000);
})

// Cleanup WebSocket subscriptions and countdown interval on unmount
onUnmounted(() => {
  if (unsubscribeSpeedtest) {
    unsubscribeSpeedtest();
    unsubscribeSpeedtest = null;
  }
  if (unsubscribeWs) {
    unsubscribeWs();
    unsubscribeWs = null;
  }
  if (countdownInterval) {
    clearInterval(countdownInterval);
    countdownInterval = null;
  }
})

</script>

<template>
  <div class="container-fluid">
    <Title
        :history="[
          {title: 'Workspaces', link: '/workspaces'},
          {title: state.site.name || 'Loading...', link: `/workspaces/${state.site.id}`}, 
          {title: state.agent.name || 'Loading...', link: `/workspaces/${state.site.id}/agents/${state.agent.id}`}
        ]"
        :title="state.title"
        subtitle="Network performance history">
      <div class="d-flex gap-2">
        <router-link 
          :to="`/workspaces/${state.site.id}/agents/${state.agent.id}/speedtests/new`" 
          class="btn btn-primary"
        >
          <i class="bi bi-speedometer2"></i>&nbsp;Run Speedtest
        </router-link>
      </div>
    </Title>

    <!-- Pending Queue Items -->
    <div v-if="state.pendingItems.length > 0" class="pending-queue-section">
      <div class="pending-queue-header">
        <h6><i class="bi bi-hourglass-split"></i> Pending Speedtests</h6>
        <span class="badge bg-warning">{{ state.pendingItems.length }} queued</span>
      </div>
      <div class="pending-queue-list">
        <div 
          v-for="item in state.pendingItems" 
          :key="item.id" 
          class="pending-queue-item"
        >
          <div class="pending-item-info">
            <div class="pending-item-server">
              <i class="bi bi-server"></i>
              {{ item.server_name || 'Auto-select' }}
            </div>
            <div class="pending-item-meta">
              <span class="pending-item-time">
                <i class="bi bi-clock"></i>
                Requested {{ formatDate(new Date(item.requested_at)) }}
              </span>
              <span class="pending-item-expires">
                <i class="bi bi-hourglass"></i>
                Expires in {{ formatTimeRemaining(item.expires_at) }}
              </span>
            </div>
          </div>
          <button 
            class="btn btn-sm btn-outline-danger"
            @click="cancelQueueItem(item.id)"
            :disabled="state.cancellingIds.has(item.id)"
          >
            <i :class="state.cancellingIds.has(item.id) ? 'bi bi-arrow-repeat spin' : 'bi bi-x-lg'"></i>
            Cancel
          </button>
        </div>
      </div>
    </div>

    <!-- Legacy Pending Test Notification (from probe metadata) -->
    <div v-else-if="state.pendingTest" class="pending-test-card">
      <div class="pending-icon">
        <i class="bi bi-clock"></i>
      </div>
      <div class="pending-content">
        <h6 class="pending-title">Speedtest Scheduled</h6>
        <p class="pending-description">
          A speedtest is pending for server <strong>{{ state.pendingTest.target }}</strong>
        </p>
        <div class="pending-time">
          <i class="bi bi-clock"></i>
          Starting {{ formatTimeUntil(state.pendingTest.time) }}
        </div>
      </div>
      <div class="pending-actions">
        <button class="btn btn-sm btn-outline-secondary" disabled>
          <i class="bi bi-hourglass-split"></i>
          Waiting...
        </button>
      </div>
    </div>

    <!-- Statistics Cards -->
    <div class="stats-grid" v-if="state.ready && state.speedtestData.length > 0">
      <div class="stat-card">
        <div class="stat-icon download">
          <i class="bi bi-download"></i>
        </div>
        <div class="stat-content">
          <div class="stat-label">Average Download</div>
          <div class="stat-value">{{ averageDownload }} <span class="stat-unit">Mbps</span></div>
        </div>
      </div>
      
      <div class="stat-card">
        <div class="stat-icon upload">
          <i class="bi bi-upload"></i>
        </div>
        <div class="stat-content">
          <div class="stat-label">Average Upload</div>
          <div class="stat-value">{{ averageUpload }} <span class="stat-unit">Mbps</span></div>
        </div>
      </div>
      
      <div class="stat-card">
        <div class="stat-icon latency">
          <i class="bi bi-stopwatch"></i>
        </div>
        <div class="stat-content">
          <div class="stat-label">Average Latency</div>
          <div class="stat-value">{{ averageLatency }} <span class="stat-unit">ms</span></div>
        </div>
      </div>
      
      <div class="stat-card">
        <div class="stat-icon tests">
          <i class="bi bi-list-check"></i>
        </div>
        <div class="stat-content">
          <div class="stat-label">Total Tests</div>
          <div class="stat-value">{{ state.speedtestData.length }}</div>
        </div>
      </div>
    </div>

    <!-- Loading State -->
    <div v-if="state.loading" class="content-card">
      <div class="loading-state">
        <div class="spinner-border text-primary" role="status">
          <span class="visually-hidden">Loading...</span>
        </div>
        <p class="loading-text">Loading speedtest data...</p>
      </div>
    </div>

    <!-- Empty State -->
    <div v-else-if="state.ready && state.speedtestData.length === 0" class="content-card">
      <div class="empty-state">
        <i class="bi bi-speedometer2"></i>
        <h5>No Speedtest Results</h5>
        <p>Run your first speedtest to start tracking network performance.</p>
        <router-link 
          :to="`/workspaces/${state.site.id}/agents/${state.agent.id}/speedtests/new`" 
          class="btn btn-primary"
        >
          <i class="bi bi-plus-lg"></i> Run First Speedtest
        </router-link>
      </div>
    </div>

    <!-- Speedtest Results -->
    <div v-else class="speedtest-results">
      <div class="results-header">
        <h5 class="results-title">Recent Speedtests</h5>
        <span class="results-count">Showing last {{ state.speedtestData.length }} tests</span>
      </div>

      <div class="test-list">
        <div 
          v-for="(test, index) in state.speedtestData" 
          :key="state.speedtestProbe.id + test.timestamp.getTime()"
          class="test-item"
          :class="{ 'expanded': isExpanded(state.speedtestProbe.id + test.timestamp.getTime()) }"
        >
          <div 
            class="test-header"
            @click="toggleTest(state.speedtestProbe.id + test.timestamp.getTime())"
          >
            <div class="test-info">
              <div class="test-time">
                <i class="bi bi-clock"></i>
                {{ formatDate(test.timestamp) }}
              </div>
              <div class="test-server">
                <i class="bi bi-server"></i>
                {{ test.test_data[0].sponsor }} 
                <span class="server-location">
                  ({{ test.test_data[0].name }}, {{ test.test_data[0].country }})
                </span>
                <span class="server-distance">{{ test.test_data[0].distance }}km</span>
              </div>
            </div>
            
            <div class="test-metrics">
              <div class="metric" :class="'speed-' + getSpeedClass(test.test_data[0].dl_speed)">
                <i class="bi bi-download"></i>
                <span>{{ formatSpeed(test.test_data[0].dl_speed) }} Mbps</span>
              </div>
              <div class="metric" :class="'speed-' + getSpeedClass(test.test_data[0].ul_speed)">
                <i class="bi bi-upload"></i>
                <span>{{ formatSpeed(test.test_data[0].ul_speed) }} Mbps</span>
              </div>
              <div class="metric" :class="'latency-' + getLatencyClass(test.test_data[0].latency)">
                <i class="bi bi-stopwatch"></i>
                <span>{{ formatLatency(test.test_data[0].latency) }} ms</span>
              </div>
            </div>
            
            <div class="test-toggle">
              <i :class="isExpanded(state.speedtestProbe.id + test.timestamp.getTime()) ? 'bi bi-chevron-up' : 'bi bi-chevron-down'"></i>
            </div>
          </div>
          
          <div 
            class="test-details"
            v-show="isExpanded(state.speedtestProbe.id + test.timestamp.getTime())"
          >
            <div class="details-grid">
              <div class="detail-section">
                <h6>Performance Metrics</h6>
                <div class="detail-row">
                  <span class="detail-label">Download Speed</span>
                  <span class="detail-value">{{ formatSpeed(test.test_data[0].dl_speed) }} Mbps</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Upload Speed</span>
                  <span class="detail-value">{{ formatSpeed(test.test_data[0].ul_speed) }} Mbps</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Latency</span>
                  <span class="detail-value">{{ formatLatency(test.test_data[0].latency) }} ms</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Jitter</span>
                  <span class="detail-value">{{ formatLatency(test.test_data[0].jitter) }} ms</span>
                </div>
              </div>
              
              <div class="detail-section">
                <h6>Server Information</h6>
                <div class="detail-row">
                  <span class="detail-label">Server</span>
                  <span class="detail-value">{{ test.test_data[0].sponsor }}</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Location</span>
                  <span class="detail-value">{{ test.test_data[0].name }}, {{ test.test_data[0].country }}</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Distance</span>
                  <span class="detail-value">{{ test.test_data[0].distance }} km</span>
                </div>
                <div class="detail-row">
                  <span class="detail-label">Host</span>
                  <span class="detail-value">{{ test.test_data[0].host }}</span>
                </div>
              </div>
              
              <div class="detail-section" v-if="test.test_data[0].test_duration">
                <h6>Test Duration</h6>
                <div class="detail-row" v-if="test.test_data[0].test_duration.download">
                  <span class="detail-label">Download Test</span>
                  <span class="detail-value">{{ formatDuration(test.test_data[0].test_duration.download) }} s</span>
                </div>
                <div class="detail-row" v-if="test.test_data[0].test_duration.upload">
                  <span class="detail-label">Upload Test</span>
                  <span class="detail-value">{{ formatDuration(test.test_data[0].test_duration.upload) }} s</span>
                </div>
                <div class="detail-row" v-if="test.test_data[0].test_duration.total">
                  <span class="detail-label">Total Duration</span>
                  <span class="detail-value">{{ formatDuration(test.test_data[0].test_duration.total) }} s</span>
                </div>
              </div>
              
              <div class="detail-section" v-if="test.test_data[0].packet_loss">
                <h6>Packet Loss</h6>
                <div class="detail-row">
                  <span class="detail-label">Packets Sent</span>
                  <span class="detail-value">{{ test.test_data[0].packet_loss.sent }}</span>
                </div>
                <div class="detail-row" v-if="test.test_data[0].packet_loss.dup">
                  <span class="detail-label">Duplicates</span>
                  <span class="detail-value">{{ test.test_data[0].packet_loss.dup }}</span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* Pending Queue Section */
.pending-queue-section {
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  margin-bottom: 1.5rem;
  overflow: hidden;
}

.pending-queue-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 1rem 1.25rem;
  background: linear-gradient(135deg, #fef3c7 0%, #fde68a 100%);
  border-bottom: 1px solid #fbbf24;
}

.pending-queue-header h6 {
  margin: 0;
  font-size: 0.95rem;
  font-weight: 600;
  color: #92400e;
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.pending-queue-list {
  display: flex;
  flex-direction: column;
}

.pending-queue-item {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 1rem 1.25rem;
  border-bottom: 1px solid #f3f4f6;
  transition: background 0.15s;
}

.pending-queue-item:last-child {
  border-bottom: none;
}

.pending-queue-item:hover {
  background: #fffbeb;
}

.pending-item-info {
  flex: 1;
  min-width: 0;
}

.pending-item-server {
  font-weight: 600;
  color: #1f2937;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.25rem;
}

.pending-item-meta {
  display: flex;
  gap: 1.5rem;
  font-size: 0.875rem;
  color: #6b7280;
}

.pending-item-time,
.pending-item-expires {
  display: flex;
  align-items: center;
  gap: 0.375rem;
}

.pending-item-expires {
  color: #d97706;
  font-weight: 500;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

.spin {
  animation: spin 1s linear infinite;
}

/* Pending Test Card */
.pending-test-card {
  background: linear-gradient(135deg, #fef3c7 0%, #fed7aa 100%);
  border: 1px solid #fbbf24;
  border-radius: 8px;
  padding: 1.25rem;
  margin-bottom: 1.5rem;
  display: flex;
  align-items: center;
  gap: 1rem;
  box-shadow: 0 2px 4px rgba(251, 191, 36, 0.1);
}

.pending-icon {
  width: 3rem;
  height: 3rem;
  background: white;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #f59e0b;
  font-size: 1.5rem;
  flex-shrink: 0;
  animation: pulse 2s infinite;
}

@keyframes pulse {
  0% {
    box-shadow: 0 0 0 0 rgba(245, 158, 11, 0.4);
  }
  70% {
    box-shadow: 0 0 0 10px rgba(245, 158, 11, 0);
  }
  100% {
    box-shadow: 0 0 0 0 rgba(245, 158, 11, 0);
  }
}

.pending-content {
  flex: 1;
}

.pending-title {
  margin: 0 0 0.25rem 0;
  font-size: 1rem;
  font-weight: 600;
  color: #92400e;
}

.pending-description {
  margin: 0 0 0.5rem 0;
  font-size: 0.875rem;
  color: #78350f;
}

.pending-description strong {
  color: #92400e;
  font-family: monospace;
}

.pending-time {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.875rem;
  color: #92400e;
  font-weight: 500;
}

.pending-actions {
  flex-shrink: 0;
}

/* Statistics Grid */
.stats-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 1rem;
  margin-bottom: 1.5rem;
}

.stat-card {
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 1.25rem;
  display: flex;
  align-items: center;
  gap: 1rem;
  transition: all 0.2s;
}

.stat-card:hover {
  transform: translateY(-2px);
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
}

.stat-icon {
  width: 3rem;
  height: 3rem;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 1.25rem;
}

.stat-icon.download {
  background: #dbeafe;
  color: #3b82f6;
}

.stat-icon.upload {
  background: #d1fae5;
  color: #10b981;
}

.stat-icon.latency {
  background: #fef3c7;
  color: #f59e0b;
}

.stat-icon.tests {
  background: #ede9fe;
  color: #8b5cf6;
}

.stat-content {
  flex: 1;
}

.stat-label {
  font-size: 0.875rem;
  color: #6b7280;
  margin-bottom: 0.25rem;
}

.stat-value {
  font-size: 1.75rem;
  font-weight: 700;
  color: #1f2937;
  line-height: 1;
}

.stat-unit {
  font-size: 1rem;
  font-weight: 500;
  color: #6b7280;
}

/* Content Card */
.content-card {
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 2rem;
}

/* Loading State */
.loading-state {
  text-align: center;
  padding: 3rem 0;
}

.loading-text {
  margin-top: 1rem;
  color: #6b7280;
}

/* Empty State */
.empty-state {
  text-align: center;
  padding: 3rem 0;
}

.empty-state i {
  font-size: 3rem;
  color: #e5e7eb;
  margin-bottom: 1rem;
}

.empty-state h5 {
  color: #1f2937;
  margin-bottom: 0.5rem;
}

.empty-state p {
  color: #6b7280;
  margin-bottom: 1.5rem;
}

/* Results Section */
.speedtest-results {
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  overflow: hidden;
}

.results-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 1.25rem;
  border-bottom: 1px solid #e5e7eb;
  background: #f9fafb;
}

.results-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  color: #1f2937;
}

.results-count {
  font-size: 0.875rem;
  color: #6b7280;
}

/* Test List */
.test-list {
  display: flex;
  flex-direction: column;
}

.test-item {
  border-bottom: 1px solid #e5e7eb;
  transition: all 0.2s;
}

.test-item:last-child {
  border-bottom: none;
}

.test-item:hover {
  background: #f9fafb;
}

.test-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 1.25rem;
  cursor: pointer;
  gap: 1rem;
}

.test-info {
  flex: 1;
  min-width: 0;
}

.test-time {
  font-size: 0.875rem;
  color: #6b7280;
  margin-bottom: 0.25rem;
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.test-server {
  font-weight: 600;
  color: #1f2937;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex-wrap: wrap;
}

.server-location {
  font-weight: 400;
  color: #6b7280;
}

.server-distance {
  font-size: 0.875rem;
  color: #9ca3af;
  padding: 0.125rem 0.5rem;
  background: #f3f4f6;
  border-radius: 4px;
}

/* Test Metrics */
.test-metrics {
  display: flex;
  gap: 1.5rem;
  align-items: center;
}

.metric {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-weight: 600;
  padding: 0.375rem 0.75rem;
  border-radius: 6px;
  font-size: 0.875rem;
}

.metric i {
  font-size: 0.875rem;
}

/* Speed Classes */
.speed-excellent {
  background: #d1fae5;
  color: #065f46;
}

.speed-good {
  background: #dbeafe;
  color: #1e40af;
}

.speed-fair {
  background: #fef3c7;
  color: #92400e;
}

.speed-poor {
  background: #fee2e2;
  color: #991b1b;
}

/* Latency Classes */
.latency-excellent {
  background: #d1fae5;
  color: #065f46;
}

.latency-good {
  background: #dbeafe;
  color: #1e40af;
}

.latency-fair {
  background: #fef3c7;
  color: #92400e;
}

.latency-poor {
  background: #fee2e2;
  color: #991b1b;
}

.test-toggle {
  color: #9ca3af;
  transition: transform 0.2s;
}

.test-item.expanded .test-toggle {
  transform: rotate(180deg);
}

/* Test Details */
.test-details {
  padding: 0 1.25rem 1.25rem;
  background: #f9fafb;
  border-top: 1px solid #e5e7eb;
}

.details-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(250px, 1fr));
  gap: 1.5rem;
  margin-top: 1rem;
}

.detail-section h6 {
  font-size: 0.875rem;
  font-weight: 600;
  color: #374151;
  margin-bottom: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.detail-row {
  display: flex;
  justify-content: space-between;
  padding: 0.5rem 0;
  border-bottom: 1px solid #e5e7eb;
}

.detail-row:last-child {
  border-bottom: none;
}

.detail-label {
  font-size: 0.875rem;
  color: #6b7280;
}

.detail-value {
  font-size: 0.875rem;
  color: #1f2937;
  font-weight: 500;
  font-family: monospace;
}

/* Responsive */
@media (max-width: 768px) {
  .stats-grid {
    grid-template-columns: repeat(2, 1fr);
  }
  
  .test-header {
    flex-direction: column;
    align-items: flex-start;
  }
  
  .test-metrics {
    width: 100%;
    justify-content: space-between;
  }
  
  .metric {
    padding: 0.25rem 0.5rem;
    font-size: 0.75rem;
  }
  
  .details-grid {
    grid-template-columns: 1fr;
  }
  
  .pending-test-card {
    flex-direction: column;
    text-align: center;
  }
  
  .pending-content {
    text-align: center;
  }
  
  .pending-time {
    justify-content: center;
  }
}

@media (max-width: 576px) {
  .stats-grid {
    grid-template-columns: 1fr;
  }
  
  .test-metrics {
    flex-wrap: wrap;
    gap: 0.5rem;
  }
  
  .server-location {
    display: block;
    width: 100%;
  }
}
</style>

<!-- Dark Mode Styles (unscoped to access ancestor data-bs-theme attribute) -->
<style>
html[data-bs-theme="dark"] .pending-queue-section {
  background: #1e293b;
  border-color: #334155;
}

html[data-bs-theme="dark"] .pending-queue-header {
  background: linear-gradient(135deg, #78350f 0%, #92400e 100%);
  border-bottom-color: #b45309;
}

html[data-bs-theme="dark"] .pending-queue-header h6 {
  color: #fef3c7;
}

html[data-bs-theme="dark"] .pending-queue-item {
  border-bottom-color: #334155;
}

html[data-bs-theme="dark"] .pending-queue-item:hover {
  background: #334155;
}

html[data-bs-theme="dark"] .pending-item-server {
  color: #f1f5f9;
}

html[data-bs-theme="dark"] .pending-item-meta {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .pending-item-expires {
  color: #fbbf24;
}

html[data-bs-theme="dark"] .pending-test-card {
  background: linear-gradient(135deg, #78350f 0%, #92400e 100%);
  border-color: #b45309;
}

html[data-bs-theme="dark"] .pending-icon {
  background: #1e293b;
  color: #fbbf24;
}

html[data-bs-theme="dark"] .pending-title {
  color: #fef3c7;
}

html[data-bs-theme="dark"] .pending-description {
  color: #fde68a;
}

html[data-bs-theme="dark"] .pending-description strong {
  color: #fef3c7;
}

html[data-bs-theme="dark"] .pending-time {
  color: #fef3c7;
}

html[data-bs-theme="dark"] .stat-card {
  background: #1e293b;
  border-color: #334155;
}

html[data-bs-theme="dark"] .stat-card:hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.3);
}

html[data-bs-theme="dark"] .stat-icon.download {
  background: rgba(59, 130, 246, 0.2);
}

html[data-bs-theme="dark"] .stat-icon.upload {
  background: rgba(16, 185, 129, 0.2);
}

html[data-bs-theme="dark"] .stat-icon.latency {
  background: rgba(245, 158, 11, 0.2);
}

html[data-bs-theme="dark"] .stat-icon.tests {
  background: rgba(139, 92, 246, 0.2);
}

html[data-bs-theme="dark"] .stat-label {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .stat-value {
  color: #f1f5f9;
}

html[data-bs-theme="dark"] .stat-unit {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .content-card {
  background: #1e293b;
  border-color: #334155;
}

html[data-bs-theme="dark"] .loading-text {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .empty-state i {
  color: #475569;
}

html[data-bs-theme="dark"] .empty-state h5 {
  color: #f1f5f9;
}

html[data-bs-theme="dark"] .empty-state p {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .speedtest-results {
  background: #1e293b;
  border-color: #334155;
}

html[data-bs-theme="dark"] .results-header {
  background: #0f172a;
  border-bottom-color: #334155;
}

html[data-bs-theme="dark"] .results-title {
  color: #f1f5f9;
}

html[data-bs-theme="dark"] .results-count {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .test-item {
  border-bottom-color: #334155;
}

html[data-bs-theme="dark"] .test-item:hover {
  background: #334155;
}

html[data-bs-theme="dark"] .test-time {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .test-server {
  color: #f1f5f9;
}

html[data-bs-theme="dark"] .server-location {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .server-distance {
  color: #94a3b8;
  background: #334155;
}

html[data-bs-theme="dark"] .test-toggle {
  color: #64748b;
}

html[data-bs-theme="dark"] .test-details {
  background: #0f172a;
  border-top-color: #334155;
}

html[data-bs-theme="dark"] .detail-section h6 {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .detail-row {
  border-bottom-color: #334155;
}

html[data-bs-theme="dark"] .detail-label {
  color: #94a3b8;
}

html[data-bs-theme="dark"] .detail-value {
  color: #f1f5f9;
}

/* Dark mode for speed/latency metric pills */
html[data-bs-theme="dark"] .speed-excellent {
  background: rgba(16, 185, 129, 0.2);
  color: #34d399;
}

html[data-bs-theme="dark"] .speed-good {
  background: rgba(59, 130, 246, 0.2);
  color: #60a5fa;
}

html[data-bs-theme="dark"] .speed-fair {
  background: rgba(245, 158, 11, 0.2);
  color: #fbbf24;
}

html[data-bs-theme="dark"] .speed-poor {
  background: rgba(239, 68, 68, 0.2);
  color: #f87171;
}

html[data-bs-theme="dark"] .latency-excellent {
  background: rgba(16, 185, 129, 0.2);
  color: #34d399;
}

html[data-bs-theme="dark"] .latency-good {
  background: rgba(59, 130, 246, 0.2);
  color: #60a5fa;
}

html[data-bs-theme="dark"] .latency-fair {
  background: rgba(245, 158, 11, 0.2);
  color: #fbbf24;
}

html[data-bs-theme="dark"] .latency-poor {
  background: rgba(239, 68, 68, 0.2);
  color: #f87171;
}
</style>