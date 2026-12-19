<script setup lang="ts">
/**
 * DeepWrite writing copilot — the right-hand "写作助手" panel.
 * Owns the compose SSE state machine; inserts accepted drafts through the
 * DocumentEditor's DeepWrite handle (never touches CodeMirror or LaTeX internals).
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import type { Component } from 'vue'
import {
  Info,
  ListTree,
  PenLine,
  RefreshCw,
  Sparkles,
  TextQuote,
  Wand2,
  WandSparkles,
  X,
} from 'lucide-vue-next'
import type { Citation, Id, ListResult } from '~/types/api'
import type {
  ComposeAction,
  ComposeActionOption,
  ComposeDeltaPayload,
  ComposeDonePayload,
  ComposeErrorInfo,
  ComposeErrorPayload,
  ComposeMetaPayload,
  ComposeRequest,
  DocumentEditorHandle,
  KnowledgeBaseOption,
} from '~/types/editor'
import {
  COMPOSE_ACTION_OPTIONS,
  buildComposeRequest,
  composeActionOption,
  countWords,
  describeComposeError,
  describeComposeFailure,
  validateComposeInput,
} from '~/utils/editor'
import { toApiError } from '~/utils/http'
import CopilotDraft from './CopilotDraft.vue'
import CopilotSources from './CopilotSources.vue'

const props = withDefaults(
  defineProps<{
    editor: DocumentEditorHandle | null
    selectionText: string
    documentId: Id | null
    closable?: boolean
  }>(),
  { closable: false },
)

const emit = defineEmits<{
  (e: 'accepted'): void
  (e: 'close'): void
}>()

type ComposePhase = 'idle' | 'streaming' | 'done' | 'error'

const ACTION_ICONS: Record<ComposeAction, Component> = {
  continue: PenLine,
  rewrite: RefreshCw,
  polish: Sparkles,
  outline: ListTree,
  custom: Wand2,
}

const MAX_KBS = 10

const api = useApi()
const auth = useAuth()
const runtime = useRuntimeMeta()

/* ------------------------------ Panel state ------------------------------ */

const action = ref<ComposeAction>('continue')
const instruction = ref('')
const validation = ref('')
const instructionEl = ref<HTMLTextAreaElement | null>(null)
const bodyEl = ref<HTMLElement | null>(null)

const phase = ref<ComposePhase>('idle')
const draft = ref('')
const citations = ref<Citation[]>([])
const meta = ref<ComposeMetaPayload | null>(null)
const demoMode = ref(false)
const streamError = ref('')
const stopped = ref(false)
const errorInfo = ref<ComposeErrorInfo | null>(null)
const insertedCitation = ref<number | null>(null)

const streaming = computed(() => phase.value === 'streaming')
const currentOption = computed(() => composeActionOption(action.value))
const activeAction = ref<ComposeAction | null>(null)
const lastRequest = ref<ComposeRequest | null>(null)

let abortController: AbortController | null = null
let runSeq = 0
let citationTimer: ReturnType<typeof setTimeout> | null = null

/* ------------------------------ Selection preview ------------------------------ */

const hasSelection = computed(() => props.selectionText.trim().length > 0)
const selectionPreview = computed(() => {
  const text = props.selectionText.trim()
  return text.length > 220 ? `${text.slice(0, 220)}…` : text
})
const selectionWords = computed(() => countWords(props.selectionText))

/* ------------------------------ Sources ------------------------------ */

const kbs = ref<KnowledgeBaseOption[]>([])
const kbsLoading = ref(true)
const kbsError = ref('')
const selectedKbIds = ref<string[]>([])
const useSearch = ref(false)
let kbSeq = 0

const webSearchAvailable = computed(() => runtime.meta?.features?.web_search !== false)
const showDemoHint = computed(() => runtime.demoMode)

