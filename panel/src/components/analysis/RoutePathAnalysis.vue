<script lang="ts" setup>
import { ref, onMounted, onUnmounted, computed, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ProbeDataService } from '@/services/apiService'
import type { WorkspaceRouteAnalysis, AgentRouteInfo, RouteIncident } from './types'

const props = defineProps<{
  workspaceId: number | string
}>()

const route = useRoute()
const router = useRouter()

const analysis = ref<WorkspaceRouteAnalysis | null>(null)
const loading = ref(true)
const isRefreshing = ref(false)
const error = ref('')
const expandedAgents = ref<Set<number>>(new Set())
const expandedIncidents = ref<Set<string>>(new Set())
const refreshInterval = ref<ReturnType<typeof setInterval> | null>(null)
const secondsUntilRefresh = ref(60)
const countdownInterval = ref<ReturnType<typeof setInterval> | null>(null)

// Filter/sort state
const searchQuery = ref('')
const filterType = ref<'all' | 'issues' | 'route_change' | 'ip_change' | 'isp_change'>('all')
const sortBy = ref<'name' | 'issues' | 'latency' | 'routes'>('name')
const currentPage = ref(1)
const pageSize = ref(25)
const compactMode = ref(false)

// Time range (maps to the backend's lookback=<hours> param)
const lookbackOptions = [
  { hours: 1, label: '1h' },
  { hours: 6, label: '6h' },
  { hours: 24, label: '24h' },
  { hours: 168, label: '7d' },
]
const lookbackHours = ref<number>(24)

// Targets section view: shared (2+ agents) or all
const targetView = ref<'shared' | 'all'>('shared')

// Flash-highlight key for cross-linking incidents to routes ("<agentId>-<probeId>")
const highlightedRouteKey = ref<string | null>(null)
let highlightTimeout: ReturnType<typeof setTimeout> | null = null

// Unified per-hop view model, precomputed per route and cached on the route
// object (WeakMap so entries are released when analysis data is replaced).
// Prefers the backend's enriched latest_hops_detail (latency/loss/is_rate_limited)
// and falls back to intermediate_hops only when detail metrics are absent.
interface HopView {
  ip: string
  label: string
  isAgent: boolean
  agentId?: number
  latency: number | null
  loss: number | null
  isRateLimited: boolean
}

const routeHopViewsCache = new WeakMap<object, HopView[]>()

function buildHopViews(r: any): HopView[] {
  const hops: string[] = r.latest_hops || []
  return hops.map((rawIp: string, idx: number) => {
    const detail = r.latest_hops_detail?.[idx]
    const ip = detail?.ip || rawIp
    // detail omits zero values (omitempty), so ?? null treats absent as unknown
    let latency: number | null = detail?.latency ?? null
    let loss: number | null = detail?.loss ?? null
    if ((latency == null || loss == null) && r.intermediate_hops) {
      const m = r.intermediate_hops.find((h: any) => h.ip === ip)
      if (m) {
        if (latency == null) latency = m.latency
        if (loss == null) loss = m.loss
      }
    }
    return {
      ip,
      label: detail?.hostname || ip,
      isAgent: !!detail?.is_agent,
      agentId: detail?.agent_id || undefined,
      latency,
      loss,
      isRateLimited: !!detail?.is_rate_limited,
    }
  })
}

function getRouteHopViews(r: any): HopView[] {
  const cached = routeHopViewsCache.get(r)
  if (cached) return cached
  const views = buildHopViews(r)
  routeHopViewsCache.set(r, views)
  return views
}

// Selected hop for detail panel
const selectedHop = ref<(HopView & { sharedWith: string[] }) | null>(null)

async function fetchAnalysis() {
  try {
    if (analysis.value) {
      isRefreshing.value = true
    } else {
      loading.value = true
    }
    analysis.value = await ProbeDataService.workspaceRouteAnalysis(props.workspaceId, { lookback: lookbackHours.value })
    error.value = ''
  } catch (e: any) {
    if (e?.response?.status === 504) {
      error.value = 'Route analysis timed out — try a shorter time range.'
    } else {
      error.value = e?.message || 'Failed to fetch route analysis'
    }
  } finally {
    loading.value = false
    isRefreshing.value = false
    secondsUntilRefresh.value = 60
  }
}

function stopRefreshTimer() {
  if (refreshInterval.value) { clearInterval(refreshInterval.value); refreshInterval.value = null }
  if (countdownInterval.value) { clearInterval(countdownInterval.value); countdownInterval.value = null }
}

function startRefreshTimer() {
  stopRefreshTimer()
  refreshInterval.value = setInterval(fetchAnalysis, 60000)
  countdownInterval.value = setInterval(() => {
    if (secondsUntilRefresh.value > 0) {
      secondsUntilRefresh.value--
    }
  }, 1000)
}

// Pause the auto-refresh while the tab is hidden — no point burning a heavy
// ClickHouse query nobody is looking at. Refresh immediately on return.
function onVisibilityChange() {
  if (document.hidden) {
    stopRefreshTimer()
  } else {
    fetchAnalysis()
    startRefreshTimer()
  }
}

function toggleAgent(id: number) {
  if (expandedAgents.value.has(id)) {
    expandedAgents.value.delete(id)
  } else {
    expandedAgents.value.add(id)
  }
  persistQuery()
}

function toggleIncident(id: string) {
  if (expandedIncidents.value.has(id)) {
    expandedIncidents.value.delete(id)
  } else {
    expandedIncidents.value.add(id)
  }
}

// ── URL persistence ──────────────────────────────────────────────────────
// Sync filter/sort/lookback/expanded state to the query string so a routes
// view is deep-linkable (e.g. ?filter=issues&lookback=6) and survives
// switching between workspace view tabs.
function persistQuery() {
  const query: Record<string, any> = { ...route.query }
  const setOrDelete = (key: string, val: string | null) => {
    if (val == null || val === '') delete query[key]
    else query[key] = val
  }
  setOrDelete('q', searchQuery.value)
  setOrDelete('filter', filterType.value === 'all' ? null : filterType.value)
  setOrDelete('sort', sortBy.value === 'name' ? null : sortBy.value)
  setOrDelete('lookback', lookbackHours.value === 24 ? null : String(lookbackHours.value))
  setOrDelete('targets', targetView.value === 'shared' ? null : targetView.value)
  setOrDelete('expanded', expandedAgents.value.size ? [...expandedAgents.value].join(',') : null)
  router.replace({ query })
}

function restoreFromQuery() {
  const q = route.query
  if (typeof q.q === 'string') searchQuery.value = q.q
  if (typeof q.filter === 'string' && ['all', 'issues', 'route_change', 'ip_change', 'isp_change'].includes(q.filter)) {
    filterType.value = q.filter as typeof filterType.value
  }
  if (typeof q.sort === 'string' && ['name', 'issues', 'latency', 'routes'].includes(q.sort)) {
    sortBy.value = q.sort as typeof sortBy.value
  }
  const lb = Number(q.lookback)
  if (lookbackOptions.some(o => o.hours === lb)) lookbackHours.value = lb
  if (q.targets === 'all') targetView.value = 'all'
  if (typeof q.expanded === 'string' && q.expanded) {
    expandedAgents.value = new Set(q.expanded.split(',').map(Number).filter(Number.isFinite))
  }
}

