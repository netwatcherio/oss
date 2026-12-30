import { describe, it, expect } from 'vitest'
import { trafficSample, pingSample, sampleStatus, reversePathStatus, sampleText, sampleTitle, reverseLastRun } from './pathSamples'

describe('pathSamples', () => {
    it('reads a simulated-traffic result', () => {
        expect(trafficSample({ totalPackets: 200, lostPackets: 10, averageRTT: 24 }, 't')).toEqual({ successRate: 95, rtt: 24, lastRun: 't' })
        expect(trafficSample({ totalPackets: 0 }, 't')).toBeNull()
        expect(trafficSample(undefined, 't')).toBeNull()
    })

    it('reads a ping result, converting nanoseconds', () => {
        expect(pingSample({ packets_sent: 4, packets_recv: 3, avg_rtt: 18_500_000 }, 't')).toEqual({ successRate: 75, rtt: 18.5, lastRun: 't' })
        expect(pingSample({ packets_sent: 0 }, 't')).toBeNull()
    })

    it('grades a sample', () => {
        expect(sampleStatus({ successRate: 100, rtt: 20, lastRun: '' })).toBe('healthy')
        expect(sampleStatus({ successRate: 90, rtt: 20, lastRun: '' })).toBe('warning')
        expect(sampleStatus({ successRate: 100, rtt: 150, lastRun: '' })).toBe('warning')
        expect(sampleStatus({ successRate: 60, rtt: 20, lastRun: '' })).toBe('critical')
        expect(sampleStatus({ successRate: 100, rtt: 250, lastRun: '' })).toBe('critical')
        expect(sampleStatus(null)).toBe('unknown')
    })

    it('takes the worse direction for the path', () => {
        const good = { successRate: 100, rtt: 20, lastRun: '2026-01-01T00:00:00Z' }
        const bad = { successRate: 50, rtt: 20, lastRun: '2026-01-01T00:05:00Z' }
        expect(reversePathStatus({ inbound: good, outbound: bad })).toBe('critical')
        expect(reversePathStatus({ inbound: good, outbound: null })).toBe('healthy')
        expect(reversePathStatus({})).toBe('unknown')
        expect(reversePathStatus(undefined)).toBe('unknown')
        expect(reverseLastRun({ inbound: good, outbound: bad })).toBe(bad.lastRun)
        expect(reverseLastRun({})).toBeUndefined()
    })

    it('writes a sample as text', () => {
        expect(sampleText({ successRate: 100, rtt: 23.4, lastRun: '' })).toBe('100% · 23 ms')
        expect(sampleText({ successRate: 97.25, rtt: 0.4, lastRun: '' })).toBe('97.3% · 0 ms')
        expect(sampleTitle({ successRate: 97.25, rtt: 23.4, lastRun: '' })).toBe('97.3% of packets answered, 23 ms average round trip')
    })
})
