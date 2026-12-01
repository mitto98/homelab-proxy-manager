import { expect, test } from '@playwright/test'

// Runs after 01-smoke (admin) and the other specs in the shared database. Creates a
// Redirection Host, edits it, and deletes it again so later specs see no trace.
const username = 'admin'
const password = 'correct horse battery'

test('manage Redirection Hosts end to end', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  // The page is in the sidebar.
  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Redirection Hosts' })
    .click()
  await expect(page).toHaveURL(/\/redirection-hosts$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Redirection Hosts' })).toBeVisible()
  await expect(page.getByText('No redirection hosts yet')).toBeVisible()

  const sheet = page.getByRole('dialog', { name: /Redirection Host/ })
  const row = (text: string) => page.getByRole('row').filter({ hasText: text })

  // Create: separate sections, a live summary, Save waits for a change.
  await page.getByRole('button', { name: 'Add Redirection Host' }).click()
  await expect(sheet.getByRole('heading', { level: 3 })).toHaveText([
    'Details',
    'SSL',
    'What will happen',
  ])
  await expect(sheet.getByRole('button', { name: 'Save' })).toBeDisabled()
  const domains = sheet.getByLabel('Domain names')
  await domains.fill('Old.Redirect.test')
  await domains.press('Enter')
  await sheet.getByLabel('Redirect to').fill('https://old.redirect.test/home')
  await expect(sheet.getByText('Unsaved changes')).toBeVisible()
  await expect(sheet.getByTestId('summary')).toContainText('permanent (301) redirect')

  // The server refuses a target that points back at the host itself, on the field.
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet.getByText('points back at this host')).toBeVisible()
  await expect(sheet).toBeVisible()

  await sheet.getByLabel('Redirect to').fill('https://new.redirect.test:8443/base/')
  await sheet.getByLabel('Redirect type').selectOption('302')
  await expect(sheet.getByTestId('summary')).toContainText('temporary (302) redirect')
  await sheet.getByLabel('Preserve path').click()
  await expect(sheet.getByTestId('summary')).toContainText('dropped')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row('old.redirect.test')).toContainText('https://new.redirect.test:8443/base/')
  await expect(row('old.redirect.test').getByTestId('status-code')).toHaveText('302')
  await expect(row('old.redirect.test').getByTestId('status-badge')).toBeVisible()

  // Edit: the stored values come back, and the change survives a reload.
  await row('old.redirect.test').getByRole('button', { name: 'Edit' }).click()
  await expect(sheet.getByLabel('Redirect to')).toHaveValue('https://new.redirect.test:8443/base/')
  await expect(sheet.getByLabel('Redirect type')).toHaveValue('302')
  await sheet.getByLabel('Redirect type').selectOption('301')
  await sheet.getByLabel('Enabled').click()
  await expect(sheet.getByTestId('summary')).toContainText('This host is disabled')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await page.reload()
  await expect(row('old.redirect.test')).toContainText('disabled')
  await expect(row('old.redirect.test').getByTestId('status-code')).toHaveText('301')

  // Closing a changed form asks first.
  await row('old.redirect.test').getByRole('button', { name: 'Edit' }).click()
  await sheet.getByLabel('Redirect to').fill('https://elsewhere.redirect.test')
  await page.keyboard.press('Escape')
  await expect(page.getByRole('alertdialog')).toContainText('Discard your changes?')
  await page.getByRole('button', { name: 'Keep editing' }).click()
  await sheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(sheet).toBeHidden()

  // The Proxy Hosts page does not list it.
  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Proxy Hosts' })
    .click()
  await expect(page.getByText('old.redirect.test')).toHaveCount(0)

  // Delete.
  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Redirection Hosts' })
    .click()
  await row('old.redirect.test').getByRole('button', { name: 'Edit' }).click()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('button', { name: 'Delete host' }).click()
  await expect(sheet).toBeHidden()
  await expect(page.getByText('No redirection hosts yet')).toBeVisible()
})
