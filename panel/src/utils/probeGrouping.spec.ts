import { describe, it, expect } from 'vitest'
import {
    pairProbeIds, primaryProbe,
    groupProbesByTarget,
    findMatchingProbesByProbeId,
    findProbesByInitialTarget,
    groupReverseProbesByOwner,
    type GroupingResult,
    type ProbeGroupByTarget,
} from './probeGrouping'
import type { Probe, Target, ReverseProbeView } from '@/types'

let tid = 1
function tgt(partial: Partial<Target>): Target {
    return {
        id: tid++,
        created_at: '2025-01-01T00:00:00Z',
        updated_at: '2025-01-01T00:00:00Z',
        probe_id: 0,
        target: '',
        ...partial,
    }
}

function probe(id: number, partial: Partial<Probe> = {}): Probe {
    return {
        id,
        created_at: '2025-01-01T00:00:00Z',
        updated_at: '2025-01-01T00:00:00Z',
        workspace_id: 1,
        agent_id: 10,
        type: 'PING',
        enabled: true,
        interval_sec: 60,
        timeout_sec: 10,
        count: 1,
        duration_sec: 0,
        server: false,
        labels: {},
        metadata: {},
        targets: [],
        ...partial,
    } as Probe
}

const host = (h: string, extra: Partial<Target> = {}) => [tgt({ target: h, ...extra })]
const agent = (aid: number) => [tgt({ target: '', agent_id: aid })]

function grp(r: GroupingResult, key: string): ProbeGroupByTarget {
    const g = r.byKey[key]
    if (!g) throw new Error(`no group ${key}`)
    return g
}

