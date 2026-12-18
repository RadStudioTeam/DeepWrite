<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  AlignLeft,
  ArrowLeft,
  ArrowUpRight,
  Check,
  ChevronDown,
  Download,
  FileText,
  History,
  Plus,
  RotateCw,
  Sparkles,
} from 'lucide-vue-next'
import type { Document } from '~/types/api'
import type {
  DocumentEditorHandle,
  DocumentPatch,
  EditorSelectionDetail,
  EditorSnapshot,
  ExportFormat,
} from '~/types/editor'
import { apiUrl, toApiError } from '~/utils/http'
import { formatDateTime, formatRelative, formatWordCount } from '~/utils/format'
import { DEFAULT_DOC_TITLE, countWords, normalizeDocTitle, timeOfDay } from '~/utils/editor'
import DocumentEditor from '~/components/editor/DocumentEditor.vue'
import VersionHistoryDrawer from '~/components/editor/VersionHistoryDrawer.vue'
import CopilotPanel from '~/components/copilot/CopilotPanel.vue'
import ErrorState from '~/components/ui/ErrorState.vue'

const AUTOSAVE_DELAY = 1500
const COMPACT_BREAKPOINT = 1180

const api = useApi()
const auth = useAuth()
const toast = useToast()
const route = useRoute()
const router = useRouter()

/* ------------------------------ Route / identity ------------------------------ */

const docId = computed(() => {
  const raw = route.params.id
  const value = Array.isArray(raw) ? raw[0] : raw
  return value ? String(value) : ''
})

/* ------------------------------ Document state ------------------------------ */

const doc = ref<Document | null>(null)
const loading = ref(true)
const loadError = ref('')
const notFound = ref(false)

const title = ref('')
const wordCount = ref(0)
const lastSavedAt = ref<Date | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)

type SaveState = 'idle' | 'saving' | 'saved' | 'error' | 'conflict'
const saveState = ref<SaveState>('idle')
const saveError = ref('')

const dirtyTitle = ref(false)
const dirtyContent = ref(false)

const editorRef = ref<DocumentEditorHandle | null>(null)
const editorSelection = ref('')

const titleIsEmpty = computed(() => title.value.trim().length === 0)
const hasUnsaved = computed(() => dirtyTitle.value || dirtyContent.value)
const saveBanner = computed(() => saveState.value === 'error' || saveState.value === 'conflict')

useHead({
  title: computed(() => (doc.value ? title.value.trim() || DEFAULT_DOC_TITLE : '文档')),
})

/* ------------------------------ Load / reload ------------------------------ */

let loadSeq = 0
let spaceSwitching = false

function applyLoadedDocument(data: Document): void {
  doc.value = data
  title.value = data.title || ''
  wordCount.value = Number.isFinite(Number(data.word_count)) ? Number(data.word_count) : 0
  dirtyTitle.value = false
  dirtyContent.value = false
  titleRev = 0
  contentRev = 0
  saveState.value = 'saved'
  saveError.value = ''
  lastSavedAt.value = data.updated_at ? new Date(data.updated_at) : new Date()
  editorSelection.value = ''
  unloadFlushStarted = false
  clearSaveTimer()
  clearWordTimer()
  loading.value = false
  notFound.value = false
  loadError.value = ''
}

async function waitForEditor(): Promise<DocumentEditorHandle | null> {
  await nextTick()
  if (editorRef.value) return editorRef.value
  await nextTick()
  return editorRef.value
}

async function loadDocument(): Promise<void> {
  const id = docId.value
  if (!id) {
    loading.value = false
    notFound.value = true
    return
  }
  const seq = ++loadSeq
  loading.value = true
  loadError.value = ''
  notFound.value = false
  try {
    const data = await api.get<Document>(`/documents/${encodeURIComponent(id)}`, { silent: true })
    if (seq !== loadSeq) return
    applyLoadedDocument(data)
    const editor = await waitForEditor()
    editor?.setContent({ contentJson: data.content_json, contentMd: data.content_md })
  } catch (error) {
    if (seq !== loadSeq) return
    const apiError = toApiError(error)
    if (apiError.status === 404 || apiError.code === 'not_found') {
      doc.value = null
      notFound.value = true
      loadError.value = ''
    } else {
      doc.value = null
      loadError.value = apiError.message || '文档加载失败，请稍后重试。'
    }
  } finally {
    if (seq === loadSeq) loading.value = false
  }
}

function resetForNewDocument(): void {
  loadSeq += 1
  clearSaveTimer()
  clearWordTimer()
  doc.value = null
  title.value = ''
  wordCount.value = 0
  dirtyTitle.value = false
  dirtyContent.value = false
  titleRev = 0
  contentRev = 0
  saveState.value = 'idle'
  saveError.value = ''
  lastSavedAt.value = null
  editorSelection.value = ''
  saveQueued = false
  unloadFlushStarted = false
  loading.value = true
  notFound.value = false
  loadError.value = ''
  historyOpen.value = false
  exportOpen.value = false
  copilotOpen.value = false
  reloadConfirmOpen.value = false
  editorRef.value = null
}

/* ------------------------------ Autosave ------------------------------ */

const AUTOSAVE_TOPIC = 'deepwrite-editor-autosave'

let saveTimer: ReturnType<typeof setTimeout> | null = null
let wordTimer: ReturnType<typeof setTimeout> | null = null
let saving = false
let saveQueued = false
let titleRev = 0
let contentRev = 0
let unloadFlushStarted = false
let savePromise: Promise<boolean> | null = null

