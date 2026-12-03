import { expect, test, type Page } from '@playwright/test'

// Runs after 01-smoke.spec.ts, which created the admin in the shared database.
const username = 'admin'
const password = 'correct horse battery'

async function signIn(page: Page, path = '/login') {
  await page.goto(path)
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
}

test('an unknown address shows the 404 page with a way back', async ({ page }) => {
  await signIn(page)
  await expect(page).toHaveURL(/\/hosts$/)
  await page.goto('/no/such/page')
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
  await page.getByRole('link', { name: 'Back to Proxy Hosts' }).click()
  await expect(page).toHaveURL(/\/hosts$/)
})

test('a failed request offers a retry that loads the page', async ({ page }) => {
  await signIn(page)
  await expect(page).toHaveURL(/\/hosts$/)

  // The network drops once, then comes back.
  let failed = false
  await page.route('**/api/access-lists', async (route) => {
    if (!failed) {
      failed = true
      await route.abort('connectionrefused')
    } else {
      await route.continue()
    }
  })
  await page.getByRole('link', { name: 'Access Lists' }).click()
  const error = page.getByTestId('error-state')
  await expect(error).toContainText('Could not load the Access Lists')
  await expect(error).toContainText('Could not reach the server')

  await error.getByRole('button', { name: 'Try again' }).click()
  await expect(error).toBeHidden()
  await expect(page.getByRole('button', { name: 'Add Access List' })).toBeVisible()
})

test('a network error on save shows a toast and keeps the form input', async ({ page }) => {
  await signIn(page)
  await expect(page).toHaveURL(/\/hosts$/)
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const sheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const domains = sheet.getByLabel('Domain names')
  await domains.fill('offline.example.com')
  await domains.press('Enter')
  await sheet.getByLabel('Upstream host').fill('192.168.1.50')
  await sheet.getByLabel('Port').fill('8081')

  await page.route('**/api/hosts', (route) =>
    route.request().method() === 'POST' ? route.abort('connectionrefused') : route.continue(),
  )
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByTestId('toast')).toContainText('Could not reach the server')
  // Nothing was lost: the sheet is open and the fields still hold what was typed.
  await expect(sheet).toBeVisible()
  await expect(sheet.getByLabel('Upstream host')).toHaveValue('192.168.1.50')
  await expect(sheet.getByLabel('Port')).toHaveValue('8081')
  // Nothing was saved, so leave no host behind for the specs that run after this one.
  await sheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(sheet).toBeHidden()
})

test('an expired session returns to login and then back to the page', async ({ page, context }) => {
  await signIn(page)
  await expect(page).toHaveURL(/\/hosts$/)

  // The server forgets the session (it expired or was revoked): drop the cookie.
  await context.clearCookies()
  await page.getByRole('link', { name: 'Users' }).click()

  await expect(page).toHaveURL(/\/login\?redirect=\/users$/)
  await expect(page.getByTestId('toast')).toContainText('Your session expired')

  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/users$/)
  await expect(page.getByRole('heading', { name: 'Users' })).toBeVisible()
})
