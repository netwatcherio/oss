<script setup lang="ts">
// panel/src/components/voice-report/VoiceReportIncidents.vue
//
// "What happened in this window": the incidents the controller found by
// walking the window in time buckets (silences, loss, jitter and latency
// episodes), drawn on a timeline and listed with when, how long and what
// to check. Below it, the findings about the window as a whole and the
// alert rules that fired.

import { computed } from 'vue'
import type { VoiceQualityIssue, VoiceReportAlert } from './types'
import { axisTicks, formatStamp, incidentWhen, kindLabel, splitIssues, timelineSegments } from './incidents'

const props = withDefaults(
  defineProps<{
    issues?: VoiceQualityIssue[]
    alerts?: VoiceReportAlert[]
    windowFrom?: string
    windowTo?: string
    /** Cap on listed incidents; the rest are counted in a note. */
    limit?: number
    /** Hide the alerts table (used where the parent shows it once for several sections). */
    hideAlerts?: boolean
    /** One or two lines per incident, for overview pages whose detail follows elsewhere. */
    compact?: boolean
  }>(),
  { limit: 8, hideAlerts: false, compact: false },
)

const split = computed(() => splitIssues(props.issues))
const incidents = computed(() => split.value.incidents.filter((i) => i.severity !== 'info'))
const shown = computed(() => incidents.value.slice(0, props.limit))
const hiddenCount = computed(() => Math.max(0, incidents.value.length - shown.value.length))
const findings = computed(() => split.value.findings)
const ticks = computed(() => axisTicks(props.windowFrom, props.windowTo))
// An older controller sends no window bounds and no incidents; the section
// then stays hidden instead of claiming the window was clean.
const hasTimeline = computed(() => ticks.value.length > 0)
const alertRows = computed(() => (props.hideAlerts ? [] : props.alerts ?? []))

const SEVERITY_LABEL: Record<string, string> = { critical: 'Critical', warning: 'Warning', info: 'Info' }
function badgeClass(sev: string) {
  return sev === 'critical' ? 'crit' : sev === 'warning' ? 'warn' : 'info'
}

// A single episode is already described by the "when" line; the evidence
// list earns its space only when it adds more than that.
function showEvidence(i: VoiceQualityIssue): boolean {
  if (props.compact) return false
  return (i.evidence?.length ?? 0) > 1 || (i.episodes?.length ?? 0) !== 1
}

function alertState(a: VoiceReportAlert): string {
  if (a.status === 'resolved') return a.resolved_at ? `Resolved ${formatStamp(a.resolved_at)}` : 'Resolved'
  return a.status === 'acknowledged' ? 'Acknowledged, still open' : 'Still open'
}
</script>

