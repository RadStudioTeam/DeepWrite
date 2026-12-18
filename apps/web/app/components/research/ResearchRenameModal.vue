<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { AlertCircle } from 'lucide-vue-next'
import type { ConversationSummary } from '~/types/research'
import {
  CONVERSATION_TITLE_MAX,
  describeActionError,
  validateConversationTitle,
} from '~/utils/research'
import AppModal from '~/components/ui/AppModal.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    conversation?: ConversationSummary | null
  }>(),
  { conversation: null },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'renamed', conversation: ConversationSummary): void
}>()

const api = useApi()
const toast = useToast()

const title = ref('')
const touched = ref(false)
const submitting = ref(false)
const error = ref('')
const input = ref<HTMLInputElement | null>(null)

const fieldError = computed(() => (touched.value ? validateConversationTitle(title.value) : null))

function reset(): void {
  title.value = props.conversation?.title || ''
  touched.value = false
  submitting.value = false
  error.value = ''
}

watch(
  () => props.open,
  (open) => {
    if (open) reset()
  },
  { immediate: true },
)

function close(): void {
  if (submitting.value) return
  emit('update:open', false)
}

async function submit(): Promise<void> {
  if (submitting.value) return
  touched.value = true
  const problem = validateConversationTitle(title.value)
  error.value = ''
  if (problem) {
    error.value = problem
    await nextTick()
    input.value?.focus()
    return
  }
  const target = props.conversation
  if (!target || target.id == null) {
    error.value = '没有可重命名的对话。'
    return
  }
  submitting.value = true
  try {
    const updated = await api.patch<ConversationSummary>(
      `/conversations/${encodeURIComponent(String(target.id))}`,
      { title: title.value.trim() },
      { silent: true },
    )
    const merged: ConversationSummary = {
      ...target,
      ...(updated || {}),
      id: updated?.id ?? target.id,
      title: updated?.title || title.value.trim(),
    }
    emit('renamed', merged)
    emit('update:open', false)
    toast.success('对话已重命名')
  } catch (caught) {
    error.value = describeActionError(caught, '重命名失败，请稍后重试。')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppModal
    :open="open"
    title="重命名对话"
    eyebrow="Conversation"
    size="sm"
    :close-on-overlay="!submitting"
    :hide-close="submitting"
    @update:open="emit('update:open', $event)"
  >
    <form id="conversation-rename-form" class="rename-form" novalidate @submit.prevent="submit">
      <div class="field">
        <label class="label" for="conversation-title-input">
          对话标题
          <span class="optional">1–{{ CONVERSATION_TITLE_MAX }} 字</span>
        </label>
        <input
          id="conversation-title-input"
          ref="input"
          v-model="title"
          class="input"
          type="text"
          name="conversation-title"
          autocomplete="off"
          :maxlength="CONVERSATION_TITLE_MAX"
          placeholder="例如：数字人文中的方法争论"
          :aria-invalid="Boolean(fieldError)"
          :aria-describedby="fieldError ? 'conversation-title-error' : undefined"
          data-autofocus
          @blur="touched = true"
          @input="error = ''"
        />
        <p v-if="fieldError" id="conversation-title-error" class="field-error" role="alert">{{ fieldError }}</p>
        <p v-else class="field-hint">标题只影响列表展示，不会改变对话内容。</p>
      </div>

      <div v-if="error" class="alert alert-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ error }}</span>
      </div>
    </form>

    <template #footer>
      <button type="button" class="btn btn-ghost btn-sm" :disabled="submitting" @click="close">取消</button>
      <button type="submit" form="conversation-rename-form" class="btn btn-primary btn-sm" :disabled="submitting">
        <span v-if="submitting" class="spinner" aria-hidden="true" />
        {{ submitting ? '保存中…' : '保存标题' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.rename-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
</style>
