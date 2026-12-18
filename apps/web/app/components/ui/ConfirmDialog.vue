<script setup lang="ts">
import AppModal from './AppModal.vue'

withDefaults(
  defineProps<{
    open: boolean
    title: string
    description?: string
    confirmLabel?: string
    cancelLabel?: string
    tone?: 'danger' | 'primary'
    loading?: boolean
  }>(),
  {
    description: '',
    confirmLabel: '确认',
    cancelLabel: '取消',
    tone: 'primary',
    loading: false,
  },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'confirm'): void
}>()
</script>

<template>
  <AppModal
    :open="open"
    :title="title"
    size="sm"
    :close-on-overlay="!loading"
    :hide-close="loading"
    @update:open="emit('update:open', $event)"
  >
    <p v-if="description" class="confirm-text">{{ description }}</p>
    <slot />
    <template #footer>
      <button type="button" class="btn btn-ghost btn-sm" :disabled="loading" @click="emit('update:open', false)">
        {{ cancelLabel }}
      </button>
      <button
        type="button"
        class="btn btn-sm"
        :class="tone === 'danger' ? 'btn-danger-solid' : 'btn-primary'"
        :disabled="loading"
        data-autofocus
        @click="emit('confirm')"
      >
        <span v-if="loading" class="spinner" aria-hidden="true" />
        {{ loading ? '处理中…' : confirmLabel }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.confirm-text {
  font-size: 13.5px;
  line-height: 1.7;
  color: var(--ink-2);
}
</style>
