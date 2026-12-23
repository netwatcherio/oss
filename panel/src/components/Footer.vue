<script lang="ts" setup>
const currentYear = new Date().getFullYear();
</script>

<template>
  <footer class="app-footer">
    <div class="footer-content">
      <span class="footer-text">
        netwatcher.io © 2022-{{ currentYear }}
      </span>
    </div>
  </footer>
</template>

<style scoped>
.app-footer {
  width: 100%;
  padding: 1rem 0;
  text-align: center;
  background-color: transparent;
  border-top: 1px solid var(--nw-border);
  margin-top: 3rem;
}

.footer-content {
  max-width: 1400px;
  margin: 0 auto;
  padding: 0 1.5rem;
}

.footer-text {
  font-size: 0.875rem;
  color: var(--nw-text-muted);
  letter-spacing: 0.025em;
}

</style>