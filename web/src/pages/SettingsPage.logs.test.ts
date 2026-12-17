import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

// The Traefik log and the access log each have their own section on the
// Settings page, saved separately.

const signedIn = (user: typeof admin | typeof viewer = admin) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
  'GET /api/dns-providers': () => json(200, { providers: ['cloudflare'] }),
  'GET /api/settings/dns': () =>
    json(200, { provider: '', variables: [], credentialsUnreadable: false }),
})
const stored = { traefikLogLevel: 'WARN', accessLog: false }

afterEach(() => {
  document.body.innerHTML = ''
})

function section(title: string): HTMLElement {
  const h = [...document.body.querySelectorAll('section h3')].find(
    (x) => x.textContent?.trim() === title,
  )
  if (!h) throw new Error(`no section ${title}`)
  return h.closest('section')!
}
function control(scope: HTMLElement, label: string): HTMLElement {
  const l = [...scope.querySelectorAll('label')].find((x) => x.textContent?.trim() === label)
  if (!l) throw new Error(`no label ${label}`)
  return document.getElementById(l.htmlFor)!
}
function saveIn(scope: HTMLElement): HTMLButtonElement {
  const b = [...scope.querySelectorAll('button')].find((x) => x.textContent?.trim() === 'Save')
  if (!b) throw new Error('no Save button')
  return b
}
function restartedResponse(body: unknown) {
  return new Response(JSON.stringify(body), {
    status: 200,
    headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'true' },
  })
}

describe('Settings page: Traefik log and access log', () => {
  it('saves the Traefik log level on its own, keeping the access log as stored', async () => {
    let current: unknown = stored
    const { calls } = mockApi({
      ...signedIn(),
      'GET /api/settings/logs': () => json(200, current),
      'PUT /api/settings/logs': (rec) => {
        current = rec.body
        return restartedResponse(rec.body)
      },
    })
    await mountApp('/settings')
    await settle()

    const traefik = section('Traefik log')
    expect(() => control(traefik, 'Write an access log')).toThrow()
    const level = control(traefik, 'Log level') as HTMLSelectElement
    expect(level.value).toBe('WARN')
    level.value = 'DEBUG'
    level.dispatchEvent(new Event('change', { bubbles: true }))
    await settle()
    saveIn(traefik).click()
    await settle()

    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({
      traefikLogLevel: 'DEBUG',
      accessLog: false,
    })
    expect(document.body.textContent).toContain('Traefik restarted')
  })

  it('turns the access log on in its own section, keeping the level as stored', async () => {
    let current: unknown = stored
    const { calls } = mockApi({
      ...signedIn(),
      'GET /api/settings/logs': () => json(200, current),
      'PUT /api/settings/logs': (rec) => {
        current = rec.body
        return restartedResponse(rec.body)
      },
    })
    await mountApp('/settings')
    await settle()

    const access = section('Access log')
    expect(() => control(access, 'Log level')).toThrow()
    control(access, 'Write an access log').click()
    await settle()
    saveIn(access).click()
    await settle()

    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({
      traefikLogLevel: 'WARN',
      accessLog: true,
    })
  })

  it('is read-only for a viewer', async () => {
    mockApi({ ...signedIn(viewer), 'GET /api/settings/logs': () => json(200, stored) })
    await mountApp('/settings')
    await settle()
    for (const [title, label] of [
      ['Traefik log', 'Log level'],
      ['Access log', 'Write an access log'],
    ] as const) {
      const s = section(title)
      expect(control(s, label).matches(':disabled')).toBe(true)
      expect(() => saveIn(s)).toThrow()
    }
  })
})
