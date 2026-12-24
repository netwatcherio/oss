<script lang="ts" setup>
import { reactive, ref } from 'vue';
import { useRouter } from 'vue-router';
import StateBlock from '@/components/ui/StateBlock.vue';
import AdminDialog from '@/components/admin/AdminDialog.vue';
import AdminPager from '@/components/admin/AdminPager.vue';
import * as adminService from '@/services/adminService';
import type { AdminUser } from '@/services/adminService';
import { AuthService } from '@/services/apiService';
import { getSession } from '@/session';
import { useAdminList } from '@/composables/useAdminList';
import { confirmDialog } from '@/composables/useConfirm';
import { useQueryState } from '@/composables/useQueryState';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';
import { fullDate, shortDate, timeAgo } from '@/utils/timeAgo';

const router = useRouter();
const myId = Number(getSession()?.user?.id);

const role = useQueryState<string>('role', '', { allowed: ['', 'USER', 'SITE_ADMIN'] });
const status = useQueryState<string>('status', '', { allowed: ['', 'verified', 'unverified', 'pending'] });
const { query, page, pageNumber, rows, total, loading, error, filtered, load, clearFilters } =
  useAdminList<AdminUser>(p => adminService.listUsers({ ...p, role: role.value, status: status.value }), [role, status]);

/** User whose row has a request in flight. */
const busyId = ref<number | null>(null);

async function run(user: AdminUser, action: () => Promise<unknown>, done: string, failed: string) {
  busyId.value = user.id;
  try {
    await action();
    toast.success(done);
    await load();
  } catch (e) {
    toast.error(errorMessage(e, failed));
  } finally {
    busyId.value = null;
  }
}

async function toggleAdmin(user: AdminUser) {
  const promote = user.role !== 'SITE_ADMIN';
  const ok = await confirmDialog(promote
    ? { title: `Make ${user.email} a site admin?`, message: 'They will be able to manage every user, workspace and agent on this controller.', confirmLabel: 'Make site admin' }
    : { title: `Remove site admin from ${user.email}?`, message: 'They keep their account and workspace memberships.', confirmLabel: 'Remove site admin', destructive: true });
  if (!ok) return;
  await run(user, () => adminService.setUserRole(user.id, promote ? 'SITE_ADMIN' : 'USER'),
    promote ? `${user.email} is now a site admin` : `${user.email} is no longer a site admin`, 'Could not change the role.');
}

async function resetPassword(user: AdminUser) {
  if (!await confirmDialog({ title: 'Send a password reset?', message: `${user.email} will get an email with a link to choose a new password.`, confirmLabel: 'Send email' })) return;
  await run(user, () => AuthService.adminResetUserPassword(user.id), `Password reset queued for ${user.email}`, 'Could not send the reset email.');
}

async function remove(user: AdminUser) {
  const owned = user.owned_workspaces ?? 0;
  if (owned > 0) {
    const show = await confirmDialog({
      title: `${user.email} still owns ${owned === 1 ? 'a workspace' : `${owned} workspaces`}`,
      message: 'Transfer or delete what they own first, so nothing is left without an owner.',
      confirmLabel: 'Show workspaces',
    });
    if (show) router.push({ path: '/admin/workspaces', query: { q: user.email } });
    return;
  }
  if (!await confirmDialog({ title: `Delete ${user.email}?`, message: 'They are signed out and removed from every workspace. This cannot be undone.', confirmLabel: 'Delete user', destructive: true })) return;
  await run(user, () => adminService.deleteUser(user.id), `Deleted ${user.email}`, 'Could not delete the user.');
}

const editing = ref<AdminUser | null>(null);
const form = reactive({ email: '', name: '', verified: false });
const saving = ref(false);
const saveError = ref('');

function edit(user: AdminUser) {
  editing.value = user;
  saveError.value = '';
  Object.assign(form, { email: user.email, name: user.name, verified: user.verified });
}

async function save() {
  if (!editing.value) return;
  saving.value = true;
  saveError.value = '';
  try {
    await adminService.updateUser(editing.value.id, { ...form });
    toast.success(`Saved ${form.email}`);
    editing.value = null;
    await load();
  } catch (e) {
    saveError.value = errorMessage(e, 'Could not save the user.');
  } finally {
    saving.value = false;
  }
}
</script>

