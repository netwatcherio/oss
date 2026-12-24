<script lang="ts" setup>
// Modal form for admin edits. Render it with v-if; `submit` fires on Enter or
// the primary button, `close` on Escape, Cancel or a backdrop press.
import { nextTick, onMounted, onUnmounted, ref } from 'vue';

const props = defineProps<{
  heading: string;
  submitText: string;
  busy?: boolean;
  error?: string;
  destructive?: boolean;
  submitDisabled?: boolean;
}>();
const emit = defineEmits<{ (e: 'submit'): void; (e: 'close'): void }>();

const box = ref<HTMLFormElement | null>(null);
const opener = document.activeElement as HTMLElement | null;

function close() {
  if (!props.busy) emit('close');
}

function focusable(): HTMLElement[] {
  return Array.from(box.value?.querySelectorAll<HTMLElement>('input, select, textarea, button') ?? [])
    .filter(el => !(el as HTMLButtonElement).disabled);
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.preventDefault();
    close();
  } else if (e.key === 'Tab') {
    const els = focusable();
    const first = els[0];
    const last = els[els.length - 1];
    if (!box.value?.contains(document.activeElement)) { e.preventDefault(); first?.focus(); }
    else if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last?.focus(); }
    else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first?.focus(); }
  }
}

// On document: disabling the focused submit button while saving drops focus to
// <body>, and Escape and Tab still have to work after that.
onMounted(async () => {
  document.addEventListener('keydown', onKeydown);
  await nextTick();
  focusable()[0]?.focus();
});
onUnmounted(() => {
  document.removeEventListener('keydown', onKeydown);
  opener?.focus?.();
});
</script>

<template>
  <Teleport to="body">
    <div class="adm-dialog-backdrop" @mousedown.self="close">
      <form ref="box" class="adm-dialog" role="dialog" aria-modal="true" aria-labelledby="adm-dialog-heading" @submit.prevent="emit('submit')">
        <h2 id="adm-dialog-heading">{{ heading }}</h2>
        <slot />
        <p v-if="error" class="adm-dialog__error" role="alert">{{ error }}</p>
        <div class="adm-dialog__actions">
          <button type="button" class="btn btn-outline-secondary" :disabled="busy" @click="close">Cancel</button>
          <button type="submit" class="btn" :class="destructive ? 'btn-danger' : 'btn-primary'" :disabled="busy || submitDisabled">
            <span v-if="busy" class="spinner-border spinner-border-sm me-1" aria-hidden="true"></span>{{ submitText }}
          </button>
        </div>
      </form>
    </div>
  </Teleport>
</template>

<style scoped>
.adm-dialog-backdrop { position: fixed; inset: 0; z-index: 1080; display: flex; align-items: center; justify-content: center; padding: 1rem; background: var(--nw-backdrop); }
.adm-dialog { width: min(460px, 100%); max-height: 100%; overflow-y: auto; padding: 1.25rem; background: var(--nw-surface); color: var(--nw-text); border: 1px solid var(--nw-border); border-radius: var(--nw-radius-lg); box-shadow: var(--nw-shadow-pop); }
.adm-dialog h2 { font-size: 1.125rem; font-weight: 600; margin: 0 0 1rem; overflow-wrap: anywhere; }
.adm-dialog__error { margin: 0 0 1rem; padding: 0.5rem 0.75rem; border-radius: var(--nw-radius); background: var(--nw-status-critical-soft); color: var(--nw-status-critical-fg); font-size: 0.875rem; }
.adm-dialog__actions { display: flex; justify-content: flex-end; gap: 0.5rem; margin-top: 1.25rem; }
</style>
