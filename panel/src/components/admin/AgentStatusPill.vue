<script lang="ts" setup>
import { computed } from 'vue';
import { realDate } from '@/utils/timeAgo';

const props = defineProps<{ agent: { is_online: boolean; last_seen_at: string } }>();
const status = computed(() => {
  if (props.agent.is_online) return { cls: 'adm-pill--good', icon: 'bi-check-circle-fill', text: 'Online' };
  if (!realDate(props.agent.last_seen_at)) return { cls: '', icon: 'bi-dash-circle', text: 'Never connected' };
  return { cls: 'adm-pill--bad', icon: 'bi-x-circle-fill', text: 'Offline' };
});
</script>

<template>
  <span class="adm-pill" :class="status.cls"><i class="bi" :class="status.icon" aria-hidden="true"></i>{{ status.text }}</span>
</template>
