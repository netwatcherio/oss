import { describe, expect, it } from 'vitest'
import { bucketSecFor, clampRange, endsNow, MIN_SPAN_MS, panRange, planLoad, resolutionLabel, sameRange, spanLabel, zoomRange, type TimeRange } from './timeRange'

const T0 = Date.UTC(2026, 0, 10, 12, 0, 0)
const h = (n: number) => n * 3600_000
const range = (fromMs: number, toMs: number): TimeRange => [new Date(fromMs), new Date(toMs)]

describe('bucketSecFor', () => {
  it('picks the smallest step that keeps a range near 500 points', () => {
    const b = (ms: number) => bucketSecFor(new Date(T0 - ms), new Date(T0))
    expect(b(45_000)).toBe(0)
    expect(b(h(1))).toBe(10)
    expect(b(h(3))).toBe(30)
    expect(b(h(24))).toBe(300)
    expect(b(h(24 * 7))).toBe(1800)
    expect(b(h(24 * 30))).toBe(7200)
    expect(b(h(24 * 365))).toBe(64800)
  })
})

describe('planLoad', () => {
  const loaded = { fromMs: T0 - h(24), toMs: T0, bucketSec: 300 }

  it('fetches everything again when the range needs different buckets', () => {
    // Zooming in to an hour inside loaded data still needs finer buckets.
    expect(planLoad(loaded, new Date(T0 - h(6)), new Date(T0 - h(5)))).toBe('replace')
    expect(planLoad(loaded, new Date(T0 - h(24 * 7)), new Date(T0))).toBe('replace')
    expect(planLoad(null, new Date(T0 - h(1)), new Date(T0))).toBe('replace')
  })

  it('only fills the edges when the bucket size is unchanged', () => {
    expect(planLoad(loaded, new Date(T0 - h(30)), new Date(T0 - h(6)))).toBe('fill')
    expect(planLoad(loaded, new Date(T0 - h(22)), new Date(T0 - h(1)))).toBe('none')
    // A range that starts mid-bucket is still covered.
    expect(planLoad(loaded, new Date(T0 - h(24) - 120_000), new Date(T0))).toBe('none')
  })
})

describe('zoom and pan', () => {
  const r = range(T0 - h(4), T0 - h(2))

  it('zooms around the instant under the pointer', () => {
    const z = zoomRange(r, 0.5, 0.25, T0)
    const pivot = r[0].getTime() + h(2) * 0.25
    expect(z[1].getTime() - z[0].getTime()).toBe(h(1))
    expect(z[0].getTime() + h(1) * 0.25).toBe(pivot)
  })

  it('does not zoom in past a minute or out past now', () => {
    const tiny = zoomRange(range(T0 - 90_000, T0 - 30_000), 0.1, 0.5, T0)
    expect(tiny[1].getTime() - tiny[0].getTime()).toBe(MIN_SPAN_MS)
    const out = zoomRange(range(T0 - h(1), T0), 4, 0.5, T0)
    expect(out[1].getTime()).toBe(T0)
    expect(out[1].getTime() - out[0].getTime()).toBe(h(4))
  })

  it('pans by a share of the width and stops at now', () => {
    expect(panRange(r, -0.5, T0).map(d => d.getTime())).toEqual([T0 - h(5), T0 - h(3)])
    expect(panRange(r, 5, T0).map(d => d.getTime())).toEqual([T0 - h(2), T0])
  })

  it('clamps a range that is too short or ends in the future', () => {
    const c = clampRange(T0 - 10_000, T0 + h(1), T0)
    expect(c[1].getTime()).toBe(T0)
    const short = clampRange(T0 - h(1), T0 - h(1) + 5_000, T0)
    expect(short[1].getTime() - short[0].getTime()).toBe(MIN_SPAN_MS)
  })
})

describe('labels', () => {
  it('says what a point stands for', () => {
    expect(resolutionLabel(0)).toBe('Every result is shown as measured')
    expect(resolutionLabel(300)).toBe('Each point is a 5-minute average')
    expect(spanLabel(3600)).toBe('1 hour')
    expect(spanLabel(30)).toBe('30 seconds')
    expect(spanLabel(5400)).toBe('1.5 hours')
  })
  it('compares ranges and spots a live one', () => {
    expect(sameRange(range(T0, T0 + 5000), range(T0 + 400, T0 + 5400))).toBe(true)
    expect(sameRange(range(T0, T0 + 5000), null)).toBe(false)
    expect(endsNow(range(T0 - h(1), T0 - 60_000), T0)).toBe(true)
    expect(endsNow(range(T0 - h(3), T0 - h(1)), T0)).toBe(false)
  })
})
