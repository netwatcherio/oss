<script lang="ts" setup>
import { computed, reactive, ref, watch } from 'vue';
import { useRoute, useRouter } from 'vue-router';
import StateBlock from '@/components/ui/StateBlock.vue';
import AdminDialog from '@/components/admin/AdminDialog.vue';
import AgentStatusPill from '@/components/admin/AgentStatusPill.vue';
import WorkspaceDeleteDialog from '@/components/admin/WorkspaceDeleteDialog.vue';
import WorkspaceEditDialog from '@/components/admin/WorkspaceEditDialog.vue';
import * as adminService from '@/services/adminService';
import type { AdminMember, AdminWorkspaceDetail, MemberRole } from '@/services/adminService';
import { confirmDialog } from '@/composables/useConfirm';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';
import { fullDate, shortDate, timeAgo } from '@/utils/timeAgo';

const route = useRoute();
const router = useRouter();
const id = computed(() => Number(route.params.wID));

const detail = ref<AdminWorkspaceDetail | null>(null);
const loading = ref(true);
const error = ref('');

async function load() {
  const wanted = id.value;
  if (!wanted) return; // leaving the page
  loading.value = true;
  try {
    const res = await adminService.getWorkspace(wanted);
    if (wanted !== id.value) return;
    detail.value = res;
    error.value = '';
  } catch (e) {
    if (wanted === id.value) error.value = errorMessage(e, 'Could not load this workspace.');
  } finally {
    if (wanted === id.value) loading.value = false;
  }
}
watch(id, () => { detail.value = null; load(); }, { immediate: true });

const ws = computed(() => detail.value?.workspace);
const members = computed(() => detail.value?.members ?? []);
const agents = computed(() => detail.value?.agents ?? []);
const isOwner = (m: AdminMember) => m.user_id !== 0 && m.user_id === ws.value?.owner_id;
const who = (m: AdminMember) => m.user_name || m.user_email || m.email || `User ${m.user_id}`;
const email = (m: AdminMember) => m.user_email || m.email;
const owner = computed(() => members.value.find(isOwner));

const editing = ref(false);
const deleting = ref(false);
function saved() { editing.value = false; load(); }

// Members
const busyMember = ref<number | null>(null);

async function changeRole(m: AdminMember, event: Event) {
  const select = event.target as HTMLSelectElement;
  busyMember.value = m.id;
  try {
    await adminService.updateMember(id.value, m.id, select.value as MemberRole);
    toast.success(`Changed the role of ${who(m)}`);
    await load();
  } catch (e) {
    select.value = m.role;
    toast.error(errorMessage(e, 'Could not change the role.'));
  } finally {
    busyMember.value = null;
  }
}

async function removeMember(m: AdminMember) {
  const pending = m.user_id === 0;
  if (!await confirmDialog({
    title: pending ? `Withdraw the invite for ${m.email}?` : `Remove ${who(m)}?`,
    message: pending ? 'The link in their email stops working.' : 'They lose access to this workspace. Their account is not deleted.',
    confirmLabel: pending ? 'Withdraw invite' : 'Remove member',
    destructive: true,
  })) return;
  busyMember.value = m.id;
  try {
    await adminService.removeMember(id.value, m.id);
    toast.success(pending ? 'Invite withdrawn' : `Removed ${who(m)}`);
    await load();
  } catch (e) {
    toast.error(errorMessage(e, 'Could not remove the member.'));
  } finally {
    busyMember.value = null;
  }
}

const dialog = ref<'' | 'add' | 'transfer'>('');
const dialogBusy = ref(false);
const dialogError = ref('');
const addForm = reactive({ email: '', role: 'USER' as MemberRole });
const newOwner = ref(0);
const candidates = computed(() => members.value.filter(m => m.user_id !== 0 && m.user_email && !isOwner(m)));

function open(which: 'add' | 'transfer') {
  dialogError.value = '';
  Object.assign(addForm, { email: '', role: 'USER' });
  newOwner.value = 0;
  dialog.value = which;
}