// ── Incident → route cross-linking ───────────────────────────────────────
// Scroll to the affected agent card, expand it, and flash-highlight the
// specific route. Clears filters first if they'd hide the agent.
async function goToAgentRoute(incident: RouteIncident) {
  const agentId = incident.agent_id
  if (!analysis.value?.agents?.some(a => a.agent_id === agentId)) return

  if (!filteredAgents.value.some(a => a.agent_id === agentId)) {
    searchQuery.value = ''
    filterType.value = 'all'
  }
  const idx = filteredAgents.value.findIndex(a => a.agent_id === agentId)
  if (idx >= 0) {
    currentPage.value = Math.floor(idx / pageSize.value) + 1
  }
  if (!expandedAgents.value.has(agentId)) {
    expandedAgents.value.add(agentId)
    persistQuery()
  }
  await nextTick()
  document.getElementById(`agent-card-${agentId}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' })
  if (incident.probe_id) {
    highlightedRouteKey.value = `${agentId}-${incident.probe_id}`
    if (highlightTimeout) clearTimeout(highlightTimeout)
    highlightTimeout = setTimeout(() => { highlightedRouteKey.value = null }, 3500)
  }
}

function severityClass(severity: string) {
  switch (severity) {
    case 'critical': return 'critical'
    case 'warning': return 'warning'
    case 'info': return 'info'
    default: return 'info'
  }
}

function incidentIcon(type_: string) {
  switch (type_) {
    case 'ip_change': return 'bi-globe2'
    case 'isp_change': return 'bi-building'
    case 'route_change': return 'bi-shuffle'
    default: return 'bi-exclamation-circle'
  }
}

// Group incidents by severity
const groupedIncidents = computed(() => {
  if (!analysis.value?.incidents?.length) return { critical: [], warning: [], info: [] }
  const groups = { critical: [] as RouteIncident[], warning: [] as RouteIncident[], info: [] as RouteIncident[] }
  for (const inc of analysis.value.incidents) {
    if (inc.severity === 'critical') groups.critical.push(inc)
    else if (inc.severity === 'warning') groups.warning.push(inc)
    else groups.info.push(inc)
  }
  return groups
})

// Shared hop agents map
const sharedHopAgents = computed(() => {
  if (!analysis.value?.shared_hops?.length) return {}
  const map: Record<string, string[]> = {}
  for (const sh of analysis.value.shared_hops) {
    map[sh.hop_ip] = sh.agent_names
  }
  return map
})

// Filtered and sorted agents
const filteredAgents = computed(() => {
  if (!analysis.value?.agents?.length) return []
  
  let agents = [...analysis.value.agents]
  
  // Apply search filter
  if (searchQuery.value) {
    const query = searchQuery.value.toLowerCase()
    agents = agents.filter(a => 
      a.agent_name.toLowerCase().includes(query) ||
      a.public_ip?.toLowerCase().includes(query) ||
      a.isp?.toLowerCase().includes(query)
    )
  }
  
  // Apply type filter
  if (filterType.value !== 'all') {
    agents = agents.filter(a => {
      switch (filterType.value) {
        case 'issues': return a.has_ip_change || a.has_isp_change || a.routes?.some(r => r.has_route_change)
        case 'route_change': return a.routes?.some(r => r.has_route_change)
        case 'ip_change': return a.has_ip_change
        case 'isp_change': return a.has_isp_change
        default: return true
      }
    })
  }
  
  // Apply sorting
  agents.sort((a, b) => {
    switch (sortBy.value) {
      case 'name': return a.agent_name.localeCompare(b.agent_name)
      case 'issues': {
        const aIssues = (a.has_ip_change ? 1 : 0) + (a.has_isp_change ? 1 : 0) + (a.routes?.filter(r => r.has_route_change).length || 0)
        const bIssues = (b.has_ip_change ? 1 : 0) + (b.has_isp_change ? 1 : 0) + (b.routes?.filter(r => r.has_route_change).length || 0)
        return bIssues - aIssues
      }
      case 'latency': {
        // Worst latency first: rank by each agent's slowest route so the
        // agents needing attention surface at the top.
        const worst = (a: AgentRouteInfo) =>
          Math.max(0, ...(a.routes?.map(r => r.avg_end_hop_latency ?? 0) || [0]))
        return worst(b) - worst(a)
      }
      case 'routes': return (b.routes?.length || 0) - (a.routes?.length || 0)
      default: return 0
    }
  })
  
  return agents
})

// Paginated agents
const paginatedAgents = computed(() => {
  const start = (currentPage.value - 1) * pageSize.value
  return filteredAgents.value.slice(start, start + pageSize.value)
})

const totalPages = computed(() => Math.ceil(filteredAgents.value.length / pageSize.value))

// Stats computed
const routeChangeCount = computed(() =>
  analysis.value?.incidents?.filter(i => i.type === 'route_change').length || 0
)
const ipChangeCount = computed(() =>
  analysis.value?.incidents?.filter(i => i.type === 'ip_change').length || 0
)
const ispChangeCount = computed(() =>
  analysis.value?.incidents?.filter(i => i.type === 'isp_change').length || 0
)

// ── Merged targets ───────────────────────────────────────────────────────
// Common Targets (1+ agents) enriched with Shared Destinations data
// (target_ip), rendered as one section with a shared/all toggle. The two
// backend lists describe the same thing at different agent-count thresholds.
interface TargetRow {
  target: string
  target_ip?: string
  agent_count: number
  probe_count: number
  agent_names: string[]
  avg_end_latency_ms?: number
  avg_end_loss_pct?: number
  has_issues: boolean
}

const allTargets = computed<TargetRow[]>(() => {
  if (!analysis.value) return []
  const destByTarget = new Map((analysis.value.shared_destinations || []).map(d => [d.target, d]))
  const rows: TargetRow[] = (analysis.value.common_targets || []).map(t => {
    const d = destByTarget.get(t.target)
    return {
      target: t.target,
      target_ip: d?.target_ip,
      agent_count: t.agent_count,
      probe_count: t.probe_count,
      agent_names: t.agent_names,
      avg_end_latency_ms: t.avg_end_latency_ms ?? d?.avg_end_latency_ms,
      avg_end_loss_pct: t.avg_end_loss_pct ?? d?.avg_end_loss_pct,
      has_issues: t.has_issues || !!d?.has_issues,
    }
  })
  // Defensive: include any shared destination missing from common_targets.
  for (const d of analysis.value.shared_destinations || []) {
    if (!rows.some(r => r.target === d.target)) {
      rows.push({
        target: d.target,
        target_ip: d.target_ip,
        agent_count: d.agent_count,
        probe_count: d.agent_count,
        agent_names: d.agent_names,
        avg_end_latency_ms: d.avg_end_latency_ms,
        avg_end_loss_pct: d.avg_end_loss_pct,
        has_issues: d.has_issues,
      })
    }
  }
  return rows
})

const displayedTargets = computed(() =>
  targetView.value === 'shared'
    ? allTargets.value.filter(t => t.agent_count > 1)
    : allTargets.value
)

const sharedTargetCount = computed(() => allTargets.value.filter(t => t.agent_count > 1).length)

// Time ago helper
function timeAgo(date: string): string {
  const seconds = Math.floor((Date.now() - new Date(date).getTime()) / 1000)
  if (seconds < 60) return 'just now'
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ago`
  return `${Math.floor(seconds / 86400)}d ago`
}

// Duration helper — same units as timeAgo but without the " ago" suffix,
// used to express "changed for 3h" rather than "changed 3h ago".
function durationLabel(date: string): string {
  const seconds = Math.floor((Date.now() - new Date(date).getTime()) / 1000)
  if (seconds < 0) return '0m'
  if (seconds < 60) return `${seconds}s`
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h`
  return `${Math.floor(seconds / 86400)}d`
}

// Parse the baseline route path string ("a -> b -> c") into an ordered list
// of hops. Mirrors parseHopPath on the backend so the diff matches.
function parseBaselineHops(path: string | undefined): string[] {
  if (!path) return []
  return path.split(/\s*->\s*/).map(p => p.trim()).filter(p => p && p !== '*')
}

// Compute a hop-level diff between the baseline and current path. Returns
// the ordered list of hops with a per-hop status: unchanged / added / removed.
interface DiffHop {
  ip: string
  status: 'unchanged' | 'added' | 'removed'
}

function diffRouteHops(baselinePath: string | undefined, latestHops: string[] | undefined): DiffHop[] {
  const baseline = parseBaselineHops(baselinePath)
  const current = (latestHops || []).filter(ip => ip && ip !== '*')
  const out: DiffHop[] = []
  const usedCurrent = new Set<number>()

  // Walk baseline in order, greedily matching each current hop that still
  // appears later in the path. This preserves positional context so the
  // diff reads as "hop 3 swapped for a new one" rather than just two lists.
  for (let i = 0; i < baseline.length; i++) {
    const b = baseline[i]
    let matchedIdx = -1
    for (let j = 0; j < current.length; j++) {
      if (usedCurrent.has(j)) continue
      if (current[j] === b) { matchedIdx = j; break }
    }
    if (matchedIdx >= 0) {
      usedCurrent.add(matchedIdx)
      out.push({ ip: b, status: 'unchanged' })
    } else {
      out.push({ ip: b, status: 'removed' })
    }
  }
  // Remaining current hops that didn't match anything in baseline are new.
  for (let j = 0; j < current.length; j++) {
    if (!usedCurrent.has(j)) {
      out.push({ ip: current[j], status: 'added' })
    }
  }
  return out
}

function hopHealthClass(latency: number, loss: number): string {
  if (latency > 150 || loss > 3) return 'poor'
  if (latency >= 50 || loss > 0) return 'degraded'
  return 'healthy'
}

// Stability uses the same health classes as hops so there's one color
// language across the page (healthy/degraded/poor).
function stabilityClass(pct: number | null): string {
  if (pct === null) return ''
  if (pct < 70) return 'poor'
  if (pct < 90) return 'degraded'
  return 'healthy'
}

// Hop click handler
function showHopDetail(hop: HopView) {
  selectedHop.value = { ...hop, sharedWith: sharedHopAgents.value[hop.ip] || [] }
}

function closeHopDetail() {
  selectedHop.value = null
}

// Expand/collapse all
function expandAll() {
  filteredAgents.value.forEach(a => expandedAgents.value.add(a.agent_id))
  persistQuery()
}

function collapseAll() {
  expandedAgents.value.clear()
  persistQuery()
}

// Reset page on filter change
watch([searchQuery, filterType, sortBy], () => {
  currentPage.value = 1
})

// Persist view state to the URL on change
watch([searchQuery, filterType, sortBy, lookbackHours, targetView], persistQuery)

// Refetch when the time range changes. Guarded on analysis being loaded so
// restoreFromQuery() on mount doesn't trigger a duplicate fetch — onMounted
// already kicks off the initial one.
watch(lookbackHours, () => {
  if (analysis.value) fetchAnalysis()
})

onMounted(() => {
  restoreFromQuery()
  fetchAnalysis()
  startRefreshTimer()
  document.addEventListener('visibilitychange', onVisibilityChange)
})

onUnmounted(() => {
  stopRefreshTimer()
  if (highlightTimeout) clearTimeout(highlightTimeout)
  document.removeEventListener('visibilitychange', onVisibilityChange)
})
</script>

<template>
  <div class="route-analysis">
    <!-- Loading state (initial load) -->
    <div v-if="loading && !analysis" class="text-center py-5">
      <div class="spinner-border text-primary" role="status">
        <span class="visually-hidden">Loading...</span>
      </div>
      <p class="text-muted mt-2">Analyzing routes across agents...</p>
    </div>

    <!-- Error -->
    <div v-else-if="error && !analysis" class="error-state">
      <i class="bi bi-exclamation-triangle fs-1 text-warning mb-3"></i>
      <h5 class="text-muted">Route Analysis Unavailable</h5>
      <p class="text-muted small">{{ error }}</p>
      <button class="btn btn-sm btn-outline-primary" @click="fetchAnalysis">
        <i class="bi bi-arrow-clockwise me-1"></i>Retry
      </button>
    </div>

    <!-- Content -->
    <div v-else-if="analysis">
      <!-- Loading overlay for refresh -->
      <div v-if="isRefreshing" class="refresh-overlay">
        <div class="refresh-spinner">
          <div class="spinner-border text-primary" role="status">
            <span class="visually-hidden">Refreshing...</span>
          </div>
          <span>Updating analysis...</span>
        </div>
      </div>

      <!-- Header with controls -->
      <div class="analysis-header">
        <div class="header-top">
          <h5 class="section-title mb-0">
            <i class="bi bi-diagram-3 me-1"></i>Route Analysis
          </h5>
          <div class="header-actions">
            <button class="btn btn-sm btn-outline-secondary" @click="compactMode = !compactMode" :title="compactMode ? 'Expand all' : 'Collapse all'" :aria-label="compactMode ? 'Expand all' : 'Collapse all'">
              <i :class="compactMode ? 'bi bi-arrows-expand' : 'bi bi-arrows-collapse'"></i>
            </button>
            <button class="btn btn-sm btn-outline-secondary" @click="expandedAgents.size ? collapseAll() : expandAll()">
              {{ expandedAgents.size ? 'Collapse All' : 'Expand All' }}
            </button>
            <button class="btn btn-sm btn-outline-primary" @click="fetchAnalysis" :disabled="loading || isRefreshing">
              <i class="bi bi-arrow-clockwise" :class="{ 'spinning': loading || isRefreshing }"></i>
            </button>
          </div>
        </div>
        
        <!-- Filter controls -->
        <div class="filter-bar">
          <div class="search-input-wrapper">
            <i class="bi bi-search"></i>
            <input v-model="searchQuery" type="text" placeholder="Search agents..." class="search-input" />
          </div>
          <select v-model="filterType" class="filter-select">
            <option value="all">All routes</option>
            <option value="issues">Has issues</option>
            <option value="route_change">Route changes</option>
            <option value="ip_change">IP changes</option>
            <option value="isp_change">ISP changes</option>
          </select>
          <select v-model="sortBy" class="sort-select">
            <option value="name">Name A-Z</option>
            <option value="issues">Most issues</option>
            <option value="latency">Worst latency</option>
            <option value="routes">Most routes</option>
          </select>
          <div class="seg-toggle" role="group" aria-label="Time range">
            <button v-for="opt in lookbackOptions" :key="opt.hours"
                    class="seg-btn" :class="{ active: lookbackHours === opt.hours }"
                    @click="lookbackHours = opt.hours">{{ opt.label }}</button>
          </div>
        </div>

        <!-- Stats bar -->
        <div class="stats-bar">
          <div class="stat-pill primary">
            <div class="stat-inner">
              <i class="bi bi-hdd-network"></i>
              <span class="stat-value">{{ analysis.total_agents }}</span>
              <span class="stat-label">agents</span>
            </div>
          </div>
          <div class="stat-pill primary">
            <div class="stat-inner">
              <i class="bi bi-diagram-2"></i>
              <span class="stat-value">{{ analysis.total_routes }}</span>
              <span class="stat-label">routes</span>
            </div>
          </div>
          <div class="stat-pill primary">
            <div class="stat-inner">
              <i class="bi bi-share"></i>
              <span class="stat-value">{{ analysis.shared_hops?.length || 0 }}</span>
              <span class="stat-label">shared hops</span>
            </div>
          </div>
          <div class="stat-pill primary">
            <div class="stat-inner">
              <i class="bi bi-geo-alt"></i>
              <span class="stat-value">{{ sharedTargetCount }}</span>
              <span class="stat-label">shared targets</span>
            </div>
          </div>
          <div v-if="analysis.shared_asns?.length" class="stat-pill primary">
            <div class="stat-inner">
              <i class="bi bi-globe-americas"></i>
              <span class="stat-value">{{ analysis.shared_asns.length }}</span>
              <span class="stat-label">shared ASNs</span>
            </div>
          </div>
          <div v-if="routeChangeCount > 0" class="stat-pill warning">
            <div class="stat-inner">
              <i class="bi bi-shuffle"></i>
              <span class="stat-value">{{ routeChangeCount }}</span>
              <span class="stat-label">route changes</span>
            </div>
          </div>
          <div v-if="ipChangeCount > 0" class="stat-pill info">
            <div class="stat-inner">
              <i class="bi bi-globe2"></i>
              <span class="stat-value">{{ ipChangeCount }}</span>
              <span class="stat-label">IP changes</span>
            </div>
          </div>
          <div v-if="ispChangeCount > 0" class="stat-pill danger">
            <div class="stat-inner">
              <i class="bi bi-building"></i>
              <span class="stat-value">{{ ispChangeCount }}</span>
              <span class="stat-label">ISP changes</span>
            </div>
          </div>
          <div class="stat-pill ml-auto">
            <div class="stat-inner timestamp">
              <i class="bi bi-clock"></i>
              <span>{{ timeAgo(analysis.generated_at) }}</span>
              <span class="refresh-countdown" v-if="!loading">· {{ secondsUntilRefresh }}s</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Incidents grouped by severity -->
      <div v-if="analysis.incidents?.length" class="incidents-section">
        <div v-for="(incidents, severity) in groupedIncidents" :key="severity">
          <div v-if="incidents.length > 0" class="severity-group">
            <h6 class="severity-header" :class="severity">
              <i :class="severity === 'critical' ? 'bi bi-x-octagon-fill' : severity === 'warning' ? 'bi bi-exclamation-triangle-fill' : 'bi bi-info-circle-fill'"></i>
              {{ severity === 'critical' ? 'Critical' : severity === 'warning' ? 'Warning' : 'Info' }}
              <span class="badge-count">{{ incidents.length }}</span>
            </h6>
            <div v-for="incident in incidents" :key="incident.id" class="incident-card" :class="[severity, { expanded: expandedIncidents.has(incident.id) }]" @click="toggleIncident(incident.id)">
              <div class="incident-header">
                <div class="incident-icon">
                  <i :class="['bi', incidentIcon(incident.type)]"></i>
                </div>
                <div class="incident-content">
                  <div class="incident-title">{{ incident.message }}</div>
                  <div class="incident-meta">
                    <span class="meta-badge agent-link" title="Jump to this agent's routes" @click.stop="goToAgentRoute(incident)">{{ incident.agent_name }}</span>
                    <span v-if="incident.target" class="meta-badge target">
                      <i class="bi bi-arrow-right"></i> {{ incident.target }}
                    </span>
                    <span v-if="incident.detected_at" class="meta-badge time">
                      {{ timeAgo(incident.detected_at) }}
                    </span>
                    <span v-if="incident.type === 'route_change' && incident.stability_pct != null" class="meta-badge" :class="stabilityClass(incident.stability_pct)" :title="`Route stability: ${Math.round(incident.stability_pct)}% of recent traces share the dominant signature`">
                      <i class="bi bi-activity"></i> {{ Math.round(incident.stability_pct) }}% stable
                    </span>
                    <span v-if="incident.type === 'route_change' && incident.jaccard != null" class="meta-badge" :title="`Hop-set similarity between baseline and current path (Jaccard)`">
                      <i class="bi bi-bezier2"></i> {{ Math.round(incident.jaccard * 100) }}% overlap
                    </span>
                  </div>
                </div>
                <i :class="['bi', expandedIncidents.has(incident.id) ? 'bi-chevron-up' : 'bi-chevron-down', 'expand-icon']"></i>
              </div>
              <div v-if="expandedIncidents.has(incident.id)" class="incident-details">
                <!-- route_change: render a side-by-side before/after diff using the actual IP paths. -->
                <div v-if="incident.type === 'route_change' && (incident.baseline_path || incident.current_path)" class="route-change-view">
                  <div v-if="incident.baseline_path" class="route-change-column baseline">
                    <div class="route-change-column-header">
                      <i class="bi bi-bookmark-fill"></i> Baseline
                      <span v-if="incident.baseline_hop_count != null" class="hop-count-pill">{{ incident.baseline_hop_count }} hops</span>
                    </div>
                    <div class="route-change-path">
                      <template v-for="(ip, idx) in parseBaselineHops(incident.baseline_path)" :key="`b-${idx}`">
                        <span v-if="idx > 0" class="hop-arrow">→</span>
                        <code class="route-change-hop"
                              :class="incident.removed_hops?.includes(ip) ? 'removed' : 'unchanged'"
                              :title="incident.removed_hops?.includes(ip) ? 'No longer in current path' : 'Still in current path'">{{ ip }}</code>
                      </template>
                    </div>
                    <div v-if="incident.baseline_fingerprint" class="fingerprint-line" :title="`Route baseline fingerprint: ${incident.baseline_fingerprint}`">
                      <i class="bi bi-fingerprint"></i> <code>{{ incident.baseline_fingerprint.slice(0, 12) }}…</code>
                    </div>
                  </div>
                  <div class="route-change-arrow">
                    <i class="bi bi-arrow-right"></i>
                  </div>
                  <div class="route-change-column current">
                    <div class="route-change-column-header">
                      <i class="bi bi-broadcast"></i> Current
                      <span v-if="incident.current_hop_count != null" class="hop-count-pill">{{ incident.current_hop_count }} hops</span>
                    </div>
                    <div class="route-change-path">
                      <template v-for="(ip, idx) in parseBaselineHops(incident.current_path)" :key="`c-${idx}`">
                        <span v-if="idx > 0" class="hop-arrow">→</span>
                        <code class="route-change-hop"
                              :class="incident.added_hops?.includes(ip) ? 'added' : 'unchanged'"
                              :title="incident.added_hops?.includes(ip) ? 'New hop not in baseline' : 'Unchanged from baseline'">{{ ip }}</code>
                      </template>
                    </div>
                    <div v-if="incident.current_fingerprint" class="fingerprint-line" :title="`Current signature: ${incident.current_fingerprint}`">
                      <i class="bi bi-fingerprint"></i> <code>{{ incident.current_fingerprint.slice(0, 12) }}…</code>
                    </div>
                  </div>
                </div>

                <!-- Summary stats line — only shown when we have structured change data. -->
                <div v-if="incident.type === 'route_change' && (incident.added_hops?.length || incident.removed_hops?.length || incident.trace_count)" class="route-change-stats">
                  <span v-if="incident.added_hops?.length" class="stat-pill added">
                    <i class="bi bi-plus-circle"></i> {{ incident.added_hops.length }} added
                  </span>
                  <span v-if="incident.removed_hops?.length" class="stat-pill removed">
                    <i class="bi bi-dash-circle"></i> {{ incident.removed_hops.length }} removed
                  </span>
                  <span v-if="incident.trace_count" class="stat-pill" :title="`${incident.trace_count} traces considered for this change detection`">
                    <i class="bi bi-list-ol"></i> {{ incident.trace_count }} traces
                  </span>
                  <span v-if="incident.detected_at" class="stat-pill" :title="`Route change first observed at ${incident.detected_at}`">
                    <i class="bi bi-clock-history"></i> changed for {{ durationLabel(incident.detected_at) }}
                  </span>
                </div>

                <!-- Fallback evidence list — only when structured data isn't available (e.g. ip_change, isp_change, or older backends). -->
                <div v-if="incident.evidence?.length" class="evidence-list">
                  <div v-for="(e, i) in incident.evidence" :key="i" class="evidence-item">
                    <i class="bi bi-check-circle"></i>{{ e }}
                  </div>
                </div>

                <!-- Cross-link to the affected agent route -->
                <div class="incident-actions">
                  <button class="btn btn-sm btn-outline-primary" @click.stop="goToAgentRoute(incident)">
                    <i class="bi bi-crosshair me-1"></i>View affected route
                  </button>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      <!-- MTR Targets — merged view of common targets (1+ agents) and shared
           destinations (2+ agents), with a shared/all toggle -->
      <div v-if="allTargets.length" class="targets-section">
        <div class="section-header targets-header">
          <h6 class="section-title mb-0">
            <i class="bi bi-bullseye me-1"></i>MTR Targets
            <span class="badge-count">{{ displayedTargets.length }}</span>
          </h6>
          <div class="seg-toggle" role="group" aria-label="Target scope">
            <button class="seg-btn" :class="{ active: targetView === 'shared' }" @click="targetView = 'shared'">Shared (2+ agents)</button>
            <button class="seg-btn" :class="{ active: targetView === 'all' }" @click="targetView = 'all'">All</button>
          </div>
        </div>
        <p class="section-subtitle">Endpoints agents are MTR-ing. Targets probed by multiple agents are highlighted — these routes are most likely to share common infrastructure.</p>
        <div v-if="displayedTargets.length" class="common-targets-list">
          <div v-for="t in displayedTargets" :key="t.target" class="target-row" :class="{ 'multi-agent': t.agent_count > 1, 'has-issues': t.has_issues }">
            <div class="target-main">
              <i class="bi bi-bullseye target-icon" :class="t.agent_count > 1 ? 'text-primary' : 'text-muted'"></i>
              <code class="target-name">{{ t.target }}</code>
              <span v-if="t.target_ip && t.target_ip !== t.target" class="target-ip">{{ t.target_ip }}</span>
            </div>
            <div class="target-meta">
              <span v-if="t.avg_end_latency_ms != null" class="metric-badge" :class="hopHealthClass(t.avg_end_latency_ms, t.avg_end_loss_pct || 0)">
                {{ t.avg_end_latency_ms.toFixed(0) }}ms
              </span>
              <span v-if="t.avg_end_loss_pct != null && t.avg_end_loss_pct > 0" class="metric-badge loss" :class="hopHealthClass(t.avg_end_latency_ms || 0, t.avg_end_loss_pct)">
                {{ t.avg_end_loss_pct.toFixed(1) }}%
              </span>
              <span class="agent-count-badge" :class="{ 'multi': t.agent_count > 1 }">
                <i class="bi bi-hdd-network"></i>
                {{ t.agent_count }}<span class="text-muted">/{{ t.probe_count }}</span>
              </span>
            </div>
            <div v-if="t.agent_names?.length" class="target-agents">
              <span v-for="name in t.agent_names.slice(0, 4)" :key="name" class="agent-tag">{{ name }}</span>
              <span v-if="t.agent_names.length > 4" class="agent-tag more">+{{ t.agent_names.length - 4 }}</span>
            </div>
          </div>
        </div>
        <p v-else class="section-subtitle empty-targets">
          <i class="bi bi-info-circle me-1"></i>No shared targets — no two agents are MTR-ing the same endpoint. Switch to <strong>All</strong> to see every target.
        </p>
      </div>

      <!-- Shared ASNs — common upstream networks traversed by 2+ agents -->
      <div v-if="analysis.shared_asns?.length" class="shared-asns-section">
        <h6 class="section-title">
          <i class="bi bi-globe-americas me-1"></i>Shared Upstream Networks (ASN)
          <span class="badge-count">{{ analysis.shared_asns.length }}</span>
        </h6>
        <p class="section-subtitle">Autonomous Systems that route traffic for 2+ agents. This surfaces common transit networks even when last-mile hops differ.</p>
        <div class="shared-asns-grid">
          <div v-for="asn in analysis.shared_asns" :key="asn.asn" class="asn-card" :class="hopHealthClass(asn.avg_latency_ms || 0, asn.avg_loss_pct || 0)">
            <div class="asn-header">
              <div class="asn-icon">
                <i class="bi bi-globe-americas"></i>
              </div>
              <div class="asn-info">
                <div class="asn-number">AS{{ asn.asn }}</div>
                <div v-if="asn.asn_org" class="asn-org">{{ asn.asn_org }}</div>
              </div>
              <div class="asn-count">
                <span class="count-badge">{{ asn.agent_count }}</span>
                <span class="count-label">agents</span>
              </div>
            </div>
            <div v-if="asn.avg_latency_ms != null || asn.avg_loss_pct != null" class="asn-metrics">
              <span v-if="asn.avg_latency_ms != null" class="metric-badge" :class="hopHealthClass(asn.avg_latency_ms, asn.avg_loss_pct || 0)">
                {{ asn.avg_latency_ms.toFixed(0) }}ms
              </span>
              <span v-if="asn.avg_loss_pct != null && asn.avg_loss_pct > 0" class="metric-badge loss" :class="hopHealthClass(asn.avg_latency_ms || 0, asn.avg_loss_pct)">
                {{ asn.avg_loss_pct.toFixed(1) }}%
              </span>
            </div>
            <div class="asn-agents">
              <span v-for="name in asn.agent_names.slice(0, 3)" :key="name" class="agent-tag">{{ name }}</span>
              <span v-if="asn.agent_names.length > 3" class="agent-tag more">+{{ asn.agent_names.length - 3 }}</span>
            </div>
            <div v-if="asn.hop_ips?.length" class="asn-hops" :title="asn.hop_ips.join(', ')">
              <i class="bi bi-router"></i>
              <span class="hop-ip-text">{{ asn.hop_ips.slice(0, 3).join(', ') }}<span v-if="asn.hop_ips.length > 3"> +{{ asn.hop_ips.length - 3 }} more</span></span>
            </div>
          </div>
        </div>
      </div>

      <!-- Shared Hops (exact IP matches across agents) -->
      <div class="shared-hops-section">
        <h6 class="section-title">
          <i class="bi bi-share me-1"></i>Shared Network Hops
          <span v-if="analysis.shared_hops?.length" class="badge-count">{{ analysis.shared_hops.length }}</span>
        </h6>
        <p v-if="!analysis.shared_hops?.length" class="section-subtitle">
          <i class="bi bi-info-circle me-1"></i>No exact IP matches found across agent routes. Agents on different last-mile ISPs typically have different intermediate routers — check the <strong>MTR Targets</strong> and <strong>Shared ASNs</strong> sections for cross-agent patterns.
        </p>
        <div v-else class="shared-hops-grid">
          <div v-for="hop in analysis.shared_hops" :key="hop.hop_ip" class="hop-card" :class="hopHealthClass(hop.avg_latency || 0, hop.avg_loss || 0)">
            <div class="hop-header">
              <div class="hop-icon">
                <i class="bi bi-router"></i>
              </div>
              <div class="hop-info">
                <code class="hop-ip">{{ hop.hop_ip }}</code>
                <div v-if="hop.avg_latency != null || hop.avg_loss != null" class="hop-metrics">
                  <span v-if="hop.avg_latency != null" class="metric-badge" :class="hopHealthClass(hop.avg_latency, hop.avg_loss || 0)">
                    {{ hop.avg_latency.toFixed(0) }}ms
                  </span>
                  <span v-if="hop.avg_loss != null && hop.avg_loss > 0" class="metric-badge loss" :class="hopHealthClass(hop.avg_latency || 0, hop.avg_loss)">
                    {{ hop.avg_loss.toFixed(1) }}%
                  </span>
                </div>
              </div>
              <div class="hop-agents-count">
                <span class="count-badge">{{ hop.hop_count }}</span>
              </div>
            </div>
            <div class="hop-agents">
              <span v-for="name in hop.agent_names.slice(0, 3)" :key="name" class="agent-tag">{{ name }}</span>
              <span v-if="hop.agent_names.length > 3" class="agent-tag more">+{{ hop.agent_names.length - 3 }}</span>
            </div>
          </div>
        </div>
      </div>

      <!-- Agent Routes -->
      <div class="agent-routes-section">
        <div class="section-header">
          <h6 class="section-title">
            <i class="bi bi-diagram-3 me-1"></i>Agent Routes
            <span class="badge-count">{{ filteredAgents.length }}</span>
          </h6>
          <span v-if="filteredAgents.length !== analysis.total_agents" class="filter-info">
            of {{ analysis.total_agents }} total
          </span>
        </div>

        <div v-if="!filteredAgents.length" class="empty-state">
          <i class="bi bi-search fs-1 text-muted"></i>
          <p class="text-muted">No agents match your filters</p>
          <button class="btn btn-sm btn-outline-secondary" @click="searchQuery = ''; filterType = 'all'">Clear filters</button>
        </div>

        <div v-else class="agent-list">
          <div v-for="agent in paginatedAgents" :key="agent.agent_id" :id="`agent-card-${agent.agent_id}`" class="agent-card" :class="{ 'has-issues': agent.has_ip_change || agent.has_isp_change || agent.routes?.some(r => r.has_route_change) }">
            <div class="agent-header" @click="toggleAgent(agent.agent_id)" :class="{ expanded: expandedAgents.has(agent.agent_id) }">
              <div class="agent-score" :class="agent.has_ip_change || agent.has_isp_change ? 'warning' : 'healthy'">
                <i class="bi" :class="agent.has_ip_change || agent.has_isp_change ? 'bi-exclamation-triangle' : 'bi bi-hdd-network'"></i>
              </div>
              <div class="agent-info">
                <div class="agent-name">{{ agent.agent_name }}</div>
                <div class="agent-meta">
                  <span v-if="agent.public_ip" class="meta-item">
                    <i class="bi bi-globe2"></i> {{ agent.public_ip }}
                  </span>
                  <span v-if="agent.isp" class="meta-item">
                    <i class="bi bi-building"></i> {{ agent.isp }}
                  </span>
                </div>
              </div>
              <div class="agent-badges">
                <span v-if="agent.has_ip_change" class="badge ip-change">
                  <i class="bi bi-globe2"></i>
                </span>
                <span v-if="agent.has_isp_change" class="badge isp-change">
                  <i class="bi bi-building"></i>
                </span>
                <span v-if="agent.routes?.some(r => r.has_route_change)" class="badge route-change">
                  <i class="bi bi-shuffle"></i> {{ agent.routes.filter(r => r.has_route_change).length }}
                </span>
                <span class="route-count">{{ agent.routes?.length || 0 }}</span>
              </div>
              <i :class="['bi', expandedAgents.has(agent.agent_id) ? 'bi-chevron-up' : 'bi-chevron-down', 'expand-icon']"></i>
            </div>

            <div v-if="expandedAgents.has(agent.agent_id)" class="agent-routes" :class="{ compact: compactMode }">
              <div v-if="!agent.routes?.length" class="empty-routes">
                <i class="bi bi-info-circle"></i> No MTR routes configured
              </div>
              <div v-for="route in agent.routes" :key="route.probe_id" class="route-item" :class="{ 'has-issue': route.has_route_change, 'flash-highlight': highlightedRouteKey === `${agent.agent_id}-${route.probe_id}` }">
                <div class="route-header">
                  <div class="route-target">
                    <i class="bi bi-bullseye"></i>
                    <span class="target-name">{{ route.target || 'Unknown target' }}</span>
                  </div>
                  <div class="route-vitals">
                    <span v-if="route.route_stability_pct != null" class="stability-badge" :class="stabilityClass(route.route_stability_pct)">
                      <i class="bi bi-activity"></i> {{ Math.round(route.route_stability_pct) }}%
                    </span>
                    <span v-if="route.avg_end_hop_latency != null" class="latency-badge">
                      {{ route.avg_end_hop_latency.toFixed(1) }}ms
                    </span>
                    <span v-if="route.avg_end_hop_loss != null && route.avg_end_hop_loss > 0" class="loss-badge">
                      {{ route.avg_end_hop_loss.toFixed(2) }}%
                    </span>
                  </div>
                </div>

                <div v-if="route.has_route_change" class="route-change-banner">
                  <div class="route-change-header">
                    <i class="bi bi-shuffle"></i>
                    <span>Route changed</span>
                    <span v-if="route.route_changed_at" class="route-change-duration">
                      for {{ durationLabel(route.route_changed_at) }}
                    </span>
                  </div>
                  <div v-if="route.baseline_route_path && route.latest_hops?.length" class="route-change-diff">
                    <div class="diff-legend">
                      <span class="diff-tag added">+{{ diffRouteHops(route.baseline_route_path, route.latest_hops).filter(d => d.status === 'added').length }}</span>
                      <span class="diff-tag removed">−{{ diffRouteHops(route.baseline_route_path, route.latest_hops).filter(d => d.status === 'removed').length }}</span>
                      <span class="diff-baseline">baseline: {{ route.baseline_hop_count || diffRouteHops(route.baseline_route_path, route.latest_hops).length }} hops</span>
                    </div>
                    <div class="diff-chain">
                      <template v-for="(d, idx) in diffRouteHops(route.baseline_route_path, route.latest_hops)" :key="`${d.ip}-${idx}`">
                        <span v-if="idx > 0" class="diff-arrow">→</span>
                        <code class="diff-hop" :class="d.status">{{ d.ip }}</code>
                      </template>
                    </div>
                  </div>
                  <div v-else-if="route.baseline_hop_count" class="route-change-meta">
                    (was {{ route.baseline_hop_count }} hops)
                  </div>
                </div>

                <!-- Route Hops -->
                <div v-if="route.latest_hops?.length && !compactMode" class="route-hops">
                  <div class="hops-chain">
                    <div class="hop-node source">
                      <i class="bi bi-pc-display"></i>
                      <span class="hop-label">{{ agent.agent_name }}</span>
                    </div>
                    <template v-for="(hop, idx) in getRouteHopViews(route)" :key="`${hop.ip}-${idx}`">
                      <div class="hop-arrow"><i class="bi bi-arrow-right"></i></div>
                      <div class="hop-node"
                           :class="[hop.latency != null || hop.loss != null ? hopHealthClass(hop.latency || 0, hop.loss || 0) : '', { shared: sharedHopAgents[hop.ip], 'agent-hop': hop.isAgent }]"
                           @click="showHopDetail(hop)">
                        <i :class="hop.isAgent ? 'bi bi-hdd-network' : 'bi bi-router'"></i>
                        <span class="hop-label" :title="hop.ip">{{ hop.label }}</span>
                        <i v-if="hop.isRateLimited" class="bi bi-cone-striped rate-limited-icon" title="ICMP rate-limiting detected — apparent loss on this hop may be a measurement artifact, not real packet loss"></i>
                        <span v-if="sharedHopAgents[hop.ip]" class="shared-badge">
                          <i class="bi bi-share"></i>{{ sharedHopAgents[hop.ip].length }}
                        </span>
                        <div v-if="hop.latency != null" class="hop-node-metrics">
                          <span class="hop-metric-value">{{ hop.latency.toFixed(0) }}ms</span>
                          <span v-if="hop.loss != null && hop.loss > 0" class="hop-metric-value loss">{{ hop.loss.toFixed(1) }}%</span>
                        </div>
                      </div>
                    </template>
                    <div class="hop-arrow"><i class="bi bi-arrow-right"></i></div>
                    <div class="hop-node dest">
                      <i class="bi bi-bullseye"></i>
                      <span class="hop-label">{{ route.target || 'Target' }}</span>
                    </div>
                  </div>
                </div>

                <div v-if="!compactMode && route.avg_end_hop_latency != null" class="route-metrics">
                  <div class="metric">
                    <span class="metric-value">{{ route.avg_end_hop_latency.toFixed(1) }}</span>
                    <span class="metric-label">ms latency</span>
                  </div>
                  <div v-if="route.avg_end_hop_loss != null" class="metric">
                    <span class="metric-value">{{ route.avg_end_hop_loss.toFixed(2) }}</span>
                    <span class="metric-label">% loss</span>
                  </div>
                  <div v-if="route.trace_count" class="metric">
                    <span class="metric-value">{{ route.trace_count }}</span>
                    <span class="metric-label">traces</span>
                  </div>
                  <div v-if="route.baseline_hop_count" class="metric">
                    <span class="metric-value">{{ route.baseline_hop_count }}</span>
                    <span class="metric-label">baseline hops</span>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </div>

        <!-- Pagination -->
        <div v-if="totalPages > 1" class="pagination-wrapper">
          <div class="pagination-info">
            Showing {{ (currentPage - 1) * pageSize + 1 }}-{{ Math.min(currentPage * pageSize, filteredAgents.length) }} of {{ filteredAgents.length }}
          </div>
          <div class="pagination-controls">
            <button class="btn btn-sm btn-outline-secondary" :disabled="currentPage === 1" @click="currentPage--">
              <i class="bi bi-chevron-left"></i>
            </button>
            <span class="page-indicator">{{ currentPage }} / {{ totalPages }}</span>
            <button class="btn btn-sm btn-outline-secondary" :disabled="currentPage === totalPages" @click="currentPage++">
              <i class="bi bi-chevron-right"></i>
            </button>
          </div>
        </div>
      </div>

      <!-- Hop detail panel -->
      <div v-if="selectedHop" class="hop-detail-overlay" @click.self="closeHopDetail">
        <div class="hop-detail-panel">
          <div class="panel-header">
            <h5>{{ selectedHop.ip }}</h5>
            <button class="btn btn-sm btn-close" @click="closeHopDetail">
              <i class="bi bi-x"></i>
            </button>
          </div>
          <div class="panel-body">
            <div v-if="selectedHop.label && selectedHop.label !== selectedHop.ip" class="hop-hostname">
              <i class="bi bi-hdd-rack"></i> {{ selectedHop.label }}
            </div>
            <div v-if="selectedHop.isRateLimited" class="rate-limit-notice">
              <i class="bi bi-cone-striped"></i>
              <span>This hop rate-limits ICMP replies. Apparent loss here may be a measurement artifact, not real packet loss.</span>
            </div>
            <div v-if="selectedHop.latency != null || selectedHop.loss != null" class="metrics-grid">
              <div v-if="selectedHop.latency != null" class="metric-card" :class="hopHealthClass(selectedHop.latency, selectedHop.loss || 0)">
                <span class="metric-value">{{ selectedHop.latency.toFixed(1) }}ms</span>
                <span class="metric-label">Latency</span>
              </div>
              <div v-if="selectedHop.loss != null && selectedHop.loss > 0" class="metric-card" :class="hopHealthClass(selectedHop.latency || 0, selectedHop.loss)">
                <span class="metric-value">{{ selectedHop.loss.toFixed(2) }}%</span>
                <span class="metric-label">Loss</span>
              </div>
            </div>
            <p v-else class="text-muted small">No metrics available for this hop.</p>
            <div v-if="selectedHop.isAgent && selectedHop.agentId" class="agent-link-section">
              <router-link :to="`/workspaces/${workspaceId}/agents/${selectedHop.agentId}`" class="btn btn-sm btn-outline-primary">
                <i class="bi bi-hdd-network me-1"></i>View agent
              </router-link>
            </div>
            <div v-if="selectedHop.sharedWith.length" class="shared-section">
              <h6>Shared with {{ selectedHop.sharedWith.length }} agents</h6>
              <div class="agent-list-compact">
                <span v-for="name in selectedHop.sharedWith" :key="name" class="agent-tag">{{ name }}</span>
              </div>
            </div>
          </div>
        </div>
      </div>

      <div class="analysis-footer">
        <span><i class="bi bi-clock"></i> Updated {{ new Date(analysis.generated_at).toLocaleString() }}</span>
        <span>· Auto-refreshes every 60s</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.route-analysis {
  padding: 0;
  position: relative;
  min-height: 200px;
}

/* Header */
.analysis-header {
  margin-bottom: 1rem;
}

.header-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 0.75rem;
}

.header-actions {
  display: flex;
  gap: 0.5rem;
}

.header-actions .btn {
  padding: 0.25rem 0.5rem;
}

.header-actions .btn i {
  font-size: 14px;
}

/* Filter bar */
.filter-bar {
  display: flex;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
  flex-wrap: wrap;
}

.search-input-wrapper {
  position: relative;
  flex: 1;
  min-width: 200px;
}

.search-input-wrapper i {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--bs-secondary-color);
}

.search-input {
  width: 100%;
  padding: 0.4rem 0.75rem 0.4rem 2rem;
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  background: var(--bs-body-bg);
  font-size: 0.85rem;
}

.search-input:focus {
  outline: none;
  border-color: var(--bs-primary);
}

.filter-select, .sort-select {
  padding: 0.4rem 0.75rem;
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  background: var(--bs-body-bg);
  font-size: 0.85rem;
  cursor: pointer;
}

/* Stats bar */
.stats-bar {
  display: flex;
  flex-wrap: wrap;
  gap: 0.5rem;
  padding: 0.75rem;
  background: var(--bs-secondary-bg);
  border-radius: 12px;
  border: 1px solid var(--bs-border-color);
  align-items: center;
}

.stat-pill {
  display: flex;
  align-items: center;
  padding: 0.5rem 0.75rem;
  background: var(--bs-body-bg);
  border-radius: 8px;
  border: 1px solid var(--bs-border-color);
}

.stat-pill.primary i { color: var(--bs-primary); }
.stat-pill.warning i { color: var(--bs-warning); }
.stat-pill.info i { color: var(--bs-info); }
.stat-pill.danger i { color: var(--bs-danger); }

.stat-inner {
  display: flex;
  align-items: center;
  gap: 0.4rem;
}

.stat-value {
  font-weight: 700;
  font-size: 1rem;
  color: var(--bs-body-color);
}

.stat-label {
  font-size: 0.7rem;
  color: var(--bs-secondary-color);
  text-transform: uppercase;
  letter-spacing: 0.5px;
}

.stat-pill.ml-auto {
  margin-left: auto;
}

.timestamp {
  font-size: 0.8rem;
  color: var(--bs-secondary-color);
}

.refresh-countdown {
  color: var(--bs-primary);
  font-weight: 500;
}

/* Section title */
.section-title {
  font-size: 12px;
  font-weight: 600;
  color: var(--bs-secondary-color);
  text-transform: uppercase;
  letter-spacing: 0.5px;
  display: flex;
  align-items: center;
  gap: 6px;
}

.badge-count {
  font-size: 10px;
  font-weight: 700;
  background: var(--bs-primary);
  color: white;
  padding: 2px 6px;
  border-radius: 8px;
}

.section-header {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  margin-bottom: 0.75rem;
}

.filter-info {
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
}

/* Incidents */
.incidents-section {
  margin-bottom: 1.5rem;
  position: relative;
}

.severity-group {
  margin-bottom: 1rem;
}

.severity-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  margin-bottom: 0.5rem;
  padding: 0.25rem 0;
}

.severity-header.critical { color: var(--bs-danger); }
.severity-header.warning { color: var(--bs-warning); }
.severity-header.info { color: var(--bs-info); }

.incident-card {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  margin-bottom: 6px;
  cursor: pointer;
  transition: all 0.15s;
  overflow: hidden;
}

.incident-card:hover {
  box-shadow: 0 2px 8px rgba(0,0,0,0.08);
}

.incident-card.critical { border-left: 3px solid var(--bs-danger); }
.incident-card.warning { border-left: 3px solid var(--bs-warning); }
.incident-card.info { border-left: 3px solid var(--bs-info); }

.incident-card.expanded {
  margin-bottom: 8px;
}

.incident-header {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 10px 12px;
}

.incident-icon {
  font-size: 16px;
  width: 24px;
  text-align: center;
}

.incident-card.critical .incident-icon { color: var(--bs-danger); }
.incident-card.warning .incident-icon { color: var(--bs-warning); }
.incident-card.info .incident-icon { color: var(--bs-info); }

.incident-content { flex: 1; min-width: 0; }

.incident-title {
  font-weight: 600;
  font-size: 13px;
  color: var(--bs-body-color);
}

.incident-meta {
  display: flex;
  gap: 6px;
  margin-top: 4px;
  flex-wrap: wrap;
}

.meta-badge {
  font-size: 10px;
  padding: 2px 6px;
  border-radius: 4px;
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

.meta-badge.target {
  background: rgba(var(--bs-primary-rgb), 0.1);
  color: var(--bs-primary);
}

.meta-badge.time {
  color: var(--bs-secondary-color);
}

.expand-icon {
  color: var(--bs-secondary-color);
  font-size: 12px;
}

.incident-details {
  padding: 0 12px 10px;
  border-top: 1px solid var(--bs-border-color);
}

.evidence-list {
  padding-top: 8px;
}

.evidence-item {
  font-size: 12px;
  color: var(--bs-body-color);
  padding: 3px 0;
  display: flex;
  align-items: flex-start;
  gap: 6px;
}

.evidence-item i {
  color: var(--bs-success);
  margin-top: 2px;
}

/* Shared hops grid */
.shared-hops-section {
  margin-bottom: 1.5rem;
}

.shared-hops-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(220px, 1fr));
  gap: 0.75rem;
}

.hop-card {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  padding: 12px;
  transition: all 0.15s;
}

.hop-card:hover {
  transform: translateY(-1px);
  box-shadow: 0 4px 12px rgba(0,0,0,0.08);
}

.hop-card.healthy { border-left: 3px solid var(--bs-success); }
.hop-card.degraded { border-left: 3px solid var(--bs-warning); }
.hop-card.poor { border-left: 3px solid var(--bs-danger); }

.hop-header {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 8px;
}

.hop-icon {
  font-size: 16px;
  color: var(--bs-secondary-color);
}

.hop-info {
  flex: 1;
}

.hop-ip {
  font-size: 12px;
  font-weight: 600;
  background: var(--bs-secondary-bg);
  padding: 2px 6px;
  border-radius: 4px;
}

.hop-metrics {
  display: flex;
  gap: 4px;
  margin-top: 4px;
}

.metric-badge {
  font-size: 10px;
  font-weight: 600;
  padding: 2px 6px;
  border-radius: 4px;
}

.metric-badge.healthy {
  background: rgba(var(--bs-success-rgb), 0.15);
  color: var(--bs-success);
}

.metric-badge.degraded {
  background: rgba(var(--bs-warning-rgb), 0.15);
  color: var(--bs-warning);
}

.metric-badge.poor {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.metric-badge.loss {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.hop-agents-count {
  text-align: right;
}

.count-badge {
  font-size: 11px;
  font-weight: 600;
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  padding: 2px 8px;
  border-radius: 6px;
}

.hop-agents {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

.agent-tag {
  font-size: 10px;
  padding: 2px 6px;
  border-radius: 4px;
  background: rgba(var(--bs-primary-rgb), 0.1);
  color: var(--bs-primary);
}

.agent-tag.more {
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
}

/* Agent cards */
.agent-routes-section {
  margin-bottom: 1rem;
}

.agent-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.agent-card {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 12px;
  overflow: hidden;
}

.agent-card.has-issues {
  border-left: 3px solid var(--bs-warning);
}

.agent-header {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 12px 14px;
  cursor: pointer;
  transition: background 0.15s;
}

.agent-header:hover {
  background: var(--bs-secondary-bg);
}

.agent-header.expanded {
  background: var(--bs-secondary-bg);
}

.agent-score {
  width: 32px;
  height: 32px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 14px;
}

.agent-score.healthy {
  background: rgba(var(--bs-success-rgb), 0.15);
  color: var(--bs-success);
}

.agent-score.warning {
  background: rgba(var(--bs-warning-rgb), 0.15);
  color: var(--bs-warning);
}

.agent-info {
  flex: 1;
  min-width: 0;
}

.agent-name {
  font-weight: 600;
  font-size: 14px;
  color: var(--bs-body-color);
}

.agent-meta {
  display: flex;
  gap: 10px;
  margin-top: 2px;
  flex-wrap: wrap;
}

.meta-item {
  font-size: 11px;
  color: var(--bs-secondary-color);
  display: flex;
  align-items: center;
  gap: 3px;
}

.agent-badges {
  display: flex;
  align-items: center;
  gap: 6px;
}

.agent-badges .badge {
  font-size: 10px;
  padding: 3px 6px;
  border-radius: 4px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

.badge.ip-change {
  background: rgba(var(--bs-info-rgb), 0.15);
  color: var(--bs-info);
}

.badge.isp-change {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.badge.route-change {
  background: rgba(var(--bs-warning-rgb), 0.15);
  color: var(--bs-warning);
}

.route-count {
  font-size: 11px;
  color: var(--bs-secondary-color);
  background: var(--bs-secondary-bg);
  padding: 2px 8px;
  border-radius: 4px;
}

.expand-icon {
  color: var(--bs-secondary-color);
  font-size: 14px;
}

/* Agent routes */
.agent-routes {
  border-top: 1px solid var(--bs-border-color);
  padding: 12px;
}

.agent-routes.compact {
  padding: 8px 12px;
}

.empty-routes {
  text-align: center;
  padding: 1rem;
  color: var(--bs-secondary-color);
  font-size: 0.85rem;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
}

/* Route item */
.route-item {
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  padding: 12px;
  margin-bottom: 8px;
}

.route-item.has-issue {
  border-left: 3px solid var(--bs-warning);
}

.route-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.5rem;
  margin-bottom: 8px;
  flex-wrap: wrap;
}

.route-target {
  display: flex;
  align-items: center;
  gap: 6px;
}

.route-target i {
  color: var(--bs-primary);
}

.target-name {
  font-weight: 600;
  font-size: 13px;
  color: var(--bs-body-color);
}

.route-vitals {
  display: flex;
  align-items: center;
  gap: 6px;
}

.stability-badge {
  font-size: 10px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 4px;
  display: inline-flex;
  align-items: center;
  gap: 3px;
}

.stability-badge.healthy {
  background: rgba(var(--bs-success-rgb), 0.15);
  color: var(--bs-success);
}

.stability-badge.degraded {
  background: rgba(var(--bs-warning-rgb), 0.15);
  color: var(--bs-warning);
}

.stability-badge.poor {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.latency-badge {
  font-size: 11px;
  font-weight: 600;
  color: var(--bs-body-color);
}

.loss-badge {
  font-size: 10px;
  font-weight: 600;
  padding: 2px 6px;
  border-radius: 4px;
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.route-change-banner {
  font-size: 11px;
  color: var(--bs-warning);
  background: rgba(var(--bs-warning-rgb), 0.1);
  padding: 8px 10px;
  border-radius: 4px;
  margin-bottom: 8px;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.route-change-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-weight: 600;
}

.route-change-duration {
  font-weight: 400;
  color: var(--bs-secondary-color);
  font-size: 10px;
}

.route-change-meta {
  font-weight: 400;
  color: var(--bs-secondary-color);
  font-size: 10px;
}

.route-change-diff {
  display: flex;
  flex-direction: column;
  gap: 4px;
}

.diff-legend {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10px;
  color: var(--bs-secondary-color);
}

.diff-tag {
  font-family: monospace;
  font-weight: 700;
  font-size: 10px;
  padding: 1px 5px;
  border-radius: 3px;
}

.diff-tag.added {
  background: rgba(var(--bs-success-rgb), 0.15);
  color: var(--bs-success);
}

.diff-tag.removed {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.diff-baseline {
  margin-left: auto;
}

.diff-chain {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 3px;
  font-size: 10px;
}

.diff-arrow {
  color: var(--bs-secondary-color);
  opacity: 0.6;
}

.diff-hop {
  font-family: monospace;
  font-size: 10px;
  padding: 1px 5px;
  border-radius: 3px;
  background: var(--bs-secondary-bg);
  color: var(--bs-body-color);
}

.diff-hop.unchanged {
  opacity: 0.55;
}

.diff-hop.added {
  background: rgba(var(--bs-success-rgb), 0.18);
  color: var(--bs-success);
  text-decoration: none;
  font-weight: 600;
}

.diff-hop.removed {
  background: rgba(var(--bs-danger-rgb), 0.18);
  color: var(--bs-danger);
  text-decoration: line-through;
  text-decoration-thickness: 1px;
  font-weight: 600;
}

/* Route change view inside the incidents list (route_change type).
   Renders a side-by-side baseline/current comparison using the
   actual IP paths so the user can see the change at a glance. */
.route-change-view {
  display: flex;
  align-items: stretch;
  gap: 8px;
  padding: 10px 4px 6px;
  flex-wrap: wrap;
}

.route-change-column {
  flex: 1 1 240px;
  min-width: 0;
  background: var(--bs-secondary-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  padding: 8px 10px;
}

.route-change-column.baseline {
  border-left: 3px solid var(--bs-secondary);
}

.route-change-column.current {
  border-left: 3px solid var(--bs-warning);
}

.route-change-column-header {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.5px;
  color: var(--bs-secondary-color);
  margin-bottom: 6px;
}

.route-change-column-header i {
  font-size: 12px;
}

.hop-count-pill {
  margin-left: auto;
  background: var(--bs-body-bg);
  color: var(--bs-secondary-color);
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  padding: 1px 8px;
  font-size: 10px;
  font-weight: 600;
  text-transform: none;
  letter-spacing: 0;
}

.route-change-path {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 3px;
  font-size: 11px;
  line-height: 1.5;
  word-break: break-all;
}

.route-change-hop {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  padding: 1px 5px;
  border-radius: 4px;
  font-size: 10.5px;
  color: var(--bs-body-color);
}

.route-change-hop.unchanged {
  opacity: 0.55;
  border-style: dashed;
}

.route-change-hop.added {
  background: rgba(var(--bs-success-rgb), 0.18);
  color: var(--bs-success);
  border-color: rgba(var(--bs-success-rgb), 0.4);
  font-weight: 600;
}

.route-change-hop.removed {
  background: rgba(var(--bs-danger-rgb), 0.18);
  color: var(--bs-danger);
  border-color: rgba(var(--bs-danger-rgb), 0.4);
  text-decoration: line-through;
  text-decoration-thickness: 1px;
  font-weight: 600;
}

.fingerprint-line {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-top: 6px;
  font-size: 10px;
  color: var(--bs-secondary-color);
}

.fingerprint-line code {
  font-size: 10px;
  color: var(--bs-secondary-color);
  background: transparent;
  padding: 0;
}

.route-change-arrow {
  display: flex;
  align-items: center;
  justify-content: center;
  color: var(--bs-secondary-color);
  font-size: 16px;
  padding: 0 2px;
  align-self: center;
}

.route-change-stats {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 4px;
  padding: 0 4px 6px;
}

.stat-pill {
  font-size: 10.5px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 10px;
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  display: inline-flex;
  align-items: center;
  gap: 4px;
  border: 1px solid var(--bs-border-color);
}

.stat-pill.added {
  background: rgba(var(--bs-success-rgb), 0.15);
  color: var(--bs-success);
  border-color: rgba(var(--bs-success-rgb), 0.35);
}

.stat-pill.removed {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
  border-color: rgba(var(--bs-danger-rgb), 0.35);
}

.stat-pill i {
  font-size: 11px;
}

.meta-badge i {
  font-size: 10px;
}

/* Hop chain */
.route-hops {
  overflow-x: auto;
  padding-bottom: 6px;
  margin-bottom: 8px;
}

.hops-chain {
  display: flex;
  align-items: center;
  min-width: max-content;
}

.hop-node {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 3px;
  padding: 6px 8px;
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 6px;
  min-width: 70px;
  max-width: 120px;
  position: relative;
  cursor: pointer;
  transition: all 0.15s;
}

.hop-node:hover {
  border-color: var(--bs-primary);
  transform: translateY(-2px);
}

.hop-node.source, .hop-node.dest {
  background: rgba(var(--bs-primary-rgb), 0.1);
  border-color: rgba(var(--bs-primary-rgb), 0.3);
}

.hop-node.shared {
  background: rgba(var(--bs-success-rgb), 0.1);
  border-color: rgba(var(--bs-success-rgb), 0.3);
}

.hop-node.healthy { border-color: var(--bs-success); }
.hop-node.degraded { border-color: var(--bs-warning); }
.hop-node.poor { border-color: var(--bs-danger); }

.hop-node i {
  font-size: 14px;
  color: var(--bs-secondary-color);
}

.hop-node.source i, .hop-node.dest i { color: var(--bs-primary); }
.hop-node.shared i { color: var(--bs-success); }

.hop-label {
  font-size: 9px;
  color: var(--bs-body-color);
  text-align: center;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.hop-arrow {
  padding: 0 4px;
  color: var(--bs-secondary-color);
  font-size: 10px;
}

.hop-node-metrics {
  display: flex;
  gap: 3px;
  margin-top: 2px;
}

.hop-metric-value {
  font-size: 8px;
  font-weight: 600;
  padding: 1px 4px;
  border-radius: 3px;
  background: var(--bs-secondary-bg);
}

.hop-metric-value.loss {
  background: rgba(var(--bs-danger-rgb), 0.15);
  color: var(--bs-danger);
}

.shared-badge {
  position: absolute;
  top: -5px;
  right: -5px;
  font-size: 8px;
  font-weight: 600;
  background: var(--bs-success);
  color: white;
  padding: 1px 4px;
  border-radius: 6px;
  display: flex;
  align-items: center;
  gap: 1px;
}

.shared-badge i {
  font-size: 8px;
}

/* Route metrics */
.route-metrics {
  display: flex;
  gap: 1rem;
  padding-top: 8px;
  border-top: 1px solid var(--bs-border-color);
}

.metric {
  display: flex;
  flex-direction: column;
}

.metric-value {
  font-weight: 700;
  font-size: 13px;
  color: var(--bs-body-color);
}

.metric-label {
  font-size: 10px;
  color: var(--bs-secondary-color);
}

/* Pagination */
.pagination-wrapper {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-top: 1rem;
  padding-top: 1rem;
  border-top: 1px solid var(--bs-border-color);
}

.pagination-info {
  font-size: 0.8rem;
  color: var(--bs-secondary-color);
}

.pagination-controls {
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.page-indicator {
  font-size: 0.85rem;
  color: var(--bs-secondary-color);
  min-width: 60px;
  text-align: center;
}

/* Hop detail panel */
.hop-detail-overlay {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  bottom: 0;
  background: rgba(0,0,0,0.5);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
}

.hop-detail-panel {
  background: var(--bs-body-bg);
  border-radius: 12px;
  width: 90%;
  max-width: 400px;
  max-height: 80vh;
  overflow: hidden;
  box-shadow: 0 20px 60px rgba(0,0,0,0.3);
}

.panel-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 12px 16px;
  border-bottom: 1px solid var(--bs-border-color);
}

.panel-header h5 {
  margin: 0;
  font-size: 14px;
  font-family: monospace;
}

.panel-body {
  padding: 16px;
  overflow-y: auto;
}

.metrics-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 8px;
  margin-bottom: 16px;
}

.metric-card {
  padding: 12px;
  border-radius: 8px;
  text-align: center;
  background: var(--bs-secondary-bg);
}

.metric-card.healthy { border-left: 3px solid var(--bs-success); }
.metric-card.degraded { border-left: 3px solid var(--bs-warning); }
.metric-card.poor { border-left: 3px solid var(--bs-danger); }

.metric-card .metric-value {
  font-size: 18px;
  font-weight: 700;
}

.metric-card .metric-label {
  font-size: 10px;
  text-transform: uppercase;
}

.shared-section h6 {
  font-size: 11px;
  text-transform: uppercase;
  color: var(--bs-secondary-color);
  margin-bottom: 8px;
}

.agent-list-compact {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
}

/* Refresh overlay */
.refresh-overlay {
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  z-index: 100;
  padding: 0.5rem;
  display: flex;
  justify-content: center;
  pointer-events: none;
}

.refresh-spinner {
  display: flex;
  align-items: center;
  gap: 8px;
  background: var(--bs-body-bg);
  padding: 6px 14px;
  border-radius: 20px;
  box-shadow: 0 2px 10px rgba(0,0,0,0.15);
  font-size: 0.8rem;
  color: var(--bs-primary);
}

.refresh-spinner .spinner-border {
  width: 16px;
  height: 16px;
  border-width: 2px;
}

/* Footer */
.analysis-footer {
  margin-top: 1rem;
  padding-top: 1rem;
  border-top: 1px solid var(--bs-border-color);
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
  display: flex;
  gap: 0.5rem;
}

/* Empty state */
.empty-state {
  text-align: center;
  padding: 2rem;
  color: var(--bs-secondary-color);
}

.empty-state i {
  margin-bottom: 0.5rem;
}

.empty-state p {
  margin-bottom: 0.75rem;
}

/* Error state */
.error-state {
  text-align: center;
  padding: 3rem;
}

/* Spinning animation */
.spinning {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  from { transform: rotate(0deg); }
  to { transform: rotate(360deg); }
}

/* Dark mode adjustments */
[data-theme="dark"] .hop-node {
  background: var(--bs-tertiary-bg);
}

[data-theme="dark"] .route-item {
  background: var(--bs-tertiary-bg);
}

[data-theme="dark"] .hop-metric-value {
  background: var(--bs-secondary-bg);
}

/* Section subtitle — small explainer under section titles */
.section-subtitle {
  font-size: 0.75rem;
  color: var(--bs-secondary-color);
  margin: 0.25rem 0 0.75rem 0;
  display: flex;
  align-items: center;
  gap: 4px;
}

/* MTR Targets — merged list of common/shared targets across all agents */
.targets-section,
.shared-asns-section {
  margin-bottom: 1.5rem;
}

.targets-header {
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.empty-targets {
  margin-bottom: 0;
}

.common-targets-list {
  display: flex;
  flex-direction: column;
  gap: 4px;
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  overflow: hidden;
  background: var(--bs-body-bg);
}

.target-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto auto;
  gap: 0.75rem;
  align-items: center;
  padding: 8px 12px;
  border-bottom: 1px solid var(--bs-border-color);
  font-size: 0.85rem;
}

.target-row:last-child { border-bottom: none; }

.target-row.multi-agent {
  background: rgba(var(--bs-primary-rgb), 0.04);
}

.target-row.has-issues {
  border-left: 3px solid var(--bs-warning);
}

.target-main {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.target-icon {
  font-size: 14px;
  flex-shrink: 0;
}

.target-name {
  font-size: 12px;
  font-weight: 600;
  background: var(--bs-secondary-bg);
  padding: 2px 8px;
  border-radius: 4px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.target-ip {
  font-size: 11px;
  color: var(--bs-secondary-color);
  font-family: monospace;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.target-meta {
  display: flex;
  align-items: center;
  gap: 6px;
}

.agent-count-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 3px 8px;
  border-radius: 6px;
  background: var(--bs-secondary-bg);
  color: var(--bs-secondary-color);
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}

.agent-count-badge.multi {
  background: rgba(var(--bs-primary-rgb), 0.15);
  color: var(--bs-primary);
}

.agent-count-badge i {
  font-size: 10px;
}

.target-agents {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  grid-column: 1 / -1;
  padding-left: 22px;
}

/* Shared ASNs grid */
.shared-asns-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 0.75rem;
}

.asn-card {
  background: var(--bs-body-bg);
  border: 1px solid var(--bs-border-color);
  border-radius: 10px;
  padding: 12px;
  transition: all 0.15s;
}

.asn-card:hover {
  transform: translateY(-1px);
  box-shadow: 0 4px 12px rgba(0,0,0,0.08);
}

.asn-card.healthy { border-left: 3px solid var(--bs-success); }
.asn-card.degraded { border-left: 3px solid var(--bs-warning); }
.asn-card.poor { border-left: 3px solid var(--bs-danger); }

.asn-header {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-bottom: 8px;
}

.asn-icon {
  font-size: 16px;
  color: var(--bs-secondary-color);
  flex-shrink: 0;
}

.asn-info {
  flex: 1;
  min-width: 0;
}

.asn-number {
  font-size: 13px;
  font-weight: 700;
  color: var(--bs-body-color);
  font-family: monospace;
}

.asn-org {
  font-size: 11px;
  color: var(--bs-secondary-color);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.asn-count {
  text-align: right;
  flex-shrink: 0;
}

.asn-count .count-label {
  font-size: 9px;
  color: var(--bs-secondary-color);
  text-transform: uppercase;
  letter-spacing: 0.5px;
  display: block;
}

.asn-metrics {
  display: flex;
  gap: 4px;
  margin-bottom: 8px;
  flex-wrap: wrap;
}

.asn-agents {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-bottom: 6px;
}

.asn-hops {
  display: flex;
  align-items: flex-start;
  gap: 4px;
  font-size: 10px;
  color: var(--bs-secondary-color);
  border-top: 1px solid var(--bs-border-color);
  padding-top: 6px;
  font-family: monospace;
}

.asn-hops i {
  margin-top: 1px;
  flex-shrink: 0;
}

.hop-ip-text {
  word-break: break-all;
  line-height: 1.3;
}

/* Responsive — on narrow screens stack the common-targets row */
@media (max-width: 640px) {
  .target-row {
    grid-template-columns: 1fr;
    gap: 4px;
  }
  .target-agents {
    padding-left: 0;
  }
}

/* Dark mode adjustments for new sections */
[data-theme="dark"] .common-targets-list {
  background: var(--bs-tertiary-bg);
}

[data-theme="dark"] .target-row.multi-agent {
  background: rgba(var(--bs-primary-rgb), 0.08);
}

[data-theme="dark"] .asn-card {
  background: var(--bs-tertiary-bg);
}

/* Segmented toggle (time range, target scope) */
.seg-toggle {
  display: inline-flex;
  border: 1px solid var(--bs-border-color);
  border-radius: 8px;
  overflow: hidden;
  background: var(--bs-body-bg);
}

.seg-btn {
  border: none;
  background: transparent;
  color: var(--bs-secondary-color);
  font-size: 0.8rem;
  font-weight: 600;
  padding: 0.35rem 0.7rem;
  cursor: pointer;
  transition: all 0.15s;
  white-space: nowrap;
}

.seg-btn + .seg-btn {
  border-left: 1px solid var(--bs-border-color);
}

.seg-btn:hover {
  color: var(--bs-body-color);
  background: var(--bs-secondary-bg);
}

.seg-btn.active {
  background: var(--bs-primary);
  color: #fff;
}

/* Incident cross-linking */
.meta-badge.agent-link {
  cursor: pointer;
  transition: all 0.15s;
}

.meta-badge.agent-link:hover {
  background: rgba(var(--bs-primary-rgb), 0.15);
  color: var(--bs-primary);
}

.incident-actions {
  padding: 8px 4px 4px;
}

/* Route flash-highlight when jumping from an incident */
.route-item.flash-highlight {
  border-color: var(--bs-primary);
  animation: routeFlash 3.5s ease-out;
}

@keyframes routeFlash {
  0% { box-shadow: 0 0 0 3px rgba(var(--bs-primary-rgb), 0.5); }
  100% { box-shadow: 0 0 0 0 rgba(var(--bs-primary-rgb), 0); }
}

/* Rate-limited hop indicators */
.rate-limited-icon {
  font-size: 10px;
  color: var(--bs-warning);
  cursor: help;
}

.rate-limit-notice {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  font-size: 12px;
  color: var(--bs-warning);
  background: rgba(var(--bs-warning-rgb), 0.1);
  border: 1px solid rgba(var(--bs-warning-rgb), 0.35);
  border-radius: 8px;
  padding: 8px 10px;
  margin-bottom: 12px;
}

.rate-limit-notice i {
  margin-top: 1px;
  flex-shrink: 0;
}

/* Hop detail modal extras */
.hop-hostname {
  font-size: 12px;
  color: var(--bs-secondary-color);
  margin-bottom: 12px;
  display: flex;
  align-items: center;
  gap: 6px;
  word-break: break-all;
}

.agent-link-section {
  margin-bottom: 12px;
}
</style>