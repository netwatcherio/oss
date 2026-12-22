import { describe, it, expect } from 'vitest'
import {
    calculateMOS,
    getMosQuality,
    getMosColorClass,
    getMosColor,
    getMosQualityLabel,
    type MosQuality,
} from './mos'

const QUALITIES: MosQuality[] = ['excellent', 'good', 'fair', 'poor', 'bad']

describe('calculateMOS', () => {
    it('gives a near-max score on a perfect network', () => {
        const r = calculateMOS(0, 0, 0)
        // Only the fixed 10ms codec delay impairs it: R = 93.2 - 0.024*10.
        expect(r.rFactor).toBe(93)
        // ITU-T G.107 R→MOS: 1 + 0.035R + R(R-60)(100-R)·7e-6. Same coefficient
        // as the controller (internal/probe/analysis.go) and agent (probes/trafficsim.go),
        // so panel-computed and server-computed MOS agree.
        expect(r.mos).toBeCloseTo(4.40, 2)
        expect(r.quality).toBe('excellent')
    })

    it('matches a hand-computed mid-range point', () => {
        // eff = 50/2 + 2*5 + 10 = 45 → Id = 1.08; Ie = 30*ln(1.075) ≈ 2.17
        const r = calculateMOS(50, 5, 0.5)
        expect(r.rFactor).toBeCloseTo(90.0, 1)
        expect(r.mos).toBeCloseTo(4.34, 2)
        expect(r.quality).toBe('excellent')
    })

    it('rounds mos to 2dp and rFactor to 1dp', () => {
        const r = calculateMOS(123, 7, 1.3)
        expect(Number(r.mos.toFixed(2))).toBe(r.mos)
        expect(Number(r.rFactor.toFixed(1))).toBe(r.rFactor)
    })

    it('decreases monotonically as latency rises', () => {
        const scores = [0, 50, 100, 200, 300, 400, 600, 1000].map((l) => calculateMOS(l, 0, 0).mos)
        for (let i = 1; i < scores.length; i++) expect(scores[i]!).toBeLessThanOrEqual(scores[i - 1]!)
        expect(scores.at(-1)!).toBeLessThan(scores[0]!)
    })

    it('decreases monotonically as jitter rises', () => {
        const scores = [0, 5, 10, 30, 60, 100, 200].map((j) => calculateMOS(20, j, 0).mos)
        for (let i = 1; i < scores.length; i++) expect(scores[i]!).toBeLessThanOrEqual(scores[i - 1]!)
        expect(scores.at(-1)!).toBeLessThan(scores[0]!)
    })

    it('decreases monotonically as packet loss rises', () => {
        const scores = [0, 0.1, 1, 2, 5, 10, 25, 50, 100].map((p) => calculateMOS(20, 1, p).mos)
        for (let i = 1; i < scores.length; i++) expect(scores[i]!).toBeLessThanOrEqual(scores[i - 1]!)
        expect(scores.at(-1)!).toBeLessThan(scores[0]!)
    })

    it('applies the steeper delay impairment above 177.3ms effective one-way delay', () => {
        // eff just below / above the knee; slope jumps from 0.024 to 0.134 per ms
        const below = calculateMOS(2 * (177 - 10), 0, 0).rFactor
        const above = calculateMOS(2 * (277 - 10), 0, 0).rFactor
        expect(below - above).toBeGreaterThan(100 * 0.024 + 1)
    })

    it('stays within [1, 4.5] and R within [0, 100] for extreme inputs', () => {
        const cases: [number, number, number][] = [
            [0, 0, 0],
            [10_000, 5_000, 100],
            [1e9, 1e9, 1e9],
            [-100, -50, -10],
        ]
        for (const [l, j, p] of cases) {
            const r = calculateMOS(l, j, p)
            expect(r.mos).toBeGreaterThanOrEqual(1)
            expect(r.mos).toBeLessThanOrEqual(4.5)
            expect(r.rFactor).toBeGreaterThanOrEqual(0)
            expect(r.rFactor).toBeLessThanOrEqual(100)
        }
    })

    it('floors to MOS 1.0 / bad on a terrible network', () => {
        const r = calculateMOS(10_000, 5_000, 100)
        expect(r.rFactor).toBe(0)
        expect(r.mos).toBe(1)
        expect(r.quality).toBe('bad')
    })

    it('treats negative inputs as zero', () => {
        expect(calculateMOS(-100, -5, -3)).toEqual(calculateMOS(0, 0, 0))
    })

    it('clamps loss above 100% to 100%', () => {
        expect(calculateMOS(20, 1, 250)).toEqual(calculateMOS(20, 1, 100))
    })

    it('quality is consistent with getMosQuality(mos)', () => {
        for (const [l, j, p] of [[0, 0, 0], [150, 20, 1], [300, 40, 3], [500, 80, 10]] as const) {
            const r = calculateMOS(l, j, p)
            expect(r.quality).toBe(getMosQuality(r.mos))
        }
    })
})

describe('getMosQuality', () => {
    it.each([
        [4.5, 'excellent'],
        [4.3, 'excellent'],
        [4.29, 'good'],
        [4.0, 'good'],
        [3.99, 'fair'],
        [3.6, 'fair'],
        [3.59, 'poor'],
        [3.1, 'poor'],
        [3.09, 'bad'],
        [1.0, 'bad'],
        [0, 'bad'],
    ] as const)('mos %s → %s', (mos, q) => {
        expect(getMosQuality(mos)).toBe(q)
    })
})

describe('quality presentation helpers', () => {
    it.each(QUALITIES)('%s has a class, hex colour and label', (q) => {
        expect(getMosColorClass(q)).toBe(`mos-${q}`)
        expect(getMosColor(q)).toMatch(/^#[0-9a-f]{6}$/i)
        expect(getMosQualityLabel(q)).toBe(q.charAt(0).toUpperCase() + q.slice(1))
    })

    it('uses a distinct colour per quality', () => {
        const colours = QUALITIES.map(getMosColor)
        expect(new Set(colours).size).toBe(colours.length)
    })
})
