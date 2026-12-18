<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  ChartColumn,
  Coins,
  Cpu,
  FileText,
  MessageSquare,
  Plus,
  Sparkles,
} from 'lucide-vue-next'
import type { Overview } from '~/types/api'
import { toApiError } from '~/utils/http'
import {
  clampText,
  formatCost,
  formatNumber,
  formatPercent,
  formatRelative,
  formatTokens,
  formatWordCount,
  planLabel,
  providerLabel,
  stripMarkdown,
} from '~/utils/format'

useHead({ title: '工作台' })

const api = useApi()
const auth = useAuth()

const overview = ref<Overview | null>(null)
const loading = ref(true)
const error = ref('')
let requestSeq = 0

async function load(): Promise<void> {
  const seq = ++requestSeq
  loading.value = true
  error.value = ''
  try {
    const data = await api.get<Overview>('/overview', { silent: true })
    if (seq !== requestSeq) return
    overview.value = data
  } catch (err) {
    if (seq !== requestSeq) return
    overview.value = null
    error.value = toApiError(err).message
  } finally {
    if (seq === requestSeq) loading.value = false
  }
}

onMounted(load)

// Refetch whenever the active space changes (space switcher in the sidebar).
watch(
  () => auth.activeSpaceId,
  (next, prev) => {
    if (next == null || String(next) === String(prev)) return
    overview.value = null
    void load()
  },
)

const stats = computed(() => overview.value?.stats)
const plan = computed(() => overview.value?.plan)
const recentDocs = computed(() => overview.value?.recent_documents ?? [])
const recentRuns = computed(() => overview.value?.recent_runs ?? [])
const usageDaily = computed(() => overview.value?.usage_daily ?? [])
const provider = computed(() => overview.value?.provider)

const usedTokens = computed(() => Number(plan.value?.used_tokens ?? stats.value?.month_tokens ?? 0))
const monthlyTokens = computed(() => Number(plan.value?.monthly_tokens ?? 0))
const quotaPercent = computed(() =>
  monthlyTokens.value > 0 ? formatPercent(usedTokens.value, monthlyTokens.value) : 0,
)
const remainingTokens = computed(() =>
  monthlyTokens.value > 0 ? Math.max(0, monthlyTokens.value - usedTokens.value) : 0,
)

const recentRunCount = computed(() => usageDaily.value.reduce((sum, day) => sum + (Number(day.runs) || 0), 0))
const dailyAverage = computed(() => {
  const days = usageDaily.value.length || 14
  const total = usageDaily.value.reduce((sum, day) => sum + (Number(day.tokens ?? day.total_tokens) || 0), 0)
  return Math.round(total / days)
})

const docHint = computed(() => {
  const latest = recentDocs.value[0]
  if (latest) return `最近更新于 ${formatRelative(latest.updated_at)}`
  return '从第一份文档开始积累'
})

const kbHint = computed(() => {
  const count = stats.value?.knowledge_bases ?? 0
  return count > 0 ? '文献、笔记与网页，可被检索与引用' : '上传文献或记录笔记，建立知识库'
})

const costHint = computed(() => {
  if (provider.value?.demo_mode) return '演示模型不计费，正式模型按 token 单价结算'
  return '按模型单价估算，含本月全部 AI 调用'
})

function docExcerpt(excerpt: string | null | undefined): string {
  const cleaned = clampText(stripMarkdown(excerpt || ''), 110)
  return cleaned || '空白文档，等待你写下第一段。'
}
</script>

