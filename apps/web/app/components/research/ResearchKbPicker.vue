<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { AlertCircle, BookOpen, Check, ChevronDown, Plus, RotateCw } from 'lucide-vue-next'
import type { KnowledgeBase } from '~/types/api'

const props = withDefaults(
  defineProps<{
    knowledgeBases: KnowledgeBase[]
    modelValue: string[]
    loading?: boolean
    error?: string | null
  }>(),
  { loading: false, error: null },
)

const emit = defineEmits<{
  (e: 'update:modelValue', value: string[]): void
  (e: 'retry'): void
  (e: 'open'): void
}>()

const open = ref(false)
const root = ref<HTMLElement | null>(null)
const trigger = ref<HTMLButtonElement | null>(null)

const selectedCount = computed(() => props.modelValue.length)

function isSelected(kb: KnowledgeBase): boolean {
  return props.modelValue.includes(String(kb.id))
}

function toggle(kb: KnowledgeBase): void {
  const id = String(kb.id)
  const next = new Set(props.modelValue)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  emit('update:modelValue', Array.from(next))
}

function togglePanel(): void {
  open.value = !open.value
  if (open.value) emit('open')
}

function close(returnFocus = false): void {
  if (!open.value) return
  open.value = false
  if (returnFocus) trigger.value?.focus()
}

function onDocumentClick(event: MouseEvent): void {
  if (!open.value) return
  const target = event.target as Node | null
  if (root.value && target && root.value.contains(target)) return
  close()
}

function onKeydown(event: KeyboardEvent): void {
  if (event.key === 'Escape' && open.value) {
    event.stopPropagation()
    close(true)
  }
}

onMounted(() => {
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <div ref="root" class="kb-picker">
    <button
      ref="trigger"
      type="button"
      class="picker-trigger"
      :class="{ 'is-open': open, 'has-selection': selectedCount > 0 }"
      aria-haspopup="true"
      :aria-expanded="open"
      aria-controls="kb-picker-panel"
      title="选择要引用的知识库"
      @click="togglePanel"
    >
      <BookOpen :size="15" :stroke-width="1.8" aria-hidden="true" />
      <span>知识库</span>
      <span v-if="selectedCount > 0" class="picker-trigger__count tabular">{{ selectedCount }}</span>
      <ChevronDown class="picker-trigger__chev" :size="14" :stroke-width="1.9" aria-hidden="true" />
    </button>

    <Transition name="picker-pop">
      <div v-if="open" id="kb-picker-panel" class="picker-panel" role="group" aria-label="选择知识库">
        <div class="picker-panel__head">
          <p class="picker-panel__title serif">选择知识库</p>
          <p class="picker-panel__sub">选中的知识库会被检索，并在回答中标注出处。</p>
        </div>

        <div v-if="loading && knowledgeBases.length === 0" class="picker-skeleton" aria-hidden="true">
          <div v-for="n in 3" :key="n" class="picker-skeleton__row">
            <div class="skeleton picker-skeleton__box" />
            <div class="skeleton skeleton-line" style="flex: 1" />
          </div>
        </div>

        <div v-if="error" class="picker-error" role="alert">
          <AlertCircle :size="15" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ error }}</span>
          <button type="button" class="btn btn-outline btn-sm picker-error__retry" @click="emit('retry')">
            <RotateCw :size="12" :stroke-width="1.9" aria-hidden="true" />
            重试
          </button>
        </div>

        <div v-if="!loading && !error && knowledgeBases.length === 0" class="picker-empty">
          <span class="picker-empty__seal" aria-hidden="true"><BookOpen :size="18" :stroke-width="1.6" /></span>
          <p class="picker-empty__title">还没有知识库</p>
          <p class="picker-empty__text">研究助手可以先直接回答；添加知识库后，回答会引用文献片段并标注出处。</p>
          <NuxtLink to="/app/knowledge?new=1" class="btn btn-primary btn-sm" @click="close()">
            <Plus :size="14" :stroke-width="2" aria-hidden="true" />
            新建知识库
          </NuxtLink>
        </div>

        <ul v-else-if="knowledgeBases.length > 0" class="kb-options" aria-label="知识库列表">
          <li v-for="kb in knowledgeBases" :key="kb.id">
            <label class="kb-option" :class="{ 'is-selected': isSelected(kb) }">
              <input
                type="checkbox"
                class="sr-only"
                :checked="isSelected(kb)"
                :aria-label="`选择知识库：${kb.name}`"
                @change="toggle(kb)"
              />
              <span class="kb-option__check" aria-hidden="true">
                <Check v-if="isSelected(kb)" :size="12" :stroke-width="2.4" />
              </span>
              <span class="kb-option__text">
                <span class="kb-option__name">{{ kb.name }}</span>
                <span class="kb-option__meta">
                  {{ kb.source_count ?? 0 }} 个来源 · {{ kb.chunk_count ?? 0 }} 个片段
                </span>
              </span>
            </label>
          </li>
        </ul>

        <div class="picker-panel__foot">
          <NuxtLink to="/app/knowledge" class="picker-link" @click="close()">
            管理知识库
          </NuxtLink>
          <span v-if="selectedCount > 0" class="picker-panel__selected tabular">已选 {{ selectedCount }} 个</span>
          <button v-else-if="knowledgeBases.length > 0" type="button" class="picker-clear" @click="emit('update:modelValue', [])">
            清空已选
          </button>
        </div>
      </div>
    </Transition>
  </div>
