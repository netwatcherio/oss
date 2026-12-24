<script lang="ts" setup>
import { onMounted, onUnmounted, ref, watch } from 'vue';
import StateBlock from '@/components/ui/StateBlock.vue';
import AgentStatusPill from '@/components/admin/AgentStatusPill.vue';
import * as adminService from '@/services/adminService';
import type { AdminAgent, GlobalAgentInfo } from '@/services/adminService';
import { confirmDialog } from '@/composables/useConfirm';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';

const PICK_LIMIT = 8;

const globals = ref<GlobalAgentInfo[]>([]);
const loading = ref(true);
const error = ref('');
const busyId = ref<number | null>(null);

async function load() {
  loading.value = true;
  try {
    globals.value = (await adminService.listGlobalAgents()).data ?? [];
    error.value = '';
  } catch (e) {
    error.value = errorMessage(e, 'Could not load global agents.');
  } finally {
    loading.value = false;
  }
}

// Picker for sharing another agent
const search = ref('');
const found = ref<AdminAgent[]>([]);
const foundTotal = ref(0);
const searching = ref(false);
const searchError = ref('');
let timer: ReturnType<typeof setTimeout> | undefined;
let seq = 0;

async function find() {
  const mine = ++seq;
  searching.value = true;
  try {
    const res = await adminService.listAgents({ q: search.value.trim(), limit: PICK_LIMIT });
    if (mine !== seq) return;
    found.value = res.data ?? [];
    foundTotal.value = res.total ?? 0;
    searchError.value = '';
  } catch (e) {
    if (mine === seq) searchError.value = errorMessage(e, 'Search failed.');
  } finally {
    if (mine === seq) searching.value = false;
  }
}
watch(search, () => { clearTimeout(timer); timer = setTimeout(find, 300); });
onMounted(() => { load(); find(); });
onUnmounted(() => { clearTimeout(timer); seq++; });

async function set(agent: { id: number; name: string }, isGlobal: boolean, bidirectional: boolean, done: string) {
  busyId.value = agent.id;
  try {
    await adminService.setAgentGlobalStatus(agent.id, isGlobal, bidirectional);
    toast.success(done);
  } catch (e) {
    toast.error(errorMessage(e, `Could not update ${agent.name}.`));
  } finally {
    // Reload either way, so a failed change snaps the switch back.
    await Promise.all([load(), find()]);
    busyId.value = null;
  }
}

async function share(a: AdminAgent) {
  if (!await confirmDialog({ title: `Share ${a.name} with every workspace?`, message: `It belongs to ${a.workspace_name}. Members of every other workspace will see it and can point probes at it.`, confirmLabel: 'Make global' })) return;
  await set(a, true, true, `${a.name} is now global`);
}

async function unshare(a: GlobalAgentInfo) {
  const n = a.cross_workspace_probes;
  if (!await confirmDialog({
    title: `Stop sharing ${a.name}?`,
    message: n > 0
      ? `${n === 1 ? '1 probe in another workspace targets' : `${n} probes in other workspaces target`} it. Those workspaces will no longer be able to pick this agent.`
      : 'No other workspace uses it at the moment.',
    confirmLabel: 'Stop sharing', destructive: true,
  })) return;
  await set(a, false, a.bidirectional_default, `${a.name} is no longer global`);
}
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Global agents</h1><p>Shared agents that every workspace can use as a probe target.</p></div>
    </header>

    <section class="adm-card">
      <div class="adm-card__head"><h2>Shared now <span class="adm-muted nw-num">{{ globals.length }}</span></h2></div>
      <div v-if="error && globals.length" class="alert alert-danger m-3" role="alert">{{ error }}</div>
      <StateBlock v-if="loading && !globals.length" compact kind="loading" title="Loading global agents…" />
      <StateBlock v-else-if="error && !globals.length" compact kind="error" :message="error" action-label="Try again" @action="load" />
      <StateBlock v-else-if="!globals.length" compact icon="bi-globe2" title="No global agents" message="Find an agent below and make it global to share it with every workspace." />
      <div v-else class="adm-scroll">
        <table class="adm-table" :aria-busy="loading">
          <thead><tr><th>Agent</th><th>Home workspace</th><th>Status</th><th class="is-num">Used by others</th><th title="New probes to this agent also create one back from it">Two-way probes</th><th>Version</th><th class="is-actions"><span class="visually-hidden">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="a in globals" :key="a.id" data-testid="global-row">
              <td><span class="adm-primary">{{ a.name }}</span><span class="adm-sub">ID {{ a.id }}</span></td>
              <td><router-link :to="`/admin/workspaces/${a.workspace_id}`">{{ a.workspace_name || `Workspace ${a.workspace_id}` }}</router-link></td>
              <td><AgentStatusPill :agent="a" /></td>
              <td class="is-num">{{ a.cross_workspace_probes }} {{ a.cross_workspace_probes === 1 ? 'probe' : 'probes' }}</td>
              <td>
                <div class="form-check form-switch m-0">
                  <input
                    class="form-check-input" type="checkbox" role="switch" :checked="a.bidirectional_default" :disabled="busyId === a.id" :aria-label="`Two-way probes by default for ${a.name}`"
                    @change="set(a, true, !a.bidirectional_default, `Two-way probes ${a.bidirectional_default ? 'off' : 'on'} for ${a.name}`)"
                  />
                </div>
              </td>
              <td class="adm-mono">{{ a.version || '–' }}</td>
              <td class="is-actions"><button type="button" class="btn btn-sm btn-outline-danger" :disabled="busyId === a.id" @click="unshare(a)">Stop sharing</button></td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>

    <section class="adm-card">
      <div class="adm-card__head">
        <div><h2>Share another agent</h2><p>Search by name, workspace, location or ID.</p></div>
        <div class="adm-search"><i class="bi bi-search" aria-hidden="true"></i><input v-model="search" type="search" class="form-control" placeholder="Search agents" aria-label="Search agents to share" /></div>
      </div>
      <StateBlock v-if="searchError" compact kind="error" :message="searchError" action-label="Try again" @action="find" />
      <StateBlock v-else-if="searching && !found.length" compact kind="loading" title="Searching…" />
      <StateBlock v-else-if="!found.length" compact icon="bi-hdd-network" title="No agents match" />
      <div v-else class="adm-scroll">
        <table class="adm-table" :aria-busy="searching">
          <thead class="visually-hidden"><tr><th>Agent</th><th>Status</th><th>Actions</th></tr></thead>
          <tbody>
            <tr v-for="a in found" :key="a.id">
              <td><span class="adm-primary">{{ a.name }}</span><span class="adm-sub">{{ a.workspace_name }}, ID {{ a.id }}</span></td>
              <td><AgentStatusPill :agent="a" /></td>
              <td class="is-actions">
                <span v-if="a.is_global" class="adm-pill adm-pill--accent">Global</span>
                <button v-else type="button" class="btn btn-sm btn-outline-primary" :disabled="busyId === a.id" @click="share(a)">Make global</button>
              </td>
            </tr>
          </tbody>
        </table>
        <p v-if="foundTotal > found.length" class="hint">Showing {{ found.length }} of {{ foundTotal }}. Search to narrow it down.</p>
      </div>
    </section>
  </div>
</template>

<style scoped>
.hint { margin: 0; padding: 0.625rem 1rem; border-top: 1px solid var(--nw-border); color: var(--nw-text-muted); font-size: 0.8125rem; }
.adm-card__head .adm-search { max-width: 22rem; }
</style>
