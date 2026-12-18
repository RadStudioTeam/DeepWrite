/**
 * Low-level same-origin API client for DeepWrite.
 *
 * - Base URL is always `/api/v1` (same-origin); cookies (HttpOnly) travel via `credentials: 'include'`.
 *   Tokens are never read or stored in JS.
 * - Envelope: success `{ data }` is unwrapped; error `{ error: { code, message, details, request_id } }`
 *   is normalized into an `ApiError`.
 * - A 401 triggers exactly one `POST /auth/refresh` (deduplicated across concurrent requests) and one retry.
 *   If refresh fails, the registered auth-expired handler clears state and routes to /login.
 * - Use `useApi()` for the higher-level client that also surfaces toasts. Use this module directly
 *   for background/auth-bootstrap requests that should stay silent.
 */
import type { ApiErrorBody } from '~/types/api'

export const API_BASE = '/api/v1'

export type HttpMethod = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE'

export type QueryValue = string | number | boolean | null | undefined

export interface ApiRequestOptions {
  method?: HttpMethod
  body?: unknown
  query?: Record<string, QueryValue>
  headers?: Record<string, string>
  signal?: AbortSignal
  /** Do not attempt a token refresh on 401. Used by /auth/* endpoints. */
  skipRefresh?: boolean
  /** Whether an unrecoverable 401 should trigger the global "session expired" handler. Default true. */
  redirectOnAuthFailure?: boolean
  /** Abort the request after this many ms. */
  timeoutMs?: number
}

export interface ApiErrorInit {
  code: string
  message: string
  status?: number
  details?: Record<string, unknown>
  requestId?: string
}

export class ApiError extends Error {
  readonly code: string
  readonly status: number
  readonly details?: Record<string, unknown>
  readonly requestId?: string

  constructor(init: ApiErrorInit) {
    super(init.message)
    this.name = 'ApiError'
    this.code = init.code
    this.status = init.status ?? 0
    this.details = init.details
    this.requestId = init.requestId
    // Keep instanceof working when targeting ES5-ish runtimes.
    Object.setPrototypeOf(this, ApiError.prototype)
  }

  get isNetwork(): boolean {
    return this.code === 'network' || this.code === 'timeout'
  }

  get isUnauthenticated(): boolean {
    return this.status === 401 || this.code === 'unauthenticated'
  }

  get isForbidden(): boolean {
    return this.status === 403 || this.code === 'forbidden'
  }

  get isCanceled(): boolean {
    return this.code === 'canceled'
  }
}

export function isApiError(error: unknown): error is ApiError {
  return error instanceof ApiError
}

/** Normalize any thrown value into an ApiError (used by pages and the toast layer). */
export function toApiError(error: unknown): ApiError {
  if (error instanceof ApiError) return error
  if (error instanceof Error) {
    return new ApiError({ code: 'unknown', message: error.message || '操作失败，请稍后重试' })
  }
  return new ApiError({ code: 'unknown', message: '操作失败，请稍后重试' })
}

/* ------------------------------ Session hint cookie ------------------------------ */
/**
 * A non-secret, script-readable hint that a browser session cookie likely exists.
 * It lets the SPA skip the initial `/auth/me` probe for brand-new visitors (no
 * noisy 401s in the console). All authorization still happens server-side; the
 * HttpOnly access/refresh cookies remain the only credentials.
 */
const SESSION_HINT_COOKIE = 'dw_session_hint'
const SESSION_HINT_MAX_AGE = 30 * 24 * 60 * 60

function sessionHintCookieAttrs(): string {
  return typeof location !== 'undefined' && location.protocol === 'https:' ? '; Secure' : ''
}

export function hasSessionHint(): boolean {
  if (typeof document === 'undefined') return false
  return document.cookie
    .split(';')
    .some((part) => part.trim().startsWith(`${SESSION_HINT_COOKIE}=`))
}

export function setSessionHint(): void {
  if (typeof document === 'undefined') return
  document.cookie = `${SESSION_HINT_COOKIE}=1; Path=/; Max-Age=${SESSION_HINT_MAX_AGE}; SameSite=Lax${sessionHintCookieAttrs()}`
}

export function clearSessionHint(): void {
  if (typeof document === 'undefined') return
  document.cookie = `${SESSION_HINT_COOKIE}=; Path=/; Max-Age=0; SameSite=Lax${sessionHintCookieAttrs()}`
}

/* ------------------------------ Auth-expiry hook ------------------------------ */

type AuthExpiredHandler = () => void

let authExpiredHandler: AuthExpiredHandler | null = null

/** Registered once by `useAuth()` so this low-level module stays free of router imports. */
export function setAuthExpiredHandler(handler: AuthExpiredHandler | null): void {
  authExpiredHandler = handler
}

/* ------------------------------ URL building ------------------------------ */

