<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import {
  Download,
  Globe,
  Library,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  Upload,
} from 'lucide-vue-next'
import type { CitationStyle, Reference, ReferenceImportResult } from '~/types/reference'
import { REFERENCE_TYPES } from '~/types/reference'
import {
  CITATION_STYLES,
  authorPlain,
  formatReferenceEntry,
  referenceSummary,
} from '~/utils/references'
import { apiUrl, toApiError } from '~/utils/http'
import ReferenceFormModal from '~/components/references/ReferenceFormModal.vue'
import ReferenceImportModal from '~/components/references/ReferenceImportModal.vue'
import ReferenceFetchModal from '~/components/references/ReferenceFetchModal.vue'
import ErrorState from '~/components/ui/ErrorState.vue'

useHead({ title: '文献库' })

const PAGE_SIZE = 50

const api = useApi()
const auth = useAuth()
const toast = useToast()

const items = ref<Reference[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref('')
const query = ref('')
const previewStyle = ref<CitationStyle>('gb7714')
const loadingMore = ref(false)
const reloading = ref(false)
const formOpen = ref(false)
const editing = ref<Reference | null>(null)
const importOpen = ref(false)
const fetchOpen = ref(false)
const confirmDeleteId = ref('')
const deletingId = ref('')
const exporting = ref<'bibtex' | 'csljson' | ''>('')

let loadSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null

const hasMore = computed(() => items.value.length < total.value)

async function loadReferences(reset = true, silent = false): Promise<void> {
  const seq = ++loadSeq
  const offset = reset ? 0 : items.value.length
  if (reset) {
    if (silent) reloading.value = true
    else {
      loading.value = true
      error.value = ''
    }
  } else {
    loadingMore.value = true
  }
  try {
    const data = await api.get<{ items: Reference[]; total: number }>('/references', {
      query: { q: query.value.trim() || undefined, limit: PAGE_SIZE, offset },
      silent: true,
    })
    if (seq !== loadSeq) return
    const list = Array.isArray(data?.items) ? data.items : []
    items.value = reset ? list : [...items.value, ...list]
    total.value = Number.isFinite(Number(data?.total)) ? Number(data.total) : items.value.length
    error.value = ''
  } catch (err) {
    if (seq !== loadSeq) return
    if (reset && !silent) {
      error.value = toApiError(err).message || '文献库加载失败，请稍后重试。'
      items.value = []
      total.value = 0
    } else {
      toast.error('加载失败', toApiError(err).message || '请稍后重试。')
    }
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      loadingMore.value = false
      reloading.value = false
    }
  }
}

watch(query, () => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    void loadReferences(true, true)
  }, 320)
})

function typeLabel(type: string): string {
  return REFERENCE_TYPES.find((item) => item.value === type)?.label ?? '其他'
}

function typeBadge(type: string): string {
  return REFERENCE_TYPES.find((item) => item.value === type)?.badge ?? 'Z'
}

function metaLine(ref: Reference): string {
  const first = ref.authors?.[0] ? authorPlain(ref.authors[0]) : ''
  const authors =
    ref.authors.length > 1 ? `${first} 等 ${ref.authors.length} 人` : first
  return [authors, ref.year, ref.container_title || ref.publisher || ref.institution]
    .filter(Boolean)
    .join(' · ')
}

function openCreate(): void {
  editing.value = null
  formOpen.value = true
}

function openEdit(ref: Reference): void {
  editing.value = ref
  formOpen.value = true
}

function onSaved(): void {
  void loadReferences(true, true)
}

function onImported(_result: ReferenceImportResult): void {
  void loadReferences(true, true)
}

async function removeReference(ref: Reference): Promise<void> {
  if (deletingId.value) return
  deletingId.value = ref.id
  try {
    await api.delete(`/references/${encodeURIComponent(ref.id)}`, { silent: true })
    confirmDeleteId.value = ''
    toast.success('文献已删除', `引用键：${ref.key}`)
    await loadReferences(true, true)
  } catch (err) {
    toast.error('删除失败', toApiError(err).message || '请稍后重试。')
  } finally {
    deletingId.value = ''
  }
}

function triggerDownload(blob: Blob, filename: string): void {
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
}

