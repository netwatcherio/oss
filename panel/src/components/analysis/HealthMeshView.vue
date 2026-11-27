<script lang="ts" setup>
import { ref, computed, nextTick } from 'vue'
import { usePolling } from '@/composables/usePolling'
import { ProbeDataService } from '@/services/apiService'
import type { WorkspaceHealthMesh, AgentMeshLink, AgentMeshNode } from './types'
import { gradeColors } from './types'
import HealthChordDiagram from './HealthChordDiagram.vue'

const props = defineProps<{
  workspaceId: number | string
}>()

const mesh = ref<WorkspaceHealthMesh | null>(null)
const loading = ref(true)
const error = ref('')
const lookback = ref(60)
const lookbackOptions = [
  { value: 15, label: '15m' },
  { value: 60, label: '1h' },
  { value: 360, label: '6h' },
  { value: 1440, label: '24h' },
]
const sortKey = ref<'health' | 'latency' | 'loss' | 'jitter' | 'samples' | 'path'>('health')
const sortDir = ref<'asc' | 'desc'>('asc')
const expandedKey = ref<string | null>(null)
const selectedNodeId = ref<number | null>(null)
let fetchSeq = 0

async function fetchMesh() {
  // Only the newest request may land (lookback can change mid-flight).
  const seq = ++fetchSeq
  try {
    const next = await ProbeDataService.healthMesh(props.workspaceId, { lookback: lookback.value })
    if (seq !== fetchSeq) return
    mesh.value = next
    error.value = ''
  } catch (e: any) {
    if (seq !== fetchSeq) return
    error.value = e?.message || 'Failed to fetch health mesh'
  } finally {
    if (seq === fetchSeq) loading.value = false
  }
}

function setLookback(minutes: number) {
  if (lookback.value === minutes) return
  lookback.value = minutes
  loading.value = true
  fetchMesh()
}

function gradeColor(grade: string) {
  return gradeColors[grade] || gradeColors.unknown
}

function linkKey(l: AgentMeshLink) {
  return `${l.source_agent_id}-${l.target_agent_id}`
}

const sortedLinks = computed<AgentMeshLink[]>(() => {
  const links = [...(mesh.value?.links ?? [])]
  const dir = sortDir.value === 'asc' ? 1 : -1
  switch (sortKey.value) {
    case 'path':
      return links.sort(
        (a, b) =>
          dir *
          `${a.source_agent_name}${a.target_agent_name}`.localeCompare(
            `${b.source_agent_name}${b.target_agent_name}`
          )
      )
    case 'latency':
      return links.sort((a, b) => dir * (a.metrics.avg_latency - b.metrics.avg_latency))
    case 'loss':
      return links.sort((a, b) => dir * (a.metrics.packet_loss - b.metrics.packet_loss))
    case 'jitter':
      return links.sort((a, b) => dir * (a.metrics.jitter_avg - b.metrics.jitter_avg))
    case 'samples':
      return links.sort((a, b) => dir * (a.metrics.sample_count - b.metrics.sample_count))
    default:
      // worst health first by default
      return links.sort((a, b) => dir * (a.health.overall_health - b.health.overall_health))
  }
})

function toggleSort(key: typeof sortKey.value) {
  if (sortKey.value === key) {
    sortDir.value = sortDir.value === 'asc' ? 'desc' : 'asc'
  } else {
    sortKey.value = key
    // health + path read best ascending (worst first / A-Z); metrics read
    // best descending (worst first).
    sortDir.value = key === 'health' || key === 'path' ? 'asc' : 'desc'
  }
}

const gradedNodes = computed(() => (mesh.value?.nodes ?? []).filter((n) => n.link_count > 0))

// Node summary cards, worst health first.
const nodeCards = computed(() =>
  [...gradedNodes.value].sort((a, b) => a.health.overall_health - b.health.overall_health)
)