async function loadKbs(): Promise<void> {
  const seq = ++kbSeq
  kbsLoading.value = true
  kbsError.value = ''
  try {
    const data = await api.get<ListResult<KnowledgeBaseOption>>('/knowledge-bases', {
      query: { limit: 100, offset: 0 },
      silent: true,
    })
    if (seq !== kbSeq) return
    const list = Array.isArray(data?.items) ? data.items : []
    kbs.value = list
    const valid = new Set(list.map((kb) => String(kb.id)))
    selectedKbIds.value = selectedKbIds.value.filter((id) => valid.has(id))
  } catch (error) {
    if (seq !== kbSeq) return
    kbs.value = []
    kbsError.value = toApiError(error).message || '知识库加载失败，请稍后重试。'
  } finally {
    if (seq === kbSeq) kbsLoading.value = false
  }
}

/* ------------------------------ Draft demo badge ------------------------------ */

const draftDemo = computed(() => {
  if (meta.value && typeof meta.value.demo_mode === 'boolean') return meta.value.demo_mode
  return runtime.demoMode
})

/* ------------------------------ Compose helpers ------------------------------ */

function parseEvent<T>(data: string): T | null {
  try {
    return JSON.parse(data) as T
  } catch {
    return null
  }
}

function nextTickScrollToDraft(): void {
  void nextTick(() => {
    const el = bodyEl.value
    if (el) el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' })
  })
}

function resetDraft(): void {
  phase.value = 'idle'
  draft.value = ''
  citations.value = []
  meta.value = null
  demoMode.value = false
  streamError.value = ''
  stopped.value = false
  errorInfo.value = null
  insertedCitation.value = null
}

async function runCompose(payload: ComposeRequest, target: ComposeAction): Promise<void> {
  const seq = ++runSeq
  abortController?.abort()
  const controller = new AbortController()
  abortController = controller

  lastRequest.value = payload
  activeAction.value = target
  action.value = target
  phase.value = 'streaming'
  draft.value = ''
  citations.value = []
  meta.value = null
  demoMode.value = false
  streamError.value = ''
  stopped.value = false
  errorInfo.value = null
  insertedCitation.value = null
  validation.value = ''
  nextTickScrollToDraft()

  const outcome: { sawDone: boolean; failure: ComposeErrorInfo | null } = { sawDone: false, failure: null }

  try {
    await streamSSE('/ai/compose', {
      body: payload,
      signal: controller.signal,
      onEvent: ({ event, data }) => {
        if (seq !== runSeq) return
        if (event === 'meta') {
          const parsed = parseEvent<ComposeMetaPayload>(data)
          if (!parsed) return
          meta.value = parsed
          if (typeof parsed.demo_mode === 'boolean') demoMode.value = parsed.demo_mode
          if (Array.isArray(parsed.citations) && parsed.citations.length > 0) citations.value = parsed.citations
        } else if (event === 'delta') {
          const parsed = parseEvent<ComposeDeltaPayload>(data)
          if (parsed && typeof parsed.text === 'string') draft.value += parsed.text
        } else if (event === 'done') {
          outcome.sawDone = true
          const parsed = parseEvent<ComposeDonePayload>(data)
          if (parsed && Array.isArray(parsed.citations) && parsed.citations.length > 0) {
            citations.value = parsed.citations
          }
        } else if (event === 'error') {
          const parsed = parseEvent<ComposeErrorPayload>(data)
          outcome.failure = describeComposeFailure({
            code: parsed?.error?.code,
            message: parsed?.error?.message,
          })
        }
      },
    })
  } catch (error) {
    if (seq !== runSeq) return
    if (!controller.signal.aborted) {
      const info = describeComposeError(error)
      errorInfo.value = info
      if (draft.value.trim()) {
        streamError.value = info.message
        phase.value = 'done'
      } else {
        phase.value = 'error'
      }
      return
    }
  } finally {
    if (seq === runSeq) abortController = null
  }

  if (seq !== runSeq) return

  if (controller.signal.aborted) {
    if (draft.value.trim()) {
      stopped.value = true
      phase.value = 'done'
    } else {
      phase.value = 'idle'
    }
    return
  }

  if (outcome.failure) {
    if (draft.value.trim()) {
      streamError.value = outcome.failure.message
      phase.value = 'done'
    } else {
      errorInfo.value = outcome.failure
      phase.value = 'error'
    }
    return
  }

  if (outcome.sawDone) {
    if (draft.value.trim()) {
      phase.value = 'done'
    } else {
      errorInfo.value = describeComposeFailure({ code: 'empty_response', message: '模型没有返回任何内容' })
      phase.value = 'error'
    }
    return
  }

  // The stream closed without a terminal frame.
  if (draft.value.trim()) {
    streamError.value = '连接提前结束，生成内容可能不完整'
    phase.value = 'done'
  } else {
    errorInfo.value = describeComposeFailure({ code: 'network', message: '连接提前结束，未收到生成内容' })
    phase.value = 'error'
  }
}

