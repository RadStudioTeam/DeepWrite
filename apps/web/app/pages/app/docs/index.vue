<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  FilePlus2,
  FileText,
  LayoutGrid,
  List,
  Plus,
  RotateCw,
  Search,
  Trash2,
  X,
} from 'lucide-vue-next'
import type { Document, DocumentSummary, ListResult } from '~/types/api'
import { toApiError } from '~/utils/http'
import { formatRelative, formatWordCount } from '~/utils/format'
import { DEFAULT_DOC_TITLE, validateDocTitle } from '~/utils/editor'
import ErrorState from '~/components/ui/ErrorState.vue'

useHead({ title: '文档' })

const PAGE_SIZE = 20
const VIEW_STORAGE_KEY = 'deepwrite:docs-view'

const api = useApi()
const auth = useAuth()
const toast = useToast()
const route = useRoute()
const router = useRouter()

/* ------------------------------ List state ------------------------------ */

const items = ref<DocumentSummary[]>([])
const total = ref(0)
const loading = ref(true)
const loadingMore = ref(false)
const loadError = ref('')
const loadMoreError = ref('')
const search = ref('')
const debouncedSearch = ref('')
const view = ref<'grid' | 'list'>('grid')

let loadSeq = 0
let searchTimer: ReturnType<typeof setTimeout> | null = null
let titleSelectArmed = false

const searchTerm = computed(() => debouncedSearch.value.trim())
const hasMore = computed(() => items.value.length < total.value)
const pendingSearch = computed(() => search.value.trim() !== searchTerm.value)
const searching = computed(() => pendingSearch.value || loading.value)
const countLabel = computed(() => (searchTerm.value ? `找到 ${total.value} 篇` : `共 ${total.value} 篇`))
const showEmpty = computed(() => !loading.value && !loadError.value && items.value.length === 0)
const showList = computed(() => !loading.value && !loadError.value && items.value.length > 0)

/* ------------------------------ Loading ------------------------------ */

async function load(options: { append?: boolean } = {}): Promise<void> {
  const append = options.append === true
  if (append && (loadingMore.value || loading.value)) return
  const seq = ++loadSeq
  if (append) {
    loadingMore.value = true
    loadMoreError.value = ''
  } else {
    loading.value = true
    loadError.value = ''
    loadMoreError.value = ''
    loadingMore.value = false
    items.value = []
    total.value = 0
  }
  try {
    const q = debouncedSearch.value.trim()
    const offset = append ? items.value.length : 0
    const data = await api.get<ListResult<DocumentSummary>>('/documents', {
      query: { q: q || undefined, limit: PAGE_SIZE, offset },
      silent: true,
    })
    if (seq !== loadSeq) return
    const received = Array.isArray(data?.items) ? data.items : []
    if (append) {
      const seen = new Set(items.value.map((item) => String(item.id)))
      items.value = [...items.value, ...received.filter((item) => !seen.has(String(item.id)))]
    } else {
      items.value = received
    }
    const nextTotal = Number(data?.total)
    total.value = Number.isFinite(nextTotal) ? nextTotal : items.value.length
  } catch (error) {
    if (seq !== loadSeq) return
    const message = toApiError(error).message || '文档列表加载失败，请稍后重试。'
    if (append) {
      loadMoreError.value = message
    } else {
      loadError.value = message
      items.value = []
      total.value = 0
    }
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      loadingMore.value = false
    }
  }
}

function reload(): void {
  void load()
}

function loadMore(): void {
  if (hasMore.value) void load({ append: true })
}

function applySearchNow(): void {
  if (searchTimer) {
    clearTimeout(searchTimer)
    searchTimer = null
  }
  const next = search.value.trim()
  if (next === debouncedSearch.value && items.value.length > 0) return
  debouncedSearch.value = next
  void load()
}

function clearSearch(): void {
  if (!search.value) return
  search.value = ''
  applySearchNow()
}

watch(search, (value) => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = setTimeout(() => {
    searchTimer = null
    const next = value.trim()
    if (next === debouncedSearch.value) return
    debouncedSearch.value = next
    void load()
  }, 250)
})

/* ------------------------------ View toggle ------------------------------ */

function setView(next: 'grid' | 'list'): void {
  view.value = next
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(VIEW_STORAGE_KEY, next)
  } catch {
    /* preference is best-effort */
  }
}

