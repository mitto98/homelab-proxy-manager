import { afterEach, describe, expect, it, vi } from 'vitest'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const signedIn = (user: typeof admin | typeof viewer = admin) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
})
const defaults = { traefikLogLevel: 'ERROR', accessLog: false }

afterEach(() => {
  vi.useRealTimers()
  document.body.innerHTML = ''
})

function field(label: string): HTMLInputElement | HTMLSelectElement | HTMLButtonElement {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )
  if (!l) throw new Error(`no label ${label}`)
  return document.getElementById(l.htmlFor) as HTMLInputElement
}
function button(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  return el
}

describe('Logs page', () => {
  it('is in the sidebar for admins only', async () => {
    mockApi({ ...signedIn(admin), 'GET /api/hosts': () => json(200, []) })
    let { wrapper } = await mountApp('/hosts')
    expect(wrapper.get('nav a[href="/logs"]').text()).toBe('Logs')
    document.body.innerHTML = ''

    mockApi({ ...signedIn(viewer), 'GET /api/hosts': () => json(200, []) })
    ;({ wrapper } = await mountApp('/hosts'))
    expect(wrapper.find('nav a[href="/logs"]').exists()).toBe(false)
  })

  it('shows the Traefik log tail, then polls with the returned offset for new lines', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    let polls = 0
    const { fetchMock } = mockApi({
      ...signedIn(),
      'GET /api/settings/logs': () => json(200, defaults),
      'GET /api/logs/traefik': () =>
        polls++ === 0
          ? json(200, { lines: ['first line', 'second line'], next: 24 })
          : json(200, { lines: ['third line'], next: 35 }),
    })
    await mountApp('/logs')
    await settle()
    expect(document.body.textContent).toContain('second line')

    await vi.advanceTimersByTimeAsync(5000)
    await settle()
    expect(document.body.textContent).toContain('first line')
    expect(document.body.textContent).toContain('third line')
    const urls = fetchMock.mock.calls.map(([req]) => (req as Request).url)
    expect(urls.some((u) => u.includes('/api/logs/traefik?after=24'))).toBe(true)
  })

  it('says how to turn the access log on while it is off', async () => {
    mockApi({
      ...signedIn(),
      'GET /api/settings/logs': () => json(200, defaults),
      'GET /api/logs/traefik': () => json(200, { lines: [], next: 0 }),
      'GET /api/logs/access': () => json(200, { lines: [], next: 0 }),
    })
    await mountApp('/logs')
    await settle()
    button('Access log').dispatchEvent(new MouseEvent('mousedown', { bubbles: true }))
    button('Access log').click()
    await settle()
    expect(document.body.textContent).toContain('The access log is off')
  })

  it('saves the log level and the access log switch', async () => {
    let current: unknown = defaults
    const { calls } = mockApi({
      ...signedIn(),
      'GET /api/settings/logs': () => json(200, current),
      'PUT /api/settings/logs': (rec) => {
        current = rec.body
        return new Response(JSON.stringify(rec.body), {
          status: 200,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'true' },
        })
      },
      'GET /api/logs/traefik': () => json(200, { lines: [], next: 0 }),
    })
    await mountApp('/logs')
    await settle()

    const level = field('Log level') as HTMLSelectElement
    level.value = 'DEBUG'
    level.dispatchEvent(new Event('change', { bubbles: true }))
    ;(field('Write an access log') as HTMLButtonElement).click()
    await settle()
    button('Save').click()
    await settle()

    const put = calls.find((c) => c.method === 'PUT')
    expect(put?.body).toEqual({ traefikLogLevel: 'DEBUG', accessLog: true })
    expect(document.body.textContent).toContain('Traefik restarted')
  })
})