function clearSaveTimer(): void {
  if (saveTimer) {
    clearTimeout(saveTimer)
    saveTimer = null
  }
}

function clearWordTimer(): void {
  if (wordTimer) {
    clearTimeout(wordTimer)
    wordTimer = null
  }
}

function scheduleSave(delay = AUTOSAVE_DELAY): void {
  if (!doc.value) return
  clearSaveTimer()
  saveTimer = setTimeout(() => {
    saveTimer = null
    void saveNow()
  }, delay)
}

function scheduleWordCount(): void {
  clearWordTimer()
  wordTimer = setTimeout(() => {
    wordTimer = null
    const snapshot = editorRef.value?.getSnapshot()
    if (snapshot) wordCount.value = countWords(snapshot.plainText)
  }, 480)
}

function onEditorChange(): void {
  if (!doc.value) return
  dirtyContent.value = true
  contentRev += 1
  unloadFlushStarted = false
  scheduleSave()
  scheduleWordCount()
}

function onTitleInput(): void {
  if (!doc.value) return
  dirtyTitle.value = true
  titleRev += 1
  unloadFlushStarted = false
  scheduleSave()
}

function blurTitle(): void {
  titleInput.value?.blur()
}

function onTitleBlur(): void {
  if (!doc.value) return
  if (title.value.trim() === '') {
    title.value = DEFAULT_DOC_TITLE
    if (doc.value.title !== DEFAULT_DOC_TITLE || dirtyTitle.value) {
      dirtyTitle.value = true
      titleRev += 1
      unloadFlushStarted = false
      scheduleSave(400)
    }
  }
}

function onSelectionChange(detail: EditorSelectionDetail): void {
  editorSelection.value = detail.selectedText
}

function onCopilotAccepted(): void {
  if (!doc.value) return
  dirtyContent.value = true
  contentRev += 1
  unloadFlushStarted = false
  scheduleSave(600)
  scheduleWordCount()
}

async function performSave(): Promise<boolean> {
  const editor = editorRef.value
  if (!doc.value) return false
  try {
    const targetId = String(doc.value.id)
    const revTitle = titleRev
    const revContent = contentRev
    const payload: DocumentPatch = {}
    if (dirtyTitle.value) payload.title = normalizeDocTitle(title.value)
    let snapshot: EditorSnapshot | null = null
    if (dirtyContent.value) {
      if (!editor) return false
      snapshot = editor.getSnapshot()
      payload.content_md = snapshot.markdown
      payload.content_json = snapshot.json
    }
    if (Object.keys(payload).length === 0) return true

    saveState.value = 'saving'
    saveError.value = ''
    try {
      const updated = await api.patch<Document>(
        `/documents/${encodeURIComponent(targetId)}`,
        payload,
        { silent: true },
      )
      if (!doc.value || String(doc.value.id) !== targetId) return false
      if (titleRev === revTitle) {
        dirtyTitle.value = false
        if (typeof updated.title === 'string' && updated.title !== title.value) {
          // Adopt the server-normalized title only when the user is not mid-edit.
          if (document.activeElement !== titleInput.value) title.value = updated.title
        }
      }
      if (contentRev === revContent) dirtyContent.value = false
      doc.value = { ...doc.value, ...updated }
      if (snapshot) wordCount.value = countWords(snapshot.plainText)
      lastSavedAt.value = new Date()
      saveState.value = 'saved'
      saveError.value = ''
      unloadFlushStarted = false
      return true
    } catch (error) {
      if (!doc.value || String(doc.value.id) !== targetId) return false
      const apiError = toApiError(error)
      if (apiError.status === 409 || apiError.code === 'conflict') {
        saveState.value = 'conflict'
        saveError.value = '文档已在其他窗口更新，当前修改尚未保存。可以重试保存，或重新加载文档（会丢弃本地未保存的修改）。'
      } else {
        saveState.value = 'error'
        saveError.value = apiError.message || '保存失败，请检查网络连接后重试。'
      }
      return false
    }
  } finally {
    saving = false
    savePromise = null
    if (saveQueued) {
      saveQueued = false
      if (hasUnsaved.value) scheduleSave(300)
    } else if (hasUnsaved.value && saveState.value === 'saved') {
      scheduleSave(600)
    }
  }
}

function saveNow(): Promise<boolean> {
  if (!doc.value) return Promise.resolve(false)
  if (dirtyContent.value && !editorRef.value) return Promise.resolve(false)
  if (saving) {
    saveQueued = true
    return savePromise ?? Promise.resolve(false)
  }
  clearSaveTimer()
  saving = true
  savePromise = performSave()
  return savePromise
}

/** Save until nothing is dirty (or a real failure occurs). Used before leaving/exporting. */
async function flushSaveFully(): Promise<boolean> {
  clearSaveTimer()
  for (let attempt = 0; attempt < 4; attempt += 1) {
    if (!hasUnsaved.value) return true
    const ok = await saveNow()
    if (!hasUnsaved.value) return true
    if (!ok && !saving) return false
  }
  return !hasUnsaved.value
}

function retrySave(): void {
  if (!doc.value || saving) return
  void saveNow()
}

/* ------------------------------ Unload / keepalive flush ------------------------------ */