function restoreView(): void {
  try {
    const saved = window.localStorage.getItem(VIEW_STORAGE_KEY)
    if (saved === 'grid' || saved === 'list') view.value = saved
  } catch {
    /* ignore */
  }
}

/* ------------------------------ Create modal ------------------------------ */

const createOpen = ref(false)
const createTitle = ref(DEFAULT_DOC_TITLE)
const createFieldError = ref('')
const createError = ref('')
const creating = ref(false)
const createInput = ref<HTMLInputElement | null>(null)

function openCreate(): void {
  if (creating.value) return
  createTitle.value = DEFAULT_DOC_TITLE
  createFieldError.value = ''
  createError.value = ''
  titleSelectArmed = true
  createOpen.value = true
}

function closeCreate(): void {
  if (creating.value) return
  createOpen.value = false
  createFieldError.value = ''
  createError.value = ''
}

function onModalOpenChange(open: boolean): void {
  if (!open) closeCreate()
}

function onTitleFocus(event: FocusEvent): void {
  if (!titleSelectArmed) return
  titleSelectArmed = false
  const input = event.target as HTMLInputElement | null
  input?.select()
}

function onTitleInput(): void {
  if (createFieldError.value) createFieldError.value = ''
  if (createError.value) createError.value = ''
}

async function submitCreate(): Promise<void> {
  if (creating.value) return
  const title = createTitle.value.replace(/\s+/g, ' ').trim()
  const validation = validateDocTitle(title)
  if (validation) {
    createFieldError.value = validation
    createInput.value?.focus()
    return
  }
  creating.value = true
  createFieldError.value = ''
  createError.value = ''
  try {
    const doc = await api.post<Document>('/documents', { title }, { silent: true })
    createOpen.value = false
    toast.success('已创建文档', `《${doc.title}》已经准备好，开始写作吧。`)
    await router.push(`/app/docs/${encodeURIComponent(String(doc.id))}`)
  } catch (error) {
    const apiError = toApiError(error)
    if (apiError.code === 'validation_error' || apiError.status === 400) {
      createFieldError.value = apiError.message || '标题不符合要求，请检查后重试。'
    } else {
      createError.value = apiError.message || '创建文档失败，请稍后重试。'
    }
  } finally {
    creating.value = false
  }
}

/* ------------------------------ Delete flow ------------------------------ */

const deleteTarget = ref<DocumentSummary | null>(null)
const deleting = ref(false)
const deleteError = ref('')

const deleteDescription = computed(() => {
  const target = deleteTarget.value
  if (!target) return ''
  return `确定删除《${target.title}》吗？文档正文与全部历史版本将被一并删除，且无法恢复。`
})

function askDelete(doc: DocumentSummary): void {
  deleteError.value = ''
  deleting.value = false
  deleteTarget.value = doc
}

function closeDelete(): void {
  if (deleting.value) return
  deleteTarget.value = null
  deleteError.value = ''
}

function onDeleteOpenChange(open: boolean): void {
  if (!open) closeDelete()
}

async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value
  if (!target || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.delete(`/documents/${encodeURIComponent(String(target.id))}`, { silent: true })
    items.value = items.value.filter((item) => String(item.id) !== String(target.id))
    total.value = Math.max(0, total.value - 1)
    deleteTarget.value = null
    toast.success('已删除文档', `《${target.title}》及其历史版本已删除。`)
    // Removing the last loaded card while more exist: pull the next slice so
    // the list never shows a false empty state.
    if (items.value.length === 0 && total.value > 0 && !loadError.value) void load()
  } catch (error) {
    deleteError.value = toApiError(error).message || '删除文档失败，请稍后重试。'
  } finally {
    deleting.value = false
  }
}

/* ------------------------------ Query + space sync ------------------------------ */

function stripNewQuery(): void {
  if (route.query.new === undefined) return
  const query = { ...route.query }
  delete query.new
  void router.replace({ path: '/app/docs', query })
}

function syncNewQuery(): void {
  const raw = route.query.new
  const flag = Array.isArray(raw) ? raw[0] : raw
  if (flag === '1' || flag === 'true') {
    openCreate()
    stripNewQuery()
  }
}

function onOpenCreateEvent(): void {
  openCreate()
}

function closeTransientUi(): void {
  createOpen.value = false
  deleteTarget.value = null
  deleteError.value = ''
  createFieldError.value = ''
  createError.value = ''
}