<template>
  <div>
    <header class="adm-head">
      <div><h1>Users</h1><p>Accounts on this controller. People join through registration or a workspace invite.</p></div>
    </header>

    <div class="adm-filters" role="search">
      <div class="adm-search"><i class="bi bi-search" aria-hidden="true"></i><input v-model="query" type="search" class="form-control" placeholder="Search name or email" aria-label="Search users" /></div>
      <select v-model="role" class="form-select" aria-label="Role">
        <option value="">Any role</option><option value="SITE_ADMIN">Site admins</option><option value="USER">Regular users</option>
      </select>
      <select v-model="status" class="form-select" aria-label="Status">
        <option value="">Any status</option><option value="verified">Verified</option><option value="unverified">Unverified</option><option value="pending">Invited</option>
      </select>
      <button v-if="filtered" type="button" class="btn btn-link" @click="clearFilters">Clear</button>
      <span class="adm-count nw-num" aria-live="polite">{{ total }} {{ total === 1 ? 'user' : 'users' }}</span>
    </div>

    <div v-if="error && rows.length" class="alert alert-danger" role="alert">{{ error }}</div>
    <div class="adm-card">
      <StateBlock v-if="loading && !rows.length" kind="loading" title="Loading users…" />
      <StateBlock v-else-if="error && !rows.length" kind="error" title="Users unavailable" :message="error" action-label="Try again" @action="load" />
      <StateBlock v-else-if="!rows.length" icon="bi-people" title="No users match" action-label="Clear filters" action-icon="bi-x-lg" @action="clearFilters" />
      <div v-else class="adm-scroll">
        <table class="adm-table" :aria-busy="loading">
          <thead><tr><th>User</th><th>Role</th><th>Status</th><th class="is-num">Workspaces</th><th>Last sign-in</th><th>Joined</th><th class="is-actions"><span class="visually-hidden">Actions</span></th></tr></thead>
          <tbody>
            <tr v-for="u in rows" :key="u.id" data-testid="user-row">
              <td>
                <span class="adm-primary">{{ u.name || u.email }}</span> <span v-if="u.id === myId" class="adm-pill adm-pill--accent">You</span>
                <span class="adm-sub">{{ u.name ? u.email : 'No name set' }}, ID {{ u.id }}</span>
              </td>
              <td><span v-if="u.role === 'SITE_ADMIN'" class="adm-pill adm-pill--accent"><i class="bi bi-shield-lock" aria-hidden="true"></i>Site admin</span><span v-else class="adm-muted">User</span></td>
              <td>
                <span v-if="u.pending" class="adm-pill" title="Invited, but hasn't set a password yet">Invited</span>
                <span v-else-if="u.verified" class="adm-pill adm-pill--good">Verified</span>
                <span v-else class="adm-pill adm-pill--warn">Unverified</span>
              </td>
              <td class="is-num">{{ u.workspace_count }}<span v-if="u.owned_workspaces" class="adm-sub">owns {{ u.owned_workspaces }}</span></td>
              <td :title="fullDate(u.last_login_at)">{{ timeAgo(u.last_login_at) }}</td>
              <td :title="fullDate(u.created_at)">{{ shortDate(u.created_at) }}</td>
              <td class="is-actions">
                <button type="button" class="adm-icon-btn" :disabled="busyId === u.id" title="Edit" :aria-label="`Edit ${u.email}`" @click="edit(u)"><i class="bi bi-pencil" aria-hidden="true"></i></button>
                <button
                  type="button" class="adm-icon-btn" :disabled="busyId === u.id || u.id === myId"
                  :title="u.id === myId ? 'You can\'t change your own role' : u.role === 'SITE_ADMIN' ? 'Remove site admin' : 'Make site admin'"
                  :aria-label="`${u.role === 'SITE_ADMIN' ? 'Remove site admin from' : 'Make site admin:'} ${u.email}`" @click="toggleAdmin(u)"
                ><i class="bi" :class="u.role === 'SITE_ADMIN' ? 'bi-shield-minus' : 'bi-shield-plus'" aria-hidden="true"></i></button>
                <button type="button" class="adm-icon-btn" :disabled="busyId === u.id" title="Send password reset" :aria-label="`Send password reset to ${u.email}`" @click="resetPassword(u)"><i class="bi bi-key" aria-hidden="true"></i></button>
                <button
                  type="button" class="adm-icon-btn adm-icon-btn--danger" :disabled="busyId === u.id || u.id === myId"
                  :title="u.id === myId ? 'You can\'t delete your own account here' : 'Delete'" :aria-label="`Delete ${u.email}`" @click="remove(u)"
                ><i class="bi bi-trash" aria-hidden="true"></i></button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <AdminPager :page="pageNumber" :total="total" :busy="loading" @go="page = $event" />
    </div>

    <AdminDialog v-if="editing" heading="Edit user" submit-text="Save" :busy="saving" :error="saveError" @submit="save" @close="editing = null">
      <label class="adm-field"><span>Name</span><input v-model="form.name" class="form-control" maxlength="255" /></label>
      <label class="adm-field"><span>Email</span><input v-model="form.email" type="email" class="form-control" required maxlength="255" /><small>This is also how they sign in.</small></label>
      <div class="form-check">
        <input id="adm-verified" v-model="form.verified" type="checkbox" class="form-check-input" :disabled="editing.id === myId" />
        <label class="form-check-label" for="adm-verified">Email verified</label>
      </div>
    </AdminDialog>
  </div>
</template>
