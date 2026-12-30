<script lang="ts" setup>
import { computed, nextTick, ref } from 'vue'
import { usePolling } from '@/composables/usePolling'
import { ProbeDataService } from '@/services/apiService'
import type { AgentMeshLink, WorkspaceHealthMesh } from './types'
import HealthChordDiagram from './HealthChordDiagram.vue'
import {
  agentRows, buildPairs, countMesh, faultIsElsewhere, faultNote, faultSentence, filterPairs, fmtLoss, fmtMs,
  foldFaultPairs, linkBasis, linkFigures, linkKey, pairKeyOf, probeLabel, toneOf, type MeshPair, type PairFilter,
} from './meshModel'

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
const mode = ref<PairFilter>('all')
const query = ref('')
const agentFilter = ref<number | null>(null)
const openPair = ref<string | null>(null)
const hoverLink = ref<string | null>(null)
const showAllAgents = ref(false)
const showAllPairs = ref(false)
let fetchSeq = 0

const AGENTS_SHOWN = 12
const PAIRS_SHOWN = 15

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

const health = computed(() => mesh.value?.overall_health)
const scored = computed(() => !!health.value?.grade && health.value.grade !== 'unknown')
const pairs = computed(() => buildPairs(mesh.value?.links ?? []))
const counts = computed(() => countMesh(mesh.value, pairs.value))
const rows = computed(() => agentRows(mesh.value))
const shownRows = computed(() => (showAllAgents.value ? rows.value : rows.value.slice(0, AGENTS_SHOWN)))
const faults = computed(() => mesh.value?.faults ?? [])
const isOffline = (id: number) => mesh.value?.nodes.find(n => n.agent_id === id)?.is_online === false

const filtered = computed(() => filterPairs(pairs.value, { mode: mode.value, agentId: agentFilter.value, q: query.value }))
const narrowed = computed(() => mode.value !== 'all' || agentFilter.value != null || query.value.trim() !== '')
// With no agent picked, a faulty agent's pairs are one row: they all say the same thing.
const pairRows = computed(() => (agentFilter.value == null && !query.value.trim()
  ? foldFaultPairs(filtered.value)
  : filtered.value.map(p => ({ kind: 'pair' as const, key: p.key, pair: p }))))
const shownPairs = computed(() => (showAllPairs.value || narrowed.value ? pairRows.value : pairRows.value.slice(0, PAIRS_SHOWN)))
const filterAgentName = computed(() => rows.value.find(r => r.node.agent_id === agentFilter.value)?.node.agent_name ?? '')
const lookbackLabel = computed(() => lookbackOptions.find(o => o.value === lookback.value)?.label ?? '')

const modes = computed(() => [
  { id: 'all' as const, label: 'All', count: counts.value.pairs },
  { id: 'attention' as const, label: 'Needs attention', count: counts.value.troubled },
  { id: 'differ' as const, label: 'Directions differ', count: counts.value.differ },
])

function gradeWord(grade: string | undefined) {
  if (!grade || grade === 'unknown') return 'No score yet'
  return grade.charAt(0).toUpperCase() + grade.slice(1)
}

function toggleAgent(id: number) {
  agentFilter.value = agentFilter.value === id ? null : id
}

function togglePair(key: string) {
  openPair.value = openPair.value === key ? null : key
}

async function openLink(l: AgentMeshLink) {
  mode.value = 'all'
  query.value = ''
  agentFilter.value = null
  showAllPairs.value = true
  openPair.value = pairKeyOf(l)
  await nextTick()
  document.getElementById(`mesh-pair-${pairKeyOf(l)}`)?.scrollIntoView({ block: 'center', behavior: 'smooth' })
}

function cellTitle(l: AgentMeshLink, agentId: number) {
  let s = `${l.source_agent_name} to ${l.target_agent_name}: ${Math.round(l.health.overall_health)} out of 100, ${l.health.grade}. ${linkFigures(l)}.`
  if (faultIsElsewhere(l, agentId)) s += ' Not counted against this agent: the other end is at fault.'
  return s
}

function directions(p: MeshPair) {
  return [
    { from: p.a.name, to: p.b.name, arrow: 'bi-arrow-right', link: p.ab },
    { from: p.b.name, to: p.a.name, arrow: 'bi-arrow-left', link: p.ba },
  ]
}

// Refresh every 60s while the tab is visible
usePolling(fetchMesh, 60000)
</script>

