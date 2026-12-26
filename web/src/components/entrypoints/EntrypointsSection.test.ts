import { afterEach, describe, expect, it } from 'vitest'
import type { Entrypoint } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'
import { defaultEntrypoint } from '@/test/hosts'

// The Entrypoints section of Settings and its slide-over, for the catch-all:
// what an entrypoint answers for a domain no enabled host serves.

const forwarding: Entrypoint = {
  ...defaultEntrypoint,
  id: 2,
  name: 'wan',
  httpPort: 8080,
  httpsPort: 8443,
  catchAll: 'forward',
  catchAllScheme: 'https',
  catchAllHost: 'nas.lan',
  catchAllPort: 8081,
  catchAllSkipTlsVerify: true,
}
const noUpstream = {
  catchAllScheme: 'http',
  catchAllHost: '',
  catchAllPort: 0,
  catchAllSkipTlsVerify: false,
}
const WARNING =
  'The service becomes reachable under any name on this entrypoint, without an Access List.'
const HTTPS_NOTE =
  'On HTTPS, a browser shows a certificate warning first for a name no certificate covers.'

type Routes = Parameters<typeof mockApi>[0]

async function openSettings(
  entrypoints: Entrypoint[],
  user: typeof admin | typeof viewer = admin,
  routes: Routes = {},
) {
  const api = mockApi({
    'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
    'GET /api/auth/me': () => json(200, user),
    'GET /api/dns-providers': () => json(200, { providers: [] }),
    'GET /api/settings/dns': () =>
      json(200, { provider: '', variables: [], credentialsUnreadable: false }),
    'GET /api/settings/logs': () => json(200, { traefikLogLevel: 'ERROR', accessLog: false }),
    'GET /api/entrypoints': () => json(200, entrypoints),
    'GET /api/hosts': () => json(200, []),
    'GET /api/redirection-hosts': () => json(200, []),
    ...routes,
  })
  await mountApp('/settings')
  await settle()
  return api
}

async function click(el: HTMLElement) {
  el.click()
  await settle()
}
const sheet = () => {
  const el = document.body.querySelector<HTMLElement>('[data-slot=sheet-content]')
  if (!el) throw new Error('no slide-over')
  return el
}
function button(text: string, root: ParentNode = document.body) {
  const el = [...root.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)
  if (!el) throw new Error(`no button ${text}`)
  return el
}
const byLabel = (label: string) =>
  document.body.querySelector(`[aria-label="${label}"]`) as HTMLElement
const findLabel = (text: string) =>
  [...sheet().querySelectorAll('label')].find((l) => l.textContent?.trim() === text)
function field(label: string): HTMLInputElement {
  const l = findLabel(label)
  if (!l) throw new Error(`no label ${label}`)
  return document.getElementById(l.htmlFor) as HTMLInputElement
}
async function fill(label: string, value: string) {
  const el: HTMLInputElement | HTMLSelectElement = field(label)
  el.value = value
  el.dispatchEvent(
    new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }),
  )
  await settle()
}
const testid = (id: string) => sheet().querySelector(`[data-testid=${id}]`)
const UPSTREAM = ['Scheme', 'Upstream host', 'Port']
const SKIP = 'Skip upstream TLS verification'

