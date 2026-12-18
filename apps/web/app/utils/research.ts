/**
 * Pure helpers for the knowledge base and research assistant surfaces.
 * Kept free of component/router imports so they are easy to unit test.
 */
import type { Meta, Source, SourceStatus, SourceType } from '~/types/api'
import type { ChatSendError, ConversationSummary } from '~/types/research'
import { isApiError } from '~/utils/http'

/* ------------------------------ Constants ------------------------------ */

export const KB_NAME_MAX = 80
export const KB_DESCRIPTION_MAX = 500
export const CONVERSATION_TITLE_MAX = 80
export const NOTE_TITLE_MAX = 120
export const NOTE_CONTENT_MAX = 2_000_000
export const DEFAULT_MAX_UPLOAD_BYTES = 20 * 1024 * 1024

/** Extensions accepted by POST /knowledge-bases/:id/sources/file. */
export const ALLOWED_UPLOAD_EXTENSIONS = ['.txt', '.md', '.markdown', '.pdf', '.docx', '.html', '.htm', '.csv'] as const
export const UPLOAD_ACCEPT = ALLOWED_UPLOAD_EXTENSIONS.join(',')

/** Retrieval tester choices for `top_k`. */
export const RETRIEVE_TOP_K_OPTIONS = [3, 6, 10] as const
export const DEFAULT_RETRIEVE_TOP_K = 6

/** Prompts offered on the empty research thread. */
export const SUGGESTED_PROMPTS: string[] = [
  '帮我梳理这个领域的核心争论',
  '总结知识库中的研究方法',
  '列出三个值得深入的方向',
]

/** Conversation list page size (own conversations in the active space). */
export const CONVERSATION_PAGE_SIZE = 100

/* ------------------------------ Source labels ------------------------------ */

const SOURCE_TYPE_LABELS: Record<string, string> = {
  file: '文件',
  url: '网页',
  note: '笔记',
}

const SOURCE_STATUS_LABELS: Record<string, string> = {
  pending: '等待解析',
  processing: '解析中',
  ready: '已就绪',
  failed: '解析失败',
}

export function sourceTypeLabel(type: SourceType | string | null | undefined): string {
  if (!type) return '来源'
  return SOURCE_TYPE_LABELS[type] || String(type)
}

export function sourceStatusLabel(status: SourceStatus | string | null | undefined): string {
  if (!status) return '未知状态'
  return SOURCE_STATUS_LABELS[status] || String(status)
}

export type Tone = 'ok' | 'warn' | 'danger' | 'muted'

export function sourceStatusTone(status: SourceStatus | string | null | undefined): Tone {
  switch (status) {
    case 'ready':
      return 'ok'
    case 'pending':
    case 'processing':
      return 'warn'
    case 'failed':
      return 'danger'
    default:
      return 'muted'
  }
}

/** True while the ingestion worker may still change this source. */
export function isActiveSource(source: Pick<Source, 'status'> | null | undefined): boolean {
  return source?.status === 'pending' || source?.status === 'processing'
}

export function hasActiveSources(sources: ReadonlyArray<Pick<Source, 'status'>> | null | undefined): boolean {
  return Boolean(sources && sources.some((source) => isActiveSource(source)))
}

/* ------------------------------ Formatting ------------------------------ */

/** Like formatBytes but keeps enough precision to tell 20.03 MB from a 20 MB limit. */
export function formatBytesPrecise(bytes: number | null | undefined): string {
  const n = Number(bytes ?? 0)
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  if (n < 1024) return `${Math.round(n)} B`
  const units = ['KB', 'MB', 'GB'] as const
  let value = n / 1024
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit += 1
  }
  return `${value.toFixed(2).replace(/\.?0+$/, '')} ${units[unit]}`
}

/** Retrieval score with fixed two decimals, e.g. `0.83`. */
export function formatScore(score: number | string | null | undefined): string {
  const n = Number(score)
  if (!Number.isFinite(n)) return '—'
  return n.toFixed(2)
}

/** 0–100 width for a subtle relevance meter (scores outside 0–1 are clamped). */
export function scorePercent(score: number | string | null | undefined): number {
  const n = Number(score)
  if (!Number.isFinite(n)) return 0
  return Math.max(0, Math.min(100, Math.round(n * 100)))
}

/** First 40 characters of the question, matching the server's default title. */
export function conversationTitleFromMessage(text: string): string {
  const clean = (text || '').replace(/\s+/g, ' ').trim()
  if (!clean) return '新对话'
  return clean.length > 40 ? `${clean.slice(0, 40)}…` : clean
}