async function startCompose(target: ComposeAction): Promise<void> {
  if (streaming.value) return
  action.value = target
  validation.value = ''
  const editor = props.editor
  if (!editor) {
    validation.value = '文档编辑器尚未准备好，请稍候再试。'
    return
  }
  const context = editor.getAIContext()
  const message = validateComposeInput({
    action: target,
    instruction: instruction.value,
    selectedText: context.selectedText,
  })
  if (message) {
    validation.value = message
    return
  }
  const payload = buildComposeRequest({
    action: target,
    instruction: instruction.value,
    selectedText: context.selectedText,
    contextBefore: context.contextBefore,
    contextAfter: context.contextAfter,
    documentId: props.documentId,
    kbIds: selectedKbIds.value,
    useSearch: useSearch.value,
  })
  await runCompose(payload, target)
}

function onActionClick(option: ComposeActionOption): void {
  if (streaming.value) return
  validation.value = ''
  if (option.value === 'custom') {
    action.value = 'custom'
    void nextTick(() => instructionEl.value?.focus())
    return
  }
  void startCompose(option.value)
}

function onInstructionSubmit(): void {
  if (streaming.value) return
  void startCompose(action.value)
}

function onInstructionInput(): void {
  if (validation.value) validation.value = ''
}

function stopDraft(): void {
  if (phase.value !== 'streaming') return
  abortController?.abort()
}

function discardDraft(): void {
  if (phase.value === 'streaming') {
    runSeq += 1
    abortController?.abort()
    abortController = null
  }
  resetDraft()
}

function regenerateDraft(): void {
  if (streaming.value) return
  const request = lastRequest.value
  if (request) {
    void runCompose({ ...request }, activeAction.value ?? action.value)
  } else {
    void startCompose(action.value)
  }
}

function retryDraft(): void {
  regenerateDraft()
}

function acceptDraft(): void {
  const editor = props.editor
  if (!editor || phase.value !== 'done' || !draft.value.trim()) return
  const target = activeAction.value ?? action.value
  const text = draft.value.trim()
  if (target === 'rewrite' || target === 'polish') {
    editor.replaceSelection(text)
  } else if (target === 'outline') {
    editor.insertAfterSelection(text)
  } else {
    editor.insertAtSelection(text)
  }
  editor.focus()
  emit('accepted')
  resetDraft()
}

function insertCitationMarker(index: number): void {
  const editor = props.editor
  if (!editor) return
  editor.insertCitation(index)
  emit('accepted')
  insertedCitation.value = index
  if (citationTimer) clearTimeout(citationTimer)
  citationTimer = setTimeout(() => {
    citationTimer = null
    insertedCitation.value = null
  }, 2400)
}

/* ------------------------------ Watchers + lifecycle ------------------------------ */

watch(
  () => props.selectionText,
  () => {
    if (validation.value) validation.value = ''
  },
)

// When a draft (or an error) lands, bring the accept / retry actions and any
// citations into view; the rail body scrolls independently of the document.
watch(phase, async (next) => {
  if (next !== 'done' && next !== 'error') return
  await nextTick()
  const el = bodyEl.value
  if (el) el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' })
})

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null) return
    if (previous != null && String(previous) === String(spaceId)) return
    selectedKbIds.value = []
    useSearch.value = false
    void loadKbs()
  },
)

