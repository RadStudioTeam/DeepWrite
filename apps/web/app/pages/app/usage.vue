<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import {
  ArrowRight,
  ChevronLeft,
  ChevronRight,
  CircleAlert,
  Clock,
  Coins,
  Gauge,
  Layers,
  MessageSquare,
  PenLine,
  RotateCw,
  TriangleAlert,
} from 'lucide-vue-next'
import type { Component } from 'vue'
import type { RunDetail, RunListResult, RunSummary, UsageSummary } from '~/types/api'
import { toApiError } from '~/utils/http'
import {
  addDays,
  formatCost,
  formatCostExact,
  formatDateTime,
  formatLatency,
  formatNumber,
  formatPercent,
  formatRelative,
  formatTimestamp,
  formatTokens,
  planLabel,
  runKindLabel,
  runStatusLabel,
  runStatusTone,
  toDateKey,
} from '~/utils/format'

useHead({ title: '用量与计费' })

const api = useApi()
const auth = useAuth()

/* ------------------------------ Range ------------------------------ */
const RANGES = [
  { days: 7, label: '近 7 天' },
  { days: 14, label: '近 14 天' },
  { days: 30, label: '近 30 天' },
] as const
const rangeDays = ref<number>(14)

const today = new Date()
const dateTo = computed(() => toDateKey(today))
const dateFrom = computed(() => toDateKey(addDays(today, -(rangeDays.value - 1))))

/* ------------------------------ Summary ------------------------------ */
const summary = ref<UsageSummary | null>(null)
const summaryLoading = ref(true)
const summaryError = ref('')
let summarySeq = 0

async function loadSummary(): Promise<void> {
  const seq = ++summarySeq
  summaryLoading.value = true
  summaryError.value = ''
  try {
    const data = await api.get<UsageSummary>('/usage/summary', {
      query: { from: dateFrom.value, to: dateTo.value },
      silent: true,
    })
    if (seq !== summarySeq) return
    summary.value = data
  } catch (err) {
    if (seq !== summarySeq) return
    summary.value = null
    summaryError.value = toApiError(err).message
  } finally {
    if (seq === summarySeq) summaryLoading.value = false
  }
}

function setRange(days: number): void {
  if (rangeDays.value === days) return
  rangeDays.value = days
  void loadSummary()
}

/* ------------------------------ Runs ------------------------------ */
const PAGE_SIZE = 10
const KIND_FILTERS = [
  { value: 'all', label: '全部' },
  { value: 'compose', label: '辅助写作' },
  { value: 'chat', label: '研究对话' },
  { value: 'ingest', label: '知识入库' },
] as const
const kindFilter = ref<string>('all')
const runs = ref<RunSummary[]>([])
const runsTotal = ref(0)
const runsOffset = ref(0)
const runsLoading = ref(true)
const runsError = ref('')
let runsSeq = 0

async function loadRuns(): Promise<void> {
  const seq = ++runsSeq
  runsLoading.value = true
  runsError.value = ''
  try {
    const data = await api.get<RunListResult>('/runs', {
      query: {
        limit: PAGE_SIZE,
        offset: runsOffset.value,
        kind: kindFilter.value === 'all' ? undefined : kindFilter.value,
      },
      silent: true,
    })
    if (seq !== runsSeq) return
    runs.value = data?.items ?? []
    runsTotal.value = Number(data?.total ?? runs.value.length)
  } catch (err) {
    if (seq !== runsSeq) return
    runs.value = []
    runsError.value = toApiError(err).message
  } finally {
    if (seq === runsSeq) runsLoading.value = false
  }
}

function setKind(kind: string): void {
  if (kindFilter.value === kind) return
  kindFilter.value = kind
  runsOffset.value = 0
  void loadRuns()
}

function goPage(delta: number): void {
  const next = runsOffset.value + delta * PAGE_SIZE
  if (next < 0 || next >= runsTotal.value) return
  runsOffset.value = next
  void loadRuns()
}

const page = computed(() => Math.floor(runsOffset.value / PAGE_SIZE) + 1)
const pageCount = computed(() => Math.max(1, Math.ceil(runsTotal.value / PAGE_SIZE)))
const rangeStart = computed(() => (runsTotal.value === 0 ? 0 : runsOffset.value + 1))
const rangeEnd = computed(() => Math.min(runsTotal.value, runsOffset.value + runs.value.length))

/* ------------------------------ Derived summary ------------------------------ */
const plan = computed(() => summary.value?.plan ?? null)
const quotaUsed = computed(() => Number(plan.value?.used_tokens ?? 0))
const quotaLimit = computed(() => Number(plan.value?.monthly_tokens ?? 0))
const quotaPercent = computed(() =>
  quotaLimit.value > 0 ? formatPercent(quotaUsed.value, quotaLimit.value) : 0,
)
const quotaRemaining = computed(() => {
  if (plan.value?.remaining_tokens != null) return Math.max(0, Number(plan.value.remaining_tokens))
  return Math.max(0, quotaLimit.value - quotaUsed.value)
})
const dailyPoints = computed(() => summary.value?.daily ?? [])

