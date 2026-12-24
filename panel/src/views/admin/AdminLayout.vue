<script lang="ts" setup>
// Shell for every /admin page: one set of section links instead of a
// "Back to Admin" round trip between sections.
import { nextTick, ref, watch } from 'vue';
import { useRoute } from 'vue-router';
import PageContainer from '@/components/PageContainer.vue';
import '@/styles/admin.css';

const route = useRoute();

const sections = [
  { to: '/admin', text: 'Overview', icon: 'bi-speedometer2' },
  { to: '/admin/users', text: 'Users', icon: 'bi-people' },
  { to: '/admin/workspaces', text: 'Workspaces', icon: 'bi-folder2-open' },
  { to: '/admin/agents', text: 'Agents', icon: 'bi-hdd-network' },
  { to: '/admin/global-agents', text: 'Global agents', icon: 'bi-globe2' },
  { to: '/admin/voice-thresholds', text: 'Voice thresholds', icon: 'bi-telephone' },
  { to: '/admin/system', text: 'Connections', icon: 'bi-plug' },
];

function isCurrent(to: string): boolean {
  const path = route.path.replace(/\/$/, '');
  return to === '/admin' ? path === to : path === to || path.startsWith(`${to}/`);
}

// On narrow screens the links scroll sideways; keep the current one in view.
const nav = ref<HTMLElement | null>(null);
watch(() => route.path, async () => {
  await nextTick();
  const link = nav.value?.querySelector<HTMLElement>('.is-current');
  if (nav.value && link) nav.value.scrollLeft = link.offsetLeft - (nav.value.clientWidth - link.offsetWidth) / 2;
}, { immediate: true, flush: 'post' });
</script>

<template>
  <PageContainer class="adm">
    <nav ref="nav" class="adm-nav" aria-label="Site administration">
      <router-link
        v-for="s in sections"
        :key="s.to"
        :to="s.to"
        class="adm-nav__link"
        :class="{ 'is-current': isCurrent(s.to) }"
        :aria-current="isCurrent(s.to) ? 'page' : undefined"
      >
        <i class="bi" :class="s.icon" aria-hidden="true"></i>{{ s.text }}
      </router-link>
    </nav>
    <router-view />
  </PageContainer>
</template>

<style scoped>
.adm { padding-top: 1rem; padding-bottom: 2.5rem; }
.adm-nav { position: relative; display: flex; gap: 0.25rem; overflow-x: auto; border-bottom: 1px solid var(--nw-border); margin-bottom: 1.5rem; }
.adm-nav__link {
  display: inline-flex; align-items: center; gap: 0.5rem; padding: 0.625rem 0.75rem; white-space: nowrap;
  text-decoration: none; font-size: 0.9rem; font-weight: 500;
  border-bottom: 2px solid transparent;
}
/* !important: the dark theme's link colour (a:not(…):not(…)) outranks any class. */
.adm-nav__link { color: var(--nw-text-muted) !important; }
.adm-nav__link:hover { color: var(--nw-text) !important; }
.adm-nav__link.is-current { color: var(--nw-accent-fg) !important; border-bottom-color: var(--nw-accent); }
.adm-nav__link:focus-visible { outline: 2px solid var(--nw-accent-ring); outline-offset: -2px; }
</style>