describe('groupProbesByTarget', () => {
    it('returns empty result for no probes', () => {
        const r = groupProbesByTarget([])
        expect(r.groups).toEqual([])
        expect(r.byKey).toEqual({})
        expect(r.kinds).toEqual([])
        expect(r.totals).toEqual({ probes: 0, enabled: 0, targets: 0, byType: {} })
    })

    it('groups host targets case-insensitively and trims whitespace', () => {
        const r = groupProbesByTarget([
            probe(1, { targets: host('Example.COM') }),
            probe(2, { type: 'MTR', targets: host('  example.com ') }),
        ])
        expect(r.groups).toHaveLength(1)
        const g = grp(r, 'host|example.com')
        expect(g.kind).toBe('host')
        expect(g.id).toBe('example.com')
        expect(g.label).toBe('Example.COM') // label from first-seen target, trimmed
        expect(g.countProbes).toBe(2)
        expect(g.countTargets).toBe(2)
        expect(g.types).toEqual(['MTR', 'PING'])
        expect(g.probes.map((p) => p.id).sort()).toEqual([1, 2])
    })

    it('groups agent targets by agent id', () => {
        const r = groupProbesByTarget([
            probe(1, { targets: agent(101) }),
            probe(2, { type: 'MTR', targets: agent(101) }),
            probe(3, { targets: agent(102) }),
        ])
        expect(Object.keys(r.byKey).sort()).toEqual(['agent|101', 'agent|102'])
        expect(grp(r, 'agent|101').label).toBe('Agent #101')
        expect(grp(r, 'agent|101').countProbes).toBe(2)
        expect(r.kinds).toEqual(['agent'])
    })

    it('treats agent_id 0 / null as "no agent" so a host target wins', () => {
        const r = groupProbesByTarget([
            probe(1, { targets: host('1.1.1.1', { agent_id: 0 }) }),
            probe(2, { targets: host('1.1.1.1', { agent_id: null }) }),
        ])
        expect(Object.keys(r.byKey)).toEqual(['host|1.1.1.1'])
        expect(grp(r, 'host|1.1.1.1').countProbes).toBe(2)
    })

    it('skips ambiguous targets (both host and agent, or neither) but still counts the probe', () => {
        const r = groupProbesByTarget([
            probe(1, { targets: [tgt({ target: '8.8.8.8', agent_id: 5 })] }),
            probe(2, { targets: [tgt({ target: '   ' })] }),
        ])
        expect(r.groups).toEqual([])
        expect(r.totals.probes).toBe(2)
        expect(r.totals.targets).toBe(0)
    })

    it('puts probes with no targets in a local group keyed by owning agent', () => {
        const r = groupProbesByTarget([
            probe(1, { type: 'SYSINFO', agent_id: 7, targets: [] }),
            probe(2, { type: 'NETINFO', agent_id: 7, targets: undefined as unknown as Target[] }),
            probe(3, { type: 'SYSINFO', agent_id: 8 }),
        ])
        expect(Object.keys(r.byKey).sort()).toEqual(['local|7', 'local|8'])
        const g = grp(r, 'local|7')
        expect(g.kind).toBe('local')
        expect(g.label).toBe('Local on Agent #7')
        expect(g.countProbes).toBe(2)
        expect(g.countTargets).toBe(0)
        expect(g.types).toEqual(['NETINFO', 'SYSINFO'])
    })

    it('a probe with multiple targets lands in each target group once', () => {
        const p = probe(1, { targets: [...host('a.com'), ...host('A.com'), ...agent(5)] })
        const r = groupProbesByTarget([p])
        expect(Object.keys(r.byKey).sort()).toEqual(['agent|5', 'host|a.com'])
        expect(grp(r, 'host|a.com').countProbes).toBe(1)
        expect(grp(r, 'host|a.com').countTargets).toBe(2)
        expect(grp(r, 'host|a.com').probes).toHaveLength(1)
        expect(r.totals.probes).toBe(1)
        expect(r.totals.targets).toBe(3)
    })

    it('sorts groups host → agent → local, then by label', () => {
        const r = groupProbesByTarget([
            probe(1, { agent_id: 3 }),
            probe(2, { targets: agent(9) }),
            probe(3, { targets: host('zeta.net') }),
            probe(4, { targets: host('alpha.net') }),
        ])
        expect(r.groups.map((g) => g.key)).toEqual(['host|alpha.net', 'host|zeta.net', 'agent|9', 'local|3'])
    })

    it('tracks enabled counts, server flag and seen range', () => {
        const r = groupProbesByTarget([
            probe(1, { enabled: true, created_at: '2025-03-01T00:00:00Z', updated_at: '2025-03-05T00:00:00Z', targets: host('x') }),
            probe(2, { enabled: false, server: true, created_at: '2025-01-01T00:00:00Z', updated_at: '2025-06-01T00:00:00Z', targets: host('x') }),
        ])
        const g = grp(r, 'host|x')
        expect(g.countEnabled).toBe(1)
        expect(g.anyServer).toBe(true)
        expect(g.firstSeen).toBe('2025-01-01T00:00:00Z')
        expect(g.lastSeen).toBe('2025-06-01T00:00:00Z')
        expect(r.totals.enabled).toBe(1)
    })

    it('builds perType stats with sorted, de-duplicated intervals', () => {
        const r = groupProbesByTarget([
            probe(1, { interval_sec: 60, targets: host('x') }),
            probe(2, { interval_sec: 15, enabled: false, targets: host('x') }),
            probe(3, { interval_sec: 60, targets: host('x') }),
        ])
        const pt = grp(r, 'host|x').perType.PING!
        expect(pt.count).toBe(3)
        expect(pt.enabled).toBe(2)
        expect(pt.intervals).toEqual([15, 60])
    })

    it('computes totals.byType', () => {
        const r = groupProbesByTarget([
            probe(1, { targets: [...host('a'), ...host('b')] }),
            probe(2, { type: 'MTR', enabled: false, targets: host('a') }),
            probe(3, { type: 'SYSINFO' }),
        ])
        expect(r.totals.byType.PING).toEqual({ probes: 1, enabled: 1, targets: 2 })
        expect(r.totals.byType.MTR).toEqual({ probes: 1, enabled: 0, targets: 1 })
        expect(r.totals.byType.SYSINFO).toEqual({ probes: 1, enabled: 1, targets: 0 })
    })

    describe('options', () => {
        const probes = [
            probe(1, { type: 'SYSINFO' }),
            probe(2, { type: 'SPEEDTEST', targets: host('s') }),
            probe(3, { targets: host('a') }),
            probe(4, { type: 'TRAFFICSIM', server: true, targets: host('a') }),
        ]

        it('excludeDefaults drops built-in types', () => {
            const r = groupProbesByTarget(probes, { excludeDefaults: true })
            expect(Object.keys(r.byKey)).toEqual(['host|a'])
            expect(r.totals.probes).toBe(2)
        })

        it('excludeTypes is case-insensitive by default', () => {
            const r = groupProbesByTarget(probes, { excludeTypes: ['ping', 'trafficsim'] })
            expect(r.byKey['host|a']).toBeUndefined()
        })

        it('excludeTypes accepts a Set', () => {
            const r = groupProbesByTarget(probes, { excludeTypes: new Set(['PING']) })
            expect(grp(r, 'host|a').probes.map((p) => p.id)).toEqual([4])
        })

        it('caseInsensitive=false requires exact type match', () => {
            const r = groupProbesByTarget(probes, { excludeTypes: ['ping'], caseInsensitive: false })
            expect(grp(r, 'host|a').countProbes).toBe(2)
        })

        it('excludeServers drops server probes', () => {
            const r = groupProbesByTarget(probes, { excludeServers: true })
            expect(grp(r, 'host|a').probes.map((p) => p.id)).toEqual([3])
            expect(grp(r, 'host|a').anyServer).toBe(false)
        })
    })
})

