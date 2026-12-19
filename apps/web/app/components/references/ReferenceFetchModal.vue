<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import {
  AlertCircle,
  Check,
  ExternalLink,
  Globe,
  Link2,
  Search,
  Sparkles,
} from 'lucide-vue-next'
import type {
  FetchedReference,
  LiteratureProvider,
  LiteratureSearchResponse,
  ReferenceImportResult,
} from '~/types/reference'
import { authorPlain } from '~/utils/references'
import { toApiError } from '~/utils/http'
import AppModal from '~/components/ui/AppModal.vue'

const props = defineProps<{ open: boolean }>()

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'imported', result: ReferenceImportResult): void
}>()

const api = useApi()
const toast = useToast()

const tab = ref<'search' | 'doi'>('search')
const provider = ref<LiteratureProvider>('all')
const query = ref('')
const searching = ref(false)
const searchError = ref('')
const results = ref<FetchedReference[]>([])
const total = ref(0)
const warnings = ref<string[]>([])
const lastQuery = ref('')
const selected = ref<number[]>([])
const hasSearched = ref(false)

const doiInput = ref('')
const doiLoading = ref(false)
const doiError = ref('')
const doiResult = ref<FetchedReference | null>(null)

const importing = ref(false)
const importError = ref('')

const canSearch = computed(() => query.value.trim().length > 0 && !searching.value)
const selectableIndices = computed(() =>
  results.value.map((item, idx) => (item.in_library ? -1 : idx)).filter((idx) => idx >= 0),
)
const allSelected = computed(
  () => selectableIndices.value.length > 0 && selectableIndices.value.every((idx) => selected.value.includes(idx)),
)
const selectedCount = computed(() => selected.value.length)
const canImportDoi = computed(() => Boolean(doiResult.value) && !doiResult.value?.in_library && !importing.value)

const providerOptions: Array<{ value: LiteratureProvider; label: string; hint: string }> = [
  { value: 'all', label: '全部来源', hint: '同时检索 Crossref 与 Semantic Scholar' },
  { value: 'crossref', label: 'Crossref', hint: '期刊、会议与图书元数据' },
  { value: 'semanticscholar', label: 'Semantic Scholar', hint: '含摘要与引用信息' },
]

function reset(): void {
  tab.value = 'search'
  provider.value = 'all'
  query.value = ''
  searching.value = false
  searchError.value = ''
  results.value = []
  total.value = 0
  warnings.value = []
  lastQuery.value = ''
  selected.value = []
  hasSearched.value = false
  doiInput.value = ''
  doiLoading.value = false
  doiError.value = ''
  doiResult.value = null
  importing.value = false
  importError.value = ''
}

watch(
  () => props.open,
  (open) => {
    if (open) reset()
  },
  { immediate: true },
)

function close(): void {
  if (importing.value) return
  emit('update:open', false)
}

function prettyError(err: unknown, fallback: string): string {
  const apiError = toApiError(err)
  return apiError.message || fallback
}

function sourceLabel(source: string): string {
  if (source === 'crossref') return 'Crossref'
  if (source === 'semanticscholar') return 'Semantic Scholar'
  return source || '外部来源'
}

function itemMeta(item: FetchedReference): string {
  const authors = item.authors ?? []
  const first = authors[0] ? authorPlain(authors[0]) : ''
  const authorText = authors.length > 1 ? `${first} 等 ${authors.length} 人` : first
  return [authorText, item.year, item.container_title || item.publisher || item.institution]
    .filter(Boolean)
    .join(' · ')
}

function itemUid(item: FetchedReference, idx: number): string {
  return `${item.source || 'src'}:${item.external_id || item.doi || idx}`
}

async function runSearch(): Promise<void> {
  if (!canSearch.value) return
  const q = query.value.trim()
  searching.value = true
  searchError.value = ''
  importError.value = ''
  try {
    const data = await api.get<LiteratureSearchResponse>('/references/fetch', {
      query: { q, provider: provider.value, limit: 20 },
      silent: true,
    })
    results.value = Array.isArray(data?.items) ? data.items : []
    total.value = Number(data?.total ?? results.value.length) || 0
    warnings.value = Array.isArray(data?.warnings) ? data.warnings : []
    lastQuery.value = data?.query || q
    selected.value = []
    hasSearched.value = true
  } catch (err) {
    searchError.value = prettyError(err, '检索失败，请稍后重试或切换来源。')
    results.value = []
    hasSearched.value = true
  } finally {
    searching.value = false
  }
}

