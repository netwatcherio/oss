<script lang="ts" setup>
import { ref, computed, watch } from 'vue'
import { usePolling } from '@/composables/usePolling'
import type { ConnectivityMatrix, ConnectivityMatrixEntry, ProbeStatusSummary, TargetLabel, AgentSummary } from '@/types'
import MatrixCell from './MatrixCell.vue'
import HistoryStrip from './HistoryStrip.vue'
import request from '@/services/request'
import { entryStatus } from '@/utils/agentHealth'
import { severityOf, isIssue, countFlaps, fmtLatency, fmtLossPct, testLabel, STATUSES, STATUS_LABEL, STATUS_ICON, type LinkStatus } from '@/utils/status'

const props = defineProps<{
  workspaceId: number
}>()

const loading = ref(true)
const error = ref<string | null>(null)
const matrixData = ref<ConnectivityMatrix | null>(null)

// Persisted view preferences
const STORAGE_KEY = 'connectivity-matrix-prefs'
const savedPrefs = (() => {
  try {
    return JSON.parse(localStorage.getItem(STORAGE_KEY) || '{}')
  } catch {
    return {}
  }
})()
const selectedLookback = ref<number>(savedPrefs.lookback ?? 15)
const offlineExpanded = ref<boolean>(savedPrefs.offlineExpanded ?? false)
const viewMode = ref<'detailed' | 'compact'>(savedPrefs.viewMode === 'compact' ? 'compact' : 'detailed')
const issuesOnly = ref<boolean>(savedPrefs.issuesOnly ?? false)
const search = ref('')
watch([selectedLookback, offlineExpanded, viewMode, issuesOnly], () => {
  localStorage.setItem(STORAGE_KEY, JSON.stringify({
    lookback: selectedLookback.value,
    offlineExpanded: offlineExpanded.value,
    viewMode: viewMode.value,
    issuesOnly: issuesOnly.value,
  }))
})

const selectedCell = ref<{ entry: ConnectivityMatrixEntry; rect: DOMRect } | null>(null)
const selectedTarget = ref<{ target: TargetLabel; rect: DOMRect } | null>(null)
let fetchSeq = 0

// Fetch matrix data from backend
async function fetchMatrix() {
  // Only the newest request may land: a lookback change while an older
  // request is in flight must not be overwritten by the stale response.
  const seq = ++fetchSeq
  try {
    loading.value = true
    error.value = null
    const response = await request.get<ConnectivityMatrix>(
      `/workspaces/${props.workspaceId}/connectivity-matrix?lookback=${selectedLookback.value}`
    )
    if (seq !== fetchSeq) return
    matrixData.value = response.data
  } catch (e) {
    if (seq !== fetchSeq) return
    error.value = e instanceof Error ? e.message : 'Unknown error'
    console.error('Failed to fetch matrix:', e)
  } finally {
    if (seq === fetchSeq) loading.value = false
  }
}

// Prebuilt lookup map: O(1) per cell instead of scanning all entries per render
const entryMap = computed(() => {
  const map = new Map<string, ConnectivityMatrixEntry>()
  for (const e of matrixData.value?.entries ?? []) {
    map.set(`${e.source_agent_id}:${e.target_id}`, e)
  }
  return map
})

// Get entry for a specific source-target pair
function getEntry(sourceId: number, targetId: string): ConnectivityMatrixEntry | undefined {
  return entryMap.value.get(`${sourceId}:${targetId}`)
}

// Handle cell click for popover
function handleCellClick(entry: ConnectivityMatrixEntry | undefined, event: MouseEvent) {
  if (!entry || entry.probe_status.length === 0) return
  selectedTarget.value = null // Close target popup if open
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  selectedCell.value = { entry, rect }
}

// Handle column header click
function handleTargetClick(target: TargetLabel, event: MouseEvent) {
  selectedCell.value = null // Close cell popup if open
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  selectedTarget.value = { target, rect }
}

// Handle source row header click
const selectedSource = ref<{ source: AgentSummary; rect: DOMRect } | null>(null)

function handleSourceClick(source: AgentSummary, event: MouseEvent) {
  selectedCell.value = null
  selectedTarget.value = null
  const rect = (event.currentTarget as HTMLElement).getBoundingClientRect()
  selectedSource.value = { source, rect }
}

function closePopover() {
  selectedCell.value = null
  selectedTarget.value = null
  selectedSource.value = null
}

// Get all entries for a specific target (for target popup)
const targetEntries = computed(() => {
  if (!selectedTarget.value || !matrixData.value) return []
  const targetId = selectedTarget.value.target.id
  return matrixData.value.entries.filter(e => e.target_id === targetId)
})

// Get all entries for a specific source agent (for source popup)
const sourceEntries = computed(() => {
  if (!selectedSource.value || !matrixData.value) return []
  const sourceId = selectedSource.value.source.id
  return matrixData.value.entries.filter(e => e.source_agent_id === sourceId)
})

// Get agent ID from target if it's an agent type
function getAgentIdFromTarget(target: TargetLabel): number | null {
  if (target.type === 'agent' && target.id.startsWith('agent:')) {
    return parseInt(target.id.substring(6), 10)
  }
  return null
}

// Find agent by IP address (for reverse probe detection)
function findAgentByIp(ip: string): AgentSummary | null {
  if (!matrixData.value) return null
  // Check if any source agent has this IP in their name or if target matches an agent
  return matrixData.value.source_agents.find(agent => 
    agent.name.includes(ip) || ip.includes(agent.name.split('.')[0] || '')
  ) || null
}

// Check if this is an agent-to-agent connection
function isAgentToAgent(targetId: string): boolean {
  return targetId.startsWith('agent:')
}

// Get reverse path entry (Agent B -> Agent A) for bidirectional display
function getReversePath(sourceAgentId: number, targetId: string): ConnectivityMatrixEntry | undefined {
  if (!matrixData.value || !targetId.startsWith('agent:')) return undefined
  const targetAgentId = parseInt(targetId.substring(6), 10)
  // Find entry where source is the target agent and target is the source agent
  return entryMap.value.get(`${targetAgentId}:agent:${sourceAgentId}`)
}

// Smart popup positioning to stay within viewport
const targetPopoverStyle = computed(() => {
  if (!selectedTarget.value) return {}
  const rect = selectedTarget.value.rect
  const popupWidth = 360
  const popupMaxHeight = 400
  const padding = 16
  
  // Center horizontally relative to the header cell
  let left = rect.left + (rect.width / 2) - (popupWidth / 2)
  
  // Keep within viewport bounds
  if (left + popupWidth > globalThis.innerWidth - padding) {
    left = globalThis.innerWidth - popupWidth - padding
  }
  if (left < padding) {
    left = padding
  }
  
  // Calculate top position - prefer below, but flip if no room
  let top = rect.bottom + 12
  if (top + popupMaxHeight > globalThis.innerHeight - padding) {
    // Try above
    top = rect.top - popupMaxHeight - 12
    if (top < padding) {
      // Just pin to bottom of viewport
      top = globalThis.innerHeight - popupMaxHeight - padding
    }
  }
  
  return {
    top: `${top}px`,
    left: `${left}px`
  }
})

// Source popover positioning
const sourcePopoverStyle = computed(() => {
  if (!selectedSource.value) return {}
  const rect = selectedSource.value.rect
  const popupWidth = 360
  const popupMaxHeight = 400
  const padding = 16
  
  // Position to the right of the row header by default
  let left = rect.right + 12
  // If not enough room on right, position to the left
  if (left + popupWidth > globalThis.innerWidth - padding) {
    left = rect.left - popupWidth - 12
  }
  if (left < padding) {
    left = padding
  }
  
  // Align top with the row header, but keep in viewport
  let top = rect.top
  if (top + popupMaxHeight > globalThis.innerHeight - padding) {
    top = globalThis.innerHeight - popupMaxHeight - padding
  }
  if (top < padding) {
    top = padding
  }
  
  return {
    top: `${top}px`,
    left: `${left}px`
  }
})

