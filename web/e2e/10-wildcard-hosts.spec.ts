import { expect, test } from '@playwright/test'

// Runs after the specs that created the admin and left no resolvers or hosts
// behind (08 clears the DNS provider, 09 its Access Lists). It sets a provider,
// creates a DNS resolver and a wildcard host through the forms, and cleans up.
const username = 'admin'
const password = 'correct horse battery'
// The server answers 415 to a state-changing request without a JSON content type.
const json = { headers: { 'Content-Type': 'application/json' } }

test('a wildcard host uses a DNS resolver, and the rules show in the forms', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const nav = page.getByRole('navigation', { name: 'Main' })
  const hostSheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const resolverSheet = page.getByRole('dialog', { name: /ACME Resolver/ })

  // Without a DNS provider the DNS challenge cannot be chosen.
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await expect(resolverSheet.getByRole('option', { name: /DNS-01/ })).toBeDisabled()
  await expect(resolverSheet.getByTestId('dns-unavailable')).toContainText('needs a DNS provider')
  await resolverSheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(resolverSheet).toBeHidden()

  // Set a provider (the credentials are fake: nothing is issued here).
  const put = await page.request.put('/api/settings/dns', {
    data: { provider: 'cloudflare', variables: [{ name: 'CF_DNS_API_TOKEN', value: 'e2e-token' }] },
  })
  expect(put.status()).toBe(200)

  await page.reload()
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await resolverSheet.getByLabel('Name').fill('wild-dns')
  await resolverSheet.getByLabel('Contact email').fill('admin@example.com')
  await resolverSheet.getByLabel('Challenge method').selectOption('dns')
  await resolverSheet.getByLabel("Use the Let's Encrypt staging environment").click()
  await resolverSheet.getByRole('button', { name: 'Save' }).click()
  await expect(resolverSheet).toBeHidden()
  await expect(page.getByRole('row').filter({ hasText: 'wild-dns' })).toContainText('DNS-01')

  // A plain resolver to show that it is not offered to a wildcard host.
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await resolverSheet.getByLabel('Name').fill('plain-http')
  await resolverSheet.getByLabel('Contact email').fill('admin@example.com')
  await resolverSheet.getByRole('button', { name: 'Save' }).click()
  await expect(resolverSheet).toBeHidden()

  // The host form: a wildcard narrows the certificate list and suggests the apex.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const domains = hostSheet.getByLabel('Domain names')
  const certificate = hostSheet.getByLabel('Certificate')
  await domains.fill('app.wild.test')
  await domains.press('Enter')
  const acme = certificate.locator('optgroup[label="ACME resolvers"] option')
  await expect(acme).toHaveCount(2)
  await domains.fill('*.wild.test')
  await domains.press('Enter')
  await expect(acme).toHaveCount(1) // only wild-dns
  await expect(certificate.locator('optgroup[label="Custom certificates"]')).toHaveCount(0)
  await expect(hostSheet.getByTestId('apex-suggestion')).toContainText(
    '*.wild.test does not cover wild.test',
  )
  await hostSheet.getByRole('button', { name: 'Also add wild.test' }).click()
  await expect(hostSheet.getByTestId('apex-suggestion')).toBeHidden()
  await certificate.selectOption({ label: 'wild-dns (DNS-01, staging)' })
  await hostSheet.getByLabel('Upstream host').fill('192.168.1.20')
  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toBeHidden()
  await expect(page.getByRole('row').filter({ hasText: 'app.wild.test' })).toBeVisible()

  // The generated file has the router and its explicit domains.
  const hosts = await (await page.request.get('/api/hosts')).json()
  const wild = hosts.find((h: { domains: string[] }) => h.domains.includes('*.wild.test'))
  expect(wild.domains).toEqual(['app.wild.test', '*.wild.test', 'wild.test'])
  expect(wild.acmeResolverId).not.toBeNull()

  // The server's rules hold for a client that skips the form.
  const refused = await page.request.put(`/api/hosts/${wild.id}`, {
    data: { ...wild, acmeResolverId: null },
  })
  expect(refused.status()).toBe(400)

  // A resolver that wildcard hosts use keeps its challenge; the form shows the 409.
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('button', { name: 'Edit wild-dns' }).click()
  await resolverSheet.getByLabel('Challenge method').selectOption('http')
  await resolverSheet.getByRole('button', { name: 'Save' }).click()
  await expect(resolverSheet).toContainText('hosts with wildcard domains use this resolver')
  await resolverSheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(resolverSheet).toBeHidden()

  // Clean up for the specs that follow: host, resolvers, then the provider.
  expect((await page.request.delete(`/api/hosts/${wild.id}`, json)).status()).toBe(204)
  const resolvers = await (await page.request.get('/api/acme-resolvers')).json()
  for (const r of resolvers) {
    expect((await page.request.delete(`/api/acme-resolvers/${r.id}`, json)).status()).toBe(204)
  }
  const cleared = await page.request.put('/api/settings/dns', {
    data: { provider: '', variables: [] },
  })
  expect(cleared.status()).toBe(200)
})
