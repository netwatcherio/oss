import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MAX_TOASTS, toast, useToast } from './useToast'

describe('useToast', () => {
    beforeEach(() => vi.useFakeTimers())
    afterEach(() => {
        toast.clear()
        vi.useRealTimers()
    })

    it('adds toasts of each kind', () => {
        const { toasts } = useToast()
        toast.success('saved')
        toast.error('failed')
        expect(toasts.map(t => [t.kind, t.message])).toEqual([['success', 'saved'], ['error', 'failed']])
    })

    it('auto-dismisses after the timeout, with errors lasting longer than successes', () => {
        const { toasts } = useToast()
        toast.success('ok')
        toast.error('bad')
        vi.advanceTimersByTime(4000)
        expect(toasts.map(t => t.kind)).toEqual(['error'])
        vi.advanceTimersByTime(4000)
        expect(toasts).toHaveLength(0)
    })

    it('keeps sticky toasts (timeout 0) until dismissed', () => {
        const { toasts } = useToast()
        const id = toast.warning('offline', { timeout: 0 })
        vi.advanceTimersByTime(60_000)
        expect(toasts).toHaveLength(1)
        toast.dismiss(id)
        expect(toasts).toHaveLength(0)
    })

    it('collapses an identical repeat into one toast', () => {
        const { toasts } = useToast()
        toast.error('poll failed')
        toast.error('poll failed')
        expect(toasts).toHaveLength(1)
    })

    it('restarts the timer when a repeat replaces an existing toast', () => {
        const { toasts } = useToast()
        toast.success('again')
        vi.advanceTimersByTime(3000)
        toast.success('again')
        vi.advanceTimersByTime(3000)
        expect(toasts).toHaveLength(1)
    })

    it(`caps the stack at ${MAX_TOASTS}, dropping the oldest`, () => {
        const { toasts } = useToast()
        for (let i = 0; i < MAX_TOASTS + 2; i++) toast.info(`m${i}`)
        expect(toasts).toHaveLength(MAX_TOASTS)
        expect(toasts[0]?.message).toBe('m2')
    })

    it('dismissing an unknown id is a no-op', () => {
        toast.info('x')
        expect(() => toast.dismiss(9999)).not.toThrow()
        expect(useToast().toasts).toHaveLength(1)
    })
})