// Cell popover positioning - smart positioning to stay in viewport
const cellPopoverStyle = computed(() => {
  if (!selectedCell.value) return {}
  const rect = selectedCell.value.rect
  const popupWidth = 320
  // Header + footer + one block per probe, plus the history strip when present
  const popupHeight = 120 + selectedCell.value.entry.probe_status.length * 90
    + (selectedCell.value.entry.history?.length ? 70 : 0)
  const padding = 16
  
  // Center horizontally relative to the cell
  let left = rect.left + (rect.width / 2) - (popupWidth / 2)
  
  // Keep within viewport bounds
  if (left + popupWidth > globalThis.innerWidth - padding) {
    left = globalThis.innerWidth - popupWidth - padding
  }
  if (left < padding) {
    left = padding
  }
  
  // Position below the cell by default
  let top = rect.bottom + 12
  let position = 'below'
  
  // If not enough room below, flip to above
  if (top + popupHeight > globalThis.innerHeight - padding) {
    top = rect.top - popupHeight - 12
    position = 'above'
    
    // If still not enough room, pin to bottom of viewport
    if (top < padding) {
      top = globalThis.innerHeight - popupHeight - padding
      position = 'below'
    }
  }
  
  return {
    top: `${top}px`,
    left: `${left}px`,
    '--arrow-position': position
  }
})

// Check if target IP matches an agent (for external destinations that are actually agents)
const targetAgentMatch = computed(() => {
  if (!selectedTarget.value || !matrixData.value) return null
  const target = selectedTarget.value.target
  
  // If already marked as agent, skip
  if (target.type === 'agent') return null
  
  // Check if the target name/id matches any agent's hostname pattern
  const targetName = target.name.toLowerCase()
  for (const agent of matrixData.value.source_agents) {
    // Check if agent name appears in target or vice versa
    const agentName = agent.name.toLowerCase()
    if (targetName.includes(agentName) || agentName.includes(targetName)) {
      return agent
    }
  }
  return null
})

function entrySeverity(e: ConnectivityMatrixEntry): number {
  return severityOf(entryStatus(e))
}

interface LineStats { hasData: boolean; worst: number; worstStatus: LinkStatus; issues: number; total: number }

function emptyStats(): LineStats {
  return { hasData: false, worst: -1, worstStatus: 'unknown', issues: 0, total: 0 }
}

function addToStats(stats: LineStats, e: ConnectivityMatrixEntry) {
  const status = entryStatus(e)
  const sev = severityOf(status)
  stats.hasData = true
  stats.total++
  if (isIssue(status)) stats.issues++
  if (sev > stats.worst) { stats.worst = sev; stats.worstStatus = status }
}

// Set of offline agent IDs for quick lookup
const offlineAgentIds = computed(() => {
  if (!matrixData.value) return new Set<number>()
  const ids = new Set<number>()
  for (const agent of matrixData.value.source_agents) {
    if (!agent.is_online) ids.add(agent.id)
  }
  return ids
})

// Per-row (source) and per-column (target) health summaries
const sourceStats = computed(() => {
  const stats = new Map<number, LineStats>()
  for (const e of matrixData.value?.entries ?? []) {
    const s = stats.get(e.source_agent_id) ?? emptyStats()
    addToStats(s, e)
    stats.set(e.source_agent_id, s)
  }
  return stats
})

// Column stats only count online sources so a dead agent doesn't paint a column red
const targetStats = computed(() => {
  const stats = new Map<string, LineStats>()
  for (const e of matrixData.value?.entries ?? []) {
    if (offlineAgentIds.value.has(e.source_agent_id)) continue
    const s = stats.get(e.target_id) ?? emptyStats()
    addToStats(s, e)
    stats.set(e.target_id, s)
  }
  return stats
})

// Workspace-wide link counts by status (online sources only), for the summary bar
const statusCounts = computed(() => {
  const counts: Record<LinkStatus, number> = { healthy: 0, degraded: 0, critical: 0, blocked: 0, unknown: 0 }
  for (const e of matrixData.value?.entries ?? []) {
    if (offlineAgentIds.value.has(e.source_agent_id)) continue
    counts[entryStatus(e)]++
  }
  return counts
})

const totalLinks = computed(() => Object.values(statusCounts.value).reduce((a, b) => a + b, 0))
const issueCount = computed(() => statusCounts.value.critical + statusCounts.value.degraded)

// Search: narrows rows and/or columns whose names match
const searchQuery = computed(() => search.value.trim().toLowerCase())

function matchesSearch(name: string): boolean {
  return name.toLowerCase().includes(searchQuery.value)
}

const searchHitsRows = computed(() =>
  !!searchQuery.value && (matrixData.value?.source_agents.some(a => matchesSearch(a.name)) ?? false)
)
const searchHitsCols = computed(() =>
  !!searchQuery.value && (matrixData.value?.target_labels.some(t => matchesSearch(t.name)) ?? false)
)

// Online source rows, problem-first: most severe links at the top, then agents
// with data, then alphabetical. Backend already provides a stable base order.
const onlineSources = computed(() => {
  if (!matrixData.value) return []
  return matrixData.value.source_agents
    .filter(a => a.is_online)
    .filter(a => !issuesOnly.value || (sourceStats.value.get(a.id)?.issues ?? 0) > 0)
    .filter(a => !searchHitsRows.value || matchesSearch(a.name))
    .sort((a, b) => {
      const wa = sourceStats.value.get(a.id)?.worst ?? -1
      const wb = sourceStats.value.get(b.id)?.worst ?? -1
      if (wa !== wb) return wb - wa
      const ia = sourceStats.value.get(a.id)?.issues ?? 0
      const ib = sourceStats.value.get(b.id)?.issues ?? 0
      if (ia !== ib) return ib - ia
      // Then the agents that test the most, so a hub and its spokes sit
      // together at the top left instead of being scattered by name.
      const ta = sourceStats.value.get(a.id)?.total ?? 0
      const tb = sourceStats.value.get(b.id)?.total ?? 0
      if (ta !== tb) return tb - ta
      return a.name.localeCompare(b.name)
    })
})

// Offline sources collapse into a summary row at the bottom of the grid
const offlineSources = computed(() =>
  (matrixData.value?.source_agents.filter(a => !a.is_online) ?? [])
    .filter(a => !searchHitsRows.value || matchesSearch(a.name))
)

// Check whether an agent-type target column belongs to an offline agent
function isOfflineTarget(target: TargetLabel): boolean {
  const agentId = getAgentIdFromTarget(target)
  return agentId !== null && offlineAgentIds.value.has(agentId)
}

// Targets that any row on screen has a result for. A column nobody on screen
// tests is a strip of empty cells to scroll past.
const testedTargetIds = computed(() => {
  const ids = new Set<string>()
  for (const e of matrixData.value?.entries ?? []) {
    if (!offlineExpanded.value && offlineAgentIds.value.has(e.source_agent_id)) continue
    ids.add(e.target_id)
  }
  return ids
})

// Visible target columns: trouble first, then the most-tested targets, then
// by name. Offline-agent columns are hidden while the offline section is
// collapsed, and so are columns with no result in any row on screen.
const visibleTargets = computed(() => {
  if (!matrixData.value) return []
  const stat = (t: TargetLabel) => targetStats.value.get(t.id)
  return matrixData.value.target_labels
    .filter(t => offlineExpanded.value || !isOfflineTarget(t))
    .filter(t => testedTargetIds.value.has(t.id))
    .filter(t => !issuesOnly.value || (stat(t)?.issues ?? 0) > 0)
    .filter(t => !searchHitsCols.value || matchesSearch(t.name))
    .sort((a, b) => {
      const wa = isIssue(stat(a)?.worstStatus ?? 'unknown') ? stat(a)!.worst : -1
      const wb = isIssue(stat(b)?.worstStatus ?? 'unknown') ? stat(b)!.worst : -1
      if (wa !== wb) return wb - wa
      const ta = stat(a)?.total ?? 0
      const tb = stat(b)?.total ?? 0
      if (ta !== tb) return tb - ta
      return a.name.localeCompare(b.name)
    })
})

const untestedTargetCount = computed(() => {
  if (!matrixData.value) return 0
  return matrixData.value.target_labels
    .filter(t => offlineExpanded.value || !isOfflineTarget(t))
    .filter(t => !testedTargetIds.value.has(t.id)).length
})

