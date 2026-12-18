<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import {
  BookMarked,
  Check,
  CircleAlert,
  CornerDownLeft,
  ExternalLink,
  RotateCcw,
  RotateCw,
  Sparkles,
  Square,
  Trash2,
} from 'lucide-vue-next'
import type { Citation } from '~/types/api'
import type { ComposeErrorInfo } from '~/types/editor'

const props = defineProps<{
  phase: 'idle' | 'streaming' | 'done' | 'error'
  draft: string
  citations: Citation[]
  demoMode: boolean
  streamError: string
  stopped: boolean
  error: ComposeErrorInfo | null
  acceptLabel: string
  canAccept: boolean
  insertedCitation: number | null
}>()

const emit = defineEmits<{
  (e: 'stop'): void
  (e: 'accept'): void
  (e: 'regenerate'): void
  (e: 'discard'): void
  (e: 'retry'): void
  (e: 'insert-citation', index: number): void
}>()

const bodyEl = ref<HTMLElement | null>(null)

function scrollToLatest(): void {
  const el = bodyEl.value
  if (!el) return
  // Follow the stream only while the reader is already at the bottom.
  const nearBottom = el.scrollHeight - el.scrollTop - el.clientHeight < 48
  if (nearBottom) el.scrollTop = el.scrollHeight
}

watch(
  () => props.draft,
  async () => {
    if (props.phase !== 'streaming') return
    await nextTick()
    scrollToLatest()
  },
)
</script>

<template>
  <section class="cp-draft" aria-label="生成结果">
    <!-- Idle -->
    <div v-if="phase === 'idle'" class="cp-draft__idle">
      <span class="cp-draft__idle-icon" aria-hidden="true">
        <Sparkles :size="17" :stroke-width="1.7" />
      </span>
      <div>
        <p class="cp-draft__idle-title">生成结果会显示在这里</p>
        <p class="cp-draft__idle-text">
          选择上方的写作操作开始生成；草稿会逐字出现，你可以随时停止，确认后再插入文档。
        </p>
      </div>
    </div>

    <!-- Streaming -->
    <template v-else-if="phase === 'streaming'">
      <header class="cp-draft__head">
        <span class="cp-draft__status" role="status">
          <span class="spinner" aria-hidden="true" />
          正在生成…
        </span>
        <span v-if="demoMode" class="badge badge-warn cp-draft__badge">演示模式 · 模拟生成</span>
        <button type="button" class="btn btn-outline btn-sm cp-draft__stop" @click="emit('stop')">
          <Square :size="11" :stroke-width="2.2" fill="currentColor" aria-hidden="true" />
          停止生成
        </button>
      </header>
      <div
        ref="bodyEl"
        class="cp-draft__body cp-draft__body--streaming"
        role="group"
        aria-label="正在生成的草稿"
        tabindex="0"
      >
        <span class="cp-draft__text">{{ draft }}</span>
        <span v-if="!draft" class="cp-draft__waiting">正在阅读上下文并检索来源…</span>
        <span class="cp-caret" aria-hidden="true" />
      </div>
      <p class="cp-draft__hint">生成完成后，可以将草稿插入文档，或替换当前选区。</p>
    </template>

    <!-- Done -->
    <template v-else-if="phase === 'done'">
      <header class="cp-draft__head">
        <span class="cp-draft__status cp-draft__status--done">
          <Check :size="14" :stroke-width="2" aria-hidden="true" />
          {{ stopped ? '已停止生成' : '生成结果' }}
        </span>
        <span v-if="demoMode" class="badge badge-warn cp-draft__badge">演示模式 · 模拟生成</span>
      </header>

      <div
        ref="bodyEl"
        class="cp-draft__body"
        role="group"
        aria-label="生成草稿"
        tabindex="0"
      >
        <span class="cp-draft__text">{{ draft }}</span>
      </div>

      <p v-if="stopped" class="cp-draft__note">
        <CircleAlert :size="13" :stroke-width="1.8" aria-hidden="true" />
        <span>已停止生成，以上为已生成的部分内容，可插入文档或重新生成。</span>
      </p>
      <p v-else-if="streamError" class="cp-draft__note cp-draft__note--warn">
        <CircleAlert :size="13" :stroke-width="1.8" aria-hidden="true" />
        <span>生成中断：{{ streamError }}。以上为已生成的部分内容，可插入文档或重新生成。</span>
      </p>

      <div v-if="citations.length" class="cp-cites">
        <p class="cp-cites__title">
          <BookMarked :size="13" :stroke-width="1.8" aria-hidden="true" />
          引用来源
          <span class="cp-cites__count">{{ citations.length }}</span>
        </p>
        <ul class="cp-cites__list">
          <li
            v-for="cite in citations"
            :key="`${cite.index}-${cite.chunk_id ?? cite.source_title}`"
            class="cp-cite"
          >
            <div class="cp-cite__head">
              <span class="cp-cite__index">[{{ cite.index }}]</span>
              <span class="cp-cite__title">{{ cite.source_title || '未命名来源' }}</span>
            </div>
            <p v-if="cite.excerpt" class="cp-cite__excerpt">{{ cite.excerpt }}</p>
            <div class="cp-cite__foot">
              <a
                v-if="cite.url"
                :href="cite.url"
                class="cp-cite__link"
                target="_blank"
                rel="noopener noreferrer"
              >
                <ExternalLink :size="12" :stroke-width="1.8" aria-hidden="true" />
                查看来源
              </a>
              <button
                type="button"
                class="cp-cite__insert"
                :title="`在光标处插入引用标记 [${cite.index}]`"
                :disabled="!canAccept"
                @click="emit('insert-citation', cite.index)"
              >
                插入 [{{ cite.index }}]
              </button>
              <span v-if="insertedCitation === cite.index" class="cp-cite__done">
                <Check :size="12" :stroke-width="2" aria-hidden="true" />
                已插入
              </span>
            </div>
          </li>
        </ul>
      </div>

      <div class="cp-draft__actions">
        <button
          type="button"
          class="btn btn-primary btn-sm cp-draft__accept"
          :disabled="!canAccept || !draft.trim()"
          @click="emit('accept')"
        >
          <CornerDownLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
          {{ acceptLabel }}
        </button>
        <button type="button" class="btn btn-outline btn-sm" @click="emit('regenerate')">
          <RotateCcw :size="14" :stroke-width="1.8" aria-hidden="true" />
          重新生成
        </button>
        <button type="button" class="btn btn-ghost btn-sm" @click="emit('discard')">
          <Trash2 :size="14" :stroke-width="1.8" aria-hidden="true" />
          放弃
        </button>
      </div>
    </template>

    <!-- Error -->
    <template v-else>
      <div class="cp-error" role="alert">
        <div class="cp-error__head">
          <CircleAlert :size="17" :stroke-width="1.8" aria-hidden="true" />
          <p class="cp-error__title">{{ error?.message || '生成失败，请稍后重试' }}</p>
        </div>
        <p v-if="error?.hint" class="cp-error__hint">{{ error.hint }}</p>
        <div class="cp-error__actions">
          <button
            v-if="error?.retryable !== false"
            type="button"
            class="btn btn-primary btn-sm"
            @click="emit('retry')"
          >
            <RotateCw :size="14" :stroke-width="1.9" aria-hidden="true" />
            重试
          </button>
          <NuxtLink
            v-if="error?.code === 'quota_exceeded' || error?.status === 402"
            to="/app/usage"
            class="btn btn-outline btn-sm"
          >
            查看用量
          </NuxtLink>
          <button type="button" class="btn btn-ghost btn-sm" @click="emit('discard')">
            关闭
          </button>
        </div>
      </div>
    </template>
  </section>
