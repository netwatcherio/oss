<script lang="ts" setup>
import {computed, defineAsyncComponent, onMounted, onUnmounted, reactive, ref} from "vue";
import core from "@/core";
import Title from "@/components/Title.vue";
import Loader from "@/components/Loader.vue";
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
import {useAgentStatus, type AgentStatusTier} from "@/composables/useAgentStatus";
import {useQueryState} from "@/composables/useQueryState";
import {toast} from "@/composables/useToast";
import {errorMessage} from "@/utils/errors";

const WORKSPACE_VIEWS = ['grid', 'network', 'globe', 'matrix', 'status', 'routes', 'mesh'] as const;
type WorkspaceView = typeof WORKSPACE_VIEWS[number];
const SORT_OPTIONS = ['status', 'name', 'location', 'updated'] as const;
type SortOption = typeof SORT_OPTIONS[number];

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
  netInfoByAgent: {} as Record<number, NetInfoPayload>,
  ready: false,
  loading: true,
  loadingNetInfo: false,
  loadError: null as string | null,
  pollFailures: 0,
  // URL-backed (?q=, ?sort=, ?view=) so the view survives refresh and can be shared.
  // reactive() unwraps these refs, so `state.currentView = 'matrix'` writes through.
  searchQuery: useQueryState('q', ''),
  sortBy: useQueryState<SortOption>('sort', 'status', { allowed: SORT_OPTIONS }),
  currentView: useQueryState<WorkspaceView>('view', 'grid', { allowed: WORKSPACE_VIEWS }),
})

// Permissions based on user's role in this workspace
const permissions = computed(() => usePermissions(state.workspace.my_role));

// Fetch all net-infos for currently loaded agents and populate state
async function fetchAllNetInfo(workspaceId: string) {
  state.loadingNetInfo = true
  try {
    return await Promise.all(
        state.agents.map(async (agent) => {
          try {
            // Assumes ProbeService.netInfo returns an array of ProbeData for that agent
            const res = await ProbeService.netInfo(workspaceId, agent.id)
            // Store
            state.netInfoByAgent[agent.id] = res.payload as NetInfoPayload
          } catch (e) {
            // On per-agent error, just initialize empty so callers can rely on key presence
            state.netInfoByAgent[agent.id] = {} as NetInfoPayload
          }
        })
    )
  } finally {
    state.loadingNetInfo = false
  }
}

let router = core.router()

