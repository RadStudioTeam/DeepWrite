<script setup lang="ts">
import { computed, ref } from 'vue'
import {
  AlertCircle,
  CheckCircle2,
  ExternalLink,
  FileText,
  Globe,
  NotebookPen,
  Plus,
  RotateCw,
  Trash2,
} from 'lucide-vue-next'
import type { Id } from '~/types/api'
import type { Source } from '~/types/api'
import {
  describeActionError,
  isActiveSource,
  safeHttpUrl,
  sourceStatusLabel,
  sourceTypeLabel,
} from '~/utils/research'
import { formatBytes, formatDateTime } from '~/utils/format'
import ConfirmDialog from '~/components/ui/ConfirmDialog.vue'
import EmptyState from '~/components/ui/EmptyState.vue'

const props = defineProps<{
  kbId: Id
  sources: Source[]
  refreshing?: boolean
}>()

const emit = defineEmits<{
  (e: 'refresh'): void
  (e: 'retried', source: Source): void
  (e: 'deleted', source: Source): void
  (e: 'focus-add'): void
}>()

const api = useApi()
const toast = useToast()

const retryingId = ref('')
const actionError = ref('')
const deleteTarget = ref<Source | null>(null)
const deleting = ref(false)
const deleteError = ref('')

const activeCount = computed(() => props.sources.filter((source) => isActiveSource(source)).length)

const sourceIcon = (source: Source) => {
  if (source.type === 'url') return Globe
  if (source.type === 'note') return NotebookPen
  return FileText
}

function statusBadgeClass(status: Source['status']): string {
  if (status === 'ready') return 'badge-ok'
  if (status === 'failed') return 'badge-danger'
  return 'badge-warn'
}

function hostOf(uri: string | null | undefined): string {
  const safe = safeHttpUrl(uri)
  if (!safe) return ''
  try {
    return new URL(safe).hostname
  } catch {
    return ''
  }
}

function askDelete(source: Source): void {
  deleteError.value = ''
  deleteTarget.value = source
}

function onDeleteOpen(open: boolean): void {
  if (!open && deleting.value) return
  deleteTarget.value = open ? deleteTarget.value : null
  if (!open) deleteError.value = ''
}