onMounted(() => {
  void loadKbs()
  void runtime.loadMeta()
})

onBeforeUnmount(() => {
  runSeq += 1
  abortController?.abort()
  abortController = null
  if (citationTimer) {
    clearTimeout(citationTimer)
    citationTimer = null
  }
})
</script>

<template>
  <div class="cp copilot-panel">
    <header class="cp-head">
      <div class="cp-head__top">
        <div class="cp-head__title-wrap">
          <span class="cp-head__seal" aria-hidden="true">
            <Sparkles :size="17" :stroke-width="1.8" />
          </span>
          <div class="cp-head__text">
            <h2 class="cp-head__title">写作助手</h2>
            <p class="cp-head__sub">选中文字改写润色，或在光标处续写</p>
          </div>
        </div>
        <button
          v-if="closable"
          type="button"
          class="cp-head__close"
          aria-label="关闭写作助手"
          title="关闭"
          @click="emit('close')"
        >
          <X :size="17" :stroke-width="1.9" aria-hidden="true" />
        </button>
      </div>
      <div class="cp-tabs" role="tablist" aria-label="助手面板">
        <button type="button" class="cp-tab is-active" role="tab" aria-selected="true">
          <PenLine :size="13" :stroke-width="1.8" aria-hidden="true" />
          写作助手
        </button>
      </div>
    </header>

    <div ref="bodyEl" class="cp-body">
      <!-- Selection -->
      <section class="cp-selection" aria-label="当前选区" aria-live="polite">
        <div class="cp-selection__head">
          <span class="cp-section-label">
            <TextQuote :size="14" :stroke-width="1.8" aria-hidden="true" />
            选区
          </span>
          <span v-if="hasSelection" class="cp-selection__count">已选 {{ selectionWords }} 字</span>
          <span v-else class="cp-selection__none">未选中文字</span>
        </div>
        <blockquote v-if="hasSelection" class="cp-selection__quote">{{ selectionPreview }}</blockquote>
        <p v-else class="cp-selection__hint">
          改写与润色需要先选中文字；续写、生成大纲与自定义会在光标处或选区之后生成。
        </p>
      </section>

      <!-- Actions -->
      <section class="cp-actions" aria-label="写作操作">
        <div class="cp-actions__head">
          <span class="cp-section-label">
            <WandSparkles :size="14" :stroke-width="1.8" aria-hidden="true" />
            写作操作
          </span>
        </div>
        <div class="cp-action-grid" role="group" aria-label="写作操作">
          <button
            v-for="option in COMPOSE_ACTION_OPTIONS"
            :key="option.value"
            type="button"
            class="cp-action"
            :class="{ 'is-active': action === option.value, 'is-running': streaming && activeAction === option.value }"
            :aria-pressed="action === option.value"
            :title="option.hint"
            :disabled="streaming"
            @click="onActionClick(option)"
          >
            <component :is="ACTION_ICONS[option.value]" :size="15" :stroke-width="1.8" aria-hidden="true" />
            <span>{{ option.label }}</span>
            <span v-if="option.requiresSelection" class="cp-action__req" aria-hidden="true">需选区</span>
          </button>
        </div>
        <p class="cp-action-hint">
          {{ currentOption.hint }}；生成后可{{ currentOption.acceptLabel }}。
          <template v-if="currentOption.requiresSelection">此项需要先在文档中选中文字。</template>
        </p>

        <div class="field cp-instruction">
          <label class="label" for="cp-instruction">
            {{ action === 'custom' ? '自定义要求' : '补充要求' }}
            <span class="optional">{{ action === 'custom' ? '必填' : '可选' }} · 最多 2000 字</span>
          </label>
          <textarea
            id="cp-instruction"
            ref="instructionEl"
            v-model="instruction"
            class="textarea cp-instruction__input"
            rows="2"
            maxlength="2000"
            :disabled="streaming"
            :placeholder="
              action === 'custom'
                ? '例如：用更学术的语气重写这段话，并补充一个反例。'
                : '可选，例如：侧重理论框架与研究缺口；更简洁；保留原有论点。'
            "
            @input="onInstructionInput"
            @keydown.ctrl.enter.prevent="onInstructionSubmit"
            @keydown.meta.enter.prevent="onInstructionSubmit"
          />
          <p v-if="validation" class="field-error cp-validation" role="alert">{{ validation }}</p>
        </div>

        <button
          v-if="action === 'custom'"
          type="button"
          class="btn btn-primary cp-generate"
          :disabled="streaming"
          @click="onInstructionSubmit"
        >
          <span v-if="streaming" class="spinner" aria-hidden="true" />
          <Wand2 v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
          {{ streaming ? '正在生成…' : '开始生成' }}
        </button>
      </section>

      <!-- Sources -->
      <CopilotSources
        v-model:selected-ids="selectedKbIds"
        v-model:use-search="useSearch"
        :kbs="kbs"
        :loading="kbsLoading"
        :error="kbsError"
        :web-search-available="webSearchAvailable"
        :demo-mode="showDemoHint"
        :disabled="streaming"
        @retry="loadKbs"
      />

      <!-- Draft / result -->
      <CopilotDraft
        :phase="phase"
        :draft="draft"
        :citations="citations"
        :demo-mode="draftDemo"
        :stream-error="streamError"
        :stopped="stopped"
        :error="errorInfo"
        :accept-label="currentOption.acceptLabel"
        :can-accept="Boolean(editor) && Boolean(documentId)"
        :inserted-citation="insertedCitation"
        @stop="stopDraft"
        @accept="acceptDraft"
        @regenerate="regenerateDraft"
        @discard="discardDraft"
        @retry="retryDraft"
        @insert-citation="insertCitationMarker"
      />
    </div>

    <footer class="cp-foot">
      <Info :size="13" :stroke-width="1.8" aria-hidden="true" />
      <span>AI 生成内容仅供参考，请核对引用与事实</span>
    </footer>
  </div>
