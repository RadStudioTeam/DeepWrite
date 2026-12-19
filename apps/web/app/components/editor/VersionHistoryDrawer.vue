<script setup lang="ts">
/**
 * Version history drawer for a document. Lists snapshots, previews a version
 * as safe plain text, and restores it through `PATCH /documents/:id`
 * (which creates a fresh version server-side).
 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  AlertCircle,
  ChevronLeft,
  ChevronRight,
  Clock3,
  History,
  RefreshCw,
  RotateCcw,
  X,
} from 'lucide-vue-next'
import type { Document, DocumentVersion, DocumentVersionSummary, Id, ListResult } from '~/types/api'
import type { DocumentPatch } from '~/types/editor'
import { formatDateTime, formatWordCount } from '~/utils/format'
import { markdownToPlainPreview } from '~/utils/editor'
import { latexToPlainPreview } from '~/utils/latex'
import { toApiError } from '~/utils/http'
import EmptyState from '~/components/ui/EmptyState.vue'
import ErrorState from '~/components/ui/ErrorState.vue'

const VERSION_PAGE = 30

const props = withDefaults(
  defineProps<{
    open: boolean
    documentId: Id | null
    currentVersion: number
    hasUnsavedChanges?: boolean
  }>(),
  { hasUnsavedChanges: false },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'restored', doc: Document): void
}>()

const api = useApi()

/* ------------------------------ List state ------------------------------ */

const versions = ref<DocumentVersionSummary[]>([])
const total = ref(0)
const listLoading = ref(false)
const listLoaded = ref(false)
const listError = ref('')
const loadingMore = ref(false)
const loadMoreError = ref('')

let listSeq = 0

const hasMore = computed(() => versions.value.length < total.value)

async function loadVersions(append = false): Promise<void> {
  const id = props.documentId
  if (id == null) return
  if (append && (loadingMore.value || listLoading.value)) return
  const seq = ++listSeq
  if (append) {
    loadingMore.value = true
    loadMoreError.value = ''
  } else {
    listLoading.value = true
    listError.value = ''
    loadMoreError.value = ''
    loadingMore.value = false
    versions.value = []
    total.value = 0
    listLoaded.value = false
  }
  try {
    const data = await api.get<ListResult<DocumentVersionSummary>>(
      `/documents/${encodeURIComponent(String(id))}/versions`,
      { query: { limit: VERSION_PAGE, offset: append ? versions.value.length : 0 }, silent: true },
    )
    if (seq !== listSeq) return
    const received = Array.isArray(data?.items) ? data.items : []
    if (append) {
      const seen = new Set(versions.value.map((item) => item.version))
      versions.value = [...versions.value, ...received.filter((item) => !seen.has(item.version))]
    } else {
      versions.value = received
    }
    const nextTotal = Number(data?.total)
    total.value = Number.isFinite(nextTotal) ? nextTotal : versions.value.length
    listLoaded.value = true
  } catch (error) {
    if (seq !== listSeq) return
    const message = toApiError(error).message || '版本历史加载失败，请稍后重试。'
    if (append) loadMoreError.value = message
    else listError.value = message
  } finally {
    if (seq === listSeq) {
      listLoading.value = false
      loadingMore.value = false
    }
  }
}

/* ------------------------------ Detail state ------------------------------ */

const selectedVersion = ref<number | null>(null)
const selected = ref<DocumentVersion | null>(null)
const detailLoading = ref(false)
const detailError = ref('')

let detailSeq = 0

const previewText = computed(() => {
  const detail = selected.value
  if (!detail) return ''
  if (detail.content_tex && detail.content_tex.trim()) {
    return latexToPlainPreview(detail.content_tex).trim() || detail.content_tex.trim()
  }
  return markdownToPlainPreview(detail.content_md) || (detail.content_md || '').trim()
})

const isCurrentDetail = computed(
  () => selectedVersion.value !== null && selectedVersion.value === props.currentVersion,
)

