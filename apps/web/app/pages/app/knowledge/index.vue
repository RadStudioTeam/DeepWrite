<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import {
  AlertCircle,
  ArrowUpRight,
  BookOpen,
  Clock3,
  FileText,
  Files,
  Globe,
  Layers,
  NotebookPen,
  Plus,
  RefreshCw,
} from 'lucide-vue-next'
import type { KnowledgeBase } from '~/types/api'
import type { KnowledgeBaseList } from '~/types/research'
import { describeActionError, resolveKbLimit } from '~/utils/research'
import { formatDateTime, formatNumber, formatRelative } from '~/utils/format'
import KnowledgeFormModal from '~/components/knowledge/KnowledgeFormModal.vue'
import ErrorState from '~/components/ui/ErrorState.vue'

useHead({ title: '知识库' })

const api = useApi()
const route = useRoute()
const router = useRouter()
const auth = useAuth()
const runtime = useRuntimeMeta()

const items = ref<KnowledgeBase[]>([])
const total = ref(0)
const loading = ref(true)
const error = ref('')
const createOpen = ref(false)
const reloading = ref(false)

let loadSeq = 0

const kbLimit = computed(() => resolveKbLimit(runtime.meta))
const atLimit = computed(() => kbLimit.value != null && total.value >= kbLimit.value)
const totals = computed(() => {
  let sources = 0
  let chunks = 0
  for (const kb of items.value) {
    sources += Number(kb.source_count ?? 0)
    chunks += Number(kb.chunk_count ?? 0)
  }
  return { sources, chunks }
})

async function loadKnowledgeBases(options: { silent?: boolean } = {}): Promise<void> {
  const seq = ++loadSeq
  const silent = Boolean(options.silent)
  if (silent) {
    reloading.value = true
  } else {
    loading.value = true
    error.value = ''
  }
  try {
    const data = await api.get<KnowledgeBaseList>('/knowledge-bases', { silent: true })
    if (seq !== loadSeq) return
    const list = Array.isArray(data?.items) ? data.items : []
    items.value = list
    total.value = Number.isFinite(Number(data?.total)) ? Number(data?.total) : list.length
    error.value = ''
  } catch (err) {
    if (seq !== loadSeq) return
    if (!silent) {
      error.value = describeActionError(err, '知识库列表加载失败，请稍后重试。')
      items.value = []
      total.value = 0
    }
  } finally {
    if (seq === loadSeq) {
      loading.value = false
      reloading.value = false
    }
  }
}

function openCreate(): void {
  createOpen.value = true
}

function stripNewQuery(): void {
  if (route.query.new === undefined) return
  const query = { ...route.query }
  delete query.new
  void router.replace({ path: '/app/knowledge', query })
}

function syncNewQuery(): void {
  const raw = route.query.new
  const flag = Array.isArray(raw) ? raw[0] : raw
  if (flag === '1' || flag === 'true') {
    createOpen.value = true
    stripNewQuery()
  }
}

function handleCreated(kb: KnowledgeBase): void {
  // The modal already toasted; jump straight into the new knowledge base so sources can be added.
  void router.push(`/app/knowledge/${encodeURIComponent(String(kb.id))}`)
}

function handleOpenCreateEvent(): void {
  createOpen.value = true
}

watch(
  () => route.query.new,
  () => syncNewQuery(),
  { immediate: true },
)

watch(
  () => auth.activeSpaceId,
  (spaceId, previous) => {
    if (spaceId == null || String(spaceId) === String(previous ?? '')) return
    createOpen.value = false
    void loadKnowledgeBases()
  },
)


onMounted(() => {
  void runtime.loadMeta()
  void loadKnowledgeBases()
  window.addEventListener('deepwrite:open-create-kb', handleOpenCreateEvent)
})

onBeforeUnmount(() => {
  loadSeq += 1
  window.removeEventListener('deepwrite:open-create-kb', handleOpenCreateEvent)
})
</script>

