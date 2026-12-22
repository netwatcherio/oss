// Promise-based confirmation dialog, replacing window.confirm().
//
//   if (!await confirmDialog({ title: 'Delete rule?', message: `"${rule.name}" will be removed.`,
//                              confirmLabel: 'Delete', destructive: true })) return;
//
// <ConfirmDialog> in App.vue renders the pending request. Only one dialog is
// shown at a time; a second request while one is open resolves the first as
// cancelled so no caller is left hanging.

import { reactive, readonly } from 'vue';

export interface ConfirmOptions {
    title: string;
    message?: string;
    confirmLabel?: string;
    cancelLabel?: string;
    /** Styles the confirm button as dangerous (deletes, revokes). */
    destructive?: boolean;
}

interface Pending extends Required<Omit<ConfirmOptions, 'message'>> {
    message: string;
    resolve: (ok: boolean) => void;
}

const state = reactive({ pending: null as Pending | null });

export function confirmDialog(opts: ConfirmOptions): Promise<boolean> {
    if (state.pending) state.pending.resolve(false);
    return new Promise<boolean>(resolve => {
        state.pending = {
            title: opts.title,
            message: opts.message ?? '',
            confirmLabel: opts.confirmLabel ?? (opts.destructive ? 'Delete' : 'Confirm'),
            cancelLabel: opts.cancelLabel ?? 'Cancel',
            destructive: opts.destructive ?? false,
            resolve,
        };
    });
}

/** Called by <ConfirmDialog>; settles the pending request. */
export function settleConfirm(ok: boolean): void {
    const p = state.pending;
    if (!p) return;
    state.pending = null;
    p.resolve(ok);
}

export function useConfirm() {
    return { state: readonly(state), confirm: confirmDialog, settle: settleConfirm };
}
