// Keep a piece of view state in the URL query string so it survives refresh,
// works with back/forward, and can be shared as a link.
//
//   const view = useQueryState('view', 'grid', { allowed: ['grid', 'map'] as const })
//   view.value = 'map'   // → ?view=map  (router.replace, no history spam)
//
// The default value is never written to the URL, keeping links short.

import { ref, watch, type Ref } from 'vue';
import { useRoute, useRouter, type LocationQuery, type Router } from 'vue-router';

export interface QueryStateOptions<T extends string> {
    /** Values accepted from the URL; anything else falls back to the default. */
    allowed?: readonly T[];
}

/** Reads one query value, falling back to `def` when missing or not allowed. */
export function parseQueryValue<T extends string>(
    raw: LocationQuery[string] | undefined,
    def: T,
    allowed?: readonly T[],
): T {
    const v = Array.isArray(raw) ? raw[0] : raw;
    if (v == null || v === '') return def;
    if (allowed && !allowed.includes(v as T)) return def;
    return v as T;
}

/** Returns a new query with `key` set, or removed when it equals the default. */
export function withQueryValue(query: LocationQuery, key: string, value: string, def: string): LocationQuery {
    const next: LocationQuery = { ...query };
    if (value === def || value === '') delete next[key];
    else next[key] = value;
    return next;
}

// Several useQueryState refs can change in the same tick (e.g. "clear filters").
// Batch them into one router.replace so the later write doesn't drop the earlier one.
const pending = new WeakMap<Router, Record<string, { value: string; def: string }>>();

function scheduleWrite(router: Router, key: string, value: string, def: string) {
    let batch = pending.get(router);
    if (!batch) {
        batch = {};
        pending.set(router, batch);
        queueMicrotask(() => {
            const updates = pending.get(router)!;
            pending.delete(router);
            let query = router.currentRoute.value.query;
            for (const [k, u] of Object.entries(updates)) query = withQueryValue(query, k, u.value, u.def);
            router.replace({ query }).catch(() => { /* navigation cancelled by a newer one: fine */ });
        });
    }
    batch[key] = { value, def };
}

export function useQueryState<T extends string>(key: string, def: T, opts: QueryStateOptions<T> = {}): Ref<T> {
    const route = useRoute();
    const router = useRouter();
    const state = ref(parseQueryValue(route.query[key], def, opts.allowed)) as Ref<T>;

    // URL → state (back/forward, pasted links, other code changing the query)
    watch(() => route.query[key], raw => {
        const v = parseQueryValue(raw, def, opts.allowed);
        if (v !== state.value) state.value = v;
    });

    // state → URL
    watch(state, v => {
        if (v === parseQueryValue(route.query[key], def, opts.allowed)) return;
        scheduleWrite(router, key, v, def);
    });

    return state;
}
