/**
 * Pure formatting helpers shared by every DeepWrite page.
 * All time formatting uses the browser's local timezone; API timestamps are UTC ISO-8601.
 */

const numberFormatter = new Intl.NumberFormat('zh-CN')

export function formatNumber(value: number | null | undefined): string {
  if (value == null || Number.isNaN(Number(value))) return '0'
  return numberFormatter.format(Math.round(Number(value)))
}

/** Compact Chinese count: 12,480 → 1.2 万, 120,000 → 12 万, 1.2 亿. */
export function formatCompact(value: number | null | undefined): string {
  const n = Number(value ?? 0)
  if (!Number.isFinite(n)) return '0'
  const abs = Math.abs(n)
  if (abs >= 100_000_000) return `${trimZero((n / 100_000_000).toFixed(2))} 亿`
  if (abs >= 10_000) return `${trimZero((n / 10_000).toFixed(abs >= 1_000_000 ? 1 : 2))} 万`
  return numberFormatter.format(Math.round(n))
}

function trimZero(input: string): string {
  return input.replace(/\.?0+$/, '')
}

/** Token counts: compact for large numbers, exact with separators for smaller ones. */
export function formatTokens(value: number | null | undefined): string {
  const n = Number(value ?? 0)
  if (!Number.isFinite(n)) return '0'
  if (Math.abs(n) >= 10_000) return formatCompact(n)
  return formatNumber(n)
}

/** Cost is integer USD micro-units (1,000,000 micros = $1.00). */
export function formatCost(micros: number | null | undefined): string {
  const usd = Number(micros ?? 0) / 1_000_000
  if (!Number.isFinite(usd) || usd === 0) return '$0.00'
  const abs = Math.abs(usd)
  if (abs < 0.01) return `$${usd.toFixed(4)}`
  return `$${usd.toFixed(2)}`
}

/** Higher-precision cost for run detail drawers and line items. */
export function formatCostExact(micros: number | null | undefined): string {
  const usd = Number(micros ?? 0) / 1_000_000
  if (!Number.isFinite(usd)) return '$0.000000'
  return `$${usd.toFixed(6)}`
}

export function formatWordCount(value: number | null | undefined): string {
  const n = Number(value ?? 0)
  if (!Number.isFinite(n)) return '0 字'
  return `${formatNumber(n)} 字`
}

export function formatLatency(ms: number | null | undefined): string {
  const n = Number(ms ?? 0)
  if (!Number.isFinite(n) || n <= 0) return '—'
  if (n < 1000) return `${Math.round(n)} ms`
  if (n < 60_000) return `${(n / 1000).toFixed(n < 10_000 ? 2 : 1)} s`
  const minutes = Math.floor(n / 60_000)
  const seconds = Math.round((n % 60_000) / 1000)
  return `${minutes} 分 ${seconds} 秒`
}

export function formatPercent(used: number | null | undefined, limit: number | null | undefined): number {
  const u = Number(used ?? 0)
  const l = Number(limit ?? 0)
  if (!Number.isFinite(u) || !Number.isFinite(l) || l <= 0) return 0
  return Math.max(0, Math.min(100, Math.round((u / l) * 100)))
}

function toDate(input: string | number | Date | null | undefined): Date | null {
  if (input == null || input === '') return null
  const d = input instanceof Date ? input : new Date(input)
  return Number.isNaN(d.getTime()) ? null : d
}

const pad = (n: number) => String(n).padStart(2, '0')

/** Local calendar date as YYYY-MM-DD (for API from/to params). */
export function toDateKey(input: string | number | Date | null | undefined = new Date()): string {
  const d = toDate(input) ?? new Date()
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}

/** Add days to a date and return a new Date. */
export function addDays(date: Date, days: number): Date {
  const next = new Date(date)
  next.setDate(next.getDate() + days)
  return next
}

