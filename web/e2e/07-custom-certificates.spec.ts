import { execFileSync } from 'node:child_process'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { expect, test, type Locator, type Page } from '@playwright/test'

// Runs after 01-smoke (admin), 02-hosts, 03-certificates, 04-https-hosts and
// 05-users in the shared database. It uploads a custom certificate, uses it
// from a Proxy Host and cleans up after itself.
const username = 'admin'
const password = 'correct horse battery'

/** A self-signed EC certificate and its key, made with the openssl CLI. */
function makeCert(san: string, days: number) {
  const dir = mkdtempSync(join(tmpdir(), 'hpm-cert-'))
  try {
    execFileSync(
      'openssl',
      [
        'req',
        '-x509',
        '-newkey',
        'ec',
        '-pkeyopt',
        'ec_paramgen_curve:prime256v1',
        '-nodes',
        '-keyout',
        join(dir, 'key.pem'),
        '-out',
        join(dir, 'cert.pem'),
        '-days',
        String(days),
        '-subj',
        '/CN=e2e',
        '-addext',
        `subjectAltName=${san}`,
      ],
      { stdio: 'ignore' },
    )
    return {
      cert: readFileSync(join(dir, 'cert.pem'), 'utf8'),
      key: readFileSync(join(dir, 'key.pem'), 'utf8'),
    }
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
}

/**
 * Clicks Save in the certificate sheet and waits for the server's answer. The
 * form clears its previous server errors only once validation is done, so text
 * from an earlier refusal can satisfy an assertion before this submit has
 * finished; acting again then meets a disabled, re-rendering Save button.
 */
async function saveCertificate(page: Page, sheet: Locator, status: number) {
  const answered = page.waitForResponse(
    (r) =>
      r.url().includes('/api/custom-certificates') &&
      ['POST', 'PUT'].includes(r.request().method()),
  )
  await sheet.getByRole('button', { name: 'Save' }).click()
  expect((await answered).status()).toBe(status)
}

test('upload a custom certificate and serve a Proxy Host with it', async ({ page }) => {
  const wild = makeCert('DNS:*.e2e.example.com,DNS:exact.e2e.example.org', 10)
  const other = makeCert('DNS:*.e2e.example.com', 90)
  const narrow = makeCert('DNS:one.e2e.example.com', 90)

  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const nav = page.getByRole('navigation', { name: 'Main' })
  const certSheet = page.getByRole('dialog', { name: /custom certificate/ })
  const hostSheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const hostRow = (domain: string) => page.getByRole('row').filter({ hasText: domain })

  // The Custom tab starts empty.
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('tab', { name: 'Custom' }).click()
  await expect(page.getByText('No custom certificates yet')).toBeVisible()

  // A key that does not match is refused on the key field; the form keeps its input.
  await page.getByRole('button', { name: 'Add custom certificate' }).click()
  await certSheet.getByLabel('Name').fill('e2e-wild')
  await certSheet.getByLabel('Certificate (PEM)').fill(wild.cert)
  await certSheet.getByLabel('Private key (PEM)').fill(other.key)
  await saveCertificate(page, certSheet, 400)
  await expect(certSheet).toContainText('does not match')
  await expect(certSheet.getByLabel('Name')).toHaveValue('e2e-wild')

  // The right key is stored. The row shows the names and an expiry warning (10 days).
  await certSheet.getByLabel('Private key (PEM)').fill(wild.key)
  await saveCertificate(page, certSheet, 201)
  await expect(certSheet).toBeHidden()
  const certRow = page.getByRole('row').filter({ hasText: 'e2e-wild' })
  await expect(certRow).toContainText('*.e2e.example.com, exact.e2e.example.org')
  await expect(certRow.getByTestId('expiry-badge')).toHaveText(/expires in \d+ days/)

  // The API never gives the key back, and the edit form does not show it.
  const api = await page.request.get('/api/custom-certificates')
  expect(await api.text()).not.toContain('PRIVATE KEY')
  await certRow.getByRole('button', { name: 'Edit e2e-wild' }).click()
  await expect(certSheet.getByLabel('Private key (PEM)')).toHaveValue('')
  await page.keyboard.press('Escape')
  await expect(certSheet).toBeHidden()

  // A host picks it in the SSL section; the summary and options follow.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const certificate = hostSheet.getByLabel('Certificate')
  await expect(certificate.locator('optgroup')).toHaveAttribute('label', 'Custom certificates')
  const domains = hostSheet.getByLabel('Domain names')
  await domains.fill('app.e2e.example.com')
  await domains.press('Enter')
  await hostSheet.getByLabel('Upstream host').fill('192.168.1.40')
  await hostSheet.getByLabel('Port').fill('8080')
  const optionValue = await certificate
    .locator('option', { hasText: 'e2e-wild' })
    .getAttribute('value')
  await certificate.selectOption(optionValue!)
  await expect(hostSheet.getByTestId('summary')).toContainText(
    'The uploaded certificate e2e-wild is served',
  )
  await hostSheet.getByLabel('Force HTTPS').click()

  // A domain the certificate does not cover is refused, on the certificate field.
  await domains.fill('elsewhere.org')
  await domains.press('Enter')
  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toContainText('elsewhere.org" is not covered by certificate "e2e-wild"')
  await expect(hostSheet).toBeVisible()
  await hostSheet.getByRole('button', { name: /Remove elsewhere.org/ }).click()

  // The wildcard covers one label; the exact name on the other zone is covered too.
  await domains.fill('exact.e2e.example.org')
  await domains.press('Enter')
  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toBeHidden()
  await expect(hostRow('app.e2e.example.com').getByTestId('tls-indicator')).toBeVisible()

  // The certificate is in use: deleting it is refused and names the host.
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('tab', { name: 'Custom' }).click()
  await certRow.getByRole('button', { name: 'Edit e2e-wild' }).click()
  await certSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this certificate?' })
    .getByRole('button', { name: 'Delete certificate' })
    .click()
  await expect(certSheet.getByTestId('blocked-by')).toContainText('app.e2e.example.com')
  await expect(certSheet).toBeVisible()

  // Replacing it with one that no longer covers the host is refused, naming the domains.
  await certSheet.getByLabel('Certificate (PEM)').fill(narrow.cert)
  await certSheet.getByLabel('Private key (PEM)').fill(narrow.key)
  await saveCertificate(page, certSheet, 409)
  await expect(certSheet.getByTestId('blocked-by')).toContainText('app.e2e.example.com')
  await expect(certSheet).toContainText('does not cover')

  // Replacing it with a 90-day certificate for the same names keeps the host's reference.
  await certSheet.getByLabel('Certificate (PEM)').fill(other.cert)
  await certSheet.getByLabel('Private key (PEM)').fill(other.key)
  await saveCertificate(page, certSheet, 409)
  // other covers *.e2e.example.com but not exact.e2e.example.org: still refused.
  await expect(certSheet).toContainText('exact.e2e.example.org')
  await certSheet.getByLabel('Certificate (PEM)').fill(wild.cert)
  await certSheet.getByLabel('Private key (PEM)').fill(wild.key)
  await saveCertificate(page, certSheet, 200)
  await expect(certSheet).toBeHidden()

  // Clean up: the host, then the certificate.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await hostRow('app.e2e.example.com').getByRole('button', { name: 'Edit' }).click()
  await hostSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this proxy host?' })
    .getByRole('button', { name: 'Delete host' })
    .click()
  await expect(hostSheet).toBeHidden()
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('tab', { name: 'Custom' }).click()
  await certRow.getByRole('button', { name: 'Edit e2e-wild' }).click()
  await certSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this certificate?' })
    .getByRole('button', { name: 'Delete certificate' })
    .click()
  await expect(certSheet).toBeHidden()
  await expect(page.getByText('No custom certificates yet')).toBeVisible()
})
