<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import {
  AlertCircle,
  AlertTriangle,
  ArrowDown,
  ArrowUpRight,
  BookOpen,
  CircleStop,
  ExternalLink,
  Feather,
  Globe,
  Quote,
  RotateCw,
} from 'lucide-vue-next'
import type { ChatMessageView } from '~/types/research'
import type { Citation } from '~/types/api'
import { SUGGESTED_PROMPTS, safeHttpUrl } from '~/utils/research'
import { formatLatency, formatTokens, providerLabel } from '~/utils/format'
import ErrorState from '~/components/ui/ErrorState.vue'
import ResearchAnswerText from '~/components/research/ResearchAnswerText.vue'

const props = withDefaults(
  defineProps<{
    messages: ChatMessageView[]
    loading?: boolean
    error?: string | null
    streaming?: boolean
    kbCount?: number
    selectedKbCount?: number
    pendingHint?: string
    demoMode?: boolean
  }>(),
  {
    loading: false,
    error: null,
    streaming: false,
    kbCount: 0,
    selectedKbCount: 0,
    pendingHint: '正在组织回答…',
    demoMode: false,
  },
)

const emit = defineEmits<{
  (e: 'suggest', text: string): void
  (e: 'retry', key: string): void
  (e: 'retry-load'): void
}>()

const prompts = SUGGESTED_PROMPTS

const scroller = ref<HTMLElement | null>(null)
const stick = ref(true)
const showJump = ref(false)

function distanceFromBottom(): number {
  const el = scroller.value
  if (!el) return 0
  return el.scrollHeight - el.scrollTop - el.clientHeight
}

function scrollToBottom(smooth = false): void {
  const el = scroller.value
  if (!el) return
  stick.value = true
  showJump.value = false
  el.scrollTo({ top: el.scrollHeight, behavior: smooth ? 'smooth' : 'auto' })
}

function onScroll(): void {
  const distance = distanceFromBottom()
  stick.value = distance < 120
  showJump.value = distance > 260
}

function jumpToBottom(): void {
  scrollToBottom(true)
}

const lastTick = computed(() => {
  const last = props.messages[props.messages.length - 1]
  if (!last) return ''
  return `${last.key}:${last.content.length}:${last.pending ? 'p' : ''}:${last.stopped ? 's' : ''}:${last.error || ''}`
})

// The messages array is replaced when a conversation loads / a reconcile lands / a retry rewrites
// the exchange. A same-shape replacement is a reconcile: keep the reader's position so the answer
// they were just reading stays in view while citations appear below. Otherwise snap to the bottom.
let previousMessages: ChatMessageView[] | null = null
watch(
  () => props.messages,
  async (next) => {
    const previous = previousMessages
    previousMessages = next
    const sameShape =
      previous != null &&
      previous.length > 0 &&
      previous.length === next.length &&
      previous.every((message, index) => message.role === next[index]?.role)
    if (sameShape) return
    stick.value = true
    showJump.value = false
    await nextTick()
    scrollToBottom()
  },
  { flush: 'post' },
)

// Streaming deltas, optimistic rows, and status changes: follow only when the reader is at the bottom.
watch(
  lastTick,
  async () => {
    if (!stick.value) return
    await nextTick()
    scrollToBottom()
  },
  { flush: 'post' },
)

function assistantMetaVisible(message: ChatMessageView): boolean {
  return Boolean(
    message.demoMode ||
      props.demoMode ||
      message.searchUsed ||
      message.usage?.total_tokens ||
      message.latencyMs ||
      message.model ||
      message.provider,
  )
}

function citationUrl(citation: Citation): string | null {
  return safeHttpUrl(citation.url)
}

function citationHost(citation: Citation): string {
  const safe = citationUrl(citation)
  if (!safe) return ''
  try {
    return new URL(safe).hostname
  } catch {
    return ''
  }
}

function providerText(message: ChatMessageView): string {
  if (message.model) return message.model
  return providerLabel(message.provider)
}

defineExpose({ scrollToBottom })
</script>

