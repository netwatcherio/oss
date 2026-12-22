<script lang="ts" setup>
import {onMounted, reactive, computed} from "vue";
import Title from "@/components/Title.vue";
import core from "@/core";
import {Agent, Probe, ReverseProbeView, type InterfaceInfo, type Workspace} from "@/types";
import {AgentService, ProbeService, WorkspaceService} from "@/services/apiService";

const state = reactive({
  probes: [] as Probe[],
  reverseProbes: [] as ReverseProbeView[],
  workspace: {} as Workspace,
  ready: false,
  loading: true,
  agent: {} as Agent,
  agents: [] as Agent[],
  searchQuery: '',
  selectedType: 'all',
  // Modal state
  showProbeModal: false,
  selectedProbe: null as Probe | null,
  // Copy modal state
  showCopyModal: false,
  copySelectedProbes: [] as number[],
  copyDestAgents: [] as number[],
  copyMatchTargets: false,
  // Note: copied probes always inherit metadata.bidirectional from each source probe.
  // The destination probe can be edited after copy if that needs to change.
  copyLoading: false,
  copyResults: null as {
    created: number;
    skipped: number;
    errors: number;
    results: Array<{
      source_probe_id: number;
      dest_agent_id: number;
      new_probe_id?: number;
      skipped: boolean;
      skip_reason?: string;
      error?: string;
    }>;
  } | null,
  // Interface binding
  availableInterfaces: [] as InterfaceInfo[],
  editingInterface: '' as string,
  savingInterface: false,
  interfaceSaveSuccess: false,
  // Probe settings editing
  editInterval: 0,
  editTimeout: 0,
  editCount: 0,
  editDuration: 0,
  savingSettings: false,
  settingsSaveSuccess: false,
})

// Modal functions
function openProbeDetails(probe: Probe) {
  state.selectedProbe = probe;
  state.editingInterface = probe.bind_interface || '';
  state.interfaceSaveSuccess = false;
  // Initialize editable settings
  state.editInterval = probe.interval_sec;
  state.editTimeout = probe.timeout_sec;
  state.editCount = probe.count;
  state.editDuration = probe.duration_sec;
  state.settingsSaveSuccess = false;
  state.showProbeModal = true;
}

function closeProbeModal() {
  state.showProbeModal = false;
  state.selectedProbe = null;
}

function formatInterval(seconds: number): string {
  if (seconds < 60) return `${seconds}s`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`;
  return `${Math.floor(seconds / 3600)}h ${Math.floor((seconds % 3600) / 60)}m`;
}

function formatDate(dateStr: string): string {
  if (!dateStr) return 'N/A';
  return new Date(dateStr).toLocaleString();
}

function getDSCPName(dscp: number): string {
  const dscpNames: Record<number, string> = {
    0: 'Best Effort',
    46: 'Expedited Forwarding (EF)',
    34: 'AF41',
    26: 'AF31',
  };
  return dscpNames[dscp] || 'Unknown';
}

// Copy modal functions
function openCopyModal() {
  // Start with no probes selected - user must explicitly choose
  state.copySelectedProbes = [];
  state.copyDestAgents = [];
  state.copyMatchTargets = false;
  state.copyResults = null;
  state.showCopyModal = true;
}

function selectAllProbes() {
  state.copySelectedProbes = generalProbes.value.map(p => p.id);
}

function deselectAllProbes() {
  state.copySelectedProbes = [];
}

function closeCopyModal() {
  state.showCopyModal = false;
  state.copyResults = null;
}

function toggleProbeSelection(probeId: number) {
  const idx = state.copySelectedProbes.indexOf(probeId);
  if (idx >= 0) {
    state.copySelectedProbes.splice(idx, 1);
  } else {
    state.copySelectedProbes.push(probeId);
  }
}

function toggleAgentSelection(agentId: number) {
  const idx = state.copyDestAgents.indexOf(agentId);
  if (idx >= 0) {
    state.copyDestAgents.splice(idx, 1);
  } else {
    state.copyDestAgents.push(agentId);
  }
}

function isProbeSelected(probeId: number): boolean {
  return state.copySelectedProbes.includes(probeId);
}

function isAgentSelected(agentId: number): boolean {
  return state.copyDestAgents.includes(agentId);
}

// Get other agents (exclude current agent)
const otherAgents = computed(() => {
  return state.agents.filter(a => a.id !== state.agent.id);
});

async function executeCopy() {
  if (state.copySelectedProbes.length === 0 || state.copyDestAgents.length === 0) {
    return;
  }

  state.copyLoading = true;
  state.copyResults = null;

  try {
    const result = await ProbeService.copy(state.workspace.id, {
      source_agent_id: state.agent.id,
      dest_agent_ids: state.copyDestAgents,
      probe_ids: state.copySelectedProbes,
      match_targets: state.copyMatchTargets
    });
    state.copyResults = result;
  } catch (error) {
    console.error('Copy failed:', error);
    state.copyResults = {
      created: 0,
      skipped: 0,
      errors: 1,
      results: []
    };
  } finally {
    state.copyLoading = false;
  }
}


// todo load other

const router = core.router()

onMounted(async () => {
  let agentID = router.currentRoute.value.params["aID"] as string
  let workspaceID = router.currentRoute.value.params["wID"] as string
  if (!agentID || !workspaceID) return

  WorkspaceService.get(workspaceID).then(res => {
    state.workspace = res as Workspace
  })
  AgentService.get(workspaceID, agentID).then(res => {
    state.agent = res as Agent
  })

  AgentService.list(workspaceID).then(res => {
    state.agents = res.data as Agent[]
  })

  ProbeService.list(workspaceID, agentID).then(res => {
    state.probes = res as Probe[] || [];
  })

  // Fetch reverse probes (other agents' AGENT probes targeting this one).
  // Loaded in parallel — failure here must not block the owned list.
  ProbeService.listReverse(workspaceID, agentID).then(res => {
    state.reverseProbes = (res as ReverseProbeView[]) || [];

    // ?selected={probeId} auto-open: when a user follows a reverse-probe link
    // to another agent's ProbesEdit page, that agent's page may bounce back
    // here with a probeId in the query string to deep-link into the modal.
    const selectedIdRaw = router.currentRoute.value.query["selected"];
    const selectedId = selectedIdRaw ? Number(selectedIdRaw) : NaN;
    if (Number.isFinite(selectedId) && selectedId > 0) {
      const target = state.probes.find(p => p.id === selectedId);
      if (target) {
        openProbeDetails(target);
      }
    }
  })

  // Fetch available interfaces from NETINFO
  try {
    const netinfoResponse = await ProbeService.netInfo(workspaceID, agentID);
    const payload = (netinfoResponse as any)?.payload;
    if (payload?.interfaces && Array.isArray(payload.interfaces)) {
      state.availableInterfaces = payload.interfaces.filter(
        (iface: InterfaceInfo) => iface.type !== 'loopback' && iface.ipv4 && iface.ipv4.length > 0
      );
    }
  } catch (err) {
    console.debug('Could not fetch NETINFO interfaces:', err);
  }


  try {

    state.ready = true;
    state.loading = false;
  } catch (error) {
    console.error('Error loading data:', error);
    state.loading = false;
  }
})

// Helper functions
function getProbeTypeLabel(probe: Probe): string {
  /*if (probe.type === 'RPERF' && probe.config?.server) {
    return 'RPERF SERVER';
  }
  if (probe.type === 'TRAFFICSIM' && probe.config?.server) {
    return 'TRAFFIC SIM SERVER';
  }*/
  return probe.type;
}

function getProbeIcon(probe: Probe): string {
  switch (probe.type) {
    case 'SYSINFO': return 'bi bi-cpu';
    case 'NETINFO': return 'bi bi-diagram-3';
    case 'MTR': return 'bi bi-signpost-split';
    case 'PING': return 'bi bi-broadcast';
    /*case 'RPERF': return probe.config?.server ? 'bi bi-server' : 'bi bi-speedometer2';
    case 'TRAFFICSIM': return probe.config?.server ? 'bi bi-broadcast-pin' : 'bi bi-graph-up';*/
    case 'SPEEDTEST': return 'bi bi-speedometer2';
    case 'SPEEDTEST_SERVERS': return 'bi bi-list-check';
    case 'DNS': return 'bi bi-globe2';
    default: return 'bi bi-box';
  }
}

function getProbeColor(probe: Probe): string {
  switch (probe.type) {
    case 'SYSINFO':
    case 'NETINFO': return 'blue';
    case 'SPEEDTEST':
    case 'SPEEDTEST_SERVERS': return 'teal';
    case 'MTR': return 'cyan';
    case 'PING': return 'green';
    case 'DNS': return 'purple';
    /*case 'RPERF': return probe.config?.server ? 'purple' : 'orange';
    case 'TRAFFICSIM': return probe.config?.server ? 'indigo' : 'red';*/
    default: return 'gray';
  }
}

function getProbeDescription(probe: Probe): string {
  switch (probe.type) {
    case 'SYSINFO': return 'System information monitoring';
    case 'NETINFO': return 'Network interface monitoring';
    case 'SPEEDTEST': return 'Network speed testing';
    case 'SPEEDTEST_SERVERS': return 'Speed test server discovery';
    case 'MTR': return 'Multi-hop network trace';
    case 'PING': return 'Network latency monitoring';
    case 'DNS': return 'DNS resolution monitoring';
   /* case 'RPERF':
      return probe.config?.server ? 'Performance test server' : 'Network performance testing';
    case 'TRAFFICSIM':
      return probe.config?.server ? 'Traffic simulation server' : 'Network traffic simulation';*/
    default: return 'Custom probe monitoring';
  }
}

interface TargetInfo {
  type: 'agent' | 'group' | 'literal';
  label: string;
  value: string;
  icon: string;
}

function getTargetInfos(probe: Probe): TargetInfo[] {
  if (!probe.targets || probe.targets.length === 0) return [];

  const results: TargetInfo[] = [];

  for (const t of probe.targets) {
    if (t.agent_id && t.agent_id !== 0) {
      // Agent target
      results.push({
        type: 'agent',
        label: 'Agent',
        value: getAgentName(t.agent_id),
        icon: 'bi bi-cpu'
      });
    } else if (t.group_id && t.group_id !== 0) {
      // Group target
      results.push({
        type: 'group',
        label: 'Group',
        value: `Group #${t.group_id}`,
        icon: 'bi bi-collection'
      });
    } else if (t.target) {
      // Literal target (IP/host)
      results.push({
        type: 'literal',
        label: 'Target',
        value: t.target,
        icon: 'bi bi-bullseye'
      });
    }
  }

  return results;
}

