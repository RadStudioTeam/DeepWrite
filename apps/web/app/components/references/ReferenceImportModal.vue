<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { AlertCircle, FileUp, Upload } from 'lucide-vue-next'
import type { ReferenceImportResult } from '~/types/reference'
import { toApiError } from '~/utils/http'
import AppModal from '~/components/ui/AppModal.vue'

const props = defineProps<{ open: boolean }>()

const emit = defineEmits<{
  (e: 'update:open', value: boolean): void
  (e: 'imported', result: ReferenceImportResult): void
}>()

const api = useApi()
const toast = useToast()

const format = ref<'auto' | 'bibtex' | 'csljson'>('auto')
const content = ref('')
const fileName = ref('')
const submitting = ref(false)
const submitError = ref('')
const result = ref<ReferenceImportResult | null>(null)
const fileInput = ref<HTMLInputElement | null>(null)

const canSubmit = computed(() => content.value.trim().length > 0 && !submitting.value)
const hasResult = computed(() => result.value !== null)

function reset(): void {
  format.value = 'auto'
  content.value = ''
  fileName.value = ''
  submitting.value = false
  submitError.value = ''
  result.value = null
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

function pickFile(): void {
  fileInput.value?.click()
}

async function onFileChange(event: Event): Promise<void> {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (file.size > 2 * 1024 * 1024) {
    submitError.value = '文件不能超过 2 MB'
    return
  }
  try {
    content.value = await file.text()
    fileName.value = file.name
    const lower = file.name.toLowerCase()
    format.value = lower.endsWith('.json') ? 'csljson' : lower.endsWith('.bib') || lower.endsWith('.bibtex') ? 'bibtex' : 'auto'
    submitError.value = ''
    result.value = null
  } catch {
    submitError.value = '文件读取失败，请重试或直接粘贴内容。'
  }
}

async function submit(): Promise<void> {
  if (!canSubmit.value) return
  submitting.value = true
  submitError.value = ''
  result.value = null
  try {
    const imported = await api.post<ReferenceImportResult>(
      '/references/import',
      { format: format.value, content: content.value },
      { silent: true },
    )
    result.value = imported
    emit('imported', imported)
    toast.success('导入完成', `新增 ${imported.created} 条，更新 ${imported.updated} 条${imported.skipped ? `，跳过 ${imported.skipped} 条` : ''}`)
  } catch (error) {
    const apiError = toApiError(error)
    submitError.value = apiError.message || '导入失败，请检查内容格式后重试。'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <AppModal
    :open="open"
    title="导入文献"
    eyebrow="Import"
    size="lg"
    :close-on-overlay="!submitting"
    :hide-close="submitting"
    @update:open="emit('update:open', $event)"
  >
    <div class="imp">
      <div class="imp__note">
        <span class="imp__note-icon" aria-hidden="true"><Upload :size="16" :stroke-width="1.7" /></span>
        <p>
          支持 BibTeX（.bib）与 CSL-JSON（.json）。同引用键的文献会被更新，缺失题名或引用键的条目会跳过并列出原因；单次导入不超过 2 MB。
        </p>
      </div>

      <div class="imp__row">
        <div class="field imp__format">
          <label class="label" for="ref-import-format">格式</label>
          <select id="ref-import-format" v-model="format" class="input" :disabled="submitting">
            <option value="auto">自动识别</option>
            <option value="bibtex">BibTeX</option>
            <option value="csljson">CSL-JSON</option>
          </select>
        </div>
        <div class="imp__file">
          <button type="button" class="btn btn-outline btn-sm" :disabled="submitting" @click="pickFile">
            <FileUp :size="14" :stroke-width="1.9" aria-hidden="true" />
            选择文件
          </button>
          <span v-if="fileName" class="imp__filename">{{ fileName }}</span>
          <input
            ref="fileInput"
            class="sr-only"
            type="file"
            accept=".bib,.bibtex,.json,.txt,text/plain,application/json"
            tabindex="-1"
            aria-hidden="true"
            @change="onFileChange"
          />
        </div>
      </div>

      <div class="field">
        <label class="label" for="ref-import-content">文献内容</label>
        <textarea
          id="ref-import-content"
          v-model="content"
          class="textarea imp__textarea"
          rows="10"
          spellcheck="false"
          :disabled="submitting"
          placeholder="@article{smith2024,&#10;  author = {Smith, John},&#10;  title = {Attention Is All You Need},&#10;  journal = {NeurIPS},&#10;  year = {2017}&#10;}"
        />
      </div>

      <p v-if="submitError" class="field-error imp__error" role="alert">
        <AlertCircle :size="14" :stroke-width="1.9" aria-hidden="true" />
        {{ submitError }}
      </p>

      <div v-if="hasResult" class="imp-result" role="status">
        <p class="imp-result__summary">
          新增 <strong>{{ result!.created }}</strong> 条 · 更新 <strong>{{ result!.updated }}</strong> 条 · 跳过 <strong>{{ result!.skipped }}</strong> 条
        </p>
        <ul v-if="result!.errors.length > 0" class="imp-result__errors">
          <li v-for="(item, idx) in result!.errors" :key="`${idx}-${item.index}`">
            第 {{ item.index }} 条<template v-if="item.key">（{{ item.key }}）</template>：{{ item.message }}
          </li>
        </ul>
      </div>
    </div>

    <template #footer>
      <button type="button" class="btn btn-ghost" :disabled="submitting" @click="close">
        {{ hasResult ? '完成' : '取消' }}
      </button>
      <button type="button" class="btn btn-primary" :disabled="!canSubmit" @click="submit">
        <span v-if="submitting" class="spinner" aria-hidden="true" />
        {{ submitting ? '导入中…' : hasResult ? '再次导入' : '开始导入' }}
      </button>
    </template>
  </AppModal>
</template>

<style scoped>
.imp {
  display: flex;
  flex-direction: column;
  gap: 13px;
}

.imp__note {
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

.imp__note-icon {
  flex: none;
  color: var(--cinnabar-ink);
  margin-top: 1px;
}

.imp__row {
  display: flex;
  align-items: flex-end;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}

.imp__format {
  width: 180px;
}

.imp__file {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.imp__filename {
  font-size: 11.5px;
  color: var(--ink-3);
  overflow-wrap: anywhere;
}

.imp__textarea {
  font-family: var(--font-mono);
  font-size: 12.5px;
  line-height: 1.65;
  resize: vertical;
}

.imp__error {
  display: flex;
  align-items: flex-start;
  gap: 6px;
  margin: 0;
}

.imp-result {
  padding: 10px 12px;
  border: 1px solid var(--line-soft);
  border-radius: 10px;
  background: var(--surface-sunk);
}

.imp-result__summary {
  margin: 0;
  font-size: 12.5px;
  color: var(--ink-2);
}

.imp-result__errors {
  margin: 8px 0 0;
  padding-left: 18px;
  font-size: 11.5px;
  line-height: 1.65;
  color: var(--danger);
  max-height: 150px;
  overflow-y: auto;
}
</style>