<template>
  <div class="mesh-view">
    <div v-if="loading && !mesh" class="state-block">
      <div class="spinner-border text-primary" role="status"><span class="visually-hidden">Loading…</span></div>
      <p>Working out how the agents reach each other…</p>
    </div>

    <div v-else-if="error && !mesh" class="state-block">
      <i class="bi bi-exclamation-triangle state-icon" aria-hidden="true"></i>
      <h5>The health mesh is unavailable</h5>
      <p>{{ error }}</p>
      <button class="btn btn-sm btn-outline-primary" @click="fetchMesh">Try again</button>
    </div>

    <div v-else-if="mesh && health">
      <!-- The score for the mesh and the reason for it -->
      <section class="verdict" :class="`verdict--${scored ? health.grade : 'unknown'}`" aria-label="Mesh health">
        <div v-if="counts.paths" class="verdict-score" data-testid="mesh-score">
          <span class="score-num">{{ scored ? Math.round(health.overall_health) : '—' }}</span>
          <span class="score-side">
            <span class="score-grade">{{ gradeWord(health.grade) }}</span>
            <span class="score-of">out of 100</span>
          </span>
        </div>
        <div class="verdict-text">
          <p class="verdict-summary">{{ counts.paths ? (health.summary || `${counts.paths} paths between ${counts.agents} agents.`) : `No paths between agents in the last ${lookbackLabel}.` }}</p>
          <p v-if="counts.paths" class="verdict-meta">
            {{ counts.paths }} {{ counts.paths === 1 ? 'path' : 'paths' }} between {{ counts.agents }} agents over the last {{ lookbackLabel }}.
            This score covers the paths between agents only; the health summary also counts outside destinations.
            Each path is scored the same way in both. Each agent is the average of its paths, limited by its worst, and a path that fails because of one end counts against that end only.
          </p>
        </div>
        <div class="lookback" role="group" aria-label="Time range">
          <button v-for="opt in lookbackOptions" :key="opt.value" type="button" class="seg-btn" :class="{ active: lookback === opt.value }"
                  :aria-pressed="lookback === opt.value" @click="setLookback(opt.value)">{{ opt.label }}</button>
        </div>
      </section>

      <div v-if="!counts.paths" class="state-block">
        <i class="bi bi-diagram-2 state-icon state-icon--quiet" aria-hidden="true"></i>
        <h5>No agent tests another agent yet</h5>
        <p>The mesh is built from traffic tests, pings and traceroutes that target another agent in this workspace. Add one to an agent, or pick a longer time range.</p>
      </div>

      <template v-else>
        <!-- Agents whose own paths are failing while their peers' work -->
        <section v-if="faults.length" class="mv-section" aria-labelledby="faults-title">
          <h6 id="faults-title" class="mv-heading">Where the fault is</h6>
          <ul class="fault-list">
            <li v-for="f in faults" :key="f.agent_id">
              <button type="button" class="fault-row" :aria-pressed="agentFilter === f.agent_id" @click="toggleAgent(f.agent_id)">
                <span class="sev sev--critical"></span>
                <span class="fault-main">
                  <span class="fault-title">{{ f.agent_name }}</span>
                  <span class="fault-why">{{ faultSentence(f, isOffline(f.agent_id)) }} These paths count against {{ f.agent_name }} alone.</span>
                </span>
                <span class="fault-share">
                  <span class="share-bar"><span class="share-fill" :style="{ width: `${(f.failing / f.total) * 100}%` }"></span></span>
                  {{ f.failing }} of {{ f.total }}
                </span>
              </button>
            </li>
          </ul>
        </section>

        <div class="mesh-top">
        <!-- The ring: every path between agents, coloured by how it is doing -->
        <section class="mv-section ring" aria-labelledby="mesh-ring-title">
          <h6 id="mesh-ring-title" class="mv-heading">The mesh</h6>
          <HealthChordDiagram :mesh="mesh" :selected-agent="agentFilter" :active-pair="hoverLink ?? openPair" :attention-only="mode === 'attention'"
                              @select-agent="toggleAgent" @select-link="openLink" @hover-pair="hoverLink = $event" />
          <p class="ring-hint">Each band is a path, pointing at the agent it tests. Point at an agent to see only its paths; click one to keep it.</p>
        </section>

        <!-- One row per agent: what it tests and what tests it -->
        <section class="mv-section" aria-labelledby="mesh-agents-title">
          <div class="mv-heading-row">
            <h6 id="mesh-agents-title" class="mv-heading">Agents, worst first</h6>
            <ul class="legend" aria-label="Key">
              <li><span class="cell tone--good"></span>Good</li>
              <li><span class="cell tone--fair"></span>Fair</li>
              <li><span class="cell tone--poor"></span>Poor</li>
              <li><span class="cell tone--critical"></span>Critical</li>
              <li><span class="cell tone--critical cell--elsewhere"></span>Other end at fault</li>
            </ul>
          </div>
          <div class="agent-table">
            <div class="agent-head" aria-hidden="true">
              <span>Agent</span><span></span><span></span><span>Paths it tests</span><span>Paths that test it</span>
            </div>
            <div v-for="r in shownRows" :key="r.node.agent_id" class="agent-row" :class="{ selected: agentFilter === r.node.agent_id }">
              <button type="button" class="agent-name" :aria-pressed="agentFilter === r.node.agent_id"
                      :title="`Show only paths that involve ${r.node.agent_name}`" @click="toggleAgent(r.node.agent_id)">
                {{ r.node.agent_name }}<span v-if="!r.node.is_online" class="agent-off">not reporting</span>
              </button>
              <span class="agent-bar" aria-hidden="true">
                <span v-if="r.tone !== 'nodata'" class="agent-fill" :class="`tone--${r.tone}`" :style="{ width: `${Math.max(2, r.node.health.overall_health)}%` }"></span>
              </span>
              <span class="agent-score">{{ r.tone === 'nodata' ? '—' : Math.round(r.node.health.overall_health) }}</span>
              <span v-for="(side, si) in [r.out, r.in]" :key="si" class="cells" :data-label="si === 0 ? 'Tests' : 'Tested by'">
                <button v-for="l in side" :key="linkKey(l)" type="button" class="cell"
                        :class="[`tone--${toneOf(l.health.grade)}`, { 'cell--elsewhere': faultIsElsewhere(l, r.node.agent_id), 'cell--lit': hoverLink === pairKeyOf(l) }]"
                        :title="cellTitle(l, r.node.agent_id)" :aria-label="cellTitle(l, r.node.agent_id)"
                        @mouseenter="hoverLink = pairKeyOf(l)" @mouseleave="hoverLink = null"
                        @focus="hoverLink = pairKeyOf(l)" @blur="hoverLink = null" @click="openLink(l)"></button>
                <span v-if="!side.length" class="cells-none">none</span>
              </span>
              <span v-if="r.node.health.summary && (r.tone !== 'good' || r.node.health.limited_by)" class="agent-why">{{ r.node.health.summary }}</span>
            </div>
          </div>
          <button v-if="rows.length > AGENTS_SHOWN" type="button" class="mv-more" @click="showAllAgents = !showAllAgents">
            {{ showAllAgents ? 'Show fewer' : `Show all ${rows.length}` }}
          </button>
        </section>
        </div>

        <!-- Each pair of agents with both directions side by side -->
        <section class="mv-section" aria-labelledby="mesh-pairs-title">
          <div class="pairs-bar">
            <h6 id="mesh-pairs-title" class="mv-heading">Paths between agents</h6>
            <div class="seg" role="group" aria-label="Which paths to show">
              <button v-for="m in modes" :key="m.id" type="button" class="seg-btn" :class="{ active: mode === m.id }" :aria-pressed="mode === m.id"
                      :disabled="m.id !== 'all' && !m.count" @click="mode = m.id">{{ m.label }} <span class="seg-count">{{ m.count }}</span></button>
            </div>
            <label class="search">
              <i class="bi bi-search" aria-hidden="true"></i>
              <span class="visually-hidden">Find an agent</span>
              <input v-model="query" type="search" placeholder="Find an agent" />
            </label>
            <button v-if="agentFilter != null" type="button" class="chip" @click="agentFilter = null">
              Only {{ filterAgentName }} <i class="bi bi-x" aria-hidden="true"></i><span class="visually-hidden">Clear</span>
            </button>
          </div>

          <p v-if="!filtered.length" class="none-match">No paths match.</p>
          <ul v-else class="pair-list">
            <li class="pair-head" aria-hidden="true"><span>Pair</span><span>First to second</span><span>Second to first</span><span></span><span></span></li>
            <template v-for="row in shownPairs" :key="row.key">
            <li v-if="row.kind === 'fold'" class="pair">
              <button type="button" class="pair-row pair-row--fold" @click="toggleAgent(row.agentId)">
                <span class="pair-names"><span class="pair-a">{{ row.agentName }}</span> <span class="fold-count">and {{ row.count }} agents</span></span>
                <span class="fold-why">These {{ row.count }} pairs fail the same way, because of {{ row.agentName }}.</span>
                <span class="pair-flag">Fault at {{ row.agentName }}</span>
                <i class="bi bi-chevron-right pair-caret" aria-hidden="true"></i><span class="visually-hidden">Show them</span>
              </button>
            </li>
            <li v-else :id="`mesh-pair-${row.pair.key}`" class="pair" :class="{ open: openPair === row.pair.key, lit: hoverLink === row.pair.key }">
              <template v-for="p in [row.pair]" :key="p.key">
              <button type="button" class="pair-row" :aria-expanded="openPair === p.key" @click="togglePair(p.key)">
                <span class="pair-names">
                  <span class="pair-a">{{ p.a.name }}</span>
                  <i class="bi bi-arrow-left-right" aria-hidden="true"></i><span class="visually-hidden">and</span>
                  <span class="pair-b">{{ p.b.name }}</span>
                </span>
                <span v-for="d in directions(p)" :key="d.from" class="dir" :class="d.link ? `dir--${toneOf(d.link.health.grade)}` : 'dir--none'">
                  <i class="bi dir-arrow" :class="d.arrow" aria-hidden="true"></i>
                  <span class="visually-hidden">{{ d.from }} to {{ d.to }}:</span>
                  <template v-if="d.link">
                    <span class="dir-score">{{ Math.round(d.link.health.overall_health) }}</span>
                    <span class="dir-figs">{{ linkFigures(d.link) }}</span>
                  </template>
                  <span v-else class="dir-figs">not tested</span>
                </span>
                <span class="pair-flag">
                  <template v-if="p.faultAgent">Fault at {{ p.faultAgent }}</template>
                  <template v-else-if="p.differ">Directions differ</template>
                </span>
                <i class="bi pair-caret" :class="openPair === p.key ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true"></i>
              </button>

              <div v-if="openPair === p.key" class="pair-detail">
                <div v-for="d in directions(p)" :key="d.from" class="detail-col">
                  <div class="detail-title">{{ d.from }} to {{ d.to }}</div>
                  <template v-if="d.link">
                    <p class="detail-line"><strong>{{ Math.round(d.link.health.overall_health) }} out of 100, {{ d.link.health.grade }}.</strong> {{ d.link.health.summary }}</p>
                    <p class="detail-line detail-muted">{{ linkBasis(d.link) }}</p>
                    <p v-if="d.link.fault_at" class="detail-line detail-muted">{{ faultNote(d.link) }}</p>
                    <table class="probe-table">
                      <thead><tr><th>Test</th><th class="num">Latency</th><th class="num">Loss</th><th class="num">Jitter</th><th class="num">Samples</th></tr></thead>
                      <tbody>
                        <tr v-for="pm in d.link.probe_metrics" :key="pm.type" :class="{ basis: pm.type === d.link.base_source }">
                          <td>{{ probeLabel(pm.type) }}<span v-if="pm.type === d.link.base_source" class="basis-tag">scored</span></td>
                          <td class="num">{{ fmtMs(pm.metrics.avg_latency) }}</td>
                          <td class="num">{{ fmtLoss(pm.metrics.packet_loss) }}</td>
                          <td class="num">{{ fmtMs(pm.metrics.jitter_avg) }}</td>
                          <td class="num">{{ pm.metrics.sample_count }}</td>
                        </tr>
                      </tbody>
                    </table>
                  </template>
                  <p v-else class="detail-line detail-muted">{{ d.from }} runs no test toward {{ d.to }}, so this direction is not measured. Add a traffic test or ping from {{ d.from }} to see both ways.</p>
                </div>
              </div>
              </template>
            </li>
            </template>
          </ul>
          <button v-if="!narrowed && pairRows.length > PAIRS_SHOWN" type="button" class="mv-more" @click="showAllPairs = !showAllPairs">
            {{ showAllPairs ? 'Show fewer' : `Show all ${pairRows.length}` }}
          </button>
        </section>
      </template>

      <p class="mv-footer">Updated {{ new Date(mesh.generated_at).toLocaleTimeString() }}. Refreshes every minute.</p>
    </div>
  </div>
