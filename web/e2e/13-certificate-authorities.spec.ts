import { expect, test } from '@playwright/test'

// Runs last in the shared database (after 12-*): creates a certificate
// authority, issues a certificate from it, reissues it and cleans up.
const username = 'admin'
const password = 'correct horse battery'

test('create a CA, issue and reissue a certificate, delete both', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const nav = page.getByRole('navigation', { name: 'Main' })
  const dialog = page.getByRole('dialog')
  await nav.getByRole('link', { name: 'Certificates' }).click()
  await page.getByRole('tab', { name: 'Authorities' }).click()
  await expect(page.getByText('No certificate authorities yet')).toBeVisible()

  // Create a root CA.
  await page.getByRole('button', { name: 'Create CA' }).click()
  await dialog.getByLabel('Name', { exact: true }).fill('e2e-ca')
  await dialog.getByLabel('Common name').fill('E2E Root CA')
  const created = page.waitForResponse(
    (r) =>
      r.url().endsWith('/api/certificate-authorities/generate') && r.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Create CA' }).click()
  expect((await created).status()).toBe(201)
  await expect(dialog).toBeHidden()
  const row = page.getByRole('row').filter({ hasText: 'e2e-ca' })
  await expect(row).toContainText('E2E Root CA')

  // The download is the public certificate; the API never returns a key.
  const href = await row.getByRole('link', { name: /Download/ }).getAttribute('href')
  const pem = await page.request.get(href!)
  expect(pem.status()).toBe(200)
  const text = await pem.text()
  expect(text).toContain('BEGIN CERTIFICATE')
  expect(text).not.toContain('PRIVATE KEY')
  expect(await (await page.request.get('/api/certificate-authorities')).text()).not.toContain(
    'PRIVATE KEY',
  )

  // A domain that is not a host name is refused on the field.
  await row.getByRole('button', { name: 'Issue a certificate from e2e-ca' }).click()
  await dialog.getByLabel('Name', { exact: true }).fill('e2e-issued')
  await dialog.getByLabel('Domains or IP addresses').fill('not a host!')
  await dialog.getByRole('button', { name: 'Issue certificate' }).click()
  await expect(dialog).toContainText('is not valid')

  // A valid one is stored as a custom certificate.
  await dialog.getByLabel('Domains or IP addresses').fill('app.e2e.lan, *.apps.e2e.lan')
  const issued = page.waitForResponse(
    (r) => r.url().includes('/issue') && r.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Issue certificate' }).click()
  expect((await issued).status()).toBe(201)
  await expect(dialog).toBeHidden()

  await page.getByRole('tab', { name: 'Custom' }).click()
  const certRow = page.getByRole('row').filter({ hasText: 'e2e-issued' })
  await expect(certRow).toContainText('app.e2e.lan, *.apps.e2e.lan')
  await expect(certRow).toContainText('own CA')

  // Reissue keeps the id and the names.
  await certRow.getByRole('button', { name: 'Reissue e2e-issued' }).click()
  const reissued = page.waitForResponse(
    (r) => r.url().includes('/reissue') && r.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Reissue' }).click()
  expect((await reissued).status()).toBe(200)
  await expect(dialog).toBeHidden()
  await expect(certRow).toContainText('app.e2e.lan')

  // The chain and, after a confirmation, the key download as files that
  // another system (such as Proxmox VE) takes as they are.
  const chainDownload = page.waitForEvent('download')
  await certRow.getByRole('link', { name: 'Download the certificate chain of e2e-issued' }).click()
  const chainFile = await chainDownload
  expect(chainFile.suggestedFilename()).toBe('e2e-issued-fullchain.pem')
  const chainText = await (await chainFile.createReadStream()).toArray()
  expect(
    Buffer.concat(chainText)
      .toString()
      .match(/BEGIN CERTIFICATE/g),
  ).toHaveLength(2)

  await certRow.getByRole('button', { name: 'Download the private key of e2e-issued' }).click()
  const keyDownload = page.waitForEvent('download')
  await page.getByRole('alertdialog').getByRole('button', { name: 'Download key' }).click()
  const keyFile = await keyDownload
  expect(keyFile.suggestedFilename()).toBe('e2e-issued-key.pem')
  const keyText = await (await keyFile.createReadStream()).toArray()
  expect(Buffer.concat(keyText).toString()).toContain('BEGIN PRIVATE KEY')

  // The authority cannot be deleted while it has a certificate.
  await page.getByRole('tab', { name: 'Authorities' }).click()
  await row.getByRole('button', { name: 'Delete e2e-ca' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete authority' }).click()
  await expect(page.getByRole('alert')).toContainText('e2e-issued')

  // Delete the certificate, then the authority.
  await page.getByRole('tab', { name: 'Custom' }).click()
  await certRow.getByRole('button', { name: 'Edit e2e-issued' }).click()
  await page
    .getByRole('dialog', { name: /custom certificate/ })
    .getByRole('button', { name: 'Delete' })
    .click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete certificate' }).click()
  await expect(certRow).toBeHidden()
  await page.getByRole('tab', { name: 'Authorities' }).click()

  // A network is not an address: the server refuses it on the field.
  await row.getByRole('button', { name: 'Issue a certificate from e2e-ca' }).click()
  await dialog.getByLabel('Name', { exact: true }).fill('e2e-ip')
  const addresses = dialog.getByLabel('Domains or IP addresses')
  await addresses.fill('10.0.0.0/24')
  await dialog.getByRole('button', { name: 'Issue certificate' }).click()
  await expect(addresses).toHaveAttribute('aria-invalid', 'true')
  await expect(addresses).toHaveAccessibleDescription(/"10\.0\.0\.0\/24" is not valid/)

  // A name and an IP address in one certificate, kept by a reissue.
  await addresses.fill('nas.e2e.lan, 10.0.0.12')
  const ipIssued = page.waitForResponse(
    (r) => r.url().includes('/issue') && r.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Issue certificate' }).click()
  expect((await ipIssued).status()).toBe(201)
  await expect(dialog).toBeHidden()

  await page.getByRole('tab', { name: 'Custom' }).click()
  const ipRow = page.getByRole('row').filter({ hasText: 'e2e-ip' })
  await expect(ipRow).toContainText('nas.e2e.lan, 10.0.0.12')

  await ipRow.getByRole('button', { name: 'Reissue e2e-ip' }).click()
  const ipReissued = page.waitForResponse(
    (r) => r.url().includes('/reissue') && r.request().method() === 'POST',
  )
  await dialog.getByRole('button', { name: 'Reissue' }).click()
  const ipAnswer = await ipReissued
  expect(ipAnswer.status()).toBe(200)
  expect((await ipAnswer.json()).domains).toEqual(['nas.e2e.lan', '10.0.0.12'])
  await expect(dialog).toBeHidden()
  await expect(ipRow).toContainText('nas.e2e.lan, 10.0.0.12')

  // Renaming it in the edit form keeps the address and the authority.
  await ipRow.getByRole('button', { name: 'Edit e2e-ip' }).click()
  const editForm = page.getByRole('dialog', { name: /custom certificate/ })
  await editForm.getByLabel('Name', { exact: true }).fill('e2e-ip-renamed')
  await editForm.getByRole('button', { name: 'Save' }).click()
  await expect(editForm).toBeHidden()
  await expect(ipRow).toContainText('e2e-ip-renamed')
  await expect(ipRow).toContainText('nas.e2e.lan, 10.0.0.12')
  await expect(ipRow).toContainText('own CA')

  await ipRow.getByRole('button', { name: 'Edit e2e-ip-renamed' }).click()
  await page
    .getByRole('dialog', { name: /custom certificate/ })
    .getByRole('button', { name: 'Delete' })
    .click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete certificate' }).click()
  await expect(ipRow).toBeHidden()

  await page.getByRole('tab', { name: 'Authorities' }).click()
  await row.getByRole('button', { name: 'Delete e2e-ca' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete authority' }).click()
  await expect(row).toBeHidden()
})
