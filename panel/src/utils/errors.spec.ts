import { describe, expect, it } from 'vitest'
import { errorMessage } from './errors'

const axiosErr = (status: number, data?: unknown, message = `Request failed with status code ${status}`) =>
    Object.assign(new Error(message), { response: { status, data } })

describe('errorMessage', () => {
    it('uses the fallback for empty input', () => {
        expect(errorMessage(null, 'fb')).toBe('fb')
        expect(errorMessage(undefined, 'fb')).toBe('fb')
        expect(errorMessage('   ', 'fb')).toBe('fb')
    })

    it('passes strings through', () => {
        expect(errorMessage('Name is required')).toBe('Name is required')
    })

    it.each(['error', 'message', 'detail'])('prefers the server body field "%s"', key => {
        expect(errorMessage(axiosErr(400, { [key]: 'Interval must be at least 5s' }))).toBe('Interval must be at least 5s')
    })

    it('uses a plain-text body but not an HTML error page', () => {
        expect(errorMessage(axiosErr(400, 'bad target'))).toBe('bad target')
        expect(errorMessage(axiosErr(502, '<html>Bad Gateway</html>'), 'fb')).toBe('fb')
    })

    it('explains timeouts and network failures', () => {
        expect(errorMessage(Object.assign(new Error('timeout of 15000ms exceeded'), { code: 'ECONNABORTED' }))).toMatch(/too long/)
        expect(errorMessage(new Error('Network Error'))).toMatch(/reach the server/)
    })

    it('maps 403 and 404 without a body', () => {
        expect(errorMessage(axiosErr(403))).toMatch(/permission/)
        expect(errorMessage(axiosErr(404))).toMatch(/no longer exists/)
    })

    it('hides generic axios status messages behind the fallback', () => {
        expect(errorMessage(axiosErr(500), 'Could not save')).toBe('Could not save')
    })

    it('uses a meaningful Error message', () => {
        expect(errorMessage(new Error('You must be signed in'))).toBe('You must be signed in')
    })

    it('never returns [object Object]', () => {
        expect(errorMessage({ foo: 1 }, 'fb')).toBe('fb')
        expect(errorMessage(axiosErr(500, { nested: { error: 'x' } }), 'fb')).toBe('fb')
    })
})
