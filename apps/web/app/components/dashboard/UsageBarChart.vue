<script setup lang="ts">
import { computed, ref } from 'vue'
import { formatNumber, formatTokens, monthDay } from '~/utils/format'

interface ChartPoint {
  date: string
  tokens?: number
  total_tokens?: number
  prompt_tokens?: number
  completion_tokens?: number
  cost_micros?: number
  runs?: number
}

const props = withDefaults(
  defineProps<{
    points: ChartPoint[]
    /** Chart drawing height in px (bars only, labels excluded). */
    height?: number
    emptyText?: string
  }>(),
  { height: 188, emptyText: '这段时间还没有用量记录。' },
)

const hovered = ref(-1)

interface SeriesPoint {
  date: string
  tokens: number
  runs: number
  costMicros: number
}

const series = computed<SeriesPoint[]>(() =>
  (props.points || []).map((point) => ({
    date: point.date,
    tokens: Number(point.tokens ?? point.total_tokens ?? 0) || 0,
    runs: Number(point.runs ?? 0) || 0,
    costMicros: Number(point.cost_micros ?? 0) || 0,
  })),
)

const total = computed(() => series.value.reduce((sum, point) => sum + point.tokens, 0))
const totalRuns = computed(() => series.value.reduce((sum, point) => sum + point.runs, 0))
const isEmpty = computed(() => total.value === 0 && series.value.every((point) => point.runs === 0))

const maxValue = computed(() => {
  const max = Math.max(...series.value.map((point) => point.tokens), 0)
  if (max <= 0) return 1
  // Round up to a friendly tick so the tallest bar does not touch the ceiling.
  const magnitude = Math.pow(10, Math.floor(Math.log10(max)))
  const step = magnitude >= 10 ? magnitude / 2 : magnitude
  return Math.ceil((max * 1.08) / step) * step || 1
})

const gridTicks = computed(() => [1, 0.5, 0])

function barHeight(tokens: number): string {
  if (tokens <= 0) return '0%'
  const ratio = Math.min(1, tokens / maxValue.value)
  return `${Math.max(4, ratio * 100)}%`
}

const labelStep = computed(() => {
  const n = series.value.length
  if (n > 20) return 5
  if (n > 10) return 3
  return 2
})

function showLabel(index: number): boolean {
  const n = series.value.length
  if (index === n - 1) return true
  if (index === 0) return true
  if (index % labelStep.value !== 0) return false
  // Avoid crowding the final label.
  return n - 1 - index >= Math.ceil(labelStep.value / 2)
}

const readout = computed(() => {
  const point = series.value[hovered.value]
  if (point) {
    return `${monthDay(point.date)} · ${formatNumber(point.tokens)} tokens · ${point.runs} 次运行`
  }
  if (series.value.length === 0) return '暂无数据'
  return `合计 ${formatTokens(total.value)} tokens · ${totalRuns.value} 次运行`
})

function tickLabel(ratio: number): string {
  if (isEmpty.value) return ''
  return formatTokens(Math.round(maxValue.value * ratio))
}

const ariaLabel = computed(() => {
  if (series.value.length === 0) return '用量柱状图：暂无数据'
  return `近 ${series.value.length} 天用量柱状图，合计 ${formatTokens(total.value)} tokens，${totalRuns.value} 次运行`
})
</script>

<template>
  <div class="chart" :style="{ '--chart-height': `${height}px` }">
    <div class="chart__canvas" role="img" :aria-label="ariaLabel">
      <!-- grid lines + y labels -->
      <div class="chart__grid" aria-hidden="true">
        <div v-for="ratio in gridTicks" :key="ratio" class="chart__grid-row">
          <span class="chart__grid-label">{{ tickLabel(ratio) }}</span>
          <span class="chart__grid-line" :class="{ 'is-base': ratio === 0 }" />
        </div>
      </div>

      <!-- bars -->
      <div class="chart__bars" aria-hidden="true">
        <div
          v-for="(point, index) in series"
          :key="point.date"
          class="chart__col"
          :class="{ 'is-active': hovered === index, 'is-today': index === series.length - 1 }"
          :aria-label="`${monthDay(point.date)}：${formatNumber(point.tokens)} tokens，${point.runs} 次运行`"
          @mouseenter="hovered = index"
          @mouseleave="hovered = -1"
        >
          <div class="chart__bar-track">
            <div
              class="chart__bar"
              :class="{ 'is-zero': point.tokens <= 0 }"
              :style="{ height: barHeight(point.tokens) }"
            >
              <span class="chart__bar-cap" />
            </div>
          </div>
        </div>
      </div>

      <div v-if="isEmpty" class="chart__empty">
        <span class="chart__empty-rule" aria-hidden="true" />
        <p>{{ emptyText }}</p>
      </div>
    </div>

    <div class="chart__axis" aria-hidden="true">
      <span
        v-for="(point, index) in series"
        :key="point.date"
        class="chart__axis-label"
        :class="{ 'is-hidden': !showLabel(index) }"
      >
        {{ monthDay(point.date) }}
      </span>
    </div>

    <!-- hover readout + accessible keyboard targets -->
    <div class="chart__foot">
      <span class="chart__readout tabular">{{ readout }}</span>
      <div class="chart__targets" aria-label="按日查看用量">
        <button
          v-for="(point, index) in series"
          :key="point.date"
          type="button"
          class="chart__target"
          :class="{ 'is-active': hovered === index }"
          :aria-label="`${monthDay(point.date)}：${formatNumber(point.tokens)} tokens，${point.runs} 次运行`"
          @mouseenter="hovered = index"
          @mouseleave="hovered = -1"
          @focus="hovered = index"
          @blur="hovered = -1"
        />
      </div>
    </div>
  </div>
