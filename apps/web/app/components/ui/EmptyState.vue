<script setup lang="ts">
import type { Component } from 'vue'
import { Inbox } from 'lucide-vue-next'

withDefaults(
  defineProps<{
    title: string
    description?: string
    icon?: Component
    /** Compact padding for small panels. */
    compact?: boolean
  }>(),
  { description: '', icon: undefined, compact: false },
)
</script>

<template>
  <div class="empty" :class="{ 'empty--compact': compact }">
    <span class="empty__seal" aria-hidden="true">
      <component :is="icon ?? Inbox" :size="20" :stroke-width="1.6" />
    </span>
    <p class="empty-title">{{ title }}</p>
    <p v-if="description" class="empty-text">{{ description }}</p>
    <div v-if="$slots.default" class="empty__actions">
      <slot />
    </div>
  </div>
</template>

<style scoped>
.empty {
  padding: 34px 24px;
}

.empty--compact {
  padding: 22px 16px;
}

.empty__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 44px;
  height: 44px;
  margin-bottom: 6px;
  border-radius: 13px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.empty__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: center;
  gap: 8px;
  margin-top: 8px;
}
</style>
