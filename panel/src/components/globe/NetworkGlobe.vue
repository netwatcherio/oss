<script lang="ts" setup>
import { computed, onMounted, onUnmounted, ref, shallowRef, watch } from 'vue'
import request from '@/services/request'
import { themeService } from '@/services/themeService'
import type { ConnectivityMatrix, ConnectivityMatrixEntry } from '@/types'
import { STATUS_ICON, STATUS_LABEL, severityOf, type LinkStatus } from '@/utils/status'
import HistoryStrip from '@/components/HistoryStrip.vue'
import { usePolling } from '@/composables/usePolling'
import { buildGlobeModel, entryStatus, type GlobeLink, type GlobeModel, type GlobeNode } from './globeModel'
import type { GlobePick, GlobeScene } from './globeScene'

const props = defineProps<{ workspaceId: number }>()

const stageRef = ref<HTMLElement | null>(null)
const canvasHost = ref<HTMLElement | null>(null)
const scene = shallowRef<GlobeScene | null>(null)

const loading = ref(true)
const error = ref<string | null>(null)
const webglError = ref(false)
const matrix = shallowRef<ConnectivityMatrix | null>(null)
const model = computed<GlobeModel | null>(() => (matrix.value ? buildGlobeModel(matrix.value) : null))

const lookback = ref<number>(Number(localStorage.getItem('globe-lookback')) || 15)
watch(lookback, v => localStorage.setItem('globe-lookback', String(v)))
const issuesOnly = ref(false)

const selected = ref<{ kind: 'link'; id: string } | { kind: 'node'; id: number } | null>(null)
const hover = ref<{ pick: GlobePick; x: number; y: number } | null>(null)

let fetchSeq = 0
let unsubscribeTheme: (() => void) | null = null
const labelEls = new Map<number, HTMLElement>()

// ---------- Data ----------
async function fetchData() {
  // Only the newest request may land (lookback can change mid-flight).
  const seq = ++fetchSeq
  try {
    loading.value = true
    error.value = null
    const res = await request.get<ConnectivityMatrix>(
      `/workspaces/${props.workspaceId}/connectivity-matrix?lookback=${lookback.value}`,
    )
    if (seq !== fetchSeq) return
    matrix.value = res.data
  } catch (e) {
    if (seq !== fetchSeq) return
    error.value = e instanceof Error ? e.message : 'Failed to load connectivity data'
  } finally {
    if (seq === fetchSeq) loading.value = false
  }
}

// Refresh every 60s while the tab is visible; the first fetch runs in
// onMounted alongside scene init.
usePolling(fetchData, 60000, { immediate: false })

watch(model, m => {
  if (!m || !scene.value) return
  scene.value.setData(m.nodes, m.links)
  scene.value.setSelected(selectedKey.value)
})

const nodeById = computed(() => new Map((model.value?.nodes ?? []).map(n => [n.id, n])))
const nodeName = (id: number) => nodeById.value.get(id)?.name ?? `Agent ${id}`

const visibleLinks = computed(() =>
  (model.value?.links ?? []).filter(l => !issuesOnly.value || severityOf(l.worst) >= 2),
)
const issueLinks = computed(() => (model.value?.links ?? []).filter(l => severityOf(l.worst) >= 2).length)

const selectedLink = computed<GlobeLink | null>(() =>
  selected.value?.kind === 'link' ? model.value?.links.find(l => l.id === (selected.value as { id: string }).id) ?? null : null,
)
const selectedNode = computed<GlobeNode | null>(() =>
  selected.value?.kind === 'node' ? nodeById.value.get(selected.value.id) ?? null : null,
)
const selectedKey = computed(() =>
  selected.value ? (selected.value.kind === 'link' ? selected.value.id : `n${selected.value.id}`) : null,
)
watch(selectedKey, k => scene.value?.setSelected(k))

