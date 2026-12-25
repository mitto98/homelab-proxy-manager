import { expect, test, type Page } from '@playwright/test'

// Runs after 01-smoke (admin) in the shared database. As admin it creates one
// host, Access List, resolver and viewer through the API, shows that the admin
// has the write controls on every page, then signs in as the viewer and shows
// that the same pages are read-only, and that a write forced past the UI is
// refused with 403. It cleans up after itself.
const admin = { username: 'admin', password: 'correct horse battery' }
const viewer = { username: 'viewer-ro', password: 'viewer password 1' }

async function signIn(page: Page, who: { username: string; password: string }) {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(who.username)
  await page.getByLabel('Password', { exact: true }).fill(who.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)
}

async function signOut(page: Page) {
  await page.getByRole('button', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/login/)
}

/** Every field of the open slide-over is disabled and nothing in it saves or deletes. */
async function expectReadOnlySheet(page: Page, name: RegExp) {
  const sheet = page.getByRole('dialog', { name })
  await expect(sheet).toBeVisible()
  for (const field of await sheet.locator('input, select, textarea').all()) {
    await expect(field).toBeDisabled()
  }
  for (const label of ['Save', 'Delete', 'Cancel']) {
    await expect(sheet.getByRole('button', { name: label, exact: true })).toHaveCount(0)
  }
  await expect(sheet.getByRole('button', { name: 'Close', exact: true }).first()).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()
}

