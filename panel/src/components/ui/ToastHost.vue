<script lang="ts" setup>
import { useToast, type ToastKind } from '@/composables/useToast';

const { toasts, dismiss } = useToast();

const ICON: Record<ToastKind, string> = {
  success: 'bi-check-circle-fill',
  info: 'bi-info-circle-fill',
  warning: 'bi-exclamation-triangle-fill',
  error: 'bi-x-octagon-fill',
};
</script>

<template>
  <!-- Errors are announced assertively; everything else politely. -->
  <div class="nw-toast-host" aria-live="polite" aria-relevant="additions">
    <TransitionGroup name="nw-toast">
      <div
        v-for="t in toasts"
        :key="t.id"
        class="nw-toast"
        :class="`nw-toast--${t.kind}`"
        :role="t.kind === 'error' ? 'alert' : 'status'"
        :data-testid="`toast-${t.kind}`"
      >
        <i class="bi nw-toast__icon" :class="ICON[t.kind]" aria-hidden="true"></i>
        <div class="nw-toast__body">
          <div v-if="t.title" class="nw-toast__title">{{ t.title }}</div>
          <div class="nw-toast__message">{{ t.message }}</div>
        </div>
        <button type="button" class="nw-toast__close" aria-label="Dismiss notification" @click="dismiss(t.id)">
          <i class="bi bi-x-lg" aria-hidden="true"></i>
        </button>
      </div>
    </TransitionGroup>
  </div>
</template>

<style scoped>
.nw-toast-host {
  position: fixed;
  right: 1rem;
  bottom: 1rem;
  z-index: 10060; /* above modals and the confirm dialog */
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  width: min(380px, calc(100vw - 2rem));
  pointer-events: none;
}

.nw-toast {
  pointer-events: auto;
  display: flex;
  align-items: center;
  gap: 0.625rem;
  padding: 0.75rem;
  background: var(--nw-surface);
  color: var(--nw-text);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius);
  box-shadow: var(--nw-shadow-pop);
  font-size: 0.875rem;
  line-height: 1.4;
}

.nw-toast--success { --toast-accent: var(--nw-status-healthy);  --toast-soft: var(--nw-status-healthy-soft); }
.nw-toast--info    { --toast-accent: var(--nw-accent);          --toast-soft: var(--nw-accent-soft); }
.nw-toast--warning { --toast-accent: var(--nw-status-degraded); --toast-soft: var(--nw-status-degraded-soft); }
.nw-toast--error   { --toast-accent: var(--nw-status-critical); --toast-soft: var(--nw-status-critical-soft); }

.nw-toast__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 1.75rem;
  height: 1.75rem;
  border-radius: 50%;
  background: var(--toast-soft);
  color: var(--toast-accent);
  font-size: 0.95rem;
}
.nw-toast__body { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.nw-toast__title { font-weight: 600; margin-bottom: 0.125rem; }
.nw-toast__message { color: var(--nw-text); }

.nw-toast__close {
  border: 0;
  background: transparent;
  color: var(--nw-text-muted);
  padding: 0.125rem 0.25rem;
  border-radius: var(--nw-radius-sm);
  line-height: 1;
}
.nw-toast__close:hover { color: var(--nw-text); background: var(--nw-surface-hover); }
.nw-toast__close:focus-visible { outline: 2px solid var(--nw-accent-ring); outline-offset: 1px; }

.nw-toast-enter-active,
.nw-toast-leave-active { transition: opacity 0.18s ease, transform 0.18s ease; }
.nw-toast-enter-from,
.nw-toast-leave-to { opacity: 0; transform: translateY(8px); }

@media (prefers-reduced-motion: reduce) {
  .nw-toast-enter-active,
  .nw-toast-leave-active { transition: none; }
}
</style>
