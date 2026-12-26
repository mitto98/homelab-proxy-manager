import { expect, test } from '@playwright/test'

// Runs after 01-smoke (admin) and the other specs in the shared database. Creates an
// entrypoint with a catch-all, changes what it does with unknown domains, and
// deletes it again.
const username = 'admin'
const password = 'correct horse battery'

test('set what an entrypoint answers for unknown domains', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)
  await page.goto('/settings')

  const sheet = page.getByRole('dialog', { name: /Entrypoint/ })
  const row = page.getByRole('row').filter({ hasText: 'e2e-catch-all' })
  const summary = row.getByTestId('catch-all')
  const answer = sheet.getByLabel('Answer with')
  const host = sheet.getByLabel('Upstream host')
  const port = sheet.getByLabel('Port', { exact: true })
  const save = sheet.getByRole('button', { name: 'Save' })
  const edit = () => page.getByRole('button', { name: 'Edit e2e-catch-all' }).click()

  // Create it with the fallback page.
  await page.getByRole('button', { name: 'Add Entrypoint' }).click()
  await sheet.getByLabel('Name', { exact: true }).fill('e2e-catch-all')
  await sheet.getByLabel('HTTPS port', { exact: true }).fill('19443')
  await sheet.getByLabel('HTTP port', { exact: true }).fill('19080')
  await expect(answer).toHaveValue('none')
  await answer.selectOption({ label: 'Show a fallback page' })
  await expect(sheet.getByTestId('catch-all-https-note')).toBeVisible()
  await expect(host).toBeHidden()
  await save.click()
  await expect(sheet).toBeHidden()
  await expect(summary).toHaveText('Fallback page')

  // Forward instead. The server's refusal of a host name lands on its field.
  await edit()
  await answer.selectOption({ label: 'Forward to a service' })
  await expect(sheet.getByTestId('catch-all-warning')).toBeVisible()
  await sheet.getByLabel('Scheme').selectOption('https')
  await host.fill('not a host')
  await port.fill('8081')
  await sheet.getByLabel('Skip upstream TLS verification').click()
  await save.click()
  await expect(host).toHaveAttribute('aria-invalid', 'true')
  await expect(sheet.getByText('is not a valid host name or IP address')).toBeVisible()
  await host.fill('192.168.1.50')
  await save.click()
  await expect(sheet).toBeHidden()
  await expect(summary).toHaveText('Forward to https://192.168.1.50:8081')

  // It was stored: after a reload the form shows the same values.
  await page.reload()
  await edit()
  await expect(answer).toHaveValue('forward')
  await expect(sheet.getByLabel('Scheme')).toHaveValue('https')
  await expect(host).toHaveValue('192.168.1.50')
  await expect(port).toHaveValue('8081')
  await expect(sheet.getByLabel('Skip upstream TLS verification')).toBeChecked()

  // Pass TLS through instead: host and port stay, the rest of the forward goes.
  const proxy = sheet.getByLabel("Send the visitor's address (PROXY protocol)")
  await answer.selectOption({ label: 'Pass TLS through to a service' })
  await expect(sheet.getByTestId('catch-all-passthrough-note')).toBeVisible()
  await expect(sheet.getByTestId('catch-all-warning')).toBeVisible()
  await expect(sheet.getByTestId('catch-all-https-note')).toBeHidden()
  await expect(sheet.getByLabel('Scheme')).toBeHidden()
  await expect(host).toHaveValue('192.168.1.50')
  await expect(port).toHaveValue('8081')
  await proxy.click()
  await save.click()
  await expect(sheet).toBeHidden()
  await expect(summary).toHaveText('Pass TLS to 192.168.1.50:8081')

  await page.reload()
  await edit()
  await expect(answer).toHaveValue('passthrough')
  await expect(host).toHaveValue('192.168.1.50')
  await expect(port).toHaveValue('8081')
  await expect(proxy).toBeChecked()

  // Back to Traefik's 404: the upstream is cleared on the server too.
  await answer.selectOption({ label: "Traefik's 404" })
  await expect(host).toBeHidden()
  await save.click()
  await expect(sheet).toBeHidden()
  await expect(summary).toHaveText("Traefik's 404")
  const list = (await (await page.request.get('/api/entrypoints')).json()) as { name: string }[]
  expect(list.find((e) => e.name === 'e2e-catch-all')).toMatchObject({
    catchAll: 'none',
    catchAllScheme: 'http',
    catchAllHost: '',
    catchAllPort: 0,
    catchAllSkipTlsVerify: false,
    catchAllProxyProtocol: false,
  })

  // Leave the database as it was.
  await edit()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this entrypoint?' })
    .getByRole('button', { name: 'Delete entrypoint' })
    .click()
  await expect(sheet).toBeHidden()
  await expect(row).toHaveCount(0)
})