export function formatDate(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return '—'
  return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`
}

export function formatDateShort(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return '—'
  return `${d.getMonth() + 1}月${d.getDate()}日`
}

/** e.g. 2026年12月18日 星期五 */
export function formatChineseDate(input: string | number | Date | null | undefined = new Date()): string {
  const d = toDate(input)
  if (!d) return ''
  const weekdays = ['星期日', '星期一', '星期二', '星期三', '星期四', '星期五', '星期六']
  return `${formatDate(d)} ${weekdays[d.getDay()]}`
}

/** e.g. 12月18日 14:32; includes year when not the current year. */
export function formatDateTime(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return '—'
  const now = new Date()
  const datePart = d.getFullYear() === now.getFullYear() ? formatDateShort(d) : formatDate(d)
  return `${datePart} ${pad(d.getHours())}:${pad(d.getMinutes())}`
}

function startOfDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
}

/** Relative time in Chinese: 刚刚 / 5 分钟前 / 3 小时前 / 昨天 14:02 / 12月16日. */
export function formatRelative(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return '—'
  const now = new Date()
  const diff = now.getTime() - d.getTime()
  if (diff < 0) {
    // Future timestamp — fall back to an absolute label.
    return formatDateTime(d)
  }
  const minutes = Math.floor(diff / 60_000)
  if (minutes < 1) return '刚刚'
  if (minutes < 60) return `${minutes} 分钟前`
  const hours = Math.floor(minutes / 60)
  if (hours < 24 && startOfDay(now) === startOfDay(d)) return `${hours} 小时前`
  const dayDiff = Math.round((startOfDay(now) - startOfDay(d)) / 86_400_000)
  if (dayDiff === 1) return `昨天 ${pad(d.getHours())}:${pad(d.getMinutes())}`
  if (dayDiff < 7) return `${dayDiff} 天前`
  if (d.getFullYear() === now.getFullYear()) return formatDateShort(d)
  return formatDate(d)
}

/** e.g. 2026-12-18 14:32:05 — compact machine-ish usage in drawers. */
export function formatTimestamp(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return '—'
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`
}

/** Short weekday label for charts: 一二三四五六日 */
export function weekdayShort(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return ''
  return ['日', '一', '二', '三', '四', '五', '六'][d.getDay()] ?? ''
}

/** "12/18" — for chart axes. */
export function monthDay(input: string | number | Date | null | undefined): string {
  const d = toDate(input)
  if (!d) return ''
  return `${d.getMonth() + 1}/${d.getDate()}`
}

export function greetingFor(date: Date = new Date()): string {
  const h = date.getHours()
  if (h < 5) return '夜深了'
  if (h < 9) return '早上好'
  if (h < 12) return '上午好'
  if (h < 14) return '中午好'
  if (h < 18) return '下午好'
  if (h < 23) return '晚上好'
  return '夜深了'
}

/** Avatar initials: Chinese names → first 1–2 characters; Latin → up to 2 initials. */
export function initialsOf(name?: string | null, email?: string | null): string {
  const raw = (name || '').trim()
  if (raw) {
    if (/[\u3400-\u9fff]/.test(raw)) return raw.replace(/\s+/g, '').slice(0, raw.length > 3 ? 1 : 2)
    const parts = raw.split(/[\s._-]+/).filter(Boolean)
    if (parts.length >= 2) return (parts[0]![0]! + parts[1]![0]!).toUpperCase()
    return raw.slice(0, 2).toUpperCase()
  }
  const local = (email || '').split('@')[0] || ''
  return (local.slice(0, 2) || '访').toUpperCase()
}

/** Keep display names human: fall back to email local part. */
export function displayName(user?: { name?: string | null; email?: string | null } | null): string {
  if (!user) return '研究者'
  const name = (user.name || '').trim()
  if (name) return name
  const local = (user.email || '').split('@')[0]
  return local || '研究者'
}

/* ------------------------------ Domain labels ------------------------------ */

export function roleLabel(role: string | null | undefined): string {
  switch (role) {
    case 'owner':
      return '所有者'
    case 'admin':
      return '管理员'
    case 'member':
      return '成员'
    default:
      return role || '成员'
  }
}

export function spaceKindLabel(kind: string | null | undefined): string {
  return kind === 'team' ? '团队空间' : '个人空间'
}

export function planLabel(plan: string | null | undefined): string {
  switch ((plan || '').toLowerCase()) {
    case 'free':
      return '免费版'
    case 'pro':
      return '专业版'
    case 'team':
      return '团队版'
    case 'enterprise':
      return '企业版'
    case '':
      return '免费版'
    default:
      return plan || '免费版'
  }
}

export function runKindLabel(kind: string | null | undefined): string {
  switch (kind) {
    case 'compose':
      return '辅助写作'
    case 'chat':
      return '研究对话'
    case 'embedding':
      return '向量化'
    case 'ingest':
      return '知识入库'
    default:
      return kind || 'AI 运行'
  }
}

