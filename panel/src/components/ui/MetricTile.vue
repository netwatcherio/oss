<script lang="ts" setup>
// One headline number with enough context to read it: a plain label, the
// value, a short caption saying what it is, and an optional hint that
// explains what good looks like. `tone` marks values that need attention.
//
//   <MetricTile label="Packet loss" value="0.4%" caption="3 of 720 pings lost"
//               hint="Share of pings that never came back…" tone="healthy" />
import InfoHint from './InfoHint.vue';
import type { LinkStatus } from '@/utils/status';

defineProps<{
  label: string;
  value: string;
  caption?: string;
  hint?: string;
  /** Only degraded and critical change the look; healthy stays neutral. */
  tone?: LinkStatus;
  /** Short qualifier shown next to the value, e.g. "Excellent". */
  badge?: string;
  /** Put the hint on the right edge (for tiles at the end of a row). */
  hintAlign?: 'start' | 'end';
}>();
</script>

<template>
  <div class="nw-metric" :class="tone ? `nw-metric--${tone}` : ''" data-testid="metric-tile">
    <div class="nw-metric__label">
      <span>{{ label }}</span>
      <InfoHint v-if="hint" :label="label" :text="hint" :align="hintAlign" />
    </div>
    <div class="nw-metric__value">
      {{ value }}
      <span v-if="badge" class="nw-metric__badge">{{ badge }}</span>
    </div>
    <div v-if="caption" class="nw-metric__caption">{{ caption }}</div>
  </div>
</template>

<style scoped>
.nw-metric {
  --tone-fg: var(--nw-text);
  min-width: 0;
  padding: 0.75rem 0.875rem;
  background: var(--nw-surface-sunken);
  border: 1px solid var(--nw-border);
  border-radius: var(--nw-radius, 8px);
}
.nw-metric--healthy { --tone-badge: var(--nw-status-healthy-fg); --tone-badge-bg: var(--nw-status-healthy-soft); }
.nw-metric--degraded {
  --tone-fg: var(--nw-status-degraded-fg);
  --tone-badge: var(--nw-status-degraded-fg);
  --tone-badge-bg: var(--nw-status-degraded-soft);
  background: var(--nw-status-degraded-soft);
  border-color: color-mix(in srgb, var(--nw-status-degraded) 40%, transparent);
}
.nw-metric--critical {
  --tone-fg: var(--nw-status-critical-fg);
  --tone-badge: var(--nw-status-critical-fg);
  --tone-badge-bg: var(--nw-status-critical-soft);
  background: var(--nw-status-critical-soft);
  border-color: color-mix(in srgb, var(--nw-status-critical) 40%, transparent);
}

.nw-metric__label {
  display: flex;
  align-items: center;
  gap: 0.25rem;
  font-size: 0.8rem;
  font-weight: 500;
  color: var(--nw-text-muted);
}
.nw-metric__value {
  margin-top: 0.125rem;
  font-size: 1.25rem;
  font-weight: 600;
  line-height: 1.3;
  font-variant-numeric: tabular-nums;
  color: var(--tone-fg);
}
.nw-metric__badge {
  display: inline-block;
  margin-left: 0.25rem;
  padding: 0.1rem 0.4rem;
  border-radius: 999px;
  font-size: 0.7rem;
  font-weight: 600;
  vertical-align: middle;
  color: var(--tone-badge, var(--nw-text-muted));
  background: var(--tone-badge-bg, var(--nw-surface-active));
}
.nw-metric__caption {
  margin-top: 0.125rem;
  font-size: 0.75rem;
  color: var(--nw-text-muted);
}
</style>
