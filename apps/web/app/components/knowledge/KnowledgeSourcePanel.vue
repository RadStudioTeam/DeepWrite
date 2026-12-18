<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import {
  AlertCircle,
  FileText,
  FileUp,
  Link2,
  PenLine,
  UploadCloud,
  X,
} from 'lucide-vue-next'
import type { Id } from '~/types/api'
import type { Source } from '~/types/api'
import { formatBytes } from '~/utils/format'
import {
  NOTE_CONTENT_MAX,
  NOTE_TITLE_MAX,
  UPLOAD_ACCEPT,
  describeActionError,
  describeUploadError,
  fileExtensionOf,
  resolveUploadLimit,
  validateHttpUrl,
  validateNoteContent,
  validateNoteTitle,
  validateUploadFile,
} from '~/utils/research'

const props = defineProps<{ kbId: Id }>()

const emit = defineEmits<{ (e: 'added', source: Source): void }>()

type AddTab = 'file' | 'url' | 'note'

const api = useApi()
const toast = useToast()
const runtime = useRuntimeMeta()

const maxBytes = computed(() => resolveUploadLimit(runtime.meta))
const maxBytesLabel = computed(() => formatBytes(maxBytes.value))

const tab = ref<AddTab>('file')

const TABS: Array<{ key: AddTab; label: string; icon: typeof FileUp }> = [
  { key: 'file', label: '文件上传', icon: FileUp },
  { key: 'url', label: '网页链接', icon: Link2 },
  { key: 'note', label: '手写笔记', icon: PenLine },
]

/* ------------------------------ File upload ------------------------------ */

const file = ref<File | null>(null)
const fileError = ref('')
const fileInput = ref<HTMLInputElement | null>(null)
const uploading = ref(false)
const dragDepth = ref(0)
const dragging = ref(false)

const fileExtLabel = computed(() => {
  const ext = fileExtensionOf(file.value?.name || '').replace('.', '')
  return ext ? ext.toUpperCase() : '文件'
})

function clearFile(): void {
  file.value = null
  fileError.value = ''
  if (fileInput.value) fileInput.value.value = ''
}

