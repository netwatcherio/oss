<script setup lang="ts">
import { primaryProbe } from '@/utils/probeGrouping';
import { reversePathStatus, reverseLastRun, sampleText, sampleTitle, type ReversePathStats } from '@/utils/pathSamples';
import { computed, ref } from 'vue';
import type { Agent, Probe } from '@/types';
import { useAgentStatus, type AgentStatusTier } from '@/composables/useAgentStatus';
import { since } from '@/time';
import ProbeHealthPopup from '@/components/analysis/ProbeHealthPopup.vue';
import ProbeAnalysisView from '@/components/analysis/ProbeAnalysisView.vue';

interface ProbeGroup {
  key: string;
  probes: Probe[];
  kind: 'agent' | 'host' | 'local';
  id: string | number;
  label: string;
  types: string[];
  perType: Record<string, { count: number; enabled: number }>;
  /**
   * Present for reverse-probe groups (probes owned by another agent that
   * target this one). Drives the "configured on Agent X" affordance and
   * the cross-agent navigation link.
   */
  reverseOwner?: {
    agentId: number;
    agentName: string;
    workspaceId: number;
    bidirectional: boolean;
  };
}

interface ProbeGroupStats {
  lastRun?: string;
  successRate?: number;
  avgResponseTime?: number;
  status?: 'healthy' | 'warning' | 'critical' | 'unknown';
  isLoading?: boolean;
  hasData?: boolean;
}

interface Props {
  loadingProbes: boolean;
  totalProbes: number;
  targetGroups: ProbeGroup[];
  /**
   * AGENT-type probes owned by other agents in the same workspace whose
   * targets include this agent. Rendered as a read-only "configured
   * elsewhere" section below the owned-probe grid.
   */
  reverseGroups?: ProbeGroup[];
  groupStats: Record<string, ProbeGroupStats>;
  /** Latest results for each reverse group, both directions. */
  reverseStats?: Record<string, ReversePathStats>;
  targetAgents: Record<number, Agent>;
  agentNames: Record<number, string>;
  workspaceId: string | number;
  agentId: string | number;
}

const props = defineProps<Props>();

const agentStatus = useAgentStatus();

function getStatusColor(status?: string): string {
  switch (status) {
    case 'healthy': return 'text-success';
    case 'warning': return 'text-warning';
    case 'critical': return 'text-danger';
    default: return 'text-muted';
  }
}

function getStatusIcon(status?: string): string {
  switch (status) {
    case 'healthy': return 'bi-check-circle-fill';
    case 'warning': return 'bi-exclamation-triangle-fill';
    case 'critical': return 'bi-x-circle-fill';
    default: return 'bi-question-circle';
  }
}

// ── Detailed analysis modal ────────────────────────────────────────────
// ProbeHealthPopup's footer "View Detailed Analysis" emits `view-detail` but
// doesn't carry the probe ID, so we track which group's popup was opened
// last and surface that here when the modal opens.
const detailProbeId = ref<number | string | null>(null);
const detailProbeLabel = ref<string>('');

// `view-detail` from the popup carries the probe ID; map it to the group
// so we can also show a friendly label in the modal header.
function onPopupViewDetail(g: ProbeGroup) {
  detailProbeId.value = primaryProbe(g.probes)?.id ?? null;
  detailProbeLabel.value = g.kind === 'agent'
    ? (props.agentNames[Number(g.id)] || `Agent #${g.id}`)
    : g.label;
}

function closeDetail() {
  detailProbeId.value = null;
}
</script>