<template>
  <div class="thread">
    <div ref="scroller" class="thread-scroll" @scroll.passive="onScroll">
      <!-- Loading conversation -->
      <div v-if="loading" class="thread-inner thread-inner--center" aria-busy="true" aria-label="正在加载对话">
        <div class="thread-skeleton" aria-hidden="true">
          <div class="thread-skeleton__row thread-skeleton__row--user">
            <div class="skeleton" style="width: 200px; height: 38px; border-radius: 14px 14px 5px 14px" />
          </div>
          <div class="thread-skeleton__row">
            <div class="skeleton thread-skeleton__seal" />
            <div class="thread-skeleton__lines">
              <div class="skeleton skeleton-line" style="width: 92%" />
              <div class="skeleton skeleton-line" style="width: 84%" />
              <div class="skeleton skeleton-line" style="width: 56%" />
            </div>
          </div>
        </div>
        <p class="sr-only" role="status">正在加载对话…</p>
      </div>

      <!-- Load error -->
      <div v-else-if="error" class="thread-inner thread-inner--center">
        <ErrorState
          title="对话暂时没有加载出来"
          :message="error"
          retry-label="重新加载"
          @retry="emit('retry-load')"
        />
      </div>

      <!-- Welcome -->
      <div v-else-if="messages.length === 0" class="thread-inner thread-inner--center">
        <div class="welcome">
          <span class="welcome__seal" aria-hidden="true"><Feather :size="22" :stroke-width="1.5" /></span>
          <p class="eyebrow no-rule welcome__eyebrow">Research Assistant</p>
          <h2 class="welcome__title serif">从一个好问题开始</h2>
          <p class="welcome__text">
            研究助手会结合你选择的知识库与联网检索结果，给出带出处的回答。文献、笔记与网页，都可以成为论证的起点。
          </p>

          <div class="welcome__prompts" aria-label="推荐问题">
            <button
              v-for="(prompt, index) in prompts"
              :key="prompt"
              type="button"
              class="prompt"
              :disabled="streaming"
              @click="emit('suggest', prompt)"
            >
              <span class="prompt__index tabular" aria-hidden="true">{{ String(index + 1).padStart(2, '0') }}</span>
              <span class="prompt__text">{{ prompt }}</span>
              <ArrowUpRight class="prompt__arrow" :size="15" :stroke-width="1.7" aria-hidden="true" />
            </button>
          </div>

          <div class="welcome__hint">
            <BookOpen :size="14" :stroke-width="1.7" aria-hidden="true" />
            <span v-if="kbCount === 0">
              还没有知识库。研究助手会先直接依据模型知识回答；
              <NuxtLink to="/app/knowledge?new=1" class="welcome__link">新建知识库</NuxtLink>
              后，回答便可附上文献出处。
            </span>
            <span v-else-if="selectedKbCount === 0">
              已创建 {{ kbCount }} 个知识库。在上方「知识库」中选中后，回答会优先引用其中的片段。
            </span>
            <span v-else>
              已选择 {{ selectedKbCount }} 个知识库，回答会引用相关片段并标注出处。回答由 AI 生成，请核对关键引文。
            </span>
          </div>
        </div>
      </div>

      <!-- Thread -->
      <div v-else class="thread-inner">
        <div class="messages">
          <template v-for="message in messages" :key="message.key">
            <!-- User -->
            <div v-if="message.role === 'user'" class="msg msg--user">
              <div class="user-bubble" :title="message.createdAt ? `发送于 ${message.createdAt}` : undefined">
                {{ message.content }}
              </div>
            </div>

            <!-- Assistant -->
            <article v-else class="msg msg--assistant" :aria-busy="message.streaming ? 'true' : undefined">
              <span class="assistant-seal" aria-hidden="true"><Feather :size="14" :stroke-width="1.6" /></span>
              <div class="assistant-body">
                <div class="assistant-author">
                  <span class="assistant-name serif">DeepWrite</span>
                  <span v-if="message.demoMode || demoMode" class="badge badge-warn assistant-demo">
                    <AlertTriangle :size="11" :stroke-width="2" aria-hidden="true" />
                    演示内容
                  </span>
                  <span v-if="message.searchUsed" class="chip chip-sage assistant-search">
                    <Globe :size="11" :stroke-width="1.8" aria-hidden="true" />
                    已联网检索
                  </span>
                </div>

                <ResearchAnswerText
                  v-if="message.content"
                  :text="message.content"
                  :streaming="Boolean(message.streaming)"
                />

                <div v-if="message.pending && !message.content" class="typing" role="status" aria-live="polite">
                  <span class="typing__dots" aria-hidden="true">
                    <span /><span /><span />
                  </span>
                  <span class="typing__label">{{ pendingHint }}</span>
                </div>

                <p v-if="message.stopped" class="msg-stopped">
                  <CircleStop :size="13" :stroke-width="1.9" aria-hidden="true" />
                  已停止生成
                </p>

                <div v-if="message.error" class="msg-error" role="alert">
                  <AlertCircle :size="15" :stroke-width="1.9" aria-hidden="true" />
                  <div class="msg-error__body">
                    <p>{{ message.error }}</p>
                    <div class="msg-error__actions">
                      <button
                        v-if="message.retryText && !streaming"
                        type="button"
                        class="btn btn-outline btn-sm msg-error__retry"
                        @click="emit('retry', message.key)"
                      >
                        <RotateCw :size="12" :stroke-width="1.9" aria-hidden="true" />
                        重试
                      </button>
                      <NuxtLink v-if="message.errorCode === 'quota_exceeded'" to="/app/usage" class="msg-error__link">
                        查看用量
                      </NuxtLink>
                    </div>
                  </div>
                </div>

                <div v-if="message.warnings && message.warnings.length" class="msg-warnings" role="note">
                  <AlertTriangle :size="13" :stroke-width="1.8" aria-hidden="true" />
                  <span>{{ message.warnings.join('；') }}</span>
                </div>

                <div v-if="message.citations.length > 0 && !message.streaming" class="cites">
                  <p class="cites__label">
                    <Quote :size="12" :stroke-width="1.8" aria-hidden="true" />
                    引用来源
                    <span class="cites__count tabular">{{ message.citations.length }}</span>
                  </p>
                  <ol class="cites__list">
                    <li
                      v-for="(citation, citationIndex) in message.citations"
                      :key="`${message.key}-cite-${citation.index}-${citationIndex}`"
                      class="cite"
                    >
                      <span class="cite__index tabular" aria-hidden="true">{{ citation.index }}</span>
                      <div class="cite__body">
                        <a
                          v-if="citationUrl(citation)"
                          :href="citationUrl(citation) ?? undefined"
                          class="cite__title cite__title--link"
                          target="_blank"
                          rel="noopener noreferrer"
                        >
                          {{ citation.source_title || '未命名来源' }}
                          <ExternalLink :size="11" :stroke-width="1.8" aria-hidden="true" />
                        </a>
                        <p v-else class="cite__title">
                          {{ citation.source_title || '未命名来源' }}
                        </p>
                        <p v-if="citation.excerpt" class="cite__excerpt">{{ citation.excerpt }}</p>
                        <div class="cite__foot">
                          <a
                            v-if="citationUrl(citation)"
                            :href="citationUrl(citation) ?? undefined"
                            class="cite__link"
                            target="_blank"
                            rel="noopener noreferrer"
                          >
                            <span class="cite__host truncate">{{ citationHost(citation) }}</span>
                            查看来源
                            <ExternalLink :size="11" :stroke-width="1.8" aria-hidden="true" />
                          </a>
                          <span v-else-if="citation.source_id" class="cite__tag">知识库片段</span>
                          <span v-else class="cite__tag">参考来源</span>
                        </div>
                      </div>
                    </li>
                  </ol>
                </div>

                <div v-if="assistantMetaVisible(message) && !message.streaming" class="msg-meta">
                  <span v-if="message.usage?.total_tokens" class="msg-meta__item tabular">
                    {{ formatTokens(message.usage.total_tokens) }} tokens
                  </span>
                  <span v-if="message.latencyMs" class="msg-meta__item tabular">
                    {{ formatLatency(message.latencyMs) }}
                  </span>
                  <span v-if="message.model || message.provider" class="msg-meta__item msg-meta__model">
                    {{ providerText(message) }}
                  </span>
                </div>
              </div>
            </article>
          </template>
        </div>
      </div>
    </div>

    <Transition name="jump">
      <button v-if="showJump" type="button" class="jump-btn" aria-label="回到底部" @click="jumpToBottom">
        <ArrowDown :size="14" :stroke-width="1.9" aria-hidden="true" />
        回到底部
      </button>
    </Transition>
  </div>
