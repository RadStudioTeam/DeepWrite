<script setup lang="ts">
import { onMounted } from 'vue'
import { useRouter } from 'vue-router'

// The global middleware normally resolves `/` before this renders. This page is a
// resilient fallback (e.g. direct navigation after an auth-state change).
definePageMeta({ layout: false })

const auth = useAuth()
const router = useRouter()

onMounted(async () => {
  await auth.ensureAuth()
  await router.replace(auth.isAuthenticated ? '/app' : '/login')
})
</script>

<template>
  <div class="root-splash">
    <BrandMark :size="46" tone="ink" :tagline="true" />
    <p class="root-splash__text">正在前往你的工作台…</p>
  </div>
</template>

<style scoped>
.root-splash {
  min-height: 100vh;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 22px;
  background: var(--paper);
}

.root-splash__text {
  font-family: var(--font-serif);
  font-size: 13px;
  letter-spacing: 0.1em;
  color: var(--ink-3);
}
</style>