// Computed properties for filtering and sorting
const filteredAgents = computed(() => {
  let filtered = state.agents;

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
        return new Date(b.updated_at).getTime() - new Date(a.updated_at).getTime();
      default:
        return 0;
    }
  });
});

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

    const ws = await WorkspaceService.get(id)
    state.workspace = ws as Workspace

    const res = await AgentService.list(id)
    state.agents = res.data
    state.ready = state.agents.length > 0

    // fetch all net infos for loaded agents
    await fetchAllNetInfo(id)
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

  // Poll agents every 30 seconds to get updated_at from server
  agentPollInterval = setInterval(refreshAgents, 30000);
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
    <div class="stats-container mb-4" v-if="!state.loading && !state.loadError">
      <div class="stat-card">
        <div class="stat-icon">
          <i class="bi bi-server"></i>
        </div>
        <div class="stat-content">
          <div class="stat-value">{{ state.agents.length }}</div>
          <div class="stat-label">Total Agents</div>
        </div>
      </div>
      <div class="stat-card success">
        <div class="stat-icon">
          <i class="bi bi-check-circle-fill"></i>
        </div>
        <div class="stat-content">
          <div class="stat-value">{{ onlineAgentsCount }}</div>
          <div class="stat-label">Online</div>
        </div>
      </div>
      <div class="stat-card warning" v-if="staleAgentsCount > 0">
        <div class="stat-icon">
          <i class="bi bi-exclamation-circle-fill"></i>
        </div>
        <div class="stat-content">
          <div class="stat-value">{{ staleAgentsCount }}</div>
          <div class="stat-label">Stale</div>
        </div>
      </div>
      <div class="stat-card danger">
        <div class="stat-icon">
          <i class="bi bi-x-circle-fill"></i>
        </div>
        <div class="stat-content">
          <div class="stat-value">{{ offlineAgentsCount }}</div>
          <div class="stat-label">Offline</div>
        </div>
      </div>
    </div>

    <!-- View Toggle -->
    <div class="view-toggle mb-3" role="group" aria-label="Workspace view" v-if="!state.loading && !state.loadError && state.agents.length > 0">
      <button 
        @click="state.currentView = 'grid'" 
        class="btn" 
        type="button"
        :aria-pressed="state.currentView === 'grid'"
        :class="state.currentView === 'grid' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-grid-3x3-gap"></i> Agents Grid
      </button>
      <button 
        @click="state.currentView = 'network'" 
        class="btn" 
        type="button"
        :aria-pressed="state.currentView === 'network'"
        :class="state.currentView === 'network' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-diagram-3"></i> Network Map
      </button>
      <button
        @click="state.currentView = 'globe'"
        class="btn"
        type="button"
        :aria-pressed="state.currentView === 'globe'"
        :class="state.currentView === 'globe' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-globe2"></i> Globe
      </button>
      <button 
        @click="state.currentView = 'matrix'" 
        class="btn" 
        type="button"
        :aria-pressed="state.currentView === 'matrix'"
        :class="state.currentView === 'matrix' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-grid"></i> Connectivity Matrix
      </button>
      <button
        @click="state.currentView = 'status'"
        class="btn"
        type="button"
        :aria-pressed="state.currentView === 'status'"
        :class="state.currentView === 'status' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-cpu"></i> Health Summary
      </button>
      <button
        @click="state.currentView = 'mesh'"
        class="btn"
        type="button"
        :aria-pressed="state.currentView === 'mesh'"
        :class="state.currentView === 'mesh' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-bezier2"></i> Health Mesh
      </button>
      <button 
        @click="state.currentView = 'routes'" 
        class="btn" 
        type="button"
        :aria-pressed="state.currentView === 'routes'"
        :class="state.currentView === 'routes' ? 'btn-primary' : 'btn-outline-secondary'"
      >
        <i class="bi bi-diagram-2"></i> Route Analysis
      </button>
    </div>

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

    <!-- Agent Health Mesh View (chord diagram + path table) -->
    <div v-if="state.currentView === 'mesh' && !state.loading && state.workspace.id" class="mb-4">
      <HealthMeshView :workspace-id="state.workspace.id" />
    </div>

    <!-- Route Analysis View -->
    <div v-if="state.currentView === 'routes' && !state.loading && state.workspace.id" class="mb-4">
      <RoutePathAnalysis :workspace-id="state.workspace.id" />
    </div>

    <!-- Loading State -->
    <div v-if="state.loading" class="text-center py-5">
      <Loader />
      <p class="text-muted mt-3">Loading agents...</p>
    </div>

    <!-- Load Error State -->
    <div v-else-if="state.loadError" class="empty-state card">
      <div class="empty-state-icon">
        <i class="bi bi-exclamation-triangle"></i>
      </div>
      <h5>Couldn't load this workspace</h5>
      <p class="text-muted" role="alert">{{ state.loadError }}</p>
      <button type="button" class="btn btn-primary" @click="loadWorkspace">
        <i class="bi bi-arrow-clockwise"></i>&nbsp;Try again
      </button>
    </div>

    <!-- Empty State -->
    <div v-else-if="state.agents.length === 0" class="empty-state card">
      <div class="empty-state-icon">
        <i class="bi bi-server"></i>
      </div>
      <h5>No agents yet</h5>
      <p class="text-muted" v-if="permissions.canEdit.value">Create your first agent to start monitoring your network.</p>
      <p class="text-muted" v-else>An admin of this workspace needs to add an agent before there's anything to show.</p>
      <router-link v-if="permissions.canEdit.value" :to="`/workspaces/${state.workspace.id}/agents/new`" class="btn btn-primary">
        <i class="bi bi-plus-lg"></i>&nbsp;Create First Agent
      </router-link>
    </div>

    <!-- No Results State -->
    <div v-else-if="state.currentView === 'grid' && filteredAgents.length === 0" class="empty-state card">
      <div class="empty-state-icon">
        <i class="bi bi-search"></i>
      </div>
      <h5>No agents found</h5>
      <p class="text-muted">Try adjusting your search criteria.</p>
      <button type="button" @click="state.searchQuery = ''" class="btn btn-outline-primary">
        Clear Search
      </button>
    </div>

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
              {{ getLastSeenText(agent) }}
            </div>
          </template>
          
          <div class="agent-card-content">
          <!--      todo add section panel on agent creation for pin      -->
            
            <div class="agent-stats">
              <div class="mini-stat" v-if="state.netInfoByAgent[agent.id]?.internet_provider">
                <i class="bi bi-signpost"></i>
                <span>{{ state.netInfoByAgent[agent.id]?.internet_provider }} </span>
              </div>

              <div class="mini-stat">
                <i class="bi bi-clock"></i>
                <span>{{ getLastSeenText(agent) }}</span>
              </div>
              <div class="mini-stat" v-if="agent.location">
                <i class="bi bi-geo-alt-fill"></i>
                <span>{{ agent.location }}</span>
              </div>
              <div class="mini-stat" v-if="agent.version">
                <i class="bi bi-hammer"></i>
                <span>{{agent.version}}</span>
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
  background: white;
  border: 1px solid #e5e7eb;
  border-radius: 8px;
  padding: 1.5rem;
  display: flex;
  align-items: center;
  gap: 1rem;
  transition: all 0.2s;
}