// Worst path per agent, computed once per mesh rather than scanning every
// link for every node card on each render.
const worstPathByAgent = computed(() => {
  const out = new Map<number, AgentMeshLink>()
  for (const l of mesh.value?.links ?? []) {
    for (const id of [l.source_agent_id, l.target_agent_id]) {
      const cur = out.get(id)
      if (!cur || l.health.overall_health < cur.health.overall_health) out.set(id, l)
    }
  }
  return out
})

function worstPathFor(node: AgentMeshNode): AgentMeshLink | null {
  return worstPathByAgent.value.get(node.agent_id) ?? null
}

function toggleNode(nodeId: number) {
  selectedNodeId.value = selectedNodeId.value === nodeId ? null : nodeId
}

function toggleExpand(l: AgentMeshLink) {
  expandedKey.value = expandedKey.value === linkKey(l) ? null : linkKey(l)
}

async function onChordSelectLink(l: AgentMeshLink) {
  expandedKey.value = linkKey(l)
  sortKey.value = 'health'
  sortDir.value = 'asc'
  await nextTick()
  document.getElementById(`mesh-row-${linkKey(l)}`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })
}

function onChordSelectNode(agentId: number) {
  toggleNode(agentId)
}

function healthBarWidth(score: number) {
  return `${Math.max(0, Math.min(100, score))}%`
}

function baseSourceLabel(source: string) {
  switch (source) {
    case 'TRAFFICSIM':
      return 'TrafficSim'
    case 'PING':
      return 'Ping (no TrafficSim data)'
    case 'MTR':
      return 'MTR (sole signal)'
    default:
      return source
  }
}

// Refresh every 60s while the tab is visible
usePolling(fetchMesh, 60000)
</script>

