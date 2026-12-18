<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  ArrowLeft,
  Clock3,
  Files,
  Layers,
  Pencil,
  Trash2,
} from 'lucide-vue-next'
import type { KnowledgeBase, Source } from '~/types/api'
import type { KnowledgeBaseDetail } from '~/types/research'
import {
  describeActionError,
  hasActiveSources,
  isActiveSource,
} from '~/utils/research'
import { formatDateTime, formatNumber, formatRelative } from '~/utils/format'
import { isApiError } from '~/utils/http'
import KnowledgeFormModal from '~/components/knowledge/KnowledgeFormModal.vue'
import KnowledgeRetrieveTester from '~/components/knowledge/KnowledgeRetrieveTester.vue'
import KnowledgeSourceList from '~/components/knowledge/KnowledgeSourceList.vue'
import KnowledgeSourcePanel from '~/components/knowledge/KnowledgeSourcePanel.vue'
import ConfirmDialog from '~/components/ui/ConfirmDialog.vue'
import ErrorState from '~/components/ui/ErrorState.vue'

const POLL_INTERVAL_MS = 2000

const api = useApi()
const toast = useToast()
const route = useRoute()
const router = useRouter()
const auth = useAuth()

const kbId = computed(() => {
  const raw = route.params.id
  return Array.isArray(raw) ? String(raw[0] ?? '') : String(raw ?? '')
})

const kb = ref<KnowledgeBase | null>(null)
const sources = ref<Source[]>([])
const loading = ref(true)
const error = ref('')
const refreshing = ref(false)
const pollError = ref('')

const editOpen = ref(false)
const deleteOpen = ref(false)
const deleting = ref(false)
const deleteError = ref('')

const sourcesSection = ref<HTMLElement | null>(null)
const addPanel = ref<HTMLElement | null>(null)

/* ------------------------------ Derived state ------------------------------ */

const activeCount = computed(() => sources.value.filter((source) => isActiveSource(source)).length)
const readyCount = computed(() => sources.value.filter((source) => source.status === 'ready').length)
const deleteDescription = computed(
  () =>
    `删除「${kb.value?.name || '未命名知识库'}」后，其中的 ${sources.value.length} 个来源、已切分的知识片段与向量都会一并移除，研究助手中的相关引用也会失效。此操作不可撤销。`,
)

/* ------------------------------ Fetching & polling ------------------------------ */

let fetchSeq = 0
let fetching = false
let pollTimer: ReturnType<typeof setInterval> | null = null
let pollFailures = 0
let disposed = false

function stopPolling(): void {
  if (pollTimer != null) {
    clearInterval(pollTimer)
    pollTimer = null
  }
}

function ensurePolling(): void {
  if (disposed || !hasActiveSources(sources.value)) {
    stopPolling()
    return
  }
  if (pollTimer != null) return
  pollTimer = setInterval(() => {
    if (document.hidden || fetching) return
    void fetchDetail('poll')
  }, POLL_INTERVAL_MS)
}

function updatePolling(): void {
  if (hasActiveSources(sources.value)) ensurePolling()
  else stopPolling()
}


function detectTransitions(previous: Map<string, Source>, incoming: Source[]): void {
  for (const next of incoming) {
    const prev = previous.get(String(next.id))
    if (!prev || !isActiveSource(prev)) continue
    if (next.status === 'ready') {
      toast.success(
        `「${next.title || '来源'}」已就绪`,
        `已生成 ${next.chunk_count ?? 0} 个知识片段，可以开始检索了。`,
      )
    } else if (next.status === 'failed') {
      toast.error(`「${next.title || '来源'}」解析失败`, next.error || '请查看来源上的错误提示，或重试解析。')
    }
  }
}

function applyDetail(data: KnowledgeBaseDetail): void {
  const incoming = Array.isArray(data.sources) ? data.sources : []
  const previous = new Map(sources.value.map((source) => [String(source.id), source] as const))
  kb.value = {
    id: data.id,
    space_id: data.space_id,
    name: data.name,
    description: data.description,
    source_count: data.source_count,
    chunk_count: data.chunk_count,
    created_by: data.created_by,
    created_at: data.created_at,
    updated_at: data.updated_at,
  }
  sources.value = incoming
  detectTransitions(previous, incoming)
  updatePolling()
}

