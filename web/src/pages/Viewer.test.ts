import { afterEach, describe, expect, it } from 'vitest'
import type { AccessList, AcmeResolver, CustomCertificate } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'
import { host, redirectionHost } from '@/test/hosts'

// A signed-in viewer sees every page read-only: no Add, no Save, no Delete, and
// the slide-overs open with disabled fields. The server enforces the role (403);
// these tests are about the UI not offering what would be refused.

const resolver: AcmeResolver = {
  id: 1,
  name: 'production',
  email: 'admin@example.com',
  challenge: 'http',
  useStaging: false,
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
}
const certificate: CustomCertificate = {
  id: 1,
  name: 'wildcard',
  domains: ['*.example.com'],
  certificatePem: '-----BEGIN CERTIFICATE-----',
  notAfter: '2030-01-01T00:00:00Z',
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
}
const list: AccessList = {
  id: 3,
  name: 'Family',
  users: [{ username: 'alice' }],
  rules: ['192.168.0.0/16'],
  hostCount: 0,
}

const api = (user: typeof admin | typeof viewer) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
  'GET /api/system/status': () =>
    json(200, { traefikReachable: true, version: 'v3', warnings: [] }),
  'GET /api/hosts': () => json(200, [host({ id: 1 })]),
  'GET /api/redirection-hosts': () => json(200, [redirectionHost({ id: 2 })]),
  'GET /api/hosts/status': () => json(200, []),
  'GET /api/acme-resolvers': () => json(200, [resolver]),
  'GET /api/custom-certificates': () => json(200, [certificate]),
  'GET /api/access-lists': () => json(200, [list]),
  'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
})

afterEach(() => {
  document.body.innerHTML = ''
})

const buttons = () => [...document.body.querySelectorAll('button')]
const labels = () => buttons().map((b) => b.textContent?.trim())
const byLabel = (label: string) =>
  document.body.querySelector(`[aria-label="${label}"]`) as HTMLElement

/** Every field in the open slide-over is disabled, and nothing can save or delete. */
function expectReadOnlySheet() {
  const sheet = document.body.querySelector('[data-slot=sheet-content]')!
  expect(sheet).not.toBeNull()
  const fields = [...sheet.querySelectorAll('input, select, textarea, [role=switch]')]
  expect(fields.length).toBeGreaterThan(0)
  for (const f of fields) expect(f.matches(':disabled'), f.outerHTML).toBe(true)
  const inSheet = [...sheet.querySelectorAll('button')].map((b) => b.textContent?.trim())
  expect(inSheet).toContain('Close')
  for (const word of ['Save', 'Delete', 'Cancel']) expect(inSheet).not.toContain(word)
  // Nothing else in the slide-over (Remove, Add user, ...) is left clickable.
  for (const b of sheet.querySelectorAll('button')) {
    if (b.textContent?.trim() !== 'Close') expect(b.matches(':disabled'), b.outerHTML).toBe(true)
  }
}

describe('a viewer', () => {
  it('reads Proxy Hosts without Add, Save or Delete', async () => {
    mockApi(api(viewer))
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(wrapper.text()).toContain('app.example.com')
    expect(labels()).not.toContain('Add Proxy Host')
    byLabel('View app.example.com').click()
    await settle()
    expectReadOnlySheet()
  })

  it('reads Redirection Hosts without Add, Save or Delete', async () => {
    mockApi(api(viewer))
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    expect(wrapper.text()).toContain('old.example.com')
    expect(labels()).not.toContain('Add Redirection Host')
    byLabel('View old.example.com').click()
    await settle()
    expectReadOnlySheet()
  })

  it('reads Access Lists, including the list users', async () => {
    mockApi(api(viewer))
    await mountApp('/access-lists')
    await settle()
    expect(labels()).not.toContain('Add Access List')
    byLabel('View Family').click()
    await settle()
    expectReadOnlySheet()
    const sheet = document.body.querySelector('[data-slot=sheet-content]')!
    expect(sheet.textContent).not.toContain('Add user')
  })

  it('reads the resolvers and the defaults on Certificates', async () => {
    mockApi(api(viewer))
    await mountApp('/certificates')
    await settle()
    expect(labels()).not.toContain('Add ACME Resolver')
    expect(labels()).not.toContain('Save defaults')
    const defaults = document.body.querySelector('input[type=email]') as HTMLInputElement
    expect(defaults.matches(':disabled')).toBe(true)
    byLabel('View production').click()
    await settle()
    expectReadOnlySheet()
  })

  it('reads the custom certificates', async () => {
    mockApi(api(viewer))
    await mountApp('/certificates')
    await settle()
    const tab = [...document.body.querySelectorAll('[role=tab]')].find(
      (t) => t.textContent === 'Custom',
    ) as HTMLElement
    tab.dispatchEvent(new MouseEvent('mousedown', { bubbles: true, button: 0 }))
    tab.click()
    await settle()
    expect(labels()).not.toContain('Add custom certificate')
    byLabel('View wildcard').click()
    await settle()
    expectReadOnlySheet()
  })

  it('does not get the Users page', async () => {
    mockApi(api(viewer))
    const { wrapper, router } = await mountApp('/users')
    await settle()
    expect(router.currentRoute.value.path).toBe('/hosts')
    expect(wrapper.find('nav a[href="/users"]').exists()).toBe(false)
  })
})

describe('an admin', () => {
  it('still gets the write controls the viewer lacks', async () => {
    mockApi(api(admin))
    await mountApp('/access-lists')
    await settle()
    expect(labels()).toContain('Add Access List')
    byLabel('Edit Family').click()
    await settle()
    const inSheet = [...document.body.querySelectorAll('[data-slot=sheet-content] button')].map(
      (b) => b.textContent?.trim(),
    )
    expect(inSheet).toEqual(expect.arrayContaining(['Save', 'Delete', 'Cancel']))
  })
})
