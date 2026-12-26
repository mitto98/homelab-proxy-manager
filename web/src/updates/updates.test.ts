import { afterEach, describe, expect, it } from 'vitest'
import type { Updates } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const updates: Updates = {
  enabled: true,
  checkedAt: '2026-01-02T03:04:05Z',
  error: '',
  panel: { current: '0.1.0', latest: '0.2.0', updateAvailable: true, url: 'https://github.com/p' },
  traefik: {
    current: '3.7.19',
    latest: '3.8.0',
    updateAvailable: true,
    url: 'https://github.com/t',
  },
  traefikBundled: false,
}

const api = (u: () => Updates, user: typeof admin | typeof viewer = admin) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
  'GET /api/dns-providers': () => json(200, { providers: ['cloudflare'] }),
  'GET /api/settings/dns': () =>
    json(200, { provider: '', variables: [], credentialsUnreadable: false }),
  'GET /api/settings/logs': () => json(200, { traefikLogLevel: 'ERROR', accessLog: false }),
  'GET /api/system/updates': () => json(200, u()),
  'GET /api/system/traefik-update': () =>
    json(200, {
      supported: false,
      phase: 'idle',
      action: 'update',
      from: '',
      to: '',
      error: '',
      revertTo: '',
    }),
})

afterEach(() => {
  document.body.innerHTML = ''
})

const banner = () => document.body.querySelector('[data-testid=update-banner]')?.textContent ?? ''
const dismiss = (name: string) =>
  document.body
    .querySelector<HTMLElement>(`[aria-label="Dismiss the ${name} update notice"]`)!
    .click()
const section = () =>
  [...document.body.querySelectorAll('section')].find(
    (s) => s.querySelector('h3')?.textContent?.trim() === 'Updates',
  )!

describe('update banner', () => {
  it('announces both updates, and stays dismissed until a newer version', async () => {
    let current = updates
    mockApi(api(() => current))
    await mountApp('/settings')
    await settle()
    expect(banner()).toContain('Proxy Manager 0.2.0 is available')
    expect(banner()).toContain('Traefik 3.8.0 is available')
    const guides = [...document.body.querySelectorAll('[data-testid=update-banner] a')]
      .filter((l) => l.textContent?.trim() === 'how to upgrade')
      .map((l) => l.getAttribute('href')!.split('/').pop())
    expect(guides).toEqual(['upgrading.md', 'upgrading.md#traefik'])

    dismiss('Traefik')
    await settle()
    expect(banner()).toContain('Proxy Manager 0.2.0')
    expect(banner()).not.toContain('Traefik')

    document.body.innerHTML = ''
    await mountApp('/settings')
    await settle()
    expect(banner()).not.toContain('Traefik')

    document.body.innerHTML = ''
    current = { ...updates, traefik: { ...updates.traefik, latest: '3.8.1' } }
    await mountApp('/settings')
    await settle()
    expect(banner()).toContain('Traefik 3.8.1 is available')
  })

  it('leaves a bundled Traefik to the Settings page', async () => {
    mockApi(api(() => ({ ...updates, traefikBundled: true })))
    await mountApp('/settings')
    await settle()
    expect(banner()).toContain('Proxy Manager 0.2.0')
    expect(banner()).not.toContain('Traefik')
    expect(section().textContent).toContain('3.8.0 is available')
    expect(section().textContent).toContain('part of the Docker image')
  })

  it('is not shown to a viewer, who reads the versions in Settings', async () => {
    mockApi(api(() => updates, viewer))
    await mountApp('/settings')
    await settle()
    expect(document.body.querySelector('[data-testid=update-banner]')).toBeNull()
    expect(section().textContent).toContain('0.2.0 is available')
    expect(section().querySelector('[role=switch]')!.matches(':disabled')).toBe(true)
    expect(section().textContent).not.toContain('Save')
  })
})

describe('Updates section', () => {
  it('turns the check off', async () => {
    let current = updates
    const { calls } = mockApi({
      ...api(() => current),
      'PUT /api/system/updates': (rec) => {
        const none = { latest: '', updateAvailable: false, url: '' }
        current = {
          ...updates,
          enabled: false,
          checkedAt: null,
          panel: { ...updates.panel, ...none },
          traefik: { ...updates.traefik, ...none },
        }
        return json(200, rec.body)
      },
    })
    await mountApp('/settings')
    await settle()
    section().querySelector<HTMLElement>('[role=switch]')!.click()
    await settle()
    section().querySelector<HTMLButtonElement>('button[type=submit]')!.click()
    await settle()
    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({ enabled: false })
    expect(section().textContent).toContain('Update check saved')
    expect(section().textContent).not.toContain('Last checked')
    expect(banner().trim()).toBe('')
  })

  it('says why a check failed', async () => {
    mockApi(api(() => ({ ...updates, checkedAt: null, error: 'no route to host' })))
    await mountApp('/settings')
    await settle()
    expect(section().textContent).toContain('The last check failed: no route to host')
  })
})