// The header is as tall as the longest name on screen needs, up to a cap, so
// short names do not leave a band of empty space above the grid.
const headerHeight = computed(() => {
  const longest = visibleTargets.value.reduce((n, t) => Math.max(n, t.name.length), 0)
  return Math.min(168, Math.max(72, 46 + Math.round(longest * 6.4)))
})

// Precomputed grid model so the template does one lookup per cell
interface GridCell {
  target: TargetLabel
  entry?: ConnectivityMatrixEntry
  reverse?: ConnectivityMatrixEntry
  reverseStatus?: LinkStatus
  isSelf: boolean
  isAgentToAgent: boolean
  asymmetric: boolean
}

function buildCells(source: AgentSummary): GridCell[] {
  return visibleTargets.value.map(target => {
    const isSelf = `agent:${source.id}` === target.id
    const entry = isSelf ? undefined : getEntry(source.id, target.id)
    const reverse = isSelf ? undefined : getReversePath(source.id, target.id)
    const reverseStatus = reverse ? entryStatus(reverse) : undefined
    const forwardStatus = entry ? entryStatus(entry) : undefined
    return {
      target,
      entry,
      reverse,
      reverseStatus,
      isSelf,
      isAgentToAgent: isAgentToAgent(target.id) && !isSelf,
      asymmetric: !!(forwardStatus && reverseStatus && severityOf(forwardStatus) !== severityOf(reverseStatus)
        && (isIssue(forwardStatus) || isIssue(reverseStatus))),
    }
  })
}

const onlineRows = computed(() => onlineSources.value.map(source => ({ source, cells: buildCells(source) })))
const offlineRows = computed(() =>
  offlineExpanded.value ? offlineSources.value.map(source => ({ source, cells: buildCells(source) })) : []
)

const hasVisibleGrid = computed(() => onlineRows.value.length > 0 && visibleTargets.value.length > 0)

function reverseTitle(cell: GridCell): string {
  if (!cell.reverseStatus) return ''
  const base = `Return path (${cell.target.name} → source): ${STATUS_LABEL[cell.reverseStatus]}`
  return cell.asymmetric ? `${base} — asymmetric: directions differ` : base
}

// Crosshair hover: one delegated listener instead of one per cell
const hoverRow = ref<number | null>(null)
const hoverCol = ref<string | null>(null)

function onGridOver(event: MouseEvent) {
  const el = (event.target as HTMLElement).closest<HTMLElement>('[data-row],[data-col]')
  const row = el?.dataset.row
  const col = el?.dataset.col
  hoverRow.value = row !== undefined ? Number(row) : null
  hoverCol.value = col ?? null
}

function onGridLeave() {
  hoverRow.value = null
  hoverCol.value = null
}

/** "97 out of 100, excellent": the same score the health summary and mesh give the path. */
function verdictOf(entry: ConnectivityMatrixEntry): string {
  if (!entry.grade || entry.grade === 'unknown' || entry.score == null) return ''
  return `${Math.round(entry.score)} out of 100, ${entry.grade}`
}

function miniTitle(probe: ProbeStatusSummary, prefix = ''): string {
  const line = `${prefix}${testLabel(probe.type)}: ${STATUS_LABEL[probe.status as LinkStatus] ?? probe.status} · ${fmtLatency(probe.avg_latency)} · ${fmtLossPct(probe.packet_loss)} loss`
  return probe.note ? `${line}\n${probe.note}` : line
}

function clearFilters() {
  issuesOnly.value = false
  search.value = ''
}

// Auto-refresh every 30 seconds while the tab is visible
usePolling(fetchMatrix, 30000)
</script>

