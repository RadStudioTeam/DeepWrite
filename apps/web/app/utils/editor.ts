/**
 * Pure helpers for the docs list, editor autosave and AI copilot.
 * No CodeMirror imports here — editor internals live behind `DocumentEditor.vue`.
 */
import { toApiError } from '~/utils/http'
import type {
  ComposeAction,
  ComposeActionOption,
  ComposeErrorInfo,
  ComposeRequest,
} from '~/types/editor'

export const DOC_TITLE_MAX = 160
export const INSTRUCTION_MAX = 2000
export const CONTEXT_MAX = 8000
export const COMPOSE_TEXT_MAX = 12000
export const DEFAULT_DOC_TITLE = '未命名文档'

/* ------------------------------ Word count ------------------------------ */

/**
 * Counts Han characters (one each) plus runs of Latin letters/digits (one word
 * each), mirroring `extract.WordCount` on the server. The server counts the
 * LaTeX plain-text projection; the editor counts the same projection for
 * instant feedback.
 */
export function countWords(text: string | null | undefined): number {
  const input = text || ''
  let count = 0
  let inWord = false
  for (const char of input) {
    const code = char.codePointAt(0) ?? 0
    if (isHan(code)) {
      count += 1
      inWord = false
    } else if (isLetterOrDigit(code)) {
      if (!inWord) {
        count += 1
        inWord = true
      }
    } else {
      inWord = false
    }
  }
  return count
}

function isHan(code: number): boolean {
  return (
    (code >= 0x4e00 && code <= 0x9fff) ||
    (code >= 0x3400 && code <= 0x4dbf) ||
    (code >= 0xf900 && code <= 0xfaff) ||
    (code >= 0x20000 && code <= 0x2ebef) ||
    (code >= 0x30000 && code <= 0x323af)
  )
}

function isLetterOrDigit(code: number): boolean {
  if (code >= 0x30 && code <= 0x39) return true // 0-9
  if (code >= 0x41 && code <= 0x5a) return true // A-Z
  if (code >= 0x61 && code <= 0x7a) return true // a-z
  // Latin-1 supplement letters, Latin extended, Greek, Cyrillic, and full-width forms.
  if (code >= 0x00c0 && code <= 0x024f) return true
  if (code >= 0x0370 && code <= 0x03ff) return true
  if (code >= 0x0400 && code <= 0x04ff) return true
  if (code >= 0xff10 && code <= 0xff19) return true
  if (code >= 0xff21 && code <= 0xff3a) return true
  if (code >= 0xff41 && code <= 0xff5a) return true
  return false
}

/* ------------------------------ Legacy Markdown preview ------------------------------ */

/**
 * Strip Markdown syntax for safe plain-text previews of legacy documents
 * (versions restored from before the LaTeX editor, etc.). LaTeX previews use
 * `latexToPlainPreview`. Line structure is preserved for `white-space: pre-wrap`.
 */