watch(
  () => route.query.new,
  () => syncNewQuery(),
  { immediate: true },
)

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null) return
    if (previous != null && String(spaceId) === String(previous)) return
    closeTransientUi()
    if (searchTimer) {
      clearTimeout(searchTimer)
      searchTimer = null
    }
    debouncedSearch.value = search.value.trim()
    void load()
  },
)

onMounted(() => {
  restoreView()
  window.addEventListener('deepwrite:open-create-doc', onOpenCreateEvent)
  void load()
})

onBeforeUnmount(() => {
  if (searchTimer) clearTimeout(searchTimer)
  searchTimer = null
  window.removeEventListener('deepwrite:open-create-doc', onOpenCreateEvent)
})
</script>

<template>
  <div class="page docs-page">
    <header class="docs-head">
      <div class="docs-head__intro">
        <p class="eyebrow">写作</p>
        <div class="docs-head__title-row">
          <h1 class="docs-head__title">文档</h1>
          <span v-if="!loading && !loadError && total > 0" class="docs-head__count" aria-live="polite">
            {{ countLabel }}
          </span>
        </div>
        <p class="docs-head__sub">
          每一篇文稿都有自己的版本脉络。选中一段文字，即可请写作助手续写、润色或改写。
        </p>
      </div>
      <button type="button" class="btn btn-primary docs-head__new" @click="openCreate">
        <Plus :size="17" :stroke-width="2" aria-hidden="true" />
        新建文档
      </button>
    </header>

    <section class="docs-tools" aria-label="搜索与视图">
      <div class="docs-search" :class="{ 'is-searching': searching }">
        <Search class="docs-search__icon" :size="17" :stroke-width="1.8" aria-hidden="true" />
        <input
          v-model="search"
          class="input docs-search__input"
          type="search"
          name="doc-search"
          placeholder="搜索标题或正文…"
          aria-label="搜索文档"
          autocomplete="off"
          enterkeyhint="search"
          @keydown.enter.prevent="applySearchNow"
        />
        <span v-if="pendingSearch" class="spinner docs-search__spinner" aria-hidden="true" />
        <button
          v-if="search"
          type="button"
          class="docs-search__clear"
          aria-label="清空搜索框"
          title="清空搜索框"
          @click="clearSearch"
        >
          <X :size="15" :stroke-width="1.9" aria-hidden="true" />
        </button>
      </div>

      <div class="docs-view" role="group" aria-label="视图切换">
        <button
          type="button"
          class="docs-view__btn"
          :class="{ 'is-active': view === 'grid' }"
          :aria-pressed="view === 'grid'"
          aria-label="卡片视图"
          title="卡片视图"
          @click="setView('grid')"
        >
          <LayoutGrid :size="16" :stroke-width="1.8" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="docs-view__btn"
          :class="{ 'is-active': view === 'list' }"
          :aria-pressed="view === 'list'"
          aria-label="列表视图"
          title="列表视图"
          @click="setView('list')"
        >
          <List :size="16" :stroke-width="1.8" aria-hidden="true" />
        </button>
      </div>
    </section>

    <!-- Initial / search loading skeletons -->
    <div v-if="loading" class="docs-skeleton">
      <div v-for="n in 6" :key="n" class="card docs-skeleton__card" :class="{ 'is-list': view === 'list' }">
        <div class="skeleton skeleton-title docs-skeleton__title" />
        <div class="skeleton skeleton-line docs-skeleton__line" />
        <div class="skeleton skeleton-line docs-skeleton__line docs-skeleton__line--short" />
        <div class="skeleton skeleton-line docs-skeleton__meta" />
      </div>
      <p class="sr-only" role="status">正在加载文档…</p>
    </div>

    <!-- Error state -->
    <div v-else-if="loadError" class="card docs-state">
      <ErrorState
        title="文档列表没有加载出来"
        :message="loadError"
        :retrying="loading"
        @retry="reload"
      />
    </div>

    <!-- Empty states -->
    <div v-else-if="showEmpty" class="card docs-state docs-empty">
      <EmptyState
        v-if="searchTerm"
        :icon="Search"
        title="没有找到匹配的文档"
        :description="`没有标题或正文包含“${searchTerm}”的文档，换个关键词试试。`"
      >
        <button type="button" class="btn btn-outline" @click="clearSearch">
          <X :size="15" :stroke-width="1.9" aria-hidden="true" />
          清除搜索
        </button>
        <button type="button" class="btn btn-primary" @click="openCreate">
          <Plus :size="16" :stroke-width="2" aria-hidden="true" />
          新建文档
        </button>
      </EmptyState>
      <EmptyState
        v-else
        :icon="FileText"
        title="还没有文档"
        description="从一张空白稿纸开始，记录你的第一个研究想法。写作助手会在你需要时出现。"
      >
        <button type="button" class="btn btn-primary" @click="openCreate">
          <Plus :size="16" :stroke-width="2" aria-hidden="true" />
          新建文档
        </button>
      </EmptyState>
    </div>

    <!-- Documents -->
    <template v-else-if="showList">
      <ul class="docs-items" :class="`is-${view}`" aria-label="文档列表">
        <li v-for="(doc, index) in items" :key="doc.id" class="doc-card card" :style="{ '--i': Math.min(index, 12) }">
          <NuxtLink
            :to="`/app/docs/${encodeURIComponent(String(doc.id))}`"
            class="doc-card__main"
            :aria-label="`打开文档：${doc.title}`"
          >
            <h2 class="doc-card__title">{{ doc.title }}</h2>
            <p v-if="doc.excerpt" class="doc-card__excerpt">{{ doc.excerpt }}</p>
            <p v-else class="doc-card__excerpt doc-card__excerpt--empty">这张稿纸还没有内容，打开它写下第一句话。</p>
          </NuxtLink>
          <div class="doc-card__meta">
            <span class="doc-card__stat">{{ formatWordCount(doc.word_count) }}</span>
            <span class="doc-card__dot" aria-hidden="true">·</span>
            <span class="doc-card__time" :title="doc.updated_at ? `最近更新：${formatRelative(doc.updated_at)}` : undefined">
              {{ formatRelative(doc.updated_at) }}更新
            </span>
            <button
              type="button"
              class="doc-card__delete"
              :aria-label="`删除文档：${doc.title}`"
              title="删除文档"
              @click="askDelete(doc)"
            >
              <Trash2 :size="15" :stroke-width="1.8" aria-hidden="true" />
            </button>
          </div>
        </li>
      </ul>

      <div v-if="hasMore || loadMoreError" class="docs-more">
        <p v-if="!loadMoreError" class="docs-more__text">已显示 {{ items.length }} / {{ total }} 篇</p>
        <div v-if="loadMoreError" class="alert alert-error docs-more__error" role="alert">
          <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span class="grow">{{ loadMoreError }}</span>
          <button type="button" class="btn btn-outline btn-sm" :disabled="loadingMore" @click="loadMore">
            <RotateCw v-if="!loadingMore" :size="14" :stroke-width="1.9" aria-hidden="true" />
            <span v-else class="spinner" aria-hidden="true" />
            重试
          </button>
        </div>
        <button
          v-else
          type="button"
          class="btn btn-outline docs-more__btn"
          :disabled="loadingMore"
          @click="loadMore"
        >
          <span v-if="loadingMore" class="spinner" aria-hidden="true" />
          {{ loadingMore ? '正在加载…' : '加载更多' }}
        </button>
      </div>
    </template>

    <!-- Create document -->
    <AppModal
      :open="createOpen"
      title="新建文档"
      eyebrow="开始写作"
      size="md"
      :close-on-overlay="!creating"
      :hide-close="creating"
      @update:open="onModalOpenChange"
    >
      <form class="docs-create" novalidate @submit.prevent="submitCreate">
        <div class="field">
          <label class="label" for="new-doc-title">
            文档标题
            <span class="optional">最多 160 个字符</span>
          </label>
          <input
            id="new-doc-title"
            ref="createInput"
            v-model="createTitle"
            class="input"
            type="text"
            name="title"
            maxlength="160"
            placeholder="例如：数字人文视角下的地方志研究"
            autocomplete="off"
            data-autofocus
            :aria-invalid="createFieldError ? 'true' : undefined"
            aria-describedby="new-doc-title-hint"
            @focus="onTitleFocus"
            @input="onTitleInput"
            @keydown.enter.prevent="submitCreate"
          />
          <p id="new-doc-title-hint" class="field-hint">
            先用一个清晰的名字标记这张稿纸，进入编辑器后仍可随时修改。
          </p>
          <p v-if="createFieldError" class="field-error" role="alert">{{ createFieldError }}</p>
        </div>
        <div v-if="createError" class="alert alert-error docs-create__error" role="alert">
          <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ createError }}</span>
        </div>
      </form>
      <template #footer>
        <button type="button" class="btn btn-ghost btn-sm" :disabled="creating" @click="closeCreate">取消</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="creating" @click="submitCreate">
          <span v-if="creating" class="spinner" aria-hidden="true" />
          <FilePlus2 v-else :size="14" :stroke-width="1.9" aria-hidden="true" />
          {{ creating ? '正在创建…' : '创建文档' }}
        </button>
      </template>
    </AppModal>

    <!-- Delete confirmation -->
    <ConfirmDialog
      :open="deleteTarget !== null"
      title="删除文档"
      :description="deleteDescription"
      confirm-label="删除文档"
      cancel-label="取消"
      tone="danger"
      :loading="deleting"
      @update:open="onDeleteOpenChange"
      @confirm="confirmDelete"
    >
      <div v-if="deleteError" class="alert alert-error docs-delete__error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ deleteError }}</span>
      </div>
    </ConfirmDialog>
  </div>
