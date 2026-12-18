/**
 * Reactive auth singleton (SPA-local, cookie backed).
 *
 * - `ensureAuth()` runs at most once per browser session (global middleware + app boot share the same promise).
 * - `login()` exchanges an OTP for the cookie session and hydrates state.
 * - `switchSpace()` updates the active space and notifies listeners via `deepwrite:space-changed`.
 * - Expired sessions are handled centrally: the low-level client refreshes once; if that fails this store
 *   clears state, toasts, and routes to /login?redirect=....
 */
import { reactive } from 'vue'
import type { Router } from 'vue-router'
import type { AuthPayload, Id, Space, SpaceChangedDetail, User } from '~/types/api'
import {
  apiRequest,
  clearSessionHint,
  hasSessionHint,
  isApiError,
  refreshSession,
  setAuthExpiredHandler,
  setSessionHint,
  toApiError,
} from '~/utils/http'

interface AuthState {
  ready: boolean
  user: User | null
  spaces: Space[]
  activeSpaceId: Id | null
}

const state = reactive<AuthState>({
  ready: false,
  user: null,
  spaces: [],
  activeSpaceId: null,
})

let bootPromise: Promise<void> | null = null
let routerRef: Router | null = null
let handlerBound = false

function applyPayload(payload: AuthPayload | null | undefined): void {
  if (!payload || !payload.user) return
  state.user = payload.user
  state.spaces = Array.isArray(payload.spaces) ? payload.spaces : []
  state.activeSpaceId = payload.active_space_id ?? state.spaces[0]?.id ?? null
}

function clearSession(): void {
  state.user = null
  state.spaces = []
  state.activeSpaceId = null
}

function findSpace(spaceId: Id | null | undefined): Space | null {
  if (spaceId == null) return null
  return state.spaces.find((space) => String(space.id) === String(spaceId)) ?? null
}

function bindRouter(router: Router): void {
  routerRef = router
  // If the session expired before a router was bound, finish the redirect now.
  if (!state.user && state.ready && typeof window !== 'undefined') {
    const current = router.currentRoute.value
    if (current.path.startsWith('/app')) {
      void router.replace({ path: '/login', query: current.fullPath !== '/app' ? { redirect: current.fullPath } : {} })
    }
  }
}

function handleAuthExpired(): void {
  const hadSession = Boolean(state.user)
  clearSession()
  clearSessionHint()
  const router = routerRef
  if (!router) {
    if (typeof window !== 'undefined' && window.location.pathname.startsWith('/app')) {
      window.location.assign('/login')
    }
    return
  }
  const current = router.currentRoute.value
  if (!current.path.startsWith('/app')) return
  if (hadSession) {
    useToast().error('登录状态已过期', '请重新登录后继续。')
  }
  const redirect = current.fullPath && current.fullPath !== '/app' ? current.fullPath : undefined
  void router.replace({ path: '/login', query: redirect ? { redirect } : {} })
}

function bindAuthExpiredHandler(): void {
  if (handlerBound) return
  handlerBound = true
  setAuthExpiredHandler(handleAuthExpired)
}

/** Fetch the current session once. Safe to call from middleware and app boot concurrently. */
async function ensureAuth(force = false): Promise<void> {
  bindAuthExpiredHandler()
  if (state.ready && !force) return
  if (bootPromise) return bootPromise
  // Brand-new visitors (no session hint cookie) skip the /auth/me probe entirely:
  // no 401 noise on first load. The hint is only an optimization — every API call
  // is still authorized server-side via HttpOnly cookies.
  if (!force && !hasSessionHint()) {
    clearSession()
    state.ready = true
    return
  }
  bootPromise = (async () => {
    try {
      const payload = await apiRequest<AuthPayload>('/auth/me', {
        method: 'GET',
        redirectOnAuthFailure: false,
        timeoutMs: 15_000,
      })
      applyPayload(payload)
      setSessionHint()
    } catch (error) {
      // 401 (no valid session) → clear the hint so the next boot stays quiet.
      // Network failures keep the hint so a later reload can recover the session.
      if (isApiError(error) && error.isUnauthenticated) clearSessionHint()
      // Treat as signed out so the login page can render its own retry/meta state.
      clearSession()
    } finally {
      state.ready = true
      bootPromise = null
    }
  })()
  return bootPromise
}

