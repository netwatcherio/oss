<script lang="ts" setup>
import { computed } from 'vue'
import type { MatrixHistoryBucket } from '@/types'
import { STATUS_LABEL, type LinkStatus } from '@/utils/status'

const props = defineProps<{
  history: MatrixHistoryBucket[]
  /** 'cell' = thin bar inside a matrix cell; 'large' = popover strip with time labels */
  size?: 'cell' | 'large'
  /** Needed for per-bucket timestamps and axis labels in the large strip */
  start?: string
  bucketSec?: number
}>()

const isLarge = computed(() => props.size === 'large')

function bucketTime(i: number): Date | null {
  if (!props.start || !props.bucketSec) return null
  return new Date(new Date(props.start).getTime() + i * props.bucketSec * 1000)
}

function fmtTime(d: Date): string {
  return d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
}

function bucketTitle(b: MatrixHistoryBucket, i: number): string {
  const t = bucketTime(i)
  const when = t ? `${fmtTime(t)} · ` : ''
  if (!b.s) return `${when}no samples`
  return `${when}${STATUS_LABEL[b.s as LinkStatus]} · ${b.l.toFixed(1)}ms · ${b.p.toFixed(1)}% loss`
}

const spanLabel = computed(() => {
  if (!props.bucketSec) return ''
  const mins = Math.round((props.history.length * props.bucketSec) / 60)
  return mins >= 120 ? `${Math.round(mins / 60)}h ago` : `${mins}m ago`
})

const summary = computed(() => {
  const known = props.history.filter(b => b.s)
  const bad = known.filter(b => b.s === 'critical' || b.s === 'degraded').length
  return `${known.length} of ${props.history.length} intervals with data, ${bad} with issues`
})
</script>

<template>
  <div class="history-strip" :class="isLarge ? 'large' : 'cell'" role="img" :aria-label="summary">
    <div class="bars">
      <span
        v-for="(b, i) in history"
        :key="i"
        class="bar"
        :class="b.s ? `h-${b.s}` : 'h-empty'"
        :title="isLarge ? bucketTitle(b, i) : undefined"
      ></span>
    </div>
    <div v-if="isLarge && spanLabel" class="axis nw-num">
      <span>{{ spanLabel }}</span>
      <span>now</span>
    </div>
  </div>
</template>

<style scoped>
.history-strip { width: 100%; }

.bars {
  display: flex;
  gap: 1px;
  width: 100%;
}

.bar {
  flex: 1 1 0;
  min-width: 1px;
}

.cell .bars { height: 4px; border-radius: 2px; overflow: hidden; }
.large .bars { height: 18px; gap: 2px; }
.large .bar { border-radius: 2px; cursor: default; transition: transform 0.1s ease-out; }
.large .bar:hover { transform: scaleY(1.2); }

/* Healthy stays muted so problems carry the weight */
.h-healthy  { background: color-mix(in srgb, var(--nw-status-healthy) 55%, transparent); }
.h-degraded { background: var(--nw-status-degraded); }
.h-critical { background: var(--nw-status-critical); }
.h-blocked  { background: var(--nw-status-blocked); }
.h-unknown  { background: var(--nw-status-unknown); }
.h-empty    { background: var(--nw-surface-active); }

.axis {
  display: flex;
  justify-content: space-between;
  margin-top: 4px;
  font-size: 0.66rem;
  color: var(--nw-text-subtle);
}
</style>
