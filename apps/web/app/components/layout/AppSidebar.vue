<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute } from 'vue-router'
import { Feather, LogOut, X } from 'lucide-vue-next'
import { NAV_GROUPS, isNavActive } from '~/utils/navigation'
import { displayName, initialsOf } from '~/utils/format'
import SpaceSwitcher from './SpaceSwitcher.vue'

defineProps<{ open: boolean }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const auth = useAuth()
const route = useRoute()
const loggingOut = ref(false)

const userName = computed(() => displayName(auth.user))
const userInitials = computed(() => initialsOf(auth.user?.name, auth.user?.email))
const userEmail = computed(() => auth.user?.email || '')

async function handleLogout(): Promise<void> {
  if (loggingOut.value) return
  loggingOut.value = true
  try {
    emit('close')
    await auth.logout()
  } finally {
    loggingOut.value = false
  }
}
</script>

<template>
  <aside class="sidebar grain grain-on-dark" :class="{ 'is-open': open }" aria-label="DeepWrite 主导航">
    <div class="sidebar__brand">
      <NuxtLink to="/app" class="sidebar__brand-link" aria-label="DeepWrite 工作台首页" @click="emit('close')">
        <BrandMark :size="36" tone="light" :tagline="true" wordmark-size="md" />
      </NuxtLink>
      <button type="button" class="sidebar__close" aria-label="关闭导航" @click="emit('close')">
        <X :size="18" :stroke-width="1.8" />
      </button>
    </div>

    <div class="sidebar__scroll">
      <nav class="sidebar__nav" aria-label="工作区导航">
        <div v-for="group in NAV_GROUPS" :key="group.label" class="nav-group">
          <p class="nav-group__label">{{ group.label }}</p>
          <NuxtLink
            v-for="item in group.items"
            :key="item.to"
            :to="item.to"
            class="nav-item"
            :class="{ 'is-active': isNavActive(item, route.path) }"
            :aria-current="isNavActive(item, route.path) ? 'page' : undefined"
            :title="item.hint"
            @click="emit('close')"
          >
            <component :is="item.icon" class="nav-item__icon" :size="17" :stroke-width="1.7" aria-hidden="true" />
            <span class="nav-item__label">{{ item.label }}</span>
            <span class="nav-item__dot" aria-hidden="true" />
          </NuxtLink>
        </div>
      </nav>

      <div class="sidebar__tip">
        <span class="sidebar__tip-icon" aria-hidden="true"><Feather :size="14" :stroke-width="1.7" /></span>
        <div>
          <p class="sidebar__tip-title">写作提示</p>
          <p class="sidebar__tip-text">在文档中选中一段文字，即可请 AI 续写、润色或改写，并保留修改前后的版本。</p>
        </div>
      </div>
    </div>

    <div class="sidebar__foot">
      <SpaceSwitcher />
      <div class="sidebar__user">
        <span class="sidebar__avatar" aria-hidden="true">{{ userInitials }}</span>
        <NuxtLink to="/app/settings" class="sidebar__user-text" :title="`${userName} · ${userEmail}`" @click="emit('close')">
          <span class="sidebar__user-name">{{ userName }}</span>
          <span class="sidebar__user-email">{{ userEmail }}</span>
        </NuxtLink>
        <button
          type="button"
          class="sidebar__logout"
          aria-label="退出登录"
          title="退出登录"
          :disabled="loggingOut"
          @click="handleLogout"
        >
          <span v-if="loggingOut" class="spinner" aria-hidden="true" />
          <LogOut v-else :size="16" :stroke-width="1.8" aria-hidden="true" />
        </button>
      </div>
    </div>
  </aside>
</template>