function buildSavePayload(): DocumentPatch | null {
  if (!doc.value || !hasUnsaved.value) return null
  const payload: DocumentPatch = {}
  if (dirtyTitle.value) payload.title = normalizeDocTitle(title.value)
  if (dirtyContent.value) {
    const snapshot = editorRef.value?.getSnapshot()
    if (!snapshot) return null
    payload.content_md = snapshot.markdown
    payload.content_json = snapshot.json
  }
  return Object.keys(payload).length > 0 ? payload : null
}

/** Best-effort PATCH that survives pagehide — cookies still travel with fetch keepalive. */
function flushKeepalive(): void {
  if (unloadFlushStarted || !doc.value || spaceSwitching) return
  const payload = buildSavePayload()
  if (!payload) return
  unloadFlushStarted = true
  try {
    void fetch(apiUrl(`/documents/${encodeURIComponent(String(doc.value.id))}`), {
      method: 'PATCH',
      credentials: 'include',
      keepalive: true,
      headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
      body: JSON.stringify(payload),
    }).catch(() => {
      unloadFlushStarted = false
    })
  } catch {
    unloadFlushStarted = false
  }
}

function onPageHide(): void {
  flushKeepalive()
}

/* ------------------------------ Export ------------------------------ */

const exportOpen = ref(false)
const exporting = ref<ExportFormat | null>(null)
const exportBtn = ref<HTMLButtonElement | null>(null)
const exportMenu = ref<HTMLElement | null>(null)

function toggleExport(): void {
  if (exporting.value) return
  exportOpen.value = !exportOpen.value
  if (exportOpen.value) {
    void nextTick(() => {
      exportMenu.value?.querySelector<HTMLButtonElement>('button')?.focus()
    })
  }
}

function closeExportMenu(returnFocus = false): void {
  if (!exportOpen.value) return
  exportOpen.value = false
  if (returnFocus) exportBtn.value?.focus()
}

function onDocumentClick(event: MouseEvent): void {
  if (!exportOpen.value) return
  const target = event.target as Node | null
  if (!target) return
  if (exportMenu.value?.contains(target) || exportBtn.value?.contains(target)) return
  exportOpen.value = false
}