async function fetchDetail(mode: 'initial' | 'manual' | 'poll' | 'background'): Promise<void> {
  if (!kbId.value) {
    loading.value = false
    error.value = '缺少知识库标识，请从知识库列表重新进入。'
    return
  }
  if (fetching) return
  fetching = true
  const seq = ++fetchSeq
  if (mode === 'initial') {
    loading.value = true
    error.value = ''
  } else if (mode === 'manual') {
    refreshing.value = true
  }
  try {
    const data = await api.get<KnowledgeBaseDetail>(`/knowledge-bases/${encodeURIComponent(kbId.value)}`, {
      silent: true,
    })
    if (seq !== fetchSeq || disposed) return
    applyDetail(data)
    error.value = ''
    pollError.value = ''
    pollFailures = 0
  } catch (caught) {
    if (seq !== fetchSeq || disposed) return
    const isMissing = isApiError(caught) && caught.status === 404
    const message = isMissing
      ? '这个知识库不存在，可能已被删除或不属于当前空间。'
      : describeActionError(caught, '知识库加载失败，请稍后重试。')
    if (mode === 'initial') {
      error.value = message
      kb.value = null
      sources.value = []
      stopPolling()
    } else if (mode === 'manual') {
      toast.error('刷新失败', message)
    } else if (mode === 'poll') {
      pollFailures += 1
      if (pollFailures >= 2) pollError.value = '来源状态自动刷新暂时中断，正在重试…'
    }
  } finally {
    if (seq === fetchSeq) {
      fetching = false
      loading.value = false
      refreshing.value = false
    }
  }
}

function resetAndLoad(): void {
  fetchSeq += 1
  fetching = false
  stopPolling()
  pollFailures = 0
  pollError.value = ''
  kb.value = null
  sources.value = []
  error.value = ''
  loading.value = true
  refreshing.value = false
  editOpen.value = false
  deleteOpen.value = false
  deleteError.value = ''
  void fetchDetail('initial')
}

/* ------------------------------ Source actions ------------------------------ */

function handleSourceAdded(source: Source): void {
  if (source && source.id != null) {
    sources.value = [source, ...sources.value.filter((item) => String(item.id) !== String(source.id))]
  }
  updatePolling()
  void fetchDetail('background')
}

function handleSourceRetried(source: Source): void {
  if (source && source.id != null) {
    sources.value = sources.value.map((item) =>
      String(item.id) === String(source.id) ? { ...item, ...source } : item,
    )
  }
  updatePolling()
  void fetchDetail('background')
}

function handleSourceDeleted(source: Source): void {
  sources.value = sources.value.filter((item) => String(item.id) !== String(source.id))
  updatePolling()
  void fetchDetail('background')
}

function focusAddPanel(): void {
  const el = addPanel.value
  if (!el) return
  const rect = el.getBoundingClientRect()
  const fullyVisible = rect.top >= 0 && rect.bottom <= window.innerHeight
  if (!fullyVisible) el.scrollIntoView({ behavior: 'smooth', block: 'center' })
  else el.scrollIntoView({ behavior: 'smooth', block: 'nearest' })
}

function handleEdited(updated: KnowledgeBase): void {
  if (updated && updated.id != null && kb.value) {
    kb.value = {
      ...kb.value,
      name: updated.name ?? kb.value.name,
      description: updated.description ?? null,
      updated_at: updated.updated_at ?? kb.value.updated_at,
    }
  }
  void fetchDetail('background')
}

/* ------------------------------ Delete knowledge base ------------------------------ */

function openDelete(): void {
  deleteError.value = ''
  deleteOpen.value = true
}

function onDeleteOpen(open: boolean): void {
  if (!open && deleting.value) return
  deleteOpen.value = open
  if (!open) deleteError.value = ''
}

async function confirmDelete(): Promise<void> {
  if (!kb.value || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  const name = kb.value.name
  try {
    await api.delete(`/knowledge-bases/${encodeURIComponent(String(kb.value.id))}`, { silent: true })
    stopPolling()
    deleteOpen.value = false
    toast.success('知识库已删除', `「${name}」及其来源与知识片段已移除。`)
    await router.replace('/app/knowledge')
  } catch (caught) {
    deleteError.value = describeActionError(caught, '删除失败，请稍后重试。')
  } finally {
    deleting.value = false
  }
}

/* ------------------------------ Lifecycle & watchers ------------------------------ */

function handleVisibilityChange(): void {
  if (document.hidden) return
  if (!hasActiveSources(sources.value) || fetching || disposed) return
  void fetchDetail('poll')
}

watch(kbId, (next, previous) => {
  if (!next || String(next) === String(previous ?? '')) return
  resetAndLoad()
})

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null || String(spaceId) === String(previous ?? '')) return
    resetAndLoad()
  },
)

onMounted(() => {
  document.addEventListener('visibilitychange', handleVisibilityChange)
  void fetchDetail('initial')
})

onBeforeUnmount(() => {
  disposed = true
  fetchSeq += 1
  stopPolling()
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})

useHead({
  title: computed(() => (kb.value ? `${kb.value.name} · 知识库` : '知识库')),
})
</script>