function toggleSelect(idx: number): void {
  const item = results.value[idx]
  if (!item || item.in_library) return
  if (selected.value.includes(idx)) {
    selected.value = selected.value.filter((i) => i !== idx)
  } else {
    selected.value = [...selected.value, idx]
  }
}

function toggleSelectAll(): void {
  if (allSelected.value) {
    selected.value = []
  } else {
    selected.value = [...selectableIndices.value]
  }
}

async function runDoiLookup(): Promise<void> {
  const raw = doiInput.value.trim()
  if (!raw || doiLoading.value) return
  doiLoading.value = true
  doiError.value = ''
  importError.value = ''
  doiResult.value = null
  try {
    const data = await api.get<FetchedReference>('/references/lookup', {
      query: { doi: raw },
      silent: true,
    })
    doiResult.value = data
  } catch (err) {
    doiError.value = prettyError(err, 'DOI 抓取失败，请检查 DOI 或稍后重试。')
  } finally {
    doiLoading.value = false
  }
}

async function importItems(items: FetchedReference[]): Promise<void> {
  if (items.length === 0 || importing.value) return
  importing.value = true
  importError.value = ''
  try {
    const result = await api.post<ReferenceImportResult>(
      '/references/fetch/import',
      { items },
      { silent: true },
    )
    if (result.created > 0) {
      emit('imported', result)
      const skippedText = result.skipped > 0 ? `，跳过 ${result.skipped} 条` : ''
      toast.success('已加入文献库', `新增 ${result.created} 条文献${skippedText}`)
      emit('update:open', false)
      return
    }
    const reason = result.errors?.[0]?.message || '所选文献已在文献库中或元数据不完整。'
    importError.value = `未导入新文献：${reason}`
    // Mark existing duplicates in-place if any; otherwise let the user adjust selection.
    if (result.skipped > 0) {
      const selectedItems = new Set(items.map((item) => item.doi?.toLowerCase()).filter(Boolean))
      if (selectedItems.size > 0) {
        results.value = results.value.map((item) =>
          item.doi && selectedItems.has(item.doi.toLowerCase()) ? { ...item, in_library: true } : item,
        )
        selected.value = []
      }
    }
  } catch (err) {
    importError.value = prettyError(err, '导入失败，请稍后重试。')
  } finally {
    importing.value = false
  }
}

function importSelected(): void {
  const items = selected.value
    .map((idx) => results.value[idx])
    .filter((item): item is FetchedReference => Boolean(item))
  void importItems(items)
}

function importDoi(): void {
  if (doiResult.value && !doiResult.value.in_library) {
    void importItems([doiResult.value])
  }
}
</script>