describe('findMatchingProbesByProbeId', () => {
    const all = [
        probe(1, { targets: host('Example.com') }),
        probe(2, { type: 'MTR', targets: host('example.com') }),
        probe(3, { enabled: false, targets: host('EXAMPLE.COM') }),
        probe(4, { targets: agent(50) }),
        probe(5, { type: 'MTR', targets: agent(50) }),
        probe(6, { targets: host('other.com') }),
        probe(7, { type: 'SYSINFO', agent_id: 10 }),
        probe(8, { type: 'NETINFO', agent_id: 10 }),
    ]

    it('returns empty matches for an unknown probe id', () => {
        expect(findMatchingProbesByProbeId(999, all)).toEqual({ byHost: [], byAgent: [], combined: [], matchedKeys: [] })
    })

    it('finds host matches case-insensitively, excluding the subject', () => {
        const r = findMatchingProbesByProbeId(1, all)
        expect(r.matchedKeys).toEqual(['host|example.com'])
        expect(r.byAgent).toEqual([])
        // enabled first, then type, then id
        expect(r.byHost.map((p) => p.id)).toEqual([2, 3])
        expect(r.combined.map((p) => p.id)).toEqual([2, 3])
    })

    it('finds agent matches', () => {
        const r = findMatchingProbesByProbeId(4, all)
        expect(r.matchedKeys).toEqual(['agent|50'])
        expect(r.byAgent.map((p) => p.id)).toEqual([5])
        expect(r.byHost).toEqual([])
    })

    it('sameTypeOnly filters to the subject type', () => {
        const r = findMatchingProbesByProbeId(1, all, undefined, { sameTypeOnly: true })
        expect(r.combined.map((p) => p.id)).toEqual([3])
    })

    it('local probes are excluded by default (built-in types) and never in byHost/byAgent', () => {
        expect(findMatchingProbesByProbeId(7, all).matchedKeys).toEqual([])
        const r = findMatchingProbesByProbeId(7, all, undefined, { excludeDefaults: false })
        expect(r.matchedKeys).toEqual(['local|10'])
        expect(r.combined).toEqual([])
    })

    it('reuses a precomputed grouping when given', () => {
        const grouped = groupProbesByTarget(all.filter((p) => p.id !== 2))
        const r = findMatchingProbesByProbeId(1, all, grouped)
        expect(r.byHost.map((p) => p.id)).toEqual([3])
    })
})

describe('findProbesByInitialTarget', () => {
    it('returns [] when the seed has no targets', () => {
        expect(findProbesByInitialTarget(probe(1), [probe(1), probe(2)])).toEqual([])
        expect(findProbesByInitialTarget(probe(1, { targets: undefined as unknown as Target[] }), [probe(2)])).toEqual([])
    })

    it('returns [] when the first target is blank', () => {
        const seed = probe(1, { targets: host('   ') })
        expect(findProbesByInitialTarget(seed, [seed, probe(2, { targets: host('') })])).toEqual([])
    })

    it('matches hosts case-insensitively, trimmed, ignoring trailing dots', () => {
        const seed = probe(1, { targets: host('Example.com') })
        const all = [
            seed,
            probe(2, { targets: host(' EXAMPLE.COM. ') }),
            probe(3, { targets: host('example.com:443') }),
            probe(4, { targets: host('other.com') }),
        ]
        expect(findProbesByInitialTarget(seed, all).map((p) => p.id)).toEqual([1, 2])
    })

    it('matches on agent id and only considers the first target', () => {
        const seed = probe(1, { targets: [...agent(9), ...host('x.com')] })
        const all = [
            seed,
            probe(2, { targets: agent(9) }),
            probe(3, { targets: [...host('x.com'), ...agent(9)] }),
        ]
        expect(findProbesByInitialTarget(seed, all).map((p) => p.id)).toEqual([1, 2])
    })

    it('treats agent_id null/undefined as a host target', () => {
        const seed = probe(1, { targets: host('a.com', { agent_id: null }) })
        const all = [seed, probe(2, { targets: host('A.com') })]
        expect(findProbesByInitialTarget(seed, all).map((p) => p.id)).toEqual([1, 2])
    })

    it('treats agent_id 0 as an agent id, unlike groupProbesByTarget', () => {
        // NOTE: canonicalTargetKey (probeGrouping.ts:637) prefers agent_id when it is
        // not null/undefined, including 0. groupProbesByTarget treats 0 as "no agent".
        // If the API ever sends agent_id: 0 for host targets, every such probe will
        // match every other regardless of host. Asserting current behaviour.
        const seed = probe(1, { targets: host('a.com', { agent_id: 0 }) })
        const all = [seed, probe(2, { targets: host('b.com', { agent_id: 0 }) }), probe(3, { targets: host('a.com') })]
        expect(findProbesByInitialTarget(seed, all).map((p) => p.id)).toEqual([1, 2])
    })
})

