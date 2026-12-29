<script lang="ts" setup>
import { ref, reactive, onMounted, onUnmounted, computed, watch, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ProbeDataService } from '@/services/apiService'
import type { WorkspaceRouteAnalysis, RouteIncident } from './types'
import PathLane from './routes/PathLane.vue'
import {
  buildLanes, groupLanes, summarise, sharedRows, matchesQuery, isProblem, describeChange,
  incidentIcon, fmtMs, fmtPct, SLOW_MS,
  type Lane, type LaneHop, type LaneGroup,
} from './routes/routeModel'

const props = defineProps<{
  workspaceId: number | string
}>()

const route = useRoute()
const router = useRouter()

const analysis = ref<WorkspaceRouteAnalysis | null>(null)
const loading = ref(true)
const isRefreshing = ref(false)
const error = ref('')
const now = ref(Date.now())
let refreshTimer: ReturnType<typeof setInterval> | null = null
let clockTimer: ReturnType<typeof setInterval> | null = null

// View state, mirrored in the query string so a view can be linked to.
const searchQuery = ref('')
const problemsOnly = ref(false)
const groupBy = ref<'target' | 'agent'>('target')
const scale = ref<'hops' | 'latency'>('hops')
const lookbackOptions = [
  { hours: 1, label: '1h' },
  { hours: 6, label: '6h' },
  { hours: 24, label: '24h' },
  { hours: 168, label: '7d' },
]
const lookbackHours = ref<number>(24)

const openGroups = ref<Set<string>>(new Set())
const fullGroups = ref<Set<string>>(new Set())
const openIncidents = ref<Set<string>>(new Set())
const showAllChanges = ref(false)
const showAllShared = ref(false)
const groupLimit = ref(30)
const flashKey = ref<string | null>(null)
let flashTimeout: ReturnType<typeof setTimeout> | null = null

const LANES_SHOWN = 12
const CHANGES_SHOWN = 5
const SHARED_SHOWN = 6

async function fetchAnalysis() {
  try {
    if (analysis.value) isRefreshing.value = true
    else loading.value = true
    analysis.value = await ProbeDataService.workspaceRouteAnalysis(props.workspaceId, { lookback: lookbackHours.value })
    error.value = ''
  } catch (e: any) {
    error.value = e?.response?.status === 504
      ? 'Route analysis timed out. Try a shorter time range.'
      : e?.message || 'Failed to fetch route analysis'
  } finally {
    loading.value = false
    isRefreshing.value = false
  }
}

function stopTimers() {
  if (refreshTimer) { clearInterval(refreshTimer); refreshTimer = null }
  if (clockTimer) { clearInterval(clockTimer); clockTimer = null }
}
function startTimers() {
  stopTimers()
  refreshTimer = setInterval(fetchAnalysis, 60000)
  clockTimer = setInterval(() => { now.value = Date.now() }, 15000)
}
// The query behind this view is heavy, so it only runs while the tab is visible.
function onVisibilityChange() {
  if (document.hidden) stopTimers()
  else { fetchAnalysis(); startTimers() }
}

// ── Lanes and groups ─────────────────────────────────────────────────────
const lanes = computed<Lane[]>(() => (analysis.value ? buildLanes(analysis.value) : []))
const summary = computed(() => summarise(lanes.value))
const visibleLanes = computed(() =>
  lanes.value.filter(l => matchesQuery(l, searchQuery.value) && (!problemsOnly.value || isProblem(l))))
const groups = computed<LaneGroup[]>(() =>
  groupLanes(visibleLanes.value, groupBy.value, analysis.value?.agents || []))
const shownGroups = computed(() => groups.value.slice(0, groupLimit.value))
const hasNetworks = computed(() => lanes.value.some(l => l.networks.length))

function isOpen(g: LaneGroup) {
  return openGroups.value.has(g.key)
}
function toggleGroup(g: LaneGroup) {
  if (openGroups.value.has(g.key)) openGroups.value.delete(g.key)
  else openGroups.value.add(g.key)
  persistQuery()
}
function lanesFor(g: LaneGroup) {
  return fullGroups.value.has(g.key) ? g.lanes : g.lanes.slice(0, LANES_SHOWN)
}
const allOpen = computed(() => groups.value.length > 0 && groups.value.every(g => openGroups.value.has(g.key)))
function toggleAll() {
  if (allOpen.value) openGroups.value.clear()
  else groups.value.forEach(g => openGroups.value.add(g.key))
  persistQuery()
}

// Where each agent's result sits on the group's latency strip.
function stripScale(g: LaneGroup) {
  const worst = Math.max(0, ...g.lanes.map(l => l.endLatency ?? 0))
  return Math.max(100, Math.ceil(worst / 50) * 50)
}
function stripTicks(g: LaneGroup) {
  const max = stripScale(g)
  return g.lanes
    .filter(l => l.endLatency != null)
    .map(l => ({ key: l.key, x: Math.min(100, (l.endLatency! / max) * 100), tone: l.tone }))
}