<template>
  <div class="page kb-detail-page">
    <NuxtLink to="/app/knowledge" class="back-link">
      <ArrowLeft :size="15" :stroke-width="1.9" aria-hidden="true" />
      返回知识库
    </NuxtLink>

    <!-- Loading -->
    <div v-if="loading" aria-busy="true" aria-label="正在加载知识库">
      <div class="kb-detail-skeleton">
        <div class="skeleton skeleton-line" style="width: 88px" />
        <div class="skeleton skeleton-title" style="width: 42%; height: 34px" />
        <div class="skeleton skeleton-line" style="width: 62%" />
        <div class="skeleton skeleton-line" style="width: 300px" />
      </div>
      <div class="kb-detail-skeleton__grid">
        <div class="card kb-detail-skeleton__card">
          <div class="skeleton skeleton-title" style="width: 30%" />
          <div v-for="n in 3" :key="n" class="kb-detail-skeleton__row">
            <div class="skeleton kb-detail-skeleton__seal" />
            <div class="kb-detail-skeleton__lines">
              <div class="skeleton skeleton-line" style="width: 46%" />
              <div class="skeleton skeleton-line" style="width: 72%" />
            </div>
          </div>
        </div>
        <div class="card kb-detail-skeleton__card">
          <div class="skeleton skeleton-title" style="width: 40%" />
          <div class="skeleton kb-detail-skeleton__zone" />
          <div class="skeleton skeleton-line" style="width: 56%" />
        </div>
      </div>
      <p class="sr-only" role="status">正在加载知识库…</p>
    </div>

    <!-- Load error -->
    <div v-else-if="error || !kb" class="card kb-detail-error">
      <ErrorState
        title="知识库暂时没有加载出来"
        :message="error || '知识库不存在或已被删除。'"
        :retrying="loading"
        retry-label="重新加载"
        @retry="resetAndLoad"
      />
      <div class="kb-detail-error__back">
        <NuxtLink to="/app/knowledge" class="btn btn-ghost btn-sm">
          <ArrowLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
          返回知识库列表
        </NuxtLink>
      </div>
    </div>

    <template v-else>
      <header class="kb-detail-head">
        <div class="kb-detail-head__main">
          <p class="eyebrow">Knowledge Base</p>
          <div class="kb-detail-titleline">
            <h1 class="kb-detail-title serif">{{ kb.name }}</h1>
            <span v-if="activeCount > 0" class="status status-warn kb-detail-parsing">
              <span class="spinner kb-detail-parsing__spinner" aria-hidden="true" />
              正在解析 {{ activeCount }} 个来源
            </span>
          </div>
          <p class="kb-detail-desc" :class="{ 'is-empty': !kb.description }">
            {{ kb.description || '尚未填写简介。可以补充这个知识库收录什么、用于哪类研究。' }}
          </p>
          <div class="kb-detail-stats">
            <span class="kb-stat">
              <Files :size="14" :stroke-width="1.8" aria-hidden="true" />
              <strong class="tabular">{{ sources.length }}</strong> 个来源
            </span>
            <span class="kb-stat">
              <Layers :size="14" :stroke-width="1.8" aria-hidden="true" />
              <strong class="tabular">{{ formatNumber(kb.chunk_count) }}</strong> 个知识片段
            </span>
            <span class="kb-stat" :title="`最近更新：${formatDateTime(kb.updated_at)}`">
              <Clock3 :size="14" :stroke-width="1.8" aria-hidden="true" />
              更新于 {{ formatRelative(kb.updated_at) }}
            </span>
          </div>
        </div>
        <div class="kb-detail-actions">
          <button type="button" class="btn btn-outline btn-sm" @click="editOpen = true">
            <Pencil :size="14" :stroke-width="1.8" aria-hidden="true" />
            编辑
          </button>
          <button type="button" class="btn btn-ghost btn-sm kb-delete-btn" @click="openDelete">
            <Trash2 :size="14" :stroke-width="1.8" aria-hidden="true" />
            删除知识库
          </button>
        </div>
      </header>

      <div v-if="pollError" class="alert alert-warn kb-poll-alert" role="status">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ pollError }}</span>
        <button type="button" class="btn btn-outline btn-sm kb-poll-alert__btn" :disabled="refreshing" @click="fetchDetail('manual')">
          {{ refreshing ? '刷新中…' : '立即刷新' }}
        </button>
      </div>

      <div class="kb-layout">
        <div ref="sourcesSection" class="kb-layout__main">
          <KnowledgeSourceList
            :kb-id="kb.id"
            :sources="sources"
            :refreshing="refreshing"
            @refresh="fetchDetail('manual')"
            @retried="handleSourceRetried"
            @deleted="handleSourceDeleted"
            @focus-add="focusAddPanel"
          />
        </div>
        <div ref="addPanel" class="kb-layout__side">
          <KnowledgeSourcePanel :kb-id="kb.id" @added="handleSourceAdded" />
        </div>
      </div>

      <KnowledgeRetrieveTester :kb-id="kb.id" :ready-count="readyCount" class="kb-tester" />
    </template>

    <KnowledgeFormModal
      v-if="kb"
      v-model:open="editOpen"
      mode="edit"
      :kb-id="kb.id"
      :initial-name="kb.name"
      :initial-description="kb.description || ''"
      @saved="handleEdited"
    />

    <ConfirmDialog
      :open="deleteOpen"
      title="删除这个知识库？"
      :description="deleteDescription"
      confirm-label="永久删除"
      cancel-label="保留知识库"
      tone="danger"
      :loading="deleting"
      @update:open="onDeleteOpen"
      @confirm="confirmDelete"
    >
      <div v-if="deleteError" class="alert alert-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ deleteError }}</span>
      </div>
    </ConfirmDialog>
  </div>
