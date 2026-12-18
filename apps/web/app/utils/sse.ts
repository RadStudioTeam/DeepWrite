/**
 * Generic SSE consumer for DeepWrite streaming endpoints (`/ai/chat`, `/ai/compose`).
 *
 *   const controller = new AbortController()
 *   await streamSSE('/ai/chat', {
 *     body: { conversation_id: null, message: '…', kb_ids: [], use_search: false },
 *     signal: controller.signal,
 *     onEvent: ({ event, data }) => {
 *       if (event === 'delta') append(JSON.parse(data).text)
 *       if (event === 'done') finish(JSON.parse(data))
 *       if (event === 'error') fail(JSON.parse(data).error)
 *     },
 *   })
 *
 * - Same-origin `/api/v1`, cookies via `credentials: 'include'`.
 * - A 401 triggers one `/auth/refresh` and a retry (same policy as the JSON client).
 * - Non-2xx responses are parsed from the `{error:{code,message}}` envelope and thrown as `ApiError`,
 *   so validation/quota/auth errors that happen before the stream starts are easy to handle.
 * - Aborting via `signal` resolves quietly (no error) after invoking `onClose`.
 * - Errors emitted inside the stream arrive as normal `event: error` frames; this helper does not throw them.
 */
import { ApiError, apiUrl, notifyAuthExpired, refreshSession, toApiError } from '~/utils/http'
import type { QueryValue } from '~/utils/http'

export interface SSEEvent {
  event: string
  data: string
  id?: string
}

export interface SSEOptions {
  method?: 'GET' | 'POST'
  body?: unknown
  query?: Record<string, QueryValue>
  headers?: Record<string, string>
  signal?: AbortSignal
  /** Lower-level hook: receives every frame including heartbeats/comments filtered out. */
  onEvent?: (event: SSEEvent) => void
  /** Always called once when the stream ends (done, error, abort, or exception). */
  onClose?: () => void
}

function emitFrame(rawFrame: string, onEvent: SSEOptions['onEvent']): void {
  let eventName = 'message'
  let id: string | undefined
  const dataLines: string[] = []
  for (const line of rawFrame.split('\n')) {
    if (!line || line.startsWith(':')) continue
    const colon = line.indexOf(':')
    const field = colon === -1 ? line : line.slice(0, colon)
    let value = colon === -1 ? '' : line.slice(colon + 1)
    if (value.startsWith(' ')) value = value.slice(1)
    switch (field) {
      case 'event':
        eventName = value || 'message'
        break
      case 'data':
        dataLines.push(value)
        break
      case 'id':
        id = value
        break
      default:
        break
    }
  }
  // Frames with no data field (e.g. bare `event: ping`) are still forwarded if named.
  if (dataLines.length === 0 && eventName === 'message') return
  onEvent?.({ event: eventName, data: dataLines.join('\n'), ...(id !== undefined ? { id } : {}) })
}

async function errorFromResponse(response: Response): Promise<ApiError> {
  let payload: unknown
  try {
    const text = await response.text()
    payload = text ? JSON.parse(text) : undefined
  } catch {
    payload = undefined
  }
  if (payload && typeof payload === 'object') {
    const record = payload as Record<string, unknown>
    const err = record.error as { code?: string; message?: string; request_id?: string } | undefined
    if (err && typeof err.message === 'string') {
      return new ApiError({
        code: err.code || `http_${response.status}`,
        message: err.message,
        status: response.status,
        requestId: err.request_id,
      })
    }
  }
  const fallback: Record<number, string> = {
    400: '请求参数有误，请检查后重试',
    401: '登录状态已过期，请重新登录',
    402: '本月额度已用完，请查看用量或联系管理员',
    403: '当前账号没有权限执行此操作',
    429: '操作过于频繁，请稍后再试',
  }
  return new ApiError({
    code: `http_${response.status}`,
    message: fallback[response.status] || (response.status >= 500 ? '模型服务暂时不可用，请稍后重试' : `流式请求失败（HTTP ${response.status}）`),
    status: response.status,
  })
}

export async function streamSSE(path: string, options: SSEOptions = {}): Promise<void> {
  const { signal, onEvent, onClose, body, headers, query } = options
  const method = options.method ?? 'POST'
  const url = apiUrl(path, query)

  const buildInit = (): RequestInit => {
    const requestHeaders = new Headers({
      Accept: 'text/event-stream',
      'Cache-Control': 'no-cache',
    })
    if (body !== undefined) requestHeaders.set('Content-Type', 'application/json')
    if (headers) {
      for (const [key, value] of Object.entries(headers)) requestHeaders.set(key, value)
    }
    const init: RequestInit = {
      method,
      credentials: 'include',
      headers: requestHeaders,
      cache: 'no-store',
    }
    if (body !== undefined) init.body = typeof body === 'string' ? body : JSON.stringify(body)
    if (signal) init.signal = signal
    return init
  }

  let response: Response
  try {
    response = await fetch(url, buildInit())
    if (response.status === 401) {
      const refreshed = await refreshSession()
      if (refreshed) {
        response = await fetch(url, buildInit())
      }
    }
  } catch (error) {
    if (signal?.aborted) {
      onClose?.()
      return
    }
    throw toApiError(error)
  }

  if (response.status === 401) {
    // Refresh was already attempted (and failed) above: let the auth store clear
    // state and route to /login, exactly like the JSON client does.
    notifyAuthExpired()
    throw new ApiError({ code: 'unauthenticated', message: '登录状态已过期，请重新登录', status: 401 })
  }
  if (!response.ok) {
    throw await errorFromResponse(response)
  }
  if (!response.body) {
    onClose?.()
    return
  }

  const reader = response.body.getReader()
  const decoder = new TextDecoder('utf-8')
  let buffer = ''
  try {
    while (true) {
      const { value, done } = await reader.read()
      if (done) break
      buffer += decoder.decode(value, { stream: true })
      // Normalize CRLF/CR to LF so frame splitting is simple.
      buffer = buffer.replace(/\r\n/g, '\n').replace(/\r/g, '\n')
      let separator = buffer.indexOf('\n\n')
      while (separator !== -1) {
        const frame = buffer.slice(0, separator)
        buffer = buffer.slice(separator + 2)
        if (frame.trim()) emitFrame(frame, onEvent)
        separator = buffer.indexOf('\n\n')
      }
    }
    buffer += decoder.decode()
    buffer = buffer.replace(/\r\n/g, '\n').replace(/\r/g, '\n').trim()
    if (buffer) emitFrame(buffer, onEvent)
  } catch (error) {
    if (signal?.aborted) return
    throw toApiError(error)
  } finally {
    try {
      reader.releaseLock()
    } catch {
      /* stream may already be closed */
    }
    onClose?.()
  }
}

/** Build the absolute same-origin URL for an SSE endpoint (useful for custom EventSource-like flows). */
export function sseUrl(path: string, query?: Record<string, QueryValue>): string {
  return apiUrl(path, query)
}