// Destinations probed by the selected agent, worst first
const selectedNodeDests = computed<ConnectivityMatrixEntry[]>(() => {
  const n = selectedNode.value
  if (!n || !matrix.value) return []
  return matrix.value.entries
    .filter(e => e.source_agent_id === n.id && e.target_type === 'destination')
    .sort((a, b) => severityOf(entryStatus(b)) - severityOf(entryStatus(a)))
})
const selectedNodeLinks = computed(() =>
  selectedNode.value ? (model.value?.links ?? []).filter(l => l.a === selectedNode.value!.id || l.b === selectedNode.value!.id) : [],
)

function selectLink(link: GlobeLink) {
  selected.value = { kind: 'link', id: link.id }
  scene.value?.focus({ linkId: link.id })
}

function selectNode(id: number) {
  selected.value = { kind: 'node', id }
  scene.value?.focus({ nodeId: id })
}

function clearSelection() {
  selected.value = null
}

function fmtMs(v?: number) {
  return v === undefined ? '—' : `${Math.round(v)}ms`
}
function fmtPct(v?: number) {
  return v === undefined ? '—' : `${v < 10 ? v.toFixed(1) : Math.round(v)}%`
}
function place(n?: GlobeNode | null) {
  if (!n) return ''
  return [n.geo.city, n.geo.country].filter(Boolean).join(', ')
}

const hoverText = computed(() => {
  const h = hover.value
  if (!h) return null
  if (h.pick.kind === 'node') {
    const n = h.pick.node
    return {
      title: n.name,
      sub: place(n) || `${n.geo.lat.toFixed(1)}, ${n.geo.lon.toFixed(1)}`,
      status: (n.online ? n.status : 'unknown') as LinkStatus,
      detail: n.destTotal ? `${n.destIssues}/${n.destTotal} destinations with issues` : 'No destination probes',
    }
  }
  const l = h.pick.link
  return {
    title: `${nodeName(l.a)} ↔ ${nodeName(l.b)}`,
    sub: l.asymmetric ? 'Directions differ' : (l.forward && l.reverse ? 'Both directions measured' : 'One direction measured'),
    status: l.worst,
    detail: `${fmtMs(l.forward?.best_latency ?? l.reverse?.best_latency)} · ${fmtPct(Math.max(l.forward?.worst_loss ?? 0, l.reverse?.worst_loss ?? 0))} loss`,
  }
})

const hoverStyle = computed(() => {
  const h = hover.value
  const stage = stageRef.value
  if (!h || !stage) return {}
  const r = stage.getBoundingClientRect()
  return { left: `${h.x - r.left + 14}px`, top: `${h.y - r.top + 14}px` }
})

// ---------- Scene lifecycle ----------
async function initScene() {
  if (!canvasHost.value) return
  try {
    const [{ GlobeScene }, land] = await Promise.all([
      import('./globeScene'),
      import('world-atlas/land-110m.json'),
    ])
    const s = new GlobeScene(canvasHost.value, {
      onHover: (pick, x, y) => { hover.value = pick ? { pick, x, y } : null },
      onSelect: pick => {
        if (!pick) return clearSelection()
        if (pick.kind === 'link') selected.value = { kind: 'link', id: pick.link.id }
        else selected.value = { kind: 'node', id: pick.node.id }
      },
      onLabels: labels => {
        // Positioned directly on the DOM: this runs every frame and must not trigger Vue renders
        for (const l of labels) {
          const el = labelEls.get(l.id)
          if (!el) continue
          el.style.transform = `translate(${l.x}px, ${l.y}px)`
          el.style.opacity = l.visible ? '1' : '0'
        }
      },
    })
    // JSON modules arrive as { default } under Vite
    const topology = ((land as { default?: unknown }).default ?? land) as Parameters<GlobeScene['setLand']>[0]
    s.setLand(topology)
    scene.value = s
    if (model.value) {
      s.setData(model.value.nodes, model.value.links)
      s.setSelected(selectedKey.value)
    }
  } catch (e) {
    console.error('[NetworkGlobe] WebGL init failed', e)
    webglError.value = true
  }
}

function setLabelRef(id: number, el: unknown) {
  if (el instanceof HTMLElement) labelEls.set(id, el)
  else labelEls.delete(id)
}