<template>
  <div class="page kb-page">
    <header class="kb-header">
      <div class="kb-header__text">
        <p class="eyebrow">Knowledge Base</p>
        <h1 class="kb-header__title serif">知识库</h1>
        <p class="kb-header__desc">
          把文献、笔记与网页汇入同一处可检索的知识。每个知识库都能直接测试召回效果，并在研究助手中被引用为出处。
        </p>
      </div>
      <div class="kb-header__actions">
        <button
          type="button"
          class="btn btn-primary kb-new"
          :title="atLimit ? '已达到当前套餐的知识库数量上限，仍可尝试创建并查看服务端提示' : '新建一个知识库'"
          @click="openCreate"
        >
          <Plus :size="16" :stroke-width="2" aria-hidden="true" />
          新建知识库
        </button>
      </div>
    </header>

    <div v-if="!loading && !error && items.length > 0" class="kb-summary">
      <p class="kb-summary__text">
        共 <strong class="tabular">{{ total }}</strong> 个知识库
        <template v-if="kbLimit">· 当前套餐上限 {{ kbLimit }} 个</template>
        <template v-if="totals.sources > 0">
          <span class="kb-summary__dot" aria-hidden="true">·</span>
          {{ totals.sources }} 个来源 / {{ formatNumber(totals.chunks) }} 个片段
        </template>
      </p>
      <button
        type="button"
        class="btn btn-ghost btn-sm kb-refresh"
        :disabled="reloading"
        aria-label="刷新知识库列表"
        title="刷新知识库列表"
        @click="loadKnowledgeBases({ silent: true })"
      >
        <RefreshCw :size="13" :stroke-width="1.9" :class="{ 'is-spinning': reloading }" aria-hidden="true" />
        {{ reloading ? '刷新中…' : '刷新' }}
      </button>
    </div>

    <div v-if="atLimit && !loading && !error" class="alert alert-warn kb-limit" role="status">
      <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
      <span>
        当前套餐最多可创建 {{ kbLimit }} 个知识库，已达到上限。如需新建，请先删除不再使用的知识库，或前往
        <NuxtLink to="/app/usage" class="kb-limit__link">用量页</NuxtLink>
        查看配额。
      </span>
    </div>

    <!-- Loading skeleton -->
    <div v-if="loading" class="kb-grid" aria-busy="true" aria-label="正在加载知识库">
      <div v-for="n in 3" :key="n" class="card kb-skeleton">
        <div class="skeleton kb-skeleton__seal" />
        <div class="skeleton skeleton-title kb-skeleton__title" />
        <div class="skeleton skeleton-line kb-skeleton__line" style="width: 92%" />
        <div class="skeleton skeleton-line kb-skeleton__line" style="width: 64%" />
        <div class="kb-skeleton__foot">
          <div class="skeleton skeleton-line" style="width: 88px" />
          <div class="skeleton skeleton-line" style="width: 72px" />
          <div class="skeleton skeleton-line" style="width: 64px" />
        </div>
      </div>
      <p class="sr-only" role="status">正在加载知识库…</p>
    </div>

    <!-- Error -->
    <div v-else-if="error" class="card kb-error">
      <ErrorState
        title="知识库暂时没有加载出来"
        :message="error"
        :retrying="loading"
        retry-label="重新加载"
        @retry="loadKnowledgeBases()"
      />
    </div>

    <!-- Empty -->
    <section v-else-if="items.length === 0" class="card kb-empty" aria-labelledby="kb-empty-title">
      <div class="kb-empty__intro">
        <span class="kb-empty__seal" aria-hidden="true"><BookOpen :size="22" :stroke-width="1.6" /></span>
        <p class="eyebrow no-rule">Your First Knowledge Base</p>
        <h2 id="kb-empty-title" class="kb-empty__title serif">建立你的第一座知识库</h2>
        <p class="kb-empty__text">
          把课程文献、研究笔记与网页资料收进同一个知识库。DeepWrite 会提取正文、切分片段并生成向量，让这些材料可以被检索、被问答、被引用。
        </p>
        <button type="button" class="btn btn-primary" @click="openCreate">
          <Plus :size="15" :stroke-width="2" aria-hidden="true" />
          新建知识库
        </button>
      </div>
      <ul class="kb-empty__sources" aria-label="支持的来源类型">
        <li class="kb-empty__source">
          <span class="kb-empty__source-icon" aria-hidden="true"><FileText :size="17" :stroke-width="1.7" /></span>
          <span class="kb-empty__source-text">
            <strong>PDF / DOCX / Markdown</strong>
            <span>论文、书稿、讲义与纯文本，单个文件不超过 20 MB</span>
          </span>
        </li>
        <li class="kb-empty__source">
          <span class="kb-empty__source-icon" aria-hidden="true"><Globe :size="17" :stroke-width="1.7" /></span>
          <span class="kb-empty__source-text">
            <strong>网页链接</strong>
            <span>公开文章、政策文件与在线资料，后台自动抓取正文与标题</span>
          </span>
        </li>
        <li class="kb-empty__source">
          <span class="kb-empty__source-icon" aria-hidden="true"><NotebookPen :size="17" :stroke-width="1.7" /></span>
          <span class="kb-empty__source-text">
            <strong>手写笔记</strong>
            <span>田野观察、阅读批注与尚未成文的论点，直接入库并切分</span>
          </span>
        </li>
      </ul>
    </section>

    <!-- Cards -->
    <ul v-else class="kb-grid" aria-label="知识库列表">
      <li v-for="(kb, index) in items" :key="kb.id" class="kb-grid__item">
        <NuxtLink
          :to="`/app/knowledge/${encodeURIComponent(String(kb.id))}`"
          class="card kb-card"
          :aria-label="`打开知识库：${kb.name}`"
        >
          <div class="kb-card__top">
            <span class="kb-card__seal" aria-hidden="true">
              <BookOpen :size="17" :stroke-width="1.7" />
            </span>
            <span class="kb-card__index tabular" aria-hidden="true">{{ String(index + 1).padStart(2, '0') }}</span>
            <ArrowUpRight class="kb-card__arrow" :size="17" :stroke-width="1.7" aria-hidden="true" />
          </div>
          <h2 class="kb-card__name serif">{{ kb.name }}</h2>
          <p class="kb-card__desc" :class="{ 'is-empty': !kb.description }">
            {{ kb.description || '尚未填写简介' }}
          </p>
          <div class="kb-card__foot">
            <span class="kb-card__stat" :title="`${kb.source_count} 个来源`">
              <Files :size="13" :stroke-width="1.8" aria-hidden="true" />
              <span class="tabular">{{ kb.source_count ?? 0 }}</span> 个来源
            </span>
            <span class="kb-card__stat" :title="`${kb.chunk_count} 个知识片段`">
              <Layers :size="13" :stroke-width="1.8" aria-hidden="true" />
              <span class="tabular">{{ formatNumber(kb.chunk_count) }}</span> 个片段
            </span>
            <span class="kb-card__time" :title="`最近更新：${formatDateTime(kb.updated_at)}`">
              <Clock3 :size="13" :stroke-width="1.8" aria-hidden="true" />
              {{ formatRelative(kb.updated_at) }}
            </span>
          </div>
        </NuxtLink>
      </li>
    </ul>

    <KnowledgeFormModal v-model:open="createOpen" mode="create" @saved="handleCreated" />
  </div>
