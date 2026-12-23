import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { downloadFromController, safeFilename } from './download'

const session = vi.hoisted(() => ({ current: null as { token: string } | null }))
vi.mock('@/session', () => ({ getSession: () => session.current }))

describe('safeFilename', () => {
    it.each([
        ['Weekly Report', 'Weekly_Report'],
        ['NYC / LON — voice', 'NYC_LON_voice'],
        ['  report  ', 'report'],
        ['../../etc/passwd', 'etc_passwd'],
    ])('%j → %j', (input, expected) => {
        expect(safeFilename(input)).toBe(expected)
    })

    it('falls back when nothing usable is left', () => {
        expect(safeFilename('———', 'report')).toBe('report')
        expect(safeFilename('')).toBe('download')
    })
})

describe('downloadFromController', () => {
    const fetchMock = vi.fn()

    beforeEach(() => {
        vi.stubGlobal('fetch', fetchMock)
        // jsdom lacks object URLs
        URL.createObjectURL = vi.fn(() => 'blob:x')
        URL.revokeObjectURL = vi.fn()
        session.current = { token: 'tkn' }
    })

    afterEach(() => {
        vi.unstubAllGlobals()
        fetchMock.mockReset()
        session.current = null
    })

    it('requires a session', async () => {
        session.current = null
        await expect(downloadFromController('/x', 'x.pdf')).rejects.toThrow(/signed in/)
        expect(fetchMock).not.toHaveBeenCalled()
    })

    it('sends the bearer token to the controller and saves the file', async () => {
        fetchMock.mockResolvedValue(new Response(new Blob(['pdf']), { status: 200 }))
        const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

        await downloadFromController('/workspaces/1/reports/2/run', 'r.pdf')

        const [url, init] = fetchMock.mock.calls[0]!
        expect(url).toMatch(/\/workspaces\/1\/reports\/2\/run$/)
        expect(init.headers.Authorization).toBe('Bearer tkn')
        expect(click).toHaveBeenCalledOnce()
        click.mockRestore()
    })

    it('throws with the status on a failed response', async () => {
        fetchMock.mockResolvedValue(new Response('nope', { status: 500 }))
        await expect(downloadFromController('/x', 'x.pdf')).rejects.toMatchObject({ status: 500 })
    })
})