function safeFilename(raw: string): string {
  const cleaned = (raw || '')
    .replace(/[\\/:*?"<>|\u0000-\u001f]/g, '_')
    .replace(/\s+/g, ' ')
    .trim()
    .slice(0, 80)
  return cleaned || DEFAULT_DOC_TITLE
}

async function downloadExport(format: ExportFormat): Promise<void> {
  if (exporting.value || !doc.value) return
  closeExportMenu()
  exporting.value = format
  const targetId = String(doc.value.id)
  try {
    if (hasUnsaved.value) {
      const ok = await flushSaveFully()
      if (!ok) toast.warning('导出的是上次保存的内容', '当前修改尚未保存成功，请稍后重试保存。')
    }
    const url = apiUrl(`/documents/${encodeURIComponent(targetId)}/export`, { format })
    let response = await fetch(url, { method: 'GET', credentials: 'include' })
    if (response.status === 401) {
      try {
        await auth.refresh()
      } catch {
        /* fall through to the error message below */
      }
      response = await fetch(url, { method: 'GET', credentials: 'include' })
    }
    if (!response.ok) {
      let message = response.status === 401 || response.status === 403 ? '登录状态已过期或没有导出权限，请刷新页面后重试。' : '导出失败，请稍后重试。'
      try {
        const body: unknown = await response.json()
        const record = body && typeof body === 'object' ? (body as { error?: { message?: string } }) : null
        if (record?.error?.message) message = record.error.message
      } catch {
        /* non-JSON error body */
      }
      throw new Error(message)
    }
    const text = await response.text()
    const mime = format === 'md' ? 'text/markdown;charset=utf-8' : 'text/plain;charset=utf-8'
    const blob = new Blob([text], { type: mime })
    const filename = `${safeFilename(title.value || doc.value?.title || '')}.${format}`
    const objectUrl = URL.createObjectURL(blob)
    const link = document.createElement('a')
    link.href = objectUrl
    link.download = filename
    link.rel = 'noopener'
    link.style.display = 'none'
    document.body.appendChild(link)
    link.click()
    link.remove()
    window.setTimeout(() => URL.revokeObjectURL(objectUrl), 2000)
    toast.success('已开始导出', format === 'md' ? `Markdown 文件：${filename}` : `纯文本文件：${filename}`)
  } catch (error) {
    toast.error('导出失败', error instanceof Error ? error.message : '请稍后重试。')
  } finally {
    exporting.value = null
  }
}

/* ------------------------------ Version history ------------------------------ */

const historyOpen = ref(false)

async function openHistory(): Promise<void> {
  if (!doc.value || historyOpen.value) return
  if (hasUnsaved.value) {
    const ok = await flushSaveFully()
    if (!ok) toast.warning('当前修改尚未保存', '版本历史显示的是已保存的内容；未保存的修改仍保留在编辑器中。')
  }
  if (!doc.value) return
  historyOpen.value = true
}

async function applyRestoredDocument(updated: Document): Promise<void> {
  clearSaveTimer()
  clearWordTimer()
  titleRev += 1
  contentRev += 1
  dirtyTitle.value = false
  dirtyContent.value = false
  saveQueued = false
  unloadFlushStarted = false
  doc.value = { ...(doc.value ?? updated), ...updated }
  title.value = updated.title || ''
  if (Number.isFinite(Number(updated.word_count))) wordCount.value = Number(updated.word_count)
  saveState.value = 'saved'
  saveError.value = ''
  lastSavedAt.value = new Date()
  editorSelection.value = ''
  const editor = await waitForEditor()
  editor?.setContent({ contentJson: updated.content_json, contentMd: updated.content_md })
}

function onHistoryRestored(updated: Document): void {
  void applyRestoredDocument(updated)
  toast.success('已恢复历史版本', `文档已恢复并保存为第 ${updated.version} 版。`)
}

/* ------------------------------ Conflict reload ------------------------------ */

const reloadConfirmOpen = ref(false)
const reloadingDocument = ref(false)

function openReloadConfirm(): void {
  if (reloadingDocument.value) return
  reloadConfirmOpen.value = true
}

function onReloadOpenChange(open: boolean): void {
  if (reloadingDocument.value) return
  reloadConfirmOpen.value = open
}

async function confirmReload(): Promise<void> {
  if (reloadingDocument.value || !doc.value) return
  reloadingDocument.value = true
  clearSaveTimer()
  clearWordTimer()
  titleRev += 1
  contentRev += 1
  dirtyTitle.value = false
  dirtyContent.value = false
  saveQueued = false
  unloadFlushStarted = false
  try {
    await loadDocument()
    if (doc.value) toast.success('已重新加载文档', '已载入服务器上的最新内容。')
  } finally {
    reloadingDocument.value = false
    reloadConfirmOpen.value = false
  }
}

/* ------------------------------ Copilot rail / compact layout ------------------------------ */

const compact = ref(typeof window !== 'undefined' ? window.innerWidth < COMPACT_BREAKPOINT : false)
const copilotOpen = ref(false)

function syncCompact(): void {
  if (typeof window === 'undefined') return
  const next = window.innerWidth < COMPACT_BREAKPOINT
  compact.value = next
  if (!next) copilotOpen.value = false
}

function openCopilot(): void {
  if (!compact.value) return
  copilotOpen.value = true
}

function closeCopilot(): void {
  copilotOpen.value = false
}

function onWindowKeydown(event: KeyboardEvent): void {
  if (event.key !== 'Escape') return
  if (exportOpen.value) {
    closeExportMenu(true)
    return
  }
  if (copilotOpen.value) {
    copilotOpen.value = false
  }
}

/* ------------------------------ Navigation guards + space changes ------------------------------ */

onBeforeRouteLeave(async () => {
  if (spaceSwitching) {
    clearSaveTimer()
    return true
  }
  const ok = await flushSaveFully()
  if (ok || !hasUnsaved.value) return true
  if (typeof window === 'undefined') return true
  return window.confirm('当前修改尚未保存成功，仍要离开吗？离开后未保存的内容将丢失。')
})

onBeforeRouteUpdate(async (to, from) => {
  if (spaceSwitching) {
    clearSaveTimer()
    return true
  }
  if (String(to.params.id ?? '') === String(from.params.id ?? '')) return true
  const ok = await flushSaveFully()
  if (ok || !hasUnsaved.value) return true
  if (typeof window === 'undefined') return true
  return window.confirm('当前修改尚未保存成功，仍要切换文档吗？未保存的内容将丢失。')
})

watch(
  () => route.params.id,
  (next, previous) => {
    if (String(next ?? '') === String(previous ?? '')) return
    if (spaceSwitching) return
    resetForNewDocument()
    void loadDocument()
  },
)

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null || previous == null) return
    if (String(spaceId) === String(previous)) return
    spaceSwitching = true
    clearSaveTimer()
    clearWordTimer()
    toast.info('已切换空间', '这篇文档属于原空间，请从文档列表重新打开。')
    void router.replace('/app/docs')
  },
)

/* ------------------------------ Lifecycle ------------------------------ */

onMounted(() => {
  syncCompact()
  window.addEventListener('resize', syncCompact)
  window.addEventListener('pagehide', onPageHide)
  window.addEventListener('beforeunload', onPageHide)
  window.addEventListener('keydown', onWindowKeydown)
  document.addEventListener('click', onDocumentClick)
  void loadDocument()
})

onBeforeUnmount(() => {
  window.removeEventListener('resize', syncCompact)
  window.removeEventListener('pagehide', onPageHide)
  window.removeEventListener('beforeunload', onPageHide)
  window.removeEventListener('keydown', onWindowKeydown)
  document.removeEventListener('click', onDocumentClick)
  clearSaveTimer()
  clearWordTimer()
  loadSeq += 1
  if (hasUnsaved.value) flushKeepalive()
})
</script>