onMounted(async () => {
  await Promise.all([fetchData(), initScene()])
  unsubscribeTheme = themeService.onThemeChange(() => requestAnimationFrame(() => scene.value?.applyTheme()))
})

onUnmounted(() => {
  unsubscribeTheme?.()
  scene.value?.dispose()
  scene.value = null
})
</script>

<template>
  <div class="globe-card">
    <div class="globe-header">
      <div class="title-block">
        <h3 class="globe-title"><i class="bi bi-globe2"></i> Network Globe</h3>
        <span v-if="model" class="globe-sub nw-num">
          {{ model.nodes.length }} placed agents · {{ model.links.length }} agent links
          <template v-if="issueLinks"> · <span class="sub-issues">{{ issueLinks }} with issues</span></template>
        </span>
      </div>
      <div class="controls">
        <select v-model="lookback" class="ctl" aria-label="Time range" @change="fetchData">
          <option :value="15">Last 15 min</option>
          <option :value="60">Last hour</option>
          <option :value="360">Last 6 hours</option>
          <option :value="1440">Last 24 hours</option>
        </select>
        <button class="ctl icon" :disabled="loading" title="Refresh" aria-label="Refresh" @click="fetchData">
          <i class="bi bi-arrow-clockwise" :class="{ spin: loading }"></i>
        </button>
      </div>
    </div>

    <div v-if="error" class="state">
      <i class="bi bi-exclamation-triangle state-err"></i>
      <p>{{ error }}</p>
      <button class="ctl" @click="fetchData">Retry</button>
    </div>

    <div v-else class="globe-body">
      <!-- Globe stage -->
      <div ref="stageRef" class="stage">
        <div ref="canvasHost" class="canvas-host"></div>

        <div v-if="webglError" class="stage-overlay">
          <i class="bi bi-gpu-card"></i>
          <p>WebGL isn't available in this browser, so the globe can't render.<br>The link list and the Connectivity Matrix show the same data.</p>
        </div>
        <div v-else-if="model && model.nodes.length === 0 && !loading" class="stage-overlay">
          <i class="bi bi-geo"></i>
          <p>No agent has reported a location yet.<br>Locations come from each agent's NETINFO report (GeoIP of its public IP).</p>
        </div>

        <!-- HTML labels: crisp text, themed, positioned by the scene each frame -->
        <div class="labels" aria-hidden="true">
          <button
            v-for="n in model?.nodes ?? []"
            :key="n.id"
            :ref="el => setLabelRef(n.id, el)"
            class="node-label"
            :class="{ active: selected?.kind === 'node' && selected.id === n.id, offline: !n.online }"
            tabindex="-1"
            @click="selectNode(n.id)"
          >{{ n.name }}</button>
        </div>

        <div v-if="hoverText" class="hover-card" :style="hoverStyle">
          <div class="hc-title">{{ hoverText.title }}</div>
          <div class="hc-sub">{{ hoverText.sub }}</div>
          <div class="hc-row" :class="`fg-${hoverText.status}`">
            <i class="bi" :class="STATUS_ICON[hoverText.status]"></i>
            {{ STATUS_LABEL[hoverText.status] }} · <span class="nw-num">{{ hoverText.detail }}</span>
          </div>
        </div>

        <div class="legend">
          <span><i class="lg-arc"></i> Agent ↔ agent link (each half = that end's measurement)</span>
          <span><i class="lg-ring"></i> Ring = agent's destination health</span>
          <span class="lg-hint">Drag to rotate · scroll to zoom · click to inspect</span>
        </div>
      </div>

      <!-- Side panel: the accessible, sortable view of the same data -->
      <aside class="side">
        <!-- Selected link -->
        <section v-if="selectedLink" class="detail">
          <div class="detail-head">
            <div>
              <div class="detail-title">{{ nodeName(selectedLink.a) }} ↔ {{ nodeName(selectedLink.b) }}</div>
              <div class="detail-sub">
                {{ place(nodeById.get(selectedLink.a)) || '—' }} · {{ place(nodeById.get(selectedLink.b)) || '—' }}
              </div>
            </div>
            <button class="close" aria-label="Close details" @click="clearSelection"><i class="bi bi-x"></i></button>
          </div>
          <p v-if="selectedLink.asymmetric" class="asym-note">
            <i class="bi bi-arrow-left-right"></i> The two directions disagree. That usually means asymmetric routing or a problem on one side only.
          </p>
          <div
            v-for="dir in [
              { e: selectedLink.forward, st: selectedLink.forwardStatus, from: selectedLink.a, to: selectedLink.b },
              { e: selectedLink.reverse, st: selectedLink.reverseStatus, from: selectedLink.b, to: selectedLink.a },
            ]"
            :key="dir.from"
            class="direction"
          >
            <div class="dir-head">
              <span class="dir-name">{{ nodeName(dir.from) }} → {{ nodeName(dir.to) }}</span>
              <span v-if="dir.st" class="pill" :class="`pill-${dir.st}`">
                <i class="bi" :class="STATUS_ICON[dir.st]"></i>{{ STATUS_LABEL[dir.st] }}
              </span>
              <span v-else class="pill pill-unknown">Not measured</span>
            </div>
            <template v-if="dir.e">
              <div class="dir-metrics nw-num">
                <span v-for="p in dir.e.probe_status" :key="p.type" :class="`fg-${p.status}`">
                  {{ p.type }} {{ fmtMs(p.avg_latency) }} · {{ fmtPct(p.packet_loss) }}
                </span>
              </div>
              <HistoryStrip
                v-if="dir.e.history?.length"
                :history="dir.e.history"
                size="large"
                :start="matrix?.history_start"
                :bucket-sec="matrix?.history_bucket_sec"
              />
            </template>
          </div>
        </section>

        <!-- Selected agent -->
        <section v-else-if="selectedNode" class="detail">
          <div class="detail-head">
            <div>
              <div class="detail-title">{{ selectedNode.name }}</div>
              <div class="detail-sub">
                {{ place(selectedNode) || 'Unknown city' }}
                <template v-if="selectedNode.geo.asn_org"> · AS{{ selectedNode.geo.asn }} {{ selectedNode.geo.asn_org }}</template>
              </div>
            </div>
            <button class="close" aria-label="Close details" @click="clearSelection"><i class="bi bi-x"></i></button>
          </div>
          <div class="sub-head">Destinations ({{ selectedNodeDests.length }})</div>
          <ul class="mini-list">
            <li v-for="e in selectedNodeDests" :key="e.target_id">
              <span class="dot" :class="`bg-${entryStatus(e)}`"></span>
              <span class="ml-name">{{ e.target_name }}</span>
              <span class="ml-val nw-num" :class="`fg-${entryStatus(e)}`">{{ fmtMs(e.best_latency) }} · {{ fmtPct(e.worst_loss) }}</span>
            </li>
            <li v-if="!selectedNodeDests.length" class="ml-empty">No destination probes from this agent</li>
          </ul>
          <div class="sub-head">Agent links ({{ selectedNodeLinks.length }})</div>
          <ul class="mini-list">
            <li v-for="l in selectedNodeLinks" :key="l.id" class="clickable" @click="selectLink(l)">
              <span class="dot" :class="`bg-${l.worst}`"></span>
              <span class="ml-name">{{ nodeName(l.a === selectedNode.id ? l.b : l.a) }}</span>
              <span class="ml-val" :class="`fg-${l.worst}`">{{ STATUS_LABEL[l.worst] }}</span>
            </li>
          </ul>
          <router-link :to="`/workspaces/${workspaceId}/agents/${selectedNode.id}`" class="btn btn-sm btn-outline-secondary view-agent">
            View agent <i class="bi bi-arrow-right"></i>
          </router-link>
        </section>

        <!-- Link list -->
        <section class="links">
          <div class="links-head">
            <span>Agent links</span>
            <button class="issues-btn" :class="{ on: issuesOnly }" :aria-pressed="issuesOnly" @click="issuesOnly = !issuesOnly">
              <i class="bi" :class="issuesOnly ? 'bi-funnel-fill' : 'bi-funnel'"></i> Issues only
            </button>
          </div>
          <ul class="link-list">
            <li v-for="l in visibleLinks" :key="l.id">
              <button
                class="link-row"
                :class="{ active: selected?.kind === 'link' && selected.id === l.id }"
                @click="selectLink(l)"
              >
                <span class="pair" :title="'Each half shows one direction'">
                  <span class="half" :class="`bg-${l.forwardStatus ?? 'unknown'}`"></span>
                  <span class="half" :class="`bg-${l.reverseStatus ?? 'unknown'}`"></span>
                </span>
                <span class="lr-name">{{ nodeName(l.a) }} <span class="lr-sep">↔</span> {{ nodeName(l.b) }}</span>
                <span class="lr-val nw-num" :class="`fg-${l.worst}`">{{ fmtMs(l.forward?.best_latency ?? l.reverse?.best_latency) }}</span>
              </button>
            </li>
            <li v-if="model && !visibleLinks.length" class="ml-empty">
              {{ issuesOnly ? 'No agent links with issues.' : 'No agent-to-agent probes between placed agents.' }}
            </li>
          </ul>
        </section>

        <details v-if="model?.unplaced.length" class="unplaced">
          <summary>{{ model.unplaced.length }} agent{{ model.unplaced.length === 1 ? '' : 's' }} without a location</summary>
          <p>These haven't reported a NETINFO location yet, so they aren't on the globe.</p>
          <ul>
            <li v-for="a in model.unplaced" :key="a.id">{{ a.name }}<span v-if="!a.online" class="off"> · offline</span></li>
          </ul>
        </details>
      </aside>
    </div>
  </div>