</template>

<style scoped>
.kb-picker {
  position: relative;
  display: inline-flex;
}

.picker-trigger {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 10px;
  border-radius: 9px;
  border: 1px solid var(--line-strong);
  background: var(--surface-raised);
  color: var(--ink-2);
  font-size: 12.5px;
  font-weight: 550;
  letter-spacing: 0.01em;
  transition: border-color 0.15s ease, background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}

.picker-trigger:hover {
  border-color: rgba(185, 74, 47, 0.42);
  color: var(--ink);
}

.picker-trigger.is-open {
  border-color: var(--cinnabar);
  box-shadow: 0 0 0 3px rgba(185, 74, 47, 0.1);
  color: var(--ink);
}

.picker-trigger.has-selection {
  background: var(--cinnabar-soft);
  border-color: rgba(185, 74, 47, 0.28);
  color: var(--cinnabar-ink);
}

.picker-trigger__count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 18px;
  height: 18px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--cinnabar);
  color: #fffaf4;
  font-size: 10.5px;
  font-weight: 600;
  line-height: 1;
}

.picker-trigger__chev {
  color: var(--ink-3);
  transition: transform 0.18s ease;
}

.picker-trigger.is-open .picker-trigger__chev {
  transform: rotate(180deg);
}

.picker-panel {
  position: absolute;
  top: calc(100% + 7px);
  left: 0;
  z-index: 30;
  width: min(324px, calc(100vw - 64px));
  background: var(--surface-raised);
  border: 1px solid var(--line-strong);
  border-radius: 14px;
  box-shadow: var(--shadow-pop);
  overflow: hidden;
}

.picker-panel__head {
  padding: 14px 16px 10px;
  border-bottom: 1px solid var(--line-soft);
}

.picker-panel__title {
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
  letter-spacing: 0.02em;
}

.picker-panel__sub {
  margin-top: 3px;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--ink-3);
}

.picker-skeleton {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 14px 16px;
}

.picker-skeleton__row {
  display: flex;
  align-items: center;
  gap: 10px;
}

.picker-skeleton__box {
  width: 16px;
  height: 16px;
  border-radius: 5px;
}

.picker-error {
  display: flex;
  align-items: flex-start;
  gap: 7px;
  margin: 10px 12px 4px;
  padding: 9px 10px;
  border-radius: 9px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.18);
  color: #7e2c1e;
  font-size: 12px;
  line-height: 1.55;
}

.picker-error svg {
  flex: none;
  margin-top: 3px;
}

.picker-error__retry {
  flex: none;
  height: 26px;
  padding: 0 8px;
  margin-left: auto;
  font-size: 11.5px;
}

.picker-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  padding: 22px 20px 20px;
  text-align: center;
}

.picker-empty__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  margin-bottom: 4px;
  border-radius: 12px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.picker-empty__title {
  font-family: var(--font-serif);
  font-size: 14.5px;
  font-weight: 600;
  color: var(--ink);
}

.picker-empty__text {
  max-width: 240px;
  margin-bottom: 8px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

.kb-options {
  list-style: none;
  margin: 0;
  padding: 6px;
  max-height: 264px;
  overflow-y: auto;
}

.kb-option {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 8px 10px;
  border-radius: 9px;
  cursor: pointer;
  transition: background-color 0.14s ease;
}

.kb-option:hover {
  background: var(--surface-sunk);
}

.kb-option.is-selected {
  background: rgba(185, 74, 47, 0.06);
}

.kb-option__check {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 17px;
  height: 17px;
  margin-top: 2px;
  border-radius: 5px;
  border: 1.5px solid var(--line-strong);
  background: var(--surface-raised);
  color: #fffaf4;
  transition: background-color 0.14s ease, border-color 0.14s ease;
}

.kb-option.is-selected .kb-option__check {
  background: var(--cinnabar);
  border-color: var(--cinnabar);
}

.kb-option:focus-within {
  outline: 2px solid var(--cinnabar);
  outline-offset: -1px;
}

.kb-option__text {
  display: flex;
  flex-direction: column;
  gap: 1px;
  min-width: 0;
  flex: 1;
}

.kb-option__name {
  font-size: 13px;
  font-weight: 550;
  line-height: 1.45;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.kb-option__meta {
  font-size: 11px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.picker-panel__foot {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 9px 16px;
  border-top: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 12px;
}

.picker-link {
  color: var(--cinnabar-ink);
  font-weight: 550;
  text-decoration: underline;
  text-underline-offset: 2px;
  text-decoration-color: rgba(185, 74, 47, 0.35);
}

.picker-link:hover {
  text-decoration-color: currentColor;
}

.picker-panel__selected {
  color: var(--ink-3);
  font-size: 11.5px;
}

.picker-clear {
  font-size: 11.5px;
  color: var(--ink-3);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.picker-clear:hover {
  color: var(--cinnabar-ink);
}

.picker-pop-enter-active,
.picker-pop-leave-active {
  transition: opacity 0.16s ease, transform 0.18s cubic-bezier(0.22, 1, 0.36, 1);
  transform-origin: top left;
}

.picker-pop-enter-from,
.picker-pop-leave-to {
  opacity: 0;
  transform: translateY(-5px) scale(0.985);
}
</style>
