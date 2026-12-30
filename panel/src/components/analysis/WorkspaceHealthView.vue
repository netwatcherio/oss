<script lang="ts" setup>
import { ref, computed } from 'vue'
import { usePolling } from '@/composables/usePolling'
import { ProbeDataService } from '@/services/apiService'
import type { WorkspaceAnalysis } from './types'
import { bandOf, distribution, foldIssues, rankAgents, type Band } from './healthSummary'

const props = defineProps<{
  workspaceId: number | string
}>()

const analysis = ref<WorkspaceAnalysis | null>(null)
const loading = ref(true)
const error = ref('')
const openIssues = ref<Set<string>>(new Set())
const showAllIssues = ref(false)
const showAllAgents = ref(false)
const bandFilter = ref<Band | null>(null)

const ISSUES_SHOWN = 6
const AGENTS_SHOWN = 10

async function fetchAnalysis() {
  try {
    analysis.value = await ProbeDataService.workspaceAnalysis(props.workspaceId, { lookback: 60 })
    error.value = ''
  } catch (e: any) {
    error.value = e?.message || 'Failed to fetch analysis'
  } finally {
    loading.value = false
  }
}

const health = computed(() => analysis.value?.overall_health)
const scored = computed(() => !!health.value?.grade && health.value.grade !== 'unknown')
const agents = computed(() => analysis.value?.agents || [])
const reporting = computed(() => agents.value.filter(a => a.is_online).length)
const bands = computed(() => distribution(agents.value))

const issues = computed(() => foldIssues(analysis.value?.incidents, analysis.value?.shared_faults))
const shownIssues = computed(() => (showAllIssues.value ? issues.value : issues.value.slice(0, ISSUES_SHOWN)))

const ranked = computed(() => rankAgents(agents.value))
const filteredAgents = computed(() =>
  bandFilter.value ? ranked.value.filter(a => bandOf(a) === bandFilter.value) : ranked.value)
const shownAgents = computed(() =>
  showAllAgents.value || bandFilter.value ? filteredAgents.value : filteredAgents.value.slice(0, AGENTS_SHOWN))

function toggleIssue(key: string) {
  if (openIssues.value.has(key)) openIssues.value.delete(key)
  else openIssues.value.add(key)
}
function toggleBand(band: Band) {
  bandFilter.value = bandFilter.value === band ? null : band
}
function gradeWord(grade: string | undefined) {
  if (!grade || grade === 'unknown') return 'No score yet'
  return grade.charAt(0).toUpperCase() + grade.slice(1)
}
function scoreText(a: { is_online: boolean; health: { grade: string; overall_health: number } }) {
  return bandOf(a as any) === 'nodata' || !a.is_online ? '—' : String(Math.round(a.health.overall_health))
}

// Refresh every 60s while the tab is visible
usePolling(fetchAnalysis, 60000)
</script>