</template>

<style scoped>
.globe-card {
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius-lg);
  padding: 1.25rem;
  color: var(--nw-text);
}

.globe-header {
  display: flex;
  justify-content: space-between;
  align-items: flex-end;
  gap: 0.75rem 1rem;
  flex-wrap: wrap;
  margin-bottom: 1rem;
}

.title-block { display: flex; flex-direction: column; gap: 0.2rem; }

.globe-title {
  margin: 0;
  font-size: 1.125rem;
  font-weight: 600;
  display: flex;
  align-items: center;
  gap: 0.5rem;
}

.globe-title i { color: var(--nw-accent); }
.globe-sub { font-size: 0.78rem; color: var(--nw-text-muted); }
.sub-issues { color: var(--nw-status-critical-fg); font-weight: 600; }

.controls { display: flex; gap: 0.5rem; }

.ctl {
  height: 34px;
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
  background: var(--nw-surface);
  color: var(--nw-text);
  font-size: 0.82rem;
  padding: 0 0.7rem;
  cursor: pointer;
}

.ctl.icon { width: 34px; padding: 0; }
.ctl:hover:not(:disabled) { background: var(--nw-surface-hover); }
.ctl:focus-visible { outline: none; border-color: var(--nw-accent); box-shadow: 0 0 0 3px var(--nw-accent-soft); }

