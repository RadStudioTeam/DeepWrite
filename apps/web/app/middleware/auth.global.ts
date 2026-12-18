/**
 * Global auth guard.
 *
 * - Session bootstrap happens exactly once (shared promise in useAuth), never per navigation.
 * - /app and /app/** require a session; unauthenticated visitors are sent to /login with
 *   a safe `redirect` query so deep links (e.g. /app/docs/123) survive login.
 * - Authenticated visitors to /login are sent to /app (or their redirect target).
 * - `/` resolves to /app or /login.
 * - /login itself is public so the OTP form can render even when the API is down.
 */
export default defineNuxtRouteMiddleware(async (to) => {
  const auth = useAuth()
  await auth.ensureAuth()

  const path = to.path
  const isAppArea = path === '/app' || path.startsWith('/app/')

  if (isAppArea) {
    if (!auth.isAuthenticated) {
      const redirect = to.fullPath && to.fullPath !== '/app' ? to.fullPath : undefined
      return navigateTo({ path: '/login', query: redirect ? { redirect } : {} })
    }
    return
  }

  if (path === '/login') {
    if (auth.isAuthenticated) {
      const target = safeRedirectPath(to.query.redirect, '/app')
      return navigateTo(target)
    }
    return
  }

  if (path === '/') {
    return navigateTo(auth.isAuthenticated ? '/app' : '/login')
  }
})
