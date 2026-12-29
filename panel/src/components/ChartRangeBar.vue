<script lang="ts" setup>
import { computed } from 'vue'
import { MAX_SPAN_MS, MIN_SPAN_MS, endsNow, panRange, resolutionLabel, zoomRange, type TimeRange } from '@/utils/timeRange'

const props = defineProps<{
  range: TimeRange
  /** Bucket size of the data on screen; 0 means every result. */
  bucketSec: number
  /** True while data for the range is still arriving. */
  loading?: boolean
  /** Whether there is an earlier range to step back to. */
  canGoBack?: boolean
}>()

const emit = defineEmits<{
  (e: 'change', range: TimeRange): void
  (e: 'back'): void
}>()

const span = computed(() => props.range[1].getTime() - props.range[0].getTime())
const atNow = computed(() => endsNow(props.range))
const mac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent)
const zoomKey = mac ? '⌘' : 'Ctrl'

function pan(share: number) { emit('change', panRange(props.range, share)) }
function zoom(factor: number) { emit('change', zoomRange(props.range, factor, 0.5)) }
function toNow() {
  const now = Date.now()
  emit('change', [new Date(now - span.value), new Date(now)])
}
</script>

<template>
  <div class="range-bar" role="group" aria-label="Chart time range">
    <div class="rb-buttons">
      <button type="button" class="rb-btn" :disabled="!canGoBack" title="Back to the previous range" @click="emit('back')">
        <i class="bi bi-arrow-counterclockwise" aria-hidden="true"></i><span>Back</span>
      </button>
      <span class="rb-sep" aria-hidden="true"></span>
      <button type="button" class="rb-btn rb-icon" title="Earlier" aria-label="Move earlier" @click="pan(-0.5)"><i class="bi bi-chevron-left" aria-hidden="true"></i></button>
      <button type="button" class="rb-btn rb-icon" title="Later" aria-label="Move later" :disabled="atNow" @click="pan(0.5)"><i class="bi bi-chevron-right" aria-hidden="true"></i></button>
      <button type="button" class="rb-btn" :disabled="atNow" title="Move the range to end at the present" @click="toNow">Now</button>
      <span class="rb-sep" aria-hidden="true"></span>
      <button type="button" class="rb-btn rb-icon" title="Zoom in" aria-label="Zoom in" :disabled="span <= MIN_SPAN_MS" @click="zoom(0.5)"><i class="bi bi-zoom-in" aria-hidden="true"></i></button>
      <button type="button" class="rb-btn rb-icon" title="Zoom out" aria-label="Zoom out" :disabled="span >= MAX_SPAN_MS" @click="zoom(2)"><i class="bi bi-zoom-out" aria-hidden="true"></i></button>
    </div>
    <p class="rb-note" aria-live="polite">
      <span class="rb-res" :class="{ 'rb-res--loading': loading }">{{ loading ? 'Loading this range…' : `${resolutionLabel(bucketSec)}.` }}</span>
      <span class="rb-hint">Drag across a chart to zoom in. Hold {{ zoomKey }} and scroll to zoom, Shift and scroll to move.</span>
    </p>
  </div>
</template>

<style scoped>
.range-bar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 16px; margin: 0 0 12px; }
.rb-buttons { display: inline-flex; align-items: center; gap: 4px; }
.rb-btn {
  display: inline-flex; align-items: center; gap: 6px; height: 30px; padding: 0 10px; font-size: 12px; font-weight: 600;
  border: 1px solid var(--nw-border); border-radius: 6px; background: var(--nw-surface); color: var(--nw-text); cursor: pointer;
}
.rb-icon { width: 30px; padding: 0; justify-content: center; }
.rb-btn:hover:not(:disabled) { background: var(--nw-surface-sunken); border-color: var(--nw-border-strong); }
.rb-btn:disabled { color: var(--nw-text-subtle); cursor: default; }
.rb-btn:focus-visible { outline: 2px solid var(--nw-accent); outline-offset: 2px; }
.rb-sep { width: 1px; height: 18px; margin: 0 4px; background: var(--nw-border); }
.rb-note { margin: 0; font-size: 12px; line-height: 1.45; color: var(--nw-text-muted); display: flex; flex-wrap: wrap; gap: 0 10px; }
.rb-res { font-weight: 600; color: var(--nw-text); }
.rb-res--loading { color: var(--nw-text-muted); }
@media (max-width: 760px) {
  .rb-hint { display: none; }
}
</style>