<template>
  <div class="connectivity-matrix-container">
    <div class="matrix-header">
      <div class="title-block">
        <h3 class="matrix-title">
          <i class="bi bi-grid-3x3"></i>
          Connectivity Matrix
        </h3>
        <span v-if="matrixData" class="matrix-subtitle nw-num">
          {{ onlineSources.length }} sources · {{ visibleTargets.length }} targets · {{ totalLinks }} links
          <template v-if="untestedTargetCount > 0 && !issuesOnly && !searchQuery"> · {{ untestedTargetCount }} with no results hidden</template>
        </span>
      </div>
      <div class="controls">
        <div class="search-box">
          <i class="bi bi-search"></i>
          <input v-model="search" type="search" placeholder="Filter agents or targets" aria-label="Filter agents or targets" />
        </div>
        <div class="segmented" role="group" aria-label="Cell density">
          <button :class="{ active: viewMode === 'detailed' }" @click="viewMode = 'detailed'" title="Detailed cells">
            <i class="bi bi-grid"></i><span>Detailed</span>
          </button>
          <button :class="{ active: viewMode === 'compact' }" @click="viewMode = 'compact'" title="Compact heatmap">
            <i class="bi bi-grid-3x3-gap-fill"></i><span>Compact</span>
          </button>
        </div>
        <select v-model="selectedLookback" class="control-select" @change="fetchMatrix" aria-label="Time range">
          <option :value="15">Last 15 min</option>
          <option :value="60">Last hour</option>
          <option :value="360">Last 6 hours</option>
          <option :value="1440">Last 24 hours</option>
        </select>
        <button @click="fetchMatrix" class="control-btn icon-only" :disabled="loading" title="Refresh" aria-label="Refresh">
          <i class="bi bi-arrow-clockwise" :class="{ 'spin': loading }"></i>
        </button>
      </div>
    </div>

    <!-- Health summary: link counts by status; doubles as the issues filter -->
    <div v-if="matrixData && totalLinks > 0" class="summary-bar">
      <div class="summary-meter" role="img" :aria-label="`${issueCount} of ${totalLinks} links have issues`">
        <span
          v-for="st in STATUSES"
          v-show="statusCounts[st] > 0"
          :key="st"
          class="meter-seg"
          :class="`seg-${st}`"
          :style="{ flexGrow: statusCounts[st] }"
          :title="`${STATUS_LABEL[st]}: ${statusCounts[st]}`"
        ></span>
      </div>
      <div class="summary-chips">
        <span v-for="st in STATUSES" :key="st" class="summary-chip nw-num" :class="[`chip-${st}`, { zero: statusCounts[st] === 0 }]">
          <i class="bi" :class="STATUS_ICON[st]"></i>
          {{ statusCounts[st] }} <span class="chip-label">{{ STATUS_LABEL[st] }}</span>
        </span>
        <button
          class="issues-toggle"
          :class="{ active: issuesOnly }"
          :disabled="issueCount === 0 && !issuesOnly"
          @click="issuesOnly = !issuesOnly"
          :aria-pressed="issuesOnly"
        >
          <i class="bi" :class="issuesOnly ? 'bi-funnel-fill' : 'bi-funnel'"></i>
          {{ issuesOnly ? 'Showing issues only' : 'Issues only' }}
        </button>
      </div>
    </div>

    <!-- Loading State -->
    <div v-if="loading && !matrixData" class="loading-state">
      <div class="spinner"></div>
      <p>Loading connectivity matrix...</p>
    </div>

    <!-- Error State -->
    <div v-else-if="error" class="error-state">
      <i class="bi bi-exclamation-triangle"></i>
      <p>{{ error }}</p>
      <button @click="fetchMatrix" class="btn btn-outline-primary">Retry</button>
    </div>

    <!-- Empty State: no agents at all -->
    <div v-else-if="!matrixData || matrixData.source_agents.length === 0" class="empty-state">
      <i class="bi bi-grid-3x3"></i>
      <h5>No Agents</h5>
      <p>Add agents to this workspace to see connectivity status.</p>
    </div>

    <!-- Empty State: no probe data -->
    <div v-else-if="matrixData.entries.length === 0" class="empty-state">
      <i class="bi bi-grid-3x3"></i>
      <h5>No Connectivity Data</h5>
      <p>Configure MTR, PING, or TrafficSim probes to see connectivity status.</p>
    </div>

    <!-- Filters left nothing to show -->
    <div v-else-if="!hasVisibleGrid && (issuesOnly || searchQuery)" class="empty-state compact-empty">
      <i class="bi" :class="issuesOnly && !searchQuery ? 'bi-check2-circle healthy-icon' : 'bi-search'"></i>
      <h5>{{ issuesOnly && !searchQuery ? 'No issues' : 'No matches' }}</h5>
      <p v-if="issuesOnly && !searchQuery">Every link is healthy in the selected time range.</p>
      <p v-else>Nothing matches “{{ search }}”{{ issuesOnly ? ' with issues' : '' }}.</p>
      <button class="control-btn" @click="clearFilters">Clear filters</button>
    </div>

    <!-- Matrix Grid -->
    <div v-else class="matrix-wrapper" :class="`mode-${viewMode}`">
      <div
        class="matrix-grid"
        :style="{ '--num-cols': visibleTargets.length + 1, '--head-h': `${headerHeight}px` }"
        @mouseover="onGridOver"
        @mouseleave="onGridLeave"
      >
        <!-- Header Row: corner + target headers -->
        <div class="matrix-corner">
          <span class="corner-label">Source <i class="bi bi-arrow-right"></i> Target</span>
        </div>
        <div
          v-for="target in visibleTargets"
          :key="target.id"
          :data-col="target.id"
          class="matrix-header-cell"
          :class="{
            'agent-target': target.type === 'agent',
            'offline-target': isOfflineTarget(target),
            'selected': selectedTarget?.target.id === target.id,
            'crosshair': hoverCol === target.id,
          }"
          :title="target.name"
          @click="handleTargetClick(target, $event)"
        >
          <div class="header-content">
            <i :class="target.type === 'agent' ? 'bi bi-server' : 'bi bi-geo-alt'"></i>
            <span class="header-label">{{ target.name }}</span>
          </div>
          <div class="header-foot">
            <span
              v-if="targetStats.get(target.id)"
              class="health-dot"
              :class="`dot-${targetStats.get(target.id)!.worstStatus}`"
              :title="`Worst: ${STATUS_LABEL[targetStats.get(target.id)!.worstStatus]}`"
            ></span>
            <span v-if="isOfflineTarget(target)" class="header-type-badge offline">offline</span>
            <span v-else-if="(targetStats.get(target.id)?.issues ?? 0) > 0" class="issue-count nw-num" :class="`count-${targetStats.get(target.id)!.worstStatus}`">
              {{ targetStats.get(target.id)!.issues }}
            </span>
            <span v-else class="header-type-badge">{{ target.type === 'agent' ? 'Agent' : 'Dest' }}</span>
          </div>
        </div>

        <!-- Data Rows: online source agents, problem-first -->
        <template v-for="row in onlineRows" :key="row.source.id">
          <div
            class="matrix-row-header"
            :data-row="row.source.id"
            :class="{ 'selected': selectedSource?.source.id === row.source.id, 'crosshair': hoverRow === row.source.id }"
            @click="handleSourceClick(row.source, $event)"
          >
            <span
              class="health-dot"
              :class="`dot-${sourceStats.get(row.source.id)?.worstStatus ?? 'unknown'}`"
            ></span>
            <span class="row-name" :title="row.source.name">{{ row.source.name }}</span>
            <span v-if="(sourceStats.get(row.source.id)?.issues ?? 0) > 0" class="issue-count nw-num" :class="`count-${sourceStats.get(row.source.id)!.worstStatus}`" :title="`${sourceStats.get(row.source.id)!.issues} link(s) with issues`">
              {{ sourceStats.get(row.source.id)!.issues }}
            </span>
          </div>
          <div
            v-for="cell in row.cells"
            :key="`${row.source.id}-${cell.target.id}`"
            class="matrix-data-cell"
            :data-row="row.source.id"
            :data-col="cell.target.id"
            :class="{
              'self-cell': cell.isSelf,
              'agent-to-agent': cell.isAgentToAgent,
              'row-hover': hoverRow === row.source.id,
              'col-hover': hoverCol === cell.target.id,
            }"
            :title="cell.entry || cell.isSelf ? undefined : 'No data in selected time range'"
            @click="handleCellClick(cell.entry, $event)"
          >
            <MatrixCell v-if="!cell.isSelf" :entry="cell.entry" :compact="viewMode === 'compact'" />
            <span v-else class="self-indicator"></span>
            <span
              v-if="cell.reverseStatus"
              class="bidirectional-indicator"
              :class="[`rev-${cell.reverseStatus}`, { asymmetric: cell.asymmetric }]"
              :title="reverseTitle(cell)"
            >
              <i class="bi bi-arrow-left-right"></i>
            </span>
          </div>
        </template>

        <!-- Collapsed offline agents summary row -->
        <template v-if="offlineSources.length > 0 && !issuesOnly">
          <div class="matrix-row-header offline-summary" @click="offlineExpanded = !offlineExpanded">
            <i :class="offlineExpanded ? 'bi bi-chevron-down' : 'bi bi-chevron-right'"></i>
            <span>{{ offlineSources.length }} offline agent{{ offlineSources.length === 1 ? '' : 's' }}</span>
          </div>
          <div
            class="offline-summary-cell"
            :style="{ gridColumn: `span ${Math.max(visibleTargets.length, 1)}` }"
            @click="offlineExpanded = !offlineExpanded"
          >
            <span>{{ offlineExpanded ? 'Collapse' : 'Expand to show offline agents and their targets' }}</span>
          </div>
        </template>

        <!-- Expanded offline source rows (dimmed) -->
        <template v-if="!issuesOnly">
          <template v-for="row in offlineRows" :key="row.source.id">
            <div
              class="matrix-row-header offline"
              :data-row="row.source.id"
              :class="{ 'selected': selectedSource?.source.id === row.source.id, 'crosshair': hoverRow === row.source.id }"
              @click="handleSourceClick(row.source, $event)"
            >
              <span class="health-dot dot-unknown"></span>
              <span class="row-name" :title="row.source.name">{{ row.source.name }}</span>
              <span class="offline-badge">offline</span>
            </div>
            <div
              v-for="cell in row.cells"
              :key="`${row.source.id}-${cell.target.id}`"
              class="matrix-data-cell offline-cell"
              :data-row="row.source.id"
              :data-col="cell.target.id"
              :class="{
                'self-cell': cell.isSelf,
                'agent-to-agent': cell.isAgentToAgent,
                'row-hover': hoverRow === row.source.id,
                'col-hover': hoverCol === cell.target.id,
              }"
              :title="cell.entry || cell.isSelf ? undefined : 'Agent offline — no recent data'"
              @click="handleCellClick(cell.entry, $event)"
            >
              <MatrixCell v-if="!cell.isSelf" :entry="cell.entry" :compact="viewMode === 'compact'" />
              <span v-else class="self-indicator"></span>
            </div>
          </template>
        </template>
      </div>

      <!-- Popover for selected cell -->
      <div 
        v-if="selectedCell" 
        class="matrix-popover"
        :class="cellPopoverStyle['--arrow-position']"
        :style="cellPopoverStyle"
      >
        <div class="popover-arrow"></div>
        <div class="popover-header">
          <div class="route-info">
            <span class="source">{{ selectedCell.entry.source_agent_name }}</span>
            <i class="bi bi-arrow-right"></i>
            <span class="target">{{ selectedCell.entry.target_name }}</span>
          </div>
          <button class="close-btn" @click="closePopover">
            <i class="bi bi-x"></i>
          </button>
        </div>
        <div v-if="selectedCell.entry.history?.length" class="popover-history">
          <div class="history-head">
            <span>Status over time</span>
            <span v-if="countFlaps(selectedCell.entry.history) >= 2" class="flap-badge">
              <i class="bi bi-activity"></i> Flapping · {{ countFlaps(selectedCell.entry.history) }} changes
            </span>
          </div>
          <HistoryStrip
            :history="selectedCell.entry.history"
            size="large"
            :start="matrixData?.history_start"
            :bucket-sec="matrixData?.history_bucket_sec"
          />
        </div>
        <div class="popover-body">
          <div v-if="verdictOf(selectedCell.entry) || selectedCell.entry.summary" class="pop-verdict" :class="`verdict-${selectedCell.entry.worst_status ?? 'unknown'}`">
            <strong v-if="verdictOf(selectedCell.entry)" class="nw-num">{{ verdictOf(selectedCell.entry) }}</strong>
            <p v-if="selectedCell.entry.summary">{{ selectedCell.entry.summary }}</p>
          </div>
          <div 
            v-for="probe in selectedCell.entry.probe_status" 
            :key="probe.type"
            class="pop-probe"
          >
            <div class="pop-probe-header">
              <span class="pop-probe-type" :class="'type-' + probe.type.toLowerCase()">
                {{ testLabel(probe.type) }}
              </span>
              <span v-if="probe.type === selectedCell.entry.base_source && selectedCell.entry.probe_status.length > 1" class="pop-probe-basis">scored on this</span>
              <span class="pop-probe-status" :class="'status-' + probe.status">
                {{ STATUS_LABEL[probe.status as LinkStatus] ?? probe.status }}
              </span>
            </div>
            <div class="metrics">
              <div class="metric" title="Average latency">
                <i class="bi bi-clock"></i>
                <span>{{ fmtLatency(probe.avg_latency) }}</span>
              </div>
              <div class="metric" title="Packet loss" :class="{ 'warning': probe.status === 'degraded', 'critical': probe.status === 'critical' }">
                <i class="bi bi-box-seam"></i>
                <span>{{ fmtLossPct(probe.packet_loss) }} loss</span>
              </div>
              <div v-if="probe.jitter && probe.jitter > 0" class="metric" title="Jitter">
                <i class="bi bi-activity"></i>
                <span>{{ probe.jitter?.toFixed(1) }} ms jitter</span>
              </div>
            </div>
            <p v-if="probe.note" class="pop-probe-note">{{ probe.note }}</p>
          </div>
        </div>
        <div class="popover-footer">
          <router-link 
            :to="`/workspaces/${workspaceId}/agents/${selectedCell.entry.source_agent_id}`"
            class="btn btn-sm btn-outline-secondary"
          >
            View Agent
          </router-link>
        </div>
      </div>

      <!-- Click overlay to close popover -->
      <div v-if="selectedCell || selectedTarget || selectedSource" class="popover-overlay" @click="closePopover"></div>

      <!-- Target Detail Popup -->
      <div 
        v-if="selectedTarget" 
        class="target-popover"
        :style="targetPopoverStyle"
      >
        <div class="popover-header">
          <div class="target-info">
            <i :class="selectedTarget.target.type === 'agent' || targetAgentMatch ? 'bi bi-server' : 'bi bi-geo-alt'"></i>
            <div class="target-details">
              <span class="target-name">{{ selectedTarget.target.name }}</span>
              <span v-if="targetAgentMatch" class="target-type-label agent-match">
                <i class="bi bi-link-45deg"></i> Agent: {{ targetAgentMatch.name }}
              </span>
              <span v-else class="target-type-label">{{ selectedTarget.target.type === 'agent' ? 'Agent Target' : 'External Destination' }}</span>
            </div>
          </div>
          <button class="close-btn" @click="closePopover">
            <i class="bi bi-x"></i>
          </button>
        </div>
        <div class="popover-body">
          <div class="target-summary">
            <span class="summary-label">Tested by {{ targetEntries.length }} agent(s)</span>
          </div>
          <div class="target-entries">
            <div 
              v-for="entry in targetEntries" 
              :key="entry.source_agent_id"
              class="target-entry"
            >
              <div class="entry-source">
                <i class="bi bi-server"></i>
                <span>{{ entry.source_agent_name }}</span>
              </div>
              <div class="entry-probes">
                <span 
                  v-for="probe in entry.probe_status" 
                  :key="probe.type"
                  class="mini-bubble"
                  :class="'status-' + probe.status"
                  :title="miniTitle(probe)"
                >
                  {{ probe.type.charAt(0) }}
                </span>
              </div>
            </div>
            <div v-if="targetEntries.length === 0" class="no-entries">
              No active probes for this target
            </div>
          </div>
        </div>
        <div class="popover-footer" v-if="getAgentIdFromTarget(selectedTarget.target)">
          <router-link 
            :to="`/workspaces/${workspaceId}/agents/${getAgentIdFromTarget(selectedTarget.target)}`"
            class="btn btn-sm btn-primary"
          >
            <i class="bi bi-arrow-right"></i> View Agent
          </router-link>
        </div>
      </div>

      <!-- Source Detail Popup -->
      <div 
        v-if="selectedSource" 
        class="target-popover source-popover"
        :style="sourcePopoverStyle"
      >
        <div class="popover-header">
          <div class="target-info">
            <i class="bi bi-server"></i>
            <div class="target-details">
              <span class="target-name">{{ selectedSource.source.name }}</span>
              <span class="target-type-label">Source Agent</span>
            </div>
          </div>
          <button class="close-btn" @click="closePopover">
            <i class="bi bi-x"></i>
          </button>
        </div>
        <div class="popover-body">
          <div class="target-summary">
            <span class="summary-label">Testing {{ sourceEntries.length }} target(s)</span>
          </div>
          <div class="target-entries">
            <div 
              v-for="entry in sourceEntries" 
              :key="entry.target_id"
              class="target-entry"
              :class="{ 'bidirectional-entry': entry.target_type === 'agent' && getReversePath(selectedSource.source.id, entry.target_id) }"
            >
              <div class="entry-source">
                <i :class="entry.target_type === 'agent' ? 'bi bi-server' : 'bi bi-geo-alt'"></i>
                <span>{{ entry.target_name }}</span>
                <span v-if="entry.target_type === 'agent'" class="agent-badge">Agent</span>
              </div>
              <div class="entry-probes">
                <span 
                  v-for="probe in entry.probe_status" 
                  :key="probe.type"
                  class="mini-bubble"
                  :class="'status-' + probe.status"
                  :title="miniTitle(probe)"
                >
                  {{ probe.type.charAt(0) }}
                </span>
              </div>
              <!-- Show return path stats for agent-to-agent -->
              <div v-if="entry.target_type === 'agent' && getReversePath(selectedSource.source.id, entry.target_id)" class="return-path">
                <span class="return-label"><i class="bi bi-arrow-return-left"></i> Return:</span>
                <span 
                  v-for="probe in getReversePath(selectedSource.source.id, entry.target_id)?.probe_status" 
                  :key="probe.type"
                  class="mini-bubble"
                  :class="'status-' + probe.status"
                  :title="miniTitle(probe, 'Return, ')"
                >
                  {{ probe.type.charAt(0) }}
                </span>
              </div>
            </div>
            <div v-if="sourceEntries.length === 0" class="no-entries">
              No active probes from this agent
            </div>
          </div>
        </div>
        <div class="popover-footer">
          <router-link 
            :to="`/workspaces/${workspaceId}/agents/${selectedSource.source.id}`"
            class="btn btn-sm btn-primary"
          >
            <i class="bi bi-arrow-right"></i> View Agent
          </router-link>
        </div>
      </div>
    </div>

    <!-- Legend -->
    <div class="matrix-legend" v-if="matrixData && matrixData.entries.length > 0">
      <div class="legend-item">
        <span class="legend-bubble status-healthy"></span>
        <span>Healthy (path scores 55 or more)</span>
      </div>
      <div class="legend-item">
        <span class="legend-bubble status-degraded"></span>
        <span>Degraded (35 to 54)</span>
      </div>
      <div class="legend-item">
        <span class="legend-bubble status-critical"></span>
        <span>Critical (under 35, or no replies)</span>
      </div>
      <div class="legend-item">
        <span class="legend-bubble status-unknown"></span>
        <span>No data</span>
      </div>
      <div class="legend-item">
        <span class="legend-bubble status-blocked"></span>
        <span>Blocked (ping is filtered, traffic gets through)</span>
      </div>
      <div class="legend-item">
        <i class="bi bi-arrow-left-right legend-icon"></i>
        <span>Return path, coloured by its status (outlined when directions differ)</span>
      </div>
      <div v-if="viewMode === 'detailed'" class="legend-item">
        <span class="legend-probe">M P T</span>
        <span>Traceroute · Ping · Traffic test. An outlined letter reads worse than the path but does not decide it</span>
      </div>
    </div>
  </div>