<template>
  <div class="page dashboard">
    <GreetingHero />

    <!-- Loading skeleton -->
    <template v-if="loading && !overview">
      <div class="dash-stats">
        <div v-for="n in 4" :key="n" class="card dash-skeleton-stat">
          <div class="skeleton skeleton-line" style="width: 42%" />
          <div class="skeleton skeleton-title" style="width: 58%; height: 30px; margin-top: 18px" />
          <div class="skeleton skeleton-line" style="width: 72%; margin-top: 14px" />
        </div>
      </div>
      <div class="dash-grid">
        <div class="card card-pad">
          <div class="skeleton skeleton-title" style="width: 30%" />
          <div v-for="n in 4" :key="n" class="dash-skeleton-row">
            <div class="skeleton" style="width: 34px; height: 34px; border-radius: 9px" />
            <div style="flex: 1">
              <div class="skeleton skeleton-line" style="width: 46%" />
              <div class="skeleton skeleton-line" style="width: 80%; margin-top: 8px" />
            </div>
          </div>
        </div>
        <div class="card card-pad">
          <div class="skeleton skeleton-title" style="width: 36%" />
          <div v-for="n in 4" :key="n" class="dash-skeleton-row">
            <div class="skeleton" style="width: 31px; height: 31px; border-radius: 9px" />
            <div style="flex: 1">
              <div class="skeleton skeleton-line" style="width: 58%" />
              <div class="skeleton skeleton-line" style="width: 42%; margin-top: 8px" />
            </div>
          </div>
        </div>
      </div>
      <div class="card card-pad dash-usage-skeleton">
        <div class="skeleton skeleton-title" style="width: 22%" />
        <div class="skeleton" style="height: 168px; margin-top: 22px; border-radius: 10px" />
      </div>
    </template>

    <!-- Error state with retry -->
    <div v-else-if="error && !overview" class="card dash-error">
      <ErrorState
        title="工作台数据没有加载出来"
        :message="error"
        :retrying="loading"
        @retry="load"
      />
    </div>

    <template v-else-if="overview && stats && plan">
      <!-- Stat cards -->
      <div class="dash-stats">
        <StatCard
          label="文档数"
          :value="formatNumber(stats.documents)"
          unit="篇"
          :icon="FileText"
          tone="cinnabar"
          to="/app/docs"
          :hint="docHint"
        />
        <StatCard
          label="知识库"
          :value="formatNumber(stats.knowledge_bases)"
          unit="个"
          :icon="BookOpen"
          tone="sage"
          to="/app/knowledge"
          :hint="kbHint"
        />
        <StatCard
          label="本月 tokens"
          :value="formatTokens(usedTokens)"
          :icon="ChartColumn"
          tone="gold"
          to="/app/usage"
          :progress="monthlyTokens > 0 ? quotaPercent : null"
          :progress-label="monthlyTokens > 0 ? `已用 ${quotaPercent}% · 月额度 ${formatTokens(monthlyTokens)}` : '未设置月额度'"
          :hint="monthlyTokens > 0 ? `剩余 ${formatTokens(remainingTokens)} tokens` : '本月已消耗的模型 tokens'"
        />
        <StatCard
          label="预估成本"
          :value="formatCost(stats.month_cost_micros)"
          :icon="Coins"
          tone="forest"
          to="/app/usage"
          :hint="costHint"
        />
      </div>

      <!-- Recent documents + recent runs -->
      <div class="dash-grid">
        <section class="card card-pad dash-docs" aria-labelledby="dash-docs-title">
          <div class="card-head">
            <div>
              <h2 id="dash-docs-title" class="card-title">最近文档</h2>
              <p class="card-subtitle">从上次停下的地方继续写</p>
            </div>
            <NuxtLink to="/app/docs" class="link-arrow">
              全部文档
              <ArrowRight :size="13" :stroke-width="1.8" aria-hidden="true" />
            </NuxtLink>
          </div>

          <ul v-if="recentDocs.length" class="doc-list">
            <li v-for="(doc, index) in recentDocs" :key="String(doc.id)">
              <NuxtLink :to="`/app/docs/${doc.id}`" class="doc-item">
                <span class="doc-item__index tabular" aria-hidden="true">{{ String(index + 1).padStart(2, '0') }}</span>
                <div class="doc-item__body">
                  <p class="doc-item__title">{{ doc.title || '未命名文档' }}</p>
                  <p class="doc-item__excerpt line-clamp-2">{{ docExcerpt(doc.excerpt) }}</p>
                </div>
                <div class="doc-item__meta">
                  <span class="tabular">{{ formatWordCount(doc.word_count) }}</span>
                  <span>{{ formatRelative(doc.updated_at) }}</span>
                </div>
                <ArrowUpRight class="doc-item__arrow" :size="16" :stroke-width="1.7" aria-hidden="true" />
              </NuxtLink>
            </li>
          </ul>
          <EmptyState
            v-else
            title="还没有文档"
            description="新建一份文档，或先建立知识库、把文献读成自己的知识，再回到这里写作。"
            :icon="FileText"
            compact
          >
            <NuxtLink to="/app/docs?new=1" class="btn btn-primary btn-sm">
              <Plus :size="14" :stroke-width="2" aria-hidden="true" />
              新建文档
            </NuxtLink>
            <NuxtLink to="/app/knowledge?new=1" class="btn btn-outline btn-sm">新建知识库</NuxtLink>
          </EmptyState>
        </section>

        <section class="card card-pad dash-runs" aria-labelledby="dash-runs-title">
          <div class="card-head">
            <div>
              <h2 id="dash-runs-title" class="card-title">最近运行</h2>
              <p class="card-subtitle">每一次 AI 调用的用量、耗时与状态</p>
            </div>
            <NuxtLink to="/app/usage" class="link-arrow">
              运行明细
              <ArrowRight :size="13" :stroke-width="1.8" aria-hidden="true" />
            </NuxtLink>
          </div>

          <RunList v-if="recentRuns.length" :runs="recentRuns" />
          <EmptyState
            v-else
            title="还没有运行记录"
            description="让研究助手回答一个文献问题，或在文档里请 AI 续写、润色一段文字，这里会记录每次调用的 token 与耗时。"
            :icon="Sparkles"
            compact
          >
            <NuxtLink to="/app/research" class="btn btn-outline btn-sm">
              <MessageSquare :size="14" :stroke-width="1.8" aria-hidden="true" />
              问问研究助手
            </NuxtLink>
          </EmptyState>
        </section>
      </div>

      <!-- Usage: quota + 14-day chart -->
      <section class="card card-pad dash-usage" aria-labelledby="dash-usage-title">
        <div class="card-head">
          <div>
            <h2 id="dash-usage-title" class="card-title">用量与配额</h2>
            <p class="card-subtitle">近 14 天的 token 消耗与本月额度使用情况</p>
          </div>
          <NuxtLink to="/app/usage" class="link-arrow">
            查看完整用量
            <ArrowRight :size="13" :stroke-width="1.8" aria-hidden="true" />
          </NuxtLink>
        </div>

        <div class="usage-grid">
          <div class="usage-plan">
            <div class="usage-plan__top">
              <span class="chip chip-gold">{{ planLabel(plan.name) }}</span>
              <span class="usage-plan__cycle">当前计费周期 · 本月</span>
            </div>

            <div class="usage-plan__numbers">
              <span class="usage-plan__used tabular">{{ formatTokens(usedTokens) }}</span>
              <span class="usage-plan__of">
                / {{ monthlyTokens > 0 ? formatTokens(monthlyTokens) : '—' }} tokens
              </span>
            </div>

            <div
              class="progress progress-lg"
              role="progressbar"
              aria-label="本月 token 额度使用进度"
              aria-valuemin="0"
              aria-valuemax="100"
              :aria-valuenow="monthlyTokens > 0 ? quotaPercent : 0"
            >
              <div
                class="progress-bar"
                :class="{ 'is-high': quotaPercent >= 80 && quotaPercent < 100, 'is-full': quotaPercent >= 100 }"
                :style="{ width: `${monthlyTokens > 0 ? quotaPercent : 0}%` }"
              />
            </div>

            <div class="usage-plan__meta">
              <span>已用 {{ monthlyTokens > 0 ? quotaPercent : 0 }}%</span>
              <span v-if="monthlyTokens > 0">剩余 {{ formatTokens(remainingTokens) }} tokens</span>
              <span v-else>未设置月额度</span>
            </div>

            <div class="usage-plan__mini">
              <div class="usage-plan__mini-item">
                <span class="usage-plan__mini-label">近 14 天运行</span>
                <span class="usage-plan__mini-value tabular">{{ formatNumber(recentRunCount) }} 次</span>
              </div>
              <div class="usage-plan__mini-item">
                <span class="usage-plan__mini-label">日均 tokens</span>
                <span class="usage-plan__mini-value tabular">{{ formatTokens(dailyAverage) }}</span>
              </div>
              <div class="usage-plan__mini-item">
                <span class="usage-plan__mini-label">本月预估成本</span>
                <span class="usage-plan__mini-value tabular">{{ formatCost(stats.month_cost_micros) }}</span>
              </div>
            </div>

            <p class="usage-plan__note">
              {{ provider?.demo_mode ? '演示模式：当前由内置演示模型生成内容，token 会正常计量，费用为 $0。' : '额度按自然月重置；达到上限后，AI 调用会在开始前被拒绝。' }}
            </p>
          </div>

          <div class="usage-chart">
            <UsageBarChart
              :points="usageDaily"
              :height="172"
              empty-text="这 14 天还没有用量记录，去问问研究助手吧。"
            />
          </div>
        </div>
      </section>

      <!-- Runtime environment strip -->
      <div v-if="provider" class="env-strip">
        <span class="env-strip__label">
          <Cpu :size="14" :stroke-width="1.7" aria-hidden="true" />
          运行环境
        </span>
        <span class="env-strip__item">
          LLM
          <strong>{{ providerLabel(provider.llm, 'llm') }}</strong>
        </span>
        <span class="env-strip__item">
          向量
          <strong>{{ providerLabel(provider.embed, 'embed') }}</strong>
        </span>
        <span class="env-strip__item">
          检索
          <strong>{{ providerLabel(provider.search, 'search') }}</strong>
        </span>
        <span v-if="provider.demo_mode" class="chip chip-gold env-strip__chip">
          <span class="env-strip__dot" aria-hidden="true" />
          演示模式
        </span>
        <NuxtLink to="/app/settings" class="link-arrow env-strip__link">
          运行环境详情
          <ArrowRight :size="13" :stroke-width="1.8" aria-hidden="true" />
        </NuxtLink>
      </div>
    </template>
  </div>
