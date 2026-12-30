<script lang="ts" setup>
import { computed } from 'vue'
import type { ConnectivityMatrixEntry, ProbeStatusSummary } from '@/types'
import { fmtLatency, fmtLossPct, severityOf, STATUS_ICON, STATUS_LABEL, testLabel, type LinkStatus } from '@/utils/status'
import HistoryStrip from './HistoryStrip.vue'

const props = defineProps<{
  entry?: ConnectivityMatrixEntry
  /** Compact heatmap mode: a single status swatch, no bubbles or text */
  compact?: boolean
}>()

// The cell reads the path as a whole: the controller scores it once, on the
// most trustworthy test, and every view shows that verdict. Older controllers
// send no verdict, so fall back to the worst test.
const worstProbe = computed(() => {
  const probes = props.entry?.probe_status
  if (!probes || probes.length === 0) return null
  if (props.entry?.worst_status) {
    return probes.find(p => p.status === props.entry?.worst_status) ?? probes[0]
  }
  return probes.reduce((a, b) => severityOf(b.status) > severityOf(a.status) ? b : a)
})

const cellStatus = computed<LinkStatus>(() =>
  (props.entry?.worst_status ?? worstProbe.value?.status ?? 'unknown') as LinkStatus
)

const latency = computed(() => fmtLatency(props.entry?.best_latency ?? worstProbe.value?.avg_latency))
const loss = computed(() => fmtLossPct(props.entry?.worst_loss ?? worstProbe.value?.packet_loss))

/** A test that reads worse than the path, and does not decide the cell. */
function isAside(probe: ProbeStatusSummary): boolean {
  return severityOf(probe.status) > severityOf(cellStatus.value) || (probe.status === 'blocked' && !!probe.note)
}

function probeTitle(probe: ProbeStatusSummary): string {
  const line = `${testLabel(probe.type)}: ${STATUS_LABEL[probe.status as LinkStatus] ?? probe.status} · ${fmtLatency(probe.avg_latency)} · ${fmtLossPct(probe.packet_loss)} loss`
  return probe.note ? `${line}\n${probe.note}` : line
}

const verdict = computed(() => {
  const e = props.entry
  if (!e?.grade || e.grade === 'unknown' || e.score == null) return STATUS_LABEL[cellStatus.value]
  return `${Math.round(e.score)} out of 100, ${e.grade}`
})

const summaryTitle = computed(() => {
  if (!props.entry) return ''
  return [`${props.entry.source_agent_name} → ${props.entry.target_name}: ${verdict.value}`, ...props.entry.probe_status.map(probeTitle)].join('\n')
})

function getProbeAbbrev(type: string): string {
  switch (type) {
    case 'MTR': return 'M'
    case 'PING': return 'P'
    case 'TRAFFICSIM': return 'T'
    default: return type.charAt(0)
  }
}
</script>

<template>
  <!-- Compact: one swatch per link -->
  <div
    v-if="compact && entry && entry.probe_status.length > 0"
    class="swatch"
    :class="`s-${cellStatus}`"
    :title="summaryTitle"
    :aria-label="`${verdict}, ${latency}, ${loss} loss`"
  >
    <i v-if="severityOf(cellStatus) >= 2" class="bi" :class="STATUS_ICON[cellStatus]"></i>
  </div>

  <!-- Detailed: per-probe bubbles + worst metric -->
  <div
    v-else-if="entry && entry.probe_status.length > 0"
    class="matrix-cell-content"
    :class="`tint-${cellStatus}`"
  >
    <div class="status-bubbles">
      <span
        v-for="probe in entry.probe_status"
        :key="probe.type"
        class="status-bubble"
        :class="[`bubble-${probe.status}`, { aside: isAside(probe) }]"
        :title="probeTitle(probe)"
      >
        {{ getProbeAbbrev(probe.type) }}
      </span>
    </div>
    <div class="cell-metrics nw-num" :class="`metric-${cellStatus}`">
      <i v-if="severityOf(cellStatus) >= 2" class="bi" :class="STATUS_ICON[cellStatus]"></i>
      <span>{{ latency }}</span>
      <span class="sep">·</span>
      <span>{{ loss }}</span>
    </div>
    <HistoryStrip v-if="entry.history?.length" :history="entry.history" size="cell" class="cell-history" />
  </div>

  <div v-else class="matrix-cell-empty" :class="{ compact }">
    <span class="no-data">{{ compact ? '' : '—' }}</span>
  </div>
