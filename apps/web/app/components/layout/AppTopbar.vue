<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { CalendarDays, ChevronRight, Menu, Plus, User, Users } from 'lucide-vue-next'
import { sectionForPath } from '~/utils/navigation'
import { formatChineseDate } from '~/utils/format'

defineEmits<{ (e: 'toggle-drawer'): void }>()

const route = useRoute()
const auth = useAuth()
const runtime = useRuntimeMeta()

const section = computed(() => sectionForPath(route.path))
const space = computed(() => auth.activeSpace)
const isTeam = computed(() => space.value?.kind === 'team')
const today = computed(() => formatChineseDate(new Date()))
</script>

<template>
  <header class="topbar">
    <div class="topbar__left">
      <button type="button" class="topbar__menu" aria-label="打开导航菜单" @click="$emit('toggle-drawer')">
        <Menu :size="19" :stroke-width="1.8" />
      </button>
      <div class="topbar__heading">
        <span class="topbar__kicker">DeepWrite</span>
        <ChevronRight class="topbar__sep" :size="13" :stroke-width="1.8" aria-hidden="true" />
        <h1 class="topbar__title">{{ section.title }}</h1>
        <span class="topbar__caption">{{ section.caption }}</span>
      </div>
    </div>

    <div class="topbar__right">
      <span v-if="runtime.demoMode" class="topbar__demo" title="当前使用内置演示模型，生成内容仅用于功能演示">
        <span class="topbar__demo-dot" aria-hidden="true" />
        演示模式
      </span>
      <span class="topbar__date">
        <CalendarDays :size="14" :stroke-width="1.7" aria-hidden="true" />
        {{ today }}
      </span>
      <NuxtLink v-if="space" to="/app/settings" class="topbar__space" :title="`当前空间：${space.name}，点击管理空间`">
        <Users v-if="isTeam" :size="14" :stroke-width="1.8" aria-hidden="true" />
        <User v-else :size="14" :stroke-width="1.8" aria-hidden="true" />
        <span class="topbar__space-name">{{ space.name }}</span>
      </NuxtLink>
      <NuxtLink to="/app/docs?new=1" class="btn btn-primary btn-sm topbar__new">
        <Plus :size="14" :stroke-width="2" aria-hidden="true" />
        新建文档
      </NuxtLink>
    </div>
  </header>
</template>

<style scoped>
.topbar {
  position: sticky;
  top: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  height: var(--topbar-h);
  padding: 0 32px;
  background: rgba(244, 240, 232, 0.88);
  backdrop-filter: blur(14px) saturate(1.15);
  -webkit-backdrop-filter: blur(14px) saturate(1.15);
  border-bottom: 1px solid var(--line);
}

.topbar__left {
  display: flex;
  align-items: center;
  gap: 12px;
  min-width: 0;
}

.topbar__menu {
  display: none;
  align-items: center;
  justify-content: center;
  width: 38px;
  height: 38px;
  margin-left: -6px;
  border-radius: 10px;
  color: var(--ink-2);
  transition: background-color 0.15s ease;
}

.topbar__menu:hover {
  background: rgba(34, 32, 27, 0.06);
}

.topbar__heading {
  display: flex;
  align-items: baseline;
  gap: 8px;
  min-width: 0;
}

.topbar__kicker {
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.2em;
  color: var(--ink-4);
  flex: none;
}

.topbar__sep {
  flex: none;
  align-self: center;
  color: var(--ink-4);
}

.topbar__title {
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 600;
  letter-spacing: 0.03em;
  color: var(--ink);
  white-space: nowrap;
  line-height: 1.3;
}

.topbar__caption {
  margin-left: 4px;
  padding-left: 12px;
  border-left: 1px solid var(--line-strong);
  font-size: 11.5px;
  color: var(--ink-3);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.topbar__right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex: none;
}

.topbar__demo {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 26px;
  padding: 0 9px;
  border-radius: 999px;
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.28);
  color: var(--gold-deep);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.04em;
  white-space: nowrap;
}

.topbar__demo-dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--gold);
  box-shadow: 0 0 0 2px rgba(176, 138, 79, 0.22);
}

.topbar__date {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--ink-3);
  white-space: nowrap;
  padding-right: 3px;
}

.topbar__space {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  max-width: 190px;
  height: 30px;
  padding: 0 10px;
  border-radius: 9px;
  border: 1px solid var(--line);
  background: rgba(251, 249, 244, 0.7);
  color: var(--ink-2);
  font-size: 11.5px;
  font-weight: 500;
  transition: background-color 0.15s ease, border-color 0.15s ease;
}

.topbar__space:hover {
  background: var(--surface-raised);
  border-color: var(--line-strong);
}

.topbar__space svg {
  color: var(--gold-deep);
  flex: none;
}

.topbar__space-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.topbar__new {
  margin-left: 2px;
}

@media (max-width: 1180px) {
  .topbar__caption {
    display: none;
  }

  .topbar__date {
    display: none;
  }
}

@media (max-width: 768px) {
  .topbar {
    height: 58px;
    padding: 0 14px;
    gap: 8px;
  }

  .topbar__menu {
    display: inline-flex;
  }

  .topbar__left {
    gap: 6px;
  }

  .topbar__kicker,
  .topbar__sep {
    display: none;
  }

  .topbar__title {
    font-size: 16px;
  }

  .topbar__right {
    gap: 6px;
  }

  .topbar__space {
    display: none;
  }

  .topbar__new {
    height: 34px;
    padding: 0 11px;
  }

  .topbar__new :deep(svg) {
    margin-right: -1px;
  }

  .topbar__demo {
    height: 24px;
    padding: 0 7px;
    font-size: 10px;
  }
}

@media (max-width: 400px) {
  .topbar__new {
    font-size: 0;
    gap: 0;
    width: 34px;
    padding: 0;
  }

  .topbar__new :deep(svg) {
    width: 16px;
    height: 16px;
  }
}
</style>