test('a viewer reads every page and cannot write; an admin can', async ({ page }) => {
  await signIn(page, admin)
  const ids: {
    host?: number
    redirect?: number
    list?: number
    resolver?: number
    user?: number
  } = {}

  // Seed through the API as admin.
  const seed = async (path: string, data: unknown) => {
    const r = await page.request.post(path, { data })
    expect(r.status(), path).toBe(201)
    return ((await r.json()) as { id: number }).id
  }
  ids.user = await seed('/api/users', { ...viewer, role: 'viewer' })
  ids.redirect = await seed('/api/redirection-hosts', {
    domains: ['viewer-old.example.com'],
    entrypointIds: [1],
    redirectTarget: 'https://viewer-new.example.com',
  })
  ids.resolver = await seed('/api/acme-resolvers', {
    name: 'viewer-ca',
    email: 'admin@example.com',
    challenge: 'http',
    useStaging: true,
  })
  ids.list = await seed('/api/access-lists', {
    name: 'viewer-list',
    users: [{ username: 'alice', password: 'correct horse battery' }],
    rules: ['192.168.0.0/16'],
  })
  ids.host = await seed('/api/hosts', {
    domains: ['viewer.example.com'],
    entrypointIds: [1],
    upstreamScheme: 'http',
    upstreamHost: 'viewer-app',
    upstreamPort: 8080,
    upstreamSkipTlsVerify: false,
    enabled: true,
    forceHttps: false,
    hstsEnabled: false,
    hstsIncludeSubdomains: false,
  })

  const nav = page.getByRole('navigation', { name: 'Main' })
  const add = (name: string) => page.getByRole('button', { name, exact: true })
  const customTab = () => page.getByRole('tab', { name: 'Custom' })

  // The admin has the write controls on every page.
  await expect(add('Add Proxy Host')).toBeVisible()
  await page.goto('/redirection-hosts')
  await expect(add('Add Redirection Host')).toBeVisible()
  await page.goto('/access-lists')
  await expect(add('Add Access List')).toBeVisible()
  await page.goto('/certificates')
  await expect(add('Add ACME Resolver')).toBeVisible()
  await expect(add('Save defaults')).toBeVisible()
  await customTab().click()
  await expect(add('Add custom certificate')).toBeVisible()
  await page.goto('/settings')
  // DNS provider, Traefik log, Access log and Updates each have their own Save.
  await expect(add('Save')).toHaveCount(4)
  await expect(nav.getByRole('link', { name: 'Users' })).toBeVisible()
  await signOut(page)

  // The viewer sees the same pages and no write control.
  await signIn(page, viewer)
  await expect(nav.getByRole('link', { name: 'Users' })).toHaveCount(0)

  await expect(page.getByRole('row').filter({ hasText: 'viewer.example.com' })).toBeVisible()
  await expect(add('Add Proxy Host')).toHaveCount(0)
  await page.getByRole('button', { name: 'View viewer.example.com' }).click()
  await expectReadOnlySheet(page, /Proxy Host/)

  await nav.getByRole('link', { name: 'Redirection Hosts' }).click()
  await expect(page.getByRole('row').filter({ hasText: 'viewer-old.example.com' })).toBeVisible()
  await expect(add('Add Redirection Host')).toHaveCount(0)
  await page.getByRole('button', { name: 'View viewer-old.example.com' }).click()
  await expectReadOnlySheet(page, /Redirection Host/)

  await nav.getByRole('link', { name: 'Access Lists' }).click()
  await expect(page.getByRole('row').filter({ hasText: 'viewer-list' })).toBeVisible()
  await expect(add('Add Access List')).toHaveCount(0)
  await page.getByRole('button', { name: 'View viewer-list' }).click()
  await expectReadOnlySheet(page, /Access List/)

  await nav.getByRole('link', { name: 'Certificates' }).click()
  await expect(page.getByRole('row').filter({ hasText: 'viewer-ca' })).toBeVisible()
  await expect(add('Add ACME Resolver')).toHaveCount(0)
  await expect(add('Save defaults')).toHaveCount(0)
  await expect(page.getByLabel('Default ACME email')).toBeDisabled()
  await page.getByRole('button', { name: 'View viewer-ca' }).click()
  await expectReadOnlySheet(page, /ACME Resolver/)
  await customTab().click()
  await expect(add('Add custom certificate')).toHaveCount(0)
  await page.getByRole('tab', { name: 'Issued' }).click()
  await expect(page.getByRole('tabpanel')).toBeVisible()

  await nav.getByRole('link', { name: 'Settings' }).click()
  await expect(page.getByLabel('Provider', { exact: true })).toBeDisabled()
  await expect(page.getByLabel('Log level')).toBeDisabled()
  await expect(page.getByLabel('Write an access log')).toBeDisabled()
  await expect(add('Save')).toHaveCount(0)

  await page.goto('/users')
  await expect(page).toHaveURL(/\/hosts$/)

  // A write forced past the UI is refused by the API, and nothing changed.
  const refused = async (method: 'post' | 'put' | 'delete', path: string, data?: unknown) => {
    const r = await page.request[method](path, { data: data ?? {} })
    expect(r.status(), `${method} ${path}`).toBe(403)
  }
  await refused('post', '/api/hosts')
  await refused('put', `/api/hosts/${ids.host}`)
  await refused('delete', `/api/hosts/${ids.host}`)
  await refused('post', '/api/redirection-hosts')
  await refused('put', `/api/redirection-hosts/${ids.redirect}`)
  await refused('delete', `/api/redirection-hosts/${ids.redirect}`)
  await refused('post', '/api/access-lists')
  await refused('put', `/api/access-lists/${ids.list}`)
  await refused('delete', `/api/access-lists/${ids.list}`)
  await refused('post', '/api/acme-resolvers')
  await refused('delete', `/api/acme-resolvers/${ids.resolver}`)
  await refused('post', '/api/custom-certificates')
  await refused('put', '/api/settings')
  await refused('put', '/api/settings/dns')
  await refused('post', '/api/users')
  await refused('delete', `/api/users/${ids.user}`)
  const hosts = (await (await page.request.get('/api/hosts')).json()) as { id: number }[]
  expect(hosts.map((h) => h.id)).toContain(ids.host)
  await signOut(page)

  // Clean up as admin.
  await signIn(page, admin)
  const gone = async (path: string) => {
    const r = await page.request.delete(path, { data: {} })
    expect(r.status(), path).toBe(204)
  }
  await gone(`/api/hosts/${ids.host}`)
  await gone(`/api/redirection-hosts/${ids.redirect}`)
  await gone(`/api/access-lists/${ids.list}`)
  await gone(`/api/acme-resolvers/${ids.resolver}`)
  await gone(`/api/users/${ids.user}`)
})
