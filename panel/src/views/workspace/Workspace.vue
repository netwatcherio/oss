<script lang="ts" setup>
import {computed, defineAsyncComponent, onMounted, onUnmounted, reactive, ref, watch} from "vue";
import core from "@/core";
import Title from "@/components/Title.vue";
import StateBlock from "@/components/ui/StateBlock.vue";
import Code from "@/components/Code.vue";
import AgentCard from "@/components/AgentCard.vue";
import WorkspaceNetworkMap from "@/components/WorkspaceNetworkMap.vue";
import ConnectivityMatrix from "@/components/ConnectivityMatrix.vue";
import WorkspaceHealthView from "@/components/analysis/WorkspaceHealthView.vue";
import RoutePathAnalysis from "@/components/analysis/RoutePathAnalysis.vue";
import HealthMeshView from "@/components/analysis/HealthMeshView.vue";
// Lazy: keeps three.js out of the main bundle until the Globe view is opened
const NetworkGlobe = defineAsyncComponent(() => import("@/components/globe/NetworkGlobe.vue"));
import {AgentService, ProbeService, WorkspaceService} from "@/services/apiService";
import type {Agent, NetInfoPayload, Workspace, Role} from "@/types"
import {usePermissions} from "@/composables/usePermissions";
import {useAgentStatus, agentLastSeen, type AgentStatusTier} from "@/composables/useAgentStatus";
import {useQueryState} from "@/composables/useQueryState";
import {toast} from "@/composables/useToast";
import {errorMessage} from "@/utils/errors";
import request from "@/services/request";
import type {ConnectivityMatrix as MatrixData} from "@/types";
import {describeTargetHealth, targetHealthByAgent, type AgentTargetHealth} from "@/utils/agentHealth";
import {STATUS_ICON} from "@/utils/status";

const WORKSPACE_VIEWS = ['grid', 'network', 'globe', 'matrix', 'status', 'routes', 'mesh'] as const;
type WorkspaceView = typeof WORKSPACE_VIEWS[number];

// One line per view saying what it shows and what to use it for. The views
// are ordered by the question they answer: who is here and how are they
// doing, then which paths are unhealthy and why, then where everything is.
const VIEW_INFO: { id: WorkspaceView; label: string; icon: string; group: number; what: string }[] = [
  { id: 'grid', label: 'Agents', icon: 'bi-grid-3x3-gap', group: 1, what: 'Every agent in this workspace and whether it is reporting. Open one to see what it monitors.' },
  { id: 'status', label: 'Health summary', icon: 'bi-heart-pulse', group: 1, what: 'One score for the workspace and the reason for it, then what needs attention and how each agent is doing.' },
  { id: 'matrix', label: 'Connectivity matrix', icon: 'bi-grid', group: 2, what: 'Rows are agents, columns are targets. Each cell shows the latest latency and packet loss on that path, so one bad row or column stands out.' },
  { id: 'routes', label: 'Route analysis', icon: 'bi-diagram-2', group: 2, what: 'The path each agent takes to each destination, hop by hop: where delay or loss comes in, what changed, and which networks the agents share.' },
  { id: 'mesh', label: 'Health mesh', icon: 'bi-bezier2', group: 2, what: 'How the agents reach each other, both ways. Use it to tell which end of a failing path is at fault, and to spot paths that work in one direction only.' },
  { id: 'network', label: 'Network map', icon: 'bi-diagram-3', group: 3, what: 'Every traced route drawn as one graph, so shared routers and the hops where paths slow down or drop packets stand out.' },
  { id: 'globe', label: 'Globe', icon: 'bi-globe2', group: 3, what: 'Agents and targets placed by location, with the links between them coloured by health.' },
];
const SORT_OPTIONS = ['status', 'name', 'location', 'updated'] as const;
type SortOption = typeof SORT_OPTIONS[number];
const STATUS_FILTERS = ['', 'online', 'stale', 'offline'] as const;
type StatusFilter = typeof STATUS_FILTERS[number];

// Consecutive background refresh failures before we tell the user.
const POLL_FAILURE_WARN_AFTER = 2;

// Agent status composable for consistent status logic
const { now, getAgentStatus, getLastSeenText, getStatusIcon, getStatusLabel, isOnline } = useAgentStatus();

// Polling interval for refreshing agent data from server
let agentPollInterval: ReturnType<typeof setInterval> | null = null;