function hasTargets(probe: Probe): boolean {
  return probe.targets && probe.targets.length > 0;
}

function truncateText(text: string, maxLength: number = 24): string {
  if (text.length <= maxLength) return text;
  return text.substring(0, maxLength - 1) + '…';
}

function isBuiltInProbe(probe: Probe): boolean {
  return ['SYSINFO', 'NETINFO', 'SPEEDTEST', 'SPEEDTEST_SERVERS'].includes(probe.type);
}

function isServerProbe(probe: Probe): boolean {
  return (probe.type === 'RPERF' || probe.type === 'TRAFFICSIM') && probe?.server;
}

function canDeleteProbe(probe: Probe): boolean {
  return !isBuiltInProbe(probe) && !isServerProbe(probe);
}

function getAgentName(id: number): string {
  if (!id || id == 0) return 'Unknown';
  const agent = state.agents.find(a => a.id == id);
  return agent?.name || 'Unknown Agent';
}
/*
function getGroupName(id: string): string {
  if (!id || id === '000000000000000000000000') return 'Unknown';
  const group = state.agentGroups.find(g => g.id === id);
  return group?.name || 'Unknown Group';
}*/

// Computed properties
const probeTypes = computed(() => {
  const types = new Set(state.probes.map(p => getProbeTypeLabel(p)));
  return ['all', ...Array.from(types)];
});

const filteredProbes = computed(() => {
  let filtered = state.probes;

  // Filter by type
  if (state.selectedType !== 'all') {
    filtered = filtered.filter(p => getProbeTypeLabel(p) === state.selectedType);
  }

  // Filter by search
  /*if (state.searchQuery) {
    const query = state.searchQuery.toLowerCase();
    filtered = filtered.filter(p => {
      const type = getProbeTypeLabel(p).toLowerCase();
      const target = p.config?.target?.[0]?.target?.toLowerCase() || '';
      const agentName = getAgentName(p.config?.target?.[0]?.agent || '').toLowerCase();
      return type.includes(query) || target.includes(query) || agentName.includes(query);
    });
  }*/

  return filtered;
});

// Categorized probes
const builtInProbes = computed(() => {
  return filteredProbes.value.filter(p =>
      ['SYSINFO', 'NETINFO', 'SPEEDTEST', 'SPEEDTEST_SERVERS'].includes(p.type)
  );
});

const serverProbes = computed(() => {
  return filteredProbes.value.filter(p => {
    /*return (p.type === 'RPERF' && p.config?.server) ||
        (p.type === 'TRAFFICSIM' && p.config?.server);*/
  });
});

const generalProbes = computed(() => {
  return filteredProbes.value.filter(p => {
    if (['SYSINFO', 'NETINFO', 'SPEEDTEST', 'SPEEDTEST_SERVERS'].includes(p.type)) {
      return false;
    }
    /*if ((p.type === 'RPERF' && p.config?.server) ||
        (p.type === 'TRAFFICSIM' && p.config?.server)) {
      return false;
    }*/
    return true;
  });
});

// Check if any selected probes are AGENT type (for the bidirectional note)
const hasSelectedAgentProbes = computed(() => {
  return state.copySelectedProbes.some(probeId => {
    const probe = state.probes.find(p => p.id === probeId);
    return probe?.type === 'AGENT';
  });
});

// Save interface binding change
async function saveInterfaceBinding() {
  if (!state.selectedProbe) return;
  state.savingInterface = true;
  state.interfaceSaveSuccess = false;

  try {
    await ProbeService.update(
      state.workspace.id,
      state.agent.id,
      state.selectedProbe.id,
      { bind_interface: state.editingInterface || '' }
    );

    // Update local probe state
    state.selectedProbe!.bind_interface = state.editingInterface || undefined;
    const idx = state.probes.findIndex(p => p.id === state.selectedProbe?.id);
    if (idx >= 0) {
      state.probes[idx].bind_interface = state.editingInterface || undefined;
    }

    state.interfaceSaveSuccess = true;
  } catch (error) {
    console.error('Failed to update interface binding:', error);
  } finally {
    state.savingInterface = false;
  }
}

// Check if any settings have changed
function hasSettingsChanges(): boolean {
  if (!state.selectedProbe) return false;
  return (
    state.editInterval !== state.selectedProbe.interval_sec ||
    state.editTimeout !== state.selectedProbe.timeout_sec ||
    state.editCount !== state.selectedProbe.count ||
    state.editDuration !== state.selectedProbe.duration_sec
  );
}

// Save probe settings (interval, timeout, count, duration)
async function saveProbeSettings() {
  if (!state.selectedProbe || !hasSettingsChanges()) return;
  state.savingSettings = true;
  state.settingsSaveSuccess = false;

  try {
    const updates: Record<string, any> = {};
    if (state.editInterval !== state.selectedProbe.interval_sec) {
      updates.interval_sec = state.editInterval;
    }
    if (state.editTimeout !== state.selectedProbe.timeout_sec) {
      updates.timeout_sec = state.editTimeout;
    }
    if (state.editCount !== state.selectedProbe.count) {
      updates.count = state.editCount;
    }
    if (state.editDuration !== state.selectedProbe.duration_sec) {
      updates.duration_sec = state.editDuration;
    }

    await ProbeService.update(
      state.workspace.id,
      state.agent.id,
      state.selectedProbe.id,
      updates
    );

    // Update local state
    state.selectedProbe!.interval_sec = state.editInterval;
    state.selectedProbe!.timeout_sec = state.editTimeout;
    state.selectedProbe!.count = state.editCount;
    state.selectedProbe!.duration_sec = state.editDuration;
    const idx = state.probes.findIndex(p => p.id === state.selectedProbe?.id);
    if (idx >= 0) {
      state.probes[idx].interval_sec = state.editInterval;
      state.probes[idx].timeout_sec = state.editTimeout;
      state.probes[idx].count = state.editCount;
      state.probes[idx].duration_sec = state.editDuration;
    }

    state.settingsSaveSuccess = true;
  } catch (error) {
    console.error('Failed to update probe settings:', error);
  } finally {
    state.savingSettings = false;
  }
}
</script>