</template>

<style scoped>
.cp {
  display: flex;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  background: linear-gradient(180deg, #fdfbf7 0%, #faf7f1 100%);
  border: 1px solid var(--line);
  border-radius: 16px;
  box-shadow: var(--shadow-card);
  overflow: hidden;
}

/* ------------------------------ Head ------------------------------ */

.cp-head {
  position: relative;
  flex: none;
  padding: 15px 16px 0;
  background:
    radial-gradient(90% 120% at 100% 0%, rgba(185, 74, 47, 0.07) 0%, rgba(185, 74, 47, 0) 62%),
    linear-gradient(180deg, #fcfaf5 0%, #fbf8f2 100%);
  border-bottom: 1px solid var(--line-soft);
}

.cp-head::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  height: 2px;
  background: linear-gradient(90deg, var(--cinnabar), rgba(185, 74, 47, 0.35) 46%, transparent);
}

.cp-head__top {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px;
}

.cp-head__title-wrap {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.cp-head__seal {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  color: #fdf9f2;
  background: linear-gradient(160deg, #c2573b 0%, var(--cinnabar) 52%, var(--cinnabar-deep) 100%);
  box-shadow: 0 3px 10px -4px rgba(138, 50, 30, 0.55), inset 0 1px 0 rgba(255, 255, 255, 0.22);
}

.cp-head__text {
  min-width: 0;
}

.cp-head__title {
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 650;
  letter-spacing: 0.04em;
  line-height: 1.3;
  color: var(--ink);
}

.cp-head__sub {
  margin-top: 3px;
  font-size: 11.5px;
  line-height: 1.5;
  color: var(--ink-3);
}

.cp-head__close {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  margin: -2px -4px 0 0;
  border-radius: 9px;
  color: var(--ink-3);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.cp-head__close:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.cp-tabs {
  display: flex;
  align-items: center;
  gap: 2px;
  margin-top: 10px;
  margin-bottom: -1px;
}

.cp-tab {
  position: relative;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 34px;
  padding: 0 10px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-3);
  border-bottom: 2px solid transparent;
  transition: color 0.15s ease;
}

.cp-tab.is-active {
  color: var(--cinnabar-ink);
  border-bottom-color: var(--cinnabar);
}

/* ------------------------------ Body ------------------------------ */

.cp-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  scrollbar-gutter: stable;
}

.cp-section-label {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  font-family: var(--font-sans);
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.12em;
  color: var(--ink-3);
  text-transform: none;
}

.cp-section-label svg {
  color: var(--ink-4);
}

/* Selection */
.cp-selection {
  margin: 12px 16px 0;
  padding: 10px 12px;
  border-radius: 11px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
}

.cp-selection__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.cp-selection__count {
  font-size: 11px;
  font-weight: 550;
  color: var(--cinnabar-ink);
  white-space: nowrap;
}

.cp-selection__none {
  font-size: 11px;
  color: var(--ink-4);
  white-space: nowrap;
}

.cp-selection__quote {
  margin: 7px 0 0;
  padding: 1px 0 1px 10px;
  border-left: 2px solid var(--cinnabar);
  font-family: var(--font-serif);
  font-size: 12.5px;
  line-height: 1.8;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 92px;
  overflow-y: auto;
}

.cp-selection__hint {
  margin-top: 6px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

/* Actions */
.cp-actions {
  padding: 14px 16px 4px;
}

.cp-actions__head {
  margin-bottom: 8px;
}

.cp-action-grid {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.cp-action {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 34px;
  padding: 0 10px;
  border-radius: 9px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-2);
  white-space: nowrap;
  transition: background-color 0.15s ease, border-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}

.cp-action svg {
  color: var(--ink-3);
  transition: color 0.15s ease;
}

.cp-action:hover:not(:disabled) {
  border-color: rgba(185, 74, 47, 0.32);
  background: #fffdfa;
  color: var(--ink);
}

.cp-action:hover:not(:disabled) svg {
  color: var(--cinnabar);
}

.cp-action.is-active {
  border-color: rgba(185, 74, 47, 0.36);
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  box-shadow: 0 1px 2px rgba(138, 50, 30, 0.08);
}

.cp-action.is-active svg {
  color: var(--cinnabar);
}

.cp-action:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.cp-action__req {
  display: inline-flex;
  align-items: center;
  height: 16px;
  padding: 0 4px;
  border-radius: 4px;
  background: var(--gold-soft);
  color: var(--gold-deep);
  font-size: 9.5px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.cp-action.is-active .cp-action__req {
  background: rgba(176, 138, 79, 0.2);
}

.cp-action-hint {
  margin-top: 8px;
  font-size: 11.5px;
  line-height: 1.62;
  color: var(--ink-3);
}

.cp-instruction {
  margin-top: 11px;
  gap: 5px;
}

.cp-instruction .label {
  font-size: 12px;
}

.cp-instruction__input {
  min-height: 62px;
  padding: 8px 11px;
  font-size: 12.5px;
  line-height: 1.65;
  border-radius: 9px;
  background: var(--surface-raised);
  resize: vertical;
}

.cp-instruction__input:focus {
  background: #fffefb;
}

.cp-validation {
  margin-top: 1px;
}

.cp-generate {
  width: 100%;
  height: 38px;
  margin-top: 10px;
  font-size: 13px;
}

/* ------------------------------ Footer ------------------------------ */

.cp-foot {
  flex: none;
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 9px 16px;
  border-top: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 11px;
  line-height: 1.5;
  color: var(--ink-4);
}

.cp-foot svg {
  flex: none;
  color: var(--ink-4);
}

@media (max-width: 400px) {
  .cp-selection {
    margin-left: 12px;
    margin-right: 12px;
  }

  .cp-actions {
    padding-left: 12px;
    padding-right: 12px;
  }
}
</style>