</template>

<style scoped>
.mesh-view { color: var(--nw-text); }
.state-block { text-align: center; padding: 40px 16px; color: var(--nw-text-muted); }
.state-block p { margin: 8px auto; max-width: 62ch; font-size: 13px; line-height: 1.5; }
.state-block h5 { color: var(--nw-text); margin: 8px 0 4px; font-size: 16px; }
.state-icon { font-size: 32px; color: var(--nw-status-degraded); }
.state-icon--quiet { color: var(--nw-text-subtle); }

/* Verdict */
.verdict {
  display: flex; align-items: center; gap: 28px; padding: 18px 20px; margin-bottom: 24px;
  border: 1px solid var(--nw-border); border-radius: 10px; background: var(--nw-surface);
  --tone: var(--nw-text-muted);
}
.verdict--excellent, .verdict--good { --tone: var(--nw-status-healthy-fg); }
.verdict--fair, .verdict--poor { --tone: var(--nw-status-degraded-fg); }
.verdict--critical { --tone: var(--nw-status-critical-fg); }
.verdict-score { display: flex; align-items: center; gap: 12px; flex: 0 0 auto; }
.score-num { font-size: 52px; line-height: 1; font-weight: 700; letter-spacing: -0.03em; color: var(--tone); font-variant-numeric: tabular-nums; }
.score-side { display: flex; flex-direction: column; }
.score-grade { font-size: 16px; font-weight: 600; color: var(--tone); }
.score-of { font-size: 12px; color: var(--nw-text-muted); }
.verdict-text { min-width: 0; flex: 1; }
.verdict-summary { margin: 0 0 4px; font-size: 15px; line-height: 1.5; max-width: 75ch; }
.verdict-meta { margin: 0; font-size: 12px; line-height: 1.5; color: var(--nw-text-muted); max-width: 90ch; }