</template>

<style scoped>
.docs-page {
  max-width: 1180px;
}

/* ------------------------------ Header ------------------------------ */

.docs-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 26px;
}

.docs-head__intro {
  min-width: 0;
}

.docs-head__title-row {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 12px;
  margin-top: 8px;
}

.docs-head__title {
  font-family: var(--font-serif);
  font-size: clamp(30px, 3.4vw, 40px);
  font-weight: 600;
  letter-spacing: 0.03em;
  line-height: 1.15;
  color: var(--ink);
}

.docs-head__count {
  display: inline-flex;
  align-items: center;
  height: 24px;
  padding: 0 10px;
  border-radius: 999px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
  font-size: 12px;
  font-weight: 500;
  letter-spacing: 0.02em;
  color: var(--ink-3);
  white-space: nowrap;
}

.docs-head__sub {
  max-width: 620px;
  margin-top: 10px;
  font-size: 13.5px;
  line-height: 1.75;
  color: var(--ink-3);
}

.docs-head__new {
  flex: none;
  height: 42px;
  padding: 0 18px;
  box-shadow: 0 1px 2px rgba(138, 50, 30, 0.22), 0 10px 22px -14px rgba(138, 50, 30, 0.65);
}

/* ------------------------------ Search & view ------------------------------ */

