<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { AlertCircle, Database, ExternalLink, RotateCw, Search, Zap } from 'lucide-vue-next'
import type { Id, RetrievedChunk } from '~/types/api'
import type { RetrieveResult } from '~/types/research'
import {
  DEFAULT_RETRIEVE_TOP_K,
  RETRIEVE_TOP_K_OPTIONS,
  describeActionError,
  formatScore,
  safeHttpUrl,
  scorePercent,
} from '~/utils/research'
import { formatLatency } from '~/utils/format'

const props = defineProps<{
  kbId: Id
  readyCount?: number
}>()

const api = useApi()

const query = ref('')
const topK = ref<number>(DEFAULT_RETRIEVE_TOP_K)
const searching = ref(false)
const error = ref('')
const result = ref<RetrieveResult | null>(null)
const submittedQuery = ref('')
const queryInput = ref<HTMLInputElement | null>(null)

const noReadySources = computed(() => (props.readyCount ?? 0) <= 0)
const chunks = computed<RetrievedChunk[]>(() => result.value?.chunks ?? [])
const latencyLabel = computed(() => {
  const ms = Number(result.value?.latency_ms)
  if (!Number.isFinite(ms)) return '—'
  if (ms <= 0) return '不足 1 ms'
  return formatLatency(ms)
})

watch(
  () => props.kbId,
  () => {
    result.value = null
    error.value = ''
    submittedQuery.value = ''
  },
)

