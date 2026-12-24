import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { defineComponent, ref } from 'vue';
import { mount, flushPromises } from '@vue/test-utils';
import { createMemoryHistory, createRouter } from 'vue-router';
import { useAdminList } from './useAdminList';

type Fetch = Parameters<typeof useAdminList<number>>[0];

async function setup(fetchPage: Fetch, url = '/') {
    let list!: ReturnType<typeof useAdminList<number>>;
    const filter = ref('');
    const Comp = defineComponent({ setup() { list = useAdminList(fetchPage, [filter]); return () => null; } });
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/', component: Comp }] });
    await router.push(url);
    const wrapper = mount(Comp, { global: { plugins: [router] } });
    await flushPromises();
    return { list, filter, router, wrapper };
}

describe('useAdminList', () => {
    beforeEach(() => { vi.useFakeTimers(); });
    afterEach(() => { vi.useRealTimers(); });

    it('debounces search, goes back to page 1 and loads once', async () => {
        const fetchPage = vi.fn(async () => ({ data: [1], total: 200 }));
        const { list } = await setup(fetchPage, '/?page=3');
        expect(fetchPage).toHaveBeenLastCalledWith({ limit: 50, offset: 100, q: '' });
        list.query.value = 'a';
        await flushPromises();
        list.query.value = 'ab';
        await flushPromises();
        vi.advanceTimersByTime(300);
        await flushPromises();
        expect(fetchPage).toHaveBeenCalledTimes(2);
        expect(fetchPage).toHaveBeenLastCalledWith({ limit: 50, offset: 0, q: 'ab' });
    });

    it('ignores a slow response that a newer one overtook', async () => {
        const resolvers: ((v: { data: number[]; total: number }) => void)[] = [];
        const { list, filter } = await setup(() => new Promise(r => { resolvers.push(r); }));
        filter.value = 'x';
        await flushPromises();
        resolvers[1]!({ data: [2], total: 1 });
        await flushPromises();
        resolvers[0]!({ data: [1], total: 1 });
        await flushPromises();
        expect(list.rows.value).toEqual([2]);
        expect(list.loading.value).toBe(false);
    });

    it('steps back when the page no longer exists', async () => {
        const fetchPage = vi.fn(async (p: { offset: number }) => ({ data: p.offset ? [] : [1], total: 50 }));
        const { list } = await setup(fetchPage, '/?page=2');
        await flushPromises();
        expect(list.page.value).toBe('1');
        expect(list.rows.value).toEqual([1]);
    });

    it('keeps the rows and reports the error when a reload fails', async () => {
        let fail = false;
        const { list } = await setup(async () => { if (fail) throw new Error('boom'); return { data: [1], total: 1 }; });
        fail = true;
        await list.load();
        expect(list.error.value).toBe('boom');
        expect(list.rows.value).toEqual([1]);
    });
});