</template>


<style scoped>
/* All colours come from src/styles/tokens.css, so light and dark themes need no overrides here. */

.connectivity-matrix-container {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius-lg);
  padding: 1.25rem 1.25rem 1rem;
  position: relative;
  color: var(--nw-text);
}

/* ---------- Header & controls ---------- */
.matrix-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-end;
  margin-bottom: 1rem;
  flex-wrap: wrap;
  gap: 0.75rem 1rem;
}

.title-block {
  display: flex;
  flex-direction: column;
  gap: 0.2rem;
}

.matrix-title {
  font-size: 1.125rem;
  font-weight: 600;
  margin: 0;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  color: var(--nw-text);
}

.matrix-title i { color: var(--nw-accent); }

.matrix-subtitle {
  font-size: 0.78rem;
  color: var(--nw-text-muted);
}

.controls {
  display: flex;
  gap: 0.5rem;
  align-items: center;
  flex-wrap: wrap;
}

.control-btn,
.control-select,
.search-box,
.segmented {
  height: 34px;
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
  background: var(--nw-surface);
  color: var(--nw-text);
  font-size: 0.82rem;
}

.control-btn {
  padding: 0 0.85rem;
  cursor: pointer;
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  transition: background-color 0.15s, border-color 0.15s;
}

.control-btn.icon-only {
  width: 34px;
  padding: 0;
  justify-content: center;
}