<template>
  <div class="page ed-page">
    <!-- Loading skeleton -->
    <div v-if="loading" class="ed-loading">
      <div class="ed-loading__top">
        <div class="skeleton skeleton-line ed-loading__back" />
        <div class="ed-loading__pills">
          <div class="skeleton skeleton-line ed-loading__pill" />
          <div class="skeleton skeleton-line ed-loading__pill" />
          <div class="skeleton skeleton-line ed-loading__pill" />
        </div>
      </div>
      <div class="ed-loading__layout">
        <div class="ed-loading__main">
          <div class="skeleton ed-loading__title" />
          <div class="skeleton skeleton-line ed-loading__meta" />
          <div class="card ed-loading__sheet">
            <div class="skeleton skeleton-line ed-loading__toolbar" />
            <div class="ed-loading__lines">
              <div class="skeleton skeleton-line ed-loading__line" />
              <div class="skeleton skeleton-line ed-loading__line" />
              <div class="skeleton skeleton-line ed-loading__line ed-loading__line--short" />
              <div class="skeleton skeleton-line ed-loading__line" />
              <div class="skeleton skeleton-line ed-loading__line ed-loading__line--mid" />
              <div class="skeleton skeleton-line ed-loading__line ed-loading__line--short" />
            </div>
          </div>
        </div>
        <div class="skeleton ed-loading__rail" />
      </div>
      <p class="sr-only" role="status">正在加载文档…</p>
    </div>

    <!-- 404 -->
    <div v-else-if="notFound" class="card ed-missing">
      <span class="ed-missing__seal" aria-hidden="true">
        <FileText :size="24" :stroke-width="1.5" />
      </span>
      <p class="eyebrow no-rule">找不到这篇文档</p>
      <h1 class="ed-missing__title">文档不存在，或已被删除</h1>
      <p class="ed-missing__text">
        这篇文稿可能已被删除，或者不属于当前工作空间。你可以返回文档列表重新打开，或新建一张稿纸继续写作。
      </p>
      <div class="ed-missing__actions">
        <NuxtLink to="/app/docs" class="btn btn-primary">
          <ArrowLeft :size="16" :stroke-width="1.9" aria-hidden="true" />
          返回文档列表
        </NuxtLink>
        <NuxtLink :to="{ path: '/app/docs', query: { new: '1' } }" class="btn btn-outline">
          <Plus :size="16" :stroke-width="2" aria-hidden="true" />
          新建文档
        </NuxtLink>
      </div>
    </div>

    <!-- Generic load error -->
    <div v-else-if="loadError" class="ed-statewrap">
      <div class="card ed-statecard">
        <ErrorState
          title="文档没有加载出来"
          :message="loadError"
          :retrying="loading"
          @retry="loadDocument()"
        />
        <div class="ed-statecard__foot">
          <NuxtLink to="/app/docs" class="btn btn-outline btn-sm">
            <ArrowLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
            返回文档列表
          </NuxtLink>
        </div>
      </div>
    </div>

    <!-- Editor -->
    <template v-else-if="doc">
      <div class="ed-layout">
        <section class="ed-main" aria-label="文档编辑区">
          <!-- The header lives inside the editor column so the copilot rail can
               start at the top of the page and stay within the viewport. -->
          <header class="ed-top">
        <div class="ed-top__left">
          <NuxtLink to="/app/docs" class="ed-back">
            <ArrowLeft :size="16" :stroke-width="1.9" aria-hidden="true" />
            返回文档列表
          </NuxtLink>
        </div>
        <div class="ed-top__right">
          <div class="ed-status" :class="`is-${saveState}`" aria-live="polite">
            <template v-if="saveState === 'saving'">
              <span class="spinner" aria-hidden="true" />
              <span>保存中…</span>
            </template>
            <template v-else-if="saveState === 'error'">
              <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
              <span>保存失败</span>
              <span class="ed-status__dot" aria-hidden="true">·</span>
              <button type="button" class="ed-status__action" @click="retrySave">重试</button>
            </template>
            <template v-else-if="saveState === 'conflict'">
              <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
              <span>保存冲突</span>
              <span class="ed-status__dot" aria-hidden="true">·</span>
              <button type="button" class="ed-status__action" @click="openReloadConfirm">重新加载</button>
            </template>
            <template v-else>
              <Check :size="14" :stroke-width="2" aria-hidden="true" />
              <span>已保存{{ lastSavedAt ? ` · ${timeOfDay(lastSavedAt)}` : '' }}</span>
            </template>
          </div>

          <button
            v-if="compact"
            type="button"
            class="btn btn-soft btn-sm ed-copilot-btn"
            aria-controls="copilot-panel"
            :aria-expanded="copilotOpen"
            aria-haspopup="dialog"
            @click="openCopilot"
          >
            <Sparkles :size="14" :stroke-width="1.9" aria-hidden="true" />
            写作助手
          </button>

          <button type="button" class="btn btn-ghost btn-sm ed-history-btn" @click="openHistory">
            <History :size="15" :stroke-width="1.8" aria-hidden="true" />
            版本历史
          </button>

          <div class="ed-export">
            <button
              ref="exportBtn"
              type="button"
              class="btn btn-outline btn-sm"
              aria-haspopup="menu"
              :aria-expanded="exportOpen"
              :disabled="exporting !== null"
              @click="toggleExport"
            >
              <span v-if="exporting" class="spinner" aria-hidden="true" />
              <Download v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
              导出
              <ChevronDown class="ed-export__chev" :size="13" :stroke-width="1.9" aria-hidden="true" />
            </button>
            <Transition name="ed-menu">
              <div v-if="exportOpen" ref="exportMenu" class="ed-menu" role="menu" aria-label="选择导出格式">
                <button
                  type="button"
                  class="ed-menu__item"
                  role="menuitem"
                  aria-label="导出 Markdown"
                  @click="downloadExport('md')"
                >
                  <span class="ed-menu__icon" aria-hidden="true"><FileText :size="16" :stroke-width="1.7" /></span>
                  <span class="ed-menu__text">
                    <span class="ed-menu__title">Markdown</span>
                    <span class="ed-menu__sub">.md · 保留标题、列表与强调</span>
                  </span>
                </button>
                <button
                  type="button"
                  class="ed-menu__item"
                  role="menuitem"
                  aria-label="导出纯文本"
                  @click="downloadExport('txt')"
                >
                  <span class="ed-menu__icon" aria-hidden="true"><AlignLeft :size="16" :stroke-width="1.7" /></span>
                  <span class="ed-menu__text">
                    <span class="ed-menu__title">纯文本</span>
                    <span class="ed-menu__sub">.txt · 去除 Markdown 标记</span>
                  </span>
                </button>
              </div>
            </Transition>
          </div>
        </div>
          </header>

          <div class="ed-titlebar">
            <input
              ref="titleInput"
              v-model="title"
              class="ed-title"
              type="text"
              name="doc-title"
              maxlength="160"
              autocomplete="off"
              aria-label="文档标题"
              placeholder="未命名文档"
              @input="onTitleInput"
              @keydown.enter.prevent="blurTitle"
              @blur="onTitleBlur"
            />
            <div class="ed-titlemeta">
              <span class="ed-titlemeta__item">
                <FileText :size="13" :stroke-width="1.7" aria-hidden="true" />
                {{ formatWordCount(wordCount) }}
              </span>
              <span class="ed-dot" aria-hidden="true">·</span>
              <span class="ed-titlemeta__item">第 {{ doc.version }} 版</span>
              <span class="ed-dot" aria-hidden="true">·</span>
              <span class="ed-titlemeta__item" :title="doc.updated_at ? formatDateTime(doc.updated_at) : undefined">
                最近更新 {{ formatRelative(doc.updated_at) }}
              </span>
              <NuxtLink to="/app/research" class="ed-titlemeta__link">
                研究助手
                <ArrowUpRight :size="13" :stroke-width="1.9" aria-hidden="true" />
              </NuxtLink>
            </div>
            <p v-if="titleIsEmpty" class="field-hint ed-titlehint">标题为空，保存后将使用「未命名文档」。</p>
          </div>

          <div
            v-if="saveBanner"
            class="alert ed-savebanner"
            :class="saveState === 'conflict' ? 'alert-warn' : 'alert-error'"
            role="alert"
          >
            <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
            <div class="ed-savebanner__body">
              <p class="ed-savebanner__title">
                {{ saveState === 'conflict' ? '文档已在其他窗口更新' : '保存失败，修改尚未写入服务器' }}
              </p>
              <p class="ed-savebanner__text">{{ saveError }}</p>
            </div>
            <div class="ed-savebanner__actions">
              <button type="button" class="btn btn-outline btn-sm" :disabled="saveState === 'saving'" @click="retrySave">
                <RotateCw :size="14" :stroke-width="1.9" aria-hidden="true" />
                重试保存
              </button>
              <button
                v-if="saveState === 'conflict'"
                type="button"
                class="btn btn-ghost btn-sm"
                @click="openReloadConfirm"
              >
                重新加载文档
              </button>
            </div>
          </div>

          <div class="paper-sheet">
            <DocumentEditor
              v-if="doc"
              ref="editorRef"
              placeholder="从第一句话开始，写下你的想法……"
              aria-label="文档正文"
              @change="onEditorChange"
              @selection-change="onSelectionChange"
            />
          </div>
          <p class="ed-footnote">
            <Check :size="12" :stroke-width="2" aria-hidden="true" />
            正文修改会自动保存并保留版本；关闭页面前请确认状态为「已保存」。
          </p>
        </section>

        <Transition name="ed-scrim">
          <div
            v-if="compact && copilotOpen"
            class="copilot-scrim"
            aria-hidden="true"
            @click="closeCopilot"
          />
        </Transition>
        <aside
          id="copilot-panel"
          class="copilot-rail"
          :class="{ 'is-open': copilotOpen }"
          aria-label="写作助手"
        >
          <CopilotPanel
            :editor="editorRef"
            :selection-text="editorSelection"
            :document-id="doc.id"
            :closable="compact"
            @accepted="onCopilotAccepted"
            @close="closeCopilot"
          />
        </aside>
      </div>

      <VersionHistoryDrawer
        v-model:open="historyOpen"
        :document-id="doc.id"
        :current-version="doc.version"
        :has-unsaved-changes="hasUnsaved"
        @restored="onHistoryRestored"
      />
    </template>

    <ConfirmDialog
      :open="reloadConfirmOpen"
      title="重新加载文档"
      description="重新加载将丢弃当前尚未保存的修改，并载入服务器上的最新内容。确定继续吗？"
      confirm-label="重新加载"
      cancel-label="取消"
      tone="danger"
      :loading="reloadingDocument"
      @update:open="onReloadOpenChange"
      @confirm="confirmReload"
    />
  </div>
