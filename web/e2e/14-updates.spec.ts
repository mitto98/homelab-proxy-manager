import { expect, test } from '@playwright/test'

// Update notices, against the stand-in GitHub of fake-traefik.mjs: the Panel is
// built as 0.1.0 and Traefik answers 3.7.19. Runs after 01-smoke (admin exists).
test('update notices: shown, dismissed for good, and turned off in Settings', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill('admin')
  await page.getByLabel('Password', { exact: true }).fill('correct horse battery')
  await page.getByRole('button', { name: 'Sign in' }).click()

  const banner = page.getByTestId('update-banner')
  await expect(banner).toContainText('Proxy Manager 0.2.0 is available (installed: 0.1.0)')
  await expect(banner).toContainText('Traefik 3.8.0 is available (installed: 3.7.19)')
  await expect(banner.getByRole('link', { name: 'Traefik release notes' })).toHaveAttribute(
    'href',
    'https://github.com/traefik/traefik/releases/tag/v3.8.0',
  )

  await banner.getByRole('button', { name: 'Dismiss the Traefik update notice' }).click()
  await page.reload()
  await expect(banner).toContainText('Proxy Manager 0.2.0')
  await expect(banner).not.toContainText('Traefik')

  await page.getByRole('link', { name: 'Settings' }).click()
  const section = page.getByRole('region', { name: 'Updates' })
  await expect(section).toContainText('3.8.0 is available')
  await section.getByRole('switch', { name: 'Check for new versions' }).click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(section).toContainText('Update check saved')
  await expect(section).not.toContainText('is available')
  await expect(banner).not.toContainText('is available')

  // Back on: the answer is still known, so the notice returns.
  await section.getByRole('switch', { name: 'Check for new versions' }).click()
  await section.getByRole('button', { name: 'Save' }).click()
  await expect(banner).toContainText('Proxy Manager 0.2.0')
})