</template>

<style scoped>
.thread {
  position: relative;
  display: flex;
  flex-direction: column;
  flex: 1 1 auto;
  min-height: 0;
}

.thread-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-width: thin;
  scrollbar-color: rgba(34, 32, 27, 0.22) transparent;
  background:
    radial-gradient(70% 42% at 92% 4%, rgba(176, 138, 79, 0.07), transparent 70%),
    radial-gradient(60% 40% at 0% 100%, rgba(185, 74, 47, 0.035), transparent 70%),
    var(--surface);
}

.thread-inner {
  width: 100%;
  max-width: 800px;
  margin: 0 auto;
  padding: 26px 30px 30px;
}

.thread-inner--center {
  display: flex;
  flex-direction: column;
  justify-content: center;
  min-height: 100%;
  flex: 1 0 auto;
}

/* Skeleton */
.thread-skeleton {
  display: flex;
  flex-direction: column;
  gap: 24px;
  width: 100%;
}

.thread-skeleton__row {
  display: flex;
  align-items: flex-start;
  gap: 11px;
}

.thread-skeleton__row--user {
  justify-content: flex-end;
}

.thread-skeleton__seal {
  flex: none;
  width: 30px;
  height: 30px;
  border-radius: 50%;
}

.thread-skeleton__lines {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding-top: 8px;
}