export function apiUrl(path: string, query?: Record<string, QueryValue>): string {
  const base = /^https?:\/\//i.test(path) ? path : `${API_BASE}${path.startsWith('/') ? path : `/${path}`}`
  if (!query) return base
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== null && value !== '') params.append(key, String(value))
  }
  const qs = params.toString()
  return qs ? `${base}${base.includes('?') ? '&' : '?'}${qs}` : base
}

/* ------------------------------ Error helpers ------------------------------ */

const STATUS_MESSAGES: Record<number, { code: string; message: string }> = {
  400: { code: 'validation_error', message: '请求参数有误，请检查后重试' },
  401: { code: 'unauthenticated', message: '登录状态已过期，请重新登录' },
  402: { code: 'quota_exceeded', message: '本月额度已用完，请查看用量或联系管理员' },
  403: { code: 'forbidden', message: '当前账号没有权限执行此操作' },
  404: { code: 'not_found', message: '请求的内容不存在，可能已被删除' },
  409: { code: 'conflict', message: '数据已发生变化，请刷新后重试' },
  413: { code: 'file_too_large', message: '文件过大，超出当前套餐的上传限制' },
  415: { code: 'unsupported_media_type', message: '不支持的文件类型' },
  429: { code: 'rate_limited', message: '操作过于频繁，请稍后再试' },
  500: { code: 'internal_error', message: '服务暂时不可用，请稍后重试' },
  502: { code: 'provider_unavailable', message: '上游模型服务暂时不可用，请稍后重试' },
  503: { code: 'provider_unavailable', message: '服务正在维护或繁忙，请稍后重试' },
  504: { code: 'timeout', message: '服务响应超时，请稍后重试' },
}

function statusFallback(status: number): { code: string; message: string } {
  return (
    STATUS_MESSAGES[status] ?? {
      code: 'http_error',
      message: status >= 500 ? '服务暂时不可用，请稍后重试' : `请求失败（HTTP ${status}）`,
    }
  )
}

function extractPayloadError(status: number, payload: unknown): ApiError {
  const fallback = statusFallback(status)
  if (payload && typeof payload === 'object') {
    const record = payload as Record<string, unknown>
    const rawError = record.error
    if (rawError && typeof rawError === 'object') {
      const err = rawError as Partial<ApiErrorBody>
      return new ApiError({
        code: typeof err.code === 'string' && err.code ? err.code : fallback.code,
        message: typeof err.message === 'string' && err.message ? err.message : fallback.message,
        status,
        details: err.details,
        requestId: typeof err.request_id === 'string' ? err.request_id : undefined,
      })
    }
    if (typeof record.message === 'string' && record.message) {
      return new ApiError({ code: fallback.code, message: record.message, status })
    }
  }
  // A non-JSON body (nginx 502 page, empty body, etc.) — never leak HTML to the UI.
  return new ApiError({ code: fallback.code, message: fallback.message, status })
}

function networkError(error: unknown, externalSignal?: AbortSignal, timedOut?: boolean): ApiError {
  if (error instanceof ApiError) return error
  if (externalSignal?.aborted) {
    return new ApiError({ code: 'canceled', message: '请求已取消' })
  }
  if (timedOut) {
    return new ApiError({ code: 'timeout', message: '请求超时，请检查网络后重试' })
  }
  return new ApiError({
    code: 'network',
    message: '无法连接到服务，请确认后端已启动或检查网络后重试',
  })
}

/* ------------------------------ Request plumbing ------------------------------ */

function buildHeaders(options: ApiRequestOptions, hasJsonBody: boolean): Headers {
  const headers = new Headers({ Accept: 'application/json' })
  if (hasJsonBody) headers.set('Content-Type', 'application/json')
  if (options.headers) {
    for (const [key, value] of Object.entries(options.headers)) headers.set(key, value)
  }
  return headers
}

async function doFetch(url: string, options: ApiRequestOptions): Promise<Response> {
  const method = options.method ?? 'GET'
  const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData
  const hasBody = options.body !== undefined && method !== 'GET' && method !== 'DELETE'
  const init: RequestInit = {
    method,
    credentials: 'include',
    headers: buildHeaders(options, hasBody && !isFormData),
  }
  if (hasBody) {
    init.body = isFormData
      ? (options.body as FormData)
      : typeof options.body === 'string'
        ? options.body
        : JSON.stringify(options.body)
  }

  // Combine caller signal with optional timeout.
  let timer: ReturnType<typeof setTimeout> | undefined
  let controller: AbortController | undefined
  let signal = options.signal
  if (options.timeoutMs && options.timeoutMs > 0) {
    controller = new AbortController()
    const onAbort = () => controller?.abort()
    if (options.signal) {
      if (options.signal.aborted) controller.abort()
      else options.signal.addEventListener('abort', onAbort, { once: true })
    }
    timer = setTimeout(() => controller?.abort(), options.timeoutMs)
    signal = controller.signal
  }
  if (signal) init.signal = signal

  try {
    return await fetch(url, init)
  } catch (error) {
    const timedOut = Boolean(controller && controller.signal.aborted && !options.signal?.aborted)
    throw networkError(error, options.signal, timedOut)
  } finally {
    if (timer) clearTimeout(timer)
  }
}

