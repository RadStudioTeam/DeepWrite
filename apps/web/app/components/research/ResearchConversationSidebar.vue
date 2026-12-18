<script setup lang="ts">
import { computed } from 'vue'
import {
  AlertCircle,
  MessagesSquare,
  Pencil,
  Plus,
  RotateCw,
  Trash2,
} from 'lucide-vue-next'
import type { ConversationSummary } from '~/types/research'
import { formatRelative } from '~/utils/format'

const props = withDefaults(
  defineProps<{
    conversations: ConversationSummary[]
    activeId?: string | null
    loading?: boolean
    error?: string | null
    streaming?: boolean
  }>(),
  { activeId: null, loading: false, error: null, streaming: false },
)

const emit = defineEmits<{
  (e: 'create'): void
  (e: 'select', conversation: ConversationSummary): void
  (e: 'rename', conversation: ConversationSummary): void
  (e: 'delete', conversation: ConversationSummary): void
  (e: 'retry'): void
}>()

const count = computed(() => props.conversations.length)

function isActive(conversation: ConversationSummary): boolean {
  return props.activeId != null && String(conversation.id) === String(props.activeId)
}
</script>

<template>
  <aside class="conv-panel" aria-label="对话列表">
    <header class="conv-head">
      <div class="conv-head__text">
        <p class="eyebrow no-rule">Research Notes</p>
        <h2 class="conv-head__title serif">研究札记</h2>
        <p class="conv-head__count">
          {{ count > 0 ? `共 ${count} 个对话` : '尚无对话' }}
          <span class="conv-head__dot" aria-hidden="true">·</span>
          当前空间
        </p>
      </div>
      <button type="button" class="btn btn-primary btn-sm conv-new" @click="emit('create')">
        <Plus :size="14" :stroke-width="2" aria-hidden="true" />
        新对话
      </button>
    </header>

    <div class="conv-body">
      <!-- Initial loading -->
      <div v-if="loading && conversations.length === 0" class="conv-skeleton" aria-hidden="true">
        <div v-for="n in 5" :key="n" class="conv-skeleton__item">
          <div class="skeleton skeleton-line" style="width: 78%" />
          <div class="skeleton skeleton-line" style="width: 46%; margin-top: 8px; height: 9px" />
        </div>
        <p class="sr-only" role="status">正在加载对话列表…</p>
      </div>

      <!-- Error -->
      <div v-else-if="error" class="conv-error" role="alert">
        <AlertCircle :size="17" :stroke-width="1.8" aria-hidden="true" />
        <p class="conv-error__title">对话列表加载失败</p>
        <p class="conv-error__text">{{ error }}</p>
        <button type="button" class="btn btn-outline btn-sm" :disabled="loading" @click="emit('retry')">
          <RotateCw :size="13" :stroke-width="1.9" aria-hidden="true" />
          {{ loading ? '重试中…' : '重新加载' }}
        </button>
      </div>

      <!-- Empty -->
      <div v-else-if="conversations.length === 0" class="conv-empty">
        <span class="conv-empty__seal" aria-hidden="true"><MessagesSquare :size="19" :stroke-width="1.6" /></span>
        <p class="conv-empty__title serif">还没有对话</p>
        <p class="conv-empty__text">点击「新对话」，从一个好问题开始。你的研究札记会按最近更新排列在这里。</p>
      </div>

      <!-- List -->
      <ul v-else class="conv-list">
        <li v-for="conversation in conversations" :key="conversation.id" class="conv-item" :class="{ 'is-active': isActive(conversation) }">
          <button
            type="button"
            class="conv-main"
            :aria-current="isActive(conversation) ? 'true' : undefined"
            :title="conversation.title || '未命名对话'"
            @click="emit('select', conversation)"
          >
            <span class="conv-title">{{ conversation.title || '未命名对话' }}</span>
            <span class="conv-meta">
              <span>{{ formatRelative(conversation.updated_at) }}</span>
              <span class="conv-meta__dot" aria-hidden="true">·</span>
              <span>对话 {{ conversation.message_count ?? 0 }} 条</span>
              <span v-if="isActive(conversation) && streaming" class="conv-live">
                <span class="conv-live__dot" aria-hidden="true" />
                生成中
              </span>
            </span>
          </button>
          <div class="conv-actions">
            <button
              type="button"
              class="conv-action"
              aria-label="重命名对话"
              title="重命名对话"
              @click="emit('rename', conversation)"
            >
              <Pencil :size="13" :stroke-width="1.8" />
            </button>
            <button
              type="button"
              class="conv-action conv-action--danger"
              aria-label="删除对话"
              title="删除对话"
              @click="emit('delete', conversation)"
            >
              <Trash2 :size="13" :stroke-width="1.8" />
            </button>
          </div>
        </li>
      </ul>
    </div>

    <footer class="conv-foot">
      <p>对话仅保存在当前空间，且只有你自己可见。</p>
    </footer>
  </aside>
