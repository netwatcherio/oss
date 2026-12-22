import { describe, it, expect, beforeEach, afterEach, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { mount } from '@vue/test-utils'
import { useAgentStatus, getAgentStatusStandalone, agentLastSeen, type AgentStatusConfig, type AgentStatusResult } from './useAgentStatus'
import type { Agent } from '@/types'

const NOW = new Date('2026-06-01T12:00:00Z')
const minsAgo = (m: number) => new Date(NOW.getTime() - m * 60_000).toISOString()
const agent = (updated_at: string | undefined) => ({ id: 1, name: 'a', updated_at }) as unknown as Agent

/** Runs the composable inside a real component so lifecycle hooks fire. */
function withSetup(config?: AgentStatusConfig) {
    let result!: AgentStatusResult
    const wrapper = mount(
        defineComponent({
            setup() {
                result = useAgentStatus(config)
                return () => h('div')
            },
        }),
    )
    return { result, wrapper }
}

describe('useAgentStatus', () => {
    beforeEach(() => {
        vi.useFakeTimers()
        vi.setSystemTime(NOW)
    })
    afterEach(() => {
        vi.useRealTimers()
    })

    describe('getAgentStatus thresholds (defaults: online ≤2m, stale ≤5m)', () => {
        it.each([
            [0, 'online'],
            [1.99, 'online'],
            [2, 'online'],
            [2.01, 'stale'],
            [5, 'stale'],
            [5.01, 'offline'],
            [60 * 24, 'offline'],
        ] as const)('%s minutes ago → %s', (m, tier) => {
            const { result } = withSetup()
            expect(result.getAgentStatus(agent(minsAgo(m)))).toBe(tier)
        })

        it('treats a missing updated_at as offline', () => {
            const { result } = withSetup()
            expect(result.getAgentStatus(agent(undefined))).toBe('offline')
            expect(result.isOnline(agent(undefined))).toBe(false)
        })

        it('treats a future timestamp (clock skew) as online', () => {
            const { result } = withSetup()
            expect(result.getAgentStatus(agent(minsAgo(-10)))).toBe('online')
        })

        it('respects custom thresholds', () => {
            const { result } = withSetup({ onlineThresholdMinutes: 10, staleThresholdMinutes: 30 })
            expect(result.getAgentStatus(agent(minsAgo(9)))).toBe('online')
            expect(result.getAgentStatus(agent(minsAgo(20)))).toBe('stale')
            expect(result.getAgentStatus(agent(minsAgo(31)))).toBe('offline')
        })
    })

    it('ticks `now` on the update interval so statuses age while mounted', () => {
        const { result } = withSetup({ updateIntervalMs: 1000 })
        const a = agent(minsAgo(1.5))
        expect(result.getAgentStatus(a)).toBe('online')
        vi.advanceTimersByTime(60_000)
        expect(result.now.value.getTime()).toBe(NOW.getTime() + 60_000)
        expect(result.getAgentStatus(a)).toBe('stale')
    })

    it('stops ticking after unmount', () => {
        const { result, wrapper } = withSetup({ updateIntervalMs: 1000 })
        wrapper.unmount()
        const before = result.now.value.getTime()
        vi.advanceTimersByTime(10_000)
        expect(result.now.value.getTime()).toBe(before)
    })

    describe('getLastSeenText', () => {
        it.each([
            [undefined, 'Never'],
            [minsAgo(0.5), 'Just now'],
            [minsAgo(1), '1m ago'],
            [minsAgo(59), '59m ago'],
            [minsAgo(60), '1h ago'],
            [minsAgo(23 * 60 + 59), '23h ago'],
            [minsAgo(24 * 60), '1d ago'],
            [minsAgo(3 * 24 * 60), '3d ago'],
        ])('%s → %s', (ts, text) => {
            const { result } = withSetup()
            expect(result.getLastSeenText(agent(ts))).toBe(text)
        })

        it('renders future timestamps as "Just now"', () => {
            const { result } = withSetup()
            expect(result.getLastSeenText(agent(minsAgo(-30)))).toBe('Just now')
        })
    })

    it('maps every tier to a colour, icon and label', () => {
        const { result } = withSetup()
        expect(['online', 'stale', 'offline'].map((t) => result.getStatusColor(t as any))).toEqual([
            'text-success',
            'text-warning',
            'text-danger',
        ])
        expect(['online', 'stale', 'offline'].map((t) => result.getStatusLabel(t as any))).toEqual([
            'Online',
            'Stale',
            'Offline',
        ])
        for (const t of ['online', 'stale', 'offline'] as const) {
            expect(result.getStatusIcon(t)).toContain(result.getStatusColor(t))
            expect(result.getStatusIcon(t)).toMatch(/^bi bi-/)
        }
    })

    it('setLive(true) auto-resets after 2s, and re-arms on repeated calls', () => {
        const { result } = withSetup()
        expect(result.isLive.value).toBe(false)
        result.setLive(true)
        expect(result.isLive.value).toBe(true)
        vi.advanceTimersByTime(1500)
        result.setLive(true)
        vi.advanceTimersByTime(1500)
        expect(result.isLive.value).toBe(true)
        vi.advanceTimersByTime(600)
        expect(result.isLive.value).toBe(false)
    })

    it('setLive(false) clears immediately', () => {
        const { result } = withSetup()
        result.setLive(true)
        result.setLive(false)
        expect(result.isLive.value).toBe(false)
    })
})

describe('getAgentStatusStandalone', () => {
    it('agrees with the composable thresholds', () => {
        expect(getAgentStatusStandalone(agent(minsAgo(2)), NOW)).toBe('online')
        expect(getAgentStatusStandalone(agent(minsAgo(3)), NOW)).toBe('stale')
        expect(getAgentStatusStandalone(agent(minsAgo(6)), NOW)).toBe('offline')
        expect(getAgentStatusStandalone(agent(undefined), NOW)).toBe('offline')
    })

    it('accepts custom thresholds', () => {
        expect(getAgentStatusStandalone(agent(minsAgo(3)), NOW, { onlineThresholdMinutes: 5 })).toBe('online')
    })

    it('defaults `now` to the current time', () => {
        vi.useFakeTimers()
        vi.setSystemTime(NOW)
        expect(getAgentStatusStandalone(agent(minsAgo(1)))).toBe('online')
        vi.useRealTimers()
    })
})

describe('agentLastSeen (heartbeat, not edits)', () => {
    const GO_ZERO_UTC = '0001-01-01T00:00:00Z'
    // What the controller actually sends for a zero time in a non-UTC zone.
    const GO_ZERO_LOCAL = '0000-12-31T15:47:32-08:12'
    const a = (last_seen_at: string | undefined, updated_at: string) =>
        ({ id: 2, name: 'b', last_seen_at, updated_at }) as unknown as Agent

    beforeEach(() => {
        vi.useFakeTimers()
        vi.setSystemTime(NOW)
    })
    afterEach(() => vi.useRealTimers())

    it('prefers last_seen_at over updated_at', () => {
        expect(agentLastSeen(a(minsAgo(30), minsAgo(0)))?.toISOString()).toBe(minsAgo(30))
    })

    it.each([GO_ZERO_UTC, GO_ZERO_LOCAL, ''])('treats %j as never seen', zero => {
        expect(agentLastSeen(a(zero, minsAgo(0)))).toBeNull()
    })

    it('falls back to updated_at only when last_seen_at is absent', () => {
        expect(agentLastSeen({ updated_at: minsAgo(1) } as Agent)?.toISOString()).toBe(minsAgo(1))
    })

    it('a just-edited, never-connected agent is offline and "Never" seen', () => {
        const edited = a(GO_ZERO_LOCAL, minsAgo(0))
        expect(getAgentStatusStandalone(edited, NOW)).toBe('offline')
        const { result } = withSetup()
        expect(result.getAgentStatus(edited)).toBe('offline')
        expect(result.getLastSeenText(edited)).toBe('Never')
    })

    it('an agent that checked in recently is online even if edited long ago', () => {
        expect(getAgentStatusStandalone(a(minsAgo(1), minsAgo(600)), NOW)).toBe('online')
    })
})