.docs-tools {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 18px;
}

.docs-search {
  position: relative;
  flex: 1 1 auto;
  max-width: 460px;
  min-width: 0;
}

.docs-search__icon {
  position: absolute;
  top: 50%;
  left: 14px;
  transform: translateY(-50%);
  color: var(--ink-4);
  pointer-events: none;
  transition: color 0.16s ease;
}

.docs-search:focus-within .docs-search__icon {
  color: var(--cinnabar);
}

.docs-search__input {
  height: 42px;
  padding-left: 40px;
  padding-right: 40px;
  background: var(--surface-raised);
  border-color: var(--line);
  border-radius: 11px;
}

.docs-search__input::-webkit-search-cancel-button,
.docs-search__input::-webkit-search-decoration {
  display: none;
  appearance: none;
}

.docs-search__input:hover {
  border-color: var(--line-strong);
}

.docs-search__spinner {
  position: absolute;
  top: 50%;
  right: 13px;
  width: 15px;
  height: 15px;
  transform: translateY(-50%);
  color: var(--ink-3);
  border-width: 1.8px;
}

.docs-search__clear {
  position: absolute;
  top: 50%;
  right: 8px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  transform: translateY(-50%);
  border-radius: 8px;
  color: var(--ink-3);
  transition: background-color 0.15s ease, color 0.15s ease;
}

.docs-search__clear:hover {
  background: rgba(34, 32, 27, 0.06);
  color: var(--ink);
}

.docs-view {
  display: inline-flex;
  flex: none;
  align-items: center;
  gap: 2px;
  padding: 3px;
  border-radius: 10px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
}

.docs-view__btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 7px;
  color: var(--ink-3);
  transition: background-color 0.15s ease, color 0.15s ease, box-shadow 0.15s ease;
}

.docs-view__btn:hover {
  color: var(--ink);
}

.docs-view__btn.is-active {
  background: var(--surface-raised);
  color: var(--cinnabar-ink);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.08), 0 2px 6px -4px rgba(34, 32, 27, 0.28);
}

