<script setup lang="ts">
import type { Component } from 'vue'
import { BookOpen, Layers, MessageSquare, PenLine, TriangleAlert } from 'lucide-vue-next'
import type { RunSummary } from '~/types/api'
import { formatCost, formatLatency, formatRelative, formatTokens, runKindLabel, runStatusLabel, runStatusTone } from '~/utils/format'

withDefaults(
  defineProps<{
    runs: RunSummary[]
    /** Show the cost column (dashboard compact view hides it for calm density). */
    showCost?: boolean
  }>(),
  { showCost: false },
)

const ICONS: Record<string, Component> = {
  compose: PenLine,
  chat: MessageSquare,
  embedding: Layers,
  ingest: BookOpen,
}

function iconFor(kind: string): Component {
  return ICONS[kind] ?? PenLine
}
</script>

<template>
  <ul v-if="runs.length" class="run-list">
    <li v-for="run in runs" :key="String(run.id)" class="run-item">
      <span class="run-item__icon" :class="`run-item__icon--${run.kind}`" aria-hidden="true">
        <component :is="iconFor(run.kind)" :size="15" :stroke-width="1.7" />
      </span>
      <div class="run-item__body">
        <div class="run-item__top">
          <span class="run-item__kind">{{ runKindLabel(run.kind) }}</span>
          <span class="run-item__model">{{ run.model || run.provider || '—' }}</span>
          <span class="status run-item__status" :class="`status-${runStatusTone(run.status)}`">
            {{ runStatusLabel(run.status) }}
          </span>
        </div>
        <div class="run-item__meta">
          <span>{{ formatRelative(run.created_at) }}</span>
          <span class="run-item__dot" aria-hidden="true">·</span>
          <span class="tabular">{{ formatTokens(run.total_tokens) }} tokens</span>
          <template v-if="run.latency_ms">
            <span class="run-item__dot" aria-hidden="true">·</span>
            <span class="tabular">{{ formatLatency(run.latency_ms) }}</span>
          </template>
          <template v-if="showCost">
            <span class="run-item__dot" aria-hidden="true">·</span>
            <span class="tabular">{{ formatCost(run.cost_micros) }}</span>
          </template>
        </div>
        <p v-if="run.status === 'failed' && run.error" class="run-item__error">
          <TriangleAlert :size="12" :stroke-width="1.8" aria-hidden="true" />
          <span class="truncate">{{ run.error }}</span>
        </p>
      </div>
    </li>
  </ul>
</template>

<style scoped>
.run-list {
  display: flex;
  flex-direction: column;
}

.run-item {
  display: flex;
  align-items: flex-start;
  gap: 11px;
  padding: 11px 2px;
  border-bottom: 1px solid var(--line-soft);
}

.run-item:first-child {
  padding-top: 2px;
}

.run-item:last-child {
  border-bottom: 0;
  padding-bottom: 0;
}

.run-item__icon {
  flex: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 31px;
  height: 31px;
  margin-top: 1px;
  border-radius: 9px;
  background: var(--surface-sunk);
  color: var(--ink-2);
  border: 1px solid var(--line-soft);
}

.run-item__icon--compose {
  background: var(--cinnabar-soft);
  color: var(--cinnabar-ink);
  border-color: rgba(185, 74, 47, 0.12);
}

.run-item__icon--chat {
  background: var(--gold-soft);
  color: var(--gold-deep);
  border-color: rgba(176, 138, 79, 0.18);
}

.run-item__icon--embedding,
.run-item__icon--ingest {
  background: var(--sage-soft);
  color: #4d5f52;
  border-color: rgba(100, 118, 106, 0.16);
}

.run-item__body {
  flex: 1;
  min-width: 0;
}

.run-item__top {
  display: flex;
  align-items: center;
  gap: 7px;
  min-width: 0;
}

.run-item__kind {
  font-family: var(--font-serif);
  font-size: 13.5px;
  font-weight: 600;
  letter-spacing: 0.02em;
  color: var(--ink);
  white-space: nowrap;
}

.run-item__model {
  font-size: 10.5px;
  color: var(--ink-4);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  min-width: 0;
  flex: 1;
}

.run-item__status {
  flex: none;
  margin-left: auto;
  font-size: 11px;
}

.run-item__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 5px;
  margin-top: 3px;
  font-size: 11px;
  color: var(--ink-3);
  line-height: 1.5;
}

.run-item__dot {
  color: var(--ink-5);
}

.run-item__error {
  display: flex;
  align-items: center;
  gap: 5px;
  margin-top: 5px;
  padding: 4px 7px;
  border-radius: 6px;
  background: var(--danger-soft);
  color: #8a3223;
  font-size: 10.5px;
  line-height: 1.45;
  min-width: 0;
}

.run-item__error svg {
  flex: none;
}
</style>