async function openVersion(version: number): Promise<void> {
  const id = props.documentId
  if (id == null) return
  selectedVersion.value = version
  selected.value = null
  detailError.value = ''
  detailLoading.value = true
  const seq = ++detailSeq
  try {
    const data = await api.get<DocumentVersion>(
      `/documents/${encodeURIComponent(String(id))}/versions/${version}`,
      { silent: true },
    )
    if (seq !== detailSeq) return
    selected.value = data
  } catch (error) {
    if (seq !== detailSeq) return
    detailError.value = toApiError(error).message || '版本内容加载失败，请稍后重试。'
  } finally {
    if (seq === detailSeq) detailLoading.value = false
  }
}

function backToList(): void {
  detailSeq += 1
  selectedVersion.value = null
  selected.value = null
  detailError.value = ''
  detailLoading.value = false
}

/* ------------------------------ Restore flow ------------------------------ */

const confirmOpen = ref(false)
const restoring = ref(false)
const restoreError = ref('')

const confirmDescription = computed(() => {
  const detail = selected.value
  if (!detail) return ''
  const base = `确定将文档恢复到第 ${detail.version} 版吗？当前正文与标题将被该版本覆盖，并生成一个新的版本；已保存的历史版本仍会保留。`
  return props.hasUnsavedChanges
    ? `${base}当前还有未保存的修改，恢复后这些修改将丢失。`
    : base
})

function openConfirm(): void {
  if (!selected.value || restoring.value) return
  restoreError.value = ''
  confirmOpen.value = true
}

function onConfirmOpenChange(open: boolean): void {
  if (restoring.value) return
  confirmOpen.value = open
  if (!open) restoreError.value = ''
}

async function confirmRestore(): Promise<void> {
  const detail = selected.value
  const id = props.documentId
  if (!detail || id == null || restoring.value) return
  restoring.value = true
  restoreError.value = ''
  const body: DocumentPatch = {
    title: (detail.title || '').trim() || '未命名文档',
    content_tex: detail.content_tex || '',
    content_md: detail.content_md || '',
  }
  try {
    const updated = await api.patch<Document>(
      `/documents/${encodeURIComponent(String(id))}`,
      body,
      { silent: true },
    )
    confirmOpen.value = false
    emit('restored', updated)
    emit('update:open', false)
  } catch (error) {
    restoreError.value = toApiError(error).message || '恢复版本失败，请稍后重试。'
  } finally {
    restoring.value = false
  }
}

/* ------------------------------ Drawer chrome ------------------------------ */

const closeBtn = ref<HTMLButtonElement | null>(null)
let previouslyFocused: HTMLElement | null = null
let scrollLocked = false
let previousOverflow = ''

function lockScroll(): void {
  if (typeof document === 'undefined' || scrollLocked) return
  previousOverflow = document.body.style.overflow
  document.body.style.overflow = 'hidden'
  scrollLocked = true
}

function unlockScroll(): void {
  if (typeof document === 'undefined' || !scrollLocked) return
  document.body.style.overflow = previousOverflow
  scrollLocked = false
}

function close(): void {
  if (restoring.value) return
  emit('update:open', false)
}

function resetState(): void {
  listSeq += 1
  detailSeq += 1
  versions.value = []
  total.value = 0
  listError.value = ''
  loadMoreError.value = ''
  listLoading.value = false
  loadingMore.value = false
  listLoaded.value = false
  selectedVersion.value = null
  selected.value = null
  detailLoading.value = false
  detailError.value = ''
  confirmOpen.value = false
  restoreError.value = ''
}

function onKeydown(event: KeyboardEvent): void {
  if (!props.open) return
  if (event.key === 'Escape') {
    // A ConfirmDialog stops propagation in the capture phase before this runs.
    close()
  }
}