</template>

<style scoped>
.kb-detail-page {
  --kb-detail-gap: 18px;
}

.back-link {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 14px;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--ink-3);
  transition: color 0.15s ease;
}

.back-link:hover {
  color: var(--cinnabar-ink);
}

.back-link:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 3px;
  border-radius: 4px;
}

.kb-detail-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 18px;
}

.kb-detail-head__main {
  min-width: 0;
}

.kb-detail-titleline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 14px;
  margin-top: 5px;
}

.kb-detail-title {
  font-size: clamp(26px, 3vw, 32px);
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.25;
  overflow-wrap: anywhere;
}

.kb-detail-parsing {
  font-size: 11.5px;
  padding: 3px 9px;
  border-radius: 999px;
  background: var(--warn-soft);
  border: 1px solid rgba(165, 111, 31, 0.2);
}

.kb-detail-parsing__spinner {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}

.kb-detail-desc {
  margin-top: 8px;
  max-width: 640px;
  font-size: 13.5px;
  line-height: 1.75;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.kb-detail-desc.is-empty {
  color: var(--ink-4);
  font-style: italic;
}

.kb-detail-stats {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 18px;
  margin-top: 14px;
  font-size: 12.5px;
  color: var(--ink-3);
}

.kb-stat {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  white-space: nowrap;
}

.kb-stat svg {
  color: var(--ink-4);
}

.kb-stat strong {
  color: var(--ink);
  font-weight: 600;
}

.kb-stat strong.tabular {
  font-variant-numeric: tabular-nums;
}

.kb-detail-actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 6px;
  padding-top: 16px;
}

.kb-delete-btn {
  color: var(--ink-3);
}

.kb-delete-btn:hover {
  color: var(--danger);
  background: var(--danger-soft);
}

.kb-poll-alert {
  align-items: center;
  margin-bottom: 14px;
}

.kb-poll-alert__btn {
  margin-left: auto;
  flex: none;
}

.kb-layout {
  display: grid;
  grid-template-columns: minmax(0, 1.55fr) minmax(0, 1fr);
  gap: var(--kb-detail-gap);
  align-items: start;
}

.kb-layout__main,
.kb-layout__side {
  min-width: 0;
}

.kb-tester {
  margin-top: var(--kb-detail-gap);
}

/* Error + skeleton */
.kb-detail-error {
  padding: 10px 10px 22px;
  background: var(--surface);
}

.kb-detail-error__back {
  display: flex;
  justify-content: center;
  margin-top: -8px;
}

.kb-detail-skeleton {
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 8px 0 22px;
}

.kb-detail-skeleton__grid {
  display: grid;
  grid-template-columns: minmax(0, 1.55fr) minmax(0, 1fr);
  gap: var(--kb-detail-gap);
}

.kb-detail-skeleton__card {
  display: flex;
  flex-direction: column;
  gap: 14px;
  padding: 22px;
  background: var(--surface);
}

.kb-detail-skeleton__row {
  display: flex;
  align-items: center;
  gap: 12px;
}

.kb-detail-skeleton__seal {
  flex: none;
  width: 38px;
  height: 38px;
  border-radius: 11px;
}

.kb-detail-skeleton__lines {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.kb-detail-skeleton__zone {
  height: 140px;
  border-radius: 14px;
}

/* Responsive */
@media (max-width: 1024px) {
  .kb-layout,
  .kb-detail-skeleton__grid {
    grid-template-columns: minmax(0, 1fr);
  }
}

@media (max-width: 760px) {
  .kb-detail-head {
    flex-direction: column;
    gap: 10px;
  }

  .kb-detail-actions {
    padding-top: 0;
    width: 100%;
  }

  .kb-detail-actions .btn {
    flex: 1;
  }

  .kb-poll-alert {
    flex-wrap: wrap;
  }

  .kb-poll-alert__btn {
    margin-left: 26px;
  }
}
</style>
