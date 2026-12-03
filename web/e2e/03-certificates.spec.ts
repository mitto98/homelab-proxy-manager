import { expect, test } from '@playwright/test'

// Runs after 01-smoke.spec.ts (which created the admin) and 02-hosts.spec.ts in
// the shared database. The Panel runs with the "none" Traefik controller, which
// still reports whether a restart would have happened.
const username = 'admin'
const password = 'correct horse battery'

test('manage ACME Resolvers end to end', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  // The sidebar leads to the Certificates page, which opens on the Resolvers tab.
  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Certificates' })
    .click()
  await expect(page).toHaveURL(/\/certificates$/)
  await expect(page.getByRole('heading', { name: 'Certificates' })).toBeVisible()
  await expect(page.getByRole('tab', { name: 'Resolvers' })).toBeVisible()
  await expect(page.getByText('No ACME resolvers yet')).toBeVisible()

  const sheet = page.getByRole('dialog', { name: /ACME Resolver/ })
  const row = (name: string) => page.getByRole('row').filter({ hasText: name })
  const notice = page.getByTestId('notice')

  // Create: the form is sectioned, Save waits for a change, and the server
  // restarts Traefik because a resolver is static config.
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await expect(sheet.getByRole('heading', { level: 3 })).toHaveText([
    'Details',
    'Challenge',
    'Certificate authority',
  ])
  await expect(sheet.getByRole('button', { name: 'Save' })).toBeDisabled()
  await sheet.getByLabel('Name').fill('letsencrypt')
  await sheet.getByLabel('Contact email').fill('not-an-email')
  await expect(sheet.getByText('Unsaved changes')).toBeVisible()
  await sheet.getByRole('button', { name: 'Save' }).click()
  // The server refuses the address and the message is shown on the field.
  await expect(sheet.getByText('is not a valid email address')).toBeVisible()
  await sheet.getByLabel('Contact email').fill('admin@example.com')
  await sheet.getByLabel('Challenge method').selectOption('tls')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row('letsencrypt')).toContainText('admin@example.com')
  await expect(row('letsencrypt')).toContainText('TLS-ALPN-01')
  await expect(notice).toContainText('Traefik restarted to apply TLS settings')

  // The notice can be dismissed.
  await notice.getByRole('button', { name: 'Dismiss notice' }).click()
  await expect(notice).toHaveText('')

  // A name already taken (in any case) is refused on the name field.
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await sheet.getByLabel('Name').fill('LetsEncrypt')
  await sheet.getByLabel('Contact email').fill('admin@example.com')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet.getByText('already exists')).toBeVisible()
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'Discard' }).click()
  await expect(sheet).toBeHidden()

  // Defaults: saved without restarting Traefik, so no notice. The new resolver's
  // form then starts with the default email.
  await page.getByLabel('Default ACME email').fill('me@example.com')
  await page.getByLabel('Default resolver').selectOption({ label: 'letsencrypt' })
  await page.getByRole('button', { name: 'Save defaults' }).click()
  await expect(page.getByText('Defaults saved')).toBeVisible()
  await expect(notice).toHaveText('')
  await expect(row('letsencrypt')).toContainText('default')
  await page.reload()
  await expect(page.getByLabel('Default ACME email')).toHaveValue('me@example.com')
  await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
  await expect(sheet.getByLabel('Contact email')).toHaveValue('me@example.com')
  await page.keyboard.press('Escape')
  await expect(sheet).toBeHidden()

  // Edit: renaming leaves traefik.yml unchanged, so there is no notice; changing
  // the challenge does.
  await row('letsencrypt').getByRole('button', { name: 'Edit letsencrypt' }).click()
  await sheet.getByLabel('Name').fill('production')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row('production')).toBeVisible()
  await expect(notice).toHaveText('')
  await row('production').getByRole('button', { name: 'Edit production' }).click()
  await sheet.getByLabel('Challenge method').selectOption('http')
  await sheet.getByLabel("Use the Let's Encrypt staging environment").click()
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row('production')).toContainText('HTTP-01')
  await expect(row('production')).toContainText('staging')
  await expect(notice).toContainText('Traefik restarted to apply TLS settings')

  // Delete asks first; the default resolver setting is cleared with it.
  await row('production').getByRole('button', { name: 'Edit production' }).click()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Delete this resolver?' })
  await confirm.getByRole('button', { name: 'Keep resolver' }).click()
  await expect(sheet).toBeVisible()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  await confirm.getByRole('button', { name: 'Delete resolver' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByText('No ACME resolvers yet')).toBeVisible()
  await expect(page.getByLabel('Default resolver')).toHaveValue('')
  await expect(page.getByLabel('Default ACME email')).toHaveValue('me@example.com')
})