/** Newest-updated first, mirroring GET /conversations. */
export function sortConversations<T extends Pick<ConversationSummary, 'updated_at'>>(items: ReadonlyArray<T>): T[] {
  return [...items].sort((a, b) => {
    const ta = new Date(a.updated_at || 0).getTime()
    const tb = new Date(b.updated_at || 0).getTime()
    return (Number.isFinite(tb) ? tb : 0) - (Number.isFinite(ta) ? ta : 0)
  })
}

/** Stable local row key for optimistic messages. */
export function makeLocalKey(prefix: string): string {
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`
}

/* ------------------------------ URL / file validation ------------------------------ */

/** Only http(s) URLs may become clickable citation links. */
export function safeHttpUrl(raw: string | null | undefined): string | null {
  const value = (raw || '').trim()
  if (!value) return null
  try {
    const parsed = new URL(value)
    if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return null
    return parsed.toString()
  } catch {
    return null
  }
}

/** Rough client-side mirror of the server SSRF guard's obvious local/private hosts. */
export function isPrivateHostname(hostname: string): boolean {
  const host = hostname.toLowerCase().replace(/^\[|\]$/g, '')
  if (!host) return true
  if (host === 'localhost' || host.endsWith('.localhost') || host.endsWith('.local')) return true
  if (host.includes(':')) {
    if (host === '::1' || host === '0:0:0:0:0:0:0:1') return true
    if (host.startsWith('fe80:') || host.startsWith('fc') || host.startsWith('fd')) return true
    return false
  }
  if (/^(127|10|0)\./.test(host)) return true
  if (host.startsWith('192.168.')) return true
  if (host.startsWith('169.254.')) return true
  const cgnat = /^100\.(\d{1,2})\./.exec(host)
  if (cgnat && Number(cgnat[1]) >= 64 && Number(cgnat[1]) <= 127) return true // 100.64.0.0/10
  const private172 = /^172\.(\d{1,2})\./.exec(host)
  if (private172 && Number(private172[1]) >= 16 && Number(private172[1]) <= 31) return true
  return false
}

/** Returns an error message, or null when the URL is acceptable to submit. */
export function validateHttpUrl(raw: string): string | null {
  const value = (raw || '').trim()
  if (!value) return '请输入网页链接。'
  if (/\s/.test(value)) return '链接中不能包含空格，请检查后重试。'
  let parsed: URL
  try {
    parsed = new URL(value)
  } catch {
    return '链接格式不正确，请填写以 http:// 或 https:// 开头的完整网址。'
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') return '仅支持 http:// 或 https:// 开头的网页链接。'
  if (!parsed.hostname) return '请填写包含域名的完整网址。'
  if (isPrivateHostname(parsed.hostname)) return '仅支持公网可访问的网页；内网、本机或元数据地址会被安全策略拦截。'
  if (!parsed.hostname.includes('.')) return '请填写包含域名的完整网址，例如 https://example.com/article。'
  return null
}

export function fileExtensionOf(name: string): string {
  const clean = (name || '').trim().toLowerCase()
  const dot = clean.lastIndexOf('.')
  return dot > 0 ? clean.slice(dot) : ''
}

export type UploadLike = { name: string; size: number }

/** Client-side pre-check before the multipart upload. Returns an error message or null. */
export function validateUploadFile(file: UploadLike | null | undefined, maxBytes: number): string | null {
  if (!file) return '请选择要上传的文件。'
  const ext = fileExtensionOf(file.name)
  if (!ext || !(ALLOWED_UPLOAD_EXTENSIONS as readonly string[]).includes(ext)) {
    return '不支持的文件类型，请上传 PDF、DOCX、Markdown、TXT、HTML 或 CSV 文件。'
  }
  if (file.size <= 0) return '这个文件是空的，请检查后重新选择。'
  const limit = Number.isFinite(maxBytes) && maxBytes > 0 ? maxBytes : DEFAULT_MAX_UPLOAD_BYTES
  if (file.size > limit) {
    return `文件大小 ${formatBytesPrecise(file.size)} 超过上限 ${formatBytesPrecise(limit)}，请压缩或拆分后重试。`
  }
  return null
}

/* ------------------------------ Form validation ------------------------------ */

export function validateKnowledgeBaseName(raw: string): string | null {
  const value = (raw || '').trim()
  if (!value) return '请填写知识库名称。'
  if (value.length > KB_NAME_MAX) return `名称不能超过 ${KB_NAME_MAX} 个字符。`
  return null
}

export function validateKnowledgeBaseDescription(raw: string): string | null {
  if ((raw || '').trim().length > KB_DESCRIPTION_MAX) return `简介不能超过 ${KB_DESCRIPTION_MAX} 个字符。`
  return null
}

export function validateConversationTitle(raw: string): string | null {
  const value = (raw || '').trim()
  if (!value) return '请填写对话标题。'
  if (value.length > CONVERSATION_TITLE_MAX) return `标题不能超过 ${CONVERSATION_TITLE_MAX} 个字符。`
  return null
}

export function validateNoteContent(raw: string): string | null {
  const value = raw || ''
  if (!value.trim()) return '请填写笔记内容。'
  if (value.length > NOTE_CONTENT_MAX) return `笔记内容不能超过 ${NOTE_CONTENT_MAX.toLocaleString('zh-CN')} 个字符。`
  return null
}

export function validateNoteTitle(raw: string): string | null {
  if ((raw || '').trim().length > NOTE_TITLE_MAX) return `标题不能超过 ${NOTE_TITLE_MAX} 个字符。`
  return null
}

/* ------------------------------ Error descriptions ------------------------------ */

/** Human message for a failed API call handled inline (silent). */
export function describeActionError(error: unknown, fallback = '操作失败，请稍后重试。'): string {
  if (isApiError(error)) {
    if (error.code === 'canceled') return '请求已取消。'
    return error.message || fallback
  }
  if (error instanceof Error && error.message) return error.message
  return fallback
}

/** Friendly inline messages for the multipart upload endpoint. */
export function describeUploadError(error: unknown, maxBytes: number): string {
  if (isApiError(error)) {
    if (error.status === 413 || error.code === 'file_too_large') {
      return `文件超过大小上限（${formatBytesPrecise(maxBytes)}），请压缩或拆分后重新上传。`
    }
    if (error.status === 415 || error.code === 'unsupported_media_type') {
      return '不支持的文件类型，请上传 PDF、DOCX、Markdown、TXT、HTML 或 CSV 文件。'
    }
    if (error.status === 429 || error.code === 'rate_limited') {
      return '操作过于频繁，请稍等片刻再上传。'
    }
    if (error.status === 402 || error.code === 'quota_exceeded' || error.code === 'kb_source_limit') {
      return error.message || '当前套餐的来源数量或额度已用尽，可删除不再需要的来源或前往用量页查看。'
    }
    return error.message || '上传失败，请稍后重试。'
  }
  return '上传失败，请检查网络后重试。'
}

/** In-stream `error` event text. `quota_exceeded` gets an actionable hint in the thread. */
export function chatErrorText(code: string | null | undefined, message: string | null | undefined): string {
  switch (code) {
    case 'quota_exceeded':
      return '本月 token 额度已用完，无法继续生成。可在用量页查看额度与用量。'
    case 'rate_limited':
      return message || '请求过于频繁，请稍等片刻后重试。'
    case 'provider_unavailable':
    case 'upstream_error':
      return message || '模型服务暂时不可用，请稍后重试。'
    default:
      return message || '生成中途出现问题，请重试。'
  }
}

/** Map an ApiError thrown before the SSE stream starts into an actionable send error. */
export function describeChatSendError(error: unknown): ChatSendError {
  if (isApiError(error)) {
    if (error.status === 402 || error.code === 'quota_exceeded') {
      return {
        code: 'quota_exceeded',
        message: '本月 token 额度已用完，研究助手暂时无法继续回答。可在用量页查看额度与用量。',
        actionHref: '/app/usage',
        actionLabel: '查看用量',
      }
    }
    if (error.status === 429 || error.code === 'rate_limited') {
      return { code: 'rate_limited', message: '请求过于频繁，请稍等片刻后再发送。' }
    }
    if (error.status === 401 || error.code === 'unauthenticated') {
      return { code: 'unauthenticated', message: '登录状态已过期，请重新登录后再试。' }
    }
    if (error.code === 'canceled') return { code: 'canceled', message: '请求已取消。' }
    return { code: error.code || 'error', message: error.message || '发送失败，请稍后重试。' }
  }
  return { code: 'error', message: '发送失败，请检查网络后重试。' }
}

/* ------------------------------ Runtime limits ------------------------------ */

/** `/meta.limits.upload_bytes` with the documented 20 MB default. */
export function resolveUploadLimit(meta: Meta | null | undefined): number {
  const limit = Number(meta?.limits?.upload_bytes)
  return Number.isFinite(limit) && limit > 0 ? limit : DEFAULT_MAX_UPLOAD_BYTES
}

/** `/meta.limits.knowledge_bases` when known; null means "let the API enforce it". */
export function resolveKbLimit(meta: Meta | null | undefined): number | null {
  const limit = Number(meta?.limits?.knowledge_bases)
  return Number.isFinite(limit) && limit > 0 ? limit : null
}

/* ------------------------------ Safe rich-text display ------------------------------ */

/**
 * A deliberately tiny, safe formatter for model answers. The model emits a little
 * Markdown (`**bold**`, `1.` lists, `###` headings, fenced code); rendering it as
 * plain text leaves noisy markers. This parser returns plain data that the
 * `ResearchAnswerText` component renders with Vue text interpolation only —
 * no `v-html`, no HTML parsing, and unknown constructs stay visible as text.
 */
export interface RichInline {
  text: string
  bold?: boolean
  code?: boolean
}

export interface RichBlock {
  type: 'paragraph' | 'heading' | 'list' | 'quote' | 'code' | 'divider'
  segments?: RichInline[]
  level?: number
  ordered?: boolean
  marker?: string
  indent?: number
  text?: string
}

/** Split one line into text / bold / inline-code runs. Unclosed markers stay literal. */
export function parseInlineText(raw: string): RichInline[] {
  const source = raw || ''
  const segments: RichInline[] = []
  const pattern = /(\*\*[^*\n]+?\*\*|`[^`\n]+?`)/g
  let cursor = 0
  let match: RegExpExecArray | null = pattern.exec(source)
  while (match) {
    if (match.index > cursor) segments.push({ text: source.slice(cursor, match.index) })
    const token = match[0]
    if (token.startsWith('`')) {
      segments.push({ text: token.slice(1, -1), code: true })
    } else {
      segments.push({ text: token.slice(2, -2), bold: true })
    }
    cursor = match.index + token.length
    match = pattern.exec(source)
  }
  if (cursor < source.length) segments.push({ text: source.slice(cursor) })
  if (segments.length === 0) segments.push({ text: source })
  return segments
}