.stat-card:hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
  transform: translateY(-2px);
}

.stat-card.success {
  border-color: #10b981;
  background: #f0fdf4;
}

.stat-card.success .stat-icon {
  color: #10b981;
}

.stat-card.warning {
  border-color: #f59e0b;
  background: #fffbeb;
}

.stat-card.warning .stat-icon {
  color: #f59e0b;
}

.stat-card.danger {
  border-color: #ef4444;
  background: #fef2f2;
}

.stat-card.danger .stat-icon {
  color: #ef4444;
}

.stat-icon {
  font-size: 2rem;
  color: #6b7280;
}

.stat-content {
  flex: 1;
}

.stat-value {
  font-size: 1.875rem;
  font-weight: 700;
  color: #1f2937;
  line-height: 1;
}

.stat-label {
  font-size: 0.875rem;
  color: #6b7280;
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
  color: #6b7280;
  pointer-events: none;
}

.search-box input {
  padding-left: 2.75rem;
  border-radius: 8px;
  border: 1px solid #e5e7eb;
}

.search-box input:focus {
  border-color: #3b82f6;
  box-shadow: 0 0 0 3px rgba(59, 130, 246, 0.1);
}

.sort-dropdown {
  display: flex;
  align-items: center;
  min-width: 200px;
}

.sort-dropdown .form-select {
  border-radius: 8px;
  border: 1px solid #e5e7eb;
}

/* Empty States */
.empty-state {
  text-align: center;
  padding: 4rem 2rem;
  background: white;
  border-radius: 8px;
}

.empty-state-icon {
  font-size: 4rem;
  color: #e5e7eb;
  margin-bottom: 1.5rem;
}

.empty-state h5 {
  margin-bottom: 0.75rem;
  color: #1f2937;
}

.empty-state p {
  margin-bottom: 1.5rem;
}

/* .empty-state is also a Bootstrap .card (flex column): keep actions at their
   natural width, and undo the global `.empty-state i` icon sizing inside buttons. */
.empty-state {
  align-items: center;
}
.empty-state .btn i {
  font-size: inherit;
  display: inline;
  margin: 0;
}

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
  border: 1px solid #e5e7eb;
}

.agent-card-wrapper :deep(.card):hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1);
  transform: translateY(-2px);
}

/* Agent Card Content */
.last-seen-badge {
  font-size: 0.75rem;
  color: #6b7280;
  background: #f3f4f6;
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
  color: #6b7280;
}

.mini-stat i {
  width: 1rem;
  text-align: center;
}

.agent-actions {
  padding: 1rem;
  background: #f9fafb;
  border-top: 1px solid #e5e7eb;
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