/* Segmented buttons */
.lookback, .seg { display: inline-flex; flex: 0 0 auto; border: 1px solid var(--nw-border); border-radius: 6px; overflow: hidden; }
.seg-btn { border: 0; background: var(--nw-surface); color: var(--nw-text-muted); font-size: 12px; font-weight: 600; padding: 5px 10px; cursor: pointer; }
.seg-btn + .seg-btn { border-left: 1px solid var(--nw-border); }
.seg-btn:hover:not(:disabled) { color: var(--nw-text); background: var(--nw-surface-sunken); }
.seg-btn.active { background: var(--nw-accent); color: #fff; }
.seg-btn:disabled { opacity: 0.5; cursor: default; }
.seg-count { font-weight: 500; opacity: 0.8; margin-left: 2px; font-variant-numeric: tabular-nums; }
.seg-btn:focus-visible, .fault-row:focus-visible, .agent-name:focus-visible, .cell:focus-visible,
.pair-row:focus-visible, .mv-more:focus-visible, .chip:focus-visible { outline: 2px solid var(--nw-accent); outline-offset: 2px; }

.mv-section { margin-bottom: 28px; }
.mv-heading { font-size: 14px; font-weight: 600; margin: 0 0 8px; }
.mv-heading-row { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 20px; margin-bottom: 8px; }
.mv-heading-row .mv-heading { margin: 0; }
.mv-more { border: 0; background: none; padding: 6px 0; font-size: 12px; font-weight: 600; color: var(--nw-accent); cursor: pointer; }
.mv-more:hover { text-decoration: underline; }

/* Tones */
.tone--good { --c: var(--nw-status-healthy); }
.tone--fair { --c: color-mix(in srgb, var(--nw-status-degraded) 55%, var(--nw-status-healthy)); }
.tone--poor { --c: var(--nw-status-degraded); }
.tone--critical { --c: var(--nw-status-critical); }
.tone--nodata { --c: var(--nw-border-strong); }

/* Faults */
.fault-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.fault-list li + li { border-top: 1px solid var(--nw-border); }
.fault-row { width: 100%; display: flex; align-items: flex-start; gap: 12px; padding: 10px 12px; border: 0; background: none; color: inherit; text-align: left; cursor: pointer; }
.fault-row:hover, .fault-row[aria-pressed="true"] { background: var(--nw-surface-sunken); }
.sev { flex: 0 0 9px; height: 9px; margin-top: 5px; border-radius: 50%; }
.sev--critical { background: var(--nw-status-critical); }
.fault-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.fault-title { font-size: 13px; font-weight: 600; }
.fault-why { font-size: 12px; line-height: 1.45; color: var(--nw-text-muted); max-width: 95ch; }
.fault-share { flex: 0 0 auto; display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--nw-text-muted); white-space: nowrap; font-variant-numeric: tabular-nums; margin-top: 1px; }
.share-bar { width: 72px; height: 6px; border-radius: 3px; background: var(--nw-border); overflow: hidden; }
.share-fill { display: block; height: 100%; background: var(--nw-status-critical); border-radius: 3px; }