</template>

<style scoped>
.ed-page {
  max-width: 1420px;
  padding: 18px 28px 60px;
}

/* ------------------------------ Loading skeleton ------------------------------ */

.ed-loading__top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 18px;
}

.ed-loading__back {
  width: 100px;
  height: 14px;
}

.ed-loading__pills {
  display: flex;
  gap: 8px;
}

.ed-loading__pill {
  width: 78px;
  height: 26px;
  border-radius: 8px;
}

.ed-loading__layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 360px;
  gap: 22px;
  align-items: start;
}

.ed-loading__title {
  width: 48%;
  height: 32px;
  border-radius: 9px;
  margin-bottom: 12px;
}

.ed-loading__meta {
  width: 30%;
  height: 11px;
  margin-bottom: 18px;
}

.ed-loading__sheet {
  padding: 0 0 40px;
  overflow: hidden;
  background: var(--surface-raised);
  box-shadow: none;
}

.ed-loading__toolbar {
  height: 40px;
  margin: 10px 12px 26px;
  border-radius: 9px;
}

.ed-loading__lines {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 0 46px;
}

.ed-loading__line {
  height: 14px;
  width: 100%;
}

.ed-loading__line--short {
  width: 56%;
}

.ed-loading__line--mid {
  width: 78%;
}

