import { describe, it, expect } from 'vitest'
import { since } from './time'

describe('since', () => {
    it('does not render future timestamps as negative numbers', () => {
        const future = new Date(Date.now() + 58 * 60 * 1000).toISOString()
        expect(since(future)).toBe('just now')
    })

    it('renders past timestamps as before', () => {
        const past = new Date(Date.now() - 5 * 60 * 1000).toISOString()
        expect(since(past)).toBe('5 minutes ago')
    })

    it('handles unparseable input', () => {
        expect(since('not a date')).toBe('unknown')
    })
})
