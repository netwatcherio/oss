<script lang="ts" setup>
// Deleting a workspace takes its agents, probes and history with it, so the
// admin types the name rather than clicking through.
import { ref } from 'vue';
import AdminDialog from '@/components/admin/AdminDialog.vue';
import * as adminService from '@/services/adminService';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';

const props = defineProps<{ workspace: { id: number; name: string }; agentCount: number }>();
const emit = defineEmits<{ (e: 'deleted'): void; (e: 'close'): void }>();

const typed = ref('');
const busy = ref(false);
const error = ref('');

async function remove() {
  busy.value = true;
  error.value = '';
  try {
    await adminService.deleteWorkspace(props.workspace.id);
    toast.success(`Deleted ${props.workspace.name}`);
    emit('deleted');
  } catch (e) {
    error.value = errorMessage(e, 'Could not delete the workspace.');
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <AdminDialog
    :heading="`Delete ${workspace.name}?`" submit-text="Delete workspace" destructive :busy="busy" :error="error"
    :submit-disabled="typed.trim() !== workspace.name.trim()" @submit="remove" @close="emit('close')"
  >
    <p>
      This permanently removes the workspace,
      {{ agentCount === 0 ? 'its probes' : agentCount === 1 ? 'its 1 agent, its probes' : `its ${agentCount} agents, their probes` }}
      and all collected data.<template v-if="agentCount"> Agents still running will stop reporting.</template>
    </p>
    <label class="adm-field"><span>Type <strong>{{ workspace.name }}</strong> to confirm</span><input v-model="typed" class="form-control" autocomplete="off" /></label>
  </AdminDialog>
</template>