<template>
  <div class="tab-panel">
    <div class="content-section probes-section">
      <div class="section-header">
        <h5 class="section-title">
          <i class="bi bi-diagram-2"></i>
          Monitored targets
        </h5>
        <span class="badge bg-primary" v-if="!loadingProbes">
          {{ totalProbes }} Probes
        </span>
        <span class="badge bg-secondary" v-else>
          <i class="bi bi-arrow-repeat spin-animation"></i> Loading
        </span>
      </div>

      <div v-if="loadingProbes" class="probes-grid">
        <!-- Loading skeleton probes -->
        <div v-for="i in 3" :key="`skeleton-${i}`" class="probe-card skeleton">
          <div class="probe-link">
            <div class="probe-icon skeleton-box"></div>
            <div class="probe-content">
              <div class="skeleton-text probe-title-skeleton"></div>
              <div class="probe-types">
                <span class="skeleton-text probe-type-skeleton"></span>
                <span class="skeleton-text probe-type-skeleton"></span>
              </div>
              <div class="probe-stats">
                <div class="skeleton-text probe-stat-skeleton"></div>
                <div class="skeleton-text probe-stat-skeleton"></div>
              </div>
            </div>
            <i class="bi bi-chevron-right probe-arrow"></i>
          </div>
        </div>
      </div>

      <div v-else-if="targetGroups.length > 0" class="probes-grid">
        <div 
          v-for="g in targetGroups" 
          :key="g.key" 
          class="probe-card" 
          :class="{'has-issues': groupStats[g.key]?.status === 'critical'}"
        >
          <ProbeHealthPopup
            :probe-id="primaryProbe(g.probes)?.id || ''"
            :workspace-id="workspaceId"
            :agent-name="g.kind === 'agent' ? (agentNames[Number(g.id)] || `Agent #${g.id}`) : undefined"
            :target="g.kind === 'host' ? g.label : undefined"
            trigger="click"
            @view-detail="onPopupViewDetail(g)"
          >
            <template #default="{ show }">
              <div class="probe-link-wrapper">
                <router-link
                  :to="`/workspaces/${workspaceId}/agents/${agentId}/probes/${primaryProbe(g.probes)?.id || ''}`"
                  class="probe-link"
                >
                  <div class="probe-header">
                    <div class="probe-icon">
                      <i :class="g.kind === 'agent' ? 'bi bi-robot'
                      : g.kind === 'host' ? 'bi bi-diagram-2'
                      : 'bi bi-cpu'"></i>
                    </div>
                    <div class="probe-status">
                      <template v-if="g.kind === 'agent' && targetAgents[Number(g.id)] && agentStatus.getAgentStatus(targetAgents[Number(g.id)]) !== 'online'">
                        <i :class="agentStatus.getStatusIcon(agentStatus.getAgentStatus(targetAgents[Number(g.id)]))"></i>
                      </template>
                      <template v-else>
                        <i :class="`bi ${getStatusIcon(groupStats[g.key]?.status)} ${getStatusColor(groupStats[g.key]?.status)}`"></i>
                      </template>
                    </div>
                  </div>

                  <div class="probe-content">
                    <h6 class="probe-title">
                      <span v-if="g.kind==='host'">{{ g.label }}</span>
                      <span v-else-if="g.kind==='agent'">{{ agentNames[Number(g.id)] || `Agent #${g.id}` }}</span>
                      <span v-else>Local on Agent {{ g.id }}</span>
                    </h6>

                    <div class="probe-types">
                      <span v-for="t in g.types" :key="t" class="probe-type-badge">
                        {{ t }} ({{ g.perType[t].count }})
                      </span>
                    </div>

                    <div class="probe-stats" v-if="groupStats[g.key]">
                      <div v-if="groupStats[g.key].isLoading" class="probe-stat">
                        <i class="bi bi-arrow-repeat spin-animation"></i>
                        <span>Loading stats...</span>
                      </div>
                      <template v-else-if="groupStats[g.key].hasData">
                        <div class="probe-stat" v-if="groupStats[g.key].successRate !== undefined">
                          <i class="bi bi-graph-up"></i>
                          <span>{{ groupStats[g.key]!.successRate!.toFixed(groupStats[g.key]!.successRate === 100 ? 0 : 1) }}% of checks answered</span>
                        </div>
                        <div class="probe-stat" v-if="groupStats[g.key].avgResponseTime !== undefined">
                          <i class="bi bi-stopwatch"></i>
                          <span>{{ groupStats[g.key]!.avgResponseTime!.toFixed(0) }} ms average latency</span>
                        </div>
                        <div class="probe-stat" v-if="groupStats[g.key].lastRun">
                          <i class="bi bi-clock"></i>
                          <span>Last result {{ since(groupStats[g.key]!.lastRun!, true) }}</span>
                        </div>
                      </template>
                      <div v-else class="probe-stat text-muted">
                        <i class="bi bi-info-circle"></i>
                        <span>No results yet</span>
                      </div>
                      <!-- Target agent connectivity status for agent-type groups -->
                      <div v-if="g.kind === 'agent' && targetAgents[Number(g.id)]" 
                           class="probe-stat"
                           :class="agentStatus.getStatusColor(agentStatus.getAgentStatus(targetAgents[Number(g.id)]))">
                        <i :class="agentStatus.getStatusIcon(agentStatus.getAgentStatus(targetAgents[Number(g.id)]))"></i>
                        <span>Target {{ agentStatus.getStatusLabel(agentStatus.getAgentStatus(targetAgents[Number(g.id)])) }}</span>
                        <span class="text-muted" style="margin-left: 0.25rem;">· {{ agentStatus.getLastSeenText(targetAgents[Number(g.id)]) }}</span>
                      </div>
                    </div>
                  </div>

                  <i class="bi bi-chevron-right probe-arrow"></i>
                </router-link>

                <!-- AI Analysis Button -->
                <button class="ai-analysis-btn" @click.prevent="show" title="AI Analysis" aria-label="AI Analysis">
                  <i class="bi bi-robot"></i>
                </button>
              </div>
            </template>
          </ProbeHealthPopup>
        </div>
      </div>

      <div v-else-if="!loadingProbes" class="empty-state">
        <i class="bi bi-diagram-2"></i>
        <h5>No Probes Configured</h5>
        <p>Create your first probe to start monitoring</p>
        <router-link
          v-if="agentId && workspaceId"
          :to="`/workspaces/${workspaceId}/agents/${agentId}/probes/new`"
          class="btn btn-primary"
        >
          <i class="bi bi-plus-lg"></i> Create Probe
        </router-link>
      </div>
    </div>

    <!-- REVERSE PROBES SECTION: AGENT-type probes owned by OTHER agents in the
         same workspace whose targets include this agent. Read-only by design —
         editing/deletion must happen on the owning agent. -->
    <div
      v-if="(reverseGroups?.length ?? 0) > 0"
      class="content-section reverse-probes-section"
    >
      <div class="section-header">
        <h5 class="section-title">
          <i class="bi bi-arrow-down-left-circle"></i>
          Monitored by other agents
        </h5>
        <span class="badge bg-secondary">{{ reverseGroups?.length ?? 0 }}</span>
      </div>
      <p class="section-subtitle text-muted">
        Other agents test their path to this one. Inbound is their path here; return is this agent's path back. Edit these on the agent that runs them.
      </p>
      <div class="probes-grid">
        <div
          v-for="g in reverseGroups"
          :key="g.key"
          class="probe-card"
          :class="{'has-issues': reversePathStatus(reverseStats?.[g.key]) === 'critical'}"
        >
          <router-link
            v-if="g.reverseOwner"
            :to="`/workspaces/${g.reverseOwner.workspaceId}/agents/${g.reverseOwner.agentId}/probes/${primaryProbe(g.probes)?.id || ''}`"
            class="probe-link"
          >
            <div class="probe-header">
              <div class="probe-icon">
                <i class="bi bi-robot"></i>
              </div>
              <div class="probe-status">
                <i :class="`bi ${getStatusIcon(reversePathStatus(reverseStats?.[g.key]))} ${getStatusColor(reversePathStatus(reverseStats?.[g.key]))}`"></i>
              </div>
            </div>

            <div class="probe-content">
              <h6 class="probe-title">{{ g.reverseOwner.agentName }}</h6>

              <div class="probe-types">
                <span class="probe-type-badge">Runs on {{ g.reverseOwner.agentName }}</span>
                <span class="probe-type-badge">{{ g.reverseOwner.bidirectional ? 'Both directions' : 'One way' }}</span>
              </div>

              <div class="probe-stats">
                <div v-if="reverseStats?.[g.key]?.isLoading" class="probe-stat">
                  <i class="bi bi-arrow-repeat spin-animation"></i>
                  <span>Loading stats...</span>
                </div>
                <template v-else>
                  <div class="probe-stat" :class="{ 'text-muted': !reverseStats?.[g.key]?.inbound }">
                    <i class="bi bi-arrow-down-left"></i>
                    <span v-if="reverseStats?.[g.key]?.inbound" :title="sampleTitle(reverseStats[g.key].inbound!)">Inbound: {{ sampleText(reverseStats[g.key].inbound!) }}</span>
                    <span v-else>Inbound: no results yet</span>
                  </div>
                  <div class="probe-stat" :class="{ 'text-muted': !reverseStats?.[g.key]?.outbound }">
                    <i class="bi bi-arrow-up-right"></i>
                    <span v-if="reverseStats?.[g.key]?.outbound" :title="sampleTitle(reverseStats[g.key].outbound!)">Return: {{ sampleText(reverseStats[g.key].outbound!) }}</span>
                    <span v-else-if="g.reverseOwner.bidirectional">Return: no results yet</span>
                    <span v-else>Return: not tested</span>
                  </div>
                  <div class="probe-stat" v-if="reverseLastRun(reverseStats?.[g.key])">
                    <i class="bi bi-clock"></i>
                    <span>Last result {{ since(reverseLastRun(reverseStats?.[g.key])!, true) }}</span>
                  </div>
                </template>
              </div>
            </div>

            <i class="bi bi-chevron-right probe-arrow"></i>
          </router-link>
        </div>
      </div>
    </div>

    <!-- Detailed AI Analysis modal — opened from the popup's "View Detailed Analysis" footer. -->
    <Teleport to="body">
      <Transition name="modal-fade">
        <div
          v-if="detailProbeId !== null"
          class="analysis-modal-backdrop"
          @click.self="closeDetail"
        >
          <div class="analysis-modal-container">
            <div class="analysis-modal-header">
              <h3><i class="bi bi-cpu"></i> AI Analysis</h3>
              <span class="analysis-modal-subtitle">{{ detailProbeLabel }}</span>
              <button class="close-btn" @click="closeDetail">
                <i class="bi bi-x-lg"></i>
              </button>
            </div>
            <div class="analysis-modal-body">
              <ProbeAnalysisView
                :workspace-id="workspaceId"
                :probe-id="detailProbeId"
              />
            </div>
          </div>
        </div>
      </Transition>
    </Teleport>
  </div>