</template>

<style scoped>
/* ---------- Detailed ---------- */
.matrix-cell-content {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 4px;
  width: 100%;
  height: 100%;
  padding: 0.25rem;
  border-radius: var(--nw-radius);
}

/* Problem-first tinting: issues stand out in a large grid */
.tint-critical { background: var(--nw-status-critical-soft); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--nw-status-critical) 35%, transparent); }
.tint-degraded { background: var(--nw-status-degraded-soft); }
.tint-blocked  { background: var(--nw-status-blocked-soft); }

.status-bubbles {
  display: flex;
  gap: 3px;
}

.status-bubble {
  width: 20px;
  height: 20px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.6rem;
  font-weight: 700;
  color: #fff;
  cursor: pointer;
  transition: transform 0.12s ease-out;
}

.status-bubble:hover { transform: scale(1.12); }

.bubble-healthy  { background: var(--nw-status-healthy); }
.bubble-degraded { background: var(--nw-status-degraded); color: #1f1300; }
.bubble-critical { background: var(--nw-status-critical); }
.bubble-blocked  { background: var(--nw-status-blocked); }
.bubble-unknown  { background: var(--nw-status-unknown); }

/* A test that reads worse than the path as a whole: outlined, not filled, so
   it cannot be mistaken for the cell's verdict. */
.status-bubble.aside {
  background: transparent;
  box-shadow: inset 0 0 0 1.5px currentColor;
}
.bubble-degraded.aside { color: var(--nw-status-degraded-fg); }
.bubble-critical.aside { color: var(--nw-status-critical-fg); }
.bubble-blocked.aside  { color: var(--nw-status-blocked-fg); }

/* At-a-glance metric line: latency · loss of the worst probe */
.cell-metrics {
  display: flex;
  align-items: center;
  gap: 3px;
  font-size: 0.62rem;
  font-weight: 600;
  line-height: 1;
  white-space: nowrap;
  color: var(--nw-text-muted);
}

.cell-metrics i { font-size: 0.6rem; }
.cell-metrics .sep { opacity: 0.5; }

.cell-history {
  width: calc(100% - 8px);
  margin-top: 1px;
}

.metric-degraded { color: var(--nw-status-degraded-fg); }
.metric-critical { color: var(--nw-status-critical-fg); }
.metric-blocked  { color: var(--nw-status-blocked-fg); }

/* ---------- Compact ---------- */
.swatch {
  width: 100%;
  height: 100%;
  min-height: 22px;
  border-radius: var(--nw-radius-sm);
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.65rem;
  cursor: pointer;
  transition: transform 0.1s ease-out;
}

.swatch:hover { transform: scale(1.08); }

/* Healthy stays quiet so problems carry the visual weight */
.s-healthy  { background: color-mix(in srgb, var(--nw-status-healthy) 45%, transparent); }
.s-degraded { background: var(--nw-status-degraded); color: #1f1300; }
.s-critical { background: var(--nw-status-critical); color: #fff; }
.s-blocked  {
  background: repeating-linear-gradient(135deg,
    var(--nw-status-blocked) 0 3px,
    color-mix(in srgb, var(--nw-status-blocked) 55%, transparent) 3px 6px);
}
.s-unknown  { background: var(--nw-status-unknown-soft); }

/* ---------- Empty ---------- */
.matrix-cell-empty {
  display: flex;
  align-items: center;
  justify-content: center;
}

.no-data {
  color: var(--nw-text-subtle);
  font-size: 1rem;
}
</style>