</template>

<style scoped>
.chart {
  --chart-height: 188px;
  position: relative;
  width: 100%;
  min-width: 0;
}

.chart__canvas {
  position: relative;
  height: var(--chart-height);
  margin-left: 44px;
  margin-top: 6px;
}

.chart__grid {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  pointer-events: none;
}

.chart__grid-row {
  display: flex;
  align-items: center;
  height: 0;
  position: relative;
}

.chart__grid-label {
  position: absolute;
  right: calc(100% + 10px);
  top: 50%;
  transform: translateY(-50%);
  font-size: 9.5px;
  font-variant-numeric: tabular-nums;
  letter-spacing: 0.02em;
  color: var(--ink-4);
  white-space: nowrap;
}

.chart__grid-line {
  flex: 1;
  height: 1px;
  background: repeating-linear-gradient(90deg, rgba(34, 32, 27, 0.11) 0 3px, transparent 3px 7px);
}

.chart__grid-line.is-base {
  background: var(--line-strong);
}

.chart__bars {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: flex-end;
  gap: 5px;
  padding: 0 2px;
}

.chart__col {
  flex: 1 1 0;
  min-width: 0;
  height: 100%;
  display: flex;
  align-items: flex-end;
  justify-content: center;
  cursor: default;
}

.chart__bar-track {
  width: 100%;
  height: 100%;
  display: flex;
  align-items: flex-end;
  justify-content: center;
}

.chart__bar {
  position: relative;
  width: 100%;
  max-width: 26px;
  min-height: 0;
  border-radius: 5px 5px 2px 2px;
  background: linear-gradient(180deg, #c65b3e 0%, var(--cinnabar) 52%, #a43f28 100%);
  opacity: 0.86;
  transition: height 0.5s cubic-bezier(0.22, 1, 0.36, 1), opacity 0.18s ease, transform 0.18s ease;
  transform-origin: bottom;
}

.chart__bar.is-zero {
  opacity: 0;
}

.chart__bar-cap {
  position: absolute;
  inset: 0 0 auto 0;
  height: 2px;
  border-radius: 5px 5px 0 0;
  background: rgba(255, 241, 224, 0.55);
}

.chart__col.is-today .chart__bar {
  background: linear-gradient(180deg, #c9a15d 0%, var(--gold-deep) 100%);
  opacity: 1;
}

.chart__col.is-active .chart__bar {
  opacity: 1;
  transform: scaleX(1.06);
}

.chart__col.is-today.is-active .chart__bar {
  opacity: 1;
}

.chart__empty {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 8px;
  pointer-events: none;
}

.chart__empty-rule {
  width: 34px;
  height: 1px;
  background: var(--hairline-warm);
}

.chart__empty p {
  font-family: var(--font-serif);
  font-size: 13px;
  letter-spacing: 0.04em;
  color: var(--ink-3);
  padding: 5px 12px;
  background: rgba(251, 249, 244, 0.86);
  border-radius: 8px;
}

.chart__axis {
  display: flex;
  gap: 5px;
  margin: 10px 0 0 44px;
  padding: 0 2px;
}

.chart__axis-label {
  flex: 1 1 0;
  min-width: 0;
  text-align: center;
  font-size: 9.5px;
  font-variant-numeric: tabular-nums;
  color: var(--ink-4);
  white-space: nowrap;
  overflow: visible;
}

.chart__axis-label.is-hidden {
  visibility: hidden;
}

.chart__foot {
  position: relative;
  display: flex;
  align-items: center;
  gap: 10px;
  margin-top: 14px;
  padding-top: 11px;
  border-top: 1px solid var(--line-soft);
  min-height: 34px;
}

.chart__readout {
  font-size: 11.5px;
  color: var(--ink-3);
  line-height: 1.5;
}

.chart__targets {
  position: absolute;
  inset: 0;
  display: flex;
  gap: 5px;
  padding-left: 44px;
}

.chart__target {
  flex: 1 1 0;
  min-width: 0;
  height: 100%;
  border-radius: 4px;
  opacity: 0;
}

.chart__target:focus-visible {
  opacity: 1;
  outline: 2px solid var(--cinnabar);
  outline-offset: 1px;
}
</style>