<template>
  <div class="health-mesh-view">
    <!-- Loading -->
    <div v-if="loading" class="text-center py-5">
      <div class="spinner-border text-primary" role="status">
        <span class="visually-hidden">Loading...</span>
      </div>
      <p class="text-muted mt-2">Building agent health mesh...</p>
    </div>

    <!-- Error -->
    <div v-else-if="error" class="text-center py-5">
      <i class="bi bi-exclamation-triangle fs-1 text-warning mb-3"></i>
      <h5 class="text-muted">Health Mesh Unavailable</h5>
      <p class="text-muted small">{{ error }}</p>
      <button class="btn btn-sm btn-outline-primary" @click="fetchMesh">Retry</button>
    </div>

    <div v-else-if="mesh">
      <!-- Overall banner -->
      <div class="mesh-banner" :style="{ borderColor: gradeColor(mesh.overall_health.grade).border }">
        <div class="banner-score" :style="{ color: gradeColor(mesh.overall_health.grade).text }">
          {{ Math.round(mesh.overall_health.overall_health) }}<span class="score-denominator">/100</span>
        </div>
        <div class="banner-text">
          <div class="banner-title">Workspace mesh health — {{ mesh.overall_health.grade }}</div>
          <div class="banner-sub">
            {{ gradedNodes.length }} agents with inter-agent paths · {{ mesh.links.length }} directed paths ·
            health based on TrafficSim probes, informed by MTR path quality
          </div>
        </div>
        <div class="lookback-controls">
          <button
            v-for="opt in lookbackOptions"
            :key="opt.value"
            class="lookback-btn"
            :class="{ active: lookback === opt.value }"
            @click="setLookback(opt.value)"
          >{{ opt.label }}</button>
        </div>
      </div>

      <!-- Node summary cards -->
      <div v-if="nodeCards.length > 0" class="node-cards">
        <button
          v-for="n in nodeCards"
          :key="n.agent_id"
          class="node-card"
          :class="{ selected: selectedNodeId === n.agent_id }"
          :style="{ borderLeftColor: gradeColor(n.health.grade).text }"
          @click="toggleNode(n.agent_id)"
        >
          <div class="node-card-head">
            <span class="node-status-dot" :class="n.is_online ? 'online' : 'offline'"></span>
            <span class="node-name">{{ n.agent_name }}</span>
            <span
              class="grade-pill"
              :style="{ background: gradeColor(n.health.grade).bg, color: gradeColor(n.health.grade).text }"
            >{{ Math.round(n.health.overall_health) }}</span>
          </div>
          <div class="node-card-sub">
            {{ n.link_count }} path{{ n.link_count === 1 ? '' : 's' }}
            <template v-if="worstPathFor(n)">
              · worst: {{ worstPathFor(n)!.source_agent_name }} → {{ worstPathFor(n)!.target_agent_name }}
            </template>
          </div>
        </button>
      </div>

      <div class="mesh-layout">
        <!-- Chord diagram -->
        <div class="mesh-chart">
          <HealthChordDiagram
            :mesh="mesh"
            :selected-link="expandedKey"
            @select-link="onChordSelectLink"
            @select-node="onChordSelectNode"
          />
        </div>

        <!-- Links table -->
        <div class="mesh-table" v-if="mesh.links.length > 0">
          <div class="table-header">
            <span class="table-title">Agent-to-Agent Paths</span>
            <span class="table-hint">click a row for probe breakdown</span>
          </div>
          <table class="table table-sm links-table">
            <thead>
              <tr>
                <th class="sortable" @click="toggleSort('path')">
                  Path <span v-if="sortKey === 'path'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="num sortable" @click="toggleSort('health')">
                  Health <span v-if="sortKey === 'health'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="num sortable" @click="toggleSort('latency')">
                  Latency <span v-if="sortKey === 'latency'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="num sortable" @click="toggleSort('loss')">
                  Loss <span v-if="sortKey === 'loss'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="num sortable" @click="toggleSort('jitter')">
                  Jitter <span v-if="sortKey === 'jitter'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="sortable" @click="toggleSort('samples')">
                  Probes <span v-if="sortKey === 'samples'" class="sort-arrow">{{ sortDir === 'asc' ? '▲' : '▼' }}</span>
                </th>
                <th class="expand-col"></th>
              </tr>
            </thead>
            <tbody>
              <template v-for="l in sortedLinks" :key="linkKey(l)">
                <tr
                  :id="`mesh-row-${linkKey(l)}`"
                  class="link-row"
                  :class="{ expanded: expandedKey === linkKey(l) }"
                  @click="toggleExpand(l)"
                >
                  <td class="path-cell">{{ l.source_agent_name }} <i class="bi bi-arrow-right path-arrow"></i> {{ l.target_agent_name }}</td>
                  <td class="num">
                    <span class="grade-pill" :style="{ background: gradeColor(l.health.grade).bg, color: gradeColor(l.health.grade).text }">
                      {{ Math.round(l.health.overall_health) }} · {{ l.health.grade }}
                    </span>
                  </td>
                  <td class="num">{{ l.metrics.avg_latency.toFixed(1) }}ms</td>
                  <td class="num">{{ l.metrics.packet_loss.toFixed(2) }}%</td>
                  <td class="num">{{ l.metrics.jitter_avg > 0 ? l.metrics.jitter_avg.toFixed(1) + 'ms' : '—' }}</td>
                  <td class="types-cell">{{ l.probe_types.join(' + ') }} <span class="samples">({{ l.metrics.sample_count }})</span></td>
                  <td class="expand-col">
                    <i class="bi" :class="expandedKey === linkKey(l) ? 'bi-chevron-up' : 'bi-chevron-down'"></i>
                  </td>
                </tr>
                <!-- Drill-down: per-probe-type breakdown + score components -->
                <tr v-if="expandedKey === linkKey(l)" class="detail-row">
                  <td colspan="7">
                    <div class="detail-panel">
                      <div class="detail-section">
                        <div class="detail-heading">Score basis</div>
                        <div class="detail-line">
                          Based on <strong>{{ baseSourceLabel(l.base_source) }}</strong>
                          <template v-if="l.mtr_penalty > 0">
                            · <span class="mtr-penalty">−{{ l.mtr_penalty.toFixed(1) }} pts from MTR path quality</span>
                          </template>
                          <template v-else-if="l.base_source !== 'MTR' && l.probe_types.includes('MTR')">
                            · MTR path quality nominal (no penalty)
                          </template>
                        </div>
                        <div class="score-bars">
                          <div class="score-bar-row">
                            <span class="score-bar-label">Latency</span>
                            <div class="score-bar-track">
                              <div class="score-bar-fill" :style="{ width: healthBarWidth(l.health.latency_score), background: gradeColor(l.health.grade).text }"></div>
                            </div>
                            <span class="score-bar-value">{{ Math.round(l.health.latency_score) }}</span>
                          </div>
                          <div class="score-bar-row">
                            <span class="score-bar-label">Loss</span>
                            <div class="score-bar-track">
                              <div class="score-bar-fill" :style="{ width: healthBarWidth(l.health.packet_loss_score), background: gradeColor(l.health.grade).text }"></div>
                            </div>
                            <span class="score-bar-value">{{ Math.round(l.health.packet_loss_score) }}</span>
                          </div>
                          <div class="score-bar-row">
                            <span class="score-bar-label">MOS</span>
                            <div class="score-bar-track">
                              <div class="score-bar-fill" :style="{ width: healthBarWidth(((l.health.mos_score - 1) / 3.5) * 100), background: gradeColor(l.health.grade).text }"></div>
                            </div>
                            <span class="score-bar-value">{{ l.health.mos_score.toFixed(2) }}</span>
                          </div>
                        </div>
                      </div>
                      <div class="detail-section">
                        <div class="detail-heading">Probe breakdown</div>
                        <table class="table table-sm breakdown-table">
                          <thead>
                            <tr>
                              <th>Type</th>
                              <th class="num">Latency</th>
                              <th class="num">Loss</th>
                              <th class="num">Jitter</th>
                              <th class="num">Samples</th>
                              <th>Role</th>
                            </tr>
                          </thead>
                          <tbody>
                            <tr v-for="b in l.probe_metrics" :key="b.type">
                              <td class="breakdown-type">{{ b.type }}</td>
                              <td class="num">{{ b.metrics.avg_latency.toFixed(1) }}ms</td>
                              <td class="num">{{ b.metrics.packet_loss.toFixed(2) }}%</td>
                              <td class="num">{{ b.metrics.jitter_avg > 0 ? b.metrics.jitter_avg.toFixed(1) + 'ms' : '—' }}</td>
                              <td class="num">{{ b.metrics.sample_count }}</td>
                              <td class="role-cell">
                                <span v-if="b.type === l.base_source" class="role-badge base">score base</span>
                                <span v-else-if="b.type === 'MTR'" class="role-badge influence">influences score</span>
                                <span v-else class="role-badge">reference</span>
                              </td>
                            </tr>
                          </tbody>
                        </table>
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
  </div>
