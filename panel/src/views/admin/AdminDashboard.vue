<script lang="ts" setup>
import { computed, ref } from 'vue';
import StateBlock from '@/components/ui/StateBlock.vue';
import * as adminService from '@/services/adminService';
import type { AdminStats, WorkspaceStats } from '@/services/adminService';
import { usePolling } from '@/composables/usePolling';
import { errorMessage } from '@/utils/errors';

const MAX_WORKSPACES = 8;

const stats = ref<AdminStats | null>(null);
const workspaces = ref<WorkspaceStats[]>([]);
const loading = ref(true);
const error = ref('');

async function load() {
  loading.value = true;
  try {
    const [s, w] = await Promise.all([adminService.getStats(), adminService.getWorkspaceStats()]);
    stats.value = s;
    workspaces.value = w.data ?? [];
    error.value = '';
  } catch (e) {
    error.value = errorMessage(e, 'Could not load the overview.');
  } finally {
    loading.value = false;
  }
}
const { refresh } = usePolling(load, 30_000);

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

const kpis = computed(() => {
  const s = stats.value;
  if (!s) return [];
  const offline = s.total_agents - s.active_agents - s.never_seen_agents;
  return [
    { to: '/admin/agents', name: 'Agents online', num: `${s.active_agents} / ${s.total_agents}`, note: `${offline} offline, ${s.never_seen_agents} never connected` },
    { to: '/admin/workspaces', name: 'Workspaces', num: s.total_workspaces, note: plural(s.total_probes, 'probe') },
    { to: '/admin/users', name: 'Users', num: s.total_users, note: `${plural(s.admin_users, 'site admin')}, ${s.pending_users} invited` },
  ];
});

const down = computed(() => workspaces.value
  .filter(w => w.agent_count > w.active_agents)
  .sort((a, b) => (b.agent_count - b.active_agents) - (a.agent_count - a.active_agents)));

const versions = computed(() => {
  const list = stats.value?.versions ?? [];
  const max = Math.max(1, ...list.map(v => v.count));
  return list.map(v => ({ ...v, width: `${(v.count / max) * 100}%`, query: v.version || 'unknown' }));
});
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Site administration</h1><p>Everything on this controller, across all workspaces.</p></div>
      <div class="adm-head__actions">
        <button type="button" class="btn btn-outline-secondary" :disabled="loading" @click="refresh">
          <i class="bi bi-arrow-clockwise" aria-hidden="true"></i> Refresh
        </button>
      </div>
    </header>

    <div v-if="error && stats" class="alert alert-warning" role="alert">{{ error }} Showing the last loaded numbers.</div>

    <StateBlock v-if="!stats && loading" kind="loading" title="Loading overview…" />
    <StateBlock v-else-if="!stats" kind="error" title="Overview unavailable" :message="error" action-label="Try again" @action="refresh" />

    <template v-else>
      <div class="kpis">
        <router-link v-for="k in kpis" :key="k.name" :to="k.to" class="kpi">
          <span class="kpi__name">{{ k.name }}</span>
          <span class="kpi__num nw-num">{{ k.num }}</span>
          <span class="kpi__note">{{ k.note }}</span>
        </router-link>
      </div>

      <div class="cols">
        <section class="adm-card">
          <div class="adm-card__head">
            <div><h2>Workspaces with agents down</h2><p>Offline or never connected, most affected first.</p></div>
            <router-link to="/admin/workspaces" class="adm-link">All workspaces</router-link>
          </div>
          <StateBlock v-if="!down.length" compact icon="bi-check-circle" title="Every agent is online" />
          <div v-else class="adm-scroll">
            <table class="adm-table">
              <thead><tr><th>Workspace</th><th class="is-num">Down</th><th class="is-num">Online</th><th class="is-num">Probes</th></tr></thead>
              <tbody>
                <tr v-for="w in down.slice(0, MAX_WORKSPACES)" :key="w.workspace_id">
                  <td><router-link :to="`/admin/workspaces/${w.workspace_id}`" class="adm-primary">{{ w.workspace_name }}</router-link></td>
                  <td class="is-num">{{ w.agent_count - w.active_agents }}</td>
                  <td class="is-num">{{ w.active_agents }} / {{ w.agent_count }}</td>
                  <td class="is-num">{{ w.probe_count }}</td>
                </tr>
              </tbody>
            </table>
            <p v-if="down.length > MAX_WORKSPACES" class="more">and {{ down.length - MAX_WORKSPACES }} more</p>
          </div>
        </section>

        <section class="adm-card">
          <div class="adm-card__head"><div><h2>Agent versions</h2><p>Select one to list its agents.</p></div></div>
          <StateBlock v-if="!versions.length" compact icon="bi-hdd-network" title="No agents yet" />
          <ul v-else class="versions">
            <li v-for="v in versions" :key="v.query">
              <router-link :to="{ path: '/admin/agents', query: { version: v.query } }">
                <span class="adm-mono">{{ v.version || 'Not reported' }}</span>
                <span class="nw-num">{{ v.count }}</span>
                <span class="versions__bar" aria-hidden="true"><span :style="{ width: v.width }"></span></span>
              </router-link>
            </li>
          </ul>
        </section>
      </div>
    </template>
  </div>
</template>

<style scoped>
.kpis { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 1rem; margin-bottom: 1.25rem; }
.kpi { display: flex; flex-direction: column; padding: 1rem; background: var(--nw-surface); border: 1px solid var(--nw-border); border-radius: var(--nw-radius-lg); text-decoration: none; color: var(--nw-text); }
.kpi:hover { border-color: var(--nw-accent); }
.kpi:focus-visible { outline: none; box-shadow: var(--nw-focus-ring); }
.kpi__name { font-size: 0.875rem; color: var(--nw-text-muted); }
.kpi__num { font-size: 1.75rem; font-weight: 600; line-height: 1.3; }
.kpi__note { font-size: 0.8125rem; color: var(--nw-text-muted); }

.cols { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 1fr); gap: 1.25rem; align-items: start; }
.cols > .adm-card { margin-top: 0; }
@media (max-width: 900px) { .cols { grid-template-columns: minmax(0, 1fr); } }
.more { margin: 0; padding: 0.625rem 1rem; border-top: 1px solid var(--nw-border); color: var(--nw-text-muted); font-size: 0.8125rem; }

.versions { list-style: none; margin: 0; padding: 0.5rem; }
.versions a { display: grid; grid-template-columns: 1fr auto; gap: 0.25rem 1rem; padding: 0.5rem; border-radius: var(--nw-radius); color: var(--nw-text); text-decoration: none; font-size: 0.875rem; }
.versions a:hover { background: var(--nw-surface-hover); }
.versions__bar { grid-column: 1 / -1; height: 6px; border-radius: 3px; background: var(--nw-surface-active); overflow: hidden; }
.versions__bar > span { display: block; height: 100%; border-radius: 3px; background: var(--nw-series-1); }
</style>
