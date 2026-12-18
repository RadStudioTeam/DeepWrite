<script setup lang="ts">
import { computed } from 'vue'
import { BookOpen, Globe, Info, Library, RefreshCw } from 'lucide-vue-next'
import type { KnowledgeBaseOption } from '~/types/editor'

const MAX_KBS = 10

const props = withDefaults(
  defineProps<{
    kbs: KnowledgeBaseOption[]
    loading: boolean
    error: string
    selectedIds: string[]
    useSearch: boolean
    webSearchAvailable?: boolean
    demoMode?: boolean
    disabled?: boolean
  }>(),
  { webSearchAvailable: true, demoMode: false, disabled: false },
)

const emit = defineEmits<{
  (e: 'update:selectedIds', ids: string[]): void
  (e: 'update:useSearch', value: boolean): void
  (e: 'retry'): void
}>()

const selectedCount = computed(() => props.selectedIds.length)
const atLimit = computed(() => selectedCount.value >= MAX_KBS)

function isSelected(id: string): boolean {
  return props.selectedIds.includes(id)
}

function onToggleKb(id: string, event: Event): void {
  if (props.disabled) return
  const checked = (event.target as HTMLInputElement | null)?.checked ?? false
  if (checked) {
    if (isSelected(id) || atLimit.value) return
    emit('update:selectedIds', [...props.selectedIds, id])
  } else {
    emit('update:selectedIds', props.selectedIds.filter((item) => item !== id))
  }
}

function toggleSearch(): void {
  if (props.disabled || !props.webSearchAvailable) return
  emit('update:useSearch', !props.useSearch)
}
</script>

<template>
  <section class="cp-sources" aria-label="生成来源">
    <div class="cp-sources__head">
      <span class="cp-section-label">
        <Library :size="14" :stroke-width="1.8" aria-hidden="true" />
        知识库来源
      </span>
      <span v-if="selectedCount > 0" class="cp-sources__count">已选 {{ selectedCount }} 个</span>
    </div>
    <p class="cp-sources__hint">从知识库检索相关段落，生成时以 [1]、[2]… 标注引用。</p>

    <div v-if="loading" class="cp-sources__state" role="status">
      <span class="spinner" aria-hidden="true" />
      <span>正在加载知识库…</span>
    </div>

    <div v-else-if="error" class="cp-sources__error" role="alert">
      <p>{{ error }}</p>
      <button type="button" class="btn btn-outline btn-sm" @click="emit('retry')">
        <RefreshCw :size="13" :stroke-width="1.9" aria-hidden="true" />
        重试
      </button>
    </div>

    <div v-else-if="kbs.length === 0" class="cp-sources__empty">
      <p>还没有可用的知识库。先导入文献或笔记，写作时就能引用它们。</p>
      <NuxtLink to="/app/knowledge" class="btn btn-outline btn-sm">
        <BookOpen :size="14" :stroke-width="1.8" aria-hidden="true" />
        前往知识库
      </NuxtLink>
    </div>

    <template v-else>
      <ul class="cp-kb-list" aria-label="选择知识库">
        <li v-for="kb in kbs" :key="kb.id">
          <label class="cp-kb" :class="{ 'is-checked': isSelected(String(kb.id)) }">
            <input
              class="cp-kb__input"
              type="checkbox"
              :checked="isSelected(String(kb.id))"
              :disabled="disabled || (!isSelected(String(kb.id)) && atLimit)"
              @change="onToggleKb(String(kb.id), $event)"
            />
            <span class="cp-kb__name">{{ kb.name }}</span>
            <span v-if="typeof kb.source_count === 'number'" class="cp-kb__meta">{{ kb.source_count }} 个来源</span>
          </label>
        </li>
      </ul>
      <p v-if="atLimit" class="cp-sources__limit">最多选择 {{ MAX_KBS }} 个知识库作为来源。</p>
    </template>

    <div class="cp-switch" :class="{ 'is-disabled': disabled || !webSearchAvailable }">
      <div class="cp-switch__text">
        <span class="cp-switch__label">
          <Globe :size="14" :stroke-width="1.8" aria-hidden="true" />
          联网检索
        </span>
        <span class="cp-switch__desc">
          {{ webSearchAvailable ? '补充最多 5 条公开网页资料作为来源' : '当前部署未开启联网检索' }}
        </span>
      </div>
      <button
        type="button"
        class="cp-toggle"
        role="switch"
        :aria-checked="useSearch"
        aria-label="联网检索"
        :disabled="disabled || !webSearchAvailable"
        @click="toggleSearch"
      >
        <span class="cp-toggle__thumb" aria-hidden="true" />
      </button>
    </div>

    <p v-if="demoMode" class="cp-demo-hint">
      <Info :size="13" :stroke-width="1.8" aria-hidden="true" />
      <span>演示模式：当前使用内置模拟模型生成内容，仅用于功能演示。</span>
    </p>
  </section>