</template>

<style scoped>
.cp-draft {
  padding: 14px 16px 6px;
  border-top: 1px solid var(--line-soft);
}

/* Idle */
.cp-draft__idle {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 14px;
  border-radius: 11px;
  border: 1px dashed var(--line-strong);
  background: linear-gradient(180deg, rgba(252, 250, 246, 0.7), rgba(248, 245, 238, 0.55));
  min-height: 92px;
}

.cp-draft__idle-icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 31px;
  height: 31px;
  border-radius: 9px;
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
  color: var(--gold-deep);
}

.cp-draft__idle-title {
  font-family: var(--font-serif);
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink);
  line-height: 1.5;
}

.cp-draft__idle-text {
  margin-top: 3px;
  font-size: 11.5px;
  line-height: 1.68;
  color: var(--ink-3);
}

/* Header */
.cp-draft__head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 7px;
  min-height: 32px;
  margin-bottom: 9px;
}

.cp-draft__status {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-2);
}

.cp-draft__status .spinner {
  width: 14px;
  height: 14px;
  border-width: 1.8px;
  color: var(--cinnabar);
}

.cp-draft__status--done {
  color: var(--ink);
}

.cp-draft__status--done svg {
  color: var(--ok);
}

.cp-draft__badge {
  font-weight: 550;
}

.cp-draft__stop {
  margin-left: auto;
  height: 29px;
  padding: 0 9px;
  font-size: 11.5px;
  gap: 5px;
  color: var(--ink-2);
}

