import { expect, test } from '@playwright/test'

// Runs after 01-smoke (admin) and the other specs in the shared database. Creates an
// Access List, uses it from a Proxy Host, checks that it cannot be deleted
// while in use, and cleans up after itself.
const username = 'admin'
const password = 'correct horse battery'

test('create an Access List, attach it to a Proxy Host and delete it again', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const listSheet = page.getByRole('dialog', { name: /Access List/ })
  const hostSheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const row = (text: string) => page.getByRole('row').filter({ hasText: text })
  const nav = page.getByRole('navigation', { name: 'Main' })

  // With no list yet the host form's Access section says where to create one.
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  await expect(hostSheet.getByTestId('no-lists')).toContainText('no Access List yet')
  await hostSheet.getByRole('link', { name: 'Create one on the Access Lists page' }).click()
  await expect(page).toHaveURL(/\/access-lists$/)
  await expect(hostSheet).toBeHidden()

  // Add a list: the sections are separate, and an empty draft says so.
  await page.getByRole('button', { name: 'Add Access List' }).click()
  await expect(listSheet.getByRole('heading', { level: 3 })).toHaveText([
    'Details',
    'Allowed networks',
    'Users',
  ])
  await expect(listSheet.getByTestId('no-restriction')).toBeVisible()
  await expect(listSheet.getByRole('button', { name: 'Save' })).toBeDisabled()
  await listSheet.getByLabel('Name', { exact: true }).fill('e2e-family')
  const networks = listSheet.getByRole('textbox', { name: 'Networks' })
  await networks.fill('192.168.0.0/16')
  await networks.press('Enter')
  await listSheet.getByRole('button', { name: 'Add user' }).click()
  await listSheet.getByLabel('Username of user 1').fill('alice')
  const pw = listSheet.getByLabel('Password of user 1')
  await pw.fill('too short')
  await pw.blur()
  await expect(listSheet.getByText('The password must be at least 12 characters')).toBeVisible()
  await pw.fill('correct horse battery')
  await expect(listSheet.getByTestId('no-restriction')).toBeHidden()
  const created = page.waitForResponse(
    (r) => r.url().endsWith('/api/access-lists') && r.request().method() === 'POST',
  )
  await listSheet.getByRole('button', { name: 'Save' }).click()
  expect((await created).status()).toBe(201)
  await expect(listSheet).toBeHidden()
  await expect(row('e2e-family')).toContainText('1 user')
  await expect(row('e2e-family')).toContainText('1 network')
  await expect(row('e2e-family')).toContainText('0 hosts')

  // Neither the password nor its hash comes back from the API.
  const body = await (await page.request.get('/api/access-lists')).text()
  expect(body).toContain('alice')
  expect(body).not.toContain('correct horse battery')
  expect(body).not.toContain('$2')

  // An empty list is allowed and flagged: it restricts nothing.
  await page.getByRole('button', { name: 'Add Access List' }).click()
  await listSheet.getByLabel('Name', { exact: true }).fill('e2e-open')
  await listSheet.getByRole('button', { name: 'Save' }).click()
  await expect(listSheet).toBeHidden()
  await expect(row('e2e-open')).toContainText('no restriction active')

  // Use the family list from a new host; the summary follows the choice.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const select = hostSheet.getByLabel('Access List')
  await expect(select.locator('option')).toHaveText([
    'None (open to everyone)',
    'e2e-family',
    'e2e-open',
  ])
  await hostSheet.getByLabel('Domain names').fill('private.example.com')
  await hostSheet.getByLabel('Domain names').press('Enter')
  await hostSheet.getByLabel('Upstream host').fill('192.168.1.40')
  await select.selectOption({ label: 'e2e-open' })
  await expect(hostSheet.getByTestId('empty-list-warning')).toContainText('No restriction active')
  await select.selectOption({ label: 'e2e-family' })
  await expect(hostSheet.getByTestId('empty-list-warning')).toBeHidden()
  await expect(hostSheet.getByTestId('summary')).toContainText(
    'Requests must come from 192.168.0.0/16 and sign in',
  )
  await hostSheet.getByRole('button', { name: 'Save' }).click()
  await expect(hostSheet).toBeHidden()

  // It was stored: after a reload the form shows the same choice.
  await page.reload()
  await row('private.example.com').getByRole('button', { name: 'Edit' }).click()
  await expect(select).toHaveValue(/\d+/)
  await expect(select.locator('option:checked')).toHaveText('e2e-family')
  await page.keyboard.press('Escape')
  await expect(hostSheet).toBeHidden()

  // The list is in use: it shows the count, and deleting it names the host.
  await nav.getByRole('link', { name: 'Access Lists' }).click()
  await expect(row('e2e-family')).toContainText('1 host')
  await page.getByRole('button', { name: 'Edit e2e-family' }).click()
  await listSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this Access List?' })
    .getByRole('button', { name: 'Delete list' })
    .click()
  await expect(listSheet.getByTestId('blocked-by')).toContainText('private.example.com')
  await expect(listSheet).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(listSheet).toBeHidden()

  // Clean up so the database is as the next spec expects: host, then lists.
  await nav.getByRole('link', { name: 'Proxy Hosts' }).click()
  await row('private.example.com').getByRole('button', { name: 'Edit' }).click()
  await hostSheet.getByRole('button', { name: 'Delete' }).click()
  await page
    .getByRole('alertdialog', { name: 'Delete this proxy host?' })
    .getByRole('button', { name: 'Delete host' })
    .click()
  await expect(hostSheet).toBeHidden()
  await nav.getByRole('link', { name: 'Access Lists' }).click()
  for (const name of ['e2e-family', 'e2e-open']) {
    await page.getByRole('button', { name: `Edit ${name}` }).click()
    await listSheet.getByRole('button', { name: 'Delete' }).click()
    await page
      .getByRole('alertdialog', { name: 'Delete this Access List?' })
      .getByRole('button', { name: 'Delete list' })
      .click()
    await expect(listSheet).toBeHidden()
    await expect(row(name)).toHaveCount(0)
  }
})