</template>

<style scoped>
.dashboard {
  padding-top: 30px;
}

/* ---------- Stats ---------- */
.dash-stats {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  margin-bottom: 18px;
}

/* ---------- Main grid ---------- */
.dash-grid {
  display: grid;
  grid-template-columns: minmax(0, 1.45fr) minmax(0, 1fr);
  gap: 18px;
  margin-bottom: 18px;
  align-items: start;
}

.dash-docs,
.dash-runs {
  min-height: 320px;
}

/* ---------- Documents ---------- */
.doc-list {
  display: flex;
  flex-direction: column;
  margin: 0 -8px;
}

.doc-list li + li {
  border-top: 1px solid var(--line-soft);
}

.doc-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px 8px;
  border-radius: 10px;
  transition: background-color 0.16s ease;
  min-width: 0;
}

.doc-item:hover {
  background: rgba(34, 32, 27, 0.032);
}

.doc-item:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: -2px;
}

.doc-item__index {
  flex: none;
  width: 22px;
  font-family: var(--font-serif);
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.05em;
  color: var(--ink-5);
  transition: color 0.16s ease;
}

.doc-item:hover .doc-item__index {
  color: var(--cinnabar);
}

.doc-item__body {
  flex: 1;
  min-width: 0;
}

.doc-item__title {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--ink);
  line-height: 1.45;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  transition: color 0.16s ease;
}

