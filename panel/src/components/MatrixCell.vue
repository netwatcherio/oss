<script lang="ts" setup>
import { computed } from 'vue'
import type { ConnectivityMatrixEntry } from '@/types'

const props = defineProps<{
  entry?: ConnectivityMatrixEntry
}>()

// Status severity (higher = worse) for picking the headline probe
const severity: Record<string, number> = { healthy: 0, unknown: 1, blocked: 1, degraded: 2, critical: 3 }

// The worst-status probe drives the at-a-glance readout and cell tint.
// Prefer the backend-computed summary fields; fall back to deriving them.
const worstProbe = computed(() => {
  const probes = props.entry?.probe_status
  if (!probes || probes.length === 0) return null
  if (props.entry?.worst_status) {
    return probes.find(p => p.status === props.entry?.worst_status) ?? probes[0]
  }
  return probes.reduce((a, b) => (severity[b.status] ?? 0) > (severity[a.status] ?? 0) ? b : a)
})

const cellStatus = computed(() => props.entry?.worst_status ?? worstProbe.value?.status ?? '')

// Compact readout shown under the bubbles, e.g. "42ms · 3%"
const metricText = computed(() => {
  const p = worstProbe.value
  if (!p) return ''
  const latency = props.entry?.best_latency ?? p.avg_latency ?? 0
  const loss = props.entry?.worst_loss ?? p.packet_loss ?? 0
  return `${Math.round(latency)}ms · ${Math.round(loss)}%`
})

// Get status class for a probe
function getStatusClass(status: string): string {
  return `bubble-${status}`
}

// Get probe type abbreviation for tooltip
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
  <div class="matrix-cell-content" v-if="entry && entry.probe_status.length > 0" :class="`tint-${cellStatus}`">
    <div class="status-bubbles">
      <span 
        v-for="probe in entry.probe_status" 
        :key="probe.type"
        class="status-bubble"
        :class="getStatusClass(probe.status)"
        :title="`${probe.type}: ${probe.avg_latency?.toFixed(1) || 0}ms, ${probe.packet_loss?.toFixed(1) || 0}% loss`"
      >
        {{ getProbeAbbrev(probe.type) }}
      </span>
    </div>
    <div class="cell-metrics" :class="`metric-${cellStatus}`">{{ metricText }}</div>
  </div>
  <div class="matrix-cell-empty" v-else>
    <span class="no-data">—</span>
  </div>
</template>

<style scoped>
.matrix-cell-content {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 2px;
  width: 100%;
  height: 100%;
  padding: 0.125rem;
  border-radius: 6px;
}

/* Problem-first tinting: issues stand out in a large grid */
.tint-critical {
  background: rgba(239, 68, 68, 0.12);
}

.tint-degraded {
  background: rgba(245, 158, 11, 0.10);
}

.status-bubbles {
  display: flex;
  gap: 4px;
}

.status-bubble {
  width: 22px;
  height: 22px;
  border-radius: 50%;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: 0.65rem;
  font-weight: 600;
  color: white;
  cursor: pointer;
  transition: transform 0.15s, box-shadow 0.15s;
}

.status-bubble:hover {
  transform: scale(1.15);
  box-shadow: 0 2px 8px rgba(0, 0, 0, 0.2);
}

.bubble-healthy {
  background: linear-gradient(135deg, #10b981, #059669);
}

.bubble-degraded {
  background: linear-gradient(135deg, #f59e0b, #d97706);
}

.bubble-critical {
  background: linear-gradient(135deg, #ef4444, #dc2626);
}

.bubble-unknown {
  background: linear-gradient(135deg, #9ca3af, #6b7280);
}

.bubble-blocked {
  background: linear-gradient(135deg, #9ca3af, #6b7280);
}

/* At-a-glance metric line: latency · loss of the worst probe */
.cell-metrics {
  font-size: 0.6rem;
  font-weight: 600;
  line-height: 1;
  white-space: nowrap;
  letter-spacing: -0.1px;
}

.metric-healthy { color: var(--bs-success, #059669); }
.metric-degraded { color: var(--bs-warning, #d97706); }
.metric-critical { color: var(--bs-danger, #dc2626); }
.metric-unknown, .metric-blocked { color: var(--bs-secondary-color, #6b7280); }

.matrix-cell-empty {
  display: flex;
  align-items: center;
  justify-content: center;
}

.no-data {
  color: var(--bs-secondary-color, #9ca3af);
  font-size: 1rem;
}
</style>
