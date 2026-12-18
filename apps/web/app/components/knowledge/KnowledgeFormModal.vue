<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { AlertCircle, BookOpen } from 'lucide-vue-next'
import type { Id, KnowledgeBase } from '~/types/api'
import {
  KB_DESCRIPTION_MAX,
  KB_NAME_MAX,
  describeActionError,
  validateKnowledgeBaseDescription,
  validateKnowledgeBaseName,
} from '~/utils/research'
import AppModal from '~/components/ui/AppModal.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    mode?: 'create' | 'edit'
    kbId?: Id | null
    initialName?: string
    initialDescription?: string
  }>(),
  { mode: 'create', kbId: null, initialName: '', initialDescription: '' },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'saved', kb: KnowledgeBase): void
}>()

const api = useApi()
const toast = useToast()

const name = ref('')
const description = ref('')
const nameTouched = ref(false)
const descriptionTouched = ref(false)
const submitting = ref(false)
const submitError = ref('')
const nameInput = ref<HTMLInputElement | null>(null)

const isEdit = computed(() => props.mode === 'edit')
const title = computed(() => (isEdit.value ? '编辑知识库' : '新建知识库'))
const nameError = computed(() => (nameTouched.value ? validateKnowledgeBaseName(name.value) : null))
const descriptionError = computed(() =>
  descriptionTouched.value ? validateKnowledgeBaseDescription(description.value) : null,
)
const nameInvalid = computed(() => Boolean(nameError.value))
const descriptionInvalid = computed(() => Boolean(descriptionError.value))

function resetForm(): void {
  name.value = props.initialName || ''
  description.value = props.initialDescription || ''
  nameTouched.value = false
  descriptionTouched.value = false
  submitError.value = ''
  submitting.value = false
}

watch(
  () => props.open,
  (open) => {
    if (open) resetForm()
  },
  { immediate: true },
)

function close(): void {
  if (submitting.value) return
  emit('update:open', false)
}

async function submit(): Promise<void> {
  if (submitting.value) return
  nameTouched.value = true
  descriptionTouched.value = true
  const nameProblem = validateKnowledgeBaseName(name.value)
  const descriptionProblem = validateKnowledgeBaseDescription(description.value)
  submitError.value = ''
  if (nameProblem) {
    submitError.value = nameProblem
    await nextTick()
    nameInput.value?.focus()
    return
  }
  if (descriptionProblem) {
    submitError.value = descriptionProblem
    return
  }

  const payload = {
    name: name.value.trim(),
    description: description.value.trim(),
  }
  submitting.value = true
  try {
    const saved = isEdit.value
      ? await api.patch<KnowledgeBase>(
          `/knowledge-bases/${encodeURIComponent(String(props.kbId ?? ''))}`,
          payload,
          { silent: true },
        )
      : await api.post<KnowledgeBase>(
          '/knowledge-bases',
          { name: payload.name, description: payload.description || undefined },
          { silent: true },
        )
    emit('saved', saved)
    emit('update:open', false)
    toast.success(isEdit.value ? '知识库信息已更新' : '知识库已创建', isEdit.value ? undefined : `「${saved.name}」已准备好，接下来添加文献或笔记。`)
  } catch (error) {
    submitError.value = describeActionError(error, '保存失败，请稍后重试。')
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppModal
    :open="open"
    :title="title"
    eyebrow="Knowledge Base"
    size="md"
    :close-on-overlay="!submitting"
    :hide-close="submitting"
    @update:open="emit('update:open', $event)"
  >
    <form id="kb-form" class="kb-form" novalidate @submit.prevent="submit">
      <div class="kb-form__note">
        <span class="kb-form__note-icon" aria-hidden="true"><BookOpen :size="16" :stroke-width="1.7" /></span>
        <p>
          {{
            isEdit
              ? '修改名称与简介不会影响已入库的文献与向量索引。'
              : '一个知识库可以收纳同一课题的文献、网页与笔记。创建后即可上传来源并等待解析。'
          }}
        </p>
      </div>

      <div class="field">
        <label class="label" for="kb-name">
          知识库名称
          <span class="optional">必填 · 1–{{ KB_NAME_MAX }} 字</span>
        </label>
        <input
          id="kb-name"
          ref="nameInput"
          v-model="name"
          class="input"
          type="text"
          name="kb-name"
          autocomplete="off"
          placeholder="例如：数字人文研究方法"
          :maxlength="KB_NAME_MAX"
          :aria-invalid="nameInvalid"
          :aria-describedby="nameError ? 'kb-name-error' : undefined"
          data-autofocus
          @blur="nameTouched = true"
        />
        <p v-if="nameError" id="kb-name-error" class="field-error" role="alert">{{ nameError }}</p>
      </div>

      <div class="field">
        <label class="label" for="kb-desc">
          简介
          <span class="optional">选填 · 最多 {{ KB_DESCRIPTION_MAX }} 字</span>
        </label>
        <textarea
          id="kb-desc"
          v-model="description"
          class="textarea"
          name="kb-description"
          rows="4"
          placeholder="用一两句话说明这个知识库收录什么、用于哪类研究，方便之后选择与检索。"
          :maxlength="KB_DESCRIPTION_MAX"
          :aria-invalid="descriptionInvalid"
          :aria-describedby="descriptionError ? 'kb-desc-error' : undefined"
          @blur="descriptionTouched = true"
        />
        <div class="kb-form__meta">
          <p v-if="descriptionError" id="kb-desc-error" class="field-error" role="alert">{{ descriptionError }}</p>
          <span class="field-hint tabular kb-form__count">{{ description.length }}/{{ KB_DESCRIPTION_MAX }}</span>
        </div>
      </div>

      <div v-if="submitError" class="alert alert-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ submitError }}</span>
      </div>
    </form>

    <template #footer>
      <button type="button" class="btn btn-ghost btn-sm" :disabled="submitting" @click="close">取消</button>
      <button type="submit" form="kb-form" class="btn btn-primary btn-sm" :disabled="submitting">
        <span v-if="submitting" class="spinner" aria-hidden="true" />
        {{ submitting ? '保存中…' : isEdit ? '保存修改' : '创建知识库' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.kb-form {
  display: flex;
  flex-direction: column;
  gap: 18px;
}

.kb-form__note {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 11px 13px;
  border-radius: 11px;
  background: var(--surface-sunk);
  border: 1px solid var(--line-soft);
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--ink-2);
}

.kb-form__note-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 26px;
  height: 26px;
  border-radius: 8px;
  color: var(--gold-deep);
  background: var(--gold-soft);
  border: 1px solid rgba(176, 138, 79, 0.22);
}

.kb-form__meta {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  min-height: 18px;
}

.kb-form__count {
  margin-left: auto;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
</style>
