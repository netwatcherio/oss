<script lang="ts" setup>
// Site-wide defaults for voice-quality findings. Blank fields inherit the
// built-in default; a workspace can still override any of these for itself.
import { computed, onMounted, reactive, ref } from 'vue';
import { onBeforeRouteLeave } from 'vue-router';
import StateBlock from '@/components/ui/StateBlock.vue';
import * as adminService from '@/services/adminService';
import type { VoiceThresholds } from '@/services/adminService';
import { confirmDialog } from '@/composables/useConfirm';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';

interface Field { key: string; name: string; unit?: string; }
const GROUPS: { heading: string; about: string; fields: Field[] }[] = [
  { heading: 'Jitter', about: 'When varying delay is reported.', fields: [
    { key: 'warning_jitter_ms', name: 'Warning at', unit: 'ms' },
    { key: 'critical_jitter_ms', name: 'Critical at', unit: 'ms' },
    { key: 'jitter_spike_multiplier', name: 'Spike over baseline', unit: '×' },
  ] },
  { heading: 'Packet loss', about: 'New loss is loss that appears after a quiet baseline.', fields: [
    { key: 'warning_loss_pct', name: 'Warning at', unit: '%' },
    { key: 'critical_loss_pct', name: 'Critical at', unit: '%' },
    { key: 'new_loss_baseline_max_pct', name: 'New loss: baseline below', unit: '%' },
    { key: 'new_loss_current_min_pct', name: 'New loss: now at least', unit: '%' },
    { key: 'out_of_sequence_pct', name: 'Out-of-order packets', unit: '%' },
  ] },
  { heading: 'Latency-only problems', about: 'High delay hurting calls without packet loss.', fields: [
    { key: 'latency_only_min_ms', name: 'Latency at least', unit: 'ms' },
    { key: 'latency_only_max_loss_pct', name: 'Loss below', unit: '%' },
    { key: 'latency_only_max_mos', name: 'MOS below' },
  ] },
  { heading: 'One-way problems', about: 'When one direction is much worse than the other.', fields: [
    { key: 'asymmetry_mos_ratio_min', name: 'Return / forward MOS ratio below' },
    { key: 'asymmetry_min_forward_mos', name: 'Only if forward MOS above' },
  ] },
  { heading: 'MOS grades', about: 'Lowest score for each grade. Anything lower is critical.', fields: [
    { key: 'excellent_mos', name: 'Excellent from' },
    { key: 'good_mos', name: 'Good from' },
    { key: 'fair_mos', name: 'Fair from' },
    { key: 'poor_mos', name: 'Poor from' },
  ] },
  { heading: 'Congestion', about: 'Two of these exceeded is moderate congestion. Mild and severe scale with them.', fields: [
    { key: 'congestion_jitter_ms', name: 'Jitter above', unit: 'ms' },
    { key: 'congestion_loss_pct', name: 'Loss above', unit: '%' },
    { key: 'congestion_latency_ms', name: 'Latency above', unit: 'ms' },
  ] },
];
const KEYS = GROUPS.flatMap(g => g.fields.map(f => f.key));
const CODECS = ['G.711', 'G.729', 'G.723', 'Opus'];

const defaults = ref<VoiceThresholds | null>(null);
const override = ref<VoiceThresholds>({});
// v-model.number yields '' for an emptied input
const form = reactive<Record<string, number | string>>({});
const codec = ref('');
const saving = ref(false);
const loadError = ref('');
const saveError = ref('');

function apply(o: VoiceThresholds | undefined) {
  override.value = o ?? {};
  for (const k of KEYS) form[k] = Number(override.value[k]) || '';
  codec.value = String(override.value.codec ?? '');
}

async function load() {
  loadError.value = '';
  try {
    const [d, current] = await Promise.all([adminService.getDefaultVoiceThresholds(), adminService.getVoiceThresholds()]);
    apply(current.override);
    defaults.value = d;
  } catch (e) {
    loadError.value = errorMessage(e, 'Could not load the thresholds.');
  }
}
onMounted(load);

const dirty = computed(() => codec.value !== String(override.value.codec ?? '')
  || KEYS.some(k => (Number(form[k]) || 0) !== (Number(override.value[k]) || 0)));
const overridden = computed(() => KEYS.filter(k => Number(override.value[k]) > 0).length + (override.value.codec ? 1 : 0));

