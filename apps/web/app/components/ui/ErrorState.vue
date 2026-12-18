<script setup lang="ts">
import { CloudOff, RotateCw } from 'lucide-vue-next'

withDefaults(
  defineProps<{
    title?: string
    message?: string
    retryLabel?: string
    retrying?: boolean
    compact?: boolean
  }>(),
  {
    title: '内容暂时没有加载出来',
    message: '可能是网络波动或服务暂时不可用，请稍后重试。',
    retryLabel: '重新加载',
    retrying: false,
    compact: false,
  },
)

const emit = defineEmits<{ (e: 'retry'): void }>()
</script>

<template>
  <div class="error-state" :class="{ 'error-state--compact': compact }" role="alert">
    <span class="error-state__seal" aria-hidden="true">
      <CloudOff :size="22" :stroke-width="1.6" />
    </span>
    <p class="error-state__title">{{ title }}</p>
    <p class="error-state__message">{{ message }}</p>
    <button type="button" class="btn btn-outline btn-sm" :disabled="retrying" @click="emit('retry')">
      <span v-if="retrying" class="spinner" aria-hidden="true" />
      <RotateCw v-else :size="14" :stroke-width="1.9" aria-hidden="true" />
      {{ retrying ? '正在重试…' : retryLabel }}
    </button>
  </div>
</template>

<style scoped>
.error-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  gap: 6px;
  padding: 40px 24px;
  text-align: center;
}

.error-state--compact {
  padding: 24px 16px;
}

.error-state__seal {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 46px;
  height: 46px;
  margin-bottom: 8px;
  border-radius: 14px;
  background: var(--danger-soft);
  color: var(--danger);
  border: 1px solid rgba(178, 63, 43, 0.18);
}

.error-state__title {
  font-family: var(--font-serif);
  font-size: 16px;
  font-weight: 600;
  color: var(--ink);
}

.error-state__message {
  max-width: 400px;
  margin-bottom: 12px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-3);
}
</style>
