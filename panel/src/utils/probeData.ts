import { toRaw } from 'vue';
import type { ProbeData } from '@/types';

// Safely add a probe data row to an array without duplicates or Vue
// reactivity issues.
//
// Dedup uses a composite key of probe_id + reporting agent + created_at +
// type. agent_id MUST be part of the key: bidirectional probes share one
// probe_id and forward/reverse rows differ only by the reporting agent —
// without it, same-second rows from the two directions silently drop each
// other (seen as gaps in the graphs).
function probeDataKey(d: ProbeData): string {
  return `${d.probe_id}-${d.agent_id}-${d.created_at}-${d.type}`;
}

// Per-array key index so dedup is O(1) per row instead of rebuilding a key
// string for every existing row (O(n²) across a load, and every comparison
// went through Vue's reactive proxy). Keyed by the raw array so the reactive
// proxy and the raw array share one index.
//
// Some callers also mutate these arrays directly (unshift/pop to cap live
// buffers). The index records the array's length and first/last element at
// the time it was last synced and rebuilds itself when they no longer match.
interface KeyIndex {
  keys: Set<string>;
  length: number;
  first: unknown;
  last: unknown;
}
const keyIndexes = new WeakMap<object, KeyIndex>();

function indexFor(raw: ProbeData[]): KeyIndex {
  let idx = keyIndexes.get(raw);
  if (!idx || idx.length !== raw.length || idx.first !== raw[0] || idx.last !== raw[raw.length - 1]) {
    idx = { keys: new Set(raw.map(probeDataKey)), length: raw.length, first: raw[0], last: raw[raw.length - 1] };
    keyIndexes.set(raw, idx);
  }
  return idx;
}

function ensureId(newData: ProbeData) {
  // Assign a stable unique id for Vue reactivity if missing
  if (!newData.id || newData.id === 0) {
    if (typeof crypto !== 'undefined' && (crypto as any).randomUUID) {
      (newData as any).id = (crypto as any).randomUUID();
    } else {
      (newData as any).id = 'xxxxxxxx-xxxx-4xxx-yxxx-xxxxxxxxxxxx'.replace(/[xy]/g, c => {
        const r = (Math.random() * 16) | 0;
        const v = c === 'x' ? r : (r & 0x3) | 0x8;
        return v.toString(16);
      });
    }
  }
}

export function addProbeDataUnique(targetArray: ProbeData[], newData: ProbeData) {
  if (!newData) return;
  addProbeDataUniqueMany(targetArray, [newData]);
}

/**
 * Batch form of addProbeDataUnique: dedups against the array and within
 * `rows`, then appends everything new in a single push (one reactivity
 * trigger instead of one per row).
 */
export function addProbeDataUniqueMany(targetArray: ProbeData[], rows: ProbeData[]) {
  if (!rows?.length) return;
  const raw = toRaw(targetArray);
  const idx = indexFor(raw);
  const fresh: ProbeData[] = [];
  for (const d of rows) {
    if (!d) continue;
    const key = probeDataKey(d);
    if (idx.keys.has(key)) continue;
    idx.keys.add(key);
    ensureId(d);
    fresh.push(d);
  }
  if (fresh.length === 0) return;
  // Use .push() on the (possibly reactive) array to preserve reactivity
  // (chunked so very large loads stay under the engine's argument limit).
  for (let i = 0; i < fresh.length; i += 10000) targetArray.push(...fresh.slice(i, i + 10000));
  idx.length = raw.length;
  idx.first = raw[0];
  idx.last = raw[raw.length - 1];
}

/**
 * Memoise a rows→view-model transform by its input array.
 *
 * Templates call transforms like `transformPingDataMulti(pair.pingData)`
 * inline, which returns a brand-new array on every parent render; each new
 * array identity makes the child chart redraw even though nothing changed.
 * This returns the cached result while the input is the same array with the
 * same length and the same first/last rows (arrays here are appended to or
 * replaced, not edited in place).
 *
 * Length and the boundary rows are read through the (possibly reactive)
 * array so the calling render/computed still tracks appends.
 */
export function memoByRows<I, O>(fn: (rows: I[]) => O): (rows: I[]) => O {
  const cache = new WeakMap<object, { len: number; first: unknown; last: unknown; out: O }>();
  return (rows: I[]) => {
    if (!rows) return fn(rows);
    const len = rows.length;
    const first = rows[0];
    const last = rows[len - 1];
    const key = toRaw(rows) as object;
    const hit = cache.get(key);
    if (hit && hit.len === len && hit.first === first && hit.last === last) return hit.out;
    const out = fn(rows);
    cache.set(key, { len, first, last, out });
    return out;
  };
}