async function runRetrieve(): Promise<void> {
  if (searching.value) return
  const q = query.value.trim()
  if (!q) {
    error.value = '请输入要检索的问题。'
    queryInput.value?.focus()
    return
  }
  searching.value = true
  error.value = ''
  result.value = null
  try {
    const data = await api.post<RetrieveResult>(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/retrieve`,
      { query: q, top_k: topK.value },
      { silent: true },
    )
    result.value = data
    submittedQuery.value = q
  } catch (err) {
    error.value = describeActionError(err, '检索失败，请稍后重试。')
  } finally {
    searching.value = false
  }
}
</script>

<template>
  <section class="card tester-card" aria-labelledby="tester-title">
    <header class="tester-head">
      <div>
        <p class="eyebrow no-rule">Retrieval Test</p>
        <h2 id="tester-title" class="tester-title serif">问一问知识库</h2>
        <p class="tester-sub">
          输入一个研究问题，看看知识库实际召回了哪些片段、来自哪里、相似度如何。这能帮你确认文献是否已经正确入库。
        </p>
      </div>
      <span class="tester-badge" aria-hidden="true">
        <Database :size="15" :stroke-width="1.7" />
        RAG
      </span>
    </header>

    <form class="tester-form" novalidate @submit.prevent="runRetrieve">
      <div class="tester-form__field">
        <label class="label" for="kb-retrieve-query">检索问题</label>
        <input
          id="kb-retrieve-query"
          ref="queryInput"
          v-model="query"
          class="input"
          type="text"
          name="retrieve-query"
          autocomplete="off"
          placeholder="例如：这篇文献使用了哪些研究方法？"
          :aria-invalid="Boolean(error) && !query.trim()"
          aria-describedby="kb-retrieve-hint"
          @input="error = ''"
        />
      </div>
      <div class="tester-form__topk">
        <label class="label" for="kb-retrieve-topk">召回数量</label>
        <select id="kb-retrieve-topk" v-model.number="topK" class="select" name="top-k">
          <option v-for="n in RETRIEVE_TOP_K_OPTIONS" :key="n" :value="n">{{ n }} 个片段</option>
        </select>
      </div>
      <button type="submit" class="btn btn-primary tester-submit" :disabled="searching">
        <span v-if="searching" class="spinner" aria-hidden="true" />
        <Search v-else :size="15" :stroke-width="1.9" aria-hidden="true" />
        {{ searching ? '检索中…' : '开始检索' }}
      </button>
    </form>

    <p id="kb-retrieve-hint" class="tester-hint">
      检索只读取已就绪的来源；结果按相似度排序，分数为向量余弦相似度（保留两位小数）。
    </p>

    <div v-if="noReadySources" class="alert alert-warn tester-warn" role="status">
      <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
      <span>当前知识库还没有已就绪的来源，检索可能返回空结果。请先添加来源并等待解析完成。</span>
    </div>

    <div v-if="error" class="alert alert-error tester-error" role="alert">
      <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
      <span>{{ error }}</span>
    </div>

    <div v-if="searching" class="tester-loading" aria-hidden="true">
      <div class="skeleton skeleton-line tester-loading__line" style="width: 42%" />
      <div v-for="n in 3" :key="n" class="tester-skeleton">
        <div class="skeleton skeleton-line" style="width: 34%" />
        <div class="skeleton skeleton-line" style="width: 92%" />
        <div class="skeleton skeleton-line" style="width: 78%" />
      </div>
      <p class="sr-only" role="status">正在检索知识库…</p>
    </div>

    <div v-else-if="result" class="tester-results">
      <div class="tester-results__bar">
        <p class="tester-results__summary">
          检索「<span class="tester-results__q">{{ submittedQuery }}</span>」
          <span class="tester-results__dot" aria-hidden="true">·</span>
          召回 <strong class="tabular">{{ chunks.length }}</strong> 个片段
          <span class="tester-results__dot" aria-hidden="true">·</span>
          耗时 <strong class="tabular">{{ latencyLabel }}</strong>
        </p>
        <span class="chip tester-cache" :class="result.cache_hit ? 'chip-gold' : 'chip-plain'">
          <Zap v-if="result.cache_hit" :size="12" :stroke-width="1.9" aria-hidden="true" />
          {{ result.cache_hit ? '命中缓存' : '实时召回' }}
        </span>
      </div>

      <div v-if="chunks.length === 0" class="tester-empty">
        <span class="tester-empty__icon" aria-hidden="true"><Search :size="20" :stroke-width="1.6" /></span>
        <p class="tester-empty__title serif">没有检索到相关片段</p>
        <p class="tester-empty__text">
          {{
            noReadySources
              ? '知识库中暂无已就绪的来源。等待解析完成，或换一种问法后再试。'
              : '换一种更具体的问法，或确认相关文献已解析完成、内容确实覆盖这个问题。'
          }}
        </p>
      </div>

      <ol v-else class="hit-list" aria-label="检索结果">
        <li v-for="(chunk, index) in chunks" :key="chunk.chunk_id || `${chunk.source_id}-${chunk.ordinal}-${index}`" class="hit">
          <header class="hit__head">
            <span class="hit__rank tabular" aria-hidden="true">{{ String(index + 1).padStart(2, '0') }}</span>
            <div class="hit__source">
              <p class="hit__title">{{ chunk.source_title || '未命名来源' }}</p>
              <p class="hit__meta">
                <span>第 {{ chunk.ordinal }} 段</span>
                <a
                  v-if="safeHttpUrl(chunk.url)"
                  :href="safeHttpUrl(chunk.url) ?? undefined"
                  class="hit__link"
                  target="_blank"
                  rel="noopener noreferrer"
                >
                  查看来源
                  <ExternalLink :size="11" :stroke-width="1.8" aria-hidden="true" />
                </a>
              </p>
            </div>
            <div class="hit__score" :title="`相似度分数 ${formatScore(chunk.score)}`">
              <span class="hit__score-label">相关度</span>
              <span class="hit__score-value tabular">{{ formatScore(chunk.score) }}</span>
            </div>
          </header>
          <div class="hit__meter" aria-hidden="true">
            <span class="hit__meter-fill" :style="{ width: `${scorePercent(chunk.score)}%` }" />
          </div>
          <p class="hit__content">{{ chunk.content }}</p>
        </li>
      </ol>
    </div>

    <div v-else-if="!error" class="tester-idle">
      <span class="tester-idle__icon" aria-hidden="true"><RotateCw :size="16" :stroke-width="1.7" /></span>
      <p>还没有检索。输入问题后点击「开始检索」，即可查看召回片段与相似度分数。</p>
    </div>
  </section>
</template>

<style scoped>
.tester-card {
  padding: 22px;
  border-radius: var(--r-lg);
  min-width: 0;
}

.tester-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  margin-bottom: 16px;
}

.tester-title {
  margin-top: 4px;
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.tester-sub {
  margin-top: 6px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-3);
  max-width: 560px;
}

.tester-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: none;
  height: 26px;
  padding: 0 10px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 600;
  letter-spacing: 0.08em;
  color: var(--on-forest-soft);
  background: var(--forest);
}

.tester-form {
  display: flex;
  align-items: flex-end;
  gap: 10px;
  flex-wrap: wrap;
}

.tester-form__field {
  flex: 1 1 280px;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.tester-form__topk {
  flex: none;
  width: 132px;
  display: flex;
  flex-direction: column;
  gap: 7px;
}

.tester-submit {
  flex: none;
  height: 42px;
  min-width: 118px;
}

.tester-hint {
  margin-top: 10px;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-4);
}

.tester-warn,
.tester-error {
  margin-top: 12px;
}

.tester-loading {
  margin-top: 18px;
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.tester-loading__line {
  width: 42%;
}

.tester-skeleton {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 14px;
  border-radius: 12px;
  border: 1px solid var(--line-soft);
  background: var(--surface-raised);
}

.tester-results {
  margin-top: 18px;
  padding-top: 16px;
  border-top: 1px solid var(--line-soft);
}

.tester-results__bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.tester-results__summary {
  font-size: 12.5px;
  color: var(--ink-2);
  line-height: 1.6;
  overflow-wrap: anywhere;
}

.tester-results__q {
  font-weight: 600;
  color: var(--ink);
}

.tester-results__dot {
  margin: 0 4px;
  color: var(--ink-5);
}

.tester-results__summary strong {
  color: var(--ink);
  font-weight: 600;
}

.tester-cache {
  flex: none;
}

.tester-empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 28px 16px 20px;
  text-align: center;
}

.tester-empty__icon,
.tester-idle__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 12px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.tester-empty__title {
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
}

.tester-empty__text {
  max-width: 360px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-3);
}

.tester-idle {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 16px;
  padding: 12px 14px;
  border-radius: 11px;
  background: var(--surface-sunk);
  border: 1px dashed var(--line);
  font-size: 12.5px;
  color: var(--ink-3);
  line-height: 1.6;
}

.tester-idle__icon {
  flex: none;
  width: 32px;
  height: 32px;
  border-radius: 9px;
  background: var(--surface-raised);
  border-color: var(--line);
  color: var(--ink-3);
}

.hit-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.hit {
  padding: 14px 16px;
  border-radius: 12px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  transition: border-color 0.16s ease, box-shadow 0.16s ease;
}

.hit:hover {
  border-color: var(--line-strong);
  box-shadow: var(--shadow-sm);
}

.hit__head {
  display: flex;
  align-items: flex-start;
  gap: 10px;
}

.hit__rank {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 8px;
  background: var(--forest);
  color: var(--on-forest);
  font-size: 11.5px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.hit__source {
  flex: 1;
  min-width: 0;
}

.hit__title {
  font-family: var(--font-serif);
  font-size: 14.5px;
  font-weight: 600;
  line-height: 1.45;
  color: var(--ink);
  overflow-wrap: anywhere;
}

.hit__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-3);
}

.hit__link {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: var(--gold-deep);
}

.hit__link:hover {
  color: var(--cinnabar-ink);
}

.hit__score {
  flex: none;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 1px;
  padding-left: 8px;
}

.hit__score-label {
  font-size: 10px;
  letter-spacing: 0.12em;
  color: var(--ink-4);
}

.hit__score-value {
  font-size: 15px;
  font-weight: 600;
  color: var(--cinnabar-ink);
  line-height: 1.2;
}

.hit__meter {
  height: 3px;
  margin: 10px 0 10px 38px;
  border-radius: 999px;
  background: rgba(34, 32, 27, 0.07);
  overflow: hidden;
}

.hit__meter-fill {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: linear-gradient(90deg, var(--gold), var(--cinnabar));
}

.hit__content {
  margin-left: 38px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-2);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  display: -webkit-box;
  -webkit-line-clamp: 6;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

@media (max-width: 640px) {
  .tester-card {
    padding: 16px;
  }

  .tester-form__topk {
    width: 110px;
  }

  .tester-submit {
    flex: 1 1 100%;
  }

  .hit__content,
  .hit__meter {
    margin-left: 0;
  }

  .tester-idle {
    align-items: flex-start;
  }
}
</style>