</template>

<style scoped>
.cp-sources {
  padding: 14px 16px 4px;
  border-top: 1px solid var(--line-soft);
}

.cp-sources__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.cp-sources__count {
  display: inline-flex;
  align-items: center;
  height: 21px;
  padding: 0 8px;
  border-radius: 999px;
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  font-size: 11px;
  font-weight: 550;
  white-space: nowrap;
}

.cp-sources__hint {
  margin-top: 4px;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
}

.cp-sources__state {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--surface-sunk);
  font-size: 12px;
  color: var(--ink-3);
}

.cp-sources__state .spinner {
  width: 14px;
  height: 14px;
  border-width: 1.8px;
}

.cp-sources__error {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: 10px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.18);
  color: #7e2c1e;
  font-size: 12px;
  line-height: 1.55;
}

.cp-sources__empty {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 9px;
  margin-top: 10px;
  padding: 12px;
  border-radius: 10px;
  background: var(--surface-sunk);
  border: 1px dashed var(--line-strong);
  font-size: 12px;
  line-height: 1.65;
  color: var(--ink-3);
}

.cp-kb-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
  margin-top: 9px;
  max-height: 148px;
  overflow-y: auto;
  padding-right: 2px;
}

.cp-kb {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 8px;
  border-radius: 8px;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.cp-kb:hover {
  background: rgba(34, 32, 27, 0.04);
}

.cp-kb.is-checked {
  background: var(--cinnabar-wash);
}

.cp-kb__input {
  flex: none;
  width: 15px;
  height: 15px;
  margin: 0;
  accent-color: var(--cinnabar);
  cursor: pointer;
}

.cp-kb__input:disabled {
  cursor: not-allowed;
  opacity: 0.5;
}

.cp-kb__name {
  flex: 1 1 auto;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-size: 12.5px;
  color: var(--ink-2);
}

.cp-kb.is-checked .cp-kb__name {
  color: var(--ink);
  font-weight: 550;
}

.cp-kb__meta {
  flex: none;
  font-size: 11px;
  color: var(--ink-4);
  white-space: nowrap;
}

.cp-sources__limit {
  margin-top: 6px;
  font-size: 11.5px;
  color: var(--warn);
}

.cp-switch {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 10px;
  padding: 10px 11px;
  border-radius: 10px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
}

.cp-switch.is-disabled {
  opacity: 0.72;
}

.cp-switch__text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.cp-switch__label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-2);
}

.cp-switch__desc {
  font-size: 11px;
  line-height: 1.5;
  color: var(--ink-3);
}

.cp-switch__label svg {
  color: var(--ink-3);
}

.cp-toggle {
  position: relative;
  flex: none;
  width: 36px;
  height: 21px;
  border-radius: 999px;
  background: rgba(34, 32, 27, 0.16);
  transition: background-color 0.18s ease;
}

.cp-toggle__thumb {
  position: absolute;
  top: 2.5px;
  left: 2.5px;
  width: 16px;
  height: 16px;
  border-radius: 50%;
  background: var(--surface-raised);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.24);
  transition: transform 0.18s cubic-bezier(0.22, 1, 0.36, 1);
}

.cp-toggle[aria-checked='true'] {
  background: var(--cinnabar);
}

.cp-toggle[aria-checked='true'] .cp-toggle__thumb {
  transform: translateX(15px);
}

.cp-toggle:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.cp-toggle:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 2px;
}

.cp-demo-hint {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 9px;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
}

.cp-demo-hint svg {
  flex: none;
  margin-top: 2px;
  color: var(--gold-deep);
}
</style>