function refreshAll(): void {
  void loadSummary()
  void loadRuns()
}

/* ------------------------------ Run detail modal ------------------------------ */
const detailOpen = ref(false)
const detailRun = ref<RunDetail | RunSummary | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
let detailSeq = 0

const ICONS: Record<string, Component> = {
  compose: PenLine,
  chat: MessageSquare,
  embedding: Layers,
  ingest: Clock,
}

function runIcon(kind: string): Component {
  return ICONS[kind] ?? PenLine
}

async function openRun(run: RunSummary): Promise<void> {
  detailRun.value = run
  detailError.value = ''
  detailOpen.value = true
  const seq = ++detailSeq
  detailLoading.value = true
  try {
    const detail = await api.get<RunDetail>(`/runs/${encodeURIComponent(String(run.id))}`, { silent: true })
    if (seq !== detailSeq) return
    if (detail) detailRun.value = { ...run, ...detail }
  } catch (err) {
    if (seq !== detailSeq) return
    detailError.value = toApiError(err).message
  } finally {
    if (seq === detailSeq) detailLoading.value = false
  }
}

function closeDetail(open: boolean): void {
  detailOpen.value = open
  if (!open) {
    detailSeq++
    detailLoading.value = false
  }
}

function traceSpans(): Array<{ name: string; duration: number | null; detail: string }> {
  const raw = (detailRun.value as RunDetail | null)?.trace
  if (!Array.isArray(raw)) return []
  return raw.map((span) => {
    const record = span as Record<string, unknown>
    const name =
      (typeof record.name === 'string' && record.name) ||
      (typeof record.span === 'string' && record.span) ||
      (typeof record.operation === 'string' && record.operation) ||
      'span'
    const duration =
      typeof record.duration_ms === 'number'
        ? record.duration_ms
        : typeof record.duration === 'number'
          ? record.duration
          : null
    let detail = ''
    if (record.attributes && typeof record.attributes === 'object') {
      try {
        detail = Object.entries(record.attributes as Record<string, unknown>)
          .slice(0, 3)
          .map(([key, value]) => `${key}: ${typeof value === 'string' ? value : JSON.stringify(value)}`)
          .join(' · ')
      } catch {
        detail = ''
      }
    }
    return { name, duration, detail }
  })
}

/* ------------------------------ Lifecycle ------------------------------ */
onMounted(() => {
  void loadSummary()
  void loadRuns()
})

watch(
  () => auth.activeSpaceId,
  (next, prev) => {
    if (next == null || String(next) === String(prev)) return
    runsOffset.value = 0
    detailOpen.value = false
    void loadSummary()
    void loadRuns()
  },
)
</script>