.ed-loading__rail {
  height: 560px;
  border-radius: 16px;
  opacity: 0.7;
}

/* ------------------------------ 404 / error ------------------------------ */

.ed-missing {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  max-width: 580px;
  margin: 46px auto 0;
  padding: 42px 34px 38px;
  text-align: center;
  background: linear-gradient(180deg, #fcfaf5 0%, #f8f4ec 100%);
}

.ed-missing__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 54px;
  height: 54px;
  margin-bottom: 8px;
  border-radius: 15px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.24);
}

.ed-missing__title {
  margin-top: 6px;
  font-family: var(--font-serif);
  font-size: clamp(22px, 2.6vw, 27px);
  font-weight: 650;
  letter-spacing: 0.03em;
  color: var(--ink);
}

.ed-missing__text {
  max-width: 400px;
  margin-top: 8px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
}

.ed-missing__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 9px;
  margin-top: 18px;
}

.ed-statewrap {
  max-width: 660px;
  margin: 40px auto 0;
}

.ed-statecard {
  padding: 8px 8px 0;
  background: linear-gradient(180deg, #fcfaf5 0%, #f8f4ec 100%);
}

.ed-statecard__foot {
  display: flex;
  justify-content: center;
  padding: 4px 0 20px;
}

/* ------------------------------ Top bar ------------------------------ */

.ed-top {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 8px 16px;
  margin-bottom: 12px;
}

.ed-back {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  padding: 0 10px 0 7px;
  margin-left: -7px;
  border-radius: 9px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-2);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.ed-back:hover {
  background: rgba(34, 32, 27, 0.055);
  color: var(--ink);
}

.ed-top__right {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  margin-left: auto;
}

.ed-status {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 32px;
  padding: 0 9px;
  border-radius: 8px;
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-3);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.ed-status .spinner {
  width: 13px;
  height: 13px;
  border-width: 1.8px;
  color: var(--cinnabar);
}

.ed-status.is-saving {
  color: var(--ink-2);
}

.ed-status.is-saved svg {
  color: var(--ok);
}

.ed-status.is-error {
  color: #8a3021;
  background: var(--danger-soft);
}

.ed-status.is-conflict {
  color: #714b15;
  background: var(--warn-soft);
}

.ed-status__dot {
  opacity: 0.45;
}

.ed-status__action {
  font-weight: 650;
  color: inherit;
  text-decoration: underline;
  text-underline-offset: 2px;
  border-radius: 3px;
}

.ed-status__action:hover {
  opacity: 0.78;
}

.ed-copilot-btn {
  height: 32px;
}

.ed-history-btn {
  height: 32px;
}

/* Export menu */
.ed-export {
  position: relative;
}

.ed-export__chev {
  margin-left: -2px;
  opacity: 0.7;
}

.ed-menu {
  position: absolute;
  top: calc(100% + 7px);
  right: 0;
  z-index: 45;
  width: 262px;
  padding: 6px;
  border-radius: 13px;
  border: 1px solid rgba(34, 32, 27, 0.14);
  background: var(--surface-raised);
  box-shadow: 0 2px 4px rgba(34, 32, 27, 0.06), 0 24px 48px -20px rgba(34, 32, 27, 0.38);
}

.ed-menu__item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  width: 100%;
  padding: 9px 10px;
  border-radius: 9px;
  text-align: left;
  transition: background-color 0.14s ease;
}

.ed-menu__item:hover,
.ed-menu__item:focus-visible {
  background: var(--surface-sunk);
}

.ed-menu__item:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -2px;
}

.ed-menu__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
  color: var(--ink-2);
}

.ed-menu__text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.ed-menu__title {
  font-family: var(--font-serif);
  font-size: 13.5px;
  font-weight: 600;
  color: var(--ink);
  line-height: 1.45;
}

.ed-menu__sub {
  font-size: 11px;
  line-height: 1.5;
  color: var(--ink-3);
}

.ed-menu-enter-active,
.ed-menu-leave-active {
  transition: opacity 0.14s ease, transform 0.14s ease;
}

.ed-menu-enter-from,
.ed-menu-leave-to {
  opacity: 0;
  transform: translateY(-4px);
}

/* ------------------------------ Title bar ------------------------------ */

.ed-titlebar {
  margin-bottom: 12px;
}

.ed-title {
  display: block;
  width: 100%;
  padding: 4px 8px;
  margin-left: -8px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  font-family: var(--font-serif);
  font-size: clamp(26px, 3vw, 34px);
  font-weight: 650;
  line-height: 1.35;
  letter-spacing: 0.03em;
  color: var(--ink);
  transition: background-color 0.16s ease, box-shadow 0.16s ease;
}

.ed-title::placeholder {
  color: var(--ink-5);
  font-weight: 550;
}

.ed-title:hover {
  background: rgba(34, 32, 27, 0.028);
}

.ed-title:focus {
  outline: none;
  background: rgba(255, 253, 249, 0.8);
  box-shadow: 0 0 0 1px var(--line), 0 0 0 3px rgba(185, 74, 47, 0.08);
}

.ed-titlemeta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 3px 7px;
  margin-top: 5px;
  padding-left: 1px;
  font-size: 12px;
  color: var(--ink-3);
}