describe('groupReverseProbesByOwner', () => {
    const rv = (owner: number, name: string, p: Probe, bidirectional = false): ReverseProbeView =>
        ({
            owner_agent_id: owner,
            owner_agent_name: name,
            owner_workspace_id: 1,
            bidirectional,
            probe: p,
        }) as unknown as ReverseProbeView

    it('returns [] for no input and skips entries without a probe', () => {
        expect(groupReverseProbesByOwner([])).toEqual([])
        expect(groupReverseProbesByOwner([{ ...rv(1, 'a', probe(1)), probe: undefined } as unknown as ReverseProbeView])).toEqual([])
    })

    it('makes one group per (owner, type) with owner context', () => {
        const out = groupReverseProbesByOwner([
            rv(1, 'Alpha', probe(1, { type: 'AGENT' })),
            rv(1, 'Alpha', probe(2, { type: 'AGENT', enabled: false })),
            rv(1, 'Alpha', probe(3, { type: 'PING' })),
            rv(2, 'Bravo', probe(4, { type: 'AGENT' })),
        ])
        expect(out.map((g) => g.key).sort()).toEqual(['owner:1|type:AGENT', 'owner:1|type:PING', 'owner:2|type:AGENT'])
        const g = out.find((x) => x.key === 'owner:1|type:AGENT')!
        expect(g.countProbes).toBe(2)
        expect(g.countEnabled).toBe(1)
        expect(g.countTargets).toBe(0)
        expect(g.targets).toEqual([])
        expect(g.label).toBe('Alpha')
        expect(g.reverseOwner).toEqual({ agentId: 1, agentName: 'Alpha', workspaceId: 1, bidirectional: false })
        expect(g.perType.AGENT!).toMatchObject({ count: 2, enabled: 1, intervals: [] })
    })

    it('sorts bidirectional owners first, then by name', () => {
        const out = groupReverseProbesByOwner([
            rv(1, 'Charlie', probe(1)),
            rv(2, 'Alpha', probe(2)),
            rv(3, 'Zulu', probe(3), true),
        ])
        expect(out.map((g) => g.label)).toEqual(['Zulu', 'Alpha', 'Charlie'])
    })

    it('tracks first/last seen across probes', () => {
        const out = groupReverseProbesByOwner([
            rv(1, 'A', probe(1, { created_at: '2025-02-01T00:00:00Z', updated_at: '2025-02-02T00:00:00Z' })),
            rv(1, 'A', probe(2, { created_at: '2025-01-01T00:00:00Z', updated_at: '2025-05-01T00:00:00Z' })),
        ])
        expect(out[0]!.firstSeen).toBe('2025-01-01T00:00:00Z')
        expect(out[0]!.lastSeen).toBe('2025-05-01T00:00:00Z')
    })
})

describe('pairProbeIds', () => {
    const toAgent = (agentId: number) => [{ agent_id: agentId } as Target]
    const main = probe(930, { type: 'AGENT', targets: toAgent(46) })

    it('adds separate ping and traceroute probes toward the same agent', () => {
        const ids = pairProbeIds(main, [
            main,
            probe(928, { type: 'PING', targets: toAgent(46) }),
            probe(926, { type: 'MTR', targets: toAgent(46) }),
            probe(900, { type: 'PING', targets: toAgent(47) }),             // another agent
            probe(901, { type: 'PING', targets: toAgent(46), agent_id: 11 }), // another owner
            probe(902, { type: 'TRAFFICSIM', targets: toAgent(46) }),        // not merged
        ], 46)
        expect([...ids].sort()).toEqual([926, 928, 930])
    })

    it('is just the probe when nothing else matches', () => {
        expect([...pairProbeIds(main, [main], 46)]).toEqual([930])
        expect(pairProbeIds(null, [main], 46).size).toBe(0)
    })
})

describe('primaryProbe', () => {
    it('opens the AGENT probe when a target group has one', () => {
        const group = [probe(926, { type: 'MTR' }), probe(928, { type: 'PING' }), probe(930, { type: 'AGENT' })]
        expect(primaryProbe(group)?.id).toBe(930)
    })
    it('prefers an enabled AGENT probe over a disabled one', () => {
        const group = [probe(1, { type: 'AGENT', enabled: false }), probe(2, { type: 'AGENT', enabled: true })]
        expect(primaryProbe(group)?.id).toBe(2)
    })
    it('falls back to the first probe', () => {
        expect(primaryProbe([probe(5, { type: 'PING' }), probe(6, { type: 'MTR' })])?.id).toBe(5)
        expect(primaryProbe([])).toBeUndefined()
    })
})