watch(
  () => props.open,
  async (open) => {
    if (open) {
      previouslyFocused = document.activeElement instanceof HTMLElement ? document.activeElement : null
      resetState()
      lockScroll()
      void loadVersions()
      await nextTick()
      closeBtn.value?.focus({ preventScroll: true })
    } else {
      unlockScroll()
      if (confirmOpen.value) {
        confirmOpen.value = false
        restoring.value = false
      }
      previouslyFocused?.focus?.({ preventScroll: true })
      previouslyFocused = null
    }
  },
)

watch(
  () => props.documentId,
  () => {
    if (!props.open) return
    resetState()
    void loadVersions()
  },
)

onMounted(() => {
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('keydown', onKeydown)
  unlockScroll()
})
</script>

<template>
  <Teleport to="body">
    <Transition name="vh">
      <div v-if="open" class="vh-root">
        <div class="vh-scrim" aria-hidden="true" @click="close" />
        <aside
          class="vh-panel"
          role="dialog"
          aria-modal="true"
          aria-labelledby="vh-title"
          tabindex="-1"
        >
          <header class="vh-head">
            <div class="vh-head__text">
              <p class="eyebrow">版本脉络</p>
              <h2 id="vh-title" class="vh-title">版本历史</h2>
              <p class="vh-sub">每次正文变化都会留下一个快照；恢复旧版本会生成一条新的版本记录。</p>
            </div>
            <button
              ref="closeBtn"
              type="button"
              class="vh-close"
              aria-label="关闭版本历史"
              title="关闭"
              @click="close"
            >
              <X :size="18" :stroke-width="1.9" aria-hidden="true" />
            </button>
          </header>

          <div class="vh-body">
            <!-- Detail view -->
            <div v-if="selectedVersion !== null" class="vh-detail">
              <div class="vh-detail__bar">
                <button type="button" class="btn btn-ghost btn-sm vh-back" @click="backToList">
                  <ChevronLeft :size="15" :stroke-width="1.9" aria-hidden="true" />
                  返回版本列表
                </button>
                <span v-if="isCurrentDetail" class="chip chip-sage">
                  <Clock3 :size="12" :stroke-width="1.8" aria-hidden="true" />
                  当前版本
                </span>
              </div>

              <div v-if="detailLoading" class="vh-state" role="status">
                <span class="spinner spinner-lg" aria-hidden="true" />
                <p>正在加载第 {{ selectedVersion }} 版的内容…</p>
              </div>

              <div v-else-if="detailError" class="vh-state">
                <ErrorState
                  compact
                  title="版本内容没有加载出来"
                  :message="detailError"
                  @retry="selectedVersion !== null && openVersion(selectedVersion)"
                />
              </div>

              <template v-else-if="selected">
                <div class="vh-snapshot">
                  <p class="eyebrow">第 {{ selected.version }} 版</p>
                  <h3 class="vh-snapshot__title">{{ selected.title || '未命名文档' }}</h3>
                  <p class="vh-snapshot__meta">
                    <span>{{ formatWordCount(selected.word_count) }}</span>
                    <span class="vh-dot" aria-hidden="true">·</span>
                    <span>{{ formatDateTime(selected.created_at) }}</span>
                    <template v-if="selected.label">
                      <span class="vh-dot" aria-hidden="true">·</span>
                      <span>{{ selected.label }}</span>
                    </template>
                  </p>
                  <p v-if="isCurrentDetail" class="vh-snapshot__current">
                    这是文档当前已保存的版本，无需恢复。
                  </p>
                  <div class="vh-preview" tabindex="0" aria-label="版本内容预览">
                    <pre v-if="previewText" class="vh-preview__text">{{ previewText }}</pre>
                    <p v-else class="vh-preview__empty">（该版本没有正文内容）</p>
                  </div>
                </div>

                <div class="vh-detail__actions">
                  <button
                    v-if="!isCurrentDetail"
                    type="button"
                    class="btn btn-primary vh-restore"
                    :disabled="restoring"
                    @click="openConfirm"
                  >
                    <RotateCcw :size="15" :stroke-width="1.9" aria-hidden="true" />
                    恢复此版本
                  </button>
                  <button type="button" class="btn btn-outline" @click="backToList">返回版本列表</button>
                </div>
                <p v-if="!isCurrentDetail" class="vh-detail__note">
                  恢复后，文档会以第 {{ selectedVersion }} 版的内容生成一个新版本；已保存的历史版本仍可在列表中找回。
                </p>
              </template>
            </div>

            <!-- List view -->
            <template v-else>
              <div v-if="listLoading" class="vh-list" aria-hidden="true">
                <div v-for="n in 4" :key="n" class="vh-skeleton">
                  <div class="skeleton skeleton-line vh-skeleton__badge" />
                  <div class="vh-skeleton__main">
                    <div class="skeleton vh-skeleton__title" />
                    <div class="skeleton skeleton-line vh-skeleton__meta" />
                  </div>
                </div>
                <p class="sr-only" role="status">正在加载版本历史…</p>
              </div>

              <div v-else-if="listError" class="vh-state">
                <ErrorState
                  compact
                  title="版本历史没有加载出来"
                  :message="listError"
                  :retrying="listLoading"
                  @retry="loadVersions()"
                />
              </div>

              <div v-else-if="listLoaded && versions.length === 0" class="vh-state">
                <EmptyState
                  compact
                  :icon="History"
                  title="还没有历史版本"
                  description="正文发生变化并保存后，这里会留下可供回看的快照。"
                />
              </div>

              <template v-else>
                <div class="vh-list-head">
                  <p class="vh-list-count">
                    共 {{ total }} 个版本
                    <span v-if="versions.length < total" class="vh-list-shown">已显示 {{ versions.length }} 个</span>
                  </p>
                </div>
                <ul class="vh-list" aria-label="历史版本列表">
                  <li v-for="item in versions" :key="item.version">
                    <button
                      type="button"
                      class="vh-item"
                      :class="{ 'is-current': item.version === currentVersion }"
                      @click="openVersion(item.version)"
                    >
                      <span
                        class="vh-item__badge"
                        :class="{ 'is-current': item.version === currentVersion, 'is-first': item.version === 1 }"
                      >
                        {{ item.version === currentVersion ? '当前版本' : `第 ${item.version} 版` }}
                      </span>
                      <span class="vh-item__main">
                        <span class="vh-item__title">{{ item.title || '未命名文档' }}</span>
                        <span class="vh-item__meta">
                          {{ formatWordCount(item.word_count) }}
                          <span class="vh-dot" aria-hidden="true">·</span>
                          {{ formatDateTime(item.created_at) }}
                          <template v-if="item.label">
                            <span class="vh-dot" aria-hidden="true">·</span>
                            {{ item.label }}
                          </template>
                        </span>
                      </span>
                      <ChevronRight class="vh-item__arrow" :size="16" :stroke-width="1.8" aria-hidden="true" />
                    </button>
                  </li>
                </ul>

                <div v-if="loadMoreError" class="alert alert-error vh-more__error" role="alert">
                  <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
                  <span class="grow">{{ loadMoreError }}</span>
                  <button type="button" class="btn btn-outline btn-sm" :disabled="loadingMore" @click="loadVersions(true)">
                    重试
                  </button>
                </div>
                <div v-else-if="hasMore" class="vh-more">
                  <button
                    type="button"
                    class="btn btn-outline btn-sm"
                    :disabled="loadingMore"
                    @click="loadVersions(true)"
                  >
                    <span v-if="loadingMore" class="spinner" aria-hidden="true" />
                    <RefreshCw v-else :size="14" :stroke-width="1.9" aria-hidden="true" />
                    {{ loadingMore ? '正在加载…' : '加载更多版本' }}
                  </button>
                </div>
              </template>
            </template>
          </div>
        </aside>
      </div>
    </Transition>

    <ConfirmDialog
      :open="confirmOpen"
      title="恢复历史版本"
      :description="confirmDescription"
      confirm-label="确认恢复"
      cancel-label="取消"
      tone="primary"
      :loading="restoring"
      @update:open="onConfirmOpenChange"
      @confirm="confirmRestore"
    >
      <div v-if="restoreError" class="alert alert-error vh-restore-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ restoreError }}</span>
      </div>
    </ConfirmDialog>
  </Teleport>