/* Welcome */
.welcome {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 10px 6px 14px;
}

.welcome__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 52px;
  height: 52px;
  margin-bottom: 14px;
  border-radius: 16px;
  color: var(--on-forest);
  background: var(--forest);
  box-shadow: 0 14px 28px -18px rgba(23, 33, 28, 0.85);
}

.welcome__eyebrow {
  margin-bottom: 8px;
}

.welcome__title {
  font-size: clamp(24px, 2.5vw, 31px);
  font-weight: 600;
  letter-spacing: 0.03em;
  line-height: 1.3;
  color: var(--ink);
}

.welcome__text {
  max-width: 450px;
  margin-top: 10px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
}

.welcome__prompts {
  display: flex;
  flex-direction: column;
  gap: 7px;
  width: 100%;
  max-width: 430px;
  margin-top: 22px;
}

.prompt {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 10px 12px;
  border-radius: 11px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  color: var(--ink-2);
  text-align: left;
  transition: border-color 0.16s ease, box-shadow 0.16s ease, transform 0.16s ease, color 0.16s ease;
}

.prompt:hover:not(:disabled) {
  border-color: rgba(185, 74, 47, 0.4);
  color: var(--ink);
  transform: translateY(-1px);
  box-shadow: 0 10px 22px -18px rgba(34, 32, 27, 0.45);
}

.prompt:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 2px;
}

.prompt:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.prompt__index {
  flex: none;
  font-size: 10px;
  letter-spacing: 0.12em;
  color: var(--cinnabar);
  font-weight: 600;
}

.prompt__text {
  flex: 1;
  min-width: 0;
  font-family: var(--font-serif);
  font-size: 13.5px;
  font-weight: 500;
  line-height: 1.5;
  letter-spacing: 0.01em;
}

.prompt__arrow {
  flex: none;
  color: var(--ink-4);
  transition: transform 0.16s ease, color 0.16s ease;
}

.prompt:hover:not(:disabled) .prompt__arrow {
  color: var(--cinnabar);
  transform: translate(1px, -1px);
}

.welcome__hint {
  display: flex;
  align-items: flex-start;
  justify-content: center;
  gap: 7px;
  max-width: 460px;
  margin-top: 20px;
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--ink-3);
  text-align: left;
}

.welcome__hint svg {
  flex: none;
  margin-top: 3px;
  color: var(--gold-deep);
}