// --- STATE: add stores for net-info by agent ---
const state = reactive({
  workspace: {} as Workspace & { my_role?: Role },
  agents: [] as Agent[],
  netInfoByAgent: {} as Record<number, { internet_provider?: string; public_address?: string }>,
  healthByAgent: null as Record<number, AgentTargetHealth> | null,
  ready: false,
  loading: true,
  loadingNetInfo: false,
  loadError: null as string | null,
  pollFailures: 0,
  // URL-backed (?q=, ?sort=, ?view=) so the view survives refresh and can be shared.
  // reactive() unwraps these refs, so `state.currentView = 'matrix'` writes through.
  searchQuery: useQueryState<string>('q', ''),
  sortBy: useQueryState<SortOption>('sort', 'status', { allowed: SORT_OPTIONS }),
  currentView: useQueryState<WorkspaceView>('view', 'grid', { allowed: WORKSPACE_VIEWS }),
  statusFilter: useQueryState<StatusFilter>('status', '', { allowed: STATUS_FILTERS }),
})

/** Stat-card click: toggle a status filter and show the grid it applies to. */
function setStatusFilter(status: StatusFilter) {
  state.statusFilter = state.statusFilter === status ? '' : status
  if (state.statusFilter) state.currentView = 'grid'
}

function clearFilters() {
  state.searchQuery = ''
  state.statusFilter = ''
}

// Permissions based on user's role in this workspace
const permissions = computed(() => usePermissions(state.workspace.my_role));

// The provider line on the grid cards. It is an extra, so it never holds up
// the page: it loads after the agents are on screen, and only for the grid.
let netInfoLoadedFor = ''
async function loadNetInfo(workspaceId: string) {
  if (state.currentView !== 'grid' || netInfoLoadedFor === workspaceId || state.loadingNetInfo) return
  state.loadingNetInfo = true
  try {
    try {
      // One request for the whole workspace.
      const all = await ProbeService.netInfoSummaries(workspaceId)
      for (const [id, info] of Object.entries(all)) state.netInfoByAgent[Number(id)] = info
    } catch (e) {
      // A controller without the batch route: ask per agent, a few at a time
      // so a large workspace does not open a request per agent at once.
      const queue = [...state.agents]
      const worker = async () => {
        for (let agent = queue.shift(); agent; agent = queue.shift()) {
          try {
            const res = await ProbeService.netInfo(workspaceId, agent.id)
            state.netInfoByAgent[agent.id] = { internet_provider: (res.payload as NetInfoPayload)?.internet_provider }
          } catch { /* no report for this agent */ }
        }
      }
      await Promise.all(Array.from({ length: 6 }, worker))
    }
    netInfoLoadedFor = workspaceId
  } finally {
    state.loadingNetInfo = false
  }
}

let router = core.router()

// Computed properties for filtering and sorting
const filteredAgents = computed(() => {
  let filtered = state.agents;

  if (state.statusFilter) {
    filtered = filtered.filter(agent => getAgentStatus(agent) === state.statusFilter);
  }

  // Apply search filter
  if (state.searchQuery) {
    const query = state.searchQuery.toLowerCase();
    filtered = filtered.filter(agent =>
      agent.name.toLowerCase().includes(query) ||
      agent.location?.toLowerCase().includes(query) ||
      agent.description?.toLowerCase().includes(query) ||
      String(agent.id).includes(query)
    );
  }

  // Status priority for sorting (online first, then stale, then offline)
  const statusPriority = (status: AgentStatusTier): number => {
    switch (status) {
      case 'online': return 2;
      case 'stale': return 1;
      case 'offline': return 0;
    }
  };

  // Apply sorting
  return filtered.sort((a, b) => {
    switch (state.sortBy) {
      case 'status':
        return statusPriority(getAgentStatus(b)) - statusPriority(getAgentStatus(a));
      case 'name':
        return a.name.localeCompare(b.name);
      case 'location':
        return (a.location || '').localeCompare(b.location || '');
      case 'updated':
        return (agentLastSeen(b)?.getTime() ?? 0) - (agentLastSeen(a)?.getTime() ?? 0);
      default:
        return 0;
    }
  });
});

const activeViewInfo = computed(() => VIEW_INFO.find(v => v.id === state.currentView) ?? VIEW_INFO[0]);

const onlineAgentsCount = computed(() =>
    state.agents.filter(agent => getAgentStatus(agent) === 'online').length
);