async function exportReferences(format: 'bibtex' | 'csljson'): Promise<void> {
  if (exporting.value) return
  exporting.value = format
  try {
    const url = apiUrl('/references/export', { format })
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
      let message = '导出失败，请稍后重试。'
      try {
        const body = (await response.json()) as { error?: { message?: string } }
        if (body?.error?.message) message = body.error.message
      } catch {
        /* non-JSON error body */
      }
      throw new Error(message)
    }
    const blob = await response.blob()
    const filename = format === 'bibtex' ? 'references.bib' : 'references.json'
    triggerDownload(blob, filename)
    toast.success('已开始导出', filename)
  } catch (err) {
    toast.error('导出失败', err instanceof Error ? err.message : '请稍后重试。')
  } finally {
    exporting.value = ''
  }
}

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null || String(spaceId) === String(previous ?? '')) return
    formOpen.value = false
    importOpen.value = false
    fetchOpen.value = false
    confirmDeleteId.value = ''
    void loadReferences(true, true)
  },
)

onMounted(() => {
  void loadReferences()
})

onBeforeUnmount(() => {
  loadSeq += 1
  if (searchTimer) clearTimeout(searchTimer)
})
</script>

<template>
  <div class="page ref-page">
    <header class="ref-header">
      <div class="ref-header__text">
        <p class="eyebrow">Reference Library</p>
        <h1 class="ref-header__title serif">文献库</h1>
        <p class="ref-header__desc">
          集中管理论文、专著与报告：支持通过 DOI 或关键词从 Crossref / Semantic Scholar 在线抓取元数据，也支持 BibTeX / CSL-JSON 导入。正文中用 <code>\cite{键名}</code> 引用，实时预览、PDF/HTML 与 LaTeX 导出会按所选样式自动生成参考文献表。
        </p>
      </div>
      <div class="ref-header__actions">
        <button type="button" class="btn btn-primary" @click="fetchOpen = true">
          <Globe :size="15" :stroke-width="1.9" aria-hidden="true" />
          抓取文献
        </button>
        <button type="button" class="btn btn-outline" @click="importOpen = true">
          <Upload :size="15" :stroke-width="1.9" aria-hidden="true" />
          导入
        </button>
        <button type="button" class="btn btn-outline" @click="openCreate">
          <Plus :size="16" :stroke-width="2" aria-hidden="true" />
          新建文献
        </button>
      </div>
    </header>

    <div class="ref-toolbar">
      <div class="ref-search">
        <Search class="ref-search__icon" :size="15" :stroke-width="1.8" aria-hidden="true" />
        <input
          v-model="query"
          class="input ref-search__input"
          type="search"
          placeholder="搜索引用键、题名、作者、年份或期刊"
          aria-label="搜索文献"
        />
      </div>
      <div class="ref-toolbar__right">
        <div class="ref-style" role="group" aria-label="条目预览样式">
          <span class="ref-style__label">预览</span>
          <button
            v-for="option in CITATION_STYLES"
            :key="option.value"
            type="button"
            class="ref-style__btn"
            :class="{ 'is-active': previewStyle === option.value }"
            :aria-pressed="previewStyle === option.value"
            :title="option.description"
            @click="previewStyle = option.value"
          >
            {{ option.label }}
          </button>
        </div>
        <button
          type="button"
          class="btn btn-ghost btn-sm"
          :disabled="exporting !== ''"
          title="导出 BibTeX（.bib）"
          @click="exportReferences('bibtex')"
        >
          <Download :size="14" :stroke-width="1.8" aria-hidden="true" />
          .bib
        </button>
        <button
          type="button"
          class="btn btn-ghost btn-sm"
          :disabled="exporting !== ''"
          title="导出 CSL-JSON（.json）"
          @click="exportReferences('csljson')"
        >
          <Download :size="14" :stroke-width="1.8" aria-hidden="true" />
          .json
        </button>
        <button
          type="button"
          class="btn btn-ghost btn-sm"
          :disabled="reloading"
          aria-label="刷新文献列表"
          title="刷新文献列表"
          @click="loadReferences(true, true)"
        >
          <RefreshCw :size="13" :stroke-width="1.9" :class="{ 'is-spinning': reloading }" aria-hidden="true" />
        </button>
      </div>
    </div>

    <!-- Loading -->
    <div v-if="loading" class="ref-list" aria-busy="true" aria-label="正在加载文献">
      <div v-for="n in 4" :key="n" class="card ref-skeleton">
        <div class="skeleton ref-skeleton__badge" />
        <div class="ref-skeleton__main">
          <div class="skeleton skeleton-line" style="width: 18%" />
          <div class="skeleton skeleton-title" style="width: 62%" />
          <div class="skeleton skeleton-line" style="width: 78%" />
        </div>
      </div>
      <p class="sr-only" role="status">正在加载文献…</p>
    </div>

    <!-- Error -->
    <div v-else-if="error" class="card ref-error">
      <ErrorState
        title="文献库暂时没有加载出来"
        :message="error"
        :retrying="loading"
        retry-label="重新加载"
        @retry="loadReferences()"
      />
    </div>

    <!-- Empty -->
    <section v-else-if="items.length === 0" class="card ref-empty">
      <span class="ref-empty__seal" aria-hidden="true"><Library :size="24" :stroke-width="1.6" /></span>
      <template v-if="query.trim()">
        <p class="eyebrow no-rule">No Match</p>
        <h2 class="ref-empty__title serif">没有找到匹配的文献</h2>
        <p class="ref-empty__text">试试更换关键词，或清空搜索查看全部文献。</p>
        <button type="button" class="btn btn-outline" @click="query = ''">清空搜索</button>
      </template>
      <template v-else>
        <p class="eyebrow no-rule">Your First Reference</p>
        <h2 class="ref-empty__title serif">建立你的文献库</h2>
        <p class="ref-empty__text">
          输入 DOI 或关键词从 Crossref / Semantic Scholar 在线抓取文献元数据，也可以手动添加或导入已有的 BibTeX / CSL-JSON。之后在文档中输入 <code>\cite{</code> 即可从文献库补全引用，并自动生成 GB/T 7714、APA 或 IEEE 格式的参考文献表。
        </p>
        <div class="ref-empty__actions">
          <button type="button" class="btn btn-primary" @click="fetchOpen = true">
            <Globe :size="15" :stroke-width="1.9" aria-hidden="true" />
            抓取文献
          </button>
          <button type="button" class="btn btn-outline" @click="importOpen = true">
            <Upload :size="15" :stroke-width="1.9" aria-hidden="true" />
            导入 BibTeX / CSL-JSON
          </button>
          <button type="button" class="btn btn-outline" @click="openCreate">
            <Plus :size="15" :stroke-width="2" aria-hidden="true" />
            新建文献
          </button>
        </div>
      </template>
    </section>

    <!-- List -->
    <template v-else>
      <p class="ref-count">
        共 <strong class="tabular">{{ total }}</strong> 条文献
        <template v-if="query.trim()">· 搜索「{{ query.trim() }}」</template>
      </p>
      <ul class="ref-list">
        <li v-for="ref in items" :key="ref.id" class="card ref-item">
          <span class="ref-badge" :title="typeLabel(ref.type)" aria-hidden="true">{{ typeBadge(ref.type) }}</span>
          <div class="ref-item__main">
            <div class="ref-item__head">
              <code class="ref-item__key">{{ ref.key }}</code>
              <span class="ref-item__type">{{ typeLabel(ref.type) }}</span>
            </div>
            <h2 class="ref-item__title">{{ ref.title }}</h2>
            <p v-if="metaLine(ref)" class="ref-item__meta">{{ metaLine(ref) }}</p>
            <p class="ref-item__formatted" :title="referenceSummary(ref)">
              {{ formatReferenceEntry(ref, previewStyle) }}
            </p>
          </div>
          <div class="ref-item__actions">
            <template v-if="confirmDeleteId === ref.id">
              <button
                type="button"
                class="btn btn-danger-soft btn-sm"
                :disabled="deletingId === ref.id"
                @click="removeReference(ref)"
              >
                {{ deletingId === ref.id ? '删除中…' : '确认删除' }}
              </button>
              <button
                type="button"
                class="btn btn-ghost btn-sm"
                :disabled="deletingId === ref.id"
                @click="confirmDeleteId = ''"
              >
                取消
              </button>
            </template>
            <template v-else>
              <button
                type="button"
                class="ref-icon-btn"
                :aria-label="`编辑文献 ${ref.key}`"
                title="编辑"
                @click="openEdit(ref)"
              >
                <Pencil :size="15" :stroke-width="1.8" aria-hidden="true" />
              </button>
              <button
                type="button"
                class="ref-icon-btn ref-icon-btn--danger"
                :aria-label="`删除文献 ${ref.key}`"
                title="删除"
                @click="confirmDeleteId = ref.id"
              >
                <Trash2 :size="15" :stroke-width="1.8" aria-hidden="true" />
              </button>
            </template>
          </div>
        </li>
      </ul>
      <div v-if="hasMore" class="ref-more">
        <button type="button" class="btn btn-outline" :disabled="loadingMore" @click="loadReferences(false)">
          <span v-if="loadingMore" class="spinner" aria-hidden="true" />
          {{ loadingMore ? '加载中…' : `加载更多（已显示 ${items.length} / ${total}）` }}
        </button>
      </div>
    </template>

    <ReferenceFormModal
      v-model:open="formOpen"
      :mode="editing ? 'edit' : 'create'"
      :reference="editing"
      @saved="onSaved"
    />
    <ReferenceImportModal v-model:open="importOpen" @imported="onImported" />
    <ReferenceFetchModal v-model:open="fetchOpen" @imported="onImported" />
  </div>
</template>

<style scoped>
.ref-page {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.ref-header {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 20px;
  flex-wrap: wrap;
}

.ref-header__text {
  min-width: 0;
  max-width: 720px;
}

.ref-header__title {
  margin: 4px 0 6px;
  font-size: clamp(26px, 3vw, 34px);
  font-weight: 650;
  letter-spacing: 0.03em;
  color: var(--ink);
}

.ref-header__desc {
  margin: 0;
  font-size: 13.5px;
  line-height: 1.8;
  color: var(--ink-3);
}

.ref-header__desc code {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--cinnabar-ink);
}

.ref-header__actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.ref-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.ref-search {
  position: relative;
  flex: 1 1 280px;
  max-width: 460px;
}

.ref-search__icon {
  position: absolute;
  left: 11px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--ink-4);
  pointer-events: none;
}