.spin { display: inline-block; animation: spin 1s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }

.state { text-align: center; padding: 3rem 1rem; color: var(--nw-text-muted); }
.state-err { font-size: 2rem; color: var(--nw-status-critical); display: block; margin-bottom: 0.5rem; }

.globe-body {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 320px;
  gap: 1rem;
  min-height: 560px;
}

/* ---------- Stage ---------- */
.stage {
  position: relative;
  border-radius: var(--nw-radius);
  overflow: hidden;
  background:
    radial-gradient(ellipse at 50% 45%, color-mix(in srgb, var(--nw-globe-glow) 10%, transparent), transparent 65%),
    var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  min-height: 560px;
}

.canvas-host { position: absolute; inset: 0; cursor: grab; }
.canvas-host:active { cursor: grabbing; }

.stage-overlay {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  text-align: center;
  gap: 0.5rem;
  padding: 2rem;
  color: var(--nw-text-muted);
  font-size: 0.85rem;
  pointer-events: none;
}

.stage-overlay i { font-size: 2rem; color: var(--nw-text-subtle); }

.labels { position: absolute; inset: 0; pointer-events: none; }

.node-label {
  position: absolute;
  left: 0;
  top: 0;
  margin: -26px 0 0 8px;
  padding: 1px 6px;
  font-size: 0.68rem;
  font-weight: 600;
  white-space: nowrap;
  color: var(--nw-text);
  background: color-mix(in srgb, var(--nw-surface) 82%, transparent);
  border: 1px solid var(--nw-border);
  border-radius: 4px;
  pointer-events: auto;
  cursor: pointer;
  opacity: 0; /* shown once the scene has positioned it */
  transition: opacity 0.2s;
  will-change: transform;
}

