<script lang="ts" setup>
import { ref } from 'vue';
import StateBlock from '@/components/ui/StateBlock.vue';
import AdminPager from '@/components/admin/AdminPager.vue';
import WorkspaceDeleteDialog from '@/components/admin/WorkspaceDeleteDialog.vue';
import WorkspaceEditDialog from '@/components/admin/WorkspaceEditDialog.vue';
import * as adminService from '@/services/adminService';
import type { AdminWorkspaceRow } from '@/services/adminService';
import { useAdminList } from '@/composables/useAdminList';
import { fullDate, shortDate } from '@/utils/timeAgo';

const { query, page, pageNumber, rows, total, loading, error, load, clearFilters } =
  useAdminList<AdminWorkspaceRow>(p => adminService.listWorkspaces(p));

const editing = ref<AdminWorkspaceRow | null>(null);
const deleting = ref<AdminWorkspaceRow | null>(null);

function changed() {
  editing.value = null;
  deleting.value = null;
  load();
}
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Workspaces</h1><p>Open one to manage its members, owner and agents.</p></div>
    </header>

    <div class="adm-filters" role="search">
      <div class="adm-search"><i class="bi bi-search" aria-hidden="true"></i><input v-model="query" type="search" class="form-control" placeholder="Search name, description or owner email" aria-label="Search workspaces" /></div>
      <button v-if="query" type="button" class="btn btn-link" @click="clearFilters">Clear</button>
      <span class="adm-count nw-num" aria-live="polite">{{ total }} {{ total === 1 ? 'workspace' : 'workspaces' }}</span>
    </div>

    <div v-if="error && rows.length" class="alert alert-danger" role="alert">{{ error }}</div>
    <div class="adm-card">
      <StateBlock v-if="loading && !rows.length" kind="loading" title="Loading workspaces…" />
      <StateBlock v-else-if="error && !rows.length" kind="error" title="Workspaces unavailable" :message="error" action-label="Try again" @action="load" />
      <StateBlock v-else-if="!rows.length && query" icon="bi-folder2-open" title="No workspaces match" action-label="Clear search" action-icon="bi-x-lg" @action="clearFilters" />
      <StateBlock v-else-if="!rows.length" icon="bi-folder2-open" title="No workspaces yet" message="They appear here as soon as someone creates one." />
      <div v-else class="adm-scroll">
        <table class="adm-table" :aria-busy="loading">
          <thead><tr><th>Workspace</th><th>Owner</th><th class="is-num">Members</th><th class="is-num">Agents online</th><th class="is-num">Probes</th><th>Created</th><th class="is-actions"><span class="visually-hidden">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="w in rows" :key="w.id" data-testid="workspace-row">
              <td><router-link :to="`/admin/workspaces/${w.id}`" class="adm-primary">{{ w.name || `Workspace ${w.id}` }}</router-link><span v-if="w.description" class="adm-sub">{{ w.description }}</span></td>
              <td>
                <template v-if="w.owner_email">{{ w.owner_name || w.owner_email }}<span v-if="w.owner_name" class="adm-sub">{{ w.owner_email }}</span></template>
                <span v-else class="adm-pill adm-pill--warn" title="The owner's account no longer exists">No owner</span>
              </td>
              <td class="is-num">{{ w.member_count }}</td>
              <td class="is-num"><span v-if="!w.agent_count" class="adm-muted">None</span><template v-else>{{ w.active_agents }} / {{ w.agent_count }}</template></td>
              <td class="is-num">{{ w.probe_count }}</td>
              <td :title="fullDate(w.created_at)">{{ shortDate(w.created_at) }}</td>
              <td class="is-actions">
                <button type="button" class="adm-icon-btn" title="Edit" :aria-label="`Edit ${w.name}`" @click="editing = w"><i class="bi bi-pencil" aria-hidden="true"></i></button>
                <button type="button" class="adm-icon-btn adm-icon-btn--danger" title="Delete" :aria-label="`Delete ${w.name}`" @click="deleting = w"><i class="bi bi-trash" aria-hidden="true"></i></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <AdminPager :page="pageNumber" :total="total" :busy="loading" @go="page = $event" />
    </div>

    <WorkspaceEditDialog v-if="editing" :workspace="editing" @saved="changed" @close="editing = null" />
    <WorkspaceDeleteDialog v-if="deleting" :workspace="deleting" :agent-count="deleting.agent_count" @deleted="changed" @close="deleting = null" />
  </div>
</template>