/** Re-fetch /auth/me (e.g. after membership changes). Forces a network round-trip. */
async function reload(): Promise<void> {
  await ensureAuth(true)
}

/** Exchange an OTP for a cookie session. Throws ApiError for inline handling on the login page. */
async function login(email: string, code: string, name?: string): Promise<AuthPayload> {
  bindAuthExpiredHandler()
  const body: Record<string, string> = { email: email.trim(), code: code.trim() }
  if (name && name.trim()) body.name = name.trim()
  const payload = await apiRequest<AuthPayload>('/auth/otp/verify', {
    method: 'POST',
    body,
    skipRefresh: true,
    redirectOnAuthFailure: false,
    timeoutMs: 20_000,
  })
  applyPayload(payload)
  state.ready = true
  setSessionHint()
  return payload
}

/** Rotate the session via POST /auth/refresh and hydrate state. */
async function refresh(): Promise<AuthPayload> {
  bindAuthExpiredHandler()
  const payload = await apiRequest<AuthPayload>('/auth/refresh', {
    method: 'POST',
    skipRefresh: true,
    redirectOnAuthFailure: false,
    timeoutMs: 15_000,
  })
  applyPayload(payload)
  setSessionHint()
  return payload
}

async function logout(): Promise<void> {
  try {
    await apiRequest('/auth/logout', {
      method: 'POST',
      skipRefresh: true,
      redirectOnAuthFailure: false,
      timeoutMs: 8_000,
    })
  } catch {
    // Even if the network call fails, clear local state so the user is never trapped.
  }
  clearSession()
  clearSessionHint()
  if (typeof window !== 'undefined') {
    window.dispatchEvent(new CustomEvent('deepwrite:auth-changed', { detail: null }))
  }
  if (routerRef) await routerRef.replace('/login')
  useToast().success('已退出登录', '期待下次继续写作。')
}

async function switchSpace(spaceId: Id, options: { silent?: boolean } = {}): Promise<AuthPayload> {
  if (String(spaceId) === String(state.activeSpaceId)) {
    return { user: state.user as User, spaces: state.spaces, active_space_id: state.activeSpaceId as Id }
  }
  try {
    const payload = await apiRequest<AuthPayload>('/auth/switch-space', {
      method: 'POST',
      body: { space_id: spaceId },
      timeoutMs: 15_000,
    })
    applyPayload(payload)
    const space = findSpace(payload.active_space_id)
    if (space && !options.silent) {
      useToast().success('已切换空间', `当前空间：${space.name}`)
    }
    if (typeof window !== 'undefined' && space) {
      const detail: SpaceChangedDetail = { spaceId: payload.active_space_id, space }
      window.dispatchEvent(new CustomEvent<SpaceChangedDetail>('deepwrite:space-changed', { detail }))
    }
    return payload
  } catch (error) {
    const apiError = toApiError(error)
    useToast().error('切换空间失败', apiError.message)
    throw apiError
  }
}

async function updateProfile(name: string): Promise<User> {
  const user = await apiRequest<User>('/auth/me', {
    method: 'PATCH',
    body: { name: name.trim() },
  })
  if (user && user.id != null) state.user = user
  return user
}

const auth = reactive({
  get ready(): boolean {
    return state.ready
  },
  get user(): User | null {
    return state.user
  },
  get spaces(): Space[] {
    return state.spaces
  },
  get activeSpaceId(): Id | null {
    return state.activeSpaceId
  },
  get activeSpace(): Space | null {
    return findSpace(state.activeSpaceId)
  },
  get isAuthenticated(): boolean {
    return state.user !== null
  },
  get canManageActiveSpace(): boolean {
    const role = findSpace(state.activeSpaceId)?.role
    return role === 'owner' || role === 'admin'
  },
  get isActiveSpaceOwner(): boolean {
    return findSpace(state.activeSpaceId)?.role === 'owner'
  },
  bindRouter,
  ensureAuth,
  reload,
  login,
  refresh,
  logout,
  switchSpace,
  updateProfile,
  /** Exposed for rare low-level cases; the single-flight refresh used by the HTTP client. */
  refreshSession,
  findSpace,
})

export function useAuth() {
  bindAuthExpiredHandler()
  return auth
}