<template>
  <AppModal
    :open="open"
    title="抓取文献"
    eyebrow="Fetch Literature"
    size="lg"
    :close-on-overlay="!importing"
    :hide-close="importing"
    @update:open="emit('update:open', $event)"
  >
    <div class="fetch">
      <div class="fetch__tabs" role="tablist" aria-label="抓取方式">
        <button
          type="button"
          role="tab"
          class="fetch__tab"
          :class="{ 'is-active': tab === 'search' }"
          :aria-selected="tab === 'search'"
          @click="tab = 'search'"
        >
          <Search :size="14" :stroke-width="1.9" aria-hidden="true" />
          关键词检索
        </button>
        <button
          type="button"
          role="tab"
          class="fetch__tab"
          :class="{ 'is-active': tab === 'doi' }"
          :aria-selected="tab === 'doi'"
          @click="tab = 'doi'"
        >
          <Link2 :size="14" :stroke-width="1.9" aria-hidden="true" />
          DOI 抓取
        </button>
      </div>

      <!-- Keyword search -->
      <div v-if="tab === 'search'" class="fetch__pane">
        <form class="fetch-search" novalidate @submit.prevent="runSearch">
          <div class="fetch-search__input">
            <Search class="fetch-search__icon" :size="15" :stroke-width="1.8" aria-hidden="true" />
            <input
              v-model="query"
              class="input"
              type="search"
              maxlength="200"
              placeholder="输入题名、关键词、作者或 DOI，例如 transformer attention"
              aria-label="检索关键词"
              data-autofocus
            />
          </div>
          <select v-model="provider" class="input fetch-search__provider" aria-label="检索来源">
            <option v-for="opt in providerOptions" :key="opt.value" :value="opt.value" :title="opt.hint">
              {{ opt.label }}
            </option>
          </select>
          <button type="submit" class="btn btn-primary" :disabled="!canSearch">
            <span v-if="searching" class="spinner" aria-hidden="true" />
            {{ searching ? '检索中…' : '检索' }}
          </button>
        </form>
        <p class="fetch__hint">
          从 <strong>Crossref</strong> 与 <strong>Semantic Scholar</strong> 抓取公开元数据；勾选结果后一次导入，已收录文献按 DOI 或题名+年份自动去重。
        </p>

        <p v-if="searchError" class="fetch-alert fetch-alert--error" role="alert">
          <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
          {{ searchError }}
        </p>
        <p v-for="warning in warnings" :key="warning" class="fetch-alert" role="status">
          <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
          {{ warning }}
        </p>

        <div v-if="searching" class="fetch-results" aria-busy="true" aria-label="正在检索文献">
          <div v-for="n in 3" :key="n" class="fetch-card fetch-card--skeleton">
            <div class="skeleton skeleton-title" style="width: 68%" />
            <div class="skeleton skeleton-line" style="width: 42%" />
            <div class="skeleton skeleton-line" style="width: 88%" />
          </div>
        </div>

        <template v-else-if="results.length > 0">
          <div class="fetch-results__bar">
            <span class="fetch-results__count">
              找到约 <strong class="tabular">{{ total }}</strong> 条，显示 {{ results.length }} 条
              <template v-if="lastQuery">·「{{ lastQuery }}」</template>
            </span>
            <button
              type="button"
              class="fetch-link"
              :disabled="selectableIndices.length === 0"
              @click="toggleSelectAll"
            >
              {{ allSelected ? '取消全选' : `全选可导入（${selectableIndices.length}）` }}
            </button>
          </div>
          <ul class="fetch-results">
            <li
              v-for="(item, idx) in results"
              :key="itemUid(item, idx)"
              class="fetch-card"
              :class="{ 'is-selected': selected.includes(idx), 'is-disabled': item.in_library }"
            >
              <label class="fetch-card__check">
                <input
                  type="checkbox"
                  :checked="selected.includes(idx)"
                  :disabled="item.in_library"
                  :aria-label="`选择文献：${item.title}`"
                  @change="toggleSelect(idx)"
                />
              </label>
              <div class="fetch-card__main">
                <div class="fetch-card__head">
                  <h3 class="fetch-card__title">{{ item.title }}</h3>
                  <span v-if="item.in_library" class="fetch-badge fetch-badge--done">
                    <Check :size="11" :stroke-width="2.2" aria-hidden="true" />
                    已在文献库
                  </span>
                </div>
                <p v-if="itemMeta(item)" class="fetch-card__meta">{{ itemMeta(item) }}</p>
                <p v-if="item.abstract" class="fetch-card__abstract">{{ item.abstract }}</p>
                <div class="fetch-card__foot">
                  <span class="fetch-badge">{{ sourceLabel(item.source) }}</span>
                  <span v-if="item.key" class="fetch-card__key">建议引用键：<code>{{ item.key }}</code></span>
                  <a
                    v-if="item.doi || item.url"
                    class="fetch-card__link"
                    :href="item.url || `https://doi.org/${item.doi}`"
                    target="_blank"
                    rel="noopener noreferrer"
                  >
                    {{ item.doi ? `DOI: ${item.doi}` : '查看原文' }}
                    <ExternalLink :size="11" :stroke-width="1.9" aria-hidden="true" />
                  </a>
                </div>
              </div>
            </li>
          </ul>
        </template>

        <div v-else-if="hasSearched && !searchError" class="fetch-empty">
          <span class="fetch-empty__icon" aria-hidden="true"><Search :size="20" :stroke-width="1.7" /></span>
          <p class="fetch-empty__title">没有找到相关文献</p>
          <p class="fetch-empty__text">尝试使用英文关键词、更通用的题名，或切换检索来源后重试。</p>
        </div>

        <div v-else-if="!searchError" class="fetch-guide">
          <span class="fetch-guide__icon" aria-hidden="true"><Sparkles :size="18" :stroke-width="1.7" /></span>
          <div>
            <p class="fetch-guide__title">直接检索学术元数据</p>
            <p class="fetch-guide__text">
              输入论文题名、关键词或 DOI 即可抓取题名、作者、年份、期刊、卷期页码与 DOI，无需手工录入。也可以在「DOI 抓取」中直接粘贴 DOI。
            </p>
          </div>
        </div>
      </div>

      <!-- DOI lookup -->
      <div v-else class="fetch__pane">
        <form class="fetch-search" novalidate @submit.prevent="runDoiLookup">
          <div class="fetch-search__input">
            <Globe class="fetch-search__icon" :size="15" :stroke-width="1.8" aria-hidden="true" />
            <input
              v-model="doiInput"
              class="input"
              type="text"
              maxlength="256"
              placeholder="输入 DOI，例如 10.1000/xyz 或 https://doi.org/10.1000/xyz"
              aria-label="DOI"
              data-autofocus
            />
          </div>
          <button type="submit" class="btn btn-primary" :disabled="!doiInput.trim() || doiLoading">
            <span v-if="doiLoading" class="spinner" aria-hidden="true" />
            {{ doiLoading ? '抓取中…' : '抓取元数据' }}
          </button>
        </form>
        <p class="fetch__hint">
          优先通过 <strong>Crossref</strong> 解析 DOI，未命中时自动回退到 <strong>Semantic Scholar</strong>；抓取后可先核对元数据再添加到文献库。
        </p>

        <p v-if="doiError" class="fetch-alert fetch-alert--error" role="alert">
          <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
          {{ doiError }}
        </p>

        <div v-if="doiLoading" class="fetch-card fetch-card--skeleton" aria-busy="true">
          <div class="skeleton skeleton-title" style="width: 64%" />
          <div class="skeleton skeleton-line" style="width: 45%" />
          <div class="skeleton skeleton-line" style="width: 86%" />
        </div>

        <article v-else-if="doiResult" class="fetch-detail">
          <div class="fetch-card__head">
            <h3 class="fetch-detail__title">{{ doiResult.title }}</h3>
            <span v-if="doiResult.in_library" class="fetch-badge fetch-badge--done">
              <Check :size="11" :stroke-width="2.2" aria-hidden="true" />
              已在文献库
            </span>
          </div>
          <dl class="fetch-detail__grid">
            <div v-if="doiResult.authors.length > 0" class="fetch-detail__row">
              <dt>作者</dt>
              <dd>{{ doiResult.authors.map((a) => authorPlain(a)).filter(Boolean).join(', ') }}</dd>
            </div>
            <div v-if="doiResult.year" class="fetch-detail__row">
              <dt>年份</dt>
              <dd>{{ doiResult.year }}</dd>
            </div>
            <div v-if="doiResult.container_title || doiResult.publisher" class="fetch-detail__row">
              <dt>来源</dt>
              <dd>{{ doiResult.container_title || doiResult.publisher }}</dd>
            </div>
            <div v-if="doiResult.volume || doiResult.issue || doiResult.pages" class="fetch-detail__row">
              <dt>卷期页</dt>
              <dd>
                {{ [doiResult.volume && `卷 ${doiResult.volume}`, doiResult.issue && `期 ${doiResult.issue}`, doiResult.pages && `页 ${doiResult.pages}`].filter(Boolean).join('，') }}
              </dd>
            </div>
            <div v-if="doiResult.doi" class="fetch-detail__row">
              <dt>DOI</dt>
              <dd>
                <a
                  :href="doiResult.url || `https://doi.org/${doiResult.doi}`"
                  target="_blank"
                  rel="noopener noreferrer"
                  class="fetch-card__link"
                >
                  {{ doiResult.doi }}
                  <ExternalLink :size="11" :stroke-width="1.9" aria-hidden="true" />
                </a>
              </dd>
            </div>
            <div v-if="doiResult.key" class="fetch-detail__row">
              <dt>建议引用键</dt>
              <dd><code>{{ doiResult.key }}</code></dd>
            </div>
            <div class="fetch-detail__row">
              <dt>来源</dt>
              <dd><span class="fetch-badge">{{ sourceLabel(doiResult.source) }}</span></dd>
            </div>
          </dl>
          <p v-if="doiResult.abstract" class="fetch-detail__abstract">{{ doiResult.abstract }}</p>
        </article>
      </div>

      <p v-if="importError" class="fetch-alert fetch-alert--error" role="alert">
        <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
        {{ importError }}
      </p>
    </div>

    <template #footer>
      <button type="button" class="btn btn-ghost" :disabled="importing" @click="close">关闭</button>
      <button
        v-if="tab === 'search'"
        type="button"
        class="btn btn-primary"
        :disabled="selectedCount === 0 || importing"
        @click="importSelected"
      >
        <span v-if="importing" class="spinner" aria-hidden="true" />
        {{ importing ? '导入中…' : `导入所选${selectedCount > 0 ? `（${selectedCount}）` : ''}` }}
      </button>
      <button
        v-else
        type="button"
        class="btn btn-primary"
        :disabled="!canImportDoi"
        @click="importDoi"
      >
        <span v-if="importing" class="spinner" aria-hidden="true" />
        {{ doiResult?.in_library ? '已在文献库' : importing ? '添加中…' : '添加到文献库' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.fetch {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 300px;
}

.fetch__tabs {
  display: inline-flex;
  align-self: flex-start;
  gap: 3px;
  padding: 3px;
  border: 1px solid var(--line-soft);
  border-radius: 9px;
  background: var(--surface-sunk);
}

.fetch__tab {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border-radius: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--ink-3);
  transition: background-color 0.14s ease, color 0.14s ease;
}

.fetch__tab:hover {
  color: var(--ink);
}

.fetch__tab.is-active {
  background: var(--surface-raised);
  color: var(--cinnabar-ink);
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.12);
}