const RICH_HEADING = /^(#{1,4})\s+(.+?)\s*#*\s*$/
const RICH_QUOTE = /^\s*>\s?(.*)$/
const RICH_ORDERED = /^(\s*)(\d{1,3})[.)]\s+(.*)$/
const RICH_BULLET = /^(\s*)[-*+•]\s+(.*)$/
const RICH_DIVIDER = /^\s*([-*_])(?:\s*\1){2,}\s*$/
const RICH_FENCE = /^\s*```/

/** Parse an assistant answer into blocks while preserving paragraph breaks and line breaks. */
export function parseRichText(raw: string): RichBlock[] {
  const source = (raw || '').replace(/\r\n/g, '\n').replace(/\r/g, '\n')
  if (!source.trim()) return []
  const lines = source.split('\n')
  const blocks: RichBlock[] = []
  let paragraph: string[] = []

  const flushParagraph = (): void => {
    if (paragraph.length === 0) return
    const joined = paragraph.join('\n')
    if (joined.trim()) blocks.push({ type: 'paragraph', segments: parseInlineText(joined) })
    paragraph = []
  }

  let inCode = false
  let codeLines: string[] = []

  for (const line of lines) {
    if (inCode) {
      if (RICH_FENCE.test(line)) {
        blocks.push({ type: 'code', text: codeLines.join('\n') })
        codeLines = []
        inCode = false
      } else {
        codeLines.push(line)
      }
      continue
    }

    if (RICH_FENCE.test(line)) {
      flushParagraph()
      inCode = true
      codeLines = []
      continue
    }

    if (!line.trim()) {
      flushParagraph()
      continue
    }

    if (RICH_DIVIDER.test(line)) {
      flushParagraph()
      blocks.push({ type: 'divider' })
      continue
    }

    const heading = RICH_HEADING.exec(line)
    if (heading) {
      flushParagraph()
      blocks.push({
        type: 'heading',
        level: Math.min(4, Math.max(1, (heading[1] || '#').length)),
        segments: parseInlineText(heading[2] || ''),
      })
      continue
    }

    const quote = RICH_QUOTE.exec(line)
    if (quote) {
      flushParagraph()
      const content = (quote[1] || '').trim()
      if (content) blocks.push({ type: 'quote', segments: parseInlineText(content) })
      continue
    }

    const ordered = RICH_ORDERED.exec(line)
    if (ordered) {
      flushParagraph()
      blocks.push({
        type: 'list',
        ordered: true,
        marker: `${ordered[2] || '1'}.`,
        indent: Math.min(3, Math.floor((ordered[1] || '').length / 2)),
        segments: parseInlineText(ordered[3] || ''),
      })
      continue
    }

    const bullet = RICH_BULLET.exec(line)
    if (bullet) {
      flushParagraph()
      blocks.push({
        type: 'list',
        ordered: false,
        marker: '•',
        indent: Math.min(3, Math.floor((bullet[1] || '').length / 2)),
        segments: parseInlineText(bullet[2] || ''),
      })
      continue
    }

    paragraph.push(line)
  }

  if (inCode) blocks.push({ type: 'code', text: codeLines.join('\n') })
  flushParagraph()
  return blocks
}
