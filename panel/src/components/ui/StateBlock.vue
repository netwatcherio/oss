<script lang="ts" setup>
// One look for a page's or panel's non-content states: loading, empty,
// error. Keeps copy, spacing and accessibility consistent across views.
//
//   <StateBlock v-if="loading" kind="loading" title="Loading agents…" />
//   <StateBlock v-else-if="error" kind="error" :message="error" action-label="Try again" @action="load" />
//   <StateBlock v-else-if="!items.length" icon="bi-server" title="No agents yet"
//               message="Create your first agent…" action-label="Create agent" :action-to="newUrl" />
//
// Extra buttons can go in the default slot.
import { computed } from 'vue';
import type { RouteLocationRaw } from 'vue-router';

const props = withDefaults(defineProps<{
  kind?: 'loading' | 'empty' | 'error';
  /** Bootstrap icon class, e.g. "bi-server". Defaults per kind. */
  icon?: string;
  title?: string;
  message?: string;
  actionLabel?: string;
  /** Route for the primary action; without it the action emits `action`. */
  actionTo?: RouteLocationRaw;
  actionIcon?: string;
  /** Less padding, for use inside cards and panels. */
  compact?: boolean;
}>(), { kind: 'empty' });

const emit = defineEmits<{ (e: 'action'): void }>();

const iconClass = computed(() => props.icon ?? (props.kind === 'error' ? 'bi-exclamation-triangle' : 'bi-inbox'));
const defaultActionIcon = computed(() => props.actionIcon ?? (props.kind === 'error' ? 'bi-arrow-clockwise' : 'bi-plus-lg'));
</script>

<template>
  <div
    class="nw-state"
    :class="[`nw-state--${kind}`, { 'nw-state--compact': compact }]"
    :role="kind === 'loading' ? 'status' : undefined"
    :aria-busy="kind === 'loading' ? 'true' : undefined"
    :data-testid="`state-${kind}`"
  >
    <span v-if="kind === 'loading'" class="spinner-border nw-state__spinner" aria-hidden="true"></span>
    <i v-else class="bi nw-state__icon" :class="iconClass" aria-hidden="true"></i>

    <h2 v-if="title" class="nw-state__title">{{ title }}</h2>
    <p v-if="message" class="nw-state__message" :role="kind === 'error' ? 'alert' : undefined">{{ message }}</p>

    <div v-if="actionLabel || $slots.default" class="nw-state__actions">
      <template v-if="actionLabel">
        <router-link v-if="actionTo" :to="actionTo" class="btn btn-primary">
          <i class="bi" :class="defaultActionIcon" aria-hidden="true"></i>&nbsp;{{ actionLabel }}
        </router-link>
        <button v-else type="button" class="btn btn-primary" @click="emit('action')">
          <i class="bi" :class="defaultActionIcon" aria-hidden="true"></i>&nbsp;{{ actionLabel }}
        </button>
      </template>
      <slot />
    </div>
  </div>
</template>

<style scoped>
.nw-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 4rem 2rem;
  color: var(--nw-text-muted);
}
.nw-state--compact { padding: 2rem 1rem; }

.nw-state__icon {
  font-size: 3rem;
  line-height: 1;
  color: var(--nw-text-subtle);
  margin-bottom: 1rem;
}
.nw-state--error .nw-state__icon { color: var(--nw-status-degraded); }
.nw-state--compact .nw-state__icon { font-size: 2rem; margin-bottom: 0.75rem; }

.nw-state__spinner {
  width: 2rem;
  height: 2rem;
  border-width: 0.2em;
  color: var(--nw-accent);
  margin-bottom: 1rem;
}

.nw-state__title {
  font-size: 1.125rem;
  font-weight: 600;
  color: var(--nw-text);
  margin: 0 0 0.375rem;
}
.nw-state--loading .nw-state__title { font-size: 0.95rem; font-weight: 500; color: var(--nw-text-muted); }

.nw-state__message {
  max-width: 32rem;
  margin: 0 0 1.25rem;
  font-size: 0.9rem;
}

.nw-state__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 0.5rem;
}
</style>