async function openNew() {
  await click(button('Add Entrypoint'))
  await fill('Name', 'edge')
}
async function save() {
  await click(button('Save', sheet()))
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('the catch-all column', () => {
  it('says what each entrypoint does with unknown domains', async () => {
    await openSettings([
      defaultEntrypoint,
      { ...defaultEntrypoint, id: 2, name: 'paged', catchAll: 'page' },
      { ...forwarding, id: 3 },
      {
        ...forwarding,
        id: 4,
        name: 'v6',
        catchAllScheme: 'http',
        catchAllHost: '2001:db8::1',
        catchAllPort: 80,
      },
    ])
    const headers = [...document.body.querySelectorAll('th')].map((h) => h.textContent?.trim())
    expect(headers).toContain('Unknown domains')
    const cell = (id: number) =>
      document.body
        .querySelector(`[data-testid=entrypoint-row-${id}] [data-testid=catch-all]`)
        ?.textContent?.trim()
    expect(cell(1)).toBe("Traefik's 404")
    expect(cell(2)).toBe('Fallback page')
    expect(cell(3)).toBe('Forward to https://nas.lan:8081')
    expect(cell(4)).toBe('Forward to http://[2001:db8::1]:80')
  })
})

describe('the catch-all section of the entrypoint form', () => {
  it("starts a new entrypoint on Traefik's 404, with nothing else to fill in", async () => {
    const { calls } = await openSettings([], admin, {
      'POST /api/entrypoints': () => json(201, defaultEntrypoint),
    })
    await openNew()
    const headings = [...sheet().querySelectorAll('h3')].map((h) => h.textContent?.trim())
    expect(headings).toContain('Requests for unknown domains')
    const select = field('Answer with') as unknown as HTMLSelectElement
    expect(select.value).toBe('none')
    expect([...select.options].map((o) => [o.value, o.textContent?.trim()])).toEqual([
      ['none', "Traefik's 404"],
      ['page', 'Show a fallback page'],
      ['forward', 'Forward to a service'],
    ])
    for (const label of [...UPSTREAM, SKIP]) expect(findLabel(label), label).toBeUndefined()
    expect(testid('catch-all-warning')).toBeNull()
    expect(testid('catch-all-https-note')).toBeNull()
    await save()
    expect(calls.find((c) => c.method === 'POST')!.body).toMatchObject({
      catchAll: 'none',
      ...noUpstream,
    })
  })

  it('shows the upstream fields and the warning only for forward', async () => {
    await openSettings([])
    await openNew()

    await fill('Answer with', 'page')
    for (const label of [...UPSTREAM, SKIP]) expect(findLabel(label), label).toBeUndefined()
    expect(testid('catch-all-warning')).toBeNull()
    expect(testid('catch-all-https-note')?.textContent?.trim()).toBe(HTTPS_NOTE)

    await fill('Answer with', 'forward')
    expect(field('Scheme').value).toBe('http')
    expect(field('Upstream host').value).toBe('')
    expect(field('Port').value).toBe('')
    expect(findLabel(SKIP)).toBeUndefined()
    expect(testid('catch-all-warning')?.textContent?.trim()).toBe(WARNING)
    expect(testid('catch-all-https-note')?.textContent?.trim()).toBe(HTTPS_NOTE)

    await fill('Scheme', 'https')
    expect(findLabel(SKIP)).toBeDefined()

    await fill('Answer with', 'none')
    for (const label of [...UPSTREAM, SKIP]) expect(findLabel(label), label).toBeUndefined()
    expect(testid('catch-all-warning')).toBeNull()
    expect(testid('catch-all-https-note')).toBeNull()
  })

  it('asks for the host and port of a forward before sending anything', async () => {
    const { calls } = await openSettings([])
    await openNew()
    await fill('Answer with', 'forward')
    await save()
    expect(sheet().textContent).toContain('Enter the upstream host')
    expect(sheet().textContent).toContain('Enter a port number')
    await fill('Upstream host', 'nas.lan')
    await fill('Port', '70000')
    await save()
    expect(sheet().textContent).toContain('The port must be between 1 and 65535')
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
  })

  it('sends a forward as typed', async () => {
    const { calls } = await openSettings([], admin, {
      'POST /api/entrypoints': () => json(201, forwarding),
    })
    await openNew()
    await fill('Answer with', 'forward')
    await fill('Scheme', 'https')
    await fill('Upstream host', 'nas.lan')
    await fill('Port', '8081')
    await click(field(SKIP))
    await save()
    expect(calls.find((c) => c.method === 'POST')!.body).toMatchObject({
      catchAll: 'forward',
      catchAllScheme: 'https',
      catchAllHost: 'nas.lan',
      catchAllPort: 8081,
      catchAllSkipTlsVerify: true,
    })
  })

  it('turns TLS verification back on when the scheme goes back to http', async () => {
    const { calls } = await openSettings([forwarding], admin, {
      'PUT /api/entrypoints/2': () => json(200, forwarding),
    })
    await click(byLabel('Edit wan'))
    await fill('Scheme', 'http')
    await fill('Scheme', 'https')
    expect(field(SKIP).getAttribute('aria-checked')).toBe('false')
    await fill('Scheme', 'http')
    await save()
    expect(calls.find((c) => c.method === 'PUT')!.body).toMatchObject({
      catchAllScheme: 'http',
      catchAllSkipTlsVerify: false,
    })
  })

  it('shows a stored forward, and drops its upstream when changed to the page', async () => {
    const { calls } = await openSettings([forwarding], admin, {
      'PUT /api/entrypoints/2': () => json(200, forwarding),
    })
    await click(byLabel('Edit wan'))
    expect(field('Answer with').value).toBe('forward')
    expect(field('Scheme').value).toBe('https')
    expect(field('Upstream host').value).toBe('nas.lan')
    expect(field('Port').value).toBe('8081')
    expect(field(SKIP).getAttribute('aria-checked')).toBe('true')
    expect(button('Save', sheet()).disabled).toBe(true)
    await fill('Answer with', 'page')
    await save()
    expect(calls.find((c) => c.method === 'PUT')!.body).toMatchObject({
      catchAll: 'page',
      ...noUpstream,
    })
  })

  it.each([
    ['catchAllHost', 'Upstream host', '"bad host" is not a valid host name or IP address'],
    ['catchAllPort', 'Port', 'that port is refused'],
  ])('shows a server 400 on %s at its field', async (name, label, error) => {
    await openSettings([forwarding], admin, {
      'PUT /api/entrypoints/2': () => json(400, { error, field: name }),
    })
    await click(byLabel('Edit wan'))
    await fill('Name', 'wan2')
    await save()
    const input = field(label)
    expect(input.getAttribute('aria-invalid')).toBe('true')
    const described = (input.getAttribute('aria-describedby') ?? '')
      .split(' ')
      .map((id) => document.getElementById(id)?.textContent)
      .join(' ')
    expect(described).toContain(error)
    expect(sheet().querySelector('[role=alert]')?.textContent ?? '').not.toContain(
      'Something went wrong',
    )
  })

  it('is read-only for a viewer', async () => {
    await openSettings([forwarding], viewer)
    await click(byLabel('View wan'))
    for (const label of ['Answer with', ...UPSTREAM, SKIP]) {
      expect(field(label).matches(':disabled'), label).toBe(true)
    }
    expect(field('Upstream host').value).toBe('nas.lan')
    const texts = [...sheet().querySelectorAll('button')].map((b) => b.textContent?.trim())
    expect(texts).not.toContain('Save')
  })
})
