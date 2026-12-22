<script lang="ts" setup>
import ToastHost from "@/components/ui/ToastHost.vue";
import ConfirmDialog from "@/components/ui/ConfirmDialog.vue";
</script>

<template>
  <RouterView></RouterView>
  <!-- App-wide feedback; mounted here so shared (public) pages get it too. -->
  <ToastHost />
  <ConfirmDialog />
</template>