.welcome__link {
  color: var(--cinnabar-ink);
  font-weight: 550;
  text-decoration: underline;
  text-underline-offset: 2px;
  text-decoration-color: rgba(185, 74, 47, 0.35);
}

.welcome__link:hover {
  text-decoration-color: currentColor;
}

/* Messages */
.messages {
  display: flex;
  flex-direction: column;
  gap: 26px;
}

.msg--user {
  display: flex;
  justify-content: flex-end;
}

.user-bubble {
  max-width: 82%;
  padding: 10px 15px;
  border-radius: 16px 16px 5px 16px;
  background: linear-gradient(160deg, var(--forest-soft) 0%, var(--forest) 70%);
  color: var(--on-forest);
  font-size: 14px;
  line-height: 1.78;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  box-shadow: 0 12px 24px -20px rgba(23, 33, 28, 0.9);
  border: 1px solid rgba(244, 240, 232, 0.08);
}

.msg--assistant {
  display: flex;
  align-items: flex-start;
  gap: 11px;
}

.assistant-seal {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  margin-top: 1px;
  border-radius: 50%;
  color: var(--on-forest);
  background: var(--forest);
  box-shadow: 0 8px 16px -12px rgba(23, 33, 28, 0.8);
}

.assistant-body {
  flex: 1;
  min-width: 0;
}

.assistant-author {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 7px;
  margin-bottom: 5px;
}

.assistant-name {
  font-size: 13px;
  font-weight: 600;
  letter-spacing: 0.06em;
  color: var(--ink-2);
}

.assistant-demo {
  font-size: 10.5px;
  padding: 2px 6px;
}

.assistant-search {
  height: 21px;
  font-size: 10.5px;
  padding: 0 7px;
}

.typing {
  display: inline-flex;
  align-items: center;
  gap: 9px;
  padding: 6px 0 3px;
}

.typing__dots {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.typing__dots span {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--cinnabar);
  opacity: 0.35;
  animation: dw-typing 1.15s ease-in-out infinite;
}

.typing__dots span:nth-child(2) {
  animation-delay: 0.16s;
}

.typing__dots span:nth-child(3) {
  animation-delay: 0.32s;
}

.typing__label {
  font-size: 12.5px;
  color: var(--ink-3);
  letter-spacing: 0.01em;
}

.msg-stopped {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-top: 8px;
  padding: 3px 9px;
  border-radius: 999px;
  background: var(--paper-2);
  border: 1px solid var(--line);
  font-size: 11px;
  font-weight: 500;
  color: var(--ink-3);
}

.msg-error {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  margin-top: 10px;
  padding: 10px 12px;
  border-radius: 11px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.2);
  color: #7e2c1e;
  font-size: 12.5px;
  line-height: 1.65;
}

.msg-error > svg {
  flex: none;
  margin-top: 3px;
}

.msg-error__body {
  flex: 1;
  min-width: 0;
}

.msg-error__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
  margin-top: 8px;
}

.msg-error__retry {
  height: 29px;
  padding: 0 10px;
  font-size: 12px;
  border-color: rgba(178, 63, 43, 0.35);
  color: #7e2c1e;
  background: rgba(255, 253, 249, 0.7);
}

.msg-error__retry:hover {
  background: var(--surface-raised);
}

.msg-error__link {
  font-size: 12px;
  font-weight: 550;
  color: #7e2c1e;
  text-decoration: underline;
  text-underline-offset: 2px;
}

.msg-warnings {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin-top: 9px;
  padding: 7px 10px;
  border-radius: 9px;
  background: var(--warn-soft);
  border: 1px solid rgba(165, 111, 31, 0.18);
  color: #714b15;
  font-size: 11.5px;
  line-height: 1.6;
}

.msg-warnings svg {
  flex: none;
  margin-top: 3px;
}

/* Citations */
.cites {
  margin-top: 14px;
  padding: 12px 13px 10px;
  border-radius: 13px;
  background: var(--surface-raised);
  border: 1px solid var(--line);
  box-shadow: 0 12px 26px -24px rgba(34, 32, 27, 0.45);
}

