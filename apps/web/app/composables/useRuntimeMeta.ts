/**
 * Runtime metadata from public GET /meta — shared singleton so login, settings and
 * dashboard show the same provider / demo-mode information without refetching.
 */
import { reactive } from 'vue'
import type { Meta } from '~/types/api'
import { apiRequest, toApiError } from '~/utils/http'

interface MetaState {
  meta: Meta | null
  loading: boolean
  error: string | null
  loaded: boolean
}

const state = reactive<MetaState>({ meta: null, loading: false, error: null, loaded: false })
let inflight: Promise<Meta | null> | null = null

async function loadMeta(force = false): Promise<Meta | null> {
  if (state.loaded && !force && state.meta) return state.meta
  if (inflight) return inflight
  state.loading = true
  state.error = null
  inflight = (async () => {
    try {
      const meta = await apiRequest<Meta>('/meta', { method: 'GET', timeoutMs: 10_000 })
      state.meta = meta
      state.loaded = true
      state.error = null
      return meta
    } catch (error) {
      const apiError = toApiError(error)
      state.error = apiError.message
      return null
    } finally {
      state.loading = false
      inflight = null
    }
  })()
  return inflight
}

export function useRuntimeMeta() {
  return {
    state,
    loadMeta,
    get meta(): Meta | null {
      return state.meta
    },
    get loading(): boolean {
      return state.loading
    },
    get error(): string | null {
      return state.error
    },
    get demoMode(): boolean {
      return Boolean(state.meta?.demo_mode)
    },
  }
}