export function markdownToPlainPreview(md: string | null | undefined): string {
  return (md || '')
    .replace(/\r\n?/g, '\n')
    .replace(/```[^\n]*\n([\s\S]*?)```/g, '$1')
    .replace(/`([^`\n]+)`/g, '$1')
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, '$1（$2）')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/^\s{0,3}>\s?/gm, '')
    .replace(/^\s{0,3}[-*+]\s+/gm, '· ')
    .replace(/^\s{0,3}(\d+)[.)]\s+/gm, '$1. ')
    .replace(/^\s{0,3}([-*_])(?:\s*\1){2,}\s*$/gm, '')
    .replace(/(\*\*|__)(.*?)\1/g, '$2')
    .replace(/(?<![\w*])\*(?!\s)([^*\n]+?)\*(?![\w*])/g, '$1')
    .replace(/(?<![\w_])_(?!\s)([^_\n]+?)_(?![\w_])/g, '$1')
    .replace(/~~(.*?)~~/g, '$1')
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/* ------------------------------ Titles ------------------------------ */

export function normalizeDocTitle(raw: string | null | undefined): string {
  const title = (raw || '').replace(/\s+/g, ' ').trim()
  return title || DEFAULT_DOC_TITLE
}

/** Returns an inline validation message, or null when the title is acceptable. */
export function validateDocTitle(raw: string | null | undefined): string | null {
  const title = (raw || '').trim()
  if (!title) return '请输入文档标题'
  if (title.length > DOC_TITLE_MAX) return `标题不能超过 ${DOC_TITLE_MAX} 个字符`
  return null
}

/* ------------------------------ Compose actions ------------------------------ */

export const COMPOSE_ACTION_OPTIONS: ComposeActionOption[] = [
  {
    value: 'continue',
    label: '续写',
    hint: '顺着光标前的文字继续写下去',
    requiresSelection: false,
    maxTokens: 800,
    acceptLabel: '插入到文档',
  },
  {
    value: 'rewrite',
    label: '改写',
    hint: '按补充要求重写选中的文字',
    requiresSelection: true,
    maxTokens: 1000,
    acceptLabel: '替换选区',
  },
  {
    value: 'polish',
    label: '润色',
    hint: '让选中的文字更凝练、流畅',
    requiresSelection: true,
    maxTokens: 1000,
    acceptLabel: '替换选区',
  },
  {
    value: 'outline',
    label: '生成大纲',
    hint: '根据选区、补充要求或全文脉络生成结构化提纲',
    requiresSelection: false,
    maxTokens: 1200,
    acceptLabel: '插入到文档',
  },
  {
    value: 'custom',
    label: '自定义',
    hint: '按你的指令生成内容，可结合选区',
    requiresSelection: false,
    maxTokens: 800,
    acceptLabel: '插入到文档',
  },
]

export function composeActionOption(action: ComposeAction): ComposeActionOption {
  return COMPOSE_ACTION_OPTIONS.find((item) => item.value === action) ?? COMPOSE_ACTION_OPTIONS[0]!
}

/**
 * Build the `/ai/compose` request body from an action, instruction and the
 * captured editor context. Pure so the page/panel stay easy to reason about.
 */
export function buildComposeRequest(input: {
  action: ComposeAction
  instruction?: string
  selectedText?: string
  contextBefore?: string
  contextAfter?: string
  documentId?: string | number | null
  kbIds?: Array<string | number>
  useSearch?: boolean
}): ComposeRequest {
  const option = composeActionOption(input.action)
  const selected = (input.selectedText || '').trim()
  const instruction = (input.instruction || '').trim().slice(0, INSTRUCTION_MAX)
  const useContext = input.action !== 'custom' || selected.length > 0
  const body: ComposeRequest = {
    action: input.action,
    instruction,
    document_id: input.documentId ?? null,
    kb_ids: (input.kbIds || []).map((id) => String(id)).slice(0, 10),
    use_search: Boolean(input.useSearch),
    max_tokens: option.maxTokens,
  }
  // rewrite/polish always send the selection; continue sends it only when the
  // user selected something (the API then continues after it); outline/custom
  // use it as source material when present.
  if (selected) {
    body.text = selected.slice(0, COMPOSE_TEXT_MAX)
  }
  if (useContext) {
    const before = (input.contextBefore || '').slice(-CONTEXT_MAX)
    const after = (input.contextAfter || '').slice(0, CONTEXT_MAX)
    if (before) body.context_before = before
    if (after) body.context_after = after
    else body.context_after = ''
  }
  return body
}

/** Validate an action against the current selection before calling the API. */
export function validateComposeInput(input: {
  action: ComposeAction
  instruction?: string
  selectedText?: string
}): string | null {
  const option = composeActionOption(input.action)
  if (input.action === 'custom' && !(input.instruction || '').trim()) {
    return '请填写自定义要求，例如“用更学术的语气重写这段话”。'
  }
  if (option.requiresSelection && !(input.selectedText || '').trim()) {
    return `请先在文档中选中要${option.label}的文字。`
  }
  if ((input.instruction || '').trim().length > INSTRUCTION_MAX) {
    return `补充要求不能超过 ${INSTRUCTION_MAX} 个字符。`
  }
  return null
}

/* ------------------------------ Compose errors ------------------------------ */

/**
 * Map a failed `/ai/compose` call (either a pre-stream ApiError, or an SSE
 * `error` frame) to a clear Chinese message + actionable hint.
 */
export function describeComposeFailure(input: {
  code?: string | null
  message?: string | null
  status?: number | null
}): ComposeErrorInfo {
  const code = input.code || 'unknown'
  const status = input.status || 0
  const rawMessage = (input.message || '').trim()

  if (status === 402 || code === 'quota_exceeded') {
    return {
      code,
      status,
      message: rawMessage || '本月 AI 额度已用完',
      hint: '可前往「用量」页查看本月额度与用量，或联系空间管理员。',
      retryable: false,
    }
  }
  if (status === 429 || code === 'rate_limited') {
    return {
      code,
      status,
      message: rawMessage || '操作过于频繁，请稍后再试',
      hint: 'AI 请求每分钟最多 20 次，稍等片刻后再重试。',
      retryable: true,
    }
  }
  if (status === 401 || code === 'unauthenticated') {
    return {
      code,
      status,
      message: rawMessage || '登录状态已过期',
      hint: '请重新登录后再使用写作助手。',
      retryable: false,
    }
  }
  if (status === 403 || code === 'forbidden') {
    return {
      code,
      status,
      message: rawMessage || '当前账号没有权限使用写作助手',
      hint: '请联系空间管理员确认你的权限。',
      retryable: false,
    }
  }
  if (code === 'provider_unavailable' || status === 502 || status === 503) {
    return {
      code,
      status,
      message: rawMessage || '模型服务暂时不可用',
      hint: '上游模型服务可能正在繁忙或维护，请稍后重试。',
      retryable: true,
    }
  }
  if (code === 'network' || code === 'timeout' || status === 504) {
    return {
      code,
      status,
      message: rawMessage || '网络连接失败，未能收到生成结果',
      hint: '请检查网络连接，或稍后重试。',
      retryable: true,
    }
  }
  if (code === 'validation_error' || status === 400) {
    return {
      code,
      status,
      message: rawMessage || '请求参数有误',
      hint: '请检查补充要求、选区长度（不超过 12000 字）后重试。',
      retryable: true,
    }
  }
  return {
    code,
    status,
    message: rawMessage || '生成失败，请稍后重试',
    hint: '如果问题持续出现，请稍后重试或联系管理员。',
    retryable: true,
  }
}

/** Convert any thrown value from `streamSSE` into a copilot error. */
export function describeComposeError(error: unknown): ComposeErrorInfo {
  const apiError = toApiError(error)
  return describeComposeFailure({ code: apiError.code, message: apiError.message, status: apiError.status })
}

/* ------------------------------ Misc ------------------------------ */

/** `HH:mm` for the save status ("已保存 · 14:32"). */
export function timeOfDay(date: Date | null | undefined): string {
  const d = date ?? new Date()
  const hh = String(d.getHours()).padStart(2, '0')
  const mm = String(d.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}

/** Clamp a string to at most `max` characters, keeping the tail. */
export function tailText(text: string, max = CONTEXT_MAX): string {
  return text.length > max ? text.slice(-max) : text
}

/** Clamp a string to at most `max` characters, keeping the head. */
export function headText(text: string, max = CONTEXT_MAX): string {
  return text.length > max ? text.slice(0, max) : text
}
