<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Check, ChevronDown, LayoutGrid, Plus, User, Users } from 'lucide-vue-next'
import type { Id, Space } from '~/types/api'

const auth = useAuth()

const open = ref(false)
const pendingId = ref<Id | null>(null)
const root = ref<HTMLElement | null>(null)

const activeSpace = computed(() => auth.activeSpace)
const isTeam = computed(() => activeSpace.value?.kind === 'team')
const isSwitching = computed(() => pendingId.value !== null)

function toggle(): void {
  if (isSwitching.value) return
  open.value = !open.value
}

function close(): void {
  open.value = false
}

function spaceMeta(space: Space): string {
  const parts = [space.kind === 'team' ? '团队空间' : '个人空间']
  parts.push(space.role === 'owner' ? '所有者' : space.role === 'admin' ? '管理员' : '成员')
  return parts.join(' · ')
}

async function select(space: Space): Promise<void> {
  if (isSwitching.value) return
  if (String(space.id) === String(auth.activeSpaceId)) {
    close()
    return
  }
  pendingId.value = space.id
  try {
    await auth.switchSpace(space.id)
    close()
  } catch {
    // Toast is surfaced by the auth store; keep the menu open for another try.
  } finally {
    pendingId.value = null
  }
}

function onDocumentClick(event: MouseEvent): void {
  if (!open.value) return
  const target = event.target as Node | null
  if (root.value && target && !root.value.contains(target)) close()
}

function onDocumentKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && open.value) {
    event.stopPropagation()
    close()
  }
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onDocumentKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onDocumentKeydown)
})

watch(
  () => auth.activeSpaceId,
  () => close(),
)
</script>

<template>
  <div ref="root" class="space-switcher">
    <button
      type="button"
      class="space-trigger"
      :aria-expanded="open"
      aria-haspopup="listbox"
      aria-label="切换当前空间"
      :disabled="isSwitching"
      @click="toggle"
    >
      <span class="space-trigger__icon" aria-hidden="true">
        <Users v-if="isTeam" :size="16" :stroke-width="1.8" />
        <User v-else :size="16" :stroke-width="1.8" />
      </span>
      <span class="space-trigger__text">
        <span class="space-trigger__label">当前空间</span>
        <span class="space-trigger__name">{{ activeSpace?.name || '尚未选择空间' }}</span>
      </span>
      <span v-if="isSwitching" class="spinner space-trigger__spinner" aria-hidden="true" />
      <ChevronDown v-else class="space-trigger__chevron" :class="{ 'is-open': open }" :size="15" :stroke-width="1.8" aria-hidden="true" />
    </button>

    <Transition name="space-pop">
      <div v-if="open" class="space-menu" role="listbox" aria-label="选择空间">
        <div class="space-menu__head">
          <span>我的空间</span>
          <span class="space-menu__count">{{ auth.spaces.length }} 个</span>
        </div>
        <ul class="space-menu__list">
          <li v-for="space in auth.spaces" :key="String(space.id)">
            <button
              type="button"
              class="space-item"
              :class="{ 'is-active': String(space.id) === String(auth.activeSpaceId) }"
              role="option"
              :aria-selected="String(space.id) === String(auth.activeSpaceId)"
              :disabled="isSwitching"
              @click="select(space)"
            >
              <span class="space-item__icon" aria-hidden="true">
                <Users v-if="space.kind === 'team'" :size="15" :stroke-width="1.8" />
                <User v-else :size="15" :stroke-width="1.8" />
              </span>
              <span class="space-item__text">
                <span class="space-item__name">{{ space.name }}</span>
                <span class="space-item__meta">{{ spaceMeta(space) }}</span>
              </span>
              <span v-if="pendingId !== null && String(pendingId) === String(space.id)" class="spinner" aria-hidden="true" />
              <Check
                v-else-if="String(space.id) === String(auth.activeSpaceId)"
                class="space-item__check"
                :size="15"
                :stroke-width="2"
                aria-hidden="true"
              />
            </button>
          </li>
        </ul>
        <div class="space-menu__foot">
          <NuxtLink to="/app/settings" class="space-menu__link" @click="close">
            <LayoutGrid :size="14" :stroke-width="1.8" aria-hidden="true" />
            管理空间与成员
          </NuxtLink>
          <NuxtLink to="/app/settings?newSpace=1" class="space-menu__link" @click="close">
            <Plus :size="14" :stroke-width="1.8" aria-hidden="true" />
            新建团队空间
          </NuxtLink>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.space-switcher {
  position: relative;
  width: 100%;
}