</template>

<style scoped>
.kb-page {
  --kb-card-radius: var(--r-lg);
}

.kb-header {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 20px;
}

.kb-header__text {
  min-width: 0;
}

.kb-header__title {
  margin-top: 6px;
  font-size: clamp(28px, 3vw, 34px);
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.2;
}

.kb-header__desc {
  margin-top: 10px;
  max-width: 560px;
  font-size: 13.5px;
  line-height: 1.75;
  color: var(--ink-3);
}

.kb-header__actions {
  flex: none;
  display: flex;
  align-items: center;
  gap: 10px;
}

.kb-new {
  height: 42px;
  padding: 0 18px;
}

.kb-summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
  padding-bottom: 12px;
  border-bottom: 1px solid var(--line-soft);
}

.kb-summary__text {
  font-size: 12.5px;
  color: var(--ink-3);
  line-height: 1.6;
}

.kb-summary__text strong {
  color: var(--ink);
  font-weight: 600;
}

.kb-summary__dot {
  margin: 0 5px;
  color: var(--ink-5);
}

.kb-refresh {
  flex: none;
  height: 30px;
  color: var(--ink-3);
  font-size: 12px;
}

.kb-limit {
  margin-bottom: 16px;
  align-items: center;
}

.kb-limit__link {
  color: var(--cinnabar-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.kb-grid {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(300px, 1fr));
  gap: 16px;
}

.kb-grid__item {
  min-width: 0;
  display: flex;
}

.kb-card {
  display: flex;
  flex-direction: column;
  width: 100%;
  padding: 20px 20px 16px;
  border-radius: var(--kb-card-radius);
  background: linear-gradient(180deg, var(--surface-raised) 0%, var(--surface) 100%);
  transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1), border-color 0.18s ease, box-shadow 0.2s ease;
}

.kb-card::before {
  content: '';
  position: absolute;
  inset: 0 0 auto;
  height: 3px;
  border-radius: var(--kb-card-radius) var(--kb-card-radius) 0 0;
  background: linear-gradient(90deg, var(--cinnabar), var(--gold));
  opacity: 0;
  transition: opacity 0.2s ease;
  pointer-events: none;
}

.kb-card:hover {
  transform: translateY(-3px);
  border-color: rgba(176, 138, 79, 0.38);
  box-shadow: 0 2px 6px rgba(34, 32, 27, 0.04), 0 24px 48px -28px rgba(34, 32, 27, 0.38);
}

.kb-card:hover::before {
  opacity: 1;
}

.kb-card:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 2px;
}

.kb-card__top {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 14px;
}

