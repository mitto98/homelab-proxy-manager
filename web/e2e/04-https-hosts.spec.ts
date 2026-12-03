import { expect, test } from '@playwright/test'

// Runs after 01-smoke (admin), 02-hosts and 03-certificates in the shared
// database. 03 ends with no resolvers; this spec creates one, uses it from a
// Proxy Host, and cleans up after itself.
const username = 'admin'
const password = 'correct horse battery'

test('serve a Proxy Host over HTTPS with force HTTPS and HSTS', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const hostSheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const resolverSheet = page.getByRole('dialog', { name: /ACME Resolver/ })
  const hostRow = (domain: string) => page.getByRole('row').filter({ hasText: domain })
  const nav = page.getByRole('navigation', { name: 'Main' })

  // With no resolver yet the SSL section says where to create one.
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  await expect(hostSheet.getByRole('heading', { level: 3 })).toHaveText([
    'Details',
    'SSL',
    'Access',
    'What will happen',
  ])
  await expect(hostSheet.getByTestId('no-resolvers')).toContainText(
    'no ACME resolver or custom certificate yet',
  )
  await expect(hostSheet.getByLabel('Force HTTPS')).toBeDisabled()
  await hostSheet.getByRole('link', { name: 'Create one on the Certificates page' }).click()
  await expect(page).toHaveURL(/\/certificates$/)
  await expect(hostSheet).toBeHidden()

  // Create the resolver the host will use (a staging one, so the summary says so).
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await resolverSheet.getByLabel('Name').fill('https-ca')
  await resolverSheet.getByLabel('Contact email').fill('admin@example.com')
  await resolverSheet.getByLabel("Use the Let's Encrypt staging environment").click()
  await resolverSheet.getByRole('button', { name: 'Save' }).click()
  await expect(resolverSheet).toBeHidden()
  await expect(page.getByRole('row').filter({ hasText: 'https-ca' })).toBeVisible()

  // Back on the hosts page: the new resolver is offered, with its challenge.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const certificate = hostSheet.getByLabel('Certificate')
  await expect(certificate).toHaveValue('')
  await expect(certificate.locator('option')).toHaveText(['None', 'https-ca (HTTP-01, staging)'])
  await expect(hostSheet.getByTestId('no-resolvers')).toBeHidden()

  // Without a certificate the HTTPS options cannot be switched on.
  await expect(hostSheet.getByLabel('Force HTTPS')).toBeDisabled()
  await expect(hostSheet.getByLabel('HSTS', { exact: true })).toBeDisabled()
  await expect(hostSheet.getByLabel('Include subdomains')).toBeDisabled()

  const input = hostSheet.getByLabel('Domain names')
  await input.fill('secure.example.com')
  await input.press('Enter')
  await hostSheet.getByLabel('Upstream host').fill('192.168.1.30')
  await hostSheet.getByLabel('Port').fill('8080')

  // Choosing the certificate unlocks the options, and the summary follows each.
  const summary = hostSheet.getByTestId('summary')
  await certificate.selectOption({ label: 'https-ca (HTTP-01, staging)' })
  await expect(summary).toContainText("A certificate is issued by https-ca (Let's Encrypt staging)")
  await expect(summary).toContainText('Requests on HTTP are still forwarded to the upstream')
  await hostSheet.getByLabel('Force HTTPS').click()
  await expect(summary).toContainText('Requests on HTTP are redirected to HTTPS')
  await expect(hostSheet.getByLabel('Include subdomains')).toBeDisabled()
  await hostSheet.getByLabel('HSTS', { exact: true }).click()
  await expect(summary).toContainText('Browsers are told to use HTTPS only for one year')
  await hostSheet.getByLabel('Include subdomains').click()
  await expect(summary).toContainText(
    'Browsers are told to use HTTPS only for one year, including subdomains',
  )

  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toBeHidden()
  await expect(hostRow('secure.example.com').getByTestId('tls-indicator')).toBeVisible()
  // A host without a certificate (from 02) has no indicator.
  await expect(hostRow('app.example.com').getByTestId('tls-indicator')).toHaveCount(0)

  // It was stored: after a reload the form shows the same choices.
  await page.reload()
  await hostRow('secure.example.com').getByRole('button', { name: 'Edit' }).click()
  await expect(certificate).toHaveText(/https-ca/)
  await expect(hostSheet.getByLabel('Force HTTPS')).toBeChecked()
  await expect(hostSheet.getByLabel('HSTS', { exact: true })).toBeChecked()
  await expect(hostSheet.getByLabel('Include subdomains')).toBeChecked()
  await page.keyboard.press('Escape')
  await expect(hostSheet).toBeHidden()

  // The resolver is in use: deleting it is refused and names the host.
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page
    .getByRole('row')
    .filter({ hasText: 'https-ca' })
    .getByRole('button', { name: 'Edit https-ca' })
    .click()
  await resolverSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this resolver?' })
    .getByRole('button', { name: 'Delete resolver' })
    .click()
  await expect(resolverSheet.getByTestId('blocked-by')).toContainText('secure.example.com')
  await expect(resolverSheet).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(resolverSheet).toBeHidden()

  // Setting the certificate to None frees it: the options clear with it.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await hostRow('secure.example.com').getByRole('button', { name: 'Edit' }).click()
  await certificate.selectOption('')
  await expect(hostSheet.getByLabel('Force HTTPS')).not.toBeChecked()
  await expect(hostSheet.getByLabel('Force HTTPS')).toBeDisabled()
  await expect(hostSheet.getByLabel('HSTS', { exact: true })).not.toBeChecked()
  await expect(summary).not.toContainText('certificate')
  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toBeHidden()
  await expect(hostRow('secure.example.com').getByTestId('tls-indicator')).toHaveCount(0)

  // Clean up so the database is as the next spec expects: host, then resolver.
  await hostRow('secure.example.com').getByRole('button', { name: 'Edit' }).click()
  await hostSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this proxy host?' })
    .getByRole('button', { name: 'Delete host' })
    .click()
  await expect(hostSheet).toBeHidden()
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page
    .getByRole('row')
    .filter({ hasText: 'https-ca' })
    .getByRole('button', { name: 'Edit https-ca' })
    .click()
  await resolverSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this resolver?' })
    .getByRole('button', { name: 'Delete resolver' })
    .click()
  await expect(resolverSheet).toBeHidden()
  await expect(page.getByText('No ACME resolvers yet')).toBeVisible()
})