// Open the first group on first load so the page shows a path straight away.
let autoOpened = false
watch(groups, list => {
  if (autoOpened || !list.length) return
  autoOpened = true
  if (!openGroups.value.size) openGroups.value.add(list[0].key)
})

// ── Changes ──────────────────────────────────────────────────────────────
const severityRank: Record<string, number> = { critical: 0, warning: 1, info: 2 }
const changes = computed<RouteIncident[]>(() =>
  [...(analysis.value?.incidents || [])].sort((a, b) =>
    (severityRank[a.severity] ?? 3) - (severityRank[b.severity] ?? 3)
    || new Date(b.detected_at || 0).getTime() - new Date(a.detected_at || 0).getTime()))
const shownChanges = computed(() => (showAllChanges.value ? changes.value : changes.value.slice(0, CHANGES_SHOWN)))

function changeTitle(inc: RouteIncident): string {
  if (inc.type === 'route_change') return `${inc.agent_name} to ${inc.target || 'its destination'}`
  return inc.message
}
function changeNote(inc: RouteIncident): string {
  if (inc.type === 'route_change') return describeChange(inc.stability_pct)
  if (inc.type === 'isp_change') return 'The agent is now reaching the internet through a different provider.'
  return 'The agent’s public address changed.'
}
function toggleIncident(id: string) {
  if (openIncidents.value.has(id)) openIncidents.value.delete(id)
  else openIncidents.value.add(id)
}
function pathHops(path: string | undefined): string[] {
  if (!path) return []
  return path.split(/\s*->\s*/).map(p => p.trim()).filter(p => p && p !== '*')
}

// Jump from a change to the lane it is about.
async function goToLane(inc: RouteIncident) {
  const lane = lanes.value.find(l => l.agentId === inc.agent_id && (!inc.probe_id || l.probeId === inc.probe_id))
  if (!lane) return
  if (!visibleLanes.value.includes(lane)) {
    searchQuery.value = ''
    problemsOnly.value = false
    await nextTick()
  }
  const idx = groups.value.findIndex(g => g.lanes.includes(lane))
  if (idx < 0) return
  const group = groups.value[idx]
  if (idx >= groupLimit.value) groupLimit.value = idx + 1
  openGroups.value.add(group.key)
  fullGroups.value.add(group.key)
  persistQuery()
  await nextTick()
  document.getElementById(`route-lane-${lane.key}`)?.scrollIntoView({ behavior: 'smooth', block: 'center' })
  flashKey.value = lane.key
  if (flashTimeout) clearTimeout(flashTimeout)
  flashTimeout = setTimeout(() => { flashKey.value = null }, 3000)
}

// ── Shared infrastructure ────────────────────────────────────────────────
const shared = computed(() => sharedRows(analysis.value?.shared_asns, analysis.value?.shared_hops))
const sharedKind = ref<'network' | 'router'>('network')
const sharedOfKind = computed(() => shared.value.filter(r => r.kind === sharedKind.value))
const shownShared = computed(() => (showAllShared.value ? sharedOfKind.value : sharedOfKind.value.slice(0, SHARED_SHOWN)))
const sharedMax = computed(() => Math.max(1, ...sharedOfKind.value.map(r => r.agentCount)))
watch(shared, rows => {
  if (!rows.some(r => r.kind === 'network') && rows.some(r => r.kind === 'router')) sharedKind.value = 'router'
}, { immediate: true })

// ── Hop popover ──────────────────────────────────────────────────────────
const pop = reactive<{ hop: LaneHop | null; lane: Lane | null; x: number; y: number; pinned: boolean }>(
  { hop: null, lane: null, x: 0, y: 0, pinned: false })
const activeIp = computed(() => (pop.hop && !pop.hop.silent ? pop.hop.ip : null))

function onHop(p: { hop: LaneHop; lane: Lane; el: HTMLElement; pin: boolean }) {
  if (pop.pinned && !p.pin) return
  const r = p.el.getBoundingClientRect()
  const width = 300
  pop.hop = p.hop
  pop.lane = p.lane
  pop.x = Math.max(8, Math.min(window.innerWidth - width - 8, r.left + r.width / 2 - width / 2))
  pop.y = r.bottom + 6
  pop.pinned = p.pin
}
function onHopLeave() {
  if (!pop.pinned) pop.hop = null
}
function closePop() {
  pop.hop = null
  pop.pinned = false
}
function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') closePop()
}

// ── Helpers ──────────────────────────────────────────────────────────────
function timeAgo(date: string | undefined): string {
  if (!date) return ''
  const seconds = Math.floor((now.value - new Date(date).getTime()) / 1000)
  if (seconds < 60) return 'just now'
  if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`
  if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ago`
  return `${Math.floor(seconds / 86400)}d ago`
}