.doc-item:hover .doc-item__title {
  color: var(--cinnabar-ink);
}

.doc-item__excerpt {
  margin-top: 3px;
  font-size: 12px;
  line-height: 1.6;
  color: var(--ink-3);
}

.doc-item__meta {
  flex: none;
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 2px;
  font-size: 10.5px;
  color: var(--ink-3);
  white-space: nowrap;
  text-align: right;
}

.doc-item__meta span:first-child {
  color: var(--ink-4);
}

.doc-item__arrow {
  flex: none;
  color: var(--ink-5);
  transition: color 0.16s ease, transform 0.16s ease;
}

.doc-item:hover .doc-item__arrow {
  color: var(--cinnabar);
  transform: translate(1px, -1px);
}

/* ---------- Usage ---------- */
.dash-usage {
  margin-bottom: 14px;
}

.usage-grid {
  display: grid;
  grid-template-columns: minmax(0, 0.86fr) minmax(0, 1.24fr);
  gap: 30px;
  align-items: stretch;
}

.usage-plan {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding-right: 26px;
  border-right: 1px solid var(--line-soft);
}

.usage-plan__top {
  display: flex;
  align-items: center;
  gap: 9px;
  flex-wrap: wrap;
}

.usage-plan__cycle {
  font-size: 10.5px;
  letter-spacing: 0.04em;
  color: var(--ink-4);
}