<template>
  <div class="container-fluid">
    <Title
        title="Manage Probes"
        subtitle="Configure monitoring probes for this agent"
        :history="[
        {title: 'workspaces', link: '/workspaces'},
        {title: state.workspace.name || 'Loading...', link: `/workspaces/${state.workspace.id}`},
        {title: state.agent.name || 'Loading...', link: `/workspaces/${state.workspace.id}/agents/${state.agent.id}`}
      ]">
      <div class="d-flex gap-2">
        <button @click="openCopyModal" class="btn btn-outline-secondary" :class="{'disabled': state.loading || generalProbes.length === 0}">
          <i class="bi bi-copy"></i>&nbsp;Copy to Agents
        </button>
        <router-link :to="`/workspaces/${state.workspace.id}/agents/${state.agent.id}/probes/new`" class="btn btn-primary" :class="{'disabled': state.loading}">
          <i class="bi bi-plus-lg"></i>&nbsp;Add Probe
        </router-link>
      </div>
    </Title>

    <!-- Main Content Container - Always visible -->

    <div class="content-wrapper">
      <!-- Filters Section - Always show structure -->
      <div class="filters-section">
        <div class="filters-row">
          <div class="search-box">
            <i class="bi bi-search search-icon"></i>
            <input
                v-model="state.searchQuery"
                type="text"
                class="form-control search-input"
                placeholder="Search probes by type, target, or agent..."
                :disabled="state.loading"
            >
          </div>

          <div class="type-filter">
            <select v-model="state.selectedType" class="form-select" :disabled="state.loading">
              <option value="all">All Types</option>
              <option v-for="type in probeTypes.slice(1)" :key="type" :value="type">
                {{ type }}
              </option>
            </select>
          </div>
        </div>

        <div class="stats-row">
          <div class="stat-chip" :class="{'loading': state.loading}">
            <i class="bi bi-box"></i>
            <span v-if="state.loading" class="skeleton-text">-- Total</span>
            <span v-else>{{ filteredProbes.length }} Total Probes</span>
          </div>
          <div class="stat-chip" :class="{'loading': state.loading}">
            <i class="bi bi-gear"></i>
            <span v-if="state.loading" class="skeleton-text">-- Built-in</span>
            <span v-else>{{ builtInProbes.length }} Built-in</span>
          </div>
          <div class="stat-chip" :class="{'loading': state.loading}">
            <i class="bi bi-server"></i>
            <span v-if="state.loading" class="skeleton-text">-- Servers</span>
            <span v-else>{{ serverProbes.length }} Servers</span>
          </div>
          <div class="stat-chip" :class="{'loading': state.loading}">
            <i class="bi bi-boxes"></i>
            <span v-if="state.loading" class="skeleton-text">-- General</span>
            <span v-else>{{ generalProbes.length }} General</span>
          </div>
        </div>
      </div>

      <!-- Loading State -->
      <div v-if="state.loading" class="probes-container">
        <!-- Built-in Section Skeleton -->
        <div class="probe-section">
          <h6 class="section-title">
            <i class="bi bi-gear"></i>
            Built-in
          </h6>
          <div class="probes-grid">
            <div v-for="i in 2" :key="`built-in-skeleton-${i}`" class="probe-card skeleton">
              <div class="probe-header">
                <div class="probe-icon skeleton-box"></div>
                <div class="probe-info">
                  <div class="skeleton-text probe-type-skeleton"></div>
                  <div class="skeleton-text probe-desc-skeleton"></div>
                </div>
                <div class="skeleton-badge"></div>
              </div>
            </div>
          </div>
        </div>

        <!-- General Section Skeleton -->
        <div class="probe-section">
          <h6 class="section-title">
            <i class="bi bi-boxes"></i>
            Probes
          </h6>
          <div class="probes-grid">
            <div v-for="i in 3" :key="`general-skeleton-${i}`" class="probe-card skeleton">
              <div class="probe-header">
                <div class="probe-icon skeleton-box"></div>
                <div class="probe-info">
                  <div class="skeleton-text probe-type-skeleton"></div>
                  <div class="skeleton-text probe-desc-skeleton"></div>
                  <div class="probe-target">
                    <span class="skeleton-text target-skeleton"></span>
                  </div>
                </div>
                <div class="skeleton-action"></div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- Empty State -->
      <div v-else-if="state.probes.length === 0" class="empty-state-card">
        <div class="empty-state">
          <i class="bi bi-box"></i>
          <h5>No Probes Configured</h5>
          <p>Add probes to start monitoring this agent's performance and connectivity.</p>
          <router-link :to="`/probe/${state.agent.id}/new`" class="btn btn-primary">
            <i class="bi bi-plus-lg"></i> Add First Probe
          </router-link>
        </div>
      </div>

      <!-- No Results State -->
      <div v-else-if="filteredProbes.length === 0" class="empty-state-card">
        <div class="empty-state">
          <i class="bi bi-search"></i>
          <h5>No Probes Found</h5>
          <p>Try adjusting your search or filter criteria.</p>
          <button @click="state.searchQuery = ''; state.selectedType = 'all'" class="btn btn-outline-primary">
            Clear Filters
          </button>
        </div>
      </div>

      <!-- Actual Probes List -->
      <div v-else class="probes-container">
        <!-- Built-in/Agent Probes -->
        <div v-if="builtInProbes.length > 0" class="probe-section">
          <h6 class="section-title">
            <i class="bi bi-gear"></i>
            Built-in
            <span class="section-count">{{ builtInProbes.length }}</span>
          </h6>
          <div class="probes-grid">
            <div v-for="probe in builtInProbes" :key="probe.id" class="probe-card built-in">
              <div class="probe-header">
                <div class="probe-icon" :class="`icon-${getProbeColor(probe)}`">
                  <i :class="getProbeIcon(probe)"></i>
                </div>
                <div class="probe-info">
                  <h6 class="probe-type">{{ getProbeTypeLabel(probe) }}</h6>
                  <p class="probe-description">{{ getProbeDescription(probe) }}</p>
                </div>
                <div class="probe-badge">
                  <span class="badge badge-secondary">
                    <i class="bi bi-lock"></i>
                    System
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- Server/Collector Probes -->
        <div v-if="serverProbes.length > 0" class="probe-section">
          <h6 class="section-title">
            <i class="bi bi-server"></i>
            Servers & Collectors
            <span class="section-count">{{ serverProbes.length }}</span>
          </h6>
          <div class="probes-grid">
            <div v-for="probe in serverProbes" :key="probe.id" class="probe-card server">
              <div class="probe-header">
                <div class="probe-icon" :class="`icon-${getProbeColor(probe)}`">
                  <i :class="getProbeIcon(probe)"></i>
                </div>
                <div class="probe-info">
                  <h6 class="probe-type">{{ getProbeTypeLabel(probe) }}</h6>
                  <p class="probe-description">{{ getProbeDescription(probe) }}</p>
                  <div v-if="probe.config?.port" class="probe-target">
                    <i class="bi bi-ethernet"></i>
                    <span class="target-label">Port:</span>
                    <span class="target-value">{{ probe.config.port }}</span>
                  </div>
                </div>
                <div class="probe-badge">
                  <span class="badge badge-primary">
                    <i class="bi bi-broadcast-pin"></i>
                    Server
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- General Probes -->
        <div v-if="generalProbes.length > 0" class="probe-section">
          <h6 class="section-title">
            <i class="bi bi-boxes"></i>
            Probes
            <span class="section-count">{{ generalProbes.length }}</span>
          </h6>
          <div class="probes-grid">
            <div v-for="probe in generalProbes" :key="probe.id" class="probe-card" @click="openProbeDetails(probe)">
              <div class="probe-header">
                <div class="probe-icon" :class="`icon-${getProbeColor(probe)}`">
                  <i :class="getProbeIcon(probe)"></i>
                </div>
                <div class="probe-info">
                  <h6 class="probe-type">{{ getProbeTypeLabel(probe) }}</h6>
                  <p class="probe-description">{{ getProbeDescription(probe) }}</p>
                  <!-- Target display section -->
                  <div v-if="hasTargets(probe)" class="probe-targets">
                    <div
                      v-for="(targetInfo, idx) in getTargetInfos(probe).slice(0, 2)"
                      :key="idx"
                      class="target-pill"
                      :class="`target-${targetInfo.type}`"
                      :title="targetInfo.value"
                    >
                      <i :class="targetInfo.icon"></i>
                      <span class="target-type">{{ targetInfo.label }}:</span>
                      <span class="target-text">{{ truncateText(targetInfo.value) }}</span>
                    </div>
                    <div v-if="getTargetInfos(probe).length > 2" class="target-pill target-more">
                      +{{ getTargetInfos(probe).length - 2 }} more
                    </div>
                  </div>
                </div>
                <div class="probe-actions">
                  <button
                    class="probe-action info"
                    title="View details" aria-label="View details"
                    @click.stop="openProbeDetails(probe)"
                  >
                    <i class="bi bi-info-circle"></i>
                  </button>
                  <button
                      class="probe-action delete"
                      title="View & delete probe" aria-label="View & delete probe"
                      @click.stop="openProbeDetails(probe)"
                  >
                    <i class="bi bi-trash"></i>
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- REVERSE PROBES: AGENT-type probes owned by OTHER agents targeting
             this one. Read-only here — the "Edit on Agent X" button jumps to
             the owning agent's edit page with the probe pre-selected. -->
        <div v-if="state.reverseProbes.length > 0" class="probe-section reverse-probes-section">
          <h6 class="section-title">
            <i class="bi bi-link-45deg"></i>
            Probes Targeting This Agent
            <span class="section-count">{{ state.reverseProbes.length }}</span>
          </h6>
          <p class="section-subtitle text-muted">
            Configured on other agents in this workspace. Edit or remove them from the owning agent.
          </p>
          <div class="probes-grid">
            <div
              v-for="rv in state.reverseProbes"
              :key="rv.probe.id"
              class="probe-card reverse-probe-card"
            >
              <div class="probe-header">
                <div class="probe-icon icon-info">
                  <i class="bi bi-link-45deg"></i>
                </div>
                <div class="probe-info">
                  <h6 class="probe-type">{{ rv.probe.type }}</h6>
                  <p class="probe-description">
                    <span class="reverse-owner-label">Configured on</span>
                    <strong>{{ rv.owner_agent_name }}</strong>
                    <span
                      class="badge ms-2"
                      :class="rv.bidirectional ? 'bg-info' : 'bg-secondary'"
                    >
                      <i :class="rv.bidirectional ? 'bi bi-arrow-left-right' : 'bi bi-arrow-right'"></i>
                      {{ rv.bidirectional ? 'Bidirectional' : 'One-way' }}
                    </span>
                  </p>
                </div>
                <div class="probe-actions">
                  <router-link
                    :to="`/workspaces/${rv.owner_workspace_id}/agents/${rv.owner_agent_id}/probes/edit?selected=${rv.probe.id}`"
                    class="probe-action owner-link"
                    title="Edit on owning agent"
                  >
                    <i class="bi bi-box-arrow-up-right"></i>
                  </router-link>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>

    <!-- Probe Details Modal -->
    <Teleport to="body">
      <div v-if="state.showProbeModal && state.selectedProbe" class="modal-backdrop" @click="closeProbeModal">
        <div class="modal-dialog" @click.stop>
          <div class="modal-header">
            <div class="modal-title-row">
              <div class="modal-icon" :class="`icon-${getProbeColor(state.selectedProbe)}`">
                <i :class="getProbeIcon(state.selectedProbe)"></i>
              </div>
              <div>
                <h5 class="modal-title">{{ getProbeTypeLabel(state.selectedProbe) }}</h5>
                <p class="modal-subtitle">{{ getProbeDescription(state.selectedProbe) }}</p>
              </div>
            </div>
            <button class="modal-close" @click="closeProbeModal">
              <i class="bi bi-x-lg"></i>
            </button>
          </div>
          
          <div class="modal-body">

            <!-- Configuration Details (editable for non-built-in probes) -->
            <div class="detail-section">
              <h6 class="detail-label">Configuration</h6>

              <!-- Editable settings for PING, MTR, DNS etc -->
              <div v-if="!isBuiltInProbe(state.selectedProbe) && state.selectedProbe.type !== 'AGENT'" class="settings-form">
                <!-- Interval (hidden for PING — runs continuously, cadence = packet count × 1s) -->
                <div class="setting-row" v-if="state.selectedProbe.type !== 'PING'">
                  <label class="setting-label" for="editInterval">
                    <i class="bi bi-clock me-1"></i>Interval
                  </label>
                  <div class="setting-input">
                    <input
                        id="editInterval"
                        v-model.number="state.editInterval"
                        class="form-control form-control-sm"
                        type="number"
                        min="10"
                        max="3600"
                        :disabled="state.savingSettings"
                    >
                    <span class="setting-unit">sec</span>
                  </div>
                </div>

                <!-- Timeout -->
                <div class="setting-row">
                  <label class="setting-label" for="editTimeout">
                    <i class="bi bi-hourglass-split me-1"></i>Timeout
                  </label>
                  <div class="setting-input">
                    <input
                        id="editTimeout"
                        v-model.number="state.editTimeout"
                        class="form-control form-control-sm"
                        type="number"
                        min="5"
                        max="300"
                        :disabled="state.savingSettings"
                    >
                    <span class="setting-unit">sec</span>
                  </div>
                </div>

                <!-- Count (PING, MTR) -->
                <div class="setting-row" v-if="['PING', 'MTR'].includes(state.selectedProbe.type)">
                  <label class="setting-label" for="editCount">
                    <i class="bi bi-hash me-1"></i>Packet Count
                  </label>
                  <div class="setting-input">
                    <input
                        id="editCount"
                        v-model.number="state.editCount"
                        class="form-control form-control-sm"
                        type="number"
                        min="1"
                        max="100"
                        :disabled="state.savingSettings"
                    >
                    <span class="setting-unit">pkts</span>
                  </div>
                </div>

                <!-- Save button -->
                <div class="setting-actions">
                  <button
                      class="btn btn-sm btn-primary"
                      :disabled="state.savingSettings || !hasSettingsChanges()"
                      @click="saveProbeSettings"
                  >
                    <i v-if="state.savingSettings" class="bi bi-arrow-repeat spin-animation me-1"></i>
                    <i v-else class="bi bi-check-lg me-1"></i>
                    {{ state.savingSettings ? 'Saving...' : 'Save Settings' }}
                  </button>
                  <small v-if="state.settingsSaveSuccess" class="text-success ms-2">
                    <i class="bi bi-check-circle me-1"></i>Settings updated — agent will apply on next cycle
                  </small>
                </div>
              </div>

              <!-- Read-only display for built-in and AGENT probes -->
              <div v-else class="detail-grid">
                <div class="detail-item">
                  <span class="detail-key">Interval</span>
                  <span class="detail-value">{{ formatInterval(state.selectedProbe.interval_sec) }}</span>
                </div>
                <div class="detail-item">
                  <span class="detail-key">Timeout</span>
                  <span class="detail-value">{{ state.selectedProbe.timeout_sec }}s</span>
                </div>
                <div v-if="state.selectedProbe.count" class="detail-item">
                  <span class="detail-key">Count</span>
                  <span class="detail-value">{{ state.selectedProbe.count }}</span>
                </div>
                <div v-if="state.selectedProbe.duration_sec" class="detail-item">
                  <span class="detail-key">Duration</span>
                  <span class="detail-value">{{ state.selectedProbe.duration_sec }}s</span>
                </div>
              </div>
            </div>

              <!-- DNS Configuration (only for DNS probes) -->
              <div v-if="state.selectedProbe.type === 'DNS' && state.selectedProbe.metadata" class="detail-section">
                <h6 class="detail-label">DNS Configuration</h6>
                <div class="detail-grid">
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).record_type">
                    <span class="detail-key">Record Type</span>
                    <span class="detail-value mono">{{ (state.selectedProbe.metadata as any).record_type }}</span>
                  </div>
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).dns_server">
                    <span class="detail-key">Resolver</span>
                    <span class="detail-value mono">{{ (state.selectedProbe.metadata as any).dns_server }}</span>
                  </div>
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).protocol">
                    <span class="detail-key">Protocol</span>
                    <span class="detail-value">{{ ((state.selectedProbe.metadata as any).protocol || '').toUpperCase() }}</span>
                  </div>
                </div>
              </div>

              <!-- TrafficSim/VoIP Configuration (for AGENT probes - applies to child TRAFFICSIM probes) -->
              <div v-if="state.selectedProbe.type === 'AGENT' && state.selectedProbe.metadata" class="detail-section">
                <h6 class="detail-label">
                  <i class="bi bi-broadcast me-2"></i>Traffic Simulation Settings
                </h6>
                <div class="detail-grid" v-if="(state.selectedProbe.metadata as any).trafficsim">
                  <div class="detail-item">
                    <span class="detail-key">Mode</span>
                    <span class="detail-value">
                      <span v-if="(state.selectedProbe.metadata as any).trafficsim.voip_mode" class="badge bg-success">
                        <i class="bi bi-telephone me-1"></i>VoIP (G.711)
                      </span>
                      <span v-else class="badge bg-secondary">
                        <i class="bi bi-arrow-left-right me-1"></i>Standard UDP
                      </span>
                    </span>
                  </div>
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).trafficsim.dscp">
                    <span class="detail-key">DSCP</span>
                    <span class="detail-value mono">
                      {{ getDSCPName((state.selectedProbe.metadata as any).trafficsim.dscp) }}
                      ({{ (state.selectedProbe.metadata as any).trafficsim.dscp }})
                    </span>
                  </div>
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).trafficsim.voip_mode">
                    <span class="detail-key">Interval</span>
                    <span class="detail-value mono">
                      {{ (state.selectedProbe.metadata as any).trafficsim.interval_ms }}ms
                      ({{ Math.round(1000 / ((state.selectedProbe.metadata as any).trafficsim.interval_ms || 1000)) }} pps)
                    </span>
                  </div>
                  <div class="detail-item" v-if="(state.selectedProbe.metadata as any).trafficsim.voip_mode">
                    <span class="detail-key">Payload</span>
                    <span class="detail-value mono">
                      {{ (state.selectedProbe.metadata as any).trafficsim.payload_size || 'Variable' }} bytes
                    </span>
                  </div>
                  <div class="detail-item">
                    <span class="detail-key">Bidirectional</span>
                    <span class="detail-value">
                      <span v-if="(state.selectedProbe.metadata as any).trafficsim.bidirectional" class="badge bg-info">
                        <i class="bi bi-arrow-left-right me-1"></i>Enabled
                      </span>
                      <span v-else class="badge bg-secondary">
                        Disabled
                      </span>
                    </span>
                  </div>
                </div>
                <div v-else class="text-muted small">
                  <i class="bi bi-info-circle me-1"></i>
                  Default TrafficSim settings will be used (1 second interval, no VoIP simulation).
                </div>
              </div>

              <!-- Targets -->
            <div v-if="hasTargets(state.selectedProbe)" class="detail-section">
              <h6 class="detail-label">Targets ({{ state.selectedProbe.targets.length }})</h6>
              <div class="targets-list">
                <div 
                  v-for="(targetInfo, idx) in getTargetInfos(state.selectedProbe)" 
                  :key="idx" 
                  class="target-row"
                  :class="`target-${targetInfo.type}`"
                >
                  <i :class="targetInfo.icon"></i>
                  <span class="target-label-modal">{{ targetInfo.label }}</span>
                  <span class="target-value-modal">{{ targetInfo.value }}</span>
                </div>
              </div>
            </div>

            <!-- Interface Binding (editable) -->
            <div v-if="state.selectedProbe && !isBuiltInProbe(state.selectedProbe)" class="detail-section">
              <h6 class="detail-label">Network Interface</h6>
              <div class="interface-edit-row">
                <select
                    v-model="state.editingInterface"
                    class="form-select form-select-sm"
                    :disabled="state.savingInterface"
                >
                  <option value="">Default (OS Auto)</option>
                  <option
                      v-for="iface in state.availableInterfaces"
                      :key="iface.name"
                      :value="iface.name"
                  >
                    {{ iface.name }} — {{ iface.ipv4?.[0]?.split('/')[0] || 'No IP' }}
                    <template v-if="iface.is_default"> (default)</template>
                  </option>
                </select>
                <button
                    class="btn btn-sm btn-primary ms-2"
                    :disabled="state.savingInterface || state.editingInterface === (state.selectedProbe.bind_interface || '')"
                    @click="saveInterfaceBinding"
                >
                  <i v-if="state.savingInterface" class="bi bi-arrow-repeat spin-animation"></i>
                  <i v-else class="bi bi-check-lg"></i>
                </button>
              </div>
              <small v-if="state.interfaceSaveSuccess" class="text-success">
                <i class="bi bi-check-circle me-1"></i>Interface binding updated — agent will apply on next cycle
              </small>
              <small v-else-if="state.availableInterfaces.length === 0" class="text-warning">
                <i class="bi bi-info-circle me-1"></i>No interfaces detected
              </small>
              <small v-else class="text-muted">
                Bind this probe to a specific network interface
              </small>
            </div>

            <!-- Timestamps -->
            <div class="detail-section">
              <h6 class="detail-label">Timestamps</h6>
              <div class="detail-grid">
                <div class="detail-item">
                  <span class="detail-key">Created</span>
                  <span class="detail-value">{{ formatDate(state.selectedProbe.created_at) }}</span>
                </div>
                <div class="detail-item">
                  <span class="detail-key">Updated</span>
                  <span class="detail-value">{{ formatDate(state.selectedProbe.updated_at) }}</span>
                </div>
              </div>
            </div>

            <!-- Probe ID -->
            <div class="detail-section">
              <div class="detail-item">
                <span class="detail-key">Probe ID</span>
                <span class="detail-value mono">{{ state.selectedProbe.id }}</span>
              </div>
            </div>
          </div>

          <div class="modal-footer">
            <router-link
                :to="`/workspaces/${state.workspace.id}/agents/${state.agent.id}/probes/${state.selectedProbe.id}/delete`"
                class="btn btn-outline-danger"
            >
              <i class="bi bi-trash"></i> Delete Probe
            </router-link>
            <button class="btn btn-secondary" @click="closeProbeModal">Close</button>
          </div>
        </div>
      </div>
    </Teleport>

    <!-- Copy to Agents Modal -->
    <Teleport to="body">
      <div v-if="state.showCopyModal" class="modal-backdrop" @click="closeCopyModal">
        <div class="modal-dialog copy-modal" @click.stop>
          <div class="modal-header">
            <div class="modal-title-row">
              <div class="modal-icon icon-blue">
                <i class="bi bi-copy"></i>
              </div>
              <div>
                <h5 class="modal-title">Copy Probes to Other Agents</h5>
                <p class="modal-subtitle">Select probes and destination agents</p>
              </div>
            </div>
            <button class="modal-close" @click="closeCopyModal">
              <i class="bi bi-x-lg"></i>
            </button>
          </div>
          
          <div class="modal-body">
            <!-- Results Display (shown after copy) -->
            <div v-if="state.copyResults" class="copy-results">
              <div class="results-summary">
                <div class="result-stat success" v-if="state.copyResults.created > 0">
                  <i class="bi bi-check-circle-fill"></i>
                  <span>{{ state.copyResults.created }} Created</span>
                </div>
                <div class="result-stat warning" v-if="state.copyResults.skipped > 0">
                  <i class="bi bi-dash-circle-fill"></i>
                  <span>{{ state.copyResults.skipped }} Skipped (duplicates)</span>
                </div>
                <div class="result-stat error" v-if="state.copyResults.errors > 0">
                  <i class="bi bi-x-circle-fill"></i>
                  <span>{{ state.copyResults.errors }} Errors</span>
                </div>
              </div>
              
              <button class="btn btn-primary w-100 mt-3" @click="closeCopyModal">
                Done
              </button>
            </div>

            <!-- Selection Form (shown before copy) -->
            <div v-else class="copy-form">
              <!-- Probe Selection -->
              <div class="selection-section">
                <h6 class="section-label">
                  <i class="bi bi-box"></i>
                  Select Probes to Copy
                  <span class="badge bg-secondary">{{ state.copySelectedProbes.length }}</span>
                </h6>
                <div class="selection-list">
                  <div 
                    v-for="probe in generalProbes" 
                    :key="probe.id" 
                    class="selection-item"
                    :class="{ selected: isProbeSelected(probe.id) }"
                    @click="toggleProbeSelection(probe.id)"
                  >
                    <div class="item-check">
                      <i :class="isProbeSelected(probe.id) ? 'bi bi-check-square-fill' : 'bi bi-square'"></i>
                    </div>
                    <div class="item-info">
                      <span class="item-type">{{ probe.type }}</span>
                      <span v-if="probe.targets && probe.targets.length > 0" class="item-target">
                        → {{ probe.targets[0].target || getAgentName(probe.targets[0].agent_id || 0) }}
                      </span>
                    </div>
                  </div>
                  <div v-if="generalProbes.length === 0" class="empty-selection">
                    No probes available to copy
                  </div>
                </div>
              </div>

              <!-- Agent Selection -->
              <div class="selection-section">
                <h6 class="section-label">
                  <i class="bi bi-cpu"></i>
                  Select Destination Agents
                  <span class="badge bg-secondary">{{ state.copyDestAgents.length }}</span>
                </h6>
                <div class="selection-list">
                  <div 
                    v-for="agent in otherAgents" 
                    :key="agent.id" 
                    class="selection-item"
                    :class="{ selected: isAgentSelected(agent.id) }"
                    @click="toggleAgentSelection(agent.id)"
                  >
                    <div class="item-check">
                      <i :class="isAgentSelected(agent.id) ? 'bi bi-check-square-fill' : 'bi bi-square'"></i>
                    </div>
                    <div class="item-info">
                      <span class="item-name">{{ agent.name }}</span>
                      <span v-if="agent.location" class="item-location">{{ agent.location }}</span>
                    </div>
                  </div>
                  <div v-if="otherAgents.length === 0" class="empty-selection">
                    No other agents in workspace
                  </div>
                </div>
              </div>

              <!-- Options -->
              <div class="copy-options-wrapper">
                <div v-if="hasSelectedAgentProbes" class="copy-options">
                  <div class="option-note">
                    <i class="bi bi-info-circle me-2"></i>
                    <span>
                      Bidirectionality is inherited from each source probe. You can change
                      it after copying from the probe list.
                    </span>
                  </div>
                </div>
              </div>
            </div>
          </div>

          <div class="modal-footer" v-if="!state.copyResults">
            <button class="btn btn-secondary" @click="closeCopyModal">Cancel</button>
            <button 
              class="btn btn-primary" 
              @click="executeCopy"
              :disabled="state.copyLoading || state.copySelectedProbes.length === 0 || state.copyDestAgents.length === 0"
            >
              <span v-if="state.copyLoading">
                <i class="bi bi-arrow-repeat spin"></i> Copying...
              </span>
              <span v-else>
                <i class="bi bi-copy"></i> Copy {{ state.copySelectedProbes.length }} Probes to {{ state.copyDestAgents.length }} Agents
              </span>
            </button>
          </div>
        </div>
      </div>
    </Teleport>

  </div>