function persistQuery() {
  const query: Record<string, any> = { ...route.query }
  const set = (key: string, val: string | null) => {
    if (val == null || val === '') delete query[key]
    else query[key] = val
  }
  set('q', searchQuery.value)
  set('filter', problemsOnly.value ? 'issues' : null)
  set('lookback', lookbackHours.value === 24 ? null : String(lookbackHours.value))
  set('group', groupBy.value === 'target' ? null : groupBy.value)
  set('scale', scale.value === 'hops' ? null : scale.value)
  // Older links carried these; they no longer mean anything here.
  delete query.sort
  delete query.targets
  delete query.expanded
  router.replace({ query })
}

function restoreFromQuery() {
  const q = route.query
  if (typeof q.q === 'string') searchQuery.value = q.q
  // Any of the older filter values meant "only routes with something to look at".
  if (typeof q.filter === 'string' && q.filter !== 'all') problemsOnly.value = true
  const lb = Number(q.lookback)
  if (lookbackOptions.some(o => o.hours === lb)) lookbackHours.value = lb
  if (q.group === 'agent') groupBy.value = 'agent'
  if (q.scale === 'latency') scale.value = 'latency'
}

watch([searchQuery, problemsOnly, lookbackHours, groupBy, scale], persistQuery)
watch([searchQuery, problemsOnly, groupBy], () => { groupLimit.value = 30 })
watch(groupBy, () => {
  openGroups.value.clear()
  fullGroups.value.clear()
  closePop()
  if (groups.value.length) openGroups.value.add(groups.value[0].key)
})
watch(lookbackHours, () => {
  if (analysis.value) fetchAnalysis()
})

onMounted(() => {
  restoreFromQuery()
  fetchAnalysis()
  startTimers()
  document.addEventListener('visibilitychange', onVisibilityChange)
  document.addEventListener('keydown', onKeydown)
  document.addEventListener('click', closePop)
  window.addEventListener('scroll', closePop, true)
})

onUnmounted(() => {
  stopTimers()
  if (flashTimeout) clearTimeout(flashTimeout)
  document.removeEventListener('visibilitychange', onVisibilityChange)
  document.removeEventListener('keydown', onKeydown)
  document.removeEventListener('click', closePop)
  window.removeEventListener('scroll', closePop, true)
})
</script>