<template>
  <div class="health-view">
    <div v-if="loading" class="state-block">
      <div class="spinner-border text-primary" role="status"><span class="visually-hidden">Loading…</span></div>
      <p>Working out how the workspace is doing…</p>
    </div>

    <div v-else-if="error" class="state-block">
      <i class="bi bi-exclamation-triangle state-icon" aria-hidden="true"></i>
      <h5>The health summary is unavailable</h5>
      <p>{{ error }}</p>
      <button class="btn btn-sm btn-outline-primary" @click="fetchAnalysis">Try again</button>
    </div>

    <div v-else-if="analysis && health">
      <!-- The score, why it is that, and how the agents spread out behind it -->
      <section class="verdict" :class="`verdict--${scored ? health.grade : 'unknown'}`" aria-label="Workspace health">
        <div class="verdict-score" data-testid="workspace-score">
          <span class="score-num">{{ scored ? Math.round(health.overall_health) : '—' }}</span>
          <span class="score-side">
            <span class="score-grade">{{ gradeWord(health.grade) }}</span>
            <span class="score-of">out of 100</span>
          </span>
        </div>
        <div class="verdict-text">
          <p class="verdict-summary">{{ health.summary || analysis.status?.message }}</p>
          <p class="verdict-meta">
            {{ reporting }} of {{ analysis.total_agents }} agents reporting · {{ analysis.total_probes }} paths and host checks in the last hour.
            The score is the average of the reporting agents, each limited by its worst path. It covers every path they test, to each other and to outside destinations.
            A path is scored once: on its traffic test when it has one, else on ping, and on traceroute only when that is the sole test.
          </p>
        </div>
      </section>

      <section v-if="agents.length" class="spread" aria-labelledby="spread-title">
        <h6 id="spread-title" class="hv-heading">Where the agents stand</h6>
        <div class="spread-bar" role="group" aria-label="Agents by health">
          <button v-for="b in bands" :key="b.band" type="button" class="spread-seg" :class="[`band--${b.band}`, { active: bandFilter === b.band, dim: bandFilter && bandFilter !== b.band }]"
                  :style="{ flexGrow: b.count }" :aria-pressed="bandFilter === b.band"
                  :title="`${b.count} ${b.label.toLowerCase()}. Click to show only these.`" @click="toggleBand(b.band)">
            <span class="visually-hidden">{{ b.count }} {{ b.label }}</span>
          </button>
        </div>
        <ul class="spread-key">
          <li v-for="b in bands" :key="b.band">
            <button type="button" class="key-btn" :class="{ active: bandFilter === b.band }" :aria-pressed="bandFilter === b.band" @click="toggleBand(b.band)">
              <span class="key-dot" :class="`band--${b.band}`"></span>
              <span class="key-count">{{ b.count }}</span> {{ b.label }}
            </button>
          </li>
        </ul>
      </section>

      <!-- What to look at, folded so one fault is one row -->
      <section class="hv-section" aria-labelledby="issues-title">
        <h6 id="issues-title" class="hv-heading">What needs attention <span v-if="issues.length" class="hv-count">{{ issues.length }}</span></h6>
        <p v-if="!issues.length" class="all-clear"><i class="bi bi-check-circle" aria-hidden="true"></i> Nothing stands out. Every measured path is within its normal range.</p>
        <ul v-else class="issue-list">
          <li v-for="row in shownIssues" :key="row.key" class="issue" :class="{ open: openIssues.has(row.key) }">
            <button type="button" class="issue-row" :aria-expanded="openIssues.has(row.key)" @click="toggleIssue(row.key)">
              <span class="sev" :class="`sev--${row.severity}`" :title="row.severity"></span>
              <span class="issue-main">
                <span class="issue-title">{{ row.title }}</span>
                <span class="issue-cause">{{ row.cause }}</span>
              </span>
              <span v-if="row.outOf" class="issue-share" :title="`${row.affected} of ${row.outOf} agents that test it`">
                <span class="share-bar"><span class="share-fill" :style="{ width: `${(row.affected / row.outOf) * 100}%` }"></span></span>
                {{ row.affected }} of {{ row.outOf }}
              </span>
              <span v-else-if="row.affected > 1" class="issue-share">{{ row.affected }} agents</span>
              <i class="bi issue-caret" :class="openIssues.has(row.key) ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true"></i>
            </button>
            <div v-if="openIssues.has(row.key)" class="issue-detail">
              <div v-if="row.agents.length" class="detail-block">
                <div class="detail-label">{{ row.agents.length === 1 ? 'Agent' : 'Agents' }}</div>
                <p class="detail-text">{{ row.agents.join(', ') }}</p>
              </div>
              <div v-if="row.evidence.length" class="detail-block">
                <div class="detail-label">What was seen</div>
                <ul class="detail-list"><li v-for="(e, i) in row.evidence" :key="i">{{ e }}</li></ul>
              </div>
              <div v-if="row.steps.length" class="detail-block">
                <div class="detail-label">What to check</div>
                <ol class="detail-list"><li v-for="(s, i) in row.steps" :key="i">{{ s }}</li></ol>
              </div>
            </div>
          </li>
        </ul>
        <button v-if="issues.length > ISSUES_SHOWN" type="button" class="hv-more" @click="showAllIssues = !showAllIssues">
          {{ showAllIssues ? 'Show fewer' : `Show all ${issues.length}` }}
        </button>
      </section>

      <!-- Every agent, worst first, with the reason for its score -->
      <section v-if="agents.length" class="hv-section" aria-labelledby="agents-title">
        <div class="hv-heading-row">
          <h6 id="agents-title" class="hv-heading">Agents, worst first</h6>
          <button v-if="bandFilter" type="button" class="hv-more" @click="bandFilter = null">Showing {{ filteredAgents.length }} · show all</button>
        </div>
        <ul class="agent-rows">
          <li v-for="a in shownAgents" :key="a.agent_id" class="agent-row" :class="`row--${bandOf(a)}`">
            <router-link :to="`/workspaces/${workspaceId}/agents/${a.agent_id}`" class="agent-name">{{ a.agent_name }}</router-link>
            <span class="agent-bar" aria-hidden="true">
              <span v-if="a.is_online && bandOf(a) !== 'nodata'" class="agent-fill" :class="`band--${bandOf(a)}`" :style="{ width: `${Math.max(2, a.health.overall_health)}%` }"></span>
            </span>
            <span class="agent-score">{{ scoreText(a) }}</span>
            <span class="agent-why">{{ a.health.summary || (a.is_online ? '' : 'Not reporting.') }}</span>
          </li>
        </ul>
        <button v-if="!bandFilter && filteredAgents.length > AGENTS_SHOWN" type="button" class="hv-more" @click="showAllAgents = !showAllAgents">
          {{ showAllAgents ? 'Show fewer' : `Show all ${filteredAgents.length}` }}
        </button>
      </section>

      <p class="hv-footer">Updated {{ new Date(analysis.generated_at).toLocaleTimeString() }}. Refreshes every minute.</p>
    </div>
  </div>