</template>

<style scoped>
.conv-panel {
  display: flex;
  flex-direction: column;
  flex: 1 1 auto;
  width: 100%;
  min-width: 0;
  min-height: 0;
  height: 100%;
  overflow: hidden;
  background:
    radial-gradient(90% 50% at 0% 0%, rgba(176, 138, 79, 0.1), transparent 70%),
    linear-gradient(180deg, #f8f4ed 0%, #f3eee4 100%);
  border-right: 1px solid var(--line);
}

.conv-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
  min-width: 0;
  padding: 18px 16px 14px 18px;
  border-bottom: 1px solid var(--line-soft);
}

.conv-head__text {
  flex: 1 1 auto;
  min-width: 0;
}

.conv-head__title {
  margin-top: 3px;
  font-size: 19px;
  font-weight: 600;
  letter-spacing: 0.03em;
  line-height: 1.35;
  color: var(--ink);
}

.conv-head__count {
  margin-top: 4px;
  font-size: 11px;
  color: var(--ink-4);
  letter-spacing: 0.02em;
  white-space: nowrap;
}

.conv-head__dot {
  margin: 0 3px;
  color: var(--ink-5);
}

.conv-new {
  flex: none;
  height: 32px;
  padding: 0 11px;
  margin-top: 4px;
  font-size: 12px;
  border-radius: 9px;
}

.conv-body {
  flex: 1 1 auto;
  min-width: 0;
  min-height: 0;
  overflow-y: auto;
  padding: 10px 10px 14px;
  scrollbar-width: thin;
}

.conv-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.conv-item {
  position: relative;
  display: flex;
  align-items: stretch;
  gap: 0;
  border-radius: 11px;
  transition: background-color 0.15s ease;
}

.conv-item:hover {
  background: rgba(255, 253, 249, 0.72);
}

.conv-item.is-active {
  background: var(--surface-raised);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.04), 0 10px 22px -18px rgba(34, 32, 27, 0.35);
}

.conv-item.is-active::before {
  content: '';
  position: absolute;
  left: 0;
  top: 12px;
  bottom: 12px;
  width: 2.5px;
  border-radius: 999px;
  background: var(--cinnabar);
}

.conv-main {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 3px;
  padding: 10px 4px 10px 14px;
  text-align: left;
  border-radius: 11px;
}

.conv-main:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -2px;
}

.conv-title {
  display: block;
  width: 100%;
  font-family: var(--font-serif);
  font-size: 13.5px;
  font-weight: 600;
  line-height: 1.5;
  letter-spacing: 0.01em;
  color: var(--ink-2);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: color 0.15s ease;
}

.conv-item.is-active .conv-title,
.conv-item:hover .conv-title {
  color: var(--ink);
}

.conv-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 3px;
  width: 100%;
  font-size: 10.5px;
  color: var(--ink-4);
  line-height: 1.5;
}

.conv-meta__dot {
  color: var(--ink-5);
}

.conv-live {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: var(--cinnabar-ink);
  font-weight: 550;
}

.conv-live__dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--cinnabar);
  animation: dw-pulse 1.3s ease-in-out infinite;
}

.conv-actions {
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 1px;
  flex: none;
  padding: 4px 5px 4px 0;
  opacity: 0;
  transition: opacity 0.15s ease;
}

.conv-item:hover .conv-actions,
.conv-item:focus-within .conv-actions,
.conv-item.is-active .conv-actions {
  opacity: 1;
}

.conv-action {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 24px;
  border-radius: 7px;
  color: var(--ink-3);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.conv-action:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.conv-action--danger:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

.conv-action:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -1px;
}

.conv-skeleton {
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 4px 6px;
}

.conv-skeleton__item {
  padding: 11px 8px;
}

.conv-error {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 5px;
  margin: 16px 6px;
  padding: 18px 14px;
  text-align: center;
  border-radius: 12px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.16);
  color: #7e2c1e;
}

.conv-error__title {
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 600;
}

.conv-error__text {
  font-size: 11.5px;
  line-height: 1.6;
  margin-bottom: 6px;
  overflow-wrap: anywhere;
}

.conv-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 30px 14px 20px;
  text-align: center;
}

.conv-empty__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 42px;
  height: 42px;
  margin-bottom: 4px;
  border-radius: 12px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.conv-empty__title {
  font-size: 14.5px;
  font-weight: 600;
  color: var(--ink);
}

.conv-empty__text {
  max-width: 210px;
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--ink-3);
}

.conv-foot {
  flex: none;
  padding: 10px 18px 12px;
  border-top: 1px solid var(--line-soft);
}

.conv-foot p {
  font-size: 10.5px;
  line-height: 1.55;
  color: var(--ink-4);
}

@media (max-width: 900px) {
  .conv-actions {
    opacity: 1;
  }
}
</style>