const staleAgentsCount = computed(() =>
    state.agents.filter(agent => getAgentStatus(agent) === 'stale').length
);

const offlineAgentsCount = computed(() =>
    state.agents.filter(agent => getAgentStatus(agent) === 'offline').length
);

// Refresh agent list for live status updates
// Target health for the grid cards, from the same call the matrix view uses:
// one request for the whole workspace, not one per agent. It is an extra on
// the card, so a failure just leaves the line out.
const HEALTH_LOOKBACK_MIN = 15;
async function refreshTargetHealth() {
  const id = router.currentRoute.value.params["wID"] as string;
  if (!id || state.currentView !== 'grid') return;
  try {
    const res = await request.get<MatrixData>(`/workspaces/${id}/connectivity-matrix?lookback=${HEALTH_LOOKBACK_MIN}`);
    state.healthByAgent = targetHealthByAgent(res.data);
  } catch (e) {
    console.debug('[Workspace] target health unavailable', e);
  }
}

// Coming back to the grid from another view: don't wait for the next tick.
watch(() => state.currentView, v => {
  if (v !== 'grid') return;
  refreshTargetHealth();
  const id = router.currentRoute.value.params["wID"] as string;
  if (id && state.agents.length) void loadNetInfo(id);
});

async function refreshAgents() {
  const id = router.currentRoute.value.params["wID"] as string;
  if (!id) return;
  try {
    const res = await AgentService.list(id);
    state.agents = res.data;
    if (state.pollFailures >= POLL_FAILURE_WARN_AFTER) toast.success('Reconnected. Agent status is live again.');
    state.pollFailures = 0;
  } catch (e) {
    // One blip is normal; only speak up when status is going stale.
    state.pollFailures++;
    if (state.pollFailures === POLL_FAILURE_WARN_AFTER) {
      toast.warning('Agent status may be out of date. Retrying every 30 seconds.', { title: 'Lost connection', timeout: 0 });
    }
  }
}

async function loadWorkspace() {
  const id = router.currentRoute.value.params["wID"] as string
  if (!id) return

  try {
    state.loading = true
    state.loadError = null

    // Independent requests, so they go out together.
    const [ws, res] = await Promise.all([WorkspaceService.get(id), AgentService.list(id)])
    state.workspace = ws as Workspace
    state.agents = res.data
    state.ready = state.agents.length > 0

    // Not awaited: the page is usable without it.
    void loadNetInfo(id)
  } catch (e) {
    console.error('Failed to load workspace:', e)
    const status = (e as any)?.response?.status
    state.loadError = status === 403 || status === 404
      ? "This workspace doesn't exist, or you don't have access to it."
      : errorMessage(e, 'Could not load this workspace.')
  } finally {
    state.loading = false
  }
}

onMounted(async () => {
  await loadWorkspace()
  refreshTargetHealth()

  // Poll agents every 30 seconds to get updated_at from server
  agentPollInterval = setInterval(() => { refreshAgents(); refreshTargetHealth(); }, 30000);
})

onUnmounted(() => {
  if (agentPollInterval) {
    clearInterval(agentPollInterval);
    agentPollInterval = null;
  }
})
</script>