<style scoped>
.sidebar {
  position: fixed;
  top: 0;
  left: 0;
  bottom: 0;
  z-index: 75;
  display: flex;
  flex-direction: column;
  width: var(--sidebar-w);
  color: var(--on-forest);
  background:
    radial-gradient(110% 70% at 0% 0%, rgba(176, 138, 79, 0.16) 0%, rgba(176, 138, 79, 0) 58%),
    radial-gradient(100% 60% at 100% 100%, rgba(185, 74, 47, 0.16) 0%, rgba(185, 74, 47, 0) 60%),
    linear-gradient(168deg, #24332b 0%, #1f2a24 46%, #17211c 100%);
  border-right: 1px solid rgba(15, 22, 18, 0.6);
}

.sidebar__brand {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 24px 20px 18px;
  flex: none;
}

.sidebar__brand-link {
  display: inline-flex;
  border-radius: 10px;
}

.sidebar__brand-link:focus-visible {
  outline: 2px solid var(--gold);
  outline-offset: 4px;
}

.sidebar__close {
  display: none;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  color: var(--on-forest-soft);
  background: rgba(244, 240, 232, 0.06);
}

.sidebar__close:hover {
  background: rgba(244, 240, 232, 0.12);
  color: var(--on-forest);
}

.sidebar__brand::after {
  content: '';
  position: absolute;
  left: 20px;
  right: 20px;
  top: 86px;
  height: 1px;
  background: linear-gradient(90deg, rgba(176, 138, 79, 0.42), rgba(176, 138, 79, 0.08) 70%, transparent);
  pointer-events: none;
}

.sidebar__scroll {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
  padding: 18px 14px 8px;
  scrollbar-width: thin;
  scrollbar-color: rgba(244, 240, 232, 0.18) transparent;
}

.sidebar__nav {
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.nav-group__label {
  padding: 0 10px;
  margin-bottom: 7px;
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.2em;
  color: var(--on-forest-faint);
}

.nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 11px;
  height: 40px;
  padding: 0 11px 0 13px;
  margin-bottom: 2px;
  border-radius: 10px;
  color: #aab5ab;
  font-size: 13.5px;
  font-weight: 450;
  letter-spacing: 0.02em;
  transition: background-color 0.16s ease, color 0.16s ease;
}

.nav-item:hover {
  background: rgba(244, 240, 232, 0.055);
  color: var(--on-forest);
}

.nav-item:focus-visible {
  outline: 2px solid var(--gold);
  outline-offset: -2px;
}

.nav-item__icon {
  flex: none;
  color: #93a095;
  transition: color 0.16s ease;
}

.nav-item:hover .nav-item__icon {
  color: var(--on-forest-soft);
}

.nav-item__label {
  flex: 1;
  min-width: 0;
  white-space: nowrap;
}

.nav-item__dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--gold);
  opacity: 0;
  transform: scale(0.5);
  transition: opacity 0.16s ease, transform 0.16s ease;
}

.nav-item.is-active {
  background: linear-gradient(90deg, rgba(244, 240, 232, 0.11) 0%, rgba(244, 240, 232, 0.05) 100%);
  color: #f7f2e7;
  font-weight: 550;
}

.nav-item.is-active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 50%;
  width: 2.5px;
  height: 17px;
  border-radius: 999px;
  background: var(--cinnabar);
  transform: translateY(-50%);
  box-shadow: 0 0 12px rgba(185, 74, 47, 0.7);
}

.nav-item.is-active .nav-item__icon {
  color: #e9d9b8;
}

.nav-item.is-active .nav-item__dot {
  opacity: 0.9;
  transform: scale(1);
}

.sidebar__tip {
  display: flex;
  gap: 9px;
  margin: 24px 4px 8px;
  padding: 12px 12px 13px;
  border: 1px solid var(--forest-line);
  border-radius: 12px;
  background: rgba(244, 240, 232, 0.03);
}

.sidebar__tip-icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 8px;
  background: rgba(176, 138, 79, 0.18);
  color: #e2c794;
}

.sidebar__tip-title {
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.16em;
  color: #c9ad7c;
  margin-bottom: 3px;
}

.sidebar__tip-text {
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--on-forest-soft);
}

.sidebar__foot {
  flex: none;
  padding: 12px 14px 16px;
  border-top: 1px solid var(--forest-line);
  display: flex;
  flex-direction: column;
  gap: 11px;
  background: rgba(15, 22, 18, 0.22);
}

.sidebar__user {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 2px 2px 0;
}

.sidebar__avatar {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  background: linear-gradient(160deg, #f1e7d2 0%, #e2d4b8 100%);
  color: #6a4b25;
  font-family: var(--font-serif);
  font-size: 13px;
  font-weight: 700;
  letter-spacing: 0.02em;
  border: 1px solid rgba(255, 255, 255, 0.25);
}

.sidebar__user-text {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 1px;
  border-radius: 6px;
}

.sidebar__user-text:focus-visible {
  outline: 2px solid var(--gold);
  outline-offset: 3px;
}

.sidebar__user-name {
  font-size: 12.5px;
  font-weight: 550;
  color: var(--on-forest);
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar__user-email {
  font-size: 10.5px;
  color: var(--on-forest-faint);
  line-height: 1.4;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.sidebar__logout {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 9px;
  color: var(--on-forest-faint);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.sidebar__logout:hover:not(:disabled) {
  background: rgba(185, 74, 47, 0.22);
  color: #f3d9d1;
}

.sidebar__logout:focus-visible {
  outline: 2px solid var(--gold);
  outline-offset: 2px;
}

.sidebar__logout .spinner {
  width: 14px;
  height: 14px;
  border-width: 1.6px;
}

@media (max-width: 768px) {
  .sidebar {
    width: min(304px, 86vw);
    transform: translateX(-103%);
    transition: transform 0.28s cubic-bezier(0.22, 1, 0.36, 1);
    box-shadow: 24px 0 60px -20px rgba(0, 0, 0, 0.5);
    z-index: 90;
  }

  .sidebar.is-open {
    transform: translateX(0);
  }

  .sidebar__close {
    display: inline-flex;
  }

  .sidebar__brand {
    padding: 20px 18px 16px;
  }

  .sidebar__brand::after {
    top: 78px;
    left: 18px;
    right: 18px;
  }
}

@media (max-height: 700px) {
  .sidebar__tip {
    display: none;
  }
}
</style>