/* Agents */
.legend { display: flex; flex-wrap: wrap; gap: 4px 14px; list-style: none; margin: 0; padding: 0; font-size: 12px; color: var(--nw-text-muted); }
.legend li { display: inline-flex; align-items: center; gap: 6px; }
.agent-table { border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.agent-head, .agent-row {
  display: grid; align-items: center; column-gap: 14px;
  grid-template-columns: minmax(110px, 190px) 64px 26px minmax(0, 1fr) minmax(0, 1fr);
  padding: 7px 12px;
}
.agent-head { font-size: 11px; font-weight: 600; color: var(--nw-text-muted); border-bottom: 1px solid var(--nw-border); padding-top: 6px; padding-bottom: 6px; }
.agent-row { font-size: 13px; row-gap: 3px; }
.agent-row + .agent-row { border-top: 1px solid var(--nw-border); }
.agent-row.selected { background: var(--nw-surface-sunken); }
.agent-name {
  border: 0; background: none; padding: 0; text-align: left; font-weight: 600; color: var(--nw-text); cursor: pointer;
  overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0;
}
.agent-name:hover { color: var(--nw-accent); }
.agent-off { margin-left: 8px; font-size: 11px; font-weight: 500; color: var(--nw-text-muted); }
.agent-bar { height: 6px; border-radius: 3px; background: var(--nw-border); overflow: hidden; }
.agent-fill { display: block; height: 100%; border-radius: 3px; background: var(--c); }
.agent-score { font-weight: 600; text-align: right; font-variant-numeric: tabular-nums; }
.cells { display: flex; flex-wrap: wrap; gap: 3px; min-width: 0; }
.cells-none { font-size: 12px; color: var(--nw-text-subtle); }
.cell {
  width: 12px; height: 12px; padding: 0; border-radius: 3px; border: 2px solid var(--c); background: var(--c);
  cursor: pointer; flex: 0 0 auto; transition: transform 0.12s ease-out;
}
.legend .cell { cursor: default; }
.cell--elsewhere { background: transparent; }
button.cell:hover, .cell--lit { transform: scale(1.35); box-shadow: 0 0 0 2px var(--nw-surface), 0 0 0 3px var(--nw-text); }
.agent-why { grid-column: 1 / -1; font-size: 12px; line-height: 1.45; color: var(--nw-text-muted); }

/* Ring beside the agents */
.mesh-top { display: grid; grid-template-columns: minmax(360px, 5fr) minmax(0, 7fr); gap: 0 28px; align-items: start; }
.ring-hint { margin: 4px 0 0; font-size: 12px; line-height: 1.45; color: var(--nw-text-muted); text-align: center; }

/* Pairs */
.pair-head {
  display: grid; column-gap: 16px; padding: 6px 12px; font-size: 11px; font-weight: 600; color: var(--nw-text-muted);
  grid-template-columns: minmax(200px, 1.3fr) minmax(170px, 1fr) minmax(170px, 1fr) 130px 14px;
}
.fold-count { font-weight: 500; color: var(--nw-text-muted); white-space: nowrap; }
.fold-why { grid-column: 2 / 4; font-size: 12px; color: var(--nw-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

.pairs-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; margin-bottom: 8px; }
.pairs-bar .mv-heading { margin: 0 8px 0 0; }
.search { position: relative; margin: 0; }
.search .bi { position: absolute; left: 9px; top: 50%; transform: translateY(-50%); font-size: 12px; color: var(--nw-text-muted); pointer-events: none; }
.search input {
  width: 200px; padding: 5px 8px 5px 28px; font-size: 12px; border-radius: 6px;
  border: 1px solid var(--nw-border); background: var(--nw-surface); color: var(--nw-text);
}
.search input:focus-visible { outline: 2px solid var(--nw-accent); outline-offset: 1px; }
.chip {
  display: inline-flex; align-items: center; gap: 4px; padding: 4px 6px 4px 10px; font-size: 12px; font-weight: 600;
  border: 1px solid var(--nw-border-strong); border-radius: 999px; background: var(--nw-surface); color: var(--nw-text); cursor: pointer;
}
.none-match { margin: 0; font-size: 13px; color: var(--nw-text-muted); }
.pair-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.pair { border-top: 1px solid var(--nw-border); }
.pair.lit { background: var(--nw-surface-sunken); }
.pair-row {
  width: 100%; display: grid; align-items: center; column-gap: 16px;
  grid-template-columns: minmax(200px, 1.3fr) minmax(170px, 1fr) minmax(170px, 1fr) 130px 14px;
  padding: 8px 12px; border: 0; background: none; color: inherit; text-align: left; cursor: pointer; font-size: 13px;
}
.pair-row:hover { background: var(--nw-surface-sunken); }
.pair-names { display: flex; align-items: center; gap: 8px; min-width: 0; font-weight: 600; }
.pair-names .bi { flex: 0 0 auto; font-size: 11px; color: var(--nw-text-subtle); }
.pair-a, .pair-b { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
.dir { display: flex; align-items: baseline; gap: 8px; min-width: 0; --c: var(--nw-text-muted); }
.dir--good { --c: var(--nw-status-healthy-fg); }
.dir--fair, .dir--poor { --c: var(--nw-status-degraded-fg); }
.dir--critical { --c: var(--nw-status-critical-fg); }
.dir-arrow { flex: 0 0 auto; font-size: 12px; color: var(--nw-text-subtle); }
.dir-score { flex: 0 0 24px; font-weight: 700; color: var(--c); font-variant-numeric: tabular-nums; text-align: right; }
.dir-figs { font-size: 12px; color: var(--nw-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-variant-numeric: tabular-nums; }
.dir--none .dir-figs { color: var(--nw-text-subtle); }
.pair-flag { font-size: 12px; font-weight: 600; color: var(--nw-status-degraded-fg); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.pair-caret { font-size: 11px; color: var(--nw-text-muted); }

.pair-detail { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px 32px; padding: 6px 12px 14px; }
.detail-title { font-size: 12px; font-weight: 600; margin-bottom: 4px; }
.detail-line { margin: 0 0 4px; font-size: 12px; line-height: 1.5; max-width: 70ch; }
.detail-muted { color: var(--nw-text-muted); }
.probe-table { width: 100%; margin-top: 8px; font-size: 12px; border-collapse: collapse; font-variant-numeric: tabular-nums; }
.probe-table th { font-weight: 600; color: var(--nw-text-muted); font-size: 11px; padding: 3px 8px 3px 0; border-bottom: 1px solid var(--nw-border); }
.probe-table td { padding: 4px 8px 4px 0; border-bottom: 1px solid var(--nw-border); }
.probe-table tr:last-child td { border-bottom: 0; }
.probe-table .num { text-align: right; padding-right: 0; padding-left: 8px; }
.probe-table tr.basis td { font-weight: 600; }
.basis-tag { margin-left: 8px; font-size: 11px; font-weight: 500; color: var(--nw-text-muted); }

.mv-footer { font-size: 12px; color: var(--nw-text-muted); margin: 0; }

@media (max-width: 1100px) {
  .mesh-top { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 900px) {
  .verdict { flex-wrap: wrap; gap: 12px 20px; }
  .pair-head { display: none; }
  .pair:first-of-type, .pair-head + .pair { border-top: 0; }
  .fold-why { grid-column: 1; white-space: normal; }
  .pair-row { grid-template-columns: minmax(0, 1fr) 14px; row-gap: 4px; }
  .pair-names, .dir, .pair-flag { grid-column: 1; }
  .pair-caret { grid-column: 2; grid-row: 1; }
  .pair-flag:empty { display: none; }
  .pair-detail { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 760px) {
  .verdict-text { flex-basis: 100%; }
  .agent-head { display: none; }
  .agent-row { grid-template-columns: minmax(0, 1fr) 70px 28px; }
  .cells { grid-column: 1 / -1; align-items: center; }
  .cells::before { content: attr(data-label); flex: 0 0 64px; font-size: 11px; color: var(--nw-text-muted); }
  .search input { width: 160px; }
  .fault-share .share-bar { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .cell { transition: none; }
}
</style>