<template>
  <div class="container-fluid">
    <Title :title="state.workspace.name || (state.loading ? 'Loading...' : 'Workspace')" :history="[{title: 'Workspaces', link: '/workspaces'}]">
      <div class="d-flex flex-wrap gap-2" v-if="!state.loadError">
        <router-link 
          v-if="permissions.canManage.value" 
          :to="`/workspaces/${state.workspace.id}/edit`" 
          class="btn btn-outline-dark"
        >
          <i class="bi bi-pencil"></i>
          <span class="d-none d-sm-inline">&nbsp;Edit</span>
        </router-link>
        <router-link :to="`/workspaces/${state.workspace.id}/members`" class="btn btn-outline-dark">
          <i class="bi bi-people"></i>
          <span class="d-none d-sm-inline">&nbsp;Members</span>
        </router-link>
        <router-link :to="`/workspaces/${state.workspace.id}/reports`" class="btn btn-outline-dark">
          <i class="bi bi-file-earmark-pdf"></i>
          <span class="d-none d-sm-inline">&nbsp;Reports</span>
        </router-link>
        <router-link 
          v-if="permissions.canEdit.value" 
          :to="`/workspaces/${state.workspace.id}/agents/new`" 
          class="btn btn-primary"
        >
          <i class="bi bi-plus-lg"></i>&nbsp;Create Agent
        </router-link>
      </div>
    </Title>

    <!-- Stats Cards -->
    <!-- Status stat cards double as grid filters (?status=) -->
    <div class="stats-container mb-4" role="group" aria-label="Filter agents by status" v-if="!state.loading && !state.loadError">
      <button type="button" class="stat-card" :aria-pressed="!state.statusFilter" @click="setStatusFilter('')">
        <span class="stat-icon"><i class="bi bi-server" aria-hidden="true"></i></span>
        <span class="stat-content">
          <span class="stat-value">{{ state.agents.length }}</span>
          <span class="stat-label">Total agents</span>
        </span>
      </button>
      <button type="button" class="stat-card success" :class="{ active: state.statusFilter === 'online' }"
              :aria-pressed="state.statusFilter === 'online'" @click="setStatusFilter('online')">
        <span class="stat-icon"><i class="bi bi-check-circle-fill" aria-hidden="true"></i></span>
        <span class="stat-content">
          <span class="stat-value">{{ onlineAgentsCount }}</span>
          <span class="stat-label">Online</span>
        </span>
      </button>
      <button type="button" class="stat-card warning" v-if="staleAgentsCount > 0 || state.statusFilter === 'stale'"
              :class="{ active: state.statusFilter === 'stale' }"
              :aria-pressed="state.statusFilter === 'stale'" @click="setStatusFilter('stale')">
        <span class="stat-icon"><i class="bi bi-exclamation-circle-fill" aria-hidden="true"></i></span>
        <span class="stat-content">
          <span class="stat-value">{{ staleAgentsCount }}</span>
          <span class="stat-label">Stale</span>
        </span>
      </button>
      <button type="button" class="stat-card danger" :class="{ active: state.statusFilter === 'offline' }"
              :aria-pressed="state.statusFilter === 'offline'" @click="setStatusFilter('offline')">
        <span class="stat-icon"><i class="bi bi-x-circle-fill" aria-hidden="true"></i></span>
        <span class="stat-content">
          <span class="stat-value">{{ offlineAgentsCount }}</span>
          <span class="stat-label">Offline</span>
        </span>
      </button>
    </div>

    <!-- View Toggle -->
    <div class="view-toggle mb-2" role="group" aria-label="Workspace view" v-if="!state.loading && !state.loadError && state.agents.length > 0">
      <button
        v-for="(v, i) in VIEW_INFO"
        :key="v.id"
        @click="state.currentView = v.id"
        class="btn"
        type="button"
        :aria-pressed="state.currentView === v.id"
        :class="[state.currentView === v.id ? 'btn-primary' : 'btn-outline-secondary', { 'view-group-start': i > 0 && VIEW_INFO[i - 1]!.group !== v.group }]"
      >
        <i class="bi" :class="v.icon" aria-hidden="true"></i> {{ v.label }}
      </button>
    </div>
    <p class="view-what mb-3" v-if="!state.loading && !state.loadError && state.agents.length > 0" data-testid="view-description">
      {{ activeViewInfo.what }}
    </p>

    <!-- Search and Filter Bar -->
    <div class="filter-bar mb-3" v-if="state.agents.length > 0 && state.currentView === 'grid'">
      <div class="search-box">
        <i class="bi bi-search search-icon"></i>
        <input 
          v-model="state.searchQuery" 
          type="search" 
          class="form-control" 
          aria-label="Search agents"
          placeholder="Search agents by name, location, or ID..."
        >
      </div>
      <div class="sort-dropdown">
        <label for="agent-sort" class="d-none d-md-inline me-2">Sort by:</label>
        <select id="agent-sort" v-model="state.sortBy" class="form-select">
          <option value="status">Status</option>
          <option value="name">Name</option>
          <option value="location">Location</option>
          <option value="updated">Last Updated</option>
        </select>
      </div>
    </div>

    <!-- Network Map View -->
    <div v-if="state.currentView === 'network' && !state.loading && state.workspace.id" class="mb-4">
      <WorkspaceNetworkMap 
        :workspace-id="state.workspace.id"
      />
    </div>

    <!-- Globe View (three.js, lazy-loaded) -->
    <div v-if="state.currentView === 'globe' && !state.loading && state.workspace.id" class="mb-4">
      <NetworkGlobe :workspace-id="state.workspace.id" />
    </div>

    <!-- Connectivity Matrix View -->
    <div v-if="state.currentView === 'matrix' && !state.loading && state.workspace.id" class="mb-4">
      <ConnectivityMatrix :workspace-id="state.workspace.id" />
    </div>

    <!-- AI Status View -->
    <div v-if="state.currentView === 'status' && !state.loading && state.workspace.id" class="mb-4">
      <WorkspaceHealthView :workspace-id="state.workspace.id" />
    </div>

    <!-- Agent health mesh: agents and the paths between them -->
    <div v-if="state.currentView === 'mesh' && !state.loading && state.workspace.id" class="mb-4">
      <HealthMeshView :workspace-id="state.workspace.id" />
    </div>

    <!-- Route Analysis View -->
    <div v-if="state.currentView === 'routes' && !state.loading && state.workspace.id" class="mb-4">
      <RoutePathAnalysis :workspace-id="state.workspace.id" />
    </div>

    <!-- Loading / error / empty states -->
    <StateBlock v-if="state.loading" kind="loading" title="Loading agents…" />

    <StateBlock
      v-else-if="state.loadError"
      kind="error"
      class="card"
      title="Couldn't load this workspace"
      :message="state.loadError"
      action-label="Try again"
      @action="loadWorkspace"
    />

    <StateBlock
      v-else-if="state.agents.length === 0"
      class="card"
      icon="bi-server"
      title="No agents yet"
      :message="permissions.canEdit.value
        ? 'An agent is a small service you install on a machine. It runs probes (ping, traceroute, DNS, speedtests) from there and reports back here.'
        : 'An admin of this workspace needs to add an agent before there\'s anything to show.'"
      :action-label="permissions.canEdit.value ? 'Create first agent' : undefined"
      :action-to="`/workspaces/${state.workspace.id}/agents/new`"
    />

    <StateBlock
      v-else-if="state.currentView === 'grid' && filteredAgents.length === 0"
      class="card"
      icon="bi-search"
      title="No agents match"
      :message="state.statusFilter ? 'No agents match this search and status filter.' : 'Nothing matches that search. Try a name, location or agent ID.'"
    >
      <button type="button" class="btn btn-outline-primary" @click="clearFilters">Clear filters</button>
    </StateBlock>

    <!-- Agents Grid -->
    <div class="agents-grid" v-else-if="state.currentView === 'grid'">
      <div v-for="agent in filteredAgents" :key="agent.id" class="agent-card-wrapper">
        <AgentCard
          :title="agent.name"
          :subtitle="(agent.version?' ':'') + agent.location"
          :icon="getStatusIcon(getAgentStatus(agent))"
          class="h-100"
          :class="{ 'agent-online-pulse': getAgentStatus(agent) === 'online' }"
        >

          <template #secondary>
            <div class="last-seen-badge">
              {{ agent.initialized ? getStatusLabel(getAgentStatus(agent)) : 'Not set up' }}
            </div>
          </template>
          
          <div class="agent-card-content">
          <!--      todo add section panel on agent creation for pin      -->
            
            <div class="agent-stats">
              <!-- What this agent sees. Only while it is reporting: an offline agent's last results are stale. -->
              <div
                v-if="state.healthByAgent && agent.initialized && getAgentStatus(agent) !== 'offline'"
                class="mini-stat target-health" :class="`target-health--${state.healthByAgent[agent.id]?.status ?? 'unknown'}`"
                data-testid="agent-target-health"
              >
                <i class="bi" :class="STATUS_ICON[state.healthByAgent[agent.id]?.status ?? 'unknown']" aria-hidden="true"></i>
                <span>{{ describeTargetHealth(state.healthByAgent[agent.id], HEALTH_LOOKBACK_MIN) }}</span>
              </div>
              <div class="mini-stat" v-if="state.netInfoByAgent[agent.id]?.internet_provider">
                <i class="bi bi-signpost"></i>
                <span>{{ state.netInfoByAgent[agent.id]?.internet_provider }} </span>
              </div>

              <div class="mini-stat">
                <i class="bi bi-clock"></i>
                <span v-if="!agent.initialized">Not set up yet. Open it to install the agent.</span>
                <span v-else-if="getAgentStatus(agent) === 'online'">Reporting now</span>
                <span v-else>Last reported {{ getLastSeenText(agent).toLowerCase() }}</span>
              </div>
              <div class="mini-stat" v-if="agent.version">
                <i class="bi bi-box-seam"></i>
                <span>Agent version {{agent.version}}</span>
              </div>
            </div>
          </div>
          
          <div class="agent-actions">
            <router-link 
              v-if="agent.initialized" 
              :to="`/workspaces/${agent.workspace_id}/agents/${agent.id}/deactivate`"
              class="btn btn-sm btn-outline-warning"
              title="Regenerate agent credentials for reinstallation"
            >
              <i class="bi bi-arrow-repeat"></i>
              <span class="d-none d-lg-inline">&nbsp;Regenerate</span>
            </router-link>
            <router-link 
              :to="`/workspaces/${agent.workspace_id}/agents/${agent.id}/edit`"
              class="btn btn-sm btn-outline-success"
              title="Edit agent"
            >
              <i class="bi bi-pencil"></i>
              <span class="d-none d-lg-inline">&nbsp;Edit</span>
            </router-link>
            <router-link 
              :to="`/workspaces/${agent.workspace_id}/agents/${agent.id}`"
              class="btn btn-sm btn-primary"
              title="View agent details"
            >
              View&nbsp;<i class="bi bi-chevron-right"></i>
            </router-link>
          </div>
        </AgentCard>
      </div>
    </div>
  </div>
