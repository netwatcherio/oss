<script lang="ts" setup>
import { nextTick, ref, watch } from 'vue';
import { useConfirm } from '@/composables/useConfirm';

const { state, settle } = useConfirm();

const dialogEl = ref<HTMLElement | null>(null);
const cancelBtn = ref<HTMLButtonElement | null>(null);
const confirmBtn = ref<HTMLButtonElement | null>(null);
let returnFocusTo: HTMLElement | null = null;

watch(() => state.pending, async (p, prev) => {
  if (p && !prev) {
    returnFocusTo = document.activeElement as HTMLElement | null;
    await nextTick();
    // Destructive actions start on Cancel so Enter can't delete by accident.
    (p.destructive ? cancelBtn.value : confirmBtn.value)?.focus();
  } else if (!p && prev) {
    returnFocusTo?.focus?.();
    returnFocusTo = null;
  }
});

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault();
    settle(false);
    return;
  }
  // Keep Tab inside the dialog.
  if (e.key === 'Tab' && dialogEl.value) {
    const focusable = Array.from(dialogEl.value.querySelectorAll<HTMLElement>('button'));
    if (focusable.length === 0) return;
    const first = focusable[0];
    const last = focusable[focusable.length - 1];
    if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
  }
}
</script>

<template>
  <Teleport to="body">
    <Transition name="nw-confirm">
      <div v-if="state.pending" class="nw-confirm-backdrop" @mousedown.self="settle(false)" @keydown="onKeydown">
        <div
          ref="dialogEl"
          class="nw-confirm"
          role="alertdialog"
          aria-modal="true"
          aria-labelledby="nw-confirm-title"
          :aria-describedby="state.pending.message ? 'nw-confirm-message' : undefined"
          data-testid="confirm-dialog"
        >
          <div class="nw-confirm__header">
            <i
              v-if="state.pending.destructive"
              class="bi bi-exclamation-triangle-fill nw-confirm__icon"
              aria-hidden="true"
            ></i>
            <h2 id="nw-confirm-title" class="nw-confirm__title">{{ state.pending.title }}</h2>
          </div>
          <p v-if="state.pending.message" id="nw-confirm-message" class="nw-confirm__message">
            {{ state.pending.message }}
          </p>
          <div class="nw-confirm__actions">
            <button ref="cancelBtn" type="button" class="btn btn-outline-secondary" @click="settle(false)">
              {{ state.pending.cancelLabel }}
            </button>
            <button
              ref="confirmBtn"
              type="button"
              class="btn"
              :class="state.pending.destructive ? 'btn-danger' : 'btn-primary'"
              data-testid="confirm-dialog-confirm"
              @click="settle(true)"
            >
              {{ state.pending.confirmLabel }}
            </button>
          </div>
        </div>
      </div>
    </Transition>
  </Teleport>
</template>

<style scoped>
.nw-confirm-backdrop {
  position: fixed;
  inset: 0;
  z-index: 10050; /* above every modal (highest is 9999) */
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1rem;
  background: rgba(15, 23, 42, 0.45);
}

.nw-confirm {
  width: min(440px, 100%);
  background: var(--nw-surface);
  color: var(--nw-text);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius-lg);
  box-shadow: var(--nw-shadow-pop);
  padding: 1.25rem 1.25rem 1rem;
}

.nw-confirm__header { display: flex; align-items: center; gap: 0.5rem; margin-bottom: 0.5rem; }
.nw-confirm__icon { color: var(--nw-status-critical); font-size: 1.125rem; }
.nw-confirm__title { font-size: 1.0625rem; font-weight: 600; margin: 0; }
.nw-confirm__message { color: var(--nw-text-muted); font-size: 0.9rem; margin: 0 0 1rem; overflow-wrap: anywhere; }
.nw-confirm__actions { display: flex; justify-content: flex-end; gap: 0.5rem; }

.nw-confirm-enter-active,
.nw-confirm-leave-active { transition: opacity 0.15s ease; }
.nw-confirm-enter-from,
.nw-confirm-leave-to { opacity: 0; }

@media (prefers-reduced-motion: reduce) {
  .nw-confirm-enter-active,
  .nw-confirm-leave-active { transition: none; }
}
</style>
