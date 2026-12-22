import { afterEach, describe, expect, it, vi } from 'vitest'
import { setUnauthorizedHandler } from '@/api/client'
import { expireSession } from '@/session'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'
import { clearToasts, toasts } from '@/toasts'
// The router loads this page lazily; load it up front so that a slow first import on a
// busy machine does not count against the wait for the navigation.
import '@/pages/LoginPage.vue'

const status = () => json(200, { setupRequired: false, version: 'test' })
const signedIn = { 'GET /api/status': status, 'GET /api/auth/me': () => json(200, admin) }

afterEach(() => {
  setUnauthorizedHandler(null)
  clearToasts()
  document.body.innerHTML = ''
})

describe('unknown routes', () => {
  it('shows the 404 page to a signed-in user', async () => {
    mockApi({ ...signedIn })
    const { wrapper } = await mountApp('/no/such/page')
    expect(wrapper.text()).toContain('Page not found')
    expect(wrapper.find('a[href="/"]').exists()).toBe(true)
  })

  it('shows the 404 page to a signed-out visitor instead of the login page', async () => {
    mockApi({ 'GET /api/status': status, 'GET /api/auth/me': () => json(401, { error: 'x' }) })
    const { wrapper, router } = await mountApp('/no/such/page')
    expect(router.currentRoute.value.name).toBe('not-found')
    expect(wrapper.text()).toContain('Page not found')
  })
})

describe('loading and error states', () => {
  it('shows a skeleton while the list loads', async () => {
    mockApi({ ...signedIn, 'GET /api/hosts': () => new Promise<Response>(() => {}) })
    const { wrapper } = await mountApp('/hosts')
    expect(wrapper.find('[data-testid=loading-skeleton]').exists()).toBe(true)
  })

  it('offers a retry that loads the list when the request works the second time', async () => {
    let calls = 0
    mockApi({
      ...signedIn,
      'GET /api/hosts': () =>
        ++calls === 1 ? json(500, { error: 'internal error' }) : json(200, []),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(wrapper.get('[data-testid=error-state]').text()).toContain('internal error')
    await wrapper.get('[data-testid=error-state] button').trigger('click')
    await settle()
    expect(wrapper.find('[data-testid=error-state]').exists()).toBe(false)
    expect(wrapper.text()).toContain('No proxy hosts yet')
  })

  it('shows the empty state with its explanation', async () => {
    mockApi({ ...signedIn, 'GET /api/hosts': () => json(200, []) })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(wrapper.get('[data-testid=empty-state]').text()).toContain('No proxy hosts yet')
  })
})

describe('an expired session', () => {
  it('sends a signed-in user to login, remembering the page, and says why', async () => {
    let expired = false
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => (expired ? json(401, { error: 'not signed in' }) : json(200, [])),
    })
    const { wrapper, router, queryClient } = await mountApp('/hosts')
    await settle()
    setUnauthorizedHandler(() => expireSession(queryClient))
    expired = true
    await queryClient.invalidateQueries({ queryKey: ['hosts'] })
    // The shell's watcher navigates asynchronously after the user is cleared.
    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('login'))
    await settle()
    expect(router.currentRoute.value.query.redirect).toBe('/hosts')
    expect(toasts.value.map((t) => t.text)).toEqual([
      'Your session expired. Sign in again to continue.',
    ])
    expect(wrapper.text()).toContain('Sign in')
  })

  it('does not treat a wrong password as an expired session', async () => {
    mockApi({
      'GET /api/status': status,
      'GET /api/auth/me': () => json(401, { error: 'x' }),
      'POST /api/auth/login': () => json(401, { error: 'invalid username or password' }),
    })
    const { wrapper, queryClient } = await mountApp('/login')
    setUnauthorizedHandler(() => expireSession(queryClient))
    await wrapper.find('input[type=text]').setValue('admin')
    await wrapper.find('input[type=password]').setValue('password-one-1')
    await wrapper.find('form').trigger('submit')
    await settle()
    expect(toasts.value).toHaveLength(0)
    expect(wrapper.get('[role=alert]').text()).toBe('invalid username or password')
  })
})