.fetch__tab:focus-visible,
.fetch-link:focus-visible,
.fetch-card__link:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
  border-radius: 5px;
}

.fetch__pane {
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.fetch-search {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.fetch-search__input {
  position: relative;
  flex: 1 1 260px;
}

.fetch-search__icon {
  position: absolute;
  left: 11px;
  top: 50%;
  transform: translateY(-50%);
  color: var(--ink-4);
  pointer-events: none;
}

.fetch-search__input .input {
  width: 100%;
  padding-left: 34px;
}

.fetch-search__provider {
  width: 150px;
  flex: none;
}

.fetch__hint {
  margin: 0;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

.fetch__hint strong {
  font-weight: 600;
  color: var(--ink-2);
}

.fetch-alert {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: 0;
  padding: 8px 10px;
  border: 1px solid var(--line-soft);
  border-radius: 9px;
  background: var(--surface-sunk);
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-2);
}

.fetch-alert > svg {
  flex: none;
  margin-top: 2px;
}

.fetch-alert--error {
  border-color: rgba(178, 63, 43, 0.25);
  background: var(--danger-soft);
  color: var(--danger);
}

.fetch-results__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  font-size: 11.5px;
  color: var(--ink-3);
}

.fetch-link {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--cinnabar-ink);
}

.fetch-link:hover:not(:disabled) {
  text-decoration: underline;
  text-underline-offset: 2px;
}

