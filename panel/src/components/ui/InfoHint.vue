<script lang="ts" setup>
// A small "what does this mean?" button. Shows its text on hover, focus or
// tap, so it works with a mouse, a keyboard and a touch screen.
//
//   <InfoHint label="Jitter" text="How much the round-trip time varies…" />
import { ref } from 'vue';

let nextId = 0;

defineProps<{
  /** What is being explained; used for the accessible name. */
  label: string;
  text: string;
  /** Which edge of the button the popover lines up with. */
  align?: 'start' | 'end';
}>();

const id = `nw-hint-${++nextId}`;
const pinned = ref(false);
</script>

<template>
  <span class="nw-hint" :class="[{ 'nw-hint--open': pinned }, `nw-hint--${align ?? 'start'}`]">
    <button
      type="button"
      class="nw-hint__btn"
      :aria-label="`About ${label}`"
      :aria-describedby="id"
      :aria-expanded="pinned"
      @click.stop.prevent="pinned = !pinned"
      @blur="pinned = false"
      @keydown.esc="pinned = false"
    >
      <i class="bi bi-info-circle" aria-hidden="true"></i>
    </button>
    <span :id="id" class="nw-hint__pop" role="tooltip">{{ text }}</span>
  </span>
</template>

<style scoped>
.nw-hint { position: relative; display: inline-flex; vertical-align: middle; }
.nw-hint__btn {
  display: inline-grid;
  place-items: center;
  width: 1.25rem;
  height: 1.25rem;
  padding: 0;
  border: 0;
  border-radius: 50%;
  background: none;
  color: var(--nw-text-subtle);
  font-size: 0.8rem;
  line-height: 1;
  cursor: help;
}
.nw-hint__btn:hover { color: var(--nw-text); }
.nw-hint__btn:focus-visible { outline: 2px solid var(--nw-accent-ring); outline-offset: 1px; }

.nw-hint__pop {
  position: absolute;
  top: calc(100% + 6px);
  left: -0.5rem;
  z-index: 30;
  width: max-content;
  max-width: min(18rem, 70vw);
  padding: 0.5rem 0.75rem;
  border: 1px solid var(--nw-border-strong);
  border-radius: var(--nw-radius, 8px);
  background: var(--nw-surface);
  box-shadow: var(--nw-shadow-pop, 0 8px 24px rgba(0, 0, 0, 0.18));
  color: var(--nw-text);
  font-size: 0.8rem;
  font-weight: 400;
  line-height: 1.4;
  letter-spacing: normal;
  text-transform: none;
  text-align: left;
  white-space: normal;
  visibility: hidden;
  opacity: 0;
  transition: opacity 0.12s ease;
  pointer-events: none;
}
.nw-hint--end .nw-hint__pop { left: auto; right: -0.5rem; }
.nw-hint:hover .nw-hint__pop,
.nw-hint__btn:focus-visible + .nw-hint__pop,
.nw-hint--open .nw-hint__pop { visibility: visible; opacity: 1; }

@media (prefers-reduced-motion: reduce) {
  .nw-hint__pop { transition: none; }
}
</style>