.space-trigger {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 9px 10px;
  border-radius: 12px;
  border: 1px solid var(--forest-line);
  background: rgba(244, 240, 232, 0.045);
  color: var(--on-forest);
  text-align: left;
  transition: background-color 0.16s ease, border-color 0.16s ease;
}

.space-trigger:hover:not(:disabled) {
  background: rgba(244, 240, 232, 0.085);
  border-color: var(--forest-line-strong);
}

.space-trigger:focus-visible {
  outline: 2px solid var(--gold);
  outline-offset: 2px;
}

.space-trigger:disabled {
  opacity: 0.75;
}

.space-trigger__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 9px;
  background: rgba(244, 240, 232, 0.08);
  color: var(--gold-soft);
}

.space-trigger__text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  flex: 1;
  min-width: 0;
}

.space-trigger__label {
  font-size: 10px;
  letter-spacing: 0.14em;
  color: var(--on-forest-faint);
  line-height: 1.3;
}

.space-trigger__name {
  font-size: 13px;
  font-weight: 550;
  color: var(--on-forest);
  line-height: 1.35;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.space-trigger__chevron {
  flex: none;
  color: var(--on-forest-faint);
  transition: transform 0.18s ease;
}

.space-trigger__chevron.is-open {
  transform: rotate(180deg);
}

.space-trigger__spinner {
  width: 14px;
  height: 14px;
  border-width: 1.6px;
  color: var(--gold-soft);
}

.space-menu {
  position: absolute;
  left: 0;
  right: 0;
  bottom: calc(100% + 8px);
  z-index: 30;
  background: #fbf9f4;
  border: 1px solid rgba(34, 32, 27, 0.14);
  border-radius: 14px;
  box-shadow: 0 20px 48px -12px rgba(0, 0, 0, 0.45), 0 2px 6px rgba(0, 0, 0, 0.2);
  color: var(--ink);
  overflow: hidden;
}

.space-menu__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 11px 13px 8px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.12em;
  color: var(--ink-3);
}

.space-menu__count {
  font-weight: 400;
  letter-spacing: 0.04em;
  color: var(--ink-4);
}

.space-menu__list {
  max-height: 248px;
  overflow-y: auto;
  padding: 0 6px 6px;
}

.space-item {
  display: flex;
  align-items: center;
  gap: 9px;
  width: 100%;
  padding: 8px 8px;
  border-radius: 9px;
  text-align: left;
  transition: background-color 0.14s ease;
}

.space-item:hover:not(:disabled) {
  background: rgba(34, 32, 27, 0.055);
}

.space-item.is-active {
  background: var(--cinnabar-wash);
}

.space-item:disabled {
  opacity: 0.6;
}

.space-item:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -2px;
}

.space-item__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: var(--surface-sunk);
  color: var(--ink-2);
  border: 1px solid var(--line-soft);
}

.space-item.is-active .space-item__icon {
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  border-color: rgba(185, 74, 47, 0.18);
}

.space-item__text {
  display: flex;
  flex-direction: column;
  gap: 1px;
  flex: 1;
  min-width: 0;
}

.space-item__name {
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink);
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.space-item__meta {
  font-size: 10.5px;
  color: var(--ink-3);
  line-height: 1.4;
}

.space-item__check {
  flex: none;
  color: var(--cinnabar);
}

.space-item .spinner {
  width: 13px;
  height: 13px;
  border-width: 1.6px;
  color: var(--cinnabar);
}

.space-menu__foot {
  display: flex;
  flex-direction: column;
  gap: 1px;
  padding: 6px;
  border-top: 1px solid var(--line);
  background: var(--surface-sunk);
}

.space-menu__link {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 7px 8px;
  border-radius: 8px;
  font-size: 12px;
  color: var(--ink-2);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.space-menu__link:hover {
  background: rgba(34, 32, 27, 0.055);
  color: var(--ink);
}

.space-menu__link svg {
  color: var(--ink-3);
}

.space-pop-enter-active,
.space-pop-leave-active {
  transition: opacity 0.16s ease, transform 0.18s cubic-bezier(0.22, 1, 0.36, 1);
  transform-origin: bottom center;
}

.space-pop-enter-from,
.space-pop-leave-to {
  opacity: 0;
  transform: translateY(6px) scale(0.98);
}
</style>