<template>
  <div class="route-analysis">
    <div v-if="loading && !analysis" class="state-block">
      <div class="spinner-border text-primary" role="status"><span class="visually-hidden">Loading…</span></div>
      <p>Comparing routes across agents…</p>
    </div>

    <div v-else-if="error && !analysis" class="state-block">
      <i class="bi bi-exclamation-triangle state-icon" aria-hidden="true"></i>
      <h5>Route analysis is unavailable</h5>
      <p>{{ error }}</p>
      <button class="btn btn-sm btn-outline-primary" @click="fetchAnalysis">
        <i class="bi bi-arrow-clockwise me-1"></i>Try again
      </button>
    </div>

    <div v-else-if="analysis">
      <!-- What the page found, in one sentence -->
      <p class="ra-summary" data-testid="route-summary">{{ summary.sentence }}</p>

      <!-- Controls -->
      <div class="ra-toolbar">
        <label class="ra-search">
          <i class="bi bi-search" aria-hidden="true"></i>
          <input v-model="searchQuery" type="search" placeholder="Find an agent, destination, network or address" aria-label="Find routes" />
        </label>
        <div class="seg" role="group" aria-label="Group routes by">
          <button type="button" :class="{ active: groupBy === 'target' }" :aria-pressed="groupBy === 'target'" @click="groupBy = 'target'">By destination</button>
          <button type="button" :class="{ active: groupBy === 'agent' }" :aria-pressed="groupBy === 'agent'" @click="groupBy = 'agent'">By agent</button>
        </div>
        <div class="seg" role="group" aria-label="Space hops by" title="Space the hops evenly, or by how long each takes to answer">
          <button type="button" :class="{ active: scale === 'hops' }" :aria-pressed="scale === 'hops'" @click="scale = 'hops'">Hops</button>
          <button type="button" :class="{ active: scale === 'latency' }" :aria-pressed="scale === 'latency'" @click="scale = 'latency'">Latency</button>
        </div>
        <label class="ra-check">
          <input v-model="problemsOnly" type="checkbox" /> Only routes worth a look
        </label>
        <div class="seg ra-push" role="group" aria-label="Time range">
          <button v-for="opt in lookbackOptions" :key="opt.hours" type="button"
                  :class="{ active: lookbackHours === opt.hours }" :aria-pressed="lookbackHours === opt.hours"
                  @click="lookbackHours = opt.hours">{{ opt.label }}</button>
        </div>
        <button class="ra-refresh" type="button" :disabled="loading || isRefreshing" @click="fetchAnalysis"
                :title="`Updated ${timeAgo(analysis.generated_at)}. Refreshes every minute.`" aria-label="Refresh now">
          <i class="bi bi-arrow-clockwise" :class="{ spinning: isRefreshing }" aria-hidden="true"></i>
        </button>
      </div>

      <!-- Changes -->
      <section v-if="changes.length" class="ra-section" aria-labelledby="ra-changes-title">
        <h6 id="ra-changes-title" class="ra-heading">What changed <span class="ra-count">{{ changes.length }}</span></h6>
        <ul class="change-list">
          <li v-for="inc in shownChanges" :key="inc.id" class="change" :class="{ open: openIncidents.has(inc.id) }">
            <button type="button" class="change-row" :aria-expanded="openIncidents.has(inc.id)" @click="toggleIncident(inc.id)">
              <i class="bi change-icon" :class="incidentIcon(inc.type)" aria-hidden="true"></i>
              <span class="change-main">
                <span class="change-title">{{ changeTitle(inc) }}</span>
                <span class="change-note">{{ changeNote(inc) }}</span>
              </span>
              <span v-if="inc.type === 'route_change' && inc.jaccard != null" class="change-meta" title="Share of routers the new path has in common with the baseline">{{ Math.round(inc.jaccard * 100) }}% same routers</span>
              <span v-if="inc.detected_at" class="change-meta">{{ timeAgo(inc.detected_at) }}</span>
              <i class="bi change-caret" :class="openIncidents.has(inc.id) ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true"></i>
            </button>
            <div v-if="openIncidents.has(inc.id)" class="change-detail">
              <template v-if="inc.type === 'route_change' && (inc.baseline_path || inc.current_path)">
                <div class="diff-row">
                  <span class="diff-label">Before</span>
                  <span class="diff-path">
                    <code v-for="(ip, i) in pathHops(inc.baseline_path)" :key="`b${i}`" :class="{ removed: inc.removed_hops?.includes(ip) }">{{ ip }}</code>
                  </span>
                </div>
                <div class="diff-row">
                  <span class="diff-label">Now</span>
                  <span class="diff-path">
                    <code v-for="(ip, i) in pathHops(inc.current_path)" :key="`c${i}`" :class="{ added: inc.added_hops?.includes(ip) }">{{ ip }}</code>
                  </span>
                </div>
                <p class="diff-key">
                  <span v-if="inc.removed_hops?.length"><code class="removed">struck out</code> {{ inc.removed_hops.length }} no longer used</span>
                  <span v-if="inc.added_hops?.length"><code class="added">outlined</code> {{ inc.added_hops.length }} new</span>
                  <span v-if="inc.stability_pct != null">{{ Math.round(inc.stability_pct) }}% of {{ inc.trace_count || 'recent' }} traces took the current path</span>
                </p>
              </template>
              <ul v-else-if="inc.evidence?.length" class="evidence">
                <li v-for="(e, i) in inc.evidence" :key="i">{{ e }}</li>
              </ul>
              <button type="button" class="btn btn-sm btn-outline-primary" @click.stop="goToLane(inc)">Show this route</button>
            </div>
          </li>
        </ul>
        <button v-if="changes.length > CHANGES_SHOWN" type="button" class="ra-more" @click="showAllChanges = !showAllChanges">
          {{ showAllChanges ? 'Show fewer' : `Show all ${changes.length}` }}
        </button>
      </section>

      <!-- Paths -->
      <section class="ra-section" aria-labelledby="ra-paths-title">
        <div class="ra-heading-row">
          <h6 id="ra-paths-title" class="ra-heading">
            Paths
            <span class="ra-count">{{ visibleLanes.length }}<template v-if="visibleLanes.length !== lanes.length"> of {{ lanes.length }}</template></span>
          </h6>
          <ul class="ra-legend" aria-label="How to read the paths">
            <li><span class="key key--ok"></span>Hop</li>
            <li><span class="key key--warn"></span>Adds delay or loss</li>
            <li><span class="key key--bad"></span>Adds a lot</li>
            <li><span class="key key--silent"></span>No reply</li>
            <li><span class="key key--ignored"></span>Ignores probes</li>
            <li><span class="key key--final"></span>Destination</li>
            <li class="ra-legend-tip">Point at a hop to see it on every path that uses it</li>
          </ul>
          <button v-if="groups.length > 1" type="button" class="ra-more ra-push" @click="toggleAll">{{ allOpen ? 'Collapse all' : 'Expand all' }}</button>
        </div>

        <div v-if="!groups.length" class="state-block state-block--small">
          <p v-if="lanes.length">No routes match. <button type="button" class="ra-more" @click="searchQuery = ''; problemsOnly = false">Clear the filters</button></p>
          <p v-else>No traceroute results in this period. Add an MTR probe to an agent, or widen the time range.</p>
        </div>

        <div v-for="g in shownGroups" :key="g.key" class="group" :class="{ open: isOpen(g) }">
          <button type="button" class="group-head" :aria-expanded="isOpen(g)" @click="toggleGroup(g)">
            <i class="bi group-caret" :class="isOpen(g) ? 'bi-chevron-down' : 'bi-chevron-right'" aria-hidden="true"></i>
            <span class="group-name">
              <span class="group-title">{{ g.title }}</span>
              <span class="group-sub">{{ g.subtitle }}</span>
            </span>
            <span class="group-flags">
              <span v-if="g.problems" class="flag flag--bad">{{ g.problems }} with loss or delay</span>
              <span v-if="g.noAnswer" class="flag">{{ g.noAnswer }} no answer</span>
              <span v-if="!g.problems && !g.noAnswer" class="flag flag--ok">All arriving</span>
            </span>
            <span v-if="stripTicks(g).length" class="strip" aria-hidden="true"
                  :title="`Each mark is one ${groupBy === 'target' ? 'agent' : 'destination'}, placed by its latency (0 to ${stripScale(g)} ms)`">
              <span class="strip-line"></span>
              <span v-if="stripScale(g) > SLOW_MS" class="strip-limit" :style="{ left: `${(SLOW_MS / stripScale(g)) * 100}%` }"></span>
              <span v-for="t in stripTicks(g)" :key="t.key" class="strip-tick" :class="`strip-tick--${t.tone}`" :style="{ left: `${t.x}%` }"></span>
            </span>
            <span v-else class="strip strip--empty" aria-hidden="true"></span>
            <span class="group-median">
              <template v-if="g.medianLatency != null">{{ fmtMs(g.medianLatency) }} <span class="group-median-label">typical</span></template>
              <template v-else>—</template>
            </span>
          </button>

          <div v-if="isOpen(g)" class="group-body">
            <div class="axis" aria-hidden="true">
              <span></span>
              <span class="axis-track">
                <template v-if="scale === 'hops'">
                  <span class="axis-label" style="left: 0">{{ groupBy === 'target' ? 'Agent' : g.title }}</span>
                  <span class="axis-label axis-label--end">hop {{ g.maxHops }}</span>
                </template>
                <template v-else>
                  <span class="axis-label" style="left: 0">0 ms</span>
                  <span class="axis-label axis-label--end">{{ fmtMs(g.maxLatency) }}</span>
                </template>
              </span>
              <span class="axis-result">To destination</span>
            </div>
            <PathLane v-for="lane in lanesFor(g)" :key="lane.key"
                      :lane="lane" :name-by="groupBy === 'target' ? 'agent' : 'target'"
                      :scale="scale" :max-hops="g.maxHops" :max-latency="g.maxLatency"
                      :active-ip="activeIp" :flash="flashKey === lane.key" :workspace-id="workspaceId"
                      @hop="onHop" @leave="onHopLeave" />
            <button v-if="g.lanes.length > LANES_SHOWN && !fullGroups.has(g.key)" type="button" class="ra-more group-more" @click="fullGroups.add(g.key)">
              Show the other {{ g.lanes.length - LANES_SHOWN }}
            </button>
          </div>
        </div>

        <button v-if="groups.length > groupLimit" type="button" class="ra-more" @click="groupLimit += 30">
          Show {{ Math.min(30, groups.length - groupLimit) }} more of {{ groups.length }}
        </button>
        <p v-if="!hasNetworks && lanes.length" class="ra-hint">Network names appear on each path once the controller has a GeoIP database with ASN data.</p>
      </section>

      <!-- Shared infrastructure -->
      <section v-if="shared.length" class="ra-section" aria-labelledby="ra-shared-title">
        <div class="ra-heading-row">
          <h6 id="ra-shared-title" class="ra-heading">Shared along the way</h6>
          <div class="seg seg--small" role="group" aria-label="Show shared">
            <button type="button" :class="{ active: sharedKind === 'network' }" :disabled="!shared.some(r => r.kind === 'network')" @click="sharedKind = 'network'; showAllShared = false">Networks</button>
            <button type="button" :class="{ active: sharedKind === 'router' }" :disabled="!shared.some(r => r.kind === 'router')" @click="sharedKind = 'router'; showAllShared = false">Routers</button>
          </div>
        </div>
        <p class="ra-lede">{{ sharedKind === 'network' ? 'Networks' : 'Routers' }} that several agents pass through. A fault in one of these shows up on every agent listed against it.</p>
        <table class="shared-table">
          <thead>
            <tr>
              <th scope="col">{{ sharedKind === 'network' ? 'Network' : 'Router' }}</th>
              <th scope="col">Agents passing through</th>
              <th scope="col" class="num">Latency</th>
              <th scope="col" class="num">Loss seen</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in shownShared" :key="row.key">
              <th scope="row">
                <span class="shared-name">{{ row.name }}</span>
                <span v-if="row.detail" class="shared-detail">{{ row.detail }}</span>
              </th>
              <td>
                <span class="share-bar" :title="row.agentNames.join(', ')">
                  <span class="share-fill" :style="{ width: `${(row.agentCount / sharedMax) * 100}%` }"></span>
                </span>
                <span class="share-count">{{ row.agentCount }}</span>
              </td>
              <td class="num">{{ fmtMs(row.latency) }}</td>
              <td class="num" :class="{ 'res--warn': (row.loss ?? 0) > 0 }">{{ fmtPct(row.loss ?? 0) }}</td>
            </tr>
          </tbody>
        </table>
        <p class="ra-hint">Loss at a router along the way often means it is ignoring probes. Only loss that reaches the destination affects traffic.</p>
        <button v-if="sharedOfKind.length > SHARED_SHOWN" type="button" class="ra-more" @click="showAllShared = !showAllShared">
          {{ showAllShared ? 'Show fewer' : `Show all ${sharedOfKind.length}` }}
        </button>
      </section>

      <!-- Hop detail, on hover or click -->
      <div v-if="pop.hop" class="hop-pop" :class="{ pinned: pop.pinned }" :style="{ left: `${pop.x}px`, top: `${pop.y}px` }" role="status" @click.stop>
        <template v-if="pop.hop.silent">
          <div class="pop-title">Hop {{ pop.hop.n }} did not reply</div>
          <p class="pop-text">This router does not answer traceroute. Traffic still passes through it if later hops reply.</p>
        </template>
        <template v-else>
          <div class="pop-title">
            Hop {{ pop.hop.n }}<template v-if="pop.hop.final"> · destination</template>
          </div>
          <div class="pop-host">{{ pop.hop.label }}</div>
          <div v-if="pop.hop.label !== pop.hop.ip" class="pop-sub">{{ pop.hop.ip }}</div>
          <div v-if="pop.hop.network" class="pop-sub">{{ pop.hop.network }}<template v-if="pop.hop.asn"> · AS{{ pop.hop.asn }}</template></div>
          <dl class="pop-metrics">
            <div>
              <dt>Latency</dt>
              <dd>{{ fmtMs(pop.hop.latency) }}<span v-if="pop.hop.added != null && pop.hop.added >= 1" class="pop-added"> +{{ Math.round(pop.hop.added) }} here</span></dd>
            </div>
            <div>
              <dt>Loss</dt>
              <dd>{{ fmtPct(pop.hop.loss ?? 0) }}</dd>
            </div>
          </dl>
          <p v-if="pop.hop.loss && !pop.hop.lossCarried" class="pop-text">Later hops do not show this loss, so the router is ignoring some probes rather than dropping traffic.</p>
          <p v-if="pop.hop.sharedWith.length" class="pop-text">
            Also on the route of {{ pop.hop.sharedWith.slice(0, 5).join(', ') }}<template v-if="pop.hop.sharedWith.length > 5"> and {{ pop.hop.sharedWith.length - 5 }} more</template>.
          </p>
          <router-link v-if="pop.hop.isAgent && pop.hop.agentId" :to="`/workspaces/${workspaceId}/agents/${pop.hop.agentId}`" class="pop-link">Open this agent</router-link>
        </template>
      </div>

      <p class="ra-footer">Updated {{ timeAgo(analysis.generated_at) }}. Each path is the latest trace in the last {{ lookbackOptions.find(o => o.hours === lookbackHours)?.label }}.</p>
    </div>
  </div>