.fetch-link:disabled {
  color: var(--ink-4);
  cursor: not-allowed;
}

.fetch-results {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 8px;
  max-height: 420px;
  overflow-y: auto;
}

.fetch-results:has(> .fetch-card--skeleton) {
  max-height: none;
  overflow: visible;
}

.fetch-card {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 11px 12px;
  border: 1px solid var(--line-soft);
  border-radius: 11px;
  background: var(--surface-raised);
  transition: border-color 0.14s ease, background-color 0.14s ease;
}

.fetch-card.is-selected {
  border-color: rgba(185, 74, 47, 0.45);
  background: var(--cinnabar-soft);
}

.fetch-card.is-disabled {
  background: var(--surface-sunk);
}

.fetch-card--skeleton {
  flex-direction: column;
  gap: 8px;
}

.fetch-card__check {
  flex: none;
  display: inline-flex;
  padding-top: 2px;
  cursor: pointer;
}

.fetch-card__check input {
  width: 15px;
  height: 15px;
  accent-color: var(--cinnabar);
  cursor: pointer;
}

.fetch-card__check input:disabled {
  cursor: not-allowed;
}

.fetch-card__main {
  flex: 1;
  min-width: 0;
}

.fetch-card__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.fetch-card__title {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 14.5px;
  font-weight: 600;
  line-height: 1.5;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.fetch-card__meta {
  margin: 2px 0 0;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
  overflow-wrap: anywhere;
}

.fetch-card__abstract {
  margin: 5px 0 0;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

.fetch-card__foot {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
  margin-top: 6px;
  font-size: 11px;
  color: var(--ink-3);
}

.fetch-card__key code,
.fetch-detail__row code {
  font-family: var(--font-mono);
  font-size: 11px;
  color: var(--cinnabar-ink);
  background: var(--surface-sunk);
  padding: 1px 4px;
  border-radius: 4px;
}

.fetch-card__link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: var(--ink-3);
  max-width: 100%;
  overflow-wrap: anywhere;
}

.fetch-card__link:hover {
  color: var(--cinnabar-ink);
  text-decoration: underline;
  text-underline-offset: 2px;
}

.fetch-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  padding: 1px 7px;
  border-radius: 999px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-3);
  white-space: nowrap;
}

