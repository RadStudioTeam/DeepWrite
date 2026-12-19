<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { BookMarked } from 'lucide-vue-next'
import type { CitationStyle, Reference, ReferenceAuthor, ReferenceInput, ReferenceType } from '~/types/reference'
import { REFERENCE_TYPES } from '~/types/reference'
import {
  CITATION_STYLES,
  authorLines,
  formatReferenceEntry,
  parseAuthorLines,
} from '~/utils/references'
import { toApiError } from '~/utils/http'
import AppModal from '~/components/ui/AppModal.vue'

const props = withDefaults(
  defineProps<{
    open: boolean
    mode?: 'create' | 'edit'
    reference?: Reference | null
  }>(),
  { mode: 'create', reference: null },
)

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'saved', ref: Reference): void
}>()

const api = useApi()
const toast = useToast()

const key = ref('')
const type = ref<ReferenceType>('article')
const title = ref('')
const authorsText = ref('')
const editorsText = ref('')
const year = ref('')
const containerTitle = ref('')
const publisher = ref('')
const publisherPlace = ref('')
const institution = ref('')
const volume = ref('')
const issue = ref('')
const pages = ref('')
const edition = ref('')
const doi = ref('')
const url = ref('')
const isbn = ref('')
const note = ref('')
const submitError = ref('')
const submitting = ref(false)
const keyInput = ref<HTMLInputElement | null>(null)
const titleInput = ref<HTMLInputElement | null>(null)
const previewStyle = ref<CitationStyle>('gb7714')

const isEdit = computed(() => props.mode === 'edit')
const modalTitle = computed(() => (isEdit.value ? '编辑文献' : '新建文献'))
const venueLabel = computed(() =>
  type.value === 'article'
    ? '期刊名'
    : type.value === 'inproceedings' || type.value === 'incollection'
      ? '会议论文集 / 书名'
      : '来源 / 丛书',
)