</template>

<style scoped>
/* AI Analysis Button */
.probe-link-wrapper {
  position: relative;
  display: flex;
  align-items: center;
}

.probe-link-wrapper .probe-link {
  flex: 1;
}

.ai-analysis-btn {
  position: absolute;
  top: 50%;
  right: 40px;
  transform: translateY(-50%);
  background: var(--bs-primary-bg-subtle);
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  padding: 6px 10px;
  cursor: pointer;
  color: var(--bs-primary);
  font-size: 14px;
  opacity: 0;
  transition: opacity 0.2s, background 0.2s;
  display: flex;
  align-items: center;
  gap: 4px;
  z-index: 5;
}

.probe-card:hover .ai-analysis-btn {
  opacity: 1;
}

.ai-analysis-btn:hover {
  background: var(--bs-primary);
  color: var(--bs-body-bg);
}

.ai-analysis-btn i {
  font-size: 14px;
}

/* --- Reverse probes section --- */
.reverse-probes-section {
  margin-top: 1.5rem;
}

.reverse-probes-section .section-subtitle {
  font-size: 0.85rem;
  margin: 0.75rem 0 0;
  padding: 0 1.25rem;
}

/* --- Detailed analysis modal (mirrors Probe.vue) --- */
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
  max-width: 760px;
  max-height: 88vh;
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
  padding: 1rem 1.25rem;
  border-bottom: 1px solid var(--bs-border-color);
  background: var(--bs-tertiary-bg);
}
.analysis-modal-header h3 {
  margin: 0;
  font-size: 1.05rem;
  font-weight: 600;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--bs-body-color);
}
.analysis-modal-subtitle {
  font-size: 0.85rem;
  color: var(--bs-secondary-color);
  font-weight: 400;
}
.analysis-modal-body {
  padding: 1.25rem;
  overflow-y: auto;
  flex: 1;
}
.analysis-modal-header .close-btn {
  margin-left: auto;
  background: none;
  border: none;
  padding: 4px 8px;
  cursor: pointer;
  color: var(--bs-secondary-color);
  font-size: 14px;
  border-radius: 4px;
  transition: background 0.15s;
}
.analysis-modal-header .close-btn:hover {
  background: var(--bs-tertiary-bg);
  color: var(--bs-body-color);
}
.modal-fade-enter-active,
.modal-fade-leave-active {
  transition: opacity 0.2s ease;
}
.modal-fade-enter-active .analysis-modal-container,
.modal-fade-leave-active .analysis-modal-container {
  transition: transform 0.2s ease, opacity 0.2s ease;
}
.modal-fade-enter-from,
.modal-fade-leave-to {
  opacity: 0;
}
.modal-fade-enter-from .analysis-modal-container,
.modal-fade-leave-to .analysis-modal-container {
  transform: scale(0.95) translateY(-10px);
  opacity: 0;
}
</style>