.node-label.offline { color: var(--nw-text-subtle); }
.node-label.active { border-color: var(--nw-accent); color: var(--nw-accent); }

.hover-card {
  position: absolute;
  pointer-events: none;
  min-width: 180px;
  max-width: 260px;
  padding: 0.55rem 0.7rem;
  background: var(--nw-surface);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
  box-shadow: var(--nw-shadow-pop);
  font-size: 0.75rem;
  z-index: 2;
}

.hc-title { font-weight: 600; font-size: 0.8rem; }
.hc-sub { color: var(--nw-text-muted); margin-bottom: 0.3rem; }
.hc-row { display: flex; align-items: center; gap: 0.3rem; font-weight: 600; }

.legend {
  position: absolute;
  left: 0.75rem;
  bottom: 0.65rem;
  display: flex;
  flex-wrap: wrap;
  gap: 0.25rem 0.9rem;
  font-size: 0.68rem;
  color: var(--nw-text-muted);
  pointer-events: none;
}

.legend span { display: inline-flex; align-items: center; gap: 0.35rem; }

.lg-arc {
  width: 22px;
  height: 3px;
  border-radius: 2px;
  background: linear-gradient(90deg, var(--nw-status-healthy) 50%, var(--nw-status-critical) 50%);
}

.lg-ring {
  width: 10px;
  height: 10px;
  border-radius: 50%;
  border: 2px solid var(--nw-status-degraded);
}

.lg-hint { color: var(--nw-text-subtle); }

/* ---------- Side panel ---------- */
.side {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  min-width: 0;
  max-height: 560px;
  overflow-y: auto;
}

.detail {
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
  padding: 0.75rem;
  background: var(--nw-surface-sunken);
}

.detail-head { display: flex; justify-content: space-between; gap: 0.5rem; margin-bottom: 0.5rem; }
.detail-title { font-weight: 600; font-size: 0.88rem; }
.detail-sub { font-size: 0.72rem; color: var(--nw-text-muted); }

.close {
  border: none;
  background: none;
  color: var(--nw-text-muted);
  width: 26px;
  height: 26px;
  border-radius: 6px;
  cursor: pointer;
  flex-shrink: 0;
}

.close:hover { background: var(--nw-surface-hover); color: var(--nw-text); }

.asym-note {
  font-size: 0.72rem;
  margin: 0 0 0.5rem;
  padding: 0.4rem 0.55rem;
  border-radius: 6px;
  background: var(--nw-status-degraded-soft);
  color: var(--nw-status-degraded-fg);
}

.direction {
  padding: 0.55rem 0;
  border-top: 1px solid var(--nw-border);
}

.dir-head { display: flex; justify-content: space-between; align-items: center; gap: 0.5rem; margin-bottom: 0.3rem; }
.dir-name { font-size: 0.76rem; font-weight: 600; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.dir-metrics {
  display: flex;
  flex-direction: column;
  gap: 0.1rem;
  font-size: 0.7rem;
  margin-bottom: 0.4rem;
}

.pill {
  display: inline-flex;
  align-items: center;
  gap: 0.25rem;
  font-size: 0.64rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  padding: 0.1rem 0.4rem;
  border-radius: 4px;
  flex-shrink: 0;
}

.pill-healthy  { background: var(--nw-status-healthy-soft);  color: var(--nw-status-healthy-fg); }
.pill-degraded { background: var(--nw-status-degraded-soft); color: var(--nw-status-degraded-fg); }
.pill-critical { background: var(--nw-status-critical-soft); color: var(--nw-status-critical-fg); }
.pill-blocked  { background: var(--nw-status-blocked-soft);  color: var(--nw-status-blocked-fg); }
.pill-unknown  { background: var(--nw-status-unknown-soft);  color: var(--nw-status-unknown-fg); }

.sub-head {
  font-size: 0.66rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--nw-text-muted);
  margin: 0.6rem 0 0.3rem;
}