.control-btn:hover:not(:disabled) {
  background: var(--nw-surface-hover);
  border-color: var(--nw-border-strong);
}

.control-btn:disabled { opacity: 0.55; cursor: not-allowed; }

.control-select {
  padding: 0 0.6rem;
  cursor: pointer;
}

.search-box {
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  padding: 0 0.6rem;
  min-width: 200px;
}

.search-box i { color: var(--nw-text-subtle); font-size: 0.8rem; }

.search-box input {
  border: none !important;
  outline: none;
  box-shadow: none !important;
  /* global dark-theme input styles use !important */
  background: transparent !important;
  padding: 0;
  color: inherit;
  font-size: inherit;
  width: 100%;
}

.search-box:focus-within,
.control-select:focus-visible,
.control-btn:focus-visible {
  outline: none;
  border-color: var(--nw-accent);
  box-shadow: 0 0 0 3px var(--nw-accent-soft);
}

.segmented {
  display: inline-flex;
  padding: 2px;
  gap: 2px;
  background: var(--nw-surface-sunken);
}

.segmented button {
  border: none;
  background: transparent;
  color: var(--nw-text-muted);
  border-radius: 6px;
  padding: 0 0.6rem;
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.78rem;
  cursor: pointer;
}

.segmented button.active {
  background: var(--nw-surface);
  color: var(--nw-text);
  box-shadow: 0 1px 2px rgba(15, 23, 42, 0.12);
}

.segmented button:focus-visible { outline: 2px solid var(--nw-accent-ring); }

.spin { animation: spin 1s linear infinite; }

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* ---------- Summary bar ---------- */
.summary-bar {
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  margin-bottom: 1rem;
}

.summary-meter {
  display: flex;
  height: 6px;
  border-radius: 999px;
  overflow: hidden;
  gap: 2px;
  background: var(--nw-surface-sunken);
}

.meter-seg { min-width: 4px; }
.seg-healthy  { background: var(--nw-status-healthy); }
.seg-degraded { background: var(--nw-status-degraded); }
.seg-critical { background: var(--nw-status-critical); }
.seg-blocked  { background: var(--nw-status-blocked); }
.seg-unknown  { background: var(--nw-status-unknown); }

.summary-chips {
  display: flex;
  align-items: center;
  gap: 0.4rem;
  flex-wrap: wrap;
}

.summary-chip {
  display: inline-flex;
  align-items: center;
  gap: 0.35rem;
  padding: 0.2rem 0.55rem;
  border-radius: 999px;
  font-size: 0.75rem;
  font-weight: 600;
}

.summary-chip i { font-size: 0.72rem; }
.chip-label { font-weight: 500; }
.summary-chip.zero { opacity: 0.45; }

.chip-healthy  { background: var(--nw-status-healthy-soft);  color: var(--nw-status-healthy-fg); }
.chip-degraded { background: var(--nw-status-degraded-soft); color: var(--nw-status-degraded-fg); }
.chip-critical { background: var(--nw-status-critical-soft); color: var(--nw-status-critical-fg); }
.chip-blocked  { background: var(--nw-status-blocked-soft);  color: var(--nw-status-blocked-fg); }
.chip-unknown  { background: var(--nw-status-unknown-soft);  color: var(--nw-status-unknown-fg); }

.issues-toggle {
  margin-left: auto;
  display: inline-flex;
  align-items: center;
  gap: 0.4rem;
  height: 28px;
  padding: 0 0.75rem;
  border-radius: 999px;
  border: 1px solid var(--nw-border);
  background: var(--nw-surface);
  color: var(--nw-text-muted);
  font-size: 0.76rem;
  font-weight: 500;
  cursor: pointer;
}

.issues-toggle:hover:not(:disabled) { border-color: var(--nw-border-strong); color: var(--nw-text); }
.issues-toggle.active {
  background: var(--nw-accent-soft);
  border-color: var(--nw-accent-ring);
  color: var(--nw-accent);
}
.issues-toggle:disabled { opacity: 0.45; cursor: not-allowed; }

/* ---------- States ---------- */
.loading-state, .error-state, .empty-state {
  text-align: center;
  padding: 3rem 1rem;
  color: var(--nw-text-muted);
}

.empty-state.compact-empty { padding: 2rem 1rem; }

.empty-state h5 { color: var(--nw-text); font-size: 1rem; margin-bottom: 0.25rem; }
.empty-state .control-btn { margin-top: 0.5rem; }

.loading-state .spinner {
  width: 32px;
  height: 32px;
  border: 3px solid var(--nw-border);
  border-top-color: var(--nw-accent);
  border-radius: 50%;
  animation: spin 1s linear infinite;
  margin: 0 auto 1rem;
}

.error-state i, .empty-state i {
  font-size: 2.25rem;
  margin-bottom: 0.75rem;
  display: block;
  color: var(--nw-text-subtle);
}

.error-state i { color: var(--nw-status-critical); }
.empty-state i.healthy-icon { color: var(--nw-status-healthy); }

/* ---------- Grid ---------- */
.matrix-wrapper {
  overflow: auto;
  /* Tall enough that, scrolled into view, the grid fills the window and the
     page itself does not also need scrolling. */
  max-height: max(420px, calc(100vh - 150px));
  position: relative;
  border-radius: var(--nw-radius);
  border: 1px solid var(--nw-border);
  background: var(--nw-surface);
}

.matrix-grid {
  --row-head: 220px;
  --col: 88px;
  --cell-h: 50px;
  display: grid;
  grid-template-columns: var(--row-head) repeat(calc(var(--num-cols) - 1), var(--col));
  min-width: max-content;
}

.mode-compact .matrix-grid {
  --row-head: 200px;
  --col: 30px;
  --cell-h: 30px;
}

.matrix-corner,
.matrix-header-cell {
  position: sticky;
  top: 0;
  background: var(--nw-surface-sunken);
  border-bottom: 1px solid var(--nw-border-strong);
  min-height: var(--head-h, 168px);
}

.matrix-corner {
  left: 0;
  z-index: 3;
  padding: 0.75rem;
  border-right: 1px solid var(--nw-border-strong);
  display: flex;
  align-items: flex-end;
  justify-content: flex-end;
}

.corner-label {
  font-size: 0.66rem;
  color: var(--nw-text-muted);
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
}

.matrix-header-cell {
  z-index: 2;
  padding: 0.5rem 0.15rem 0.4rem;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-end;
  gap: 0.35rem;
  border-right: 1px solid var(--nw-border);
  cursor: pointer;
  transition: background-color 0.12s;
}

.matrix-header-cell:hover,
.matrix-header-cell.crosshair { background: var(--nw-surface-hover); }

.matrix-header-cell.crosshair .header-content { color: var(--nw-accent); }

.header-content {
  writing-mode: vertical-rl;
  transform: rotate(180deg);
  white-space: nowrap;
  display: flex;
  align-items: center;
  gap: 0.3rem;
  max-height: calc(var(--head-h, 168px) - 28px);
  overflow: hidden;
  font-size: 0.74rem;
  font-weight: 500;
  color: var(--nw-text);
}

.header-content i { font-size: 0.75rem; opacity: 0.6; }