/* ------------------------------ Skeleton ------------------------------ */

.docs-skeleton {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
}

.docs-skeleton__card {
  padding: 22px 22px 18px;
  background: var(--surface);
  box-shadow: none;
  min-height: 168px;
}

.docs-skeleton__title {
  width: 62%;
  height: 18px;
  margin-bottom: 16px;
}

.docs-skeleton__line {
  width: 100%;
  margin-bottom: 9px;
}

.docs-skeleton__line--short {
  width: 72%;
}

.docs-skeleton__meta {
  width: 44%;
  height: 10px;
  margin-top: 22px;
}

.docs-skeleton__card.is-list {
  min-height: 0;
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 18px 22px;
}

.docs-skeleton__card.is-list .docs-skeleton__title {
  margin-bottom: 0;
  width: 28%;
}

.docs-skeleton__card.is-list .docs-skeleton__line {
  display: none;
}

.docs-skeleton__card.is-list .docs-skeleton__meta {
  margin-top: 0;
  margin-left: auto;
  width: 18%;
}

.docs-skeleton {
  transition: opacity 0.2s ease;
}

.docs-skeleton__card.is-list + .docs-skeleton__card.is-list {
  margin-top: -6px;
}

.docs-skeleton:has(.is-list) {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

/* ------------------------------ States ------------------------------ */

.docs-state {
  padding: 8px;
  background: linear-gradient(180deg, #fcfaf5 0%, #f8f4ec 100%);
}

.docs-empty {
  padding: 18px 8px 26px;
}

/* ------------------------------ Documents grid / list ------------------------------ */

.docs-items {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 16px;
  align-items: stretch;
}

.doc-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  background: linear-gradient(180deg, #fdfbf7 0%, #faf7f0 100%);
  border-color: rgba(34, 32, 27, 0.09);
  box-shadow: var(--shadow-card);
  animation: dw-fade-up 0.32s cubic-bezier(0.22, 1, 0.36, 1) both;
  animation-delay: calc(var(--i, 0) * 24ms);
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), box-shadow 0.2s ease, border-color 0.2s ease;
  overflow: hidden;
}

.doc-card::before {
  content: '';
  position: absolute;
  top: 0;
  left: 0;
  right: 0;
  height: 2px;
  background: linear-gradient(90deg, var(--cinnabar), rgba(185, 74, 47, 0.25) 55%, transparent);
  opacity: 0;
  transition: opacity 0.2s ease;
}

.doc-card:hover {
  transform: translateY(-2px);
  border-color: rgba(34, 32, 27, 0.16);
  box-shadow: 0 2px 4px rgba(34, 32, 27, 0.04), 0 24px 46px -30px rgba(34, 32, 27, 0.42);
}

.doc-card:hover::before,
.doc-card:focus-within::before {
  opacity: 1;
}

.doc-card__main {
  display: flex;
  flex-direction: column;
  gap: 8px;
  flex: 1 1 auto;
  min-width: 0;
  padding: 20px 20px 0;
  border-radius: 16px 16px 0 0;
}

.doc-card__main:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -3px;
}

.doc-card__title {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 2;
  overflow: hidden;
  font-family: var(--font-serif);
  font-size: 19px;
  font-weight: 600;
  line-height: 1.42;
  letter-spacing: 0.02em;
  color: var(--ink);
  transition: color 0.16s ease;
  overflow-wrap: anywhere;
}

.doc-card:hover .doc-card__title {
  color: var(--cinnabar-ink);
}

.doc-card__excerpt {
  display: -webkit-box;
  -webkit-box-orient: vertical;
  -webkit-line-clamp: 3;
  overflow: hidden;
  font-size: 13px;
  line-height: 1.78;
  color: var(--ink-3);
  overflow-wrap: anywhere;
  white-space: pre-line;
}

.doc-card__excerpt--empty {
  color: var(--ink-4);
  font-style: italic;
  font-family: var(--font-serif);
}

.doc-card__meta {
  display: flex;
  align-items: center;
  gap: 6px;
  padding: 14px 14px 14px 20px;
  margin-top: 14px;
  font-size: 12px;
  color: var(--ink-3);
  min-width: 0;
}

.doc-card__stat {
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}

.doc-card__dot {
  color: var(--ink-5);
}