</template>

<style scoped>
/* Interface edit row */
.interface-edit-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.interface-edit-row .form-select {
  flex: 1;
}

.spin-animation {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* Settings form */
.settings-form {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.setting-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.setting-label {
  flex: 0 0 120px;
  font-size: 0.82rem;
  color: var(--text-muted, #8b8fa3);
  white-space: nowrap;
  margin: 0;
}

.setting-input {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  flex: 1;
}

.setting-input .form-control {
  max-width: 100px;
  text-align: center;
}

.setting-unit {
  font-size: 0.78rem;
  color: var(--text-muted, #8b8fa3);
  white-space: nowrap;
}

.setting-actions {
  display: flex;
  align-items: center;
  margin-top: 0.5rem;
  padding-top: 0.5rem;
  border-top: 1px solid rgba(255,255,255,0.06);
}

/* Content Wrapper */
.content-wrapper {
  display: flex;
  flex-direction: column;
  gap: 1.5rem;
}

/* Loading Animations */
@keyframes skeleton-shimmer {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(100%);
  }
}

.skeleton-text {
  display: inline-block;
  background: var(--bs-secondary-bg);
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
  background: linear-gradient(90deg, transparent, rgba(var(--bs-body-bg-rgb), 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

.skeleton-box {
  background: var(--bs-secondary-bg);
  position: relative;
  overflow: hidden;
  width: 100%;
  height: 100%;
}

.skeleton-box::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(var(--bs-body-bg-rgb), 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

.probe-type-skeleton {
  width: 120px;
  height: 20px;
  margin-bottom: 0.5rem;
}

.probe-desc-skeleton {
  width: 180px;
  height: 16px;
}

.target-skeleton {
  width: 150px;
  height: 16px;
}

.skeleton-badge {
  width: 80px;
  height: 28px;
  background: var(--bs-secondary-bg);
  border-radius: 999px;
  position: relative;
  overflow: hidden;
}

.skeleton-badge::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(var(--bs-body-bg-rgb), 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

.skeleton-action {
  width: 36px;
  height: 36px;
  background: var(--bs-secondary-bg);
  border-radius: 6px;
  position: relative;
  overflow: hidden;
}

.skeleton-action::after {
  content: "";
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  left: 0;
  background: linear-gradient(90deg, transparent, rgba(var(--bs-body-bg-rgb), 0.4), transparent);
  animation: skeleton-shimmer 1.5s infinite;
}

/* Filters Section */
.filters-section {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 12px;
  padding: 1.25rem;
}

.filters-row {
  display: flex;
  gap: 1rem;
  margin-bottom: 1rem;
  flex-wrap: wrap;
}

.search-box {
  flex: 1;
  min-width: 300px;
  position: relative;
}

.search-icon {
  position: absolute;
  left: 1rem;
  top: 50%;
  transform: translateY(-50%);
  color: var(--bs-secondary-color);
  pointer-events: none;
}

.search-input {
  padding-left: 2.75rem;
  border-radius: 8px;
  border: 1px solid var(--bs-border-color);
  background: var(--bs-body-bg);
  color: var(--bs-body-color);
}

.search-input:focus {
  border-color: var(--bs-primary);
  box-shadow: 0 0 0 3px rgba(var(--bs-primary-rgb), 0.15);
}

.search-input:disabled {
  background: var(--bs-secondary-bg);
  cursor: not-allowed;
}

.type-filter {
  min-width: 200px;
}

.type-filter .form-select {
  border-radius: 8px;
  border: 1px solid var(--bs-border-color);
  background: var(--bs-body-bg);
  color: var(--bs-body-color);
}

.type-filter .form-select:disabled {
  background: var(--bs-secondary-bg);
  cursor: not-allowed;
}

.stats-row {
  display: flex;
  gap: 0.75rem;
  flex-wrap: wrap;
}

.stat-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 1rem;
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 999px;
  font-size: 0.875rem;
  color: var(--bs-body-color);
  font-weight: 500;
}

.stat-chip.loading {
  min-width: 100px;
}

.stat-chip i {
  font-size: 0.875rem;
  color: var(--bs-secondary-color);
}

/* Empty States */
.empty-state-card {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 12px;
  padding: 4rem 2rem;
}

.empty-state {
  text-align: center;
}

.empty-state i {
  font-size: 3rem;
  color: var(--bs-secondary-color);
  margin-bottom: 1rem;
  opacity: 0.5;
}

.empty-state h5 {
  color: var(--bs-body-color);
  margin-bottom: 0.5rem;
  font-weight: 600;
}

.empty-state p {
  color: var(--bs-secondary-color);
  margin-bottom: 1.5rem;
}

/* Probes Container */
.probes-container {
  display: flex;
  flex-direction: column;
  gap: 1.5rem;
}

.probe-section {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 12px;
  padding: 1.25rem;
}

.section-title {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin: 0 0 1rem 0;
  font-size: 1rem;
  font-weight: 600;
  color: var(--bs-body-color);
}

.section-title i {
  color: var(--bs-secondary-color);
}

.section-count {
  margin-left: auto;
  padding: 0.25rem 0.625rem;
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 600;
  color: var(--bs-secondary-color);
}

/* Probes Grid */
.probes-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(360px, 1fr));
  gap: 1rem;
}

.probe-card {
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  padding: 1.25rem;
  background: var(--bs-body-bg);
  transition: all 0.2s ease;
  cursor: pointer;
}

.probe-card:hover:not(.skeleton) {
  box-shadow: 0 4px 12px rgba(var(--bs-dark-rgb), 0.1);
  transform: translateY(-2px);
  border-color: var(--bs-border-color-translucent);
}

.probe-card.built-in {
  background: var(--bs-secondary-bg);
  border-style: dashed;
}

.probe-card.server {
  background: rgba(var(--bs-info-rgb), 0.05);
  border-color: rgba(var(--bs-info-rgb), 0.2);
}

.probe-card.skeleton {
  pointer-events: none;
}

.probe-header {
  display: flex;
  align-items: center;
  gap: 1rem;
}

.probe-icon {
  width: 3rem;
  height: 3rem;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-size: 1.25rem;
  flex-shrink: 0;
}

/* Icon Colors - Using Bootstrap semantic colors */
.icon-blue {
  background: var(--bs-primary);
}

.icon-green {
  background: var(--bs-success);
}

.icon-purple {
  background: var(--bs-indigo);
}

.icon-orange {
  background: var(--bs-orange);
}

.icon-red {
  background: var(--bs-danger);
}

.icon-teal {
  background: var(--bs-teal);
}

.icon-cyan {
  background: var(--bs-info);
}

.icon-indigo {
  background: var(--bs-indigo);
}

.icon-gray {
  background: var(--bs-secondary);
}

.probe-info {
  flex: 1;
  min-width: 0;
}

.probe-type {
  margin: 0;
  font-size: 0.9rem;
  font-weight: 600;
  color: var(--bs-body-color);
  line-height: 1.4;
  text-transform: uppercase;
  letter-spacing: 0.3px;
}

.probe-description {
  margin: 0.375rem 0 0 0;
  font-size: 0.8rem;
  color: var(--bs-secondary-color);
  line-height: 1.4;
}

/* Target display - container for multiple targets */
.probe-targets {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-top: 0.625rem;
}

/* Target pill base styles */
.target-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.375rem 0.625rem;
  border-radius: 999px;
  font-size: 0.75rem;
  max-width: 220px;
  cursor: default;
  transition: all 0.15s ease;
  border: 1px solid transparent;
}

.target-pill:hover {
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(var(--bs-dark-rgb), 0.08);
}

.target-pill i {
  font-size: 0.7rem;
  flex-shrink: 0;
}

.target-type {
  font-weight: 600;
  flex-shrink: 0;
}

.target-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Agent targets - primary theme */
.target-agent {
  background: rgba(var(--bs-primary-rgb), 0.1);
  color: var(--bs-primary-text-emphasis);
  border-color: rgba(var(--bs-primary-rgb), 0.2);
}

.target-agent i {
  color: var(--bs-primary);
}

/* Group targets - info theme */
.target-group {
  background: rgba(var(--bs-info-rgb), 0.1);
  color: var(--bs-info-text-emphasis);
  border-color: rgba(var(--bs-info-rgb), 0.2);
}

.target-group i {
  color: var(--bs-info);
}

/* Literal targets - secondary/neutral theme */
.target-literal {
  background: var(--bs-secondary-bg);
  color: var(--bs-body-color);
  border-color: var(--bs-border-color);
}

.target-literal i {
  color: var(--bs-secondary-color);
}

/* Target more indicator */
.target-more {
  background: var(--bs-tertiary-bg);
  color: var(--bs-secondary-color);
  border-color: var(--bs-border-color);
  font-weight: 500;
}

/* Legacy single target display (keep for backward compatibility) */
.probe-target {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin-top: 0.5rem;
  font-size: 0.813rem;
  color: var(--bs-body-color);
}

.probe-target i {
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
}

.target-label {
  font-weight: 500;
  color: var(--bs-body-color);
}

.target-value {
  padding: 0.25rem 0.5rem;
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 4px;
  font-family: monospace;
  font-size: 0.75rem;
  color: var(--bs-body-color);
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Badges */
.probe-badge {
  flex-shrink: 0;
}

.badge {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.375rem 0.75rem;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 500;
}

.badge-secondary {
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  border: 1px solid var(--bs-border-color);
}

.badge-primary {
  background: rgba(var(--bs-primary-rgb), 0.1);
  color: var(--bs-primary);
  border: 1px solid rgba(var(--bs-primary-rgb), 0.2);
}

.badge i {
  font-size: 0.75rem;
}

/* Probe Actions */
.probe-actions {
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

.probe-action {
  padding: 0.5rem;
  border-radius: 8px;
  background: none;
  color: var(--bs-secondary-color);
  transition: all 0.2s;
  text-decoration: none;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border: 1px solid transparent;
  cursor: pointer;
}

.probe-action:hover {
  background: var(--bs-danger-bg-subtle);
  color: var(--bs-danger);
  border-color: var(--bs-danger-border-subtle);
}

.probe-action.info:hover {
  background: var(--bs-primary-bg-subtle);
  color: var(--bs-primary);
  border-color: var(--bs-primary-border-subtle);
}

/* Disabled state */
.btn.disabled {
  opacity: 0.6;
  cursor: not-allowed;
  pointer-events: none;
}

/* Responsive */
@media (max-width: 768px) {
  .filters-row {
    flex-direction: column;
  }

  .search-box {
    min-width: 100%;
  }

  .type-filter {
    width: 100%;
  }

  .probes-grid {
    grid-template-columns: 1fr;
  }

  .probe-card {
    padding: 1rem;
  }

  .probe-target {
    flex-wrap: wrap;
  }

  .target-value {
    max-width: 100%;
  }
}

@media (max-width: 576px) {
  .stat-chip {
    font-size: 0.813rem;
    padding: 0.25rem 0.625rem;
  }

  .empty-state-card {
    padding: 3rem 1.5rem;
  }
}

/* Probe Actions Container */
.probe-actions {
  display: flex;
  gap: 0.25rem;
  flex-shrink: 0;
}

.probe-action.info {
  background: none;
  border: none;
  cursor: pointer;
}

.probe-action.info:hover {
  background: #dbeafe;
  color: #2563eb;
}

/* More pill for truncated targets */
.target-more {
  background: #f9fafb;
  color: #6b7280;
  font-style: italic;
}

/* Modal Styles */
.modal-backdrop {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: rgba(0, 0, 0, 0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1050;
  padding: 1rem;
  animation: fadeIn 0.15s ease;
}

@keyframes fadeIn {
  from { opacity: 0; }
  to { opacity: 1; }
}

.modal-dialog {
  background: white;
  border-radius: 12px;
  width: 100%;
  max-width: 520px;
  max-height: 90vh;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.25);
  animation: slideUp 0.2s ease;
  pointer-events: auto;
  position: relative;
  z-index: 1;
}

@keyframes slideUp {
  from { 
    opacity: 0;
    transform: translateY(20px);
  }
  to { 
    opacity: 1;
    transform: translateY(0);
  }
}

.modal-header {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  padding: 1.25rem;
  border-bottom: 1px solid #e5e7eb;
  gap: 1rem;
}

.modal-title-row {
  display: flex;
  align-items: center;
  gap: 0.75rem;
}

.modal-icon {
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 8px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: white;
  font-size: 1rem;
  flex-shrink: 0;
}

.modal-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  color: #1f2937;
}

.modal-subtitle {
  margin: 0.25rem 0 0 0;
  font-size: 0.813rem;
  color: #6b7280;
}

.modal-close {
  background: none;
  border: none;
  padding: 0.5rem;
  cursor: pointer;
  color: #9ca3af;
  border-radius: 6px;
  transition: all 0.15s;
  flex-shrink: 0;
}

.modal-close:hover {
  background: #f3f4f6;
  color: #374151;
}

.modal-body {
  padding: 1.25rem;
  overflow-y: auto;
  flex: 1;
}

.detail-section {
  margin-bottom: 1.25rem;
}

.detail-section:last-child {
  margin-bottom: 0;
}

.detail-label {
  font-size: 0.75rem;
  font-weight: 600;
  color: #6b7280;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  margin: 0 0 0.5rem 0;
}

.detail-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 0.75rem;
}

.detail-item {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
}

.detail-key {
  font-size: 0.75rem;
  color: #9ca3af;
}

.detail-value {
  font-size: 0.875rem;
  color: #1f2937;
  font-weight: 500;
}

.detail-value.mono {
  font-family: 'SF Mono', Consolas, monospace;
  font-size: 0.813rem;
}

/* Status Badge */
.status-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.375rem;
  padding: 0.375rem 0.75rem;
  border-radius: 999px;
  font-size: 0.813rem;
  font-weight: 500;
}

.status-badge.enabled {
  background: #d1fae5;
  color: #065f46;
}

.status-badge.disabled {
  background: #fef3c7;
  color: #92400e;
}

.status-badge i {
  font-size: 0.875rem;
}

/* Targets List in Modal */
.targets-list {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.target-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.5rem 0.75rem;
  border-radius: 6px;
  font-size: 0.813rem;
}

.target-row i {
  font-size: 0.75rem;
  flex-shrink: 0;
}

.target-label-modal {
  font-weight: 500;
  flex-shrink: 0;
}

.target-value-modal {
  flex: 1;
  word-break: break-all;
}

/* Target row colors */
.target-row.target-agent {
  background: #eff6ff;
  color: #1e40af;
}

.target-row.target-agent i {
  color: #3b82f6;
}

.target-row.target-group {
  background: #f5f3ff;
  color: #5b21b6;
}

.target-row.target-group i {
  color: #7c3aed;
}

.target-row.target-literal {
  background: #f9fafb;
  color: #374151;
}

.target-row.target-literal i {
  color: #6b7280;
}

/* Modal Footer */
.modal-footer {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 1rem 1.25rem;
  border-top: 1px solid #e5e7eb;
  background: #f9fafb;
}

.modal-hint {
  flex: 1;
  display: flex;
  align-items: center;
  gap: 0.375rem;
  margin: 0;
  font-size: 0.75rem;
  color: #6b7280;
}

.modal-hint i {
  color: #9ca3af;
}

.modal-footer .btn {
  padding: 0.5rem 1rem;
  font-size: 0.875rem;
}

/* Make probe cards clickable */
.probe-card:not(.skeleton) {
  cursor: pointer;
}

/* ==================== Copy Modal Styles ==================== */
.copy-modal {
  width: 600px;
  max-width: 95vw;
  max-height: 80vh;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  pointer-events: auto;
  position: relative;
  z-index: 1;
}

.copy-modal .modal-body {
  overflow-y: auto;
  flex: 1;
  pointer-events: auto;
}

.copy-form {
  display: flex;
  flex-direction: column;
  gap: 1rem;
}

.selection-section {
  background: #f9fafb;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 1rem;
}

.section-label {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin: 0 0 0.75rem 0;
  font-size: 0.875rem;
  font-weight: 600;
  color: #374151;
}

.section-label i {
  color: #6b7280;
}

.section-label .badge {
  margin-left: auto;
  font-size: 0.75rem;
}

.selection-list {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  max-height: 180px;
  overflow-y: auto;
  pointer-events: auto;
}

.selection-item {
  display: flex;
  align-items: center;
  gap: 0.75rem;
  padding: 0.625rem 0.75rem;
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 6px;
  cursor: pointer;
  transition: all 0.15s;
  pointer-events: auto;
}

.selection-item:hover {
  border-color: #3b82f6;
  background: #eff6ff;
}

.selection-item.selected {
  border-color: #3b82f6;
  background: #dbeafe;
}

.item-check {
  font-size: 1.125rem;
  color: #9ca3af;
}

.selection-item.selected .item-check {
  color: #3b82f6;
}

.item-info {
  display: flex;
  flex-direction: column;
  gap: 0.125rem;
  flex: 1;
  min-width: 0;
}

.item-type {
  font-size: 0.875rem;
  font-weight: 500;
  color: #111827;
}

.item-target,
.item-location {
  font-size: 0.75rem;
  color: #6b7280;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.item-name {
  font-size: 0.875rem;
  font-weight: 500;
  color: #111827;
}

.empty-selection {
  text-align: center;
  padding: 1.5rem;
  color: #9ca3af;
  font-size: 0.875rem;
}

.copy-options-wrapper {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.copy-options {
  padding: 0.75rem;
  background: #f3f4f6;
  border-radius: 6px;
}

.option-item {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.875rem;
  color: #374151;
  cursor: pointer;
}

.option-item input[type="checkbox"] {
  width: 16px;
  height: 16px;
  accent-color: #3b82f6;
}

.option-note {
  display: flex;
  align-items: flex-start;
  gap: 0.25rem;
  padding: 0.5rem 0.75rem;
  background: #f3f4f6;
  border: 1px solid #e5e7eb;
  border-radius: 6px;
  font-size: 0.8125rem;
  color: #4b5563;
  line-height: 1.4;
}

/* Copy Results */
.copy-results {
  text-align: center;
  padding: 1rem;
}

.results-summary {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  padding: 1rem;
}

.result-stat {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border-radius: 8px;
  font-size: 1rem;
  font-weight: 500;
}

.result-stat.success {
  background: #d1fae5;
  color: #065f46;
}

.result-stat.success i {
  color: #10b981;
}

.result-stat.warning {
  background: #fef3c7;
  color: #92400e;
}

.result-stat.warning i {
  color: #f59e0b;
}

.result-stat.error {
  background: #fee2e2;
  color: #991b1b;
}

.result-stat.error i {
  color: #ef4444;
}

/* Spin animation for loading */
@keyframes spin-animation {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

.spin {
  display: inline-block;
  animation: spin-animation 1s linear infinite;
}

/* Dark Mode Overrides */
[data-theme="dark"] .modal-dialog {
  background: #1e293b !important;
  border-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .modal-header {
  border-bottom-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .modal-title {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .modal-subtitle {
  color: #94a3b8 !important;
}

[data-theme="dark"] .modal-body {
  background: #1e293b !important;
}

[data-theme="dark"] .modal-footer {
  background: #0f172a !important;
  border-top-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .selection-section {
  background: #0f172a !important;
  border-color: rgba(255, 255, 255, 0.1) !important;
}

[data-theme="dark"] .section-label {
  color: #e2e8f0 !important;
}

[data-theme="dark"] .selection-item {
  background: #1e293b !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
  color: #e2e8f0 !important;
}

[data-theme="dark"] .selection-item:hover {
  background: #334155 !important;
}

[data-theme="dark"] .selection-item.selected {
  background: rgba(59, 130, 246, 0.2) !important;
  border-color: rgba(59, 130, 246, 0.5) !important;
}

[data-theme="dark"] .item-type {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .item-target {
  color: #94a3b8 !important;
}

[data-theme="dark"] .item-info-secondary {
  color: #64748b !important;
}

[data-theme="dark"] .option-row {
  color: #e2e8f0 !important;
}

[data-theme="dark"] .option-description {
  color: #94a3b8 !important;
}

[data-theme="dark"] .probe-card {
  background: rgba(255, 255, 255, 0.03) !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
}

[data-theme="dark"] .probe-card:hover {
  background: rgba(255, 255, 255, 0.06) !important;
  border-color: rgba(255, 255, 255, 0.15) !important;
}

[data-theme="dark"] .probe-card > div:first-child,
[data-theme="dark"] .probe-header {
  background: transparent !important;
}

[data-theme="dark"] .probe-type {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .probe-description {
  color: #94a3b8 !important;
}

[data-theme="dark"] .section-title {
  color: #e2e8f0 !important;
}

[data-theme="dark"] .target-pill {
  background: rgba(255, 255, 255, 0.08) !important;
  color: #e2e8f0 !important;
}

[data-theme="dark"] .filters-section {
  background: rgba(255, 255, 255, 0.02) !important;
}

[data-theme="dark"] .stat-chip {
  background: rgba(255, 255, 255, 0.05) !important;
  color: #e2e8f0 !important;
}

/* Dark Mode - Selection List Items */
[data-theme="dark"] .selection-list {
  background: transparent !important;
}

[data-theme="dark"] .item-check i {
  color: #94a3b8 !important;
}

[data-theme="dark"] .selection-item.selected .item-check i {
  color: #3b82f6 !important;
}

/* Dark Mode - Probe Details Modal */
[data-theme="dark"] .detail-section {
  background: transparent !important;
}

[data-theme="dark"] .detail-label {
  color: #94a3b8 !important;
}

[data-theme="dark"] .detail-grid {
  background: rgba(255, 255, 255, 0.03) !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
}

[data-theme="dark"] .detail-key {
  color: #94a3b8 !important;
}

[data-theme="dark"] .detail-value {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .detail-value.mono {
  color: #93c5fd !important;
}

[data-theme="dark"] .targets-list {
  background: transparent !important;
}

[data-theme="dark"] .target-row {
  background: rgba(255, 255, 255, 0.03) !important;
  border-color: rgba(255, 255, 255, 0.08) !important;
  color: #e2e8f0 !important;
}

[data-theme="dark"] .target-label-modal {
  color: #94a3b8 !important;
}

[data-theme="dark"] .target-value-modal {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .status-badge.enabled {
  background: rgba(16, 185, 129, 0.15) !important;
  color: #34d399 !important;
}

[data-theme="dark"] .status-badge.disabled {
  background: rgba(239, 68, 68, 0.15) !important;
  color: #f87171 !important;
}

[data-theme="dark"] .modal-hint {
  color: #94a3b8 !important;
}

[data-theme="dark"] .option-row label {
  color: #e2e8f0 !important;
}

/* Dark Mode - Agent Names in Destination List */
[data-theme="dark"] .item-name {
  color: #f1f5f9 !important;
}

[data-theme="dark"] .item-secondary {
  color: #94a3b8 !important;
}

/* Dark Mode - Copy Options (Bidirectional/Skip) */
[data-theme="dark"] .copy-options {
  background: rgba(255, 255, 255, 0.05) !important;
}

[data-theme="dark"] .option-item {
  color: #e2e8f0 !important;
}

[data-theme="dark"] .option-note {
  background: rgba(255, 255, 255, 0.05) !important;
  border-color: #374151 !important;
  color: #cbd5e1 !important;
}

[data-theme="dark"] .empty-selection {
  color: #64748b !important;
}

/* Dark Mode - Modal Footer Buttons */
[data-theme="dark"] .modal-close:hover {
  background: #334155 !important;
  color: #f1f5f9 !important;
}

[data-theme="dark"] .modal-footer .btn-secondary,
[data-theme="dark"] .modal-footer .btn {
  background: #334155 !important;
  border-color: #475569 !important;
  color: #e2e8f0 !important;
}

/* Must come AFTER the generic .btn rule to override it for delete button */
[data-theme="dark"] .modal-footer .btn-outline-danger,
[data-theme="dark"] .modal-footer .btn.btn-outline-danger,
[data-theme="dark"] .btn-outline-danger {
  color: #f87171 !important;
  border-color: #f87171 !important;
  background: transparent !important;
}

[data-theme="dark"] .modal-footer .btn-outline-danger:hover,
[data-theme="dark"] .btn-outline-danger:hover {
  background: rgba(248, 113, 113, 0.15) !important;
  color: #fca5a5 !important;
  border-color: #fca5a5 !important;
}

/* --- Reverse probes (configured elsewhere, targeting this agent) --- */
.reverse-probes-section {
  margin-top: 1.5rem;
  padding-top: 1.25rem;
  border-top: 1px dashed var(--bs-border-color);
}

.reverse-probes-section .section-subtitle {
  font-size: 0.85rem;
  margin-bottom: 0.75rem;
}

.reverse-probe-card {
  border-style: dashed;
  cursor: default;
}

.reverse-probe-card .icon-info {
  background: var(--bs-info-bg-subtle);
  color: var(--bs-info);
}

.reverse-owner-label {
  display: inline;
  font-size: 0.7rem;
  font-weight: 500;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--bs-secondary);
  margin-right: 0.35rem;
}

.probe-action.owner-link {
  text-decoration: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: var(--bs-info);
}
</style>