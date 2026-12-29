// Time-range arithmetic for the probe charts: which bucket size a range is
// loaded at, when a new range needs different buckets, and how zooming and
// panning move a range.

export type TimeRange = [Date, Date]

/** Bucket sizes the controller aggregates to, in seconds. */
export const BUCKET_STEPS = [10, 30, 60, 120, 300, 600, 1800, 3600, 7200, 14400, 21600] as const

/** About this many points are drawn across a range. */
export const TARGET_POINTS = 500

/** A range cannot be narrower than this. */
export const MIN_SPAN_MS = 60_000
/** Nor wider than this. */
export const MAX_SPAN_MS = 90 * 24 * 60 * 60_000

/**
 * The bucket size for a range, aiming at TARGET_POINTS points. 0 means the
 * range is short enough to show every result as it was measured.
 */
export function bucketSecFor(from: Date, to: Date): number {
  const rangeSec = Math.max(0, (to.getTime() - from.getTime()) / 1000)
  if (rangeSec <= 60) return 0
  const ideal = Math.ceil(rangeSec / TARGET_POINTS)
  for (const step of BUCKET_STEPS) if (ideal <= step) return step
  const last = BUCKET_STEPS[BUCKET_STEPS.length - 1]!
  return Math.ceil(ideal / last) * last
}

/** "5 minutes", "1 hour", "30 seconds". */
export function spanLabel(sec: number): string {
  const unit = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`
  if (sec < 60) return unit(Math.round(sec), 'second')
  if (sec < 3600) return unit(Math.round(sec / 60), 'minute')
  if (sec < 86400) return unit(Math.round((sec / 3600) * 10) / 10, 'hour')
  return unit(Math.round((sec / 86400) * 10) / 10, 'day')
}

/** "5-minute", "1-hour", "30-second": a bucket size used as an adjective. */
export function bucketAdjective(sec: number): string {
  if (sec < 60) return `${Math.round(sec)}-second`
  if (sec < 3600) return `${Math.round(sec / 60)}-minute`
  if (sec < 86400) return `${Math.round((sec / 3600) * 10) / 10}-hour`
  return `${Math.round((sec / 86400) * 10) / 10}-day`
}

/** What one point on the charts stands for at this bucket size. */
export function resolutionLabel(bucketSec: number): string {
  return bucketSec > 0 ? `Each point is a ${bucketAdjective(bucketSec)} average` : 'Every result is shown as measured'
}

export interface LoadedWindow { fromMs: number; toMs: number; bucketSec: number }

/**
 * How to bring the loaded data in line with a new range.
 *  - replace: the range needs a different bucket size, so everything is
 *    fetched again at that size. Mixing sizes draws a line whose detail
 *    changes halfway across.
 *  - fill: same bucket size, but the range reaches past what is loaded.
 *  - none: the loaded data already covers it.
 */
export function planLoad(loaded: LoadedWindow | null, from: Date, to: Date): 'replace' | 'fill' | 'none' {
  if (!loaded) return 'replace'
  if (bucketSecFor(from, to) !== loaded.bucketSec) return 'replace'
  // A bucket of slack: a range that starts mid-bucket is still covered.
  const slack = Math.max(loaded.bucketSec, 1) * 1000
  if (from.getTime() < loaded.fromMs - slack || to.getTime() > loaded.toMs + slack) return 'fill'
  return 'none'
}

/** Keeps a range inside the span limits and out of the future. */
export function clampRange(fromMs: number, toMs: number, nowMs = Date.now()): TimeRange {
  let span = Math.min(MAX_SPAN_MS, Math.max(MIN_SPAN_MS, toMs - fromMs))
  let to = toMs
  if (to - span < fromMs && toMs - fromMs < MIN_SPAN_MS) {
    // Widened to the minimum: grow around the middle.
    const mid = (fromMs + toMs) / 2
    to = mid + span / 2
  }
  if (to > nowMs) to = nowMs
  span = Math.min(span, MAX_SPAN_MS)
  return [new Date(to - span), new Date(to)]
}

/**
 * Zooms by `factor` (below 1 zooms in) keeping the instant under `anchor`
 * (0 = left edge, 1 = right edge) where it is.
 */
export function zoomRange(range: TimeRange, factor: number, anchor = 0.5, nowMs = Date.now()): TimeRange {
  const [from, to] = [range[0].getTime(), range[1].getTime()]
  const span = to - from
  const next = Math.min(MAX_SPAN_MS, Math.max(MIN_SPAN_MS, span * factor))
  const a = Math.min(1, Math.max(0, anchor))
  const pivot = from + span * a
  let nFrom = pivot - next * a
  let nTo = nFrom + next
  if (nTo > nowMs) {
    nTo = nowMs
    nFrom = nTo - next
  }
  return [new Date(nFrom), new Date(nTo)]
}

/** Moves a range by a share of its own width; negative goes back in time. */
export function panRange(range: TimeRange, share: number, nowMs = Date.now()): TimeRange {
  const [from, to] = [range[0].getTime(), range[1].getTime()]
  const span = to - from
  let nTo = to + span * share
  if (nTo > nowMs) nTo = nowMs
  return [new Date(nTo - span), new Date(nTo)]
}

/** True when the range ends close enough to now to count as live. */
export function endsNow(range: TimeRange, nowMs = Date.now()): boolean {
  return nowMs - range[1].getTime() < 5 * 60_000
}

export function sameRange(a: TimeRange | null, b: TimeRange | null): boolean {
  if (!a || !b) return a === b
  return Math.abs(a[0].getTime() - b[0].getTime()) < 1000 && Math.abs(a[1].getTime() - b[1].getTime()) < 1000
}

/** "Dec 29, 10:00 – 12:30" or, across days, "Dec 28, 22:00 – Dec 29, 02:00". */
export function rangeLabel(range: TimeRange): string {
  const day: Intl.DateTimeFormatOptions = { month: 'short', day: 'numeric' }
  const time: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', hour12: false }
  const [a, b] = range
  const sameDay = a.toDateString() === b.toDateString()
  const left = `${a.toLocaleDateString(undefined, day)}, ${a.toLocaleTimeString(undefined, time)}`
  const right = sameDay ? b.toLocaleTimeString(undefined, time) : `${b.toLocaleDateString(undefined, day)}, ${b.toLocaleTimeString(undefined, time)}`
  return `${left} – ${right}`
}

/**
 * X-axis limits that pin a chart to the selected range, so every chart on
 * the page shows the same window. The right edge stretches to the newest
 * point, which in a live view arrives after the range was chosen.
 */
export function axisLimits(range: TimeRange | null | undefined, lastPointMs?: number): { min?: number; max?: number } {
  if (!range || !range[0] || !range[1]) return {}
  const min = new Date(range[0]).getTime()
  let max = new Date(range[1]).getTime()
  if (!Number.isFinite(min) || !Number.isFinite(max) || max <= min) return {}
  if (lastPointMs && Number.isFinite(lastPointMs) && lastPointMs > max) max = lastPointMs
  return { min, max }
}

/** Toolbar for a chart whose range is driven from the page: drag-select and download only. */
export const RANGE_CHART_TOOLS = { download: true, selection: false, zoom: true, zoomin: false, zoomout: false, pan: false, reset: false } as const
