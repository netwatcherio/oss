<script lang="ts" setup generic="T extends string">
// Accessible segmented tab bar (WAI-ARIA tabs pattern).
//
//   <TabBar v-model="tab" :tabs="[{ id: 'overview', label: 'Overview', icon: 'bi-grid' }]" id-prefix="agent" />
//   <section v-show="tab === 'overview'" v-bind="tabPanelAttrs('agent', 'overview')">…</section>
//
// Arrow keys / Home / End move between tabs and select them (automatic
// activation); only the selected tab is in the Tab order.
import { ref } from 'vue';

export interface TabItem<Id extends string = string> {
  id: Id;
  label: string;
  icon?: string;
  badge?: string | number | null;
}

const props = defineProps<{
  tabs: TabItem<T>[];
  modelValue: T;
  /** Prefix for element ids, linking tabs to their panels. Unique per page. */
  idPrefix: string;
  ariaLabel?: string;
}>();

const emit = defineEmits<{ (e: 'update:modelValue', id: T): void }>();

const buttons = ref<HTMLButtonElement[]>([]);

function select(id: T, focus = false) {
  if (id !== props.modelValue) emit('update:modelValue', id);
  if (focus) {
    const idx = props.tabs.findIndex(t => t.id === id);
    buttons.value[idx]?.focus();
  }
}

function onKeydown(e: KeyboardEvent, index: number) {
  const n = props.tabs.length;
  let next: number | null = null;
  if (e.key === 'ArrowRight' || e.key === 'ArrowDown') next = (index + 1) % n;
  else if (e.key === 'ArrowLeft' || e.key === 'ArrowUp') next = (index - 1 + n) % n;
  else if (e.key === 'Home') next = 0;
  else if (e.key === 'End') next = n - 1;
  if (next === null) return;
  e.preventDefault();
  select(props.tabs[next].id, true);
}
</script>

<script lang="ts">
/** Attributes for a panel controlled by a <TabBar> with the same prefix. */
export function tabPanelAttrs(idPrefix: string, id: string) {
  return {
    id: `${idPrefix}-panel-${id}`,
    role: 'tabpanel',
    'aria-labelledby': `${idPrefix}-tab-${id}`,
    tabindex: 0,
  };
}
</script>

<template>
  <div class="nw-tabs" role="tablist" :aria-label="ariaLabel">
    <button
      v-for="(tab, i) in tabs"
      :key="tab.id"
      ref="buttons"
      type="button"
      role="tab"
      class="nw-tab"
      :class="{ active: tab.id === modelValue }"
      :id="`${idPrefix}-tab-${tab.id}`"
      :aria-selected="tab.id === modelValue"
      :aria-controls="`${idPrefix}-panel-${tab.id}`"
      :tabindex="tab.id === modelValue ? 0 : -1"
      @click="select(tab.id)"
      @keydown="onKeydown($event, i)"
    >
      <i v-if="tab.icon" class="bi" :class="tab.icon" aria-hidden="true"></i>
      {{ tab.label }}
      <span v-if="tab.badge != null && tab.badge !== ''" class="nw-tab__badge">{{ tab.badge }}</span>
    </button>
  </div>
</template>

<style scoped>
.nw-tabs {
  display: flex;
  gap: 0.5rem;
  margin-bottom: 1.5rem;
  padding: 0.25rem;
  background: var(--bs-secondary-bg);
  border-radius: 12px;
  border: 1px solid var(--bs-border-color);
}

.nw-tab {
  flex: 1;
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border: none;
  border-radius: 10px;
  background: transparent;
  color: var(--bs-secondary-color);
  font-weight: 500;
  font-size: 0.9rem;
  cursor: pointer;
  transition: background-color 0.2s, color 0.2s, box-shadow 0.2s;
  white-space: nowrap;
}
.nw-tab:hover { color: var(--bs-body-color); background: var(--bs-tertiary-bg); }
.nw-tab.active {
  background: var(--bs-body-bg);
  color: var(--bs-body-color);
  box-shadow: 0 2px 8px rgba(var(--bs-dark-rgb), 0.1);
  font-weight: 600;
}
.nw-tab:focus-visible { outline: 2px solid var(--nw-accent-ring); outline-offset: 1px; }

.nw-tab__badge {
  padding: 0.125rem 0.5rem;
  background: var(--bs-primary);
  color: var(--bs-white);
  border-radius: 999px;
  font-size: 0.7rem;
  font-weight: 600;
  margin-left: 0.25rem;
}

@media (max-width: 640px) {
  .nw-tabs { flex-wrap: wrap; }
  .nw-tab { flex: 1 1 calc(50% - 0.25rem); padding: 0.625rem 0.5rem; font-size: 0.8rem; }
}

@media (prefers-reduced-motion: reduce) {
  .nw-tab { transition: none; }
}
</style>
