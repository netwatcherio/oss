import { describe, expect, it } from 'vitest'
import { reactive } from 'vue'
import type { ProbeData } from '@/types'
import { addProbeDataUnique, addProbeDataUniqueMany, memoByRows } from './probeData'

function row(probe: number, agent: number, at: string, type = 'PING'): ProbeData {
  return { probe_id: probe, agent_id: agent, created_at: at, type } as unknown as ProbeData
}

describe('addProbeDataUniqueMany', () => {
  it('dedups against the array and within the batch', () => {
    const arr: ProbeData[] = []
    addProbeDataUniqueMany(arr, [row(1, 1, 'a'), row(1, 1, 'a'), row(1, 2, 'a')])
    addProbeDataUniqueMany(arr, [row(1, 1, 'a'), row(1, 1, 'b')])
    expect(arr.map(r => `${r.agent_id}${r.created_at}`)).toEqual(['1a', '2a', '1b'])
  })

  it('works through a reactive proxy and with single adds', () => {
    const state = reactive({ rows: [] as ProbeData[] })
    addProbeDataUnique(state.rows, row(1, 1, 'a'))
    addProbeDataUniqueMany(state.rows, [row(1, 1, 'a'), row(1, 1, 'b')])
    expect(state.rows).toHaveLength(2)
  })

  it('notices direct mutation of the array and re-indexes', () => {
    const arr: ProbeData[] = []
    addProbeDataUniqueMany(arr, [row(1, 1, 'a'), row(1, 1, 'b')])
    arr.pop() // caller trims its live buffer directly
    addProbeDataUniqueMany(arr, [row(1, 1, 'b')])
    expect(arr).toHaveLength(2)
  })
})

describe('memoByRows', () => {
  it('returns the same result until the rows change', () => {
    let calls = 0
    const f = memoByRows((rows: number[]) => { calls++; return rows.map(x => x * 2) })
    const input = [1, 2]
    const a = f(input)
    expect(f(input)).toBe(a)
    expect(calls).toBe(1)
    input.push(3)
    expect(f(input)).toEqual([2, 4, 6])
    expect(calls).toBe(2)
    input.unshift(0)
    input.pop()
    // Same length as before, but different boundary rows: must recompute
    expect(f(input)).toEqual([0, 2, 4])
    expect(calls).toBe(3)
  })
})