async function save() {
  saving.value = true;
  saveError.value = '';
  // Start from the stored override: it may hold fields only the API can set.
  const body: VoiceThresholds = { ...override.value, codec: codec.value };
  for (const k of KEYS) body[k] = Number(form[k]) || 0;
  try {
    apply((await adminService.setVoiceThresholds(body)).override);
    toast.success('Voice thresholds saved');
  } catch (e) {
    saveError.value = errorMessage(e, 'Could not save the thresholds.');
  } finally {
    saving.value = false;
  }
}

async function reset() {
  if (!await confirmDialog({ title: 'Go back to the built-in defaults?', message: 'This clears every site-wide threshold. Workspace overrides stay as they are.', confirmLabel: 'Reset all', destructive: true })) return;
  saving.value = true;
  saveError.value = '';
  try {
    await adminService.clearVoiceThresholds();
    apply(undefined);
    toast.success('Back to the built-in defaults');
  } catch (e) {
    saveError.value = errorMessage(e, 'Could not reset the thresholds.');
  } finally {
    saving.value = false;
  }
}

onBeforeRouteLeave(() => !dirty.value
  || confirmDialog({ title: 'Leave without saving?', message: 'Your threshold changes will be lost.', confirmLabel: 'Leave', cancelLabel: 'Stay', destructive: true }));
</script>

<template>
  <div>
    <header class="adm-head">
      <div>
        <h1>Voice thresholds</h1>
        <p>When voice reports flag a problem, for every workspace that hasn't set its own. Leave a field blank to use the built-in default shown in it.</p>
      </div>
    </header>

    <StateBlock v-if="loadError" kind="error" title="Thresholds unavailable" :message="loadError" action-label="Try again" @action="load" />
    <StateBlock v-else-if="!defaults" kind="loading" title="Loading thresholds…" />

    <form v-else @submit.prevent="save">
      <div class="groups">
        <fieldset v-for="g in GROUPS" :key="g.heading" class="adm-card group">
          <legend>{{ g.heading }}</legend>
          <p>{{ g.about }}</p>
          <label v-for="f in g.fields" :key="f.key" class="row-field">
            <span>{{ f.name }}</span>
            <span class="input-group input-group-sm">
              <input v-model.number="form[f.key]" type="number" step="any" min="0.01" class="form-control" :class="{ 'is-set': form[f.key] !== '' }" :placeholder="String(defaults[f.key])" />
              <span v-if="f.unit" class="input-group-text">{{ f.unit }}</span>
            </span>
          </label>
        </fieldset>
        <fieldset class="adm-card group">
          <legend>Codec</legend>
          <p>Scales the jitter and loss limits to what the codec tolerates.</p>
          <label class="row-field">
            <span>Assumed codec</span>
            <select v-model="codec" class="form-select form-select-sm">
              <option value="">{{ defaults.codec }} (default)</option>
              <option v-for="c in CODECS.filter(c => c !== defaults?.codec || c === codec)" :key="c" :value="c">{{ c }}</option>
            </select>
          </label>
        </fieldset>
      </div>

      <p v-if="saveError" class="alert alert-danger mt-3 mb-0" role="alert">{{ saveError }}</p>
      <div class="bar">
        <span class="adm-muted">{{ dirty ? 'Unsaved changes' : overridden ? `${overridden} changed from the defaults` : 'Using the built-in defaults' }}</span>
        <button type="button" class="btn btn-outline-secondary" :disabled="saving || (!overridden && !dirty)" @click="reset">Reset all</button>
        <button type="submit" class="btn btn-primary" :disabled="saving || !dirty">Save</button>
      </div>
    </form>
  </div>
</template>

<style scoped>
.groups { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(320px, 100%), 1fr)); gap: 1rem; }
.group { margin: 0; padding: 1rem; min-width: 0; }
.group legend { float: left; width: 100%; font-size: 1rem; font-weight: 600; margin: 0; color: var(--nw-text); }
.group p { clear: both; margin: 0 0 0.75rem; color: var(--nw-text-muted); font-size: 0.8125rem; }
.row-field { display: flex; align-items: center; justify-content: space-between; gap: 1rem; padding: 0.25rem 0; font-size: 0.875rem; color: var(--nw-text); }
.row-field > :last-child { width: 9rem; flex: none; }
.is-set { font-weight: 600; }
.bar { position: sticky; bottom: 0; display: flex; align-items: center; gap: 0.5rem; margin-top: 1rem; padding: 0.75rem 0; background: var(--nw-bg); border-top: 1px solid var(--nw-border); }
.bar > span { margin-right: auto; font-size: 0.875rem; }
</style>
