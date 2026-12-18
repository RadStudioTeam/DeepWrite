<script setup lang="ts">
import { computed } from 'vue'
import { useRouter } from 'vue-router'

// Client-only SPA (ssr: false). Bind the router to the auth store and start the
// one-and-only session bootstrap. The global middleware awaits the same promise.
const auth = useAuth()
const router = useRouter()
auth.bindRouter(router)
void auth.ensureAuth()

const showSplash = computed(() => !auth.ready)
</script>

<template>
  <div class="dw-app">
    <AppSplash v-if="showSplash" />
    <template v-else>
      <NuxtLayout>
        <NuxtPage />
      </NuxtLayout>
    </template>
    <ToastHost />
  </div>
</template>

<style>
.dw-app {
  min-height: 100vh;
}
</style>