.ref-search__input {
  width: 100%;
  padding-left: 34px;
}

.ref-toolbar__right {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

.ref-style {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 3px;
  border-radius: 9px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
}

.ref-style__label {
  padding: 0 5px;
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-4);
}

.ref-style__btn {
  height: 24px;
  padding: 0 7px;
  border-radius: 6px;
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-3);
  white-space: nowrap;
  transition: background-color 0.14s ease, color 0.14s ease;
}

.ref-style__btn:hover {
  color: var(--ink);
}

.ref-style__btn.is-active {
  background: var(--surface-raised);
  color: var(--cinnabar-ink);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.12);
}

.ref-style__btn:focus-visible,
.ref-icon-btn:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

.ref-count {
  margin: -4px 0 -6px;
  font-size: 12px;
  color: var(--ink-3);
}

.ref-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.ref-skeleton {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 16px 18px;
}

.ref-skeleton__badge {
  width: 34px;
  height: 34px;
  border-radius: 9px;
  flex: none;
}

.ref-skeleton__main {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.ref-error {
  padding: 18px;
}

.ref-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 46px 24px 50px;
}

.ref-empty__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 52px;
  height: 52px;
  margin-bottom: 12px;
  border-radius: 14px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  color: var(--cinnabar-ink);
}

.ref-empty__title {
  margin: 6px 0 8px;
  font-size: 22px;
  font-weight: 650;
  color: var(--ink);
}

