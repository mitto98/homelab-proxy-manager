import type { QueryClient } from '@tanstack/vue-query'
import { useAuthStore } from '@/stores/auth'
import { pushToast } from '@/toasts'

/**
 * The server answered 401. For a signed-in user the session expired or was
 * revoked: forget the user and the cached data and say why. The app shell watches
 * the user and takes the visitor to the login page with the current page as
 * `redirect`, so signing in again returns to it. With nobody signed in (a wrong
 * password at login, the first /auth/me) a 401 is ordinary and nothing happens.
 */
export function expireSession(qc: QueryClient) {
  const auth = useAuthStore()
  if (!auth.user) return
  auth.setUser(null)
  qc.clear()
  pushToast('info', 'Your session expired. Sign in again to continue.')
}
