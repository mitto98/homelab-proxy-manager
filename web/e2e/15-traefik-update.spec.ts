import { expect, test, type Locator } from '@playwright/test'

// Updating Traefik from the Panel and reverting, against the stand-in release of
// fake-traefik.mjs (3.7.19 installed, 3.8.0 offered). Runs after 01-smoke (admin
// exists) and leaves the installed Traefik active again.

/** The dialog's confirm button: the one that is not Cancel. */
const confirmButton = (dialog: Locator) =>
  dialog.getByRole('button').filter({ hasNotText: 'Cancel' })

test('Traefik is updated from the Panel and reverted', async ({ page }) => {
  test.setTimeout(90_000)
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill('admin')
  await page.getByLabel('Password', { exact: true }).fill('correct horse battery')
  await page.getByRole('button', { name: 'Sign in' }).click()

  await page.getByRole('link', { name: 'Settings' }).click()
  const section = page.getByRole('region', { name: 'Updates' })
  const banner = page.getByTestId('update-banner')
  const update = section.getByRole('button', { name: 'Update Traefik' })
  const revert = section.getByRole('button', { name: 'Revert to 3.7.19' })
  const dialog = page.getByRole('alertdialog')

  await expect(banner.getByRole('button', { name: 'Update Traefik' })).toBeVisible()
  await expect(section).toContainText(/nothing is installed without an admin/i)
  await expect(revert).toHaveCount(0)

  // The dialog says what happens, and Cancel does nothing.
  await update.click()
  await expect(dialog).toContainText('3.7.19')
  await expect(dialog).toContainText('3.8.0')
  await expect(dialog).toContainText(/interrupted/i)
  await expect(dialog.locator('a[href$="/releases/tag/v3.8.0"]')).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toHaveCount(0)

  await update.click()
  await confirmButton(dialog).click()
  await expect(dialog).toHaveCount(0)
  // The stand-in comes up at once, but the Panel wants three good answers in a row.
  await expect(section).toContainText('Restarting Traefik…')
  await expect(update).toHaveCount(0)

  await expect(revert).toBeVisible({ timeout: 30_000 })
  await expect(section.getByRole('status').filter({ hasText: '3.8.0' })).not.toHaveCount(0)
  await expect(section).toContainText('Up to date')
  await expect(update).toHaveCount(0)
  await expect(banner).not.toContainText('Traefik 3.8.0 is available')

  await revert.click()
  await expect(dialog).toContainText('3.8.0')
  await expect(dialog).toContainText('3.7.19')
  await confirmButton(dialog).click()
  await expect(dialog).toHaveCount(0)
  await expect(section).toContainText('Restarting Traefik…')

  // Back on the installed Traefik: the update is offered again.
  await expect(update).toBeVisible({ timeout: 30_000 })
  await expect(section.getByRole('status').filter({ hasText: '3.7.19' })).not.toHaveCount(0)
  await expect(revert).toHaveCount(0)
})