<template>
  <div v-if="incidents.length > 0 || hasTimeline" class="vr-section" data-testid="incidents">
    <div class="vr-section-title">What happened in this window</div>

    <p v-if="incidents.length === 0" class="vri-clear">
      <span class="vr-status-dot vr-dot-ok"></span>
      No path went silent and none crossed the loss, jitter or latency limits during this window.
    </p>

    <template v-else>
      <div v-if="hasTimeline" class="vri-timeline" role="img" :aria-label="`Timeline of ${incidents.length} incidents`">
        <div v-for="i in shown" :key="'t-' + i.id + i.target_agent_name" class="vri-row">
          <div class="vri-row-label" :title="i.target_agent_name">
            <b>{{ kindLabel(i.category) }}</b>
            <span>{{ i.target_agent_name }}</span>
          </div>
          <div class="vri-track">
            <span
              v-for="(s, idx) in timelineSegments(i, windowFrom, windowTo)"
              :key="idx"
              class="vri-seg"
              :class="[s.kind === 'outage' ? 'outage' : s.severity, { ongoing: s.ongoing }]"
              :style="{ left: s.leftPct + '%', width: s.widthPct + '%' }"
              :title="s.title"
            ></span>
          </div>
        </div>
        <div class="vri-axis">
          <div class="vri-row-label"></div>
          <div class="vri-axis-track">
            <span v-for="(t, idx) in ticks" :key="idx" :class="{ first: idx === 0, last: idx === ticks.length - 1 }" :style="{ left: t.leftPct + '%' }">{{ t.label }}</span>
          </div>
        </div>
        <div class="vri-legend">
          <span><i class="outage"></i>No results</span>
          <span><i class="critical"></i>Over the critical limit</span>
          <span><i class="warning"></i>Over the warning limit</span>
          <span><i class="info"></i>Brief, one sample period</span>
          <span>Times in UTC</span>
        </div>
      </div>

      <ol class="vri-list">
        <li v-for="i in shown" :key="'l-' + i.id + i.target_agent_name" class="vri-item" :class="badgeClass(i.severity)">
          <div class="vri-item-head">
            <span class="vr-badge" :class="badgeClass(i.severity)">{{ SEVERITY_LABEL[i.severity] ?? i.severity }}</span>
            <span v-if="i.ongoing" class="vri-now">Happening now</span>
            <b>{{ i.title }}</b>
          </div>
          <div class="vri-when">{{ incidentWhen(i) }}</div>
          <ul v-if="i.evidence?.length && showEvidence(i)" class="vri-evidence">
            <li v-for="(e, idx) in i.evidence" :key="idx">{{ e }}</li>
          </ul>
          <template v-if="!compact">
            <p v-if="i.suspected_cause" class="vri-cause">{{ i.suspected_cause }}</p>
            <p v-if="i.hop_evidence" class="vri-cause">{{ i.hop_evidence }}</p>
            <p v-if="i.recommendations?.length" class="vri-next"><b>Next:</b> {{ i.recommendations.join(' ') }}</p>
          </template>
        </li>
      </ol>
      <div v-if="hiddenCount > 0" class="vr-section-note">{{ hiddenCount }} more incident(s) not listed. Narrow the window or open a single probe's report to see them.</div>
    </template>
  </div>

  <div v-if="findings.length > 0" class="vr-section" data-testid="window-findings">
    <div class="vr-section-title">Across the whole window</div>
    <table class="vr-table">
      <thead>
        <tr>
          <th>Severity</th>
          <th>Finding</th>
          <th>Path</th>
          <th>Evidence</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="(i, idx) in findings" :key="idx">
          <td><span class="vr-badge" :class="badgeClass(i.severity)">{{ SEVERITY_LABEL[i.severity] ?? i.severity }}</span></td>
          <td>{{ i.title }}</td>
          <td>{{ i.affected_path === 'return' ? 'Return' : 'Forward' }}</td>
          <td>{{ (i.evidence ?? []).slice(0, 2).join(' · ') }}</td>
        </tr>
      </tbody>
    </table>
    <div class="vr-section-note">These compare the average over the window with the limits and with the week before it.</div>
  </div>

  <div v-if="alertRows.length > 0" class="vr-section" data-testid="window-alerts">
    <div class="vr-section-title">Alerts that fired</div>
    <table class="vr-table">
      <thead>
        <tr>
          <th>Fired (UTC)</th>
          <th>Severity</th>
          <th>What</th>
          <th>State</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="a in alertRows" :key="a.id">
          <td class="vr-mono">{{ formatStamp(a.triggered_at) }}</td>
          <td><span class="vr-badge" :class="badgeClass(a.severity)">{{ SEVERITY_LABEL[a.severity] ?? a.severity }}</span></td>
          <td>
            {{ a.message || a.metric }}
            <span v-if="a.probe_target" class="vri-muted"> · {{ a.probe_target }}</span>
          </td>
          <td>{{ alertState(a) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.vri-clear {
  margin: 0;
  font-size: 8.6pt;
  color: var(--nw-slate-700);
}

.vri-timeline {
  border: 1px solid #e2e8f0;
  border-radius: 8px;
  padding: 10px 12px 8px;
  margin-bottom: 10px;
}

.vri-row,
.vri-axis {
  display: grid;
  grid-template-columns: 190px 1fr;
  gap: 10px;
  align-items: center;
}

.vri-row + .vri-row {
  margin-top: 5px;
}

.vri-row-label {
  min-width: 0;
  font-size: 7.4pt;
  line-height: 1.25;
  color: var(--nw-slate-500);
}

.vri-row-label b {
  display: block;
  color: var(--nw-slate-900);
  font-size: 7.8pt;
}

.vri-row-label span {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.vri-track {
  position: relative;
  height: 14px;
  border-radius: 3px;
  background: #e8f5ee;
  overflow: hidden;
}

.vri-seg {
  position: absolute;
  top: 0;
  bottom: 0;
  min-width: 3px;
}

.vri-seg.critical { background: var(--nw-danger); }
.vri-seg.warning { background: var(--nw-warning); }
.vri-seg.info { background: var(--nw-slate-400); }

/* Silence is drawn hatched so it reads differently from a bad measurement
   without relying on colour. */
.vri-seg.outage {
  background: repeating-linear-gradient(135deg, var(--nw-slate-900) 0 3px, var(--nw-slate-500) 3px 6px);
}

.vri-axis {
  margin-top: 4px;
}

.vri-axis-track {
  position: relative;
  height: 12px;
  font-size: 6.6pt;
  color: var(--nw-slate-500);
}

.vri-axis-track span {
  position: absolute;
  top: 0;
  transform: translateX(-50%);
  white-space: nowrap;
}

.vri-axis-track span.first { transform: none; }
.vri-axis-track span.last { transform: translateX(-100%); }

.vri-legend {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin-top: 6px;
  font-size: 6.8pt;
  color: var(--nw-slate-500);
}

.vri-legend i {
  display: inline-block;
  width: 12px;
  height: 7px;
  border-radius: 2px;
  margin-right: 4px;
  vertical-align: baseline;
}

.vri-legend i.critical { background: var(--nw-danger); }
.vri-legend i.warning { background: var(--nw-warning); }
.vri-legend i.info { background: var(--nw-slate-400); }
.vri-legend i.outage {
  background: repeating-linear-gradient(135deg, var(--nw-slate-900) 0 3px, var(--nw-slate-500) 3px 6px);
}

.vri-list {
  list-style: none;
  margin: 0;
  padding: 0;
}

.vri-item {
  border: 1px solid #e2e8f0;
  border-left: 3px solid var(--nw-slate-400);
  border-radius: 6px;
  padding: 8px 10px;
  break-inside: avoid;
}

.vri-item + .vri-item {
  margin-top: 6px;
}

.vri-item.crit { border-left-color: var(--nw-danger); }
.vri-item.warn { border-left-color: var(--nw-warning); }

.vri-item-head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 6px;
  font-size: 9pt;
}

.vri-now {
  font-size: 6.6pt;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--nw-danger);
  border: 1px solid var(--nw-danger);
  border-radius: 20px;
  padding: 0.5px 7px;
}

.vri-when {
  margin-top: 2px;
  font-size: 7.8pt;
  color: var(--nw-slate-500);
}

.vri-evidence {
  margin: 5px 0 0 16px;
  padding: 0;
  font-size: 7.8pt;
  color: var(--nw-slate-700);
}

.vri-cause,
.vri-next {
  margin: 5px 0 0;
  font-size: 7.8pt;
  color: var(--nw-slate-700);
}

.vri-muted {
  color: var(--nw-slate-500);
}

@media (max-width: 640px) {
  .vri-row,
  .vri-axis {
    grid-template-columns: 1fr;
    gap: 2px;
  }
}
</style>
