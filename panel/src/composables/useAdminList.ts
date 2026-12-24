// Search, filters and paging for an admin table, kept in the URL (?q=, ?page=
// plus whatever filters the page passes) so views survive refresh and can be linked.
//
//   const role = useQueryState<string>('role', '')
//   const list = useAdminList(p => adminService.listUsers({ ...p, role: role.value }), [role])

import { computed, onMounted, onUnmounted, ref, shallowRef, watch, type Ref } from 'vue';
import { useQueryState } from '@/composables/useQueryState';
import { errorMessage } from '@/utils/errors';
import type { ListResponse } from '@/services/adminService';

export const ADMIN_PAGE_SIZE = 50;
const SEARCH_DEBOUNCE_MS = 300;

export function useAdminList<T>(
    fetchPage: (p: { limit: number; offset: number; q: string }) => Promise<ListResponse<T>>,
    filters: Ref<string>[] = [],
) {
    const query = useQueryState<string>('q', '');
    const page = useQueryState<string>('page', '1');
    const pageNumber = computed(() => Math.max(1, Number.parseInt(page.value, 10) || 1));

    const rows = shallowRef<T[]>([]);
    const total = ref(0);
    const loading = ref(true);
    const error = ref('');
    const filtered = computed(() => query.value.trim() !== '' || filters.some(f => f.value !== ''));

    // Only the newest request may write: a slow response for "a" must not
    // replace the results for "abc".
    let seq = 0;
    let alive = true;

    async function load() {
        if (!alive) return;
        const mine = ++seq;
        loading.value = true;
        try {
            const res = await fetchPage({
                limit: ADMIN_PAGE_SIZE,
                offset: (pageNumber.value - 1) * ADMIN_PAGE_SIZE,
                q: query.value.trim(),
            });
            if (mine !== seq) return;
            rows.value = res.data ?? [];
            total.value = res.total ?? 0;
            error.value = '';
            // Past the end (last row of the last page deleted, or an old link).
            const last = Math.max(1, Math.ceil(total.value / ADMIN_PAGE_SIZE));
            if (pageNumber.value > last) page.value = String(last);
        } catch (e) {
            if (mine === seq) error.value = errorMessage(e, 'Could not load this list.');
        } finally {
            if (mine === seq) loading.value = false;
        }
    }

    const searched = ref(query.value);
    let timer: ReturnType<typeof setTimeout> | undefined;
    watch(query, q => {
        clearTimeout(timer);
        timer = setTimeout(() => { searched.value = q; }, SEARCH_DEBOUNCE_MS);
    });

    // Sync, so the reset lands in the same flush as the reload below.
    watch([searched, ...filters], () => { page.value = '1'; }, { flush: 'sync' });
    watch([page, searched, ...filters], load);

    onMounted(load);
    onUnmounted(() => {
        alive = false;
        seq++;
        clearTimeout(timer);
    });

    function clearFilters() {
        query.value = '';
        for (const f of filters) f.value = '';
    }

    return { query, page, pageNumber, rows, total, loading, error, filtered, load, clearFilters };
}
