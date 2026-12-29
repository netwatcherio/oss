// Deliberate zoom and pan for a time chart. A plain scroll over the chart
// scrolls the page, as it should: zooming needs Ctrl or ⌘ held, panning needs
// Shift (or a sideways swipe). Steps are gathered and reported once the
// gesture pauses, so one swipe is one reload, not thirty.

import { onBeforeUnmount, onMounted, ref, watch, type Ref } from 'vue'
import { panRange, rangeLabel, zoomRange, type TimeRange } from '@/utils/timeRange'

const COMMIT_AFTER_MS = 220

export interface ChartRangeGestures {
  /** The range the gesture is heading to, while it is still in progress. */
  pending: Ref<TimeRange | null>
  pendingLabel: Ref<string>
}

export function useChartRangeGestures(
  el: Ref<HTMLElement | null>,
  currentRange: () => TimeRange | null | undefined,
  commit: (range: TimeRange) => void,
): ChartRangeGestures {
  const pending = ref<TimeRange | null>(null)
  const pendingLabel = ref('')
  let timer: ReturnType<typeof setTimeout> | null = null

  // Where the pointer is across the plot, 0 at its left edge and 1 at its right.
  function anchorOf(evt: WheelEvent): number {
    const host = el.value
    const plot = host?.querySelector('.apexcharts-grid') as Element | null
    const box = (plot ?? host)?.getBoundingClientRect()
    if (!box || box.width <= 0) return 0.5
    return Math.min(1, Math.max(0, (evt.clientX - box.left) / box.width))
  }

  function flush() {
    timer = null
    const next = pending.value
    pending.value = null
    pendingLabel.value = ''
    if (next) commit(next)
  }

  function onWheel(evt: WheelEvent) {
    const base = pending.value ?? currentRange()
    if (!base || !base[0] || !base[1]) return
    const sideways = Math.abs(evt.deltaX) > Math.abs(evt.deltaY)
    const zooming = evt.ctrlKey || evt.metaKey
    const panning = !zooming && (evt.shiftKey || sideways)
    if (!zooming && !panning) return // an ordinary scroll: leave it to the page

    evt.preventDefault()
    const delta = sideways && !zooming ? evt.deltaX : evt.deltaY || evt.deltaX
    // Line-mode wheels report small numbers; pixel-mode trackpads large ones.
    const px = evt.deltaMode === 1 ? delta * 16 : delta
    let next: TimeRange
    if (zooming) {
      // Pinch gestures arrive as small ctrl+wheel deltas, so they scale faster.
      const k = evt.ctrlKey && Math.abs(px) < 20 ? 0.012 : 0.0018
      next = zoomRange(base as TimeRange, Math.exp(Math.max(-0.6, Math.min(0.6, px * k))), anchorOf(evt))
    } else {
      next = panRange(base as TimeRange, Math.max(-0.5, Math.min(0.5, px / 900)))
    }
    pending.value = next
    pendingLabel.value = rangeLabel(next)
    if (timer) clearTimeout(timer)
    timer = setTimeout(flush, COMMIT_AFTER_MS)
  }

  let bound: HTMLElement | null = null
  function bind(target: HTMLElement | null) {
    if (bound) bound.removeEventListener('wheel', onWheel)
    bound = target
    // Not passive: the page must not scroll while a zoom is in progress.
    if (bound) bound.addEventListener('wheel', onWheel, { passive: false })
  }

  onMounted(() => bind(el.value))
  watch(el, bind)
  onBeforeUnmount(() => {
    bind(null)
    if (timer) clearTimeout(timer)
  })

  return { pending, pendingLabel }
}
