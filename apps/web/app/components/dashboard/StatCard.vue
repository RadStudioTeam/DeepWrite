<script setup lang="ts">
import type { Component } from 'vue'
import { ArrowUpRight } from 'lucide-vue-next'

withDefaults(
  defineProps<{
    label: string
    value: string
    unit?: string
    hint?: string
    icon: Component
    tone?: 'cinnabar' | 'gold' | 'sage' | 'forest'
    to: string
    /** 0–100; renders a thin quota bar under the value when provided. */
    progress?: number | null
    /** Optional right-aligned micro label next to the progress bar. */
    progressLabel?: string
  }>(),
  { unit: '', hint: '', tone: 'gold', progress: null, progressLabel: '' },
)
</script>

<template>
  <NuxtLink :to="to" class="stat-card card">
    <div class="stat-card__top">
      <span class="stat-card__icon" :class="`stat-card__icon--${tone}`" aria-hidden="true">
        <component :is="icon" :size="17" :stroke-width="1.7" />
      </span>
      <span class="stat-card__label">{{ label }}</span>
      <ArrowUpRight class="stat-card__arrow" :size="15" :stroke-width="1.7" aria-hidden="true" />
    </div>

    <div class="stat-card__value-row">
      <span class="stat-card__value tabular">{{ value }}</span>
      <span v-if="unit" class="stat-card__unit">{{ unit }}</span>
    </div>

    <div v-if="progress != null" class="stat-card__progress">
      <div class="progress" aria-hidden="true">
        <div
          class="progress-bar"
          :class="{ 'is-high': progress >= 80 && progress < 100, 'is-full': progress >= 100 }"
          :style="{ width: `${Math.max(0, Math.min(100, progress))}%` }"
        />
      </div>
      <span v-if="progressLabel" class="stat-card__progress-label">{{ progressLabel }}</span>
    </div>

    <p v-if="hint" class="stat-card__hint">{{ hint }}</p>
  </NuxtLink>
</template>

<style scoped>
.stat-card {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 17px 18px 16px;
  overflow: hidden;
  transition: transform 0.18s ease, box-shadow 0.18s ease, border-color 0.18s ease;
}

.stat-card::before {
  content: '';
  position: absolute;
  inset: 0 0 auto 0;
  height: 2px;
  background: linear-gradient(90deg, rgba(176, 138, 79, 0.55), rgba(176, 138, 79, 0));
  opacity: 0.7;
  transition: opacity 0.18s ease;
}

.stat-card:hover {
  transform: translateY(-2px);
  border-color: rgba(34, 32, 27, 0.16);
  box-shadow: 0 2px 4px rgba(34, 32, 27, 0.04), 0 22px 44px -28px rgba(34, 32, 27, 0.42);
}

.stat-card:hover::before {
  opacity: 1;
}

.stat-card:focus-visible {
  outline: 2px solid var(--cinnabar);
  outline-offset: 3px;
}

.stat-card:focus-visible::before {
  opacity: 1;
}

.stat-card__top {
  display: flex;
  align-items: center;
  gap: 8px;
}

.stat-card__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  border-radius: 10px;
  border: 1px solid transparent;
}

.stat-card__icon--cinnabar {
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  border-color: rgba(185, 74, 47, 0.14);
}

.stat-card__icon--gold {
  background: var(--gold-soft);
  color: var(--gold-deep);
  border-color: rgba(176, 138, 79, 0.2);
}

.stat-card__icon--sage {
  background: var(--sage-soft);
  color: #4d5f52;
  border-color: rgba(100, 118, 106, 0.18);
}

.stat-card__icon--forest {
  background: rgba(31, 42, 36, 0.09);
  color: var(--forest);
  border-color: rgba(31, 42, 36, 0.12);
}

.stat-card__label {
  font-size: 12px;
  font-weight: 500;
  letter-spacing: 0.06em;
  color: var(--ink-3);
  white-space: nowrap;
}

.stat-card__arrow {
  margin-left: auto;
  color: var(--ink-5);
  transition: color 0.18s ease, transform 0.18s ease;
}

.stat-card:hover .stat-card__arrow {
  color: var(--cinnabar);
  transform: translate(1px, -1px);
}

.stat-card__value-row {
  display: flex;
  align-items: baseline;
  gap: 5px;
  margin-top: 15px;
  min-width: 0;
}

.stat-card__value {
  font-family: var(--font-serif);
  font-size: 31px;
  font-weight: 600;
  line-height: 1.1;
  letter-spacing: 0.01em;
  color: var(--ink);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.stat-card__unit {
  font-size: 11.5px;
  color: var(--ink-3);
  flex: none;
}

.stat-card__progress {
  display: flex;
  flex-direction: column;
  gap: 5px;
  margin-top: 12px;
}

.stat-card__progress-label {
  font-size: 10.5px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.stat-card__hint {
  margin-top: 10px;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--ink-3);
}

.stat-card__progress + .stat-card__hint {
  margin-top: 4px;
}

@media (max-width: 768px) {
  .stat-card {
    padding: 14px 14px 13px;
  }

  .stat-card__value {
    font-size: 26px;
  }

  .stat-card__label {
    font-size: 11.5px;
  }
}
</style>
