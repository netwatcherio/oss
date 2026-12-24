<script lang="ts" setup>
import { reactive, ref } from 'vue';
import AdminDialog from '@/components/admin/AdminDialog.vue';
import * as adminService from '@/services/adminService';
import type { AdminWorkspace } from '@/services/adminService';
import { toast } from '@/composables/useToast';
import { errorMessage } from '@/utils/errors';

const props = defineProps<{ workspace: AdminWorkspace }>();
const emit = defineEmits<{ (e: 'saved'): void; (e: 'close'): void }>();

const form = reactive({ name: props.workspace.name, description: props.workspace.description });
const busy = ref(false);
const error = ref('');

async function save() {
  busy.value = true;
  error.value = '';
  try {
    await adminService.updateWorkspace(props.workspace.id, form);
    toast.success(`Saved ${form.name.trim()}`);
    emit('saved');
  } catch (e) {
    error.value = errorMessage(e, 'Could not save the workspace.');
  } finally {
    busy.value = false;
  }
}
</script>

<template>
  <AdminDialog heading="Edit workspace" submit-text="Save" :busy="busy" :error="error" :submit-disabled="!form.name.trim()" @submit="save" @close="emit('close')">
    <label class="adm-field"><span>Name</span><input v-model="form.name" class="form-control" maxlength="200" required /></label>
    <label class="adm-field"><span>Description</span><textarea v-model="form.description" class="form-control" rows="3" maxlength="255"></textarea></label>
  </AdminDialog>
</template>
