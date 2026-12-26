import { computed, reactive } from 'vue';
import type { Probe, ProbeData } from '@/types';
import { addProbeDataUnique, addProbeDataUniqueMany } from '@/utils/probeData';
import { isServiceType } from '@/utils/serviceResults';

/** Most checks loaded per probe: a bit over a day at one a minute. */
export const SERVICE_ROW_LIMIT = 2000;

interface Entry {
    probe: Probe;
    rows: ProbeData[];
    failed: boolean;
    /** More checks exist in the range than were loaded. */
    limited: boolean;
}

/**
 * DNS, HTTP, TLS and SNMP results for a probe page. There is no server-side
 * averaging for these, so each range change loads the newest rows afresh.
 * `fetchRows` hides whether the page is signed in or a public share link.
 */
export function useServiceData(
    fetchRows: (probe: Probe, from: Date, to: Date, limit: number) => Promise<ProbeData[]>,
) {
    const state = reactive({ entries: [] as Entry[], loading: false });
    let run = 0;

    async function load(probes: Probe[], from: Date, to: Date) {
        const mine = ++run;
        const wanted = probes.filter(p => isServiceType(p.type));
        if (!wanted.length) {
            state.entries = [];
            state.loading = false;
            return;
        }
        state.loading = true;
        const entries = await Promise.all(wanted.map(async (probe): Promise<Entry> => {
            try {
                const all = await fetchRows(probe, from, to, SERVICE_ROW_LIMIT);
                const rows: ProbeData[] = [];
                addProbeDataUniqueMany(rows, all.filter(r => r.type === probe.type));
                return { probe, rows, failed: false, limited: all.length >= SERVICE_ROW_LIMIT };
            } catch (err) {
                console.warn(`[Probe ${probe.id}] Failed to fetch ${probe.type} data:`, err);
                return { probe, rows: [], failed: true, limited: false };
            }
        }));
        if (mine !== run) return; // a newer range was picked meanwhile
        state.entries = entries;
        state.loading = false;
    }

    function addLive(row: ProbeData) {
        const entry = state.entries.find(e => e.probe.id === row.probe_id && e.probe.type === row.type);
        if (entry) addProbeDataUnique(entry.rows, row);
    }

    return { state, load, addLive, hasEntries: computed(() => state.entries.length > 0) };
}
