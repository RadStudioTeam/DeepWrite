<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'

const route = useRoute()
const runtime = useRuntimeMeta()
const drawerOpen = ref(false)

function closeDrawer(): void {
  drawerOpen.value = false
}

function toggleDrawer(): void {
  drawerOpen.value = !drawerOpen.value
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && drawerOpen.value) closeDrawer()
}

function onResize(): void {
  if (window.innerWidth > 768 && drawerOpen.value) closeDrawer()
}

function syncBodyLock(open: boolean): void {
  if (typeof document === 'undefined') return
  // Do not fight with modal scroll-locking: only clear when we locked it.
  if (open) {
    document.body.style.overflow = 'hidden'
  } else if (document.body.style.overflow === 'hidden') {
    // Modals also lock scroll; since the drawer is closed on navigation, releasing is safe here.
    document.body.style.overflow = ''
  }
}

watch(drawerOpen, syncBodyLock)
watch(
  () => route.fullPath,
  () => closeDrawer(),
)

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  window.addEventListener('resize', onResize)
  void runtime.loadMeta()
})

onBeforeUnmount(() => {
  window.removeEventListener('keydown', onKeydown)
  window.removeEventListener('resize', onResize)
  syncBodyLock(false)
})
</script>

<template>
  <div class="shell">
    <AppSidebar :open="drawerOpen" @close="closeDrawer" />

    <Transition name="scrim">
      <div v-if="drawerOpen" class="shell__scrim" aria-hidden="true" @click="closeDrawer" />
    </Transition>

    <div class="shell__main">
      <AppTopbar @toggle-drawer="toggleDrawer" />
      <main class="shell__content">
        <slot />
      </main>
    </div>
  </div>
</template>

<style scoped>
.shell {
  min-height: 100vh;
  background:
    radial-gradient(80% 50% at 88% 0%, rgba(176, 138, 79, 0.08) 0%, rgba(176, 138, 79, 0) 60%),
    radial-gradient(60% 40% at 0% 100%, rgba(185, 74, 47, 0.045) 0%, rgba(185, 74, 47, 0) 60%),
    var(--paper);
}

.shell__main {
  margin-left: var(--sidebar-w);
  min-height: 100vh;
  min-width: 0;
  display: flex;
  flex-direction: column;
}

.shell__content {
  flex: 1;
  min-width: 0;
}

.shell__scrim {
  position: fixed;
  inset: 0;
  z-index: 85;
  background: rgba(15, 22, 18, 0.46);
  backdrop-filter: blur(2px);
}

.scrim-enter-active,
.scrim-leave-active {
  transition: opacity 0.22s ease;
}

.scrim-enter-from,
.scrim-leave-to {
  opacity: 0;
}

@media (max-width: 768px) {
  .shell__main {
    margin-left: 0;
  }
}

@media (min-width: 769px) {
  .shell__scrim {
    display: none;
  }
}
</style>