.header-label { overflow: hidden; text-overflow: ellipsis; }

.agent-target .header-content i { color: var(--nw-accent); opacity: 1; }

.header-foot {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  min-height: 16px;
}

.header-type-badge {
  font-size: 0.56rem;
  text-transform: uppercase;
  padding: 0.1rem 0.35rem;
  border-radius: var(--nw-radius-sm);
  background: var(--nw-surface-active);
  color: var(--nw-text-muted);
  font-weight: 600;
  letter-spacing: 0.03em;
}

.agent-target .header-type-badge {
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
}

.header-type-badge.offline {
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical-fg);
}

.mode-compact .header-type-badge:not(.offline) { display: none; }
.mode-compact .header-type-badge.offline { font-size: 0; padding: 0; width: 6px; height: 6px; border-radius: 50%; background: var(--nw-status-critical); }
.mode-compact .header-content { font-size: 0.7rem; }

/* Worst-status dot and issue count, shared by row and column headers */
.health-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex-shrink: 0;
  background: var(--nw-status-unknown);
}

.dot-healthy  { background: var(--nw-status-healthy); }
.dot-degraded { background: var(--nw-status-degraded); }
.dot-critical { background: var(--nw-status-critical); box-shadow: 0 0 0 3px var(--nw-status-critical-soft); }
.dot-blocked  { background: var(--nw-status-blocked); }
.dot-unknown  { background: var(--nw-status-unknown); }

.issue-count {
  font-size: 0.62rem;
  font-weight: 700;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical-fg);
}

.issue-count.count-degraded {
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
}

.mode-compact .matrix-header-cell .issue-count { display: none; }
.mode-compact .header-content { max-height: calc(var(--head-h, 168px) - 22px); }

/* Row headers */
.matrix-row-header {
  position: sticky;
  left: 0;
  z-index: 1;
  background: var(--nw-surface-sunken);
  padding: 0 0.75rem;
  font-weight: 500;
  font-size: 0.78rem;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  border-bottom: 1px solid var(--nw-border);
  border-right: 1px solid var(--nw-border-strong);
  min-height: var(--cell-h);
  cursor: pointer;
  transition: background-color 0.12s;
}

.matrix-row-header:hover,
.matrix-row-header.crosshair { background: var(--nw-surface-hover); }
.matrix-row-header.crosshair .row-name { color: var(--nw-accent); }

.row-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
  min-width: 0;
}

.matrix-row-header.offline { opacity: 0.6; }

/* Offline agents have nothing recent to show: keep their rows short. */
.matrix-row-header.offline,
.matrix-data-cell.offline-cell { min-height: 30px; }

.matrix-row-header.offline-summary {
  color: var(--nw-text-muted);
  font-weight: 600;
  user-select: none;
  min-height: 36px;
}

.offline-summary-cell {
  display: flex;
  align-items: center;
  padding-left: 1rem;
  background: var(--nw-surface-sunken);
  color: var(--nw-text-muted);
  font-size: 0.72rem;
  cursor: pointer;
  border-bottom: 1px solid var(--nw-border);
  min-height: 36px;
  transition: background-color 0.12s;
}

.offline-summary-cell:hover { background: var(--nw-surface-hover); }

.matrix-header-cell.offline-target { opacity: 0.6; }

.offline-badge {
  font-size: 0.6rem;
  font-weight: 600;
  background: var(--nw-status-critical-soft);
  color: var(--nw-status-critical-fg);
  padding: 0.1rem 0.35rem;
  border-radius: var(--nw-radius-sm);
}

/* Data cells */
.matrix-data-cell {
  position: relative;
  background: var(--nw-surface);
  padding: 3px;
  display: flex;
  align-items: stretch;
  justify-content: center;
  cursor: pointer;
  min-height: var(--cell-h);
  border-bottom: 1px solid var(--nw-border);
  border-right: 1px solid var(--nw-border);
}

.mode-compact .matrix-data-cell { padding: 2px; }

.matrix-data-cell.agent-to-agent {
  background: color-mix(in srgb, var(--nw-accent) 4%, var(--nw-surface));
}

/* Crosshair: highlight the hovered cell's row and column */
.matrix-data-cell.row-hover,
.matrix-data-cell.col-hover {
  background: var(--nw-surface-hover);
}

.matrix-data-cell.row-hover.col-hover {
  box-shadow: inset 0 0 0 2px var(--nw-accent-ring);
  z-index: 0;
}

.matrix-data-cell.offline-cell { opacity: 0.6; }

.self-cell {
  cursor: default;
  background: repeating-linear-gradient(135deg,
    var(--nw-surface-sunken) 0 4px,
    var(--nw-surface) 4px 8px) !important;
}

.self-indicator { display: block; }

/* Return-path marker, coloured by the reverse direction's status */
.bidirectional-indicator {
  position: absolute;
  top: 2px;
  right: 3px;
  font-size: 0.55rem;
  line-height: 1;
  pointer-events: auto;
  color: var(--nw-text-subtle);
}

.rev-healthy  { color: var(--nw-status-healthy); }
.rev-degraded { color: var(--nw-status-degraded); }
.rev-critical { color: var(--nw-status-critical); }
.rev-blocked  { color: var(--nw-status-blocked); }

.bidirectional-indicator.asymmetric {
  padding: 1px 2px;
  border-radius: 3px;
  background: var(--nw-surface);
  box-shadow: 0 0 0 1px currentColor;
}

.mode-compact .bidirectional-indicator {
  top: 0;
  right: 0;
  font-size: 0;
  width: 0;
  height: 0;
  padding: 0;
  border-radius: 0;
  background: none;
  box-shadow: none;
  border-style: solid;
  border-width: 0 7px 7px 0;
  border-color: transparent currentColor transparent transparent;
}

.matrix-row-header.selected,
.matrix-header-cell.selected {
  background: var(--nw-accent-soft);
  box-shadow: inset 0 0 0 2px var(--nw-accent);
}

/* ---------- Popovers ---------- */
.popover-overlay {
  position: fixed;
  inset: 0;
  z-index: 999;
}

.matrix-popover,
.target-popover {
  position: fixed;
  z-index: 1000;
  background: var(--nw-surface);
  color: var(--nw-text);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius-lg);
  box-shadow: var(--nw-shadow-pop);
  animation: popover-in 0.14s ease-out;
}

.matrix-popover { min-width: 280px; max-width: 340px; }

.target-popover {
  z-index: 1001;
  min-width: 320px;
  max-width: 400px;
  max-height: 80vh;
  overflow: hidden;
}

@keyframes popover-in {
  from { opacity: 0; transform: translateY(-6px) scale(0.98); }
  to { opacity: 1; transform: none; }
}

@media (prefers-reduced-motion: reduce) {
  .matrix-popover, .target-popover, .spin, .loading-state .spinner { animation: none; }
}

.popover-arrow {
  position: absolute;
  width: 12px;
  height: 12px;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  transform: rotate(45deg);
  z-index: -1;
}

.matrix-popover.below .popover-arrow {
  top: -6px;
  left: 50%;
  margin-left: -6px;
  border-right: none;
  border-bottom: none;
}

.matrix-popover.above .popover-arrow {
  bottom: -6px;
  left: 50%;
  margin-left: -6px;
  border-left: none;
  border-top: none;
  background: var(--nw-surface);
}

.popover-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 0.75rem 1rem;
  border-bottom: 1px solid var(--nw-border);
  background: var(--nw-surface-sunken);
  border-radius: var(--nw-radius-lg) var(--nw-radius-lg) 0 0;
  gap: 0.5rem;
}

.route-info {
  display: flex;
  align-items: center;
  gap: 0.375rem;
  font-weight: 600;
  font-size: 0.84rem;
  flex-wrap: wrap;
  line-height: 1.4;
}