.mini-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }

.mini-list li {
  display: flex;
  align-items: center;
  gap: 0.45rem;
  font-size: 0.74rem;
  padding: 0.2rem 0.3rem;
  border-radius: 4px;
}

.mini-list li.clickable { cursor: pointer; }
.mini-list li.clickable:hover { background: var(--nw-surface-hover); }

.ml-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.ml-val { font-size: 0.7rem; font-weight: 600; }
.ml-empty { color: var(--nw-text-subtle); font-size: 0.74rem; padding: 0.4rem 0.3rem; list-style: none; }

.view-agent { margin-top: 0.6rem; width: 100%; }

.dot { width: 8px; height: 8px; border-radius: 50%; flex-shrink: 0; }

.links-head {
  display: flex;
  justify-content: space-between;
  align-items: center;
  font-size: 0.7rem;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: var(--nw-text-muted);
  margin-bottom: 0.35rem;
}

.issues-btn {
  border: 1px solid var(--nw-border);
  background: var(--nw-surface);
  color: var(--nw-text-muted);
  font-size: 0.68rem;
  text-transform: none;
  letter-spacing: 0;
  font-weight: 500;
  border-radius: 999px;
  padding: 0.1rem 0.55rem;
  cursor: pointer;
}

.issues-btn.on { background: var(--nw-accent-soft); color: var(--nw-accent); border-color: var(--nw-accent-ring); }

.link-list { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }

.link-row {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.4rem 0.5rem;
  border: 1px solid transparent;
  border-radius: 6px;
  background: none;
  color: var(--nw-text);
  font-size: 0.76rem;
  text-align: left;
  cursor: pointer;
}

.link-row:hover { background: var(--nw-surface-hover); }
.link-row.active { background: var(--nw-accent-soft); border-color: var(--nw-accent-ring); }
.link-row:focus-visible { outline: 2px solid var(--nw-accent-ring); }

.pair { display: inline-flex; width: 16px; height: 8px; border-radius: 4px; overflow: hidden; flex-shrink: 0; }
.half { flex: 1; }

.lr-name { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.lr-sep { color: var(--nw-text-subtle); }
.lr-val { font-size: 0.7rem; font-weight: 600; }

.unplaced {
  font-size: 0.74rem;
  color: var(--nw-text-muted);
  border-top: 1px solid var(--nw-border);
  padding-top: 0.6rem;
}

.unplaced summary { cursor: pointer; font-weight: 600; }
.unplaced p { margin: 0.4rem 0; }
.unplaced ul { margin: 0; padding-left: 1.1rem; }
.unplaced .off { color: var(--nw-text-subtle); }

/* Status colour helpers */
.bg-healthy  { background: var(--nw-status-healthy); }
.bg-degraded { background: var(--nw-status-degraded); }
.bg-critical { background: var(--nw-status-critical); }
.bg-blocked  { background: var(--nw-status-blocked); }
.bg-unknown  { background: var(--nw-status-unknown); }

.fg-healthy  { color: var(--nw-status-healthy-fg); }
.fg-degraded { color: var(--nw-status-degraded-fg); }
.fg-critical { color: var(--nw-status-critical-fg); }
.fg-blocked  { color: var(--nw-status-blocked-fg); }
.fg-unknown  { color: var(--nw-text-muted); }

@media (max-width: 1100px) {
  .globe-body { grid-template-columns: 1fr; }
  .side { max-height: none; }
  .stage { min-height: 440px; }
}

@media (prefers-reduced-motion: reduce) {
  .spin { animation: none; }
}
</style>