</template>

<style scoped>
.vh-root {
  position: fixed;
  inset: 0;
  z-index: 120;
}

.vh-scrim {
  position: absolute;
  inset: 0;
  background: rgba(23, 33, 28, 0.42);
  backdrop-filter: blur(2px);
}

.vh-panel {
  position: absolute;
  top: 0;
  right: 0;
  bottom: 0;
  display: flex;
  flex-direction: column;
  width: min(580px, 100vw);
  background: linear-gradient(180deg, #fdfbf7 0%, #faf7f1 100%);
  border-left: 1px solid rgba(34, 32, 27, 0.14);
  box-shadow: -24px 0 60px -34px rgba(23, 33, 28, 0.55);
  outline: none;
}

.vh-head {
  flex: none;
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  padding: 22px 22px 16px;
  border-bottom: 1px solid var(--line-soft);
  background:
    radial-gradient(90% 130% at 100% 0%, rgba(185, 74, 47, 0.06) 0%, rgba(185, 74, 47, 0) 62%),
    linear-gradient(180deg, #fcfaf5 0%, #fbf8f2 100%);
}

.vh-head__text {
  min-width: 0;
}

.vh-title {
  margin-top: 7px;
  font-family: var(--font-serif);
  font-size: 23px;
  font-weight: 650;
  letter-spacing: 0.04em;
  line-height: 1.3;
  color: var(--ink);
}

.vh-sub {
  margin-top: 6px;
  max-width: 420px;
  font-size: 12px;
  line-height: 1.65;
  color: var(--ink-3);
}

.vh-close {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  margin: -3px -4px 0 0;
  border-radius: 9px;
  color: var(--ink-3);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.vh-close:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.vh-body {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  padding: 18px 22px 28px;
}

/* ------------------------------ List ------------------------------ */

.vh-list-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}

.vh-list-count {
  font-size: 11.5px;
  letter-spacing: 0.04em;
  color: var(--ink-3);
}

.vh-list-shown {
  margin-left: 6px;
  color: var(--ink-4);
}

.vh-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.vh-item {
  display: flex;
  align-items: center;
  gap: 12px;
  width: 100%;
  padding: 12px 12px 12px 13px;
  border-radius: 12px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  text-align: left;
  transition: border-color 0.16s ease, box-shadow 0.16s ease, transform 0.16s ease, background-color 0.16s ease;
}

.vh-item:hover {
  border-color: rgba(185, 74, 47, 0.3);
  background: #fffdfa;
  box-shadow: 0 10px 22px -20px rgba(34, 32, 27, 0.45);
}

.vh-item.is-current {
  border-color: rgba(100, 118, 106, 0.34);
  background: linear-gradient(180deg, #fbfcf9 0%, #f7f9f5 100%);
}

.vh-item:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

.vh-item__badge {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 62px;
  height: 26px;
  padding: 0 8px;
  border-radius: 7px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--ink-2);
  white-space: nowrap;
}

.vh-item__badge.is-first {
  background: var(--gold-soft);
  border-color: rgba(176, 138, 79, 0.24);
  color: var(--gold-deep);
}

.vh-item__badge.is-current {
  background: var(--sage-soft);
  border-color: rgba(100, 118, 106, 0.24);
  color: #46584a;
}

.vh-item__main {
  flex: 1 1 auto;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.vh-item__title {
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 600;
  line-height: 1.45;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.vh-item__meta {
  font-size: 11.5px;
  color: var(--ink-3);
  line-height: 1.5;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.vh-dot {
  margin: 0 4px;
  color: var(--ink-5);
}

.vh-item__arrow {
  flex: none;
  color: var(--ink-4);
  transition: color 0.15s ease, transform 0.15s ease;
}

.vh-item:hover .vh-item__arrow {
  color: var(--cinnabar);
  transform: translateX(2px);
}

/* Skeleton */
.vh-skeleton {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px 13px;
  border-radius: 12px;
  border: 1px solid var(--line-soft);
  background: var(--surface-raised);
}

.vh-skeleton__badge {
  flex: none;
  width: 62px;
  height: 26px;
  border-radius: 7px;
}

.vh-skeleton__main {
  flex: 1 1 auto;
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.vh-skeleton__title {
  width: 52%;
  height: 13px;
  border-radius: 6px;
}

.vh-skeleton__meta {
  width: 68%;
  height: 10px;
}

/* States */
.vh-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding: 26px 16px;
  text-align: center;
  font-size: 12.5px;
  color: var(--ink-3);
}

.vh-state .spinner-lg {
  color: var(--cinnabar);
}

/* Load more */
.vh-more {
  display: flex;
  justify-content: center;
  margin-top: 14px;
}

.vh-more__error {
  margin-top: 12px;
  align-items: center;
}

/* ------------------------------ Detail ------------------------------ */

.vh-detail__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 12px;
}

.vh-back {
  margin-left: -8px;
  color: var(--ink-2);
}

.vh-snapshot {
  padding: 20px 22px 22px;
  border-radius: 14px;
  border: 1px solid var(--line);
  background: linear-gradient(180deg, #fffdf9 0%, #fbf8f2 100%);
  box-shadow: var(--shadow-card);
}

.vh-snapshot__title {
  margin-top: 8px;
  font-family: var(--font-serif);
  font-size: 21px;
  font-weight: 650;
  line-height: 1.4;
  letter-spacing: 0.02em;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.vh-snapshot__meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px;
  margin-top: 7px;
  font-size: 11.5px;
  color: var(--ink-3);
}

.vh-snapshot__current {
  margin-top: 10px;
  padding: 7px 10px;
  border-radius: 8px;
  background: var(--sage-soft);
  font-size: 11.5px;
  color: #46584a;
}

.vh-preview {
  margin-top: 16px;
  padding: 18px 4px 2px;
  border-top: 1px solid var(--line-soft);
  max-height: 46vh;
  overflow-y: auto;
  outline: none;
}

.vh-preview:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 4px;
  border-radius: 6px;
}

.vh-preview__text {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 14px;
  line-height: 1.92;
  letter-spacing: 0.012em;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.vh-preview__empty {
  font-family: var(--font-serif);
  font-size: 13.5px;
  color: var(--ink-4);
  font-style: italic;
}

.vh-detail__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 9px;
  margin-top: 16px;
}

.vh-restore {
  height: 38px;
}

.vh-detail__note {
  margin-top: 10px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

.vh-restore-error {
  margin-top: 14px;
}

/* ------------------------------ Transition ------------------------------ */

.vh-enter-active,
.vh-leave-active {
  transition: opacity 0.2s ease;
}

.vh-enter-active .vh-panel,
.vh-leave-active .vh-panel {
  transition: transform 0.26s cubic-bezier(0.22, 1, 0.36, 1);
}

.vh-enter-from,
.vh-leave-to {
  opacity: 0;
}

.vh-enter-from .vh-panel,
.vh-leave-to .vh-panel {
  transform: translateX(28px);
}

@media (max-width: 640px) {
  .vh-head {
    padding: 18px 16px 13px;
  }

  .vh-body {
    padding: 14px 16px 24px;
  }

  .vh-title {
    font-size: 21px;
  }

  .vh-snapshot {
    padding: 16px 15px 18px;
  }

  .vh-preview {
    max-height: none;
  }

  .vh-item {
    gap: 9px;
    padding: 10px 9px 10px 10px;
  }

  .vh-item__badge {
    min-width: 54px;
    font-size: 10.5px;
  }
}
</style>