.doc-card__time {
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.doc-card__delete {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  margin-left: auto;
  border-radius: 8px;
  color: var(--ink-4);
  opacity: 0.72;
  transition: background-color 0.15s ease, color 0.15s ease, opacity 0.15s ease;
}

.doc-card:hover .doc-card__delete,
.doc-card__delete:focus-visible {
  opacity: 1;
}

.doc-card__delete:hover {
  background: var(--danger-soft);
  color: var(--danger);
}

.doc-card__delete:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

/* List view: same DOM, compact editorial rows. */
.docs-items.is-list {
  display: flex;
  flex-direction: column;
  gap: 9px;
}

.docs-items.is-list .doc-card {
  flex-direction: row;
  align-items: center;
  background: var(--surface);
  border-radius: var(--r-md);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.025);
}

.docs-items.is-list .doc-card:hover {
  transform: none;
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.04), 0 12px 24px -22px rgba(34, 32, 27, 0.45);
}

.docs-items.is-list .doc-card::before {
  top: 12px;
  bottom: 12px;
  right: auto;
  width: 2px;
  height: auto;
}

.docs-items.is-list .doc-card__main {
  flex-direction: row;
  align-items: baseline;
  gap: 14px;
  padding: 15px 8px 15px 20px;
  border-radius: 12px;
  min-width: 0;
}

.docs-items.is-list .doc-card__title {
  flex: 0 1 42%;
  -webkit-line-clamp: 1;
  font-size: 16.5px;
  line-height: 1.5;
}

.docs-items.is-list .doc-card__excerpt {
  flex: 1 1 auto;
  -webkit-line-clamp: 1;
  font-size: 12.5px;
  line-height: 1.6;
  white-space: normal;
  min-width: 0;
}

.docs-items.is-list .doc-card__meta {
  flex: none;
  margin-top: 0;
  padding: 0 12px 0 16px;
  gap: 6px;
}

/* ------------------------------ Load more ------------------------------ */

.docs-more {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  margin-top: 24px;
}

.docs-more__text {
  font-size: 12px;
  letter-spacing: 0.04em;
  color: var(--ink-4);
}

.docs-more__btn {
  min-width: 144px;
  height: 38px;
  background: var(--surface-raised);
}

.docs-more__error {
  width: 100%;
  max-width: 560px;
  align-items: center;
}

/* ------------------------------ Create modal ------------------------------ */

.docs-create {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.docs-create__input {
  height: 44px;
  font-size: 14.5px;
}

.docs-create__error {
  margin-top: 2px;
}

.docs-delete__error {
  margin-top: 14px;
}

/* ------------------------------ Responsive ------------------------------ */

@media (max-width: 1120px) {
  .docs-skeleton,
  .docs-items {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 860px) {
  .docs-items.is-list .doc-card__main {
    flex-direction: column;
    align-items: flex-start;
    gap: 3px;
    padding: 13px 6px 13px 16px;
  }

  .docs-items.is-list .doc-card__title {
    flex: none;
    font-size: 15.5px;
    max-width: 100%;
  }

  .docs-items.is-list .doc-card__excerpt {
    display: none;
  }

  .docs-items.is-list .doc-card__meta {
    padding: 0 8px 0 8px;
    gap: 5px;
  }

  .docs-items.is-list .doc-card__time {
    max-width: 92px;
  }
}

@media (max-width: 720px) {
  .docs-head {
    flex-direction: column;
    align-items: stretch;
    gap: 16px;
    margin-bottom: 20px;
  }

  .docs-head__new {
    align-self: flex-start;
  }

  .docs-tools {
    gap: 8px;
  }

  .docs-search {
    max-width: none;
  }

  .docs-skeleton,
  .docs-items {
    grid-template-columns: minmax(0, 1fr);
  }

  .docs-skeleton__card {
    min-height: 132px;
  }

  .doc-card__main {
    padding: 17px 17px 0;
  }

  .doc-card__meta {
    padding: 12px 10px 12px 17px;
    margin-top: 11px;
  }

  .doc-card__title {
    font-size: 18px;
  }

  .docs-items.is-list .doc-card__meta {
    flex-direction: column;
    align-items: flex-end;
    gap: 4px;
    padding: 0 6px 0 4px;
  }

  .docs-items.is-list .doc-card__dot {
    display: none;
  }

  .docs-items.is-list .doc-card__time {
    max-width: none;
    font-size: 11px;
  }
}
</style>