.cites__label {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-bottom: 8px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.12em;
  color: var(--ink-3);
}

.cites__label svg {
  color: var(--gold-deep);
}

.cites__count {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 17px;
  height: 17px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--gold-soft);
  color: var(--gold-deep);
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0;
}

.cites__list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.cite {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding-top: 9px;
  border-top: 1px solid var(--line-soft);
}

.cite:first-child {
  padding-top: 0;
  border-top: 0;
}

.cite__index {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 21px;
  height: 21px;
  margin-top: 1px;
  border-radius: 7px;
  background: var(--cinnabar-soft);
  border: 1px solid rgba(185, 74, 47, 0.16);
  color: var(--cinnabar-ink);
  font-size: 10.5px;
  font-weight: 600;
}

.cite__body {
  flex: 1;
  min-width: 0;
}

.cite__title {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: var(--font-serif);
  font-size: 13px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--ink);
  overflow-wrap: anywhere;
  text-align: left;
}

.cite__title--link {
  color: var(--ink);
  text-decoration: underline;
  text-decoration-color: rgba(34, 32, 27, 0.18);
  text-underline-offset: 3px;
  transition: color 0.15s ease, text-decoration-color 0.15s ease;
}

.cite__title--link:hover {
  color: var(--cinnabar-ink);
  text-decoration-color: currentColor;
}

.cite__title svg {
  flex: none;
  color: var(--ink-4);
}

.cite__excerpt {
  margin-top: 2px;
  font-size: 11.5px;
  line-height: 1.7;
  color: var(--ink-3);
  display: -webkit-box;
  -webkit-line-clamp: 3;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
}

.cite__foot {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-top: 4px;
  font-size: 11px;
}

.cite__link {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--cinnabar-ink);
  font-weight: 550;
  min-width: 0;
}

.cite__link:hover {
  text-decoration: underline;
  text-underline-offset: 2px;
}

.cite__host {
  max-width: 180px;
  color: var(--ink-4);
  font-weight: 400;
}

.cite__tag {
  color: var(--ink-4);
  font-size: 10.5px;
  letter-spacing: 0.02em;
}

/* Meta */
.msg-meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 10px;
  margin-top: 10px;
  font-size: 10.5px;
  color: var(--ink-4);
  line-height: 1.5;
}

.msg-meta__item {
  position: relative;
  white-space: nowrap;
}

.msg-meta__model {
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: var(--font-mono);
  font-size: 10px;
  letter-spacing: 0;
}

/* Jump to bottom */
.jump-btn {
  position: absolute;
  left: 50%;
  bottom: 14px;
  z-index: 5;
  transform: translateX(-50%);
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 12px;
  border-radius: 999px;
  border: 1px solid var(--line-strong);
  background: var(--surface-raised);
  color: var(--ink-2);
  font-size: 11.5px;
  font-weight: 550;
  box-shadow: var(--shadow-sm);
  transition: border-color 0.15s ease, color 0.15s ease, transform 0.15s ease;
}

.jump-btn:hover {
  border-color: var(--cinnabar);
  color: var(--cinnabar-ink);
}

.jump-enter-active,
.jump-leave-active {
  transition: opacity 0.18s ease, transform 0.18s ease;
}

.jump-enter-from,
.jump-leave-to {
  opacity: 0;
  transform: translate(-50%, 6px);
}

@keyframes dw-typing {
  0%,
  80%,
  100% {
    opacity: 0.28;
    transform: translateY(0);
  }
  40% {
    opacity: 1;
    transform: translateY(-2px);
  }
}

@media (max-width: 900px) {
  .thread-inner {
    padding: 20px 18px 24px;
  }

  .user-bubble {
    max-width: 88%;
  }
}

@media (max-width: 560px) {
  .thread-inner {
    padding: 18px 14px 22px;
  }

  .messages {
    gap: 22px;
  }

  .msg--assistant {
    gap: 8px;
  }

  .assistant-seal {
    width: 26px;
    height: 26px;
  }

  .user-bubble {
    max-width: 92%;
    font-size: 13.5px;
  }

  .cites {
    padding: 10px 10px 8px;
  }
}
</style>
