import { describe, it, expect, afterEach } from 'vitest'
import {
    STATUSES,
    STATUS_SEVERITY,
    STATUS_LABEL,
    STATUS_ICON,
    severityOf,
    isIssue,
    statusColor,
    countFlaps,
    type LinkStatus,
} from './status'

describe('STATUS_* maps', () => {
    it('lists every status exactly once', () => {
        expect(new Set(STATUSES).size).toBe(STATUSES.length)
        expect([...STATUSES].sort()).toEqual(['blocked', 'critical', 'degraded', 'healthy', 'unknown'])
    })

    it.each(STATUSES)('%s has a severity, label and icon', (s) => {
        expect(typeof STATUS_SEVERITY[s]).toBe('number')
        expect(STATUS_LABEL[s]).toMatch(/\S/)
        expect(STATUS_ICON[s]).toMatch(/^bi-/)
    })

    it('has no keys beyond the known statuses', () => {
        for (const map of [STATUS_SEVERITY, STATUS_LABEL, STATUS_ICON]) {
            expect(Object.keys(map).sort()).toEqual([...STATUSES].sort())
        }
    })

    it('uses a distinct icon per status so colour is never the only cue', () => {
        const icons = STATUSES.map((s) => STATUS_ICON[s])
        expect(new Set(icons).size).toBe(icons.length)
    })

    it('orders STATUSES worst-first by severity', () => {
        const sev = STATUSES.map((s) => STATUS_SEVERITY[s])
        expect(sev).toEqual([...sev].sort((a, b) => b - a))
    })

    it('ranks critical > degraded > unknown/blocked > healthy', () => {
        expect(STATUS_SEVERITY.critical).toBeGreaterThan(STATUS_SEVERITY.degraded)
        expect(STATUS_SEVERITY.degraded).toBeGreaterThan(STATUS_SEVERITY.unknown)
        expect(STATUS_SEVERITY.unknown).toBe(STATUS_SEVERITY.blocked)
        expect(STATUS_SEVERITY.unknown).toBeGreaterThan(STATUS_SEVERITY.healthy)
    })
})

describe('severityOf', () => {
    it.each(STATUSES)('returns STATUS_SEVERITY for %s', (s) => {
        expect(severityOf(s)).toBe(STATUS_SEVERITY[s])
    })

    it('treats unknown strings, null, undefined and empty as 0', () => {
        expect(severityOf('bogus')).toBe(0)
        expect(severityOf(null)).toBe(0)
        expect(severityOf(undefined)).toBe(0)
        expect(severityOf('')).toBe(0)
    })

    it('is case-sensitive', () => {
        expect(severityOf('CRITICAL')).toBe(0)
    })
})

describe('isIssue', () => {
    it('flags degraded and critical only', () => {
        const issues = STATUSES.filter((s) => isIssue(s)).sort()
        expect(issues).toEqual(['critical', 'degraded'])
    })

    it('is false for missing / unrecognised values', () => {
        expect(isIssue(undefined)).toBe(false)
        expect(isIssue(null)).toBe(false)
        expect(isIssue('nope')).toBe(false)
    })
})

describe('countFlaps', () => {
    const h = (...s: string[]) => s.map((x) => ({ s: x }))

    it('returns 0 for undefined or empty history', () => {
        expect(countFlaps(undefined)).toBe(0)
        expect(countFlaps([])).toBe(0)
    })

    it('returns 0 for a steady strip', () => {
        expect(countFlaps(h('healthy', 'healthy', 'healthy'))).toBe(0)
        expect(countFlaps(h('critical', 'degraded', 'critical'))).toBe(0)
    })

    it('counts each switch between fine and has-issues', () => {
        expect(countFlaps(h('healthy', 'degraded'))).toBe(1)
        expect(countFlaps(h('healthy', 'critical', 'healthy'))).toBe(2)
        expect(countFlaps(h('degraded', 'healthy', 'critical', 'healthy'))).toBe(3)
    })

    it('ignores empty buckets between samples', () => {
        expect(countFlaps(h('healthy', '', '', 'healthy'))).toBe(0)
        expect(countFlaps(h('', 'healthy', '', 'critical', ''))).toBe(1)
    })

    it('treats unknown/blocked as not-an-issue', () => {
        expect(countFlaps(h('healthy', 'unknown', 'blocked', 'healthy'))).toBe(0)
        expect(countFlaps(h('critical', 'unknown'))).toBe(1)
    })
})

describe('statusColor', () => {
    const root = document.documentElement
    const set: string[] = []
    const setVar = (name: string, value: string) => {
        root.style.setProperty(name, value)
        set.push(name)
    }

    afterEach(() => {
        for (const n of set.splice(0)) root.style.removeProperty(n)
    })

    it('reads the base token for a status', () => {
        setVar('--nw-status-critical', ' #ff0000 ')
        expect(statusColor('critical')).toBe('#ff0000')
    })

    it('reads the soft and fg variants', () => {
        setVar('--nw-status-healthy-soft', 'rgba(0, 255, 0, 0.2)')
        setVar('--nw-status-healthy-fg', '#003300')
        expect(statusColor('healthy', 'soft')).toBe('rgba(0, 255, 0, 0.2)')
        expect(statusColor('healthy', 'fg')).toBe('#003300')
    })

    it('returns an empty string when the token is not defined', () => {
        expect(statusColor('degraded' as LinkStatus)).toBe('')
    })
})
