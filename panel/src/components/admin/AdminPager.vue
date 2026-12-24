<script lang="ts" setup>
import { computed } from 'vue';
import { ADMIN_PAGE_SIZE } from '@/composables/useAdminList';

const props = defineProps<{ page: number; total: number; busy?: boolean }>();
const emit = defineEmits<{ (e: 'go', page: string): void }>();

const last = computed(() => Math.max(1, Math.ceil(props.total / ADMIN_PAGE_SIZE)));
const from = computed(() => (props.page - 1) * ADMIN_PAGE_SIZE + 1);
const to = computed(() => Math.min(props.page * ADMIN_PAGE_SIZE, props.total));
</script>

<template>
  <nav v-if="last > 1" class="adm-pager" aria-label="Pages">
    <button type="button" class="btn btn-sm btn-outline-secondary" :disabled="busy || page <= 1" @click="emit('go', String(page - 1))">
      <i class="bi bi-chevron-left" aria-hidden="true"></i> Previous
    </button>
    <span class="nw-num" aria-live="polite">{{ from }}–{{ to }} of {{ total }}</span>
    <button type="button" class="btn btn-sm btn-outline-secondary" :disabled="busy || page >= last" @click="emit('go', String(page + 1))">
      Next <i class="bi bi-chevron-right" aria-hidden="true"></i>
    </button>
  </nav>
</template>

<style scoped>
.adm-pager { display: flex; align-items: center; justify-content: center; gap: 1rem; padding: 0.75rem 1rem; border-top: 1px solid var(--nw-border); color: var(--nw-text-muted); font-size: 0.875rem; }
</style>
