import { expect, test, type Page } from '@playwright/test'

// Runs after 01-smoke.spec.ts, which created the admin in the shared database.
const admin = { username: 'admin', password: 'correct horse battery' }
const viewer = { username: 'viewer-e2e', password: 'viewer password 1' }
const viewerNewPassword = 'viewer password 2'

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

test('manage users, roles and the last-admin rule end to end', async ({ page }) => {
  const sheet = page.getByRole('dialog', { name: /User/ })
  const row = (name: string) => page.getByRole('row').filter({ hasText: name })

  // An admin creates a viewer through the UI.
  await signIn(page, admin)
  await page.getByRole('link', { name: 'Users' }).click()
  await expect(page).toHaveURL(/\/users$/)
  await page.getByRole('button', { name: 'Add User' }).click()
  await expect(sheet.getByRole('button', { name: 'Save' })).toBeDisabled()
  await sheet.getByLabel('Username').fill(viewer.username)
  // A short password is refused by the form as soon as the field is left. Do
  // not click Save here: a submit still validating when the field is refilled
  // would validate the new value and create the user behind the test's back.
  const password = sheet.getByRole('textbox', { name: 'Password', exact: true })
  await password.fill('too short')
  await password.blur()
  await expect(sheet.getByText('At least 12 characters', { exact: true })).toBeVisible()
  await password.fill(viewer.password)
  await expect(sheet.getByText('At least 12 characters', { exact: true })).toBeHidden()
  await expect(sheet.getByText('Unsaved changes')).toBeVisible()
  const created = page.waitForResponse(
    (r) => r.url().endsWith('/api/users') && r.request().method() === 'POST',
  )
  await sheet.getByRole('button', { name: 'Save' }).click()
  expect((await created).status()).toBe(201)
  await expect(sheet).toBeHidden()
  await expect(row(viewer.username)).toContainText('viewer')
  await signOut(page)

  // The viewer does not see Users and the API refuses them.
  await signIn(page, viewer)
  await expect(
    page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Proxy Hosts' }),
  ).toBeVisible()
  await expect(page.getByRole('link', { name: 'Users' })).toHaveCount(0)
  expect((await page.request.get('/api/users')).status()).toBe(403)
  await page.goto('/users')
  await expect(page).toHaveURL(/\/hosts$/)

  // They change their own password; the old one stops working.
  await page.getByRole('button', { name: 'Change password' }).click()
  const dialog = page.getByRole('dialog', { name: 'Change your password' })
  await dialog.getByLabel('Current password').fill('not the password')
  await dialog.getByLabel('New password', { exact: true }).fill(viewerNewPassword)
  await dialog.getByLabel('Confirm new password').fill(viewerNewPassword)
  await dialog.getByRole('button', { name: 'Change password' }).click()
  await expect(dialog.getByText('the current password is not correct')).toBeVisible()
  await dialog.getByLabel('Current password').fill(viewer.password)
  await dialog.getByRole('button', { name: 'Change password' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByTestId('notice')).toContainText('Password changed')
  await signOut(page)
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(viewer.username)
  await page.getByLabel('Password', { exact: true }).fill(viewer.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('alert')).toHaveText('invalid username or password')
  await signIn(page, { username: viewer.username, password: viewerNewPassword })
  await signOut(page)

  // The admin promotes and demotes the viewer.
  await signIn(page, admin)
  await page.getByRole('link', { name: 'Users' }).click()
  await row(viewer.username).getByRole('button', { name: 'Edit' }).click()
  await expect(sheet.getByLabel('Username')).toBeDisabled()
  await sheet.getByLabel('Role').selectOption('admin')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
  await expect(row(viewer.username)).toContainText('admin')
  await row(viewer.username).getByRole('button', { name: 'Edit' }).click()
  await sheet.getByLabel('Role').selectOption('viewer')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()

  // The only admin can be neither demoted nor deleted, not even by themselves.
  await row(admin.username).getByRole('button', { name: 'Edit' }).click()
  await sheet.getByLabel('Role').selectOption('viewer')
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet.getByText('the last admin cannot be demoted')).toBeVisible()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete user' }).click()
  await expect(sheet.getByText('the last admin cannot be deleted')).toBeVisible()
  expect(
    (
      await page.request.delete('/api/users/1', { headers: { 'Content-Type': 'application/json' } })
    ).status(),
  ).toBe(409)
  await sheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(sheet).toBeHidden()

  // Deleting the viewer works and removes the row.
  await row(viewer.username).getByRole('button', { name: 'Edit' }).click()
  await sheet.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete user' }).click()
  await expect(sheet).toBeHidden()
  await expect(row(viewer.username)).toHaveCount(0)
})