.usage-plan__numbers {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 16px;
}

.usage-plan__used {
  font-family: var(--font-serif);
  font-size: 33px;
  font-weight: 600;
  line-height: 1.15;
  letter-spacing: 0.01em;
  color: var(--ink);
}

.usage-plan__of {
  font-size: 11.5px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.usage-plan .progress {
  margin-top: 13px;
}

.usage-plan__meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-top: 7px;
  font-size: 11px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.usage-plan__mini {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 10px;
  margin-top: 17px;
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
}

.usage-plan__mini-item {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}

.usage-plan__mini-label {
  font-size: 10px;
  letter-spacing: 0.05em;
  color: var(--ink-4);
  white-space: nowrap;
}

.usage-plan__mini-value {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
  color: var(--ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.usage-plan__note {
  margin-top: auto;
  padding-top: 16px;
  font-size: 10.5px;
  line-height: 1.65;
  color: var(--ink-4);
}

.usage-chart {
  min-width: 0;
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
}

/* ---------- Env strip ---------- */
.env-strip {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 18px;
  padding: 11px 16px;
  border: 1px solid var(--line);
  border-radius: 12px;
  background: rgba(251, 249, 244, 0.55);
  font-size: 11.5px;
  color: var(--ink-3);
}

.env-strip__label {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 10px;
  font-weight: 600;
  letter-spacing: 0.14em;
  color: var(--ink-3);
  text-transform: uppercase;
}

.env-strip__label svg {
  color: var(--gold-deep);
}

.env-strip__item strong {
  margin-left: 4px;
  font-weight: 550;
  color: var(--ink-2);
}

.env-strip__chip {
  height: 22px;
  font-size: 10.5px;
}

.env-strip__dot {
  width: 5px;
  height: 5px;
  border-radius: 50%;
  background: var(--gold);
}

.env-strip__link {
  margin-left: auto;
  font-size: 11.5px;
}

/* ---------- Skeleton ---------- */
.dash-skeleton-stat {
  padding: 20px 18px;
  min-height: 128px;
}

.dash-skeleton-row {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 13px 0;
}

.dash-usage-skeleton {
  margin-bottom: 14px;
}

.dash-error {
  padding: 8px;
}

/* ---------- Responsive ---------- */
@media (max-width: 1180px) {
  .dash-grid {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }

  .usage-grid {
    gap: 22px;
  }

  .usage-plan {
    padding-right: 20px;
  }
}

@media (max-width: 1024px) {
  .dash-stats {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .dash-grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .dash-docs,
  .dash-runs {
    min-height: 0;
  }

  .usage-grid {
    grid-template-columns: minmax(0, 1fr);
    gap: 22px;
  }

  .usage-plan {
    padding-right: 0;
    padding-bottom: 20px;
    border-right: 0;
    border-bottom: 1px solid var(--line-soft);
  }

  .usage-plan__note {
    margin-top: 0;
  }
}

@media (max-width: 768px) {
  .dashboard {
    padding-top: 20px;
  }

  .dash-stats {
    gap: 10px;
    margin-bottom: 14px;
  }

  .dash-grid {
    gap: 14px;
    margin-bottom: 14px;
  }

  .doc-item {
    gap: 8px;
    padding: 11px 6px;
    align-items: flex-start;
  }

  .doc-item__index {
    display: none;
  }

  .doc-item__meta {
    flex-direction: column;
    align-items: flex-end;
    font-size: 10px;
    padding-top: 3px;
  }

  .doc-item__arrow {
    display: none;
  }

  .doc-item__excerpt {
    -webkit-line-clamp: 1;
    line-clamp: 1;
  }

  .usage-plan__used {
    font-size: 28px;
  }

  .usage-plan__mini {
    gap: 6px;
  }

  .usage-plan__mini-value {
    font-size: 13.5px;
  }

  .env-strip {
    gap: 7px 12px;
    padding: 10px 12px;
  }

  .env-strip__link {
    margin-left: 0;
  }
}
</style>
