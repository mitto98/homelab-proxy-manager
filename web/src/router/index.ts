import type { QueryClient } from '@tanstack/vue-query'
import { createRouter, type RouterHistory } from 'vue-router'
import type { Api } from '@/api/client'
import { fetchStatus } from '@/query'
import { useAuthStore } from '@/stores/auth'

declare module 'vue-router' {
  interface RouteMeta {
    /** Reachable without a session (login and setup). */
    guest?: boolean
    /** Only admins may open it; viewers are sent home. */
    adminOnly?: boolean
    title?: string
    /** The page takes the rest of the window's height and scrolls inside itself. */
    fillHeight?: boolean
    /** The catch-all 404: reachable signed in or out, and never redirected. */
    notFound?: boolean
  }
}

/** Only follow redirects to a path inside this app. */
export function safeRedirect(value: unknown): string {
  return typeof value === 'string' && value.startsWith('/') && !value.startsWith('//') ? value : '/'
}

export function createAppRouter(history: RouterHistory, qc: QueryClient, api: Api) {
  const router = createRouter({
    history,
    // The sidebar stays in view, so a link can be followed from far down a page.
    scrollBehavior(to, from, savedPosition) {
      if (savedPosition) return savedPosition
      // The scrollY check also avoids calling scrollTo in jsdom, which lacks it.
      if (to.path !== from.path && window.scrollY > 0) return { top: 0 }
      return false
    },
    routes: [
      {
        path: '/setup',
        name: 'setup',
        component: () => import('@/pages/SetupPage.vue'),
        meta: { guest: true },
      },
      {
        path: '/login',
        name: 'login',
        component: () => import('@/pages/LoginPage.vue'),
        meta: { guest: true },
      },
      {
        path: '/',
        component: () => import('@/layouts/AppShell.vue'),
        children: [
          { path: '', redirect: '/hosts' },
          {
            path: 'hosts',
            name: 'hosts',
            component: () => import('@/pages/HostsPage.vue'),
            meta: { title: 'Proxy Hosts' },
          },
          {
            path: 'redirection-hosts',
            name: 'redirection-hosts',
            component: () => import('@/pages/RedirectionHostsPage.vue'),
            meta: { title: 'Redirection Hosts' },
          },
          {
            path: 'certificates',
            name: 'certificates',
            component: () => import('@/pages/CertificatesPage.vue'),
            meta: { title: 'Certificates' },
          },
          {
            path: 'settings',
            name: 'settings',
            component: () => import('@/pages/SettingsPage.vue'),
            meta: { title: 'Settings' },
          },
          {
            path: 'access-lists',
            name: 'access-lists',
            component: () => import('@/pages/AccessListsPage.vue'),
            meta: { title: 'Access Lists' },
          },
          {
            path: 'logs',
            name: 'logs',
            component: () => import('@/pages/LogsPage.vue'),
            meta: { title: 'Logs', adminOnly: true, fillHeight: true },
          },
          {
            path: 'users',
            name: 'users',
            component: () => import('@/pages/UsersPage.vue'),
            meta: { title: 'Users', adminOnly: true },
          },
        ],
      },
      // Unknown paths get a 404 page. It is outside the shell because a
      // signed-out visitor can land on it too.
      {
        path: '/:pathMatch(.*)*',
        name: 'not-found',
        component: () => import('@/pages/NotFoundPage.vue'),
        meta: { notFound: true },
      },
    ],
  })

  router.beforeEach(async (to) => {
    const status = await fetchStatus(qc, api)

    // While no user exists the only reachable page is setup.
    if (status.setupRequired) return to.name === 'setup' ? true : { name: 'setup' }
    if (to.name === 'setup') return { path: '/' }

    if (to.meta.notFound) return true

    const auth = useAuthStore()
    if (!auth.loaded) auth.setUser(await api.getMe())

    if (!auth.user) {
      return to.meta.guest ? true : { name: 'login', query: { redirect: to.fullPath } }
    }
    if (to.meta.guest) return { path: safeRedirect(to.query.redirect) }
    if (to.meta.adminOnly && auth.user.role !== 'admin') return { path: '/' }
    return true
  })

  return router
}