</template>

<style scoped>
/* View Toggle */
.view-toggle {
  display: flex;
  gap: 0.5rem;
  flex-wrap: wrap;
}

/* A wider gap and a rule separate the three groups of views. */
.view-toggle .view-group-start {
  margin-left: 1rem;
  position: relative;
}
.view-toggle .view-group-start::before {
  content: "";
  position: absolute;
  left: calc(-0.75rem - 1px);
  top: 20%;
  bottom: 20%;
  width: 1px;
  background: var(--nw-border-strong);
}

.view-what {
  max-width: 80ch;
  font-size: 0.9rem;
  color: var(--nw-text-muted);
}

.view-toggle .btn {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  min-height: 44px;
}

/* Mobile-first stats container */
.stats-container {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 1rem;
}

/* Tablet+: auto-fit */
@media (min-width: 768px) {
  .stats-container {
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  }
}

.stat-card {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: 8px;
  padding: 1.5rem;
  display: flex;
  align-items: center;
  gap: 1rem;
  transition: box-shadow 0.2s, transform 0.2s, outline-color 0.2s;
  /* it's a <button> (filter toggle) */
  width: 100%;
  font: inherit;
  text-align: left;
  color: inherit;
  cursor: pointer;
  outline: 2px solid transparent;
  outline-offset: 2px;
}