<template>
  <div class="page usage-page">
    <header class="usage-head">
      <div>
        <p class="eyebrow">用量 · Usage</p>
        <h1 class="usage-head__title">每一笔消耗，都有迹可循<span class="usage-head__period">。</span></h1>
        <p class="usage-head__sub">
          查看本月额度、每日 token 趋势，以及每一次 AI 运行的用量、耗时与成本。用量按空间独立计量。
        </p>
      </div>
      <div class="usage-head__range" role="group" aria-label="统计区间">
        <button
          v-for="item in RANGES"
          :key="item.days"
          type="button"
          class="range-btn"
          :class="{ 'is-active': rangeDays === item.days }"
          :aria-pressed="rangeDays === item.days"
          @click="setRange(item.days)"
        >
          {{ item.label }}
        </button>
      </div>
    </header>

    <!-- Plan / quota card -->
    <section class="card card-pad usage-plan-card" aria-labelledby="usage-plan-title">
      <div class="usage-plan-card__main">
        <div class="usage-plan-card__top">
          <span class="chip chip-gold">{{ planLabel(plan?.name) }}</span>
          <h2 id="usage-plan-title" class="usage-plan-card__title">本月额度</h2>
          <span class="usage-plan-card__cycle">按自然月重置</span>
        </div>

        <template v-if="summaryLoading && !summary">
          <div class="skeleton skeleton-title" style="width: 40%; height: 34px; margin-top: 18px" />
          <div class="skeleton" style="height: 9px; margin-top: 18px; border-radius: 999px" />
          <div class="skeleton skeleton-line" style="width: 60%; margin-top: 12px" />
        </template>
        <template v-else-if="summary">
          <div class="usage-plan-card__numbers">
            <span class="usage-plan-card__used tabular">{{ formatTokens(quotaUsed) }}</span>
            <span class="usage-plan-card__of">/ {{ quotaLimit > 0 ? formatTokens(quotaLimit) : '—' }} tokens</span>
          </div>
          <div
            class="progress progress-lg usage-plan-card__progress"
            role="progressbar"
            aria-label="本月 token 额度使用进度"
            aria-valuemin="0"
            aria-valuemax="100"
            :aria-valuenow="quotaLimit > 0 ? quotaPercent : 0"
          >
            <div
              class="progress-bar"
              :class="{ 'is-high': quotaPercent >= 80 && quotaPercent < 100, 'is-full': quotaPercent >= 100 }"
              :style="{ width: `${quotaLimit > 0 ? quotaPercent : 0}%` }"
            />
          </div>
          <div class="usage-plan-card__meta">
            <span>已用 {{ quotaLimit > 0 ? quotaPercent : 0 }}%</span>
            <span v-if="quotaLimit > 0">剩余 {{ formatTokens(quotaRemaining) }} tokens</span>
            <span v-else>当前套餐未设置 token 月度上限</span>
          </div>
          <p v-if="quotaPercent >= 100" class="alert alert-error usage-plan-card__alert">
            <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
            本月额度已用完，新的 AI 调用会被拒绝。下个自然月将自动重置。
          </p>
          <p v-else-if="quotaPercent >= 80" class="alert alert-warn usage-plan-card__alert">
            <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
            本月额度已使用 {{ quotaPercent }}%，请注意控制长文本与高频调用。
          </p>
        </template>
        <div v-else-if="summaryError" class="usage-inline-error">
          <span>{{ summaryError }}</span>
          <button type="button" class="btn btn-outline btn-sm" :disabled="summaryLoading" @click="loadSummary">
            <RotateCw :size="13" :stroke-width="1.9" aria-hidden="true" />
            重试
          </button>
        </div>
        <template v-else>
          <p class="muted">暂无额度信息。</p>
        </template>
      </div>

      <div class="usage-plan-card__side">
        <div class="side-stat">
          <span class="side-stat__label">当前套餐</span>
          <span class="side-stat__value side-stat__value--serif">{{ planLabel(plan?.name) }}</span>
        </div>
        <div class="side-stat">
          <span class="side-stat__label">本月已用</span>
          <span class="side-stat__value tabular">{{ formatTokens(quotaUsed) }} <small>tokens</small></span>
        </div>
        <div class="side-stat">
          <span class="side-stat__label">剩余额度</span>
          <span class="side-stat__value tabular">{{ formatTokens(quotaRemaining) }} <small>tokens</small></span>
        </div>
        <p class="usage-plan-card__note">额度在每次 AI 调用前校验，调用完成后计量；长文本生成可能略有超出。</p>
      </div>
    </section>

    <!-- Range totals -->
    <div class="usage-metrics">
      <div class="card usage-metric">
        <span class="usage-metric__label">区间总 tokens</span>
        <template v-if="summaryLoading && !summary">
          <div class="skeleton skeleton-title" style="width: 55%; height: 28px; margin-top: 12px" />
        </template>
        <span v-else class="usage-metric__value tabular">{{ formatTokens(summary?.total_tokens) }}</span>
        <span class="usage-metric__hint">{{ dateFrom }} 至 {{ dateTo }}</span>
      </div>
      <div class="card usage-metric">
        <span class="usage-metric__label">输入 / 输出</span>
        <template v-if="summaryLoading && !summary">
          <div class="skeleton skeleton-title" style="width: 55%; height: 28px; margin-top: 12px" />
        </template>
        <span v-else class="usage-metric__value tabular">
          {{ formatTokens(summary?.prompt_tokens) }}
          <span class="usage-metric__slash">/</span>
          {{ formatTokens(summary?.completion_tokens) }}
        </span>
        <span class="usage-metric__hint">prompt tokens / completion tokens</span>
      </div>
      <div class="card usage-metric">
        <span class="usage-metric__label">运行次数</span>
        <template v-if="summaryLoading && !summary">
          <div class="skeleton skeleton-title" style="width: 40%; height: 28px; margin-top: 12px" />
        </template>
        <span v-else class="usage-metric__value tabular">{{ formatNumber(summary?.runs) }} <small>次</small></span>
        <span class="usage-metric__hint">不含向量化计量记录</span>
      </div>
      <div class="card usage-metric">
        <span class="usage-metric__label">区间预估成本</span>
        <template v-if="summaryLoading && !summary">
          <div class="skeleton skeleton-title" style="width: 50%; height: 28px; margin-top: 12px" />
        </template>
        <span v-else class="usage-metric__value tabular">{{ formatCost(summary?.cost_micros) }}</span>
        <span class="usage-metric__hint">按模型单价估算 · 美元</span>
      </div>
    </div>

    <!-- Daily chart -->
    <section class="card card-pad usage-chart-card" aria-labelledby="usage-chart-title">
      <div class="card-head">
        <div>
          <h2 id="usage-chart-title" class="card-title">每日用量</h2>
          <p class="card-subtitle">{{ rangeDays }} 天内的 token 消耗分布，今天以金色标记</p>
        </div>
        <span class="usage-chart-card__legend">
          <span class="legend-dot" aria-hidden="true" /> 每日 tokens
        </span>
      </div>
      <div v-if="summaryLoading && !summary" class="usage-chart-skeleton">
        <div class="skeleton" style="height: 172px; border-radius: 10px" />
      </div>
      <ErrorState
        v-else-if="summaryError && !summary"
        compact
        title="每日用量没有加载出来"
        :message="summaryError"
        :retrying="summaryLoading"
        @retry="loadSummary"
      />
      <UsageBarChart
        v-else
        :points="dailyPoints"
        :height="172"
        empty-text="这段时间还没有用量记录，去问问研究助手或写一段文字吧。"
      />
    </section>

    <!-- Runs table -->
    <section class="card card-pad usage-runs-card" aria-labelledby="usage-runs-title">
      <div class="card-head usage-runs-head">
        <div>
          <h2 id="usage-runs-title" class="card-title">运行记录</h2>
          <p class="card-subtitle">点击任意一行，查看模型、tokens、耗时、成本与追踪信息</p>
        </div>
        <button
          type="button"
          class="btn btn-ghost btn-sm usage-runs-refresh"
          :disabled="runsLoading"
          aria-label="刷新运行记录"
          @click="loadRuns"
        >
          <span v-if="runsLoading" class="spinner" aria-hidden="true" />
          <RotateCw v-else :size="14" :stroke-width="1.8" aria-hidden="true" />
          刷新
        </button>
      </div>

      <div class="usage-filters" role="group" aria-label="按类型筛选运行记录">
        <button
          v-for="item in KIND_FILTERS"
          :key="item.value"
          type="button"
          class="filter-pill"
          :class="{ 'is-active': kindFilter === item.value }"
          :aria-pressed="kindFilter === item.value"
          @click="setKind(item.value)"
        >
          {{ item.label }}
        </button>
      </div>

      <!-- loading skeleton -->
      <div v-if="runsLoading && !runs.length" class="usage-run-skeleton">
        <div v-for="n in 5" :key="n" class="usage-run-skeleton__row">
          <div class="skeleton skeleton-line" style="width: 16%" />
          <div class="skeleton skeleton-line" style="width: 12%" />
          <div class="skeleton skeleton-line" style="width: 22%" />
          <div class="skeleton skeleton-line" style="width: 10%" />
          <div class="skeleton skeleton-line" style="width: 10%" />
        </div>
      </div>

      <ErrorState
        v-else-if="runsError && !runs.length"
        compact
        title="运行记录没有加载出来"
        :message="runsError"
        :retrying="runsLoading"
        @retry="loadRuns"
      />

      <EmptyState
        v-else-if="!runs.length"
        :title="kindFilter === 'all' ? '还没有运行记录' : '这个类型下还没有运行记录'"
        :description="
          kindFilter === 'all'
            ? '生成一段文字、向研究助手提问，或向知识库添加来源后，这里会记录每一次运行的用量与耗时。'
            : '换一个类型查看，或去研究助手里发起一次对话。'
        "
        :icon="Gauge"
        compact
      >
        <NuxtLink to="/app/research" class="btn btn-outline btn-sm">
          <MessageSquare :size="14" :stroke-width="1.8" aria-hidden="true" />
          问问研究助手
        </NuxtLink>
        <NuxtLink to="/app/docs?new=1" class="btn btn-ghost btn-sm">
          <PenLine :size="14" :stroke-width="1.8" aria-hidden="true" />
          写点东西
        </NuxtLink>
      </EmptyState>

      <template v-else>
        <div class="table-wrap">
          <table class="table table-hover usage-table">
            <thead>
              <tr>
                <th scope="col">时间</th>
                <th scope="col">类型</th>
                <th scope="col">模型</th>
                <th scope="col" class="num">tokens</th>
                <th scope="col" class="num">成本</th>
                <th scope="col" class="num">延迟</th>
                <th scope="col">状态</th>
                <th scope="col"><span class="sr-only">查看详情</span></th>
              </tr>
            </thead>
            <tbody>
              <tr
                v-for="run in runs"
                :key="String(run.id)"
                class="row-click"
                tabindex="0"
                :aria-label="`查看${runKindLabel(run.kind)}运行详情，${formatDateTime(run.created_at)}`"
                @click="openRun(run)"
                @keydown.enter.prevent="openRun(run)"
                @keydown.space.prevent="openRun(run)"
              >
                <td class="usage-table__time">
                  <span :title="formatTimestamp(run.created_at)">{{ formatDateTime(run.created_at) }}</span>
                  <span class="usage-table__relative">{{ formatRelative(run.created_at) }}</span>
                </td>
                <td>
                  <span class="usage-kind">
                    <span class="usage-kind__icon" :class="`usage-kind__icon--${run.kind}`" aria-hidden="true">
                      <component :is="runIcon(run.kind)" :size="13" :stroke-width="1.7" />
                    </span>
                    {{ runKindLabel(run.kind) }}
                  </span>
                </td>
                <td class="usage-table__model">
                  <span class="truncate" :title="run.model">{{ run.model || '—' }}</span>
                  <span v-if="run.provider && run.provider !== run.model" class="usage-table__provider">{{ run.provider }}</span>
                </td>
                <td class="num tabular">{{ formatNumber(run.total_tokens) }}</td>
                <td class="num tabular">{{ formatCost(run.cost_micros) }}</td>
                <td class="num tabular">{{ formatLatency(run.latency_ms) }}</td>
                <td>
                  <span class="status" :class="`status-${runStatusTone(run.status)}`">{{ runStatusLabel(run.status) }}</span>
                  <span v-if="run.status === 'failed' && run.error" class="usage-table__error-flag" :title="run.error">
                    <TriangleAlert :size="12" :stroke-width="1.8" aria-hidden="true" />
                  </span>
                </td>
                <td class="usage-table__action">
                  <button
                    type="button"
                    class="btn btn-ghost btn-icon btn-sm"
                    :aria-label="`查看运行详情：${runKindLabel(run.kind)}，${formatDateTime(run.created_at)}`"
                    @click.stop="openRun(run)"
                  >
                    <ArrowRight :size="15" :stroke-width="1.8" aria-hidden="true" />
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>

        <div class="usage-pager">
          <span class="usage-pager__info">
            第 {{ rangeStart }}–{{ rangeEnd }} 条，共 {{ formatNumber(runsTotal) }} 条
            <span v-if="kindFilter !== 'all'"> · {{ runKindLabel(kindFilter) }}</span>
          </span>
          <div class="usage-pager__buttons">
            <button
              type="button"
              class="btn btn-outline btn-sm"
              :disabled="runsLoading || page <= 1"
              aria-label="上一页"
              @click="goPage(-1)"
            >
              <ChevronLeft :size="14" :stroke-width="1.9" aria-hidden="true" />
              上一页
            </button>
            <span class="usage-pager__page tabular">{{ page }} / {{ pageCount }}</span>
            <button
              type="button"
              class="btn btn-outline btn-sm"
              :disabled="runsLoading || page >= pageCount"
              aria-label="下一页"
              @click="goPage(1)"
            >
              下一页
              <ChevronRight :size="14" :stroke-width="1.9" aria-hidden="true" />
            </button>
          </div>
        </div>
      </template>
    </section>

    <!-- Run detail -->
    <AppModal
      :open="detailOpen"
      title="运行详情"
      eyebrow="Run detail"
      size="lg"
      @update:open="closeDetail"
    >
      <div v-if="detailRun" class="run-detail">
        <div class="run-detail__head">
          <span class="run-detail__icon" :class="`usage-kind__icon--${detailRun.kind}`" aria-hidden="true">
            <component :is="runIcon(detailRun.kind)" :size="19" :stroke-width="1.7" />
          </span>
          <div class="run-detail__head-text">
            <p class="run-detail__title">
              {{ runKindLabel(detailRun.kind) }}
              <span class="status" :class="`status-${runStatusTone(detailRun.status)}`">
                {{ runStatusLabel(detailRun.status) }}
              </span>
            </p>
            <p class="run-detail__sub">{{ detailRun.model || '—' }} · {{ detailRun.provider || '—' }}</p>
          </div>
          <span class="run-detail__time">{{ formatDateTime(detailRun.created_at) }}</span>
        </div>

        <div v-if="detailRun.error" class="alert alert-error run-detail__error">
          <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ detailRun.error }}</span>
        </div>

        <div v-if="detailLoading" class="run-detail__loading">
          <span class="spinner" aria-hidden="true" /> 正在加载完整追踪信息…
        </div>
        <div v-else-if="detailError" class="alert alert-warn run-detail__error">
          <CircleAlert :size="15" :stroke-width="1.8" aria-hidden="true" />
          <span>完整追踪信息暂时无法加载（{{ detailError }}），以下为运行概要。</span>
        </div>

        <dl class="run-detail__grid">
          <div class="run-detail__cell">
            <dt>运行 ID</dt>
            <dd class="mono">{{ detailRun.id }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>追踪 ID</dt>
            <dd class="mono">{{ (detailRun as RunDetail).trace_id || '—' }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>输入 tokens</dt>
            <dd class="tabular">{{ formatNumber(detailRun.prompt_tokens) }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>输出 tokens</dt>
            <dd class="tabular">{{ formatNumber(detailRun.completion_tokens) }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>合计 tokens</dt>
            <dd class="tabular">{{ formatNumber(detailRun.total_tokens) }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>成本</dt>
            <dd class="tabular">
              {{ formatCostExact(detailRun.cost_micros) }}
              <span class="run-detail__muted-inline">≈ {{ formatCost(detailRun.cost_micros) }}</span>
            </dd>
          </div>
          <div class="run-detail__cell">
            <dt>延迟</dt>
            <dd class="tabular">{{ formatLatency(detailRun.latency_ms) }}</dd>
          </div>
          <div class="run-detail__cell">
            <dt>完成时间</dt>
            <dd class="tabular">{{ (detailRun as RunDetail).finished_at ? formatDateTime((detailRun as RunDetail).finished_at) : '—' }}</dd>
          </div>
        </dl>

        <div class="run-detail__trace">
          <p class="run-detail__section">
            <span>追踪 spans</span>
            <span v-if="traceSpans().length" class="run-detail__count">{{ traceSpans().length }} 段</span>
          </p>
          <ul v-if="traceSpans().length" class="trace-list">
            <li v-for="(span, index) in traceSpans()" :key="index" class="trace-item">
              <span class="trace-item__index tabular" aria-hidden="true">{{ String(index + 1).padStart(2, '0') }}</span>
              <div class="trace-item__body">
                <span class="trace-item__name">{{ span.name }}</span>
                <span v-if="span.detail" class="trace-item__detail">{{ span.detail }}</span>
              </div>
              <span class="trace-item__duration tabular">{{ span.duration != null ? formatLatency(span.duration) : '—' }}</span>
            </li>
          </ul>
          <p v-else-if="!detailLoading" class="run-detail__muted">
            本次运行没有记录细粒度追踪；模型、用量与耗时可在上方查看。
          </p>
        </div>

        <p class="run-detail__footnote">
          <Coins :size="12" :stroke-width="1.7" aria-hidden="true" />
          成本按模型单价估算，单位美元（1,000,000 micros = $1.00）。
        </p>
      </div>
    </AppModal>
  </div>
</template>

<style scoped>
.usage-page {
  padding-top: 32px;
}

/* ---------- Header ---------- */
.usage-head {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 24px;
  flex-wrap: wrap;
  margin-bottom: 22px;
}

.usage-head__title {
  margin-top: 11px;
  font-family: var(--font-serif);
  font-size: clamp(26px, 2.6vw, 34px);
  font-weight: 600;
  letter-spacing: 0.025em;
  line-height: 1.35;
  color: var(--ink);
}

.usage-head__period {
  color: var(--cinnabar);
}

.usage-head__sub {
  margin-top: 9px;
  max-width: 620px;
  font-size: 13px;
  line-height: 1.8;
  color: var(--ink-3);
}

.usage-head__range {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  padding: 3px;
  border-radius: 11px;
  border: 1px solid var(--line);
  background: rgba(251, 249, 244, 0.72);
}

.range-btn {
  height: 32px;
  padding: 0 13px;
  border-radius: 8px;
  font-size: 12px;
  font-weight: 500;
  color: var(--ink-3);
  white-space: nowrap;
  transition: background-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease;
}

.range-btn:hover {
  color: var(--ink);
}

.range-btn.is-active {
  background: var(--surface-raised);
  color: var(--ink);
  font-weight: 600;
  box-shadow: 0 1px 2px rgba(34, 32, 27, 0.08), 0 0 0 1px var(--line);
}

.range-btn:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

/* ---------- Plan card ---------- */
.usage-plan-card {
  display: grid;
  grid-template-columns: minmax(0, 1.55fr) minmax(0, 0.75fr);
  gap: 30px;
  padding: 24px 26px;
  margin-bottom: 14px;
  background:
    radial-gradient(70% 120% at 100% 0%, rgba(176, 138, 79, 0.09) 0%, rgba(176, 138, 79, 0) 60%),
    var(--surface);
  overflow: hidden;
}

.usage-plan-card__main {
  min-width: 0;
}

.usage-plan-card__top {
  display: flex;
  align-items: center;
  gap: 9px;
  flex-wrap: wrap;
}

.usage-plan-card__title {
  font-family: var(--font-serif);
  font-size: 17px;
  font-weight: 600;
  letter-spacing: 0.03em;
  color: var(--ink);
}

.usage-plan-card__cycle {
  font-size: 10.5px;
  color: var(--ink-4);
  letter-spacing: 0.04em;
}

.usage-plan-card__numbers {
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 7px;
  margin-top: 15px;
}

.usage-plan-card__used {
  font-family: var(--font-serif);
  font-size: clamp(32px, 3.3vw, 42px);
  font-weight: 600;
  line-height: 1.1;
  letter-spacing: 0.01em;
  color: var(--ink);
}

.usage-plan-card__of {
  font-size: 12px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.usage-plan-card__progress {
  margin-top: 15px;
}

.usage-plan-card__meta {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-top: 8px;
  font-size: 11.5px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.usage-plan-card__alert {
  margin-top: 13px;
  padding: 9px 11px;
  font-size: 12px;
}

.usage-inline-error {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 16px;
  padding: 11px 12px;
  border-radius: 10px;
  background: var(--danger-soft);
  color: #7e2c1e;
  font-size: 12.5px;
}

.usage-plan-card__side {
  display: flex;
  flex-direction: column;
  gap: 11px;
  padding-left: 26px;
  border-left: 1px solid var(--line-soft);
  min-width: 0;
}

.side-stat {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 10px;
}

.side-stat__label {
  font-size: 11px;
  letter-spacing: 0.05em;
  color: var(--ink-4);
  white-space: nowrap;
}

.side-stat__value {
  font-size: 13px;
  font-weight: 550;
  color: var(--ink);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.side-stat__value--serif {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
}

.side-stat__value small {
  font-size: 10px;
  font-weight: 400;
  color: var(--ink-4);
  margin-left: 2px;
}

.usage-plan-card__note {
  margin-top: auto;
  padding-top: 8px;
  font-size: 10.5px;
  line-height: 1.65;
  color: var(--ink-4);
}

/* ---------- Metrics ---------- */
.usage-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  margin-bottom: 14px;
}

.usage-metric {
  display: flex;
  flex-direction: column;
  padding: 15px 17px 14px;
  min-width: 0;
}

.usage-metric__label {
  font-size: 11px;
  font-weight: 500;
  letter-spacing: 0.06em;
  color: var(--ink-3);
}

.usage-metric__value {
  margin-top: 9px;
  font-family: var(--font-serif);
  font-size: 24px;
  font-weight: 600;
  line-height: 1.2;
  color: var(--ink);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.usage-metric__value small {
  font-size: 11px;
  font-family: var(--font-sans);
  font-weight: 400;
  color: var(--ink-3);
  margin-left: 2px;
}

.usage-metric__slash {
  color: var(--ink-5);
  font-weight: 400;
  margin: 0 2px;
}

.usage-metric__hint {
  margin-top: 6px;
  font-size: 10.5px;
  color: var(--ink-4);
  line-height: 1.5;
}

/* ---------- Chart card ---------- */
.usage-chart-card {
  margin-bottom: 14px;
}

.usage-chart-card__legend {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 10.5px;
  color: var(--ink-3);
  white-space: nowrap;
  padding-top: 4px;
}

.legend-dot {
  width: 7px;
  height: 7px;
  border-radius: 2px;
  background: var(--cinnabar);
}

.usage-chart-skeleton {
  padding: 8px 0;
}

/* ---------- Runs ---------- */
.usage-runs-card {
  padding-bottom: 16px;
}

.usage-runs-head {
  margin-bottom: 12px;
}

.usage-runs-refresh {
  color: var(--ink-3);
  font-size: 12px;
}

.usage-runs-refresh .spinner {
  width: 13px;
  height: 13px;
  border-width: 1.5px;
}

.usage-filters {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  margin-bottom: 8px;
}

.filter-pill {
  height: 29px;
  padding: 0 11px;
  border-radius: 999px;
  font-size: 11.5px;
  font-weight: 500;
  color: var(--ink-3);
  border: 1px solid transparent;
  white-space: nowrap;
  transition: background-color 0.15s ease, color 0.15s ease, border-color 0.15s ease;
}

.filter-pill:hover {
  background: rgba(34, 32, 27, 0.045);
  color: var(--ink);
}

.filter-pill.is-active {
  background: var(--forest);
  color: var(--paper);
  border-color: var(--forest);
}

.filter-pill:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}

.usage-table {
  min-width: 800px;
}

.usage-table td {
  padding-top: 11px;
  padding-bottom: 11px;
}

.usage-table__time {
  white-space: nowrap;
}

.usage-table__time > span:first-child {
  display: block;
  color: var(--ink);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}

.usage-table__relative {
  display: block;
  margin-top: 1px;
  font-size: 10px;
  color: var(--ink-4);
}

.usage-kind {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 12.5px;
  color: var(--ink-2);
  white-space: nowrap;
}

.usage-kind__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 25px;
  height: 25px;
  border-radius: 7px;
  background: var(--surface-sunk);
  color: var(--ink-2);
  border: 1px solid var(--line-soft);
}

.usage-kind__icon--compose {
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  border-color: rgba(185, 74, 47, 0.12);
}

.usage-kind__icon--chat {
  background: var(--gold-soft);
  color: var(--gold-deep);
  border-color: rgba(176, 138, 79, 0.18);
}

.usage-kind__icon--embedding,
.usage-kind__icon--ingest {
  background: var(--sage-soft);
  color: #4d5f52;
  border-color: rgba(100, 118, 106, 0.16);
}

.usage-table__model {
  max-width: 190px;
}

.usage-table__model > span {
  display: block;
}

.usage-table__provider {
  font-size: 10px;
  color: var(--ink-4);
  margin-top: 1px;
}

.usage-table__error-flag {
  display: inline-flex;
  align-items: center;
  margin-left: 5px;
  color: var(--danger);
  vertical-align: middle;
}

.usage-table__action {
  width: 44px;
  text-align: right;
}

.usage-table__action .btn {
  color: var(--ink-4);
}

.usage-table__action .btn:hover {
  color: var(--cinnabar);
  background: var(--cinnabar-wash);
}

.usage-run-skeleton {
  padding: 8px 0;
}

.usage-run-skeleton__row {
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 15px 14px;
  border-bottom: 1px solid var(--line-soft);
}

.usage-pager {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 12px;
  padding-top: 14px;
  border-top: 1px solid var(--line-soft);
}

.usage-pager__info {
  font-size: 11.5px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.usage-pager__buttons {
  display: flex;
  align-items: center;
  gap: 8px;
}

.usage-pager__page {
  padding: 0 4px;
  font-size: 11.5px;
  color: var(--ink-2);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

/* ---------- Run detail ---------- */
.run-detail {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.run-detail__head {
  display: flex;
  align-items: center;
  gap: 11px;
}

.run-detail__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 42px;
  height: 42px;
  border-radius: 12px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
  color: var(--ink-2);
}

.run-detail__head-text {
  flex: 1;
  min-width: 0;
}

.run-detail__title {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
  font-family: var(--font-serif);
  font-size: 16.5px;
  font-weight: 600;
  color: var(--ink);
  line-height: 1.4;
}

.run-detail__sub {
  margin-top: 2px;
  font-size: 11.5px;
  color: var(--ink-3);
  word-break: break-all;
}

.run-detail__time {
  flex: none;
  font-size: 11px;
  color: var(--ink-4);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.run-detail__error {
  padding: 9px 11px;
  font-size: 12px;
  word-break: break-word;
}

.run-detail__loading {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 12px;
  color: var(--ink-3);
}

.run-detail__loading .spinner {
  width: 14px;
  height: 14px;
  border-width: 1.6px;
  color: var(--cinnabar);
}

.run-detail__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 1px;
  margin: 0;
  border: 1px solid var(--line);
  border-radius: 12px;
  overflow: hidden;
  background: var(--line-soft);
}

.run-detail__cell {
  padding: 10px 13px;
  background: var(--surface-raised);
  min-width: 0;
}

.run-detail__cell dt {
  font-size: 10px;
  font-weight: 500;
  letter-spacing: 0.08em;
  color: var(--ink-4);
  margin-bottom: 3px;
}

.run-detail__cell dd {
  margin: 0;
  font-size: 12.5px;
  color: var(--ink);
  line-height: 1.5;
  word-break: break-word;
}

.run-detail__cell dd.mono {
  font-size: 11px;
  color: var(--ink-2);
}

.run-detail__muted-inline {
  margin-left: 6px;
  font-size: 10.5px;
  color: var(--ink-4);
}

.run-detail__trace {
  border-top: 1px solid var(--line-soft);
  padding-top: 14px;
}

.run-detail__section {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.12em;
  color: var(--ink-3);
  margin-bottom: 9px;
}

.run-detail__count {
  font-weight: 400;
  letter-spacing: 0.02em;
  color: var(--ink-4);
}

.trace-list {
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.trace-item {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  padding: 8px 10px;
  border-radius: 9px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
}

.trace-item__index {
  flex: none;
  font-family: var(--font-serif);
  font-size: 10px;
  color: var(--ink-4);
  padding-top: 2px;
}

.trace-item__body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.trace-item__name {
  font-size: 12px;
  font-weight: 550;
  color: var(--ink);
  line-height: 1.45;
  word-break: break-word;
}

.trace-item__detail {
  font-size: 10.5px;
  color: var(--ink-3);
  line-height: 1.5;
  word-break: break-word;
}

.trace-item__duration {
  flex: none;
  font-size: 11px;
  color: var(--ink-2);
  white-space: nowrap;
  padding-top: 1px;
}

.run-detail__muted {
  font-size: 11.5px;
  color: var(--ink-4);
  line-height: 1.65;
}

.run-detail__footnote {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 10.5px;
  color: var(--ink-4);
  line-height: 1.6;
}

.run-detail__footnote svg {
  color: var(--gold-deep);
  flex: none;
}

/* ---------- Responsive ---------- */
@media (max-width: 1024px) {
  .usage-plan-card {
    grid-template-columns: minmax(0, 1fr);
    gap: 18px;
  }

  .usage-plan-card__side {
    padding-left: 0;
    padding-top: 15px;
    border-left: 0;
    border-top: 1px solid var(--line-soft);
    display: grid;
    grid-template-columns: repeat(3, minmax(0, 1fr));
    gap: 12px;
  }

  .usage-plan-card__side .side-stat {
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }

  .usage-plan-card__note {
    grid-column: 1 / -1;
    padding-top: 0;
  }

  .usage-metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 768px) {
  .usage-page {
    padding-top: 20px;
  }

  .usage-head {
    gap: 14px;
    margin-bottom: 16px;
  }

  .usage-head__title {
    font-size: 25px;
  }

  .usage-head__range {
    width: 100%;
  }

  .range-btn {
    flex: 1;
    padding: 0 8px;
  }

  .usage-plan-card {
    padding: 18px 16px;
  }

  .usage-plan-card__side {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .usage-metrics {
    gap: 10px;
  }

  .usage-metric {
    padding: 12px 13px;
  }

  .usage-metric__value {
    font-size: 20px;
  }

  .usage-pager {
    justify-content: center;
  }

  .usage-pager__info {
    width: 100%;
    text-align: center;
  }

  .run-detail__grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .run-detail__head {
    flex-wrap: wrap;
  }

  .run-detail__time {
    width: 100%;
    margin-top: -4px;
  }
}
</style>
