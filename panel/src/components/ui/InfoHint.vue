<script lang="ts" setup>
// A small "what does this mean?" button. Shows its text on hover, focus or
// tap, so it works with a mouse, a keyboard and a touch screen.
//
//   <InfoHint label="Jitter" text="How much the round-trip time varies…" />
import { nextTick, ref } from 'vue';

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
const pop = ref<HTMLElement | null>(null);

// Nudge the popover sideways so it stays on screen: on a phone the button is
// often near the right edge and the popover would run past it.
async function place() {
  await nextTick();
  const el = pop.value;
  if (!el) return;
  el.style.left = '';
  el.style.right = '';
  const box = el.getBoundingClientRect();
  if (!box.width) return;
  const margin = 8;
  const over = box.right - (document.documentElement.clientWidth - margin);
  const shift = over > 0 ? -over : box.left < margin ? margin - box.left : 0;
  // Move the box itself (not a transform) so the page's scroll width shrinks too.
  if (shift) {
    el.style.left = `${el.offsetLeft + Math.round(shift)}px`;
    el.style.right = 'auto';
  }
}

function toggle() {
  pinned.value = !pinned.value;
  if (pinned.value) place();
}
</script>

<template>
  <span class="nw-hint" :class="[{ 'nw-hint--open': pinned }, `nw-hint--${align ?? 'start'}`]" @mouseenter="place">
    <button
      type="button"
      class="nw-hint__btn"
      :aria-label="`About ${label}`"
      :aria-describedby="id"
      :aria-expanded="pinned"
      @click.stop.prevent="toggle"
      @focus="place"
      @blur="pinned = false"
      @keydown.esc="pinned = false"
    >
      <i class="bi bi-info-circle" aria-hidden="true"></i>
    </button>
    <span :id="id" ref="pop" class="nw-hint__pop" role="tooltip">{{ text }}</span>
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
  max-width: min(18rem, calc(100vw - 2rem));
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
  /* display, not visibility: a hidden popover must not widen the page. */
  display: none;
  pointer-events: none;
}
.nw-hint--end .nw-hint__pop { left: auto; right: -0.5rem; }
.nw-hint:hover .nw-hint__pop,
.nw-hint__btn:focus-visible + .nw-hint__pop,
.nw-hint--open .nw-hint__pop { display: block; }
</style>