.stat-card:focus-visible {
  outline-color: var(--nw-accent-ring);
}

.stat-card.active {
  outline-color: currentColor;
}
.stat-card.success.active { color: var(--nw-status-healthy); }
.stat-card.warning.active { color: var(--nw-status-degraded); }
.stat-card.danger.active  { color: var(--nw-status-critical); }

.stat-content { display: flex; flex-direction: column; }
.stat-value,
.stat-label { display: block; }

.stat-card:hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
  transform: translateY(-2px);
}

.stat-card.success {
  border-color: var(--nw-status-healthy);
  background: var(--nw-status-healthy-soft);
}

.stat-card.success .stat-icon {
  color: var(--nw-status-healthy);
}

.stat-card.warning {
  border-color: var(--nw-status-degraded);
  background: var(--nw-status-degraded-soft);
}

.stat-card.warning .stat-icon {
  color: var(--nw-status-degraded);
}

.stat-card.danger {
  border-color: var(--nw-status-critical);
  background: var(--nw-status-critical-soft);
}

.stat-card.danger .stat-icon {
  color: var(--nw-status-critical);
}

.stat-icon {
  font-size: 2rem;
  color: var(--nw-text-muted);
}

.stat-content {
  flex: 1;
}

.stat-value {
  font-size: 1.875rem;
  font-weight: 700;
  color: var(--nw-text);
  line-height: 1;
}

.stat-label {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  margin-top: 0.25rem;
}

/* Filter Bar */
.filter-bar {
  display: flex;
  gap: 1rem;
  flex-wrap: wrap;
}

.search-box {
  flex: 1;
  min-width: 250px;
  position: relative;
}

.search-icon {
  position: absolute;
  left: 1rem;
  top: 50%;
  transform: translateY(-50%);
  color: var(--nw-text-muted);
  pointer-events: none;
}

