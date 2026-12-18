/**
 * Toast-aware API client for pages and feature modules.
 *
 *   const api = useApi()
 *   const data = await api.get<Overview>('/overview')                  // failures toast automatically
 *   const data = await api.get<Overview>('/overview', { silent: true }) // handle inline
 *   await api.post('/spaces', { name }, { silent: true })
 *
 * `silent` suppresses the global toast only — it never suppresses the thrown `ApiError`.
 * 401 expiry is handled once by the auth store (toast + redirect to /login).
 */
import { ApiError, apiRequest, isApiError, rawApi, toApiError } from '~/utils/http'
import type { ApiRequestOptions } from '~/utils/http'

export interface RequestOptions extends Omit<ApiRequestOptions, 'method' | 'body'> {
  /** Suppress the automatic error toast; the caller renders the error itself. */
  silent?: boolean
}

function shouldToast(error: ApiError, options: RequestOptions): boolean {
  if (options.silent) return false
  // Session expiry is announced by the auth store, and cancellations are not errors.
  if (error.status === 401 || error.code === 'unauthenticated') return false
  if (error.code === 'canceled') return false
  return true
}

export function useApi() {
  const toast = useToast()

  async function request<T>(path: string, options: RequestOptions & { method?: ApiRequestOptions['method']; body?: unknown } = {}): Promise<T> {
    try {
      return await apiRequest<T>(path, options)
    } catch (error) {
      const apiError = isApiError(error) ? error : toApiError(error)
      if (shouldToast(apiError, options)) {
        toast.error(apiError.message)
      }
      throw apiError
    }
  }

  return {
    request,
    get<T>(path: string, options: RequestOptions = {}): Promise<T> {
      return request<T>(path, { ...options, method: 'GET' })
    },
    post<T>(path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
      return request<T>(path, { ...options, method: 'POST', body })
    },
    patch<T>(path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
      return request<T>(path, { ...options, method: 'PATCH', body })
    },
    put<T>(path: string, body?: unknown, options: RequestOptions = {}): Promise<T> {
      return request<T>(path, { ...options, method: 'PUT', body })
    },
    delete<T = void>(path: string, options: RequestOptions = {}): Promise<T> {
      return request<T>(path, { ...options, method: 'DELETE' })
    },
    /** Raw, toast-free client for background polling or custom flows. */
    raw: rawApi,
  }
}