export function runStatusLabel(status: string | null | undefined): string {
  switch (status) {
    case 'succeeded':
    case 'success':
    case 'completed':
      return '成功'
    case 'failed':
    case 'error':
      return '失败'
    case 'running':
    case 'pending':
      return '进行中'
    case 'cancelled':
    case 'canceled':
      return '已取消'
    default:
      return status || '未知'
  }
}

export function runStatusTone(status: string | null | undefined): 'ok' | 'danger' | 'warn' | 'muted' {
  switch (status) {
    case 'succeeded':
    case 'success':
    case 'completed':
      return 'ok'
    case 'failed':
    case 'error':
      return 'danger'
    case 'running':
    case 'pending':
      return 'warn'
    default:
      return 'muted'
  }
}

const AUDIT_ACTION_LABELS: Record<string, string> = {
  'auth.login': '登录工作台',
  'auth.logout': '退出登录',
  'auth.register': '创建账号',
  'space.create': '创建团队空间',
  'space.update': '更新空间信息',
  'space.switch': '切换空间',
  'member.add': '添加成员',
  'member.update': '调整成员角色',
  'member.remove': '移除成员',
  'document.create': '新建文档',
  'document.update': '保存文档',
  'document.delete': '删除文档',
  'document.export': '导出文档',
  'kb.create': '创建知识库',
  'kb.update': '更新知识库',
  'kb.delete': '删除知识库',
  'source.create': '添加知识来源',
  'source.delete': '删除知识来源',
  'ai.compose': '辅助写作',
  'ai.chat': '研究对话',
}

export function auditActionLabel(action: string | null | undefined): string {
  if (!action) return '未知操作'
  return AUDIT_ACTION_LABELS[action] || action
}

export function auditActionTone(action: string | null | undefined): 'cinnabar' | 'gold' | 'sage' | 'ink' {
  if (!action) return 'ink'
  if (action.startsWith('member.') || action.startsWith('space.')) return 'gold'
  if (action.startsWith('document.') || action.startsWith('kb.') || action.startsWith('source.')) return 'sage'
  if (action.startsWith('ai.')) return 'cinnabar'
  return 'ink'
}

/** Human label for provider identifiers (kept intentionally technical where needed). */
export function providerLabel(value: string | null | undefined, kind: 'llm' | 'embed' | 'search' = 'llm'): string {
  const v = (value || '').trim()
  if (!v) return '未配置'
  const map: Record<string, string> = {
    mock: '内置演示模型',
    hash: '本地哈希向量',
    openai: 'OpenAI',
    deepseek: 'DeepSeek',
    anthropic: 'Anthropic',
    ollama: 'Ollama',
  }
  if (map[v]) return map[v]!
  if (kind === 'embed' && v === 'hash') return '本地哈希向量'
  return v
}

/** Relative "几天内" quiet formatting for chart tooltip dates. */
export function humanDayLabel(dateKey: string): string {
  const d = toDate(`${dateKey}T00:00:00`)
  if (!d) return dateKey
  return formatDateShort(d)
}

export function clampText(text: string | null | undefined, max = 120): string {
  const s = (text || '').replace(/\s+/g, ' ').trim()
  if (s.length <= max) return s
  return `${s.slice(0, max - 1)}…`
}

/** Strip Markdown syntax for excerpts. */
export function stripMarkdown(md: string | null | undefined): string {
  return (md || '')
    .replace(/```[\s\S]*?```/g, ' ')
    .replace(/`([^`]*)`/g, '$1')
    .replace(/!\[[^\]]*]\([^)]*\)/g, ' ')
    .replace(/\[([^\]]*)]\([^)]*\)/g, '$1')
    .replace(/^#{1,6}\s+/gm, '')
    .replace(/[*_~>#-]+/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

/** Human file size: 20 MB, 512 KB. */
export function formatBytes(bytes: number | null | undefined): string {
  const n = Number(bytes ?? 0)
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  const exponent = Math.min(units.length - 1, Math.floor(Math.log(n) / Math.log(1024)))
  const value = n / 1024 ** exponent
  const digits = exponent === 0 ? 0 : value >= 100 ? 0 : value >= 10 ? 1 : 2
  return `${trimZero(value.toFixed(digits))} ${units[exponent]}`
}

/** Absolute URL of the current page for building login redirects. */
export function safeRedirectPath(raw: unknown, fallback = '/app'): string {
  const value = Array.isArray(raw) ? raw[0] : raw
  if (typeof value !== 'string') return fallback
  if (!value.startsWith('/') || value.startsWith('//')) return fallback
  if (value.startsWith('/login') || value.startsWith('/api')) return fallback
  return value
}