function resetForm(): void {
  const ref = props.reference
  key.value = ref?.key ?? ''
  type.value = ref?.type ?? 'article'
  title.value = ref?.title ?? ''
  authorsText.value = authorLines(ref?.authors)
  editorsText.value = authorLines(ref?.editors)
  year.value = ref?.year ?? ''
  containerTitle.value = ref?.container_title ?? ''
  publisher.value = ref?.publisher ?? ''
  publisherPlace.value = ref?.publisher_place ?? ''
  institution.value = ref?.institution ?? ''
  volume.value = ref?.volume ?? ''
  issue.value = ref?.issue ?? ''
  pages.value = ref?.pages ?? ''
  edition.value = ref?.edition ?? ''
  doi.value = ref?.doi ?? ''
  url.value = ref?.url ?? ''
  isbn.value = ref?.isbn ?? ''
  note.value = ref?.note ?? ''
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

const previewReference = computed<Reference>(() => ({
  id: props.reference?.id ?? '',
  space_id: '',
  key: key.value.trim() || 'key',
  type: type.value,
  title: title.value.trim() || '题名',
  authors: parseAuthorLines(authorsText.value),
  editors: parseAuthorLines(editorsText.value),
  year: year.value.trim(),
  container_title: containerTitle.value.trim(),
  publisher: publisher.value.trim(),
  publisher_place: publisherPlace.value.trim(),
  institution: institution.value.trim(),
  volume: volume.value.trim(),
  issue: issue.value.trim(),
  pages: pages.value.trim(),
  edition: edition.value.trim(),
  doi: doi.value.trim(),
  url: url.value.trim(),
  isbn: isbn.value.trim(),
  note: note.value.trim(),
  created_by: '',
  created_at: '',
  updated_at: '',
}))

const previewText = computed(() => formatReferenceEntry(previewReference.value, previewStyle.value))

function buildPayload(): ReferenceInput {
  return {
    key: key.value.trim(),
    type: type.value,
    title: title.value.trim(),
    authors: parseAuthorLines(authorsText.value) as ReferenceAuthor[],
    editors: parseAuthorLines(editorsText.value),
    year: year.value.trim(),
    container_title: containerTitle.value.trim(),
    publisher: publisher.value.trim(),
    publisher_place: publisherPlace.value.trim(),
    institution: institution.value.trim(),
    volume: volume.value.trim(),
    issue: issue.value.trim(),
    pages: pages.value.trim(),
    edition: edition.value.trim(),
    doi: doi.value.trim(),
    url: url.value.trim(),
    isbn: isbn.value.trim(),
    note: note.value.trim(),
  }
}

async function submit(): Promise<void> {
  if (submitting.value) return
  submitError.value = ''
  if (!key.value.trim()) {
    submitError.value = '请填写引用键（正文中用 \\cite{键名} 引用）'
    await nextTick()
    keyInput.value?.focus()
    return
  }
  if (!title.value.trim()) {
    submitError.value = '请填写题名'
    await nextTick()
    titleInput.value?.focus()
    return
  }
  const payload = buildPayload()
  submitting.value = true
  try {
    const saved = isEdit.value
      ? await api.patch<Reference>(
          `/references/${encodeURIComponent(String(props.reference?.id ?? ''))}`,
          payload,
          { silent: true },
        )
      : await api.post<Reference>('/references', payload, { silent: true })
    emit('saved', saved)
    emit('update:open', false)
    toast.success(isEdit.value ? '文献已更新' : '文献已添加', isEdit.value ? undefined : `引用键：${saved.key}`)
  } catch (error) {
    const apiError = toApiError(error)
    submitError.value = apiError.message || '保存失败，请稍后重试。'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppModal
    :open="open"
    :title="modalTitle"
    eyebrow="Reference"
    size="lg"
    :close-on-overlay="!submitting"
    :hide-close="submitting"
    @update:open="emit('update:open', $event)"
  >
    <form id="reference-form" class="ref-form" novalidate @submit.prevent="submit">
      <div class="ref-form__note">
        <span class="ref-form__note-icon" aria-hidden="true"><BookMarked :size="16" :stroke-width="1.7" /></span>
        <p>引用键在同一空间内唯一（不区分大小写），在正文中输入 <code>\cite{键名}</code> 即可引用并自动生成参考文献表。</p>
      </div>

      <div class="ref-grid">
        <div class="field">
          <label class="label" for="ref-key">引用键 <span class="optional">必填</span></label>
          <input
            id="ref-key"
            ref="keyInput"
            v-model="key"
            class="input"
            type="text"
            name="reference-key"
            maxlength="64"
            autocomplete="off"
            placeholder="例如 smith2024"
            data-autofocus
          />
        </div>
        <div class="field">
          <label class="label" for="ref-type">文献类型</label>
          <select id="ref-type" v-model="type" class="input" name="reference-type">
            <option v-for="item in REFERENCE_TYPES" :key="item.value" :value="item.value">
              {{ item.label }}（{{ item.badge }}）
            </option>
          </select>
        </div>
      </div>

      <div class="field">
        <label class="label" for="ref-title">题名 <span class="optional">必填</span></label>
        <input
          id="ref-title"
          ref="titleInput"
          v-model="title"
          class="input"
          type="text"
          name="reference-title"
          maxlength="1000"
          autocomplete="off"
          placeholder="论文、专著或报告的完整题名"
        />
      </div>

      <div class="ref-grid">
        <div class="field">
          <label class="label" for="ref-authors">
            作者 <span class="optional">每行一位；英文用「姓, 名」</span>
          </label>
          <textarea
            id="ref-authors"
            v-model="authorsText"
            class="textarea"
            name="reference-authors"
            rows="3"
            placeholder="Smith, John&#10;张三"
          />
        </div>
        <div class="field">
          <label class="label" for="ref-editors">编者 <span class="optional">选填，每行一位</span></label>
          <textarea
            id="ref-editors"
            v-model="editorsText"
            class="textarea"
            name="reference-editors"
            rows="3"
            placeholder="Doe, Jane"
          />
        </div>
      </div>

      <div class="ref-grid ref-grid--3">
        <div class="field">
          <label class="label" for="ref-year">年份</label>
          <input id="ref-year" v-model="year" class="input" type="text" maxlength="32" placeholder="2024" />
        </div>
        <div class="field ref-span-2">
          <label class="label" for="ref-venue">{{ venueLabel }}</label>
          <input id="ref-venue" v-model="containerTitle" class="input" type="text" maxlength="500" />
        </div>
      </div>

      <div class="ref-grid ref-grid--3">
        <div class="field">
          <label class="label" for="ref-volume">卷</label>
          <input id="ref-volume" v-model="volume" class="input" type="text" maxlength="64" />
        </div>
        <div class="field">
          <label class="label" for="ref-issue">期</label>
          <input id="ref-issue" v-model="issue" class="input" type="text" maxlength="64" />
        </div>
        <div class="field">
          <label class="label" for="ref-pages">页码</label>
          <input id="ref-pages" v-model="pages" class="input" type="text" maxlength="128" placeholder="1--10" />
        </div>
      </div>

      <div class="ref-grid">
        <div class="field">
          <label class="label" for="ref-publisher">出版社 / 机构</label>
          <input id="ref-publisher" v-model="publisher" class="input" type="text" maxlength="500" />
        </div>
        <div class="field">
          <label class="label" for="ref-institution">学校 / 授予单位</label>
          <input id="ref-institution" v-model="institution" class="input" type="text" maxlength="500" />
        </div>
      </div>

      <div class="ref-grid ref-grid--3">
        <div class="field">
          <label class="label" for="ref-place">出版地</label>
          <input id="ref-place" v-model="publisherPlace" class="input" type="text" maxlength="300" />
        </div>
        <div class="field">
          <label class="label" for="ref-edition">版次</label>
          <input id="ref-edition" v-model="edition" class="input" type="text" maxlength="64" />
        </div>
        <div class="field">
          <label class="label" for="ref-isbn">ISBN</label>
          <input id="ref-isbn" v-model="isbn" class="input" type="text" maxlength="64" />
        </div>
      </div>

      <div class="ref-grid">
        <div class="field">
          <label class="label" for="ref-doi">DOI</label>
          <input id="ref-doi" v-model="doi" class="input" type="text" maxlength="256" placeholder="10.1000/xyz" />
        </div>
        <div class="field">
          <label class="label" for="ref-url">URL</label>
          <input id="ref-url" v-model="url" class="input" type="text" maxlength="2048" placeholder="https://..." />
        </div>
      </div>

      <div class="field">
        <label class="label" for="ref-note">备注 <span class="optional">选填</span></label>
        <textarea id="ref-note" v-model="note" class="textarea" rows="2" maxlength="2000" />
      </div>

      <div class="ref-preview">
        <div class="ref-preview__head">
          <span class="label">格式预览</span>
          <div class="ref-preview__styles" role="group" aria-label="预览样式">
            <button
              v-for="option in CITATION_STYLES"
              :key="option.value"
              type="button"
              class="ref-preview__style"
              :class="{ 'is-active': previewStyle === option.value }"
              :aria-pressed="previewStyle === option.value"
              @click="previewStyle = option.value"
            >
              {{ option.label }}
            </button>
          </div>
        </div>
        <p class="ref-preview__text">{{ previewText }}</p>
      </div>

      <p v-if="submitError" class="field-error ref-form__error" role="alert">{{ submitError }}</p>
    </form>

    <template #footer>
      <button type="button" class="btn btn-ghost" :disabled="submitting" @click="close">取消</button>
      <button type="submit" form="reference-form" class="btn btn-primary" :disabled="submitting">
        <span v-if="submitting" class="spinner" aria-hidden="true" />
        {{ submitting ? '保存中…' : isEdit ? '保存修改' : '添加文献' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.ref-form {
  display: flex;
  flex-direction: column;
  gap: 13px;
}

.ref-form__note {
  display: flex;
  gap: 9px;
  padding: 10px 12px;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
  background: var(--surface-sunk);
  font-size: 12px;
  line-height: 1.65;
  color: var(--ink-2);
}

.ref-form__note code {
  font-family: var(--font-mono);
  font-size: 11.5px;
  color: var(--cinnabar-ink);
}

.ref-form__note-icon {
  flex: none;
  color: var(--cinnabar-ink);
  margin-top: 1px;
}

.ref-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.ref-grid--3 {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}

.ref-span-2 {
  grid-column: span 2;
}

.ref-preview {
  padding: 10px 12px;
  border: 1px dashed var(--line-strong);
  border-radius: 10px;
  background: rgba(255, 253, 249, 0.7);
}

.ref-preview__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 6px;
}

.ref-preview__styles {
  display: flex;
  gap: 4px;
}

.ref-preview__style {
  padding: 2px 7px;
  border-radius: 6px;
  border: 1px solid var(--line-soft);
  background: var(--surface-sunk);
  font-size: 10.5px;
  font-weight: 600;
  color: var(--ink-3);
}

.ref-preview__style.is-active {
  background: var(--cinnabar-soft);
  border-color: rgba(185, 74, 47, 0.35);
  color: var(--cinnabar-ink);
}

.ref-preview__text {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-2);
  overflow-wrap: anywhere;
}

.ref-form__error {
  margin: 0;
}

@media (max-width: 640px) {
  .ref-grid,
  .ref-grid--3 {
    grid-template-columns: minmax(0, 1fr);
  }

  .ref-span-2 {
    grid-column: auto;
  }
}
</style>