.ed-titlemeta__item {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.ed-titlemeta__item svg {
  color: var(--ink-4);
}

.ed-dot {
  color: var(--ink-5);
}

.ed-titlemeta__link {
  display: inline-flex;
  align-items: center;
  gap: 1px;
  margin-left: 4px;
  font-size: 12px;
  font-weight: 550;
  color: var(--ink-3);
  border-radius: 4px;
  transition: color 0.15s ease;
}

.ed-titlemeta__link:hover {
  color: var(--cinnabar);
}

.ed-titlehint {
  margin-top: 5px;
  padding-left: 1px;
}

/* ------------------------------ Save banner ------------------------------ */

.ed-savebanner {
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.ed-savebanner__body {
  flex: 1 1 200px;
  min-width: 0;
}

.ed-savebanner__title {
  font-size: 12.5px;
  font-weight: 600;
  line-height: 1.5;
}

.ed-savebanner__text {
  margin-top: 1px;
  font-size: 11.5px;
  line-height: 1.6;
  opacity: 0.9;
}

.ed-savebanner__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

.ed-savebanner__actions .btn {
  height: 30px;
  padding: 0 9px;
  font-size: 11.5px;
}

/* ------------------------------ Layout ------------------------------ */

.ed-layout {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 360px;
  gap: 22px;
  align-items: start;
}

.ed-main {
  min-width: 0;
}

.paper-sheet {
  position: relative;
  background: linear-gradient(180deg, #fffdf9 0%, #fefcf8 100%);
  border: 1px solid var(--line);
  border-radius: 16px;
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.03), 0 28px 64px -44px rgba(34, 32, 27, 0.4);
  transition: border-color 0.2s ease, box-shadow 0.2s ease;
}

.paper-sheet:focus-within {
  border-color: rgba(185, 74, 47, 0.24);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.035), 0 32px 72px -44px rgba(34, 32, 27, 0.44), 0 0 0 3px rgba(185, 74, 47, 0.05);
}

.ed-footnote {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 12px;
  padding-left: 2px;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-4);
}

.ed-footnote svg {
  flex: none;
  color: var(--ok);
  opacity: 0.75;
}

/* ------------------------------ Copilot rail ------------------------------ */

.copilot-rail {
  position: sticky;
  top: calc(var(--topbar-h) + 14px);
  height: calc(100vh - var(--topbar-h) - 32px);
  min-height: 520px;
}

.copilot-rail :deep(.copilot-panel) {
  height: 100%;
}

.copilot-scrim {
  display: none;
}

/* ------------------------------ Responsive ------------------------------ */

@media (max-width: 1280px) {
  .ed-page {
    padding: 16px 22px 56px;
  }
}

@media (max-width: 1180px) {
  .ed-loading__layout,
  .ed-layout {
    grid-template-columns: minmax(0, 1fr);
  }

  .ed-loading__rail {
    display: none;
  }

  .copilot-rail {
    position: fixed;
    top: var(--topbar-h);
    right: 0;
    bottom: 0;
    z-index: 75;
    width: min(400px, 100vw);
    height: auto;
    min-height: 0;
    transform: translateX(103%);
    visibility: hidden;
    transition: transform 0.28s cubic-bezier(0.22, 1, 0.36, 1), visibility 0.28s;
  }

  .copilot-rail.is-open {
    transform: translateX(0);
    visibility: visible;
  }

  .copilot-rail :deep(.copilot-panel) {
    height: 100%;
    border-radius: 0;
    border: 0;
    border-left: 1px solid rgba(34, 32, 27, 0.14);
    box-shadow: none;
  }

  .copilot-scrim {
    display: block;
    position: fixed;
    top: var(--topbar-h);
    right: 0;
    bottom: 0;
    left: 0;
    z-index: 70;
    background: rgba(15, 22, 18, 0.44);
    backdrop-filter: blur(2px);
    -webkit-backdrop-filter: blur(2px);
  }
}

.ed-scrim-enter-active,
.ed-scrim-leave-active {
  transition: opacity 0.2s ease;
}

.ed-scrim-enter-from,
.ed-scrim-leave-to {
  opacity: 0;
}

@media (max-width: 1024px) {
  .ed-page {
    padding: 14px 18px 52px;
  }
}

@media (max-width: 768px) {
  .ed-page {
    padding: 12px 14px 48px;
  }

  .copilot-rail,
  .copilot-scrim {
    top: 58px;
  }

  .ed-top {
    margin-bottom: 8px;
  }

  .ed-top__right {
    width: 100%;
    margin-left: 0;
    gap: 6px;
  }

  .ed-status {
    height: 30px;
    padding: 0 6px;
    font-size: 11.5px;
  }

  .ed-history-btn,
  .ed-copilot-btn {
    height: 30px;
    padding: 0 8px;
    font-size: 12px;
  }

  .ed-title {
    font-size: 24px;
    padding: 3px 6px;
    margin-left: -6px;
  }

  .ed-titlemeta {
    font-size: 11.5px;
    gap: 2px 6px;
  }

  .ed-savebanner {
    padding: 9px 10px;
  }

  .ed-savebanner__actions {
    width: 100%;
  }

  .ed-loading__lines {
    padding: 0 20px;
  }

  .ed-missing {
    margin-top: 20px;
    padding: 30px 20px 28px;
  }

  .ed-statewrap {
    margin-top: 20px;
  }

  .ed-footnote {
    align-items: flex-start;
    font-size: 11px;
  }
}
</style>
