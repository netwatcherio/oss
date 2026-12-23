// App-wide toast notifications.
//
// A single module-level store so any component (or plain TS module) can raise
// a toast without prop-drilling. <ToastHost> in App.vue renders the list.
//
//   import { toast } from '@/composables/useToast'
//   toast.success('Probe saved')
//   toast.error(errorMessage(err, 'Could not save probe'))

import { reactive, readonly } from 'vue';

export type ToastKind = 'success' | 'info' | 'warning' | 'error';

export interface Toast {
    id: number;
    kind: ToastKind;
    message: string;
    title?: string;
    /** ms before auto-dismiss; 0 keeps it until dismissed. */
    timeout: number;
}

export interface ToastOptions {
    title?: string;
    timeout?: number;
}

/** Errors stay longer: they're the ones people need time to read. */
const DEFAULT_TIMEOUT: Record<ToastKind, number> = {
    success: 4000,
    info: 5000,
    warning: 7000,
    error: 8000,
};

/** Oldest toasts are dropped past this many so a failure loop can't flood the screen. */
export const MAX_TOASTS = 5;

const state = reactive({ items: [] as Toast[] });
const timers = new Map<number, ReturnType<typeof setTimeout>>();
let nextId = 1;

export function dismissToast(id: number): void {
    const t = timers.get(id);
    if (t) {
        clearTimeout(t);
        timers.delete(id);
    }
    const idx = state.items.findIndex(i => i.id === id);
    if (idx !== -1) state.items.splice(idx, 1);
}

export function showToast(kind: ToastKind, message: string, opts: ToastOptions = {}): number {
    // Collapse exact repeats (e.g. a poll failing every 30s) into the existing toast.
    const dup = state.items.find(i => i.kind === kind && i.message === message && i.title === opts.title);
    if (dup) dismissToast(dup.id);

    const id = nextId++;
    const timeout = opts.timeout ?? DEFAULT_TIMEOUT[kind];
    state.items.push({ id, kind, message, title: opts.title, timeout });

    // Non-null: the loop condition guarantees the array is non-empty.
    while (state.items.length > MAX_TOASTS) dismissToast(state.items[0]!.id);

    if (timeout > 0) timers.set(id, setTimeout(() => dismissToast(id), timeout));
    return id;
}

export function clearToasts(): void {
    for (const t of [...state.items]) dismissToast(t.id);
}

export const toast = {
    success: (message: string, opts?: ToastOptions) => showToast('success', message, opts),
    info: (message: string, opts?: ToastOptions) => showToast('info', message, opts),
    warning: (message: string, opts?: ToastOptions) => showToast('warning', message, opts),
    error: (message: string, opts?: ToastOptions) => showToast('error', message, opts),
    dismiss: dismissToast,
    clear: clearToasts,
};

export function useToast() {
    return { toasts: readonly(state).items, ...toast };
}