/* Body */
.cp-draft__body {
  max-height: 300px;
  min-height: 92px;
  overflow-y: auto;
  padding: 13px 14px;
  border-radius: 11px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.6);
  font-family: var(--font-serif);
  font-size: 14.5px;
  line-height: 1.92;
  letter-spacing: 0.012em;
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.cp-draft__body:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

.cp-draft__body--streaming {
  border-color: rgba(185, 74, 47, 0.22);
  background: linear-gradient(180deg, #fffdf9 0%, #fdfbf6 100%);
}

.cp-draft__text {
  white-space: pre-wrap;
}

.cp-draft__waiting {
  font-family: var(--font-sans);
  font-size: 12px;
  color: var(--ink-4);
}

.cp-caret {
  display: inline-block;
  width: 2px;
  height: 1.02em;
  margin-left: 2px;
  vertical-align: -0.16em;
  background: var(--cinnabar);
  animation: cp-blink 1s steps(1) infinite;
}

.cp-draft__hint {
  margin-top: 7px;
  font-size: 11.5px;
  color: var(--ink-4);
  line-height: 1.55;
}

.cp-draft__note {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 9px;
  padding: 8px 10px;
  border-radius: 9px;
  background: var(--surface-sunk);
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
}

.cp-draft__note svg {
  flex: none;
  margin-top: 2px;
}

.cp-draft__note--warn {
  background: var(--warn-soft);
  color: #714b15;
}

/* Citations */
.cp-cites {
  margin-top: 12px;
}

.cp-cites__title {
  display: flex;
  align-items: center;
  gap: 5px;
  font-size: 11.5px;
  font-weight: 600;
  letter-spacing: 0.04em;
  color: var(--ink-2);
}

.cp-cites__title svg {
  color: var(--gold-deep);
}

.cp-cites__count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 17px;
  height: 17px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
  font-size: 10.5px;
  font-weight: 550;
  color: var(--ink-3);
}

.cp-cites__list {
  display: flex;
  flex-direction: column;
  gap: 7px;
  margin-top: 7px;
  max-height: 210px;
  overflow-y: auto;
  padding-right: 2px;
}

.cp-cite {
  padding: 9px 10px;
  border-radius: 10px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
}

.cp-cite__head {
  display: flex;
  align-items: baseline;
  gap: 6px;
}

.cp-cite__index {
  flex: none;
  font-family: var(--font-sans);
  font-size: 11px;
  font-weight: 650;
  color: var(--cinnabar);
  font-variant-numeric: tabular-nums;
}

.cp-cite__title {
  font-family: var(--font-serif);
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.cp-cite__excerpt {
  margin-top: 4px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
}

.cp-cite__foot {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 7px;
}

.cp-cite__link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11px;
  color: var(--ink-3);
  transition: color 0.15s ease;
}

.cp-cite__link:hover {
  color: var(--cinnabar);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.cp-cite__insert {
  display: inline-flex;
  align-items: center;
  height: 23px;
  padding: 0 7px;
  border-radius: 6px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  font-size: 11px;
  font-weight: 550;
  color: var(--ink-2);
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease;
}

.cp-cite__insert:hover:not(:disabled) {
  border-color: rgba(185, 74, 47, 0.35);
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
}

.cp-cite__insert:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

.cp-cite__done {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  font-size: 11px;
  color: var(--ok);
}

/* Actions */
.cp-draft__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 12px;
}

.cp-draft__actions .btn {
  height: 33px;
  padding: 0 10px;
  font-size: 12px;
}

.cp-draft__accept {
  box-shadow: 0 1px 2px rgba(138, 50, 30, 0.2), 0 8px 16px -12px rgba(138, 50, 30, 0.6);
}

/* Error */
.cp-error {
  padding: 13px 14px;
  border-radius: 11px;
  border: 1px solid rgba(178, 63, 43, 0.2);
  background: var(--danger-soft);
  color: #7e2c1e;
}

.cp-error__head {
  display: flex;
  align-items: flex-start;
  gap: 8px;
}

.cp-error__head svg {
  flex: none;
  margin-top: 1px;
  color: var(--danger);
}

.cp-error__title {
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.55;
  color: #6f2518;
  overflow-wrap: anywhere;
}

.cp-error__hint {
  margin-top: 5px;
  padding-left: 25px;
  font-size: 11.5px;
  line-height: 1.65;
  color: #8a3a2a;
}

.cp-error__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 11px;
  padding-left: 25px;
}

.cp-error__actions .btn {
  height: 31px;
  padding: 0 10px;
  font-size: 12px;
}

@keyframes cp-blink {
  0%,
  49% {
    opacity: 1;
  }
  50%,
  100% {
    opacity: 0;
  }
}

@media (prefers-reduced-motion: reduce) {
  .cp-caret {
    animation: none;
  }
}
</style>