async function submitDialog() {
  dialogBusy.value = true;
  dialogError.value = '';
  try {
    if (dialog.value === 'add') {
      const m = await adminService.addMember(id.value, { email: addForm.email.trim(), role: addForm.role });
      toast.success(m.user_id ? `Added ${addForm.email.trim()}` : `Invited ${addForm.email.trim()}`);
    } else {
      await adminService.transferOwnership(id.value, newOwner.value);
      toast.success('Ownership transferred');
    }
    dialog.value = '';
    await load();
  } catch (e) {
    dialogError.value = errorMessage(e, dialog.value === 'add' ? 'Could not add the member.' : 'Could not transfer ownership.');
  } finally {
    dialogBusy.value = false;
  }
}
</script>

<template>
  <div>
    <StateBlock v-if="!detail && loading" kind="loading" title="Loading workspace…" />
    <StateBlock v-else-if="!detail" kind="error" title="Workspace unavailable" :message="error" action-label="Try again" @action="load">
      <router-link to="/admin/workspaces" class="btn btn-outline-secondary">All workspaces</router-link>
    </StateBlock>

    <template v-else-if="ws">
      <router-link to="/admin/workspaces" class="adm-link back"><i class="bi bi-arrow-left" aria-hidden="true"></i> Workspaces</router-link>
      <header class="adm-head">
        <div>
          <h1>{{ ws.name || `Workspace ${ws.id}` }}</h1>
          <p>{{ ws.description || 'No description' }}</p>
          <p>
            Owned by <strong v-if="owner">{{ who(owner) }}</strong><strong v-else>nobody with an account</strong>.
            Created <span :title="fullDate(ws.created_at)">{{ shortDate(ws.created_at) }}</span>, ID {{ ws.id }}.
          </p>
        </div>
        <div class="adm-head__actions">
          <button type="button" class="btn btn-outline-secondary" @click="editing = true"><i class="bi bi-pencil" aria-hidden="true"></i> Edit</button>
          <button type="button" class="btn btn-outline-secondary" @click="open('transfer')"><i class="bi bi-arrow-left-right" aria-hidden="true"></i> Transfer ownership</button>
          <button type="button" class="btn btn-outline-danger" @click="deleting = true"><i class="bi bi-trash" aria-hidden="true"></i> Delete</button>
        </div>
      </header>

      <div v-if="error" class="alert alert-danger" role="alert">{{ error }}</div>

      <section class="adm-card">
        <div class="adm-card__head">
          <h2>Members <span class="adm-muted nw-num">{{ members.length }}</span></h2>
          <button type="button" class="btn btn-sm btn-primary" @click="open('add')"><i class="bi bi-person-plus" aria-hidden="true"></i> Add member</button>
        </div>
        <StateBlock v-if="!members.length" compact icon="bi-people" title="No members" message="Nobody can open this workspace until someone is added." />
        <div v-else class="adm-scroll">
          <table class="adm-table" :aria-busy="loading">
            <thead><tr><th>Member</th><th>Role</th><th>Status</th><th class="is-actions"><span class="visually-hidden">Actions</span></th></tr></thead>
            <tbody>
              <tr v-for="m in members" :key="m.id" data-testid="member-row">
                <td><span class="adm-primary">{{ who(m) }}</span><span v-if="email(m) && email(m) !== who(m)" class="adm-sub">{{ email(m) }}</span></td>
                <td>
                  <span v-if="isOwner(m)" class="adm-pill adm-pill--accent">Owner</span>
                  <select v-else :value="m.role" class="form-select form-select-sm role" :disabled="busyMember === m.id" :aria-label="`Role of ${who(m)}`" @change="changeRole(m, $event)">
                    <option value="VIEWER">Viewer</option><option value="USER">User</option><option value="ADMIN">Admin</option>
                    <option v-if="m.role === 'OWNER'" value="OWNER" disabled>Former owner</option>
                  </select>
                </td>
                <td>
                  <span v-if="m.user_id === 0" class="adm-pill adm-pill--warn">Invite pending</span>
                  <span v-else-if="!m.user_email" class="adm-pill">Account deleted</span>
                  <span v-else class="adm-muted">Active</span>
                </td>
                <td class="is-actions">
                  <button
                    type="button" class="adm-icon-btn adm-icon-btn--danger" :disabled="isOwner(m) || busyMember === m.id"
                    :title="isOwner(m) ? 'Transfer ownership before removing the owner' : 'Remove'" :aria-label="`Remove ${who(m)}`" @click="removeMember(m)"
                  ><i class="bi bi-person-x" aria-hidden="true"></i></button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </section>

      <section class="adm-card">
        <div class="adm-card__head"><h2>Agents <span class="adm-muted nw-num">{{ detail.agent_total }}</span></h2></div>
        <StateBlock v-if="!agents.length" compact icon="bi-hdd-network" title="No agents" />
        <div v-else class="adm-scroll">
          <table class="adm-table" :aria-busy="loading">
            <thead><tr><th>Agent</th><th>Status</th><th>Last seen</th><th>Version</th><th>Location</th></tr></thead>
            <tbody>
              <tr v-for="a in agents" :key="a.id">
                <td><span class="adm-primary">{{ a.name }}</span> <span v-if="a.is_global" class="adm-pill adm-pill--accent">Global</span><span class="adm-sub">ID {{ a.id }}</span></td>
                <td><AgentStatusPill :agent="a" /></td>
                <td :title="fullDate(a.last_seen_at)">{{ timeAgo(a.last_seen_at) }}</td>
                <td class="adm-mono">{{ a.version || '–' }}</td>
                <td>{{ a.location || '–' }}</td>
              </tr>
            </tbody>
          </table>
          <p v-if="agents.length < detail.agent_total" class="adm-sub more">
            Showing the newest {{ agents.length }}. <router-link class="adm-link" :to="{ path: '/admin/agents', query: { q: ws.name } }">Search all agents</router-link>
          </p>
        </div>
      </section>

      <WorkspaceEditDialog v-if="editing" :workspace="ws" @saved="saved" @close="editing = false" />
      <WorkspaceDeleteDialog v-if="deleting" :workspace="ws" :agent-count="detail.agent_total" @deleted="router.push('/admin/workspaces')" @close="deleting = false" />

      <AdminDialog v-if="dialog === 'add'" heading="Add member" submit-text="Add member" :busy="dialogBusy" :error="dialogError" @submit="submitDialog" @close="dialog = ''">
        <label class="adm-field"><span>Email</span><input v-model="addForm.email" type="email" class="form-control" required /><small>Existing accounts are added right away. Anyone else gets an invite by email.</small></label>
        <label class="adm-field"><span>Role</span>
          <select v-model="addForm.role" class="form-select">
            <option value="VIEWER">Viewer: can look, not change</option><option value="USER">User: can edit agents and probes</option><option value="ADMIN">Admin: can also manage members</option>
          </select>
        </label>
      </AdminDialog>
      <AdminDialog v-if="dialog === 'transfer'" heading="Transfer ownership" submit-text="Transfer" :busy="dialogBusy" :error="dialogError" :submit-disabled="!newOwner" @submit="submitDialog" @close="dialog = ''">
        <p v-if="!candidates.length">There is no other member with an account. Add the new owner as a member first.</p>
        <label v-else class="adm-field"><span>New owner</span>
          <select v-model.number="newOwner" class="form-select">
            <option :value="0" disabled>Choose a member</option>
            <option v-for="m in candidates" :key="m.id" :value="m.user_id">{{ who(m) }} ({{ email(m) }})</option>
          </select>
          <small>The current owner stays on as an admin.</small>
        </label>
      </AdminDialog>
    </template>
  </div>
</template>

<style scoped>
.back { display: inline-block; margin-bottom: 0.5rem; font-size: 0.875rem; }
.role { width: auto; min-width: 7rem; }
.more { padding: 0.625rem 1rem; border-top: 1px solid var(--nw-border); margin: 0; }
</style>