.kb-card__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 36px;
  height: 36px;
  border-radius: 10px;
  color: var(--on-forest);
  background: var(--forest);
  box-shadow: 0 6px 14px -10px rgba(23, 33, 28, 0.7);
}

.kb-card__index {
  margin-left: auto;
  font-size: 11px;
  letter-spacing: 0.16em;
  color: var(--ink-4);
}

.kb-card__arrow {
  color: var(--ink-4);
  transition: transform 0.2s ease, color 0.2s ease;
}

.kb-card:hover .kb-card__arrow {
  color: var(--cinnabar);
  transform: translate(2px, -2px);
}

.kb-card__name {
  font-size: 19px;
  font-weight: 600;
  line-height: 1.4;
  letter-spacing: 0.015em;
  color: var(--ink);
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.kb-card__desc {
  margin-top: 7px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-3);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  min-height: 42px;
  overflow-wrap: anywhere;
}

.kb-card__desc.is-empty {
  color: var(--ink-4);
  font-style: italic;
}

.kb-card__foot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 12px;
  margin-top: 16px;
  padding-top: 12px;
  border-top: 1px solid var(--line-soft);
  font-size: 11.5px;
  color: var(--ink-3);
}

.kb-card__stat,
.kb-card__time {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  white-space: nowrap;
}

.kb-card__stat svg,
.kb-card__time svg {
  color: var(--ink-4);
}

.kb-card__stat .tabular {
  color: var(--ink-2);
  font-weight: 600;
}

.kb-card__time {
  margin-left: auto;
  color: var(--ink-4);
}

/* Skeleton */
.kb-skeleton {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 20px;
  min-height: 186px;
  background: var(--surface);
}

.kb-skeleton__seal {
  width: 36px;
  height: 36px;
  border-radius: 10px;
  margin-bottom: 4px;
}

.kb-skeleton__title {
  width: 62%;
}

.kb-skeleton__line {
  height: 11px;
}

.kb-skeleton__foot {
  display: flex;
  gap: 14px;
  margin-top: auto;
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
}

.kb-error {
  padding: 8px;
}

/* Empty */
.kb-empty {
  display: grid;
  grid-template-columns: minmax(0, 1.1fr) minmax(0, 0.9fr);
  gap: 32px;
  padding: 36px 36px 32px;
  background:
    radial-gradient(90% 80% at 12% 0%, rgba(176, 138, 79, 0.1), transparent 65%),
    linear-gradient(180deg, var(--surface-raised) 0%, var(--surface) 100%);
  overflow: hidden;
}

.kb-empty::before {
  content: '';
  position: absolute;
  top: 22px;
  right: 28px;
  width: 92px;
  height: 92px;
  border: 1px solid rgba(185, 74, 47, 0.22);
  border-radius: 10px;
  transform: rotate(6deg);
  pointer-events: none;
}

.kb-empty__intro {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  min-width: 0;
}

.kb-empty__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 48px;
  height: 48px;
  margin-bottom: 14px;
  border-radius: 14px;
  color: var(--on-forest);
  background: var(--forest);
  box-shadow: 0 10px 22px -14px rgba(23, 33, 28, 0.8);
}

.kb-empty__title {
  margin-top: 6px;
  font-size: 25px;
  font-weight: 600;
  letter-spacing: 0.02em;
  line-height: 1.35;
}

.kb-empty__text {
  margin: 10px 0 20px;
  max-width: 420px;
  font-size: 13.5px;
  line-height: 1.8;
  color: var(--ink-3);
}

.kb-empty__sources {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
  gap: 10px;
}

.kb-empty__source {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 12px 14px;
  border-radius: 12px;
  background: rgba(255, 253, 249, 0.72);
  border: 1px solid var(--line);
}

.kb-empty__source-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 9px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.kb-empty__source-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.kb-empty__source-text strong {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--ink);
  letter-spacing: 0.01em;
}

.kb-empty__source-text span {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
}

.is-spinning {
  animation: dw-spin 0.9s linear infinite;
}

@media (max-width: 900px) {
  .kb-empty {
    grid-template-columns: minmax(0, 1fr);
    gap: 22px;
    padding: 28px 24px;
  }

  .kb-empty::before {
    display: none;
  }
}

@media (max-width: 640px) {
  .kb-header {
    flex-direction: column;
    align-items: stretch;
    gap: 16px;
  }

  .kb-header__actions {
    width: 100%;
  }

  .kb-new {
    width: 100%;
  }

  .kb-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .kb-empty {
    padding: 22px 18px;
  }

  .kb-empty__title {
    font-size: 22px;
  }

  .kb-summary {
    align-items: flex-start;
  }
}
</style>