</template>

<style scoped>
.route-analysis { color: var(--nw-text); }

.state-block { text-align: center; padding: 48px 16px; color: var(--nw-text-muted); }
.state-block p { margin: 12px 0; }
.state-block h5 { color: var(--nw-text); margin: 8px 0 4px; }
.state-block--small { padding: 24px 16px; }
.state-icon { font-size: 32px; color: var(--nw-status-degraded); }

.ra-summary { font-size: 15px; line-height: 1.5; margin: 0 0 14px; max-width: 80ch; color: var(--nw-text); }

/* Controls */
.ra-toolbar { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; margin-bottom: 20px; }
.ra-search {
  flex: 1 1 260px; max-width: 420px; display: flex; align-items: center; gap: 8px; margin: 0;
  padding: 0 10px; height: 34px; border: 1px solid var(--nw-border); border-radius: 6px;
  background: var(--nw-surface); color: var(--nw-text-muted);
}
.ra-search:focus-within { border-color: var(--nw-accent); box-shadow: 0 0 0 3px var(--nw-accent-soft); }
.ra-search input { flex: 1; min-width: 0; border: 0; outline: 0; background: none; color: var(--nw-text); font-size: 13px; }
.ra-search input::placeholder { color: var(--nw-text-muted); }
.ra-check { display: flex; align-items: center; gap: 6px; margin: 0; font-size: 13px; color: var(--nw-text); cursor: pointer; }
.ra-check input { accent-color: var(--nw-accent); }
.ra-push { margin-left: auto; }

