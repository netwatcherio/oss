import { describe, expect, it } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { parseQueryValue, useQueryState, withQueryValue } from './useQueryState'

describe('parseQueryValue', () => {
    it('falls back to the default when missing or empty', () => {
        expect(parseQueryValue(undefined, 'grid')).toBe('grid')
        expect(parseQueryValue('', 'grid')).toBe('grid')
        expect(parseQueryValue(null, 'grid')).toBe('grid')
    })

    it('takes the first of repeated params', () => {
        expect(parseQueryValue(['map', 'grid'], 'grid')).toBe('map')
    })

    it('rejects values outside the allowed list', () => {
        const allowed = ['grid', 'map'] as const
        expect(parseQueryValue('map', 'grid', allowed)).toBe('map')
        expect(parseQueryValue('<script>', 'grid', allowed)).toBe('grid')
    })
})

describe('withQueryValue', () => {
    it('sets a value and keeps other params', () => {
        expect(withQueryValue({ from: 'a' }, 'view', 'map', 'grid')).toEqual({ from: 'a', view: 'map' })
    })

    it('removes the key when set back to the default or empty', () => {
        expect(withQueryValue({ view: 'map', q: 'x' }, 'view', 'grid', 'grid')).toEqual({ q: 'x' })
        expect(withQueryValue({ q: 'x' }, 'q', '', '')).toEqual({})
    })

    it('does not mutate the input', () => {
        const q = { view: 'map' }
        withQueryValue(q, 'view', 'grid', 'grid')
        expect(q).toEqual({ view: 'map' })
    })
})

describe('useQueryState', () => {
    async function setup(initialPath: string) {
        let api!: { view: ReturnType<typeof useQueryState<'grid' | 'map' | 'globe'>>; q: ReturnType<typeof useQueryState> }
        const Page = defineComponent({
            setup() {
                api = {
                    view: useQueryState('view', 'grid', { allowed: ['grid', 'map', 'globe'] as const }),
                    q: useQueryState('q', ''),
                }
                return () => h('div')
            },
        })
        const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/ws/:id', component: Page }] })
        await router.push(initialPath)
        mount(defineComponent({ render: () => h(RouterView) }), { global: { plugins: [router] } })
        await flushPromises()
        return { router, api: () => api }
    }

    it('initialises from the URL and ignores invalid values', async () => {
        const a = await setup('/ws/1?view=map')
        expect(a.api().view.value).toBe('map')
        const b = await setup('/ws/1?view=bogus')
        expect(b.api().view.value).toBe('grid')
    })

    it('writes changes to the URL with replace, omitting defaults', async () => {
        const { router, api } = await setup('/ws/1?from=x')
        api().view.value = 'globe'
        await flushPromises()
        expect(router.currentRoute.value.query).toEqual({ from: 'x', view: 'globe' })
        api().view.value = 'grid'
        await flushPromises()
        expect(router.currentRoute.value.query).toEqual({ from: 'x' })
    })

    it('batches several changes in the same tick into one URL', async () => {
        const { router, api } = await setup('/ws/1')
        api().view.value = 'map'
        api().q.value = 'nyc'
        await flushPromises()
        expect(router.currentRoute.value.query).toEqual({ view: 'map', q: 'nyc' })
    })

    it('follows the URL when it changes (back/forward, links)', async () => {
        const { router, api } = await setup('/ws/1')
        await router.push('/ws/1?view=map&q=lon')
        await flushPromises()
        expect(api().view.value).toBe('map')
        expect(api().q.value).toBe('lon')
    })
})