/* ------------------------------ Token refresh ------------------------------ */

let refreshInFlight: Promise<boolean> | null = null

/**
 * Single-flight refresh. Resolves true when the refresh cookie was accepted and
 * new access cookie was set. Never throws. Callers should retry their request once.
 */
export function refreshSession(): Promise<boolean> {
  if (refreshInFlight) return refreshInFlight
  refreshInFlight = (async () => {
    try {
      const res = await fetch(`${API_BASE}/auth/refresh`, {
        method: 'POST',
        credentials: 'include',
        headers: { Accept: 'application/json' },
      })
      if (res.ok) setSessionHint()
      return res.ok
    } catch {
      return false
    } finally {
      // Allow a later refresh attempt after this one settles.
      setTimeout(() => {
        refreshInFlight = null
      }, 0)
    }
  })()
  return refreshInFlight
}

/** Let the auth store clear state and route to /login (used by the JSON and SSE clients). */
export function notifyAuthExpired(): void {
  try {
    authExpiredHandler?.()
  } catch {
    /* never let auth-state handling mask the original API error */
  }
}

/** Parse a response body as JSON without throwing on empty/non-JSON payloads. */
async function readJson(response: Response): Promise<{ payload: unknown; hadBody: boolean }> {
  let text = ''
  try {
    text = await response.text()
  } catch {
    return { payload: undefined, hadBody: false }
  }
  if (!text) return { payload: undefined, hadBody: false }
  try {
    return { payload: JSON.parse(text), hadBody: true }
  } catch {
    return { payload: undefined, hadBody: true }
  }
}

function unwrapEnvelope<T>(payload: unknown): T {
  if (payload && typeof payload === 'object' && !Array.isArray(payload) && 'data' in (payload as Record<string, unknown>)) {
    return (payload as Record<string, unknown>).data as T
  }
  return payload as T
}

/**
 * Core request function. Unwraps the `{data}` envelope and throws `ApiError` on failure.
 * Does not toast — use `useApi()` for toast-enabled calls.
 */
export async function apiRequest<T>(path: string, options: ApiRequestOptions = {}): Promise<T> {
  const {
    skipRefresh = false,
    redirectOnAuthFailure = true,
  } = options
  const url = apiUrl(path, options.query)

  let response: Response
  try {
    response = await doFetch(url, options)
  } catch (error) {
    throw toApiError(error)
  }

  if (response.status === 401 && !skipRefresh) {
    const refreshed = await refreshSession()
    if (refreshed) {
      try {
        response = await doFetch(url, options)
      } catch (error) {
        throw toApiError(error)
      }
    }
    if (!refreshed || response.status === 401) {
      if (redirectOnAuthFailure) notifyAuthExpired()
      throw new ApiError({
        code: 'unauthenticated',
        message: '登录状态已过期，请重新登录',
        status: 401,
      })
    }
  }

  if (response.status === 204) return undefined as T

  const { payload, hadBody } = await readJson(response)

  if (!response.ok) {
    throw extractPayloadError(response.status, payload)
  }

  if (!hadBody) {
    // 200 with an empty body — treat as undefined rather than a parse failure (e.g. DELETE 200).
    return undefined as T
  }
  if (payload === undefined) {
    throw new ApiError({
      code: 'bad_response',
      message: '服务返回了无法解析的数据，请稍后重试',
      status: response.status,
    })
  }
  return unwrapEnvelope<T>(payload)
}

/** Convenience wrappers for code that does not need toast integration. */
export const rawApi = {
  get<T>(path: string, options: Omit<ApiRequestOptions, 'method' | 'body'> = {}): Promise<T> {
    return apiRequest<T>(path, { ...options, method: 'GET' })
  },
  post<T>(path: string, body?: unknown, options: Omit<ApiRequestOptions, 'method' | 'body'> = {}): Promise<T> {
    return apiRequest<T>(path, { ...options, method: 'POST', body })
  },
  patch<T>(path: string, body?: unknown, options: Omit<ApiRequestOptions, 'method' | 'body'> = {}): Promise<T> {
    return apiRequest<T>(path, { ...options, method: 'PATCH', body })
  },
  delete<T = void>(path: string, options: Omit<ApiRequestOptions, 'method' | 'body'> = {}): Promise<T> {
    return apiRequest<T>(path, { ...options, method: 'DELETE' })
  },
}