.seg { display: inline-flex; border: 1px solid var(--nw-border); border-radius: 6px; overflow: hidden; background: var(--nw-surface); }
.seg button {
  border: 0; background: none; color: var(--nw-text-muted); font-size: 13px; padding: 0 12px; height: 32px; cursor: pointer;
}
.seg button + button { border-left: 1px solid var(--nw-border); }
.seg button:hover:not(:disabled) { color: var(--nw-text); background: var(--nw-surface-sunken); }
.seg button.active { background: var(--nw-accent); color: #fff; font-weight: 600; }
.seg button:disabled { opacity: 0.45; cursor: default; }
.seg button:focus-visible, .ra-refresh:focus-visible, .ra-more:focus-visible, .group-head:focus-visible, .change-row:focus-visible {
  outline: 2px solid var(--nw-accent); outline-offset: -2px;
}
.seg--small button { height: 26px; font-size: 12px; padding: 0 10px; }

.ra-refresh {
  width: 34px; height: 34px; border: 1px solid var(--nw-border); border-radius: 6px;
  background: var(--nw-surface); color: var(--nw-text-muted); cursor: pointer;
}
.ra-refresh:hover:not(:disabled) { color: var(--nw-text); }
.spinning { display: inline-block; animation: ra-spin 0.9s linear infinite; }
@keyframes ra-spin { to { transform: rotate(360deg); } }

/* Sections */
.ra-section { margin-bottom: 28px; }
.ra-heading-row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 16px; margin-bottom: 8px; }
.ra-heading { font-size: 14px; font-weight: 600; margin: 0 0 8px; color: var(--nw-text); }
.ra-heading-row .ra-heading { margin: 0; }
.ra-count { font-weight: 500; color: var(--nw-text-muted); margin-left: 4px; font-variant-numeric: tabular-nums; }
.ra-lede, .ra-hint { font-size: 12px; color: var(--nw-text-muted); margin: 0 0 8px; max-width: 80ch; }
.ra-hint { margin-top: 8px; }
.ra-more {
  border: 0; background: none; padding: 4px 0; font-size: 12px; font-weight: 600; color: var(--nw-accent); cursor: pointer;
}
.ra-more:hover { text-decoration: underline; }
.ra-footer { font-size: 12px; color: var(--nw-text-muted); margin: 0; }