</template>

<style scoped>
.mesh-banner {
  display: flex;
  align-items: center;
  gap: 1rem;
  border: 1px solid;
  border-radius: 8px;
  padding: 0.75rem 1rem;
  margin-bottom: 1rem;
}
.banner-score {
  font-size: 2rem;
  font-weight: 700;
  line-height: 1;
}
.score-denominator {
  font-size: 0.9rem;
  font-weight: 400;
  opacity: 0.6;
}
.banner-text {
  flex: 1;
  min-width: 0;
}
.banner-title {
  font-weight: 600;
  text-transform: capitalize;
}
.banner-sub {
  font-size: 0.8rem;
  color: var(--bs-secondary-color);
}
.lookback-controls {
  display: flex;
  gap: 0.25rem;
  align-self: center;
}
.lookback-btn {
  border: 1px solid var(--bs-border-color);
  background: transparent;
  color: var(--bs-secondary-color);
  border-radius: 4px;
  padding: 0.15rem 0.6rem;
  font-size: 0.75rem;
}
.lookback-btn.active {
  background: var(--bs-primary);
  border-color: var(--bs-primary);
  color: #fff;
}
.node-cards {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 0.5rem;
  margin-bottom: 1rem;
}
.node-card {
  text-align: left;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-left: 3px solid transparent;
  border-radius: 6px;
  padding: 0.5rem 0.75rem;
  cursor: pointer;
  transition: background 0.15s;
}
.node-card:hover {
  background: var(--bs-tertiary-bg);
}
.node-card.selected {
  border-color: var(--bs-primary);
  box-shadow: 0 0 0 1px var(--bs-primary);
}
.node-card-head {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}
.node-status-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
}
.node-status-dot.online {
  background: var(--bs-success);
}
.node-status-dot.offline {
  background: var(--bs-secondary);
}
.node-name {
  font-weight: 600;
  font-size: 0.85rem;
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.node-card-sub {
  font-size: 0.72rem;
  color: var(--bs-secondary-color);
  margin-top: 0.2rem;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.mesh-layout {
  display: grid;
  grid-template-columns: minmax(320px, 560px) 1fr;
  gap: 1.5rem;
  align-items: start;
}
@media (max-width: 992px) {
  .mesh-layout {
    grid-template-columns: 1fr;
  }
}
.table-header {
  display: flex;
  justify-content: space-between;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 0.5rem;
  margin-bottom: 0.5rem;
}
.table-title {
  font-weight: 600;
}
.table-hint {
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
}
.links-table {
  font-size: 0.85rem;
}
.links-table .num {
  text-align: right;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.links-table th.sortable {
  cursor: pointer;
  user-select: none;
  white-space: nowrap;
}
.links-table th.sortable:hover {
  color: var(--bs-primary);
}
.sort-arrow {
  font-size: 0.65rem;
}
.link-row {
  cursor: pointer;
}
.link-row.expanded {
  background: var(--bs-tertiary-bg);
}
.path-cell {
  white-space: nowrap;
}
.path-arrow {
  color: var(--bs-secondary-color);
  font-size: 0.75rem;
}
.grade-pill {
  display: inline-block;
  border-radius: 10px;
  padding: 0.05rem 0.5rem;
  font-size: 0.75rem;
  white-space: nowrap;
  text-transform: capitalize;
}
.types-cell {
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
  white-space: nowrap;
}
.samples {
  opacity: 0.7;
}
.expand-col {
  width: 1.5rem;
  color: var(--bs-secondary-color);
}
.detail-row > td {
  background: var(--bs-tertiary-bg);
  border-top: none;
  padding: 0.75rem 1rem;
}
.detail-panel {
  display: grid;
  grid-template-columns: minmax(240px, 1fr) minmax(280px, 2fr);
  gap: 1.25rem;
}
@media (max-width: 1200px) {
  .detail-panel {
    grid-template-columns: 1fr;
  }
}
.detail-heading {
  font-weight: 600;
  font-size: 0.8rem;
  margin-bottom: 0.4rem;
}
.detail-line {
  font-size: 0.8rem;
  color: var(--bs-secondary-color);
  margin-bottom: 0.6rem;
}
.mtr-penalty {
  color: var(--bs-warning);
  font-weight: 600;
}
.score-bars {
  display: flex;
  flex-direction: column;
  gap: 0.35rem;
}
.score-bar-row {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.75rem;
}
.score-bar-label {
  width: 3.5rem;
  color: var(--bs-secondary-color);
}
.score-bar-track {
  flex: 1;
  height: 6px;
  border-radius: 3px;
  background: var(--bs-border-color);
  overflow: hidden;
}
.score-bar-fill {
  height: 100%;
  border-radius: 3px;
}
.score-bar-value {
  width: 2.5rem;
  text-align: right;
  font-variant-numeric: tabular-nums;
}
.breakdown-table {
  font-size: 0.78rem;
  margin-bottom: 0;
}
.breakdown-table .num {
  text-align: right;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.breakdown-type {
  font-weight: 600;
}
.role-badge {
  display: inline-block;
  border-radius: 8px;
  padding: 0.02rem 0.45rem;
  font-size: 0.7rem;
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  white-space: nowrap;
}
.role-badge.base {
  background: rgba(var(--bs-primary-rgb), 0.15);
  color: var(--bs-primary);
}
.role-badge.influence {
  background: rgba(var(--bs-warning-rgb), 0.15);
  color: var(--bs-warning);
}
</style>
