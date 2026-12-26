<script lang="ts" setup>
// Why a health score is what it is: the controller's one-sentence reason,
// then each thing that went into the score and how many points it cost.
import { computed } from 'vue';
import type { HealthVector } from './types';

const props = defineProps<{ health: HealthVector; title?: string }>();

const factors = computed(() => props.health.factors ?? []);
const tone = (score: number) => (score >= 75 ? 'ok' : score >= 55 ? 'warn' : 'bad');
const cost = (impact: number) => (impact >= 0.5 ? `−${impact.toFixed(impact < 10 ? 1 : 0)} pts` : 'no cost');
const provisional = computed(() => (props.health.confidence ?? 1) < 0.5);
</script>

<template>
  <div class="health-explain" data-testid="health-explain">
    <div v-if="title" class="he-title">{{ title }}</div>
    <p v-if="health.summary" class="he-summary">{{ health.summary }}</p>
    <ul v-if="factors.length" class="he-factors">
      <li v-for="f in factors" :key="f.key" class="he-factor" :class="{ 'he-factor--limit': f.key === health.limited_by }">
        <div class="he-row">
          <span class="he-label">{{ f.label }}</span>
          <span v-if="f.key === health.limited_by" class="he-chip">limits the score</span>
          <span class="he-cost" :class="`he-cost--${f.impact >= 0.5 ? tone(f.score) : 'ok'}`">{{ cost(f.impact) }}</span>
        </div>
        <div class="he-track" role="img" :aria-label="`${f.label}: ${Math.round(f.score)} out of 100`">
          <div class="he-fill" :class="`he-fill--${tone(f.score)}`" :style="{ width: `${Math.max(2, Math.min(100, f.score))}%` }"></div>
        </div>
        <div class="he-detail">{{ f.detail }}<template v-if="f.weight > 0"> · {{ Math.round(f.weight * 100) }}% of the score</template></div>
      </li>
    </ul>
    <p v-if="provisional" class="he-note"><i class="bi bi-hourglass-split" aria-hidden="true"></i> Few samples so far. The score will settle as more results arrive.</p>
  </div>
</template>

<style scoped>
.health-explain {
  flex: 1;
  min-width: 0;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  border-radius: 8px;
  padding: 12px 14px;
}
.he-title { font-size: 12px; font-weight: 600; color: var(--nw-text-muted); margin-bottom: 6px; }
.he-summary { margin: 0 0 10px; font-size: 13px; line-height: 1.45; color: var(--nw-text); max-width: 70ch; }
.he-factors { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 10px; }
.he-row { display: flex; align-items: baseline; gap: 8px; }
.he-label { font-size: 12px; font-weight: 600; color: var(--nw-text); }
.he-chip {
  font-size: 10px; font-weight: 600; padding: 1px 6px; border-radius: 999px;
  background: var(--nw-status-degraded-soft); color: var(--nw-status-degraded-fg);
}
.he-cost { margin-left: auto; font-size: 12px; font-weight: 600; font-variant-numeric: tabular-nums; }
.he-cost--ok { color: var(--nw-text-muted); font-weight: 500; }
.he-cost--warn { color: var(--nw-status-degraded-fg); }
.he-cost--bad { color: var(--nw-status-critical-fg); }
.he-track { height: 6px; margin: 4px 0; background: var(--nw-border); border-radius: 3px; overflow: hidden; }
.he-fill { height: 100%; border-radius: 3px; }
.he-fill--ok { background: var(--nw-status-healthy); }
.he-fill--warn { background: var(--nw-status-degraded); }
.he-fill--bad { background: var(--nw-status-critical); }
.he-detail { font-size: 11px; color: var(--nw-text-muted); line-height: 1.4; }
.he-note { margin: 10px 0 0; font-size: 11px; color: var(--nw-text-muted); }
</style>
