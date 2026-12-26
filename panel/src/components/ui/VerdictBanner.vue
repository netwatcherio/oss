<script lang="ts" setup>
// The plain-language answer at the top of a page: is this thing OK, and why.
// Status drives the colour and icon (shared vocabulary in utils/status.ts).
//
//   <VerdictBanner :status="v.status" :headline="v.headline" :detail="v.detail">
//     <template #facts> … optional key figures on the right … </template>
//   </VerdictBanner>
import { STATUS_ICON, STATUS_LABEL, type LinkStatus } from '@/utils/status';

withDefaults(defineProps<{
  status: LinkStatus;
  headline: string;
  detail?: string;
  /** Small line above the headline, e.g. the period the verdict covers. */
  context?: string;
}>(), {});
</script>

<template>
  <section class="nw-verdict" :class="`nw-verdict--${status}`" role="status" data-testid="verdict-banner">
    <i class="bi nw-verdict__icon" :class="STATUS_ICON[status]" aria-hidden="true"></i>
    <div class="nw-verdict__body">
      <div class="nw-verdict__meta">
        <span class="nw-verdict__status">{{ STATUS_LABEL[status] }}</span>
        <span v-if="context" class="nw-verdict__context">{{ context }}</span>
      </div>
      <h2 class="nw-verdict__headline">{{ headline }}</h2>
      <p v-if="detail" class="nw-verdict__detail">{{ detail }}</p>
      <slot />
    </div>
    <div v-if="$slots.facts" class="nw-verdict__facts">
      <slot name="facts" />
    </div>
  </section>
</template>

<style scoped>
.nw-verdict {
  --tone: var(--nw-status-unknown);
  --tone-soft: var(--nw-status-unknown-soft);
  --tone-fg: var(--nw-status-unknown-fg);
  display: flex;
  align-items: flex-start;
  gap: 1rem;
  padding: 1rem 1.25rem;
  margin-bottom: 1rem;
  background: var(--nw-surface);
  border: 1px solid color-mix(in srgb, var(--tone) 35%, var(--nw-border));
  border-radius: var(--nw-radius-lg, 12px);
}
.nw-verdict--healthy { --tone: var(--nw-status-healthy); --tone-soft: var(--nw-status-healthy-soft); --tone-fg: var(--nw-status-healthy-fg); }
.nw-verdict--degraded { --tone: var(--nw-status-degraded); --tone-soft: var(--nw-status-degraded-soft); --tone-fg: var(--nw-status-degraded-fg); }
.nw-verdict--critical { --tone: var(--nw-status-critical); --tone-soft: var(--nw-status-critical-soft); --tone-fg: var(--nw-status-critical-fg); }
.nw-verdict--blocked { --tone: var(--nw-status-blocked); --tone-soft: var(--nw-status-blocked-soft); --tone-fg: var(--nw-status-blocked-fg); }

.nw-verdict__icon {
  flex-shrink: 0;
  display: grid;
  place-items: center;
  width: 2.5rem;
  height: 2.5rem;
  border-radius: 50%;
  font-size: 1.25rem;
  line-height: 1;
  color: var(--tone-fg);
  background: var(--tone-soft);
}
.nw-verdict__body { flex: 1; min-width: 0; }
.nw-verdict__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 0.5rem;
  font-size: 0.75rem;
  margin-bottom: 0.125rem;
}
.nw-verdict__status {
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--tone-fg);
}
.nw-verdict__context { color: var(--nw-text-muted); }
.nw-verdict__headline {
  font-size: 1.125rem;
  font-weight: 600;
  line-height: 1.3;
  color: var(--nw-text);
  margin: 0;
}
.nw-verdict__detail {
  margin: 0.25rem 0 0;
  max-width: 70ch;
  font-size: 0.9rem;
  color: var(--nw-text-muted);
}
.nw-verdict__facts {
  display: flex;
  flex-wrap: wrap;
  gap: 1.5rem;
  align-self: center;
  flex-shrink: 0;
}

@media (max-width: 767.98px) {
  .nw-verdict { flex-wrap: wrap; }
  .nw-verdict__facts { width: 100%; gap: 1rem; padding-left: 3.5rem; }
}
</style>