.route-info .source,
.route-info .target {
  max-width: 120px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.route-info i { color: var(--nw-text-subtle); font-size: 0.75rem; flex-shrink: 0; }

.close-btn {
  background: none;
  border: none;
  cursor: pointer;
  font-size: 1.2rem;
  line-height: 1;
  color: var(--nw-text-muted);
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  flex-shrink: 0;
}

.close-btn:hover { background: var(--nw-surface-hover); color: var(--nw-text); }

.popover-body {
  padding: 0.875rem 1rem;
  display: flex;
  flex-direction: column;
  gap: 0.6rem;
  max-height: 380px;
  overflow-y: auto;
}

.pop-probe {
  background: var(--nw-surface-sunken);
  padding: 0.75rem;
  border-radius: var(--nw-radius);
  border: 1px solid var(--nw-border);
}

.pop-verdict {
  padding: 0.6rem 0.75rem;
  border-radius: var(--nw-radius);
  background: var(--nw-status-unknown-soft);
}
.pop-verdict strong { display: block; font-size: 0.85rem; }
.pop-verdict p { margin: 0.25rem 0 0; font-size: 0.74rem; line-height: 1.45; color: var(--nw-text-muted); }
.pop-verdict.verdict-healthy  { background: var(--nw-status-healthy-soft); }
.pop-verdict.verdict-degraded { background: var(--nw-status-degraded-soft); }
.pop-verdict.verdict-critical { background: var(--nw-status-critical-soft); }
.pop-verdict.verdict-blocked  { background: var(--nw-status-blocked-soft); }

.pop-probe-basis {
  margin-right: auto;
  margin-left: 0.5rem;
  font-size: 0.66rem;
  color: var(--nw-text-muted);
}

.pop-probe-note {
  margin: 6px 0 0;
  font-size: 11px;
  line-height: 1.4;
  color: var(--nw-text-muted);
}

.pop-probe-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  margin-bottom: 0.5rem;
}

.pop-probe-type {
  font-weight: 700;
  font-size: 0.7rem;
  letter-spacing: 0.03em;
  padding: 0.1rem 0.45rem;
  border-radius: var(--nw-radius-sm);
  background: var(--nw-surface-active);
  color: var(--nw-text);
}

.pop-probe-status {
  font-size: 0.66rem;
  text-transform: uppercase;
  font-weight: 700;
  letter-spacing: 0.03em;
  padding: 0.1rem 0.4rem;
  border-radius: var(--nw-radius-sm);
}

.pop-probe-status.status-healthy  { background: var(--nw-status-healthy-soft);  color: var(--nw-status-healthy-fg); }
.pop-probe-status.status-degraded { background: var(--nw-status-degraded-soft); color: var(--nw-status-degraded-fg); }
.pop-probe-status.status-critical { background: var(--nw-status-critical-soft); color: var(--nw-status-critical-fg); }
.pop-probe-status.status-blocked  { background: var(--nw-status-blocked-soft);  color: var(--nw-status-blocked-fg); }
.pop-probe-status.status-unknown  { background: var(--nw-status-unknown-soft);  color: var(--nw-status-unknown-fg); }

.metrics { display: flex; gap: 0.5rem; flex-wrap: wrap; }

.metric {
  display: flex;
  align-items: center;
  gap: 0.35rem;
  font-size: 0.78rem;
  font-variant-numeric: tabular-nums;
  color: var(--nw-text);
  background: var(--nw-surface);
  padding: 0.3rem 0.55rem;
  border-radius: 6px;
  border: 1px solid var(--nw-border);
}

.metric i { font-size: 0.8rem; color: var(--nw-text-subtle); }

.metric.warning {
  color: var(--nw-status-degraded-fg);
  background: var(--nw-status-degraded-soft);
  border-color: transparent;
}

.metric.critical {
  color: var(--nw-status-critical-fg);
  background: var(--nw-status-critical-soft);
  border-color: transparent;
}

.popover-footer {
  padding: 0.75rem 1rem;
  border-top: 1px solid var(--nw-border);
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
}

.popover-footer .btn { font-size: 0.8rem; padding: 0.4rem 0.9rem; border-radius: 6px; }

.target-info { display: flex; align-items: center; gap: 0.75rem; }
.target-info > i { font-size: 1.35rem; color: var(--nw-accent); }
.target-details { display: flex; flex-direction: column; }
.target-name { font-weight: 600; font-size: 0.92rem; }

.target-type-label {
  font-size: 0.68rem;
  color: var(--nw-text-muted);
  text-transform: uppercase;
  letter-spacing: 0.03em;
}

.target-type-label.agent-match {
  color: var(--nw-accent);
  background: var(--nw-accent-soft);
  padding: 0.1rem 0.375rem;
  border-radius: var(--nw-radius-sm);
  text-transform: none;
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
}

.target-summary {
  padding-bottom: 0.5rem;
  border-bottom: 1px solid var(--nw-border);
}

.summary-label { font-size: 0.78rem; color: var(--nw-text-muted); }

.target-entries {
  display: flex;
  flex-direction: column;
  gap: 0.4rem;
  max-height: 300px;
  overflow-y: auto;
}

.target-entry {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 0.45rem 0.7rem;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
}

.entry-source {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  font-size: 0.8rem;
  font-weight: 500;
}

.entry-source i { font-size: 0.85rem; color: var(--nw-text-subtle); }

.entry-probes { display: flex; gap: 0.25rem; }

.mini-bubble {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.6rem;
  font-weight: 700;
  color: #fff;
  cursor: default;
}

.mini-bubble.status-healthy  { background: var(--nw-status-healthy); }
.mini-bubble.status-degraded { background: var(--nw-status-degraded); color: #1f1300; }
.mini-bubble.status-critical { background: var(--nw-status-critical); }
.mini-bubble.status-blocked  { background: var(--nw-status-blocked); }
.mini-bubble.status-unknown  { background: var(--nw-status-unknown); }

.no-entries {
  text-align: center;
  padding: 1rem;
  color: var(--nw-text-muted);
  font-size: 0.84rem;
}

.return-path {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  margin-top: 0.375rem;
  padding-top: 0.375rem;
  border-top: 1px dashed var(--nw-border);
  width: 100%;
}

.return-label {
  font-size: 0.66rem;
  color: var(--nw-text-muted);
  display: flex;
  align-items: center;
  gap: 0.25rem;
}

.bidirectional-entry { border-left: 3px solid var(--nw-accent); }

.agent-badge {
  font-size: 0.56rem;
  text-transform: uppercase;
  padding: 0.1rem 0.3rem;
  border-radius: 3px;
  background: var(--nw-accent-soft);
  color: var(--nw-accent);
  font-weight: 600;
}

.source-popover .target-entry { flex-wrap: wrap; }
.source-popover .entry-source { flex: 1; min-width: 140px; }

/* Cell history strip inside the popover */
.popover-history {
  padding: 0.75rem 1rem 0.25rem;
}

.history-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.4rem;
  font-size: 0.7rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  color: var(--nw-text-muted);
}

.flap-badge {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  text-transform: none;
  letter-spacing: 0;
  padding: 0.1rem 0.45rem;
  border-radius: 999px;
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
}

/* ---------- Legend ---------- */
.matrix-legend {
  display: flex;
  gap: 0.5rem 1.25rem;
  margin-top: 0.875rem;
  flex-wrap: wrap;
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}

.legend-item { display: flex; align-items: center; gap: 0.45rem; }

.legend-bubble { width: 10px; height: 10px; border-radius: 50%; }
.legend-bubble.status-healthy  { background: var(--nw-status-healthy); }
.legend-bubble.status-degraded { background: var(--nw-status-degraded); }
.legend-bubble.status-critical { background: var(--nw-status-critical); }
.legend-bubble.status-blocked  { background: var(--nw-status-blocked); }
.legend-bubble.status-unknown  { background: var(--nw-status-unknown); }

.legend-icon { font-size: 0.8rem; color: var(--nw-text-subtle); }

.legend-probe {
  font-family: var(--nw-font-mono);
  font-size: 0.66rem;
  font-weight: 600;
  padding: 0.05rem 0.35rem;
  border-radius: var(--nw-radius-sm);
  background: var(--nw-surface-active);
  color: var(--nw-text);
}

/* ---------- Responsive ---------- */
@media (max-width: 768px) {
  .connectivity-matrix-container { padding: 1rem 0.75rem; }
  .matrix-header { align-items: stretch; }
  .controls { width: 100%; }
  .search-box { flex: 1; min-width: 0; }
  .segmented span { display: none; }
  .issues-toggle { margin-left: 0; }
  .matrix-grid { --row-head: 140px; }
}
</style>
