<script lang="ts" setup>
import { computed, ref } from 'vue';
import StateBlock from '@/components/ui/StateBlock.vue';
import * as adminService from '@/services/adminService';
import type { AgentConnection } from '@/services/adminService';
import { usePolling } from '@/composables/usePolling';
import { useQueryState } from '@/composables/useQueryState';
import { errorMessage } from '@/utils/errors';
import { durationSince, fullDate } from '@/utils/timeAgo';

const connections = ref<AgentConnection[] | null>(null);
const loading = ref(true);
const error = ref('');
const updatedAt = ref(0);
const live = ref(true);
const query = useQueryState<string>('q', '');
const groupBy = useQueryState<string>('group', 'workspace', { allowed: ['workspace', 'ip', 'none'] });

async function load() {
  loading.value = true;
  try {
    // Older controllers send null instead of [] when nothing is connected.
    connections.value = (await adminService.getDebugConnections()).connections ?? [];
    updatedAt.value = Date.now();
    error.value = '';
  } catch (e) {
    error.value = errorMessage(e, 'Could not load connections.');
  } finally {
    loading.value = false;
  }
}
usePolling(() => { if (live.value || !connections.value) return load(); }, 10_000);

const agentName = (c: AgentConnection) => c.agent_name || `Agent ${c.agent_id}`;
const workspaceName = (c: AgentConnection) => c.workspace_name || `Workspace ${c.workspace_id}`;

const shown = computed(() => {
  const q = query.value.trim().toLowerCase();
  return (connections.value ?? [])
    .filter(c => !q || [agentName(c), workspaceName(c), c.client_ip, String(c.agent_id)].some(v => v.toLowerCase().includes(q)))
    .sort((a, b) => Date.parse(b.connected_at) - Date.parse(a.connected_at));
});

const groups = computed(() => {
  const out = new Map<string, { name: string; link?: string; rows: AgentConnection[] }>();
  for (const c of shown.value) {
    const key = groupBy.value === 'ip' ? c.client_ip : groupBy.value === 'workspace' ? String(c.workspace_id) : '';
    let g = out.get(key);
    if (!g) {
      g = groupBy.value === 'workspace' ? { name: workspaceName(c), link: `/admin/workspaces/${c.workspace_id}`, rows: [] } : { name: key, rows: [] };
      out.set(key, g);
    }
    g.rows.push(c);
  }
  const list = [...out.values()];
  // Shared addresses are the interesting ones; workspaces read best by name.
  return list.sort((a, b) => (groupBy.value === 'ip' ? b.rows.length - a.rows.length : 0) || a.name.localeCompare(b.name));
});

const summary = computed(() => {
  const all = connections.value ?? [];
  const count = (f: (c: AgentConnection) => unknown) => new Set(all.map(f)).size;
  return `${count(c => c.agent_id)} agents connected from ${count(c => c.client_ip)} IP addresses across ${count(c => c.workspace_id)} workspaces.`;
});
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Connections</h1><p>{{ connections?.length ? summary : 'Agents holding a live WebSocket to this controller.' }}</p></div>
      <div class="adm-head__actions">
        <div class="form-check form-switch m-0">
          <input id="adm-live" v-model="live" class="form-check-input" type="checkbox" role="switch" /><label class="form-check-label" for="adm-live">Refresh every 10s</label>
        </div>
        <button type="button" class="btn btn-outline-secondary" :disabled="loading" @click="load"><i class="bi bi-arrow-clockwise" aria-hidden="true"></i> Refresh</button>
      </div>
    </header>

    <div v-if="connections?.length" class="adm-filters" role="search">
      <div class="adm-search"><i class="bi bi-search" aria-hidden="true"></i><input v-model="query" type="search" class="form-control" placeholder="Search agent, workspace or IP" aria-label="Search connections" /></div>
      <select v-model="groupBy" class="form-select" aria-label="Group by">
        <option value="workspace">Group by workspace</option><option value="ip">Group by IP address</option><option value="none">No grouping</option>
      </select>
      <span class="adm-count">Updated {{ new Date(updatedAt).toLocaleTimeString() }}</span>
    </div>

    <div v-if="error && connections" class="alert alert-warning" role="alert">{{ error }} Showing the last loaded connections.</div>
    <div class="adm-card">
      <StateBlock v-if="!connections && loading" kind="loading" title="Loading connections…" />
      <StateBlock v-else-if="!connections" kind="error" title="Connections unavailable" :message="error" action-label="Try again" @action="load" />
      <StateBlock v-else-if="!connections.length" icon="bi-plug" title="No agents connected" message="This page updates by itself when an agent connects." />
      <StateBlock v-else-if="!shown.length" icon="bi-plug" title="No connections match" action-label="Clear search" action-icon="bi-x-lg" @action="query = ''" />
      <div v-else class="adm-scroll">
        <table class="adm-table">
          <thead><tr><th>Agent</th><th v-if="groupBy !== 'workspace'">Workspace</th><th v-if="groupBy !== 'ip'">IP address</th><th>Connected for</th><th>Connection ID</th></tr></thead>
          <tbody v-for="g in groups" :key="g.name">
            <tr v-if="groupBy !== 'none'" class="adm-table__group">
              <th colspan="4" scope="rowgroup"><router-link v-if="g.link" :to="g.link">{{ g.name }}</router-link><span v-else class="adm-mono">{{ g.name }}</span> <span class="adm-muted nw-num">{{ g.rows.length }}</span></th>
            </tr>
            <tr v-for="c in g.rows" :key="c.conn_id">
              <td><span class="adm-primary">{{ agentName(c) }}</span><span class="adm-sub">ID {{ c.agent_id }}</span></td>
              <td v-if="groupBy !== 'workspace'"><router-link :to="`/admin/workspaces/${c.workspace_id}`">{{ workspaceName(c) }}</router-link></td>
              <td v-if="groupBy !== 'ip'" class="adm-mono">{{ c.client_ip }}</td>
              <td class="nw-num" :title="fullDate(c.connected_at)">{{ durationSince(c.connected_at, updatedAt) }}</td>
              <td class="adm-mono adm-muted" :title="c.conn_id">{{ c.conn_id.slice(0, 8) }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </div>
  </div>
</template>