.search-box input {
  padding-left: 2.75rem;
  border-radius: 8px;
  border: 1px solid var(--nw-border);
}

.search-box input:focus {
  border-color: var(--nw-accent);
  box-shadow: var(--nw-focus-ring);
}

.sort-dropdown {
  display: flex;
  align-items: center;
  min-width: 200px;
}

.sort-dropdown .form-select {
  border-radius: 8px;
  border: 1px solid var(--nw-border);
}

/* Empty States */

/* Mobile-first responsive agents grid */
.agents-grid {
  display: grid;
  gap: 1rem;
  grid-template-columns: 1fr;
}

/* Tablet: 2 columns */
@media (min-width: 640px) {
  .agents-grid {
    grid-template-columns: repeat(2, 1fr);
  }
}

/* Desktop: auto-fill */
@media (min-width: 1024px) {
  .agents-grid {
    grid-template-columns: repeat(auto-fill, minmax(350px, 1fr));
  }
}

.agent-card-wrapper {
  display: flex;
}

.agent-card-wrapper :deep(.card) {
  width: 100%;
  transition: all 0.2s;
  border: 1px solid var(--nw-border);
}

.agent-card-wrapper :deep(.card):hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
  transform: translateY(-2px);
}

/* Agent Card Content */
.last-seen-badge {
  font-size: 0.75rem;
  color: var(--nw-text-muted);
  background: var(--nw-surface-hover);
  padding: 0.25rem 0.5rem;
  border-radius: 4px;
}

.agent-card-content {
  padding: 1rem;
  flex: 1;
}

.credentials-section {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
}

.agent-stats {
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
}

.mini-stat {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.875rem;
  color: var(--nw-text-muted);
}

.target-health { color: var(--nw-text); font-weight: 500; }
.target-health--healthy i { color: var(--nw-status-healthy-fg); }
.target-health--degraded i { color: var(--nw-status-degraded-fg); }
.target-health--critical i { color: var(--nw-status-critical-fg); }
.target-health--blocked i { color: var(--nw-status-blocked-fg); }

.mini-stat i {
  width: 1rem;
  text-align: center;
}

.agent-actions {
  padding: 1rem;
  background: var(--nw-surface-sunken);
  border-top: 1px solid var(--nw-border);
  display: flex;
  gap: 0.5rem;
  justify-content: flex-end;
  flex-wrap: wrap;
}

/* Button Improvements */
.btn {
  transition: all 0.2s;
}

.btn-sm {
  padding: 0.375rem 0.75rem;
  font-size: 0.875rem;
}

/* Responsive Adjustments */
@media (max-width: 576px) {
  .stats-container {
    grid-template-columns: repeat(2, 1fr);
  }
  
  .stat-card {
    padding: 1rem;
  }
  
  .stat-icon {
    font-size: 1.5rem;
  }
  
  .stat-value {
    font-size: 1.5rem;
  }
  
  .view-toggle {
    display: grid;
    grid-template-columns: repeat(2, 1fr);
    gap: 0.5rem;
  }
  
  .view-toggle .btn {
    padding: 0.5rem;
    font-size: 0.875rem;
  }

  .view-toggle .view-group-start {
    margin-left: 0;
  }

  .view-toggle .view-group-start::before {
    display: none;
  }
  
  .filter-bar {
    flex-direction: column;
  }
  
  .search-box,
  .sort-dropdown {
    width: 100%;
  }
  
  .agent-actions {
    justify-content: stretch;
  }
  
  .agent-actions .btn {
    flex: 1;
    text-align: center;
    min-height: 44px;
  }
}

@media (max-width: 768px) {
  .agent-actions .btn-sm {
    padding: 0.5rem;
    min-height: 44px;
  }
}

/* Loading Animation */
@keyframes pulse {
  0%, 100% {
    opacity: 1;
  }
  50% {
    opacity: 0.5;
  }
}

.loading {
  animation: pulse 2s cubic-bezier(0.4, 0, 0.6, 1) infinite;
}

/* Online agent pulse animation */
@keyframes online-pulse {
  0%, 100% {
    box-shadow: 0 0 0 0 rgba(16, 185, 129, 0.4);
  }
  50% {
    box-shadow: 0 0 0 4px rgba(16, 185, 129, 0);
  }
}

.agent-online-pulse :deep(.card) {
  animation: online-pulse 2s ease-in-out infinite;
}
</style>