.fetch-badge--done {
  border-color: rgba(42, 116, 86, 0.25);
  background: rgba(42, 116, 86, 0.08);
  color: #2a7456;
}

.fetch-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  padding: 28px 16px;
  border: 1px dashed var(--line-soft);
  border-radius: 11px;
}

.fetch-empty__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  margin-bottom: 8px;
  border-radius: 11px;
  background: var(--surface-sunk);
  color: var(--ink-3);
}

.fetch-empty__title {
  margin: 0 0 4px;
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
}

.fetch-empty__text {
  margin: 0;
  font-size: 12px;
  line-height: 1.65;
  color: var(--ink-3);
}

.fetch-guide {
  display: flex;
  gap: 10px;
  padding: 14px;
  border: 1px dashed var(--line-soft);
  border-radius: 11px;
  background: var(--surface-sunk);
}

.fetch-guide__icon {
  flex: none;
  color: var(--cinnabar-ink);
  margin-top: 1px;
}

.fetch-guide__title {
  margin: 0 0 3px;
  font-family: var(--font-serif);
  font-size: 14px;
  font-weight: 600;
  color: var(--ink);
}

.fetch-guide__text {
  margin: 0;
  font-size: 12px;
  line-height: 1.7;
  color: var(--ink-3);
}

.fetch-detail {
  padding: 14px;
  border: 1px solid var(--line-soft);
  border-radius: 11px;
  background: var(--surface-raised);
}

.fetch-detail__title {
  margin: 0;
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 650;
  line-height: 1.5;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.fetch-detail__grid {
  margin: 10px 0 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.fetch-detail__row {
  display: grid;
  grid-template-columns: 76px minmax(0, 1fr);
  gap: 10px;
  font-size: 12px;
  line-height: 1.65;
}

.fetch-detail__row dt {
  color: var(--ink-4);
}

.fetch-detail__row dd {
  margin: 0;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.fetch-detail__abstract {
  margin: 12px 0 0;
  padding-top: 10px;
  border-top: 1px solid var(--line-soft);
  font-size: 12px;
  line-height: 1.75;
  color: var(--ink-3);
}

@media (max-width: 640px) {
  .fetch-search__provider {
    width: 100%;
  }

  .fetch-card__head {
    flex-direction: column;
  }
}
</style>
