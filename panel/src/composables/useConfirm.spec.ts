import { afterEach, describe, expect, it } from 'vitest'
import { confirmDialog, settleConfirm, useConfirm } from './useConfirm'

describe('useConfirm', () => {
    afterEach(() => settleConfirm(false))

    it('resolves true when confirmed', async () => {
        const p = confirmDialog({ title: 'Delete?' })
        settleConfirm(true)
        await expect(p).resolves.toBe(true)
        expect(useConfirm().state.pending).toBeNull()
    })

    it('resolves false when cancelled', async () => {
        const p = confirmDialog({ title: 'Delete?' })
        settleConfirm(false)
        await expect(p).resolves.toBe(false)
    })

    it('fills in labels: destructive dialogs default to "Delete"', () => {
        confirmDialog({ title: 'Remove?', destructive: true })
        expect(useConfirm().state.pending).toMatchObject({ confirmLabel: 'Delete', cancelLabel: 'Cancel', destructive: true, message: '' })
        settleConfirm(false)
        confirmDialog({ title: 'Continue?' })
        expect(useConfirm().state.pending?.confirmLabel).toBe('Confirm')
    })

    it('a second request cancels the first instead of leaving it hanging', async () => {
        const first = confirmDialog({ title: 'First' })
        const second = confirmDialog({ title: 'Second' })
        await expect(first).resolves.toBe(false)
        expect(useConfirm().state.pending?.title).toBe('Second')
        settleConfirm(true)
        await expect(second).resolves.toBe(true)
    })

    it('settling with nothing pending is a no-op', () => {
        expect(() => settleConfirm(true)).not.toThrow()
    })
})