.ra-legend { display: flex; flex-wrap: wrap; gap: 4px 14px; list-style: none; margin: 0; padding: 0; font-size: 11px; color: var(--nw-text-muted); }
.ra-legend li { display: flex; align-items: center; gap: 5px; }
.key { width: 8px; height: 8px; border-radius: 50%; display: inline-block; background: var(--nw-status-healthy); }
.key--warn { background: var(--nw-status-degraded); }
.key--bad { background: var(--nw-status-critical); }
.key--silent { background: none; border: 1.5px solid var(--nw-text-subtle); }
.key--ignored { background: none; border: 2px solid var(--nw-status-degraded); }
.key--final { border-radius: 2px; transform: rotate(45deg); }
.ra-legend-tip { opacity: 0.85; }

/* Changes */
.change-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.change + .change { border-top: 1px solid var(--nw-border); }
.change-row {
  width: 100%; display: flex; align-items: center; gap: 12px; padding: 8px 12px;
  border: 0; background: none; color: inherit; text-align: left; cursor: pointer;
}
.change-row:hover { background: var(--nw-surface-sunken); }
.change-icon { color: var(--nw-status-degraded-fg); font-size: 14px; }
.change-main { flex: 1; min-width: 0; display: flex; flex-direction: column; }
.change-title { font-size: 13px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.change-note { font-size: 12px; color: var(--nw-text-muted); }
.change-meta { font-size: 12px; color: var(--nw-text-muted); white-space: nowrap; font-variant-numeric: tabular-nums; }
.change-caret { font-size: 11px; color: var(--nw-text-muted); }
.change-detail { padding: 4px 12px 12px 38px; }
.diff-row { display: flex; gap: 10px; align-items: baseline; margin-bottom: 6px; }
.diff-label { flex: 0 0 46px; font-size: 12px; color: var(--nw-text-muted); }
.diff-path { display: flex; flex-wrap: wrap; gap: 4px; }
.diff-path code, .diff-key code {
  font-size: 11px; padding: 1px 5px; border-radius: 4px; color: var(--nw-text);
  background: var(--nw-surface-sunken); border: 1px solid transparent;
}
code.removed { text-decoration: line-through; color: var(--nw-text-muted); }
code.added { border-color: var(--nw-accent); }
.diff-key { display: flex; flex-wrap: wrap; gap: 4px 16px; font-size: 12px; color: var(--nw-text-muted); margin: 8px 0 10px; }
.evidence { font-size: 12px; color: var(--nw-text-muted); padding-left: 18px; margin: 0 0 10px; }

/* Groups */
.group { border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); margin-bottom: 8px; }
.group-head {
  width: 100%; display: grid; align-items: center; column-gap: 14px;
  grid-template-columns: 14px minmax(140px, 1.2fr) minmax(0, 1fr) minmax(120px, 220px) 110px;
  padding: 10px 12px; border: 0; background: none; color: inherit; text-align: left; cursor: pointer; border-radius: 8px;
}
.group-head:hover { background: var(--nw-surface-sunken); }
.group.open .group-head { border-radius: 8px 8px 0 0; border-bottom: 1px solid var(--nw-border); }
.group-caret { font-size: 11px; color: var(--nw-text-muted); }
.group-name { min-width: 0; display: flex; flex-direction: column; }
.group-title { font-size: 14px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.group-sub { font-size: 12px; color: var(--nw-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.group-flags { display: flex; flex-wrap: wrap; gap: 4px 12px; font-size: 12px; color: var(--nw-text-muted); }
.flag--bad { color: var(--nw-status-critical-fg); font-weight: 600; }
.flag--ok { color: var(--nw-status-healthy-fg); }
.group-median { font-size: 13px; font-weight: 600; text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
.group-median-label { font-size: 11px; font-weight: 400; color: var(--nw-text-muted); }

.strip { position: relative; height: 18px; }
.strip-line { position: absolute; left: 0; right: 0; top: 50%; height: 1px; background: var(--nw-border-strong); }
.strip-limit { position: absolute; top: 2px; bottom: 2px; width: 1px; background: var(--nw-status-critical); opacity: 0.5; }
.strip-tick {
  position: absolute; top: 3px; bottom: 3px; width: 3px; margin-left: -1.5px; border-radius: 1.5px;
  background: var(--nw-status-healthy); opacity: 0.8;
}
.strip-tick--warn { background: var(--nw-status-degraded); }
.strip-tick--bad { background: var(--nw-status-critical); }
.strip-tick--muted { background: var(--nw-text-subtle); }

.axis {
  display: grid; grid-template-columns: minmax(140px, 220px) minmax(0, 1fr) minmax(150px, auto);
  column-gap: 16px; padding: 6px 12px 0; font-size: 11px; color: var(--nw-text-muted);
}
.axis-track { position: relative; height: 14px; }
.axis-label { position: absolute; top: 0; white-space: nowrap; }
.axis-label--end { right: 6%; }
.axis-result { text-align: right; }
.group-more { display: block; padding: 8px 12px; border-top: 1px solid var(--nw-border); width: 100%; text-align: left; }

/* Shared */
.shared-table { width: 100%; border-collapse: collapse; font-size: 13px; border: 1px solid var(--nw-border); border-radius: 8px; overflow: hidden; background: var(--nw-surface); }
.shared-table th, .shared-table td { padding: 7px 12px; text-align: left; border-top: 1px solid var(--nw-border); vertical-align: middle; }
.shared-table thead th { border-top: 0; font-size: 11px; font-weight: 600; color: var(--nw-text-muted); background: var(--nw-surface-sunken); }
.shared-table tbody th { font-weight: 400; }
.shared-table .num { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
.shared-name { font-weight: 600; }
.shared-detail { margin-left: 8px; font-size: 11px; color: var(--nw-text-muted); }
.share-bar { display: inline-block; vertical-align: middle; width: min(240px, 60%); height: 6px; border-radius: 3px; background: var(--nw-border); overflow: hidden; }
.share-fill { display: block; height: 100%; background: var(--nw-accent); border-radius: 3px; }
.share-count { margin-left: 8px; font-variant-numeric: tabular-nums; font-weight: 600; }
.res--warn { color: var(--nw-status-degraded-fg); font-weight: 600; }

/* Hop popover */
.hop-pop {
  position: fixed; z-index: 1050; width: 300px; padding: 10px 12px;
  background: var(--nw-surface); border: 1px solid var(--nw-border-strong); border-radius: 8px;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.28); font-size: 12px; pointer-events: none;
}
.hop-pop.pinned { pointer-events: auto; }
.pop-title { font-size: 11px; font-weight: 600; color: var(--nw-text-muted); margin-bottom: 2px; }
.pop-host { font-size: 13px; font-weight: 600; overflow-wrap: anywhere; }
.pop-sub { color: var(--nw-text-muted); overflow-wrap: anywhere; }
.pop-metrics { display: flex; gap: 20px; margin: 8px 0 0; }
.pop-metrics dt { font-size: 11px; font-weight: 400; color: var(--nw-text-muted); }
.pop-metrics dd { margin: 0; font-size: 14px; font-weight: 600; font-variant-numeric: tabular-nums; }
.pop-added { font-size: 11px; font-weight: 500; color: var(--nw-text-muted); }
.pop-text { margin: 8px 0 0; line-height: 1.4; color: var(--nw-text-muted); }
.pop-link { display: inline-block; margin-top: 8px; font-weight: 600; color: var(--nw-accent); }

@media (max-width: 900px) {
  .group-head { grid-template-columns: 14px minmax(0, 1fr) auto; row-gap: 4px; }
  .group-flags { grid-column: 2 / -1; grid-row: 2; }
  .strip { display: none; }
  .axis { display: none; }
  .ra-push { margin-left: 0; }
  .ra-legend { display: none; }
  .change-meta[title] { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .spinning { animation: none; }
}
</style>