async function retrySource(source: Source): Promise<void> {
  if (retryingId.value) return
  retryingId.value = String(source.id)
  actionError.value = ''
  try {
    const updated = await api.post<Source>(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/sources/${encodeURIComponent(String(source.id))}/retry`,
      undefined,
      { silent: true },
    )
    emit('retried', updated ?? { ...source, status: 'pending', error: null })
    toast.success('已重新提交解析', `「${source.title}」将重新进入解析队列。`)
  } catch (error) {
    actionError.value = describeActionError(error, '重试失败，请稍后重试。')
  } finally {
    retryingId.value = ''
  }
}

async function confirmDelete(): Promise<void> {
  const target = deleteTarget.value
  if (!target || deleting.value) return
  deleting.value = true
  deleteError.value = ''
  try {
    await api.delete(
      `/knowledge-bases/${encodeURIComponent(String(props.kbId))}/sources/${encodeURIComponent(String(target.id))}`,
      { silent: true },
    )
    emit('deleted', target)
    deleteTarget.value = null
    toast.success('来源已删除', `「${target.title}」及其知识片段已移除。`)
  } catch (error) {
    deleteError.value = describeActionError(error, '删除失败，请稍后重试。')
  } finally {
    deleting.value = false
  }
}
</script>

<template>
  <section class="card sources-card" aria-labelledby="sources-title">
    <header class="sources-head">
      <div class="sources-head__text">
        <p class="eyebrow no-rule">Sources</p>
        <h2 id="sources-title" class="sources-title serif">
          来源
          <span class="sources-title__count tabular">{{ sources.length }}</span>
        </h2>
        <p class="sources-sub">解析完成后，来源会被切分为知识片段并生成向量，供检索与研究助手引用。</p>
      </div>
      <div class="sources-head__tools">
        <span v-if="activeCount > 0" class="status status-warn sources-pending">
          <span class="spinner sources-pending__spinner" aria-hidden="true" />
          正在解析 {{ activeCount }} 个
        </span>
        <button
          type="button"
          class="btn btn-ghost btn-icon btn-sm"
          aria-label="刷新来源列表"
          title="刷新来源列表"
          :disabled="refreshing"
          @click="emit('refresh')"
        >
          <RotateCw :size="15" :stroke-width="1.8" :class="{ 'is-spinning': refreshing }" />
        </button>
      </div>
    </header>

    <div v-if="actionError" class="alert alert-error sources-alert" role="alert">
      <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
      <span>{{ actionError }}</span>
      <button type="button" class="sources-alert__dismiss" aria-label="关闭错误提示" @click="actionError = ''">关闭</button>
    </div>

    <EmptyState
      v-if="sources.length === 0"
      title="还没有任何来源"
      description="从「添加来源」面板上传文献、添加网页或写下第一段笔记。解析完成后，就可以检索并引用它们。"
      :icon="FileText"
    >
      <button type="button" class="btn btn-outline btn-sm" @click="emit('focus-add')">
        <Plus :size="14" :stroke-width="1.9" aria-hidden="true" />
        去添加来源
      </button>
    </EmptyState>

    <ul v-else class="source-list" aria-label="知识来源列表">
      <li v-for="source in sources" :key="source.id" class="source">
        <span class="source__icon" :class="`source__icon--${source.type}`" aria-hidden="true">
          <component :is="sourceIcon(source)" :size="18" :stroke-width="1.7" />
        </span>

        <div class="source__main">
          <div class="source__titleline">
            <h3 class="source__title">{{ source.title || '未命名来源' }}</h3>
            <span class="badge source__badge" :class="statusBadgeClass(source.status)">
              <span v-if="isActiveSource(source)" class="spinner source__spinner" aria-hidden="true" />
              <CheckCircle2 v-else-if="source.status === 'ready'" :size="12" :stroke-width="2" aria-hidden="true" />
              <AlertCircle v-else-if="source.status === 'failed'" :size="12" :stroke-width="2" aria-hidden="true" />
              {{ sourceStatusLabel(source.status) }}
            </span>
          </div>

          <div class="source__meta">
            <span class="source__type">{{ sourceTypeLabel(source.type) }}</span>
            <template v-if="source.type === 'url' && hostOf(source.uri)">
              <span class="source__dot" aria-hidden="true">·</span>
              <a
                v-if="safeHttpUrl(source.uri)"
                :href="safeHttpUrl(source.uri) ?? undefined"
                class="source__host"
                target="_blank"
                rel="noopener noreferrer"
                :title="`打开原网页：${source.uri}`"
              >
                {{ hostOf(source.uri) }}
                <ExternalLink :size="11" :stroke-width="1.8" aria-hidden="true" />
              </a>
            </template>
            <template v-else-if="source.type === 'file' && source.size_bytes">
              <span class="source__dot" aria-hidden="true">·</span>
              <span class="tabular">{{ formatBytes(source.size_bytes) }}</span>
            </template>
            <template v-if="source.status === 'ready'">
              <span class="source__dot" aria-hidden="true">·</span>
              <span class="tabular">{{ source.chunk_count ?? 0 }} 个片段</span>
            </template>
            <span class="source__dot" aria-hidden="true">·</span>
            <span class="tabular" :title="formatDateTime(source.created_at)">{{ formatDateTime(source.created_at) }}</span>
          </div>

          <p v-if="source.status === 'failed'" class="source__error" role="note">
            <AlertCircle :size="13" :stroke-width="1.9" aria-hidden="true" />
            <span>{{ source.error || '解析失败，请重试或检查文件内容。' }}</span>
          </p>
          <p v-else-if="isActiveSource(source)" class="source__progress">
            {{ source.status === 'pending' ? '已进入解析队列，等待处理…' : '正在提取正文、切分并生成向量…' }}
            页面会自动刷新状态。
          </p>
        </div>

        <div class="source__actions">
          <button
            v-if="source.status === 'failed'"
            type="button"
            class="btn btn-outline btn-sm source__retry"
            :disabled="retryingId === String(source.id)"
            :aria-label="`重试解析：${source.title}`"
            @click="retrySource(source)"
          >
            <span v-if="retryingId === String(source.id)" class="spinner" aria-hidden="true" />
            <RotateCw v-else :size="13" :stroke-width="1.9" aria-hidden="true" />
            {{ retryingId === String(source.id) ? '重试中…' : '重试' }}
          </button>
          <button
            type="button"
            class="btn btn-ghost btn-icon btn-sm source__delete"
            :aria-label="`删除来源：${source.title || '未命名来源'}`"
            title="删除来源"
            @click="askDelete(source)"
          >
            <Trash2 :size="15" :stroke-width="1.8" />
          </button>
        </div>
      </li>
    </ul>

    <ConfirmDialog
      :open="Boolean(deleteTarget)"
      title="删除这个来源？"
      :description="`删除「${deleteTarget?.title || '未命名来源'}」后，其已切分的知识片段与向量会一并移除，研究助手中的相关引用也会失效。`"
      confirm-label="删除来源"
      tone="danger"
      :loading="deleting"
      @update:open="onDeleteOpen"
      @confirm="confirmDelete"
    >
      <div v-if="deleteError" class="alert alert-error" role="alert">
        <AlertCircle :size="16" :stroke-width="1.8" aria-hidden="true" />
        <span>{{ deleteError }}</span>
      </div>
    </ConfirmDialog>
  </section>
</template>

<style scoped>
.sources-card {
  padding: 22px;
  border-radius: var(--r-lg);
  min-width: 0;
}

.sources-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  margin-bottom: 14px;
}

.sources-head__text {
  min-width: 0;
}

.sources-title {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin-top: 4px;
  font-size: 20px;
  font-weight: 600;
  letter-spacing: 0.02em;
}

.sources-title__count {
  font-family: var(--font-sans);
  font-size: 12px;
  font-weight: 550;
  color: var(--ink-3);
  padding: 1px 7px;
  border-radius: 999px;
  background: var(--surface-sunk);
  border: 1px solid var(--line);
}

.sources-sub {
  margin-top: 6px;
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--ink-3);
  max-width: 520px;
}

.sources-head__tools {
  display: flex;
  align-items: center;
  gap: 6px;
  flex: none;
}

.sources-pending {
  font-size: 11.5px;
  color: var(--warn);
}

.sources-pending__spinner {
  width: 11px;
  height: 11px;
  border-width: 1.5px;
}

.sources-alert {
  margin-bottom: 12px;
  align-items: center;
}

.sources-alert__dismiss {
  margin-left: auto;
  flex: none;
  font-size: 12px;
  color: inherit;
  text-decoration: underline;
  text-underline-offset: 2px;
  opacity: 0.75;
}

.sources-alert__dismiss:hover {
  opacity: 1;
}

.source-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}

.source {
  display: flex;
  align-items: flex-start;
  gap: 12px;
  padding: 14px 2px;
  border-top: 1px solid var(--line-soft);
  min-width: 0;
}

.source:first-child {
  border-top: 0;
  padding-top: 4px;
}

.source:last-child {
  padding-bottom: 2px;
}

.source__icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 38px;
  height: 38px;
  margin-top: 1px;
  border-radius: 11px;
  border: 1px solid var(--line);
  background: var(--surface-raised);
  color: var(--ink-2);
}

.source__icon--file {
  color: var(--gold-deep);
  background: var(--gold-soft);
  border-color: rgba(176, 138, 79, 0.24);
}

.source__icon--url {
  color: #42594b;
  background: var(--sage-soft);
  border-color: rgba(100, 118, 106, 0.22);
}

.source__icon--note {
  color: var(--cinnabar-ink);
  background: var(--cinnabar-soft);
  border-color: rgba(185, 74, 47, 0.16);
}

.source__main {
  flex: 1;
  min-width: 0;
}

.source__titleline {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 8px;
  min-width: 0;
}

.source__title {
  font-family: var(--font-serif);
  font-size: 15px;
  font-weight: 600;
  line-height: 1.45;
  letter-spacing: 0.01em;
  color: var(--ink);
  overflow-wrap: anywhere;
  min-width: 0;
}

.source__badge {
  flex: none;
  font-size: 11px;
  padding: 2px 7px;
}

.source__spinner {
  width: 10px;
  height: 10px;
  border-width: 1.5px;
}

.source__meta {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 4px 6px;
  margin-top: 4px;
  font-size: 11.5px;
  line-height: 1.6;
  color: var(--ink-3);
}

.source__dot {
  color: var(--ink-5);
}

.source__type {
  color: var(--ink-2);
  font-weight: 500;
}

.source__host {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  color: var(--gold-deep);
  border-bottom: 1px solid transparent;
  transition: border-color 0.15s ease, color 0.15s ease;
  max-width: 200px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.source__host:hover {
  color: var(--cinnabar-ink);
  border-bottom-color: currentColor;
}

.source__error {
  display: flex;
  align-items: flex-start;
  gap: 5px;
  margin-top: 7px;
  padding: 7px 9px;
  border-radius: 8px;
  background: var(--danger-soft);
  border: 1px solid rgba(178, 63, 43, 0.16);
  color: #7e2c1e;
  font-size: 12px;
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.source__error svg {
  flex: none;
  margin-top: 3px;
}

.source__progress {
  margin-top: 5px;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--warn);
  opacity: 0.9;
}

.source__actions {
  display: flex;
  align-items: center;
  gap: 2px;
  flex: none;
  margin-top: -3px;
}

.source__retry {
  height: 30px;
  padding: 0 10px;
  font-size: 12px;
  margin-right: 2px;
}

.source__delete {
  color: var(--ink-3);
}

.source__delete:hover {
  color: var(--danger);
  background: var(--danger-soft);
}

.is-spinning {
  animation: dw-spin 0.9s linear infinite;
}

@media (max-width: 560px) {
  .sources-card {
    padding: 16px;
  }

  .source {
    flex-wrap: wrap;
    gap: 10px;
  }

  .source__actions {
    width: 100%;
    justify-content: flex-end;
    padding-top: 2px;
  }

  .source__actions .source__delete {
    margin-left: auto;
  }

  .source__main {
    width: calc(100% - 50px);
    flex: 0 1 calc(100% - 50px);
  }
}
</style>