.ref-empty__text {
  max-width: 560px;
  margin: 0;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
}

.ref-empty__text code {
  font-family: var(--font-mono);
  font-size: 12px;
  color: var(--cinnabar-ink);
}

.ref-empty__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 18px;
}

.ref-item {
  display: flex;
  align-items: flex-start;
  gap: 14px;
  padding: 15px 16px;
  transition: border-color 0.14s ease, box-shadow 0.14s ease;
}

.ref-item:hover {
  border-color: var(--line-strong);
  box-shadow: 0 3px 12px -8px rgba(34, 32, 27, 0.25);
}

.ref-badge {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 700;
  color: var(--cinnabar-ink);
}

.ref-item__main {
  flex: 1;
  min-width: 0;
}

.ref-item__head {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  margin-bottom: 3px;
}

.ref-item__key {
  font-family: var(--font-mono);
  font-size: 12px;
  font-weight: 650;
  color: var(--cinnabar-ink);
  overflow-wrap: anywhere;
}

.ref-item__type {
  padding: 1px 7px;
  border-radius: 999px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-3);
}

.ref-item__title {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 16px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.ref-item__meta {
  margin: 3px 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-3);
  overflow-wrap: anywhere;
}

.ref-item__formatted {
  margin: 6px 0 0;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-4);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  overflow-wrap: anywhere;
}

.ref-item__actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 4px;
}

.btn-danger-soft {
  border: 1px solid rgba(178, 63, 43, 0.24);
  background: var(--danger-soft);
  color: var(--danger);
}

.btn-danger-soft:hover:not(:disabled) {
  border-color: rgba(178, 63, 43, 0.45);
}

.ref-icon-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: 8px;
  color: var(--ink-3);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.ref-icon-btn:hover {
  background: var(--surface-sunk);
  color: var(--ink);
}

.ref-icon-btn--danger:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

.ref-more {
  display: flex;
  justify-content: center;
  padding: 4px 0 8px;
}

@media (max-width: 720px) {
  .ref-item {
    flex-wrap: wrap;
  }

  .ref-item__actions {
    width: 100%;
    justify-content: flex-end;
  }
}
</style>