function selectFile(candidate: File | null): void {
  if (!candidate) return
  const problem = validateUploadFile(candidate, maxBytes.value)
  if (problem) {
    file.value = null
    fileError.value = problem
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  file.value = candidate
  fileError.value = ''
}

function onFilePick(event: Event): void {
  const input = event.target as HTMLInputElement
  selectFile(input.files?.[0] ?? null)
}

function onDragEnter(event: DragEvent): void {
  if (!event.dataTransfer?.types?.includes('Files')) return
  event.preventDefault()
  dragDepth.value += 1
  dragging.value = true
}

function onDragOver(event: DragEvent): void {
  if (!event.dataTransfer?.types?.includes('Files')) return
  event.preventDefault()
  if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy'
}

function onDragLeave(): void {
  dragDepth.value = Math.max(0, dragDepth.value - 1)
  if (dragDepth.value === 0) dragging.value = false
}

function onDrop(event: DragEvent): void {
  event.preventDefault()
  dragDepth.value = 0
  dragging.value = false
  if (uploading.value) return
  const files = event.dataTransfer?.files
  if (!files || files.length === 0) return
  if (files.length > 1) {
    file.value = null
    fileError.value = '一次只能上传一个文件，请逐个添加。'
    if (fileInput.value) fileInput.value.value = ''
    return
  }
  selectFile(files[0] ?? null)
}

async function submitFile(): Promise<void> {
  if (uploading.value) return
  if (!file.value) {
    fileError.value = '请先选择要上传的文件。'
    return
  }
  const problem = validateUploadFile(file.value, maxBytes.value)
  if (problem) {
    fileError.value = problem
    return
  }
  const current = file.value
  uploading.value = true
  fileError.value = ''
  try {
    const form = new FormData()
    form.append('file', current, current.name)
    const source = await api.post<Source>(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/sources/file`,
      form,
      { silent: true },
    )
    emit('added', source)
    toast.success('已提交解析', `「${source.title}」正在后台解析，就绪后即可检索与引用。`)
    clearFile()
  } catch (error) {
    fileError.value = describeUploadError(error, maxBytes.value)
  } finally {
    uploading.value = false
  }
}

/* ------------------------------ URL source ------------------------------ */

const url = ref('')
const urlTouched = ref(false)
const urlFieldError = ref('')
const addingUrl = ref(false)
const urlError = ref('')
const urlInput = ref<HTMLInputElement | null>(null)

async function submitUrl(): Promise<void> {
  if (addingUrl.value) return
  urlTouched.value = true
  const problem = validateHttpUrl(url.value)
  urlFieldError.value = problem || ''
  urlError.value = ''
  if (problem) {
    urlInput.value?.focus()
    return
  }
  addingUrl.value = true
  try {
    const source = await api.post<Source>(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/sources/url`,
      { url: url.value.trim() },
      { silent: true },
    )
    emit('added', source)
    toast.success('已添加网页', '正在抓取页面正文并解析标题，完成后即可检索与引用。')
    url.value = ''
    urlTouched.value = false
  } catch (error) {
    urlError.value = describeActionError(error, '添加网页失败，请检查链接后重试。')
  } finally {
    addingUrl.value = false
  }
}

/* ------------------------------ Note source ------------------------------ */

const noteTitle = ref('')
const noteContent = ref('')
const noteTitleTouched = ref(false)
const noteContentTouched = ref(false)
const savingNote = ref(false)
const noteError = ref('')
const noteContentInput = ref<HTMLTextAreaElement | null>(null)

const noteTitleError = computed(() => (noteTitleTouched.value ? validateNoteTitle(noteTitle.value) : null))
const noteContentError = computed(() => (noteContentTouched.value ? validateNoteContent(noteContent.value) : null))

async function submitNote(): Promise<void> {
  if (savingNote.value) return
  noteTitleTouched.value = true
  noteContentTouched.value = true
  const titleProblem = validateNoteTitle(noteTitle.value)
  const contentProblem = validateNoteContent(noteContent.value)
  noteError.value = ''
  if (titleProblem || contentProblem) {
    noteError.value = titleProblem || contentProblem || ''
    if (contentProblem) {
      await nextTick()
      noteContentInput.value?.focus()
    }
    return
  }
  savingNote.value = true
  try {
    const payload: { title?: string; content: string } = { content: noteContent.value.trim() }
    if (noteTitle.value.trim()) payload.title = noteTitle.value.trim()
    const source = await api.post<Source>(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/sources/text`,
      payload,
      { silent: true },
    )
    emit('added', source)
    toast.success('笔记已保存', `「${source.title}」正在切分与向量化，稍后即可检索。`)
    noteTitle.value = ''
    noteContent.value = ''
    noteTitleTouched.value = false
    noteContentTouched.value = false
  } catch (error) {
    noteError.value = describeActionError(error, '保存笔记失败，请稍后重试。')
  } finally {
    savingNote.value = false
  }
}

/* ------------------------------ Reset on KB change ------------------------------ */

watch(
  () => props.kbId,
  () => {
    if (uploading.value || addingUrl.value || savingNote.value) return
    clearFile()
    url.value = ''
    urlTouched.value = false
    urlFieldError.value = ''
    urlError.value = ''
    noteTitle.value = ''
    noteContent.value = ''
    noteTitleTouched.value = false
    noteContentTouched.value = false
    noteError.value = ''
  },
)
</script>

<template>
  <section class="card card-warm add-panel" aria-labelledby="add-source-title">
    <header class="add-panel__head">
      <div>
        <p class="eyebrow no-rule">Add Sources</p>
        <h2 id="add-source-title" class="add-panel__title serif">添加来源</h2>
        <p class="add-panel__sub">文献、网页或手写笔记，解析完成后都会成为可检索、可引用的知识片段。</p>
      </div>
    </header>

    <div class="add-tabs" role="tablist" aria-label="添加来源方式">
      <button
        v-for="item in TABS"
        :id="`add-tab-${item.key}`"
        :key="item.key"
        type="button"
        role="tab"
        class="add-tab"
        :class="{ 'is-active': tab === item.key }"
        :aria-selected="tab === item.key"
        :aria-controls="`add-panel-${item.key}`"
        @click="tab = item.key"
      >
        <component :is="item.icon" :size="15" :stroke-width="1.8" aria-hidden="true" />
        {{ item.label }}
      </button>
    </div>

    <!-- File upload -->
    <div v-show="tab === 'file'" id="add-panel-file" role="tabpanel" aria-labelledby="add-tab-file" class="add-body">
      <label
        class="dropzone"
        :class="{ 'is-dragging': dragging, 'is-disabled': uploading }"
        for="kb-file-input"
        @dragenter="onDragEnter"
        @dragover="onDragOver"
        @dragleave="onDragLeave"
        @drop="onDrop"
      >
        <span class="dropzone__icon" aria-hidden="true"><UploadCloud :size="22" :stroke-width="1.6" /></span>
        <span class="dropzone__title">把文件拖到这里，或<strong>选择文件</strong></span>
        <span class="dropzone__hint">支持 PDF、DOCX、Markdown、TXT、HTML、CSV，单个文件不超过 {{ maxBytesLabel }}</span>
        <span class="btn btn-outline btn-sm dropzone__btn" aria-hidden="true">
          <UploadCloud :size="14" :stroke-width="1.8" />
          选择文件
        </span>
        <input
          id="kb-file-input"
          ref="fileInput"
          class="sr-only"
          type="file"
          name="file"
          :accept="UPLOAD_ACCEPT"
          :disabled="uploading"
          aria-label="选择文件"
          @change="onFilePick"
        />
      </label>

      <div v-if="file" class="picked">
        <span class="picked__icon" aria-hidden="true"><FileText :size="18" :stroke-width="1.7" /></span>
        <span class="picked__text">
          <span class="picked__name truncate">{{ file.name }}</span>
          <span class="picked__meta">{{ fileExtLabel }} · {{ formatBytes(file.size) }}</span>
        </span>
        <button
          type="button"
          class="btn btn-ghost btn-icon btn-sm picked__remove"
          :disabled="uploading"
          aria-label="移除已选文件"
          title="移除已选文件"
          @click="clearFile"
        >
          <X :size="15" :stroke-width="1.9" />
        </button>
      </div>

      <div v-if="fileError" class="alert alert-error add-alert" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ fileError }}</span>
      </div>

      <div class="add-actions">
        <button type="button" class="btn btn-primary add-submit" :disabled="uploading || !file" @click="submitFile">
          <span v-if="uploading" class="spinner" aria-hidden="true" />
          <FileUp v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
          {{ uploading ? '上传解析中…' : '上传文件' }}
        </button>
        <p class="add-note">解析后的文本会按约 900 字切分并生成向量，供检索与问答引用。</p>
      </div>
    </div>

    <!-- URL -->
    <div v-show="tab === 'url'" id="add-panel-url" role="tabpanel" aria-labelledby="add-tab-url" class="add-body">
      <form class="add-form" novalidate @submit.prevent="submitUrl">
        <div class="field">
          <label class="label" for="kb-url-input">
            网页链接
            <span class="optional">http / https</span>
          </label>
          <input
            id="kb-url-input"
            ref="urlInput"
            v-model="url"
            class="input"
            type="url"
            name="url"
            inputmode="url"
            autocomplete="off"
            placeholder="https://example.com/article"
            :aria-invalid="Boolean(urlFieldError)"
            :aria-describedby="urlFieldError ? 'kb-url-error' : 'kb-url-hint'"
            @blur="urlTouched = true"
            @input="urlFieldError = ''"
          />
          <p v-if="urlFieldError" id="kb-url-error" class="field-error" role="alert">{{ urlFieldError }}</p>
          <p v-else id="kb-url-hint" class="field-hint">
            仅支持公网可访问的 http/https 页面；内网、本机等地址会被安全策略拦截。后台会抓取正文并解析标题。
          </p>
        </div>

        <div v-if="urlError" class="alert alert-error" role="alert">
          <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ urlError }}</span>
        </div>

        <div class="add-actions">
          <button type="submit" class="btn btn-primary add-submit" :disabled="addingUrl">
            <span v-if="addingUrl" class="spinner" aria-hidden="true" />
            <Link2 v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
            {{ addingUrl ? '正在提交…' : '添加网页' }}
          </button>
          <p class="add-note">如果页面拒绝抓取或正文为空，来源会标记为「解析失败」并给出原因。</p>
        </div>
      </form>
    </div>

    <!-- Note -->
    <div v-show="tab === 'note'" id="add-panel-note" role="tabpanel" aria-labelledby="add-tab-note" class="add-body">
      <form class="add-form" novalidate @submit.prevent="submitNote">
        <div class="field">
          <label class="label" for="kb-note-title">
            笔记标题
            <span class="optional">选填 · 最多 {{ NOTE_TITLE_MAX }} 字</span>
          </label>
          <input
            id="kb-note-title"
            v-model="noteTitle"
            class="input"
            type="text"
            name="note-title"
            autocomplete="off"
            placeholder="不填则自动命名为「笔记 · 日期」"
            :maxlength="NOTE_TITLE_MAX"
            :aria-invalid="Boolean(noteTitleError)"
            @blur="noteTitleTouched = true"
          />
          <p v-if="noteTitleError" class="field-error" role="alert">{{ noteTitleError }}</p>
        </div>

        <div class="field">
          <label class="label" for="kb-note-content">
            笔记内容
            <span class="optional">必填 · 最多 {{ NOTE_CONTENT_MAX.toLocaleString('zh-CN') }} 字</span>
          </label>
          <textarea
            id="kb-note-content"
            ref="noteContentInput"
            v-model="noteContent"
            class="textarea note-textarea"
            name="note-content"
            rows="7"
            placeholder="写下田野观察、阅读批注、访谈摘录，或一段尚未成文的论点……"
            :aria-invalid="Boolean(noteContentError)"
            @blur="noteContentTouched = true"
          />
          <div class="add-field-meta">
            <p v-if="noteContentError" class="field-error" role="alert">{{ noteContentError }}</p>
            <span class="field-hint tabular add-count">{{ noteContent.length.toLocaleString('zh-CN') }} 字</span>
          </div>
        </div>

        <div v-if="noteError" class="alert alert-error" role="alert">
          <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
          <span>{{ noteError }}</span>
        </div>

        <div class="add-actions">
          <button type="submit" class="btn btn-primary add-submit" :disabled="savingNote">
            <span v-if="savingNote" class="spinner" aria-hidden="true" />
            <PenLine v-else :size="15" :stroke-width="1.8" aria-hidden="true" />
            {{ savingNote ? '保存中…' : '保存笔记' }}
          </button>
          <p class="add-note">笔记会直接作为文本入库并切分，适合记录尚未成文的思路。</p>
        </div>
      </form>
    </div>
  </section>
</template>

<style scoped>
.add-panel {
  padding: 22px;
  border-radius: var(--r-lg);
}

.add-panel__head {
  margin-bottom: 16px;
}

.add-panel__title {
  margin-top: 4px;
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.add-panel__sub {
  margin-top: 6px;
  font-size: 12.5px;
  line-height: 1.7;
  color: var(--ink-3);
}

.add-tabs {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 4px;
  padding: 4px;
  margin-bottom: 18px;
  background: var(--paper-2);
  border: 1px solid var(--line-soft);
  border-radius: 11px;
}

.add-tab {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  height: 34px;
  padding: 0 6px;
  border-radius: 8px;
  font-size: 12.5px;
  font-weight: 550;
  color: var(--ink-2);
  white-space: nowrap;
  transition: background-color 0.16s ease, color 0.16s ease, box-shadow 0.16s ease;
}

.add-tab:hover {
  color: var(--ink);
  background: rgba(255, 253, 249, 0.6);
}

.add-tab.is-active {
  color: var(--ink);
  background: var(--surface-raised);
  box-shadow: var(--shadow-sm);
}

.add-tab.is-active svg {
  color: var(--cinnabar);
}

.add-body {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.dropzone {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 7px;
  padding: 24px 18px 20px;
  text-align: center;
  border: 1.5px dashed var(--line-strong);
  border-radius: 14px;
  background:
    radial-gradient(80% 80% at 50% 0%, rgba(176, 138, 79, 0.08), transparent 70%),
    var(--surface-raised);
  cursor: pointer;
  transition: border-color 0.16s ease, background-color 0.16s ease, box-shadow 0.16s ease;
}

.dropzone:hover,
.dropzone:focus-within {
  border-color: rgba(185, 74, 47, 0.5);
  box-shadow: 0 0 0 3px rgba(185, 74, 47, 0.08);
}

.dropzone.is-dragging {
  border-color: var(--cinnabar);
  background: var(--cinnabar-wash);
  box-shadow: 0 0 0 4px rgba(185, 74, 47, 0.1);
}

.dropzone.is-disabled {
  cursor: progress;
  opacity: 0.75;
}

.dropzone__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 46px;
  height: 46px;
  border-radius: 13px;
  color: var(--cinnabar-ink);
  background: var(--cinnabar-soft);
  border: 1px solid rgba(185, 74, 47, 0.16);
}

.dropzone__title {
  font-size: 13.5px;
  color: var(--ink-2);
}

.dropzone__title strong {
  color: var(--cinnabar-ink);
  font-weight: 600;
}

.dropzone__hint {
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
  max-width: 300px;
}

.dropzone__btn {
  margin-top: 4px;
  pointer-events: none;
}

.picked {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 10px 9px 12px;
  background: var(--surface-raised);
  border: 1px solid var(--line);
  border-radius: 11px;
}

.picked__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 34px;
  height: 34px;
  border-radius: 9px;
  background: var(--gold-soft);
  color: var(--gold-deep);
}

.picked__text {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  gap: 1px;
}

.picked__name {
  font-size: 13px;
  font-weight: 550;
  color: var(--ink);
}

.picked__meta {
  font-size: 11.5px;
  color: var(--ink-3);
  font-variant-numeric: tabular-nums;
}

.picked__remove {
  flex: none;
  color: var(--ink-3);
}

.add-alert {
  align-items: flex-start;
}

.add-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.note-textarea {
  min-height: 168px;
  line-height: 1.8;
}

.add-field-meta {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  min-height: 18px;
}

.add-count {
  margin-left: auto;
  white-space: nowrap;
}

.add-actions {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.add-submit {
  align-self: flex-start;
}

.add-note {
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--ink-3);
}

@media (max-width: 480px) {
  .add-panel {
    padding: 16px;
  }

  .add-tab {
    font-size: 12px;
    gap: 4px;
  }

  .add-submit {
    align-self: stretch;
  }
}
</style>