</template>

<style scoped>
.health-view { color: var(--nw-text); }
.state-block { text-align: center; padding: 48px 16px; color: var(--nw-text-muted); }
.state-block p { margin: 12px 0; }
.state-block h5 { color: var(--nw-text); margin: 8px 0 4px; }
.state-icon { font-size: 32px; color: var(--nw-status-degraded); }

/* Verdict */
.verdict {
  display: flex; align-items: center; gap: 28px; padding: 18px 20px; margin-bottom: 20px;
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
.verdict-text { min-width: 0; }
.verdict-summary { margin: 0 0 4px; font-size: 15px; line-height: 1.5; max-width: 75ch; }
.verdict-meta { margin: 0; font-size: 12px; line-height: 1.5; color: var(--nw-text-muted); max-width: 90ch; }

/* Spread of agents */
.spread { margin-bottom: 28px; }
.hv-heading { font-size: 14px; font-weight: 600; margin: 0 0 8px; }
.hv-heading-row { display: flex; align-items: baseline; gap: 16px; margin-bottom: 8px; }
.hv-heading-row .hv-heading { margin: 0; }
.hv-count { font-weight: 500; color: var(--nw-text-muted); margin-left: 4px; }
.spread-bar { display: flex; gap: 2px; height: 14px; border-radius: 4px; overflow: hidden; }
.spread-seg { flex: 1 0 6px; min-width: 6px; border: 0; padding: 0; cursor: pointer; transition: opacity 0.15s ease-out; }
.spread-seg.dim { opacity: 0.3; }
.spread-seg:focus-visible, .key-btn:focus-visible, .issue-row:focus-visible, .hv-more:focus-visible {
  outline: 2px solid var(--nw-accent); outline-offset: 2px;
}
.band--good { background: var(--nw-status-healthy); }
.band--fair { background: color-mix(in srgb, var(--nw-status-degraded) 55%, var(--nw-status-healthy)); }
.band--poor { background: var(--nw-status-degraded); }
.band--critical { background: var(--nw-status-critical); }
.band--offline { background: var(--nw-text-subtle); }
.band--nodata { background: var(--nw-border-strong); }
.spread-key { display: flex; flex-wrap: wrap; gap: 4px 6px; list-style: none; margin: 8px 0 0; padding: 0; }
.key-btn {
  display: inline-flex; align-items: center; gap: 6px; padding: 3px 8px; border-radius: 999px;
  border: 1px solid transparent; background: none; color: var(--nw-text-muted); font-size: 12px; cursor: pointer;
}
.key-btn:hover { color: var(--nw-text); background: var(--nw-surface-sunken); }
.key-btn.active { border-color: var(--nw-border-strong); color: var(--nw-text); background: var(--nw-surface); }
.key-dot { width: 9px; height: 9px; border-radius: 2px; }
.key-count { font-weight: 600; color: var(--nw-text); font-variant-numeric: tabular-nums; }

/* Issues */
.hv-section { margin-bottom: 28px; }
.all-clear { margin: 0; font-size: 13px; color: var(--nw-status-healthy-fg); }
.issue-list { list-style: none; margin: 0; padding: 0; border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.issue + .issue { border-top: 1px solid var(--nw-border); }
.issue-row {
  width: 100%; display: flex; align-items: flex-start; gap: 12px; padding: 10px 12px;
  border: 0; background: none; color: inherit; text-align: left; cursor: pointer;
}
.issue-row:hover { background: var(--nw-surface-sunken); }
.sev { flex: 0 0 9px; height: 9px; margin-top: 5px; border-radius: 50%; background: var(--nw-text-subtle); }
.sev--critical { background: var(--nw-status-critical); }
.sev--warning { background: var(--nw-status-degraded); }
.issue-main { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.issue-title { font-size: 13px; font-weight: 600; }
.issue-cause {
  font-size: 12px; line-height: 1.45; color: var(--nw-text-muted); max-width: 95ch;
  display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden;
}
.issue.open .issue-cause { display: block; }
.issue-share { flex: 0 0 auto; display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--nw-text-muted); white-space: nowrap; font-variant-numeric: tabular-nums; margin-top: 1px; }
.share-bar { width: 72px; height: 6px; border-radius: 3px; background: var(--nw-border); overflow: hidden; }
.share-fill { display: block; height: 100%; background: var(--nw-status-critical); border-radius: 3px; }
.issue-caret { font-size: 11px; color: var(--nw-text-muted); margin-top: 4px; }
.issue-detail { padding: 2px 12px 12px 33px; display: grid; gap: 10px; }
.detail-label { font-size: 11px; font-weight: 600; color: var(--nw-text-muted); margin-bottom: 2px; }
.detail-text { margin: 0; font-size: 12px; line-height: 1.5; max-width: 110ch; }
.detail-list { margin: 0; padding-left: 18px; font-size: 12px; line-height: 1.5; }

.hv-more { border: 0; background: none; padding: 6px 0; font-size: 12px; font-weight: 600; color: var(--nw-accent); cursor: pointer; }
.hv-more:hover { text-decoration: underline; }

/* Agents */
.agent-rows { list-style: none; margin: 0; padding: 0; border: 1px solid var(--nw-border); border-radius: 8px; background: var(--nw-surface); }
.agent-row {
  display: grid; align-items: center; column-gap: 14px;
  grid-template-columns: minmax(140px, 240px) 120px 34px minmax(0, 1fr);
  padding: 7px 12px; font-size: 13px;
}
.agent-row + .agent-row { border-top: 1px solid var(--nw-border); }
.agent-name { font-weight: 600; color: var(--nw-text); text-decoration: none; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.agent-name:hover { color: var(--nw-accent); text-decoration: underline; }
.agent-bar { height: 6px; border-radius: 3px; background: var(--nw-border); overflow: hidden; }
.agent-fill { display: block; height: 100%; border-radius: 3px; }
.agent-score { font-weight: 600; text-align: right; font-variant-numeric: tabular-nums; }
.agent-why { font-size: 12px; color: var(--nw-text-muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.row--offline .agent-name, .row--nodata .agent-name { color: var(--nw-text-muted); font-weight: 500; }
.row--offline .agent-score, .row--nodata .agent-score { color: var(--nw-text-muted); }

.hv-footer { font-size: 12px; color: var(--nw-text-muted); margin: 0; }

@media (max-width: 760px) {
  .verdict { flex-direction: column; align-items: flex-start; gap: 12px; }
  .agent-row { grid-template-columns: minmax(0, 1fr) 80px 34px; row-gap: 2px; }
  .agent-why { grid-column: 1 / -1; white-space: normal; }
  .issue-share .share-bar { display: none; }
}
@media (prefers-reduced-motion: reduce) {
  .spread-seg { transition: none; }
}
</style>
