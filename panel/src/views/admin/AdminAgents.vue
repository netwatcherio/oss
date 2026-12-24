<script lang="ts" setup>
import { computed, onMounted, ref } from 'vue';
import StateBlock from '@/components/ui/StateBlock.vue';
import AdminPager from '@/components/admin/AdminPager.vue';
import AgentStatusPill from '@/components/admin/AgentStatusPill.vue';
import * as adminService from '@/services/adminService';
import type { AdminAgent } from '@/services/adminService';
import { useAdminList } from '@/composables/useAdminList';
import { useQueryState } from '@/composables/useQueryState';
import { fullDate, timeAgo } from '@/utils/timeAgo';

const status = useQueryState<string>('status', '', { allowed: ['', 'online', 'offline', 'never'] });
const version = useQueryState<string>('version', '');
const { query, page, pageNumber, rows, total, loading, error, filtered, load, clearFilters } =
  useAdminList<AdminAgent>(p => adminService.listAgents({ ...p, status: status.value, version: version.value }), [status, version]);

const known = ref<string[]>([]);
/** Always offers the selected version, even before (or without) the list. */
const versions = computed(() => Array.from(new Set([...known.value, version.value])).filter(Boolean));
onMounted(async () => {
  try {
    known.value = (await adminService.getStats()).versions.map(v => v.version || 'unknown');
  } catch { /* the filter just offers fewer options; the list reports its own errors */ }
});
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Agents</h1><p>Every agent on this controller. An agent counts as online if it checked in within the last 5 minutes.</p></div>
      <div class="adm-head__actions">
        <button type="button" class="btn btn-outline-secondary" :disabled="loading" @click="load"><i class="bi bi-arrow-clockwise" aria-hidden="true"></i> Refresh</button>
      </div>
    </header>

    <div class="adm-filters" role="search">
      <div class="adm-search"><i class="bi bi-search" aria-hidden="true"></i><input v-model="query" type="search" class="form-control" placeholder="Search name, workspace, location or ID" aria-label="Search agents" /></div>
      <select v-model="status" class="form-select" aria-label="Status">
        <option value="">Any status</option><option value="online">Online</option><option value="offline">Offline</option><option value="never">Never connected</option>
      </select>
      <select v-model="version" class="form-select" aria-label="Version">
        <option value="">Any version</option><option v-for="v in versions" :key="v" :value="v">{{ v === 'unknown' ? 'Not reported' : v }}</option>
      </select>
      <button v-if="filtered" type="button" class="btn btn-link" @click="clearFilters">Clear</button>
      <span class="adm-count nw-num" aria-live="polite">{{ total }} {{ total === 1 ? 'agent' : 'agents' }}</span>
    </div>

    <div v-if="error && rows.length" class="alert alert-danger" role="alert">{{ error }}</div>
    <div class="adm-card">
      <StateBlock v-if="loading && !rows.length" kind="loading" title="Loading agents…" />
      <StateBlock v-else-if="error && !rows.length" kind="error" title="Agents unavailable" :message="error" action-label="Try again" @action="load" />
      <StateBlock v-else-if="!rows.length && filtered" icon="bi-hdd-network" title="No agents match" action-label="Clear filters" action-icon="bi-x-lg" @action="clearFilters" />
      <StateBlock v-else-if="!rows.length" icon="bi-hdd-network" title="No agents yet" message="Agents are created inside a workspace." />
      <div v-else class="adm-scroll">
        <table class="adm-table" :aria-busy="loading">
          <thead><tr><th>Agent</th><th>Workspace</th><th>Status</th><th>Last seen</th><th>Version</th><th>Location</th></tr></thead>
          <tbody>
            <tr v-for="a in rows" :key="a.id" data-testid="agent-row">
              <td><span class="adm-primary">{{ a.name }}</span> <router-link v-if="a.is_global" to="/admin/global-agents" class="adm-pill adm-pill--accent">Global</router-link><span class="adm-sub">ID {{ a.id }}</span></td>
              <td><router-link :to="`/admin/workspaces/${a.workspace_id}`">{{ a.workspace_name || `Workspace ${a.workspace_id}` }}</router-link></td>
              <td><AgentStatusPill :agent="a" /></td>
              <td :title="fullDate(a.last_seen_at)">{{ timeAgo(a.last_seen_at) }}</td>
              <td class="adm-mono">{{ a.version || '–' }}</td>
              <td>{{ a.location || '–' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <AdminPager :page="pageNumber" :total="total" :busy="loading" @go="page = $event" />
    </div>
  </div>
</template>
