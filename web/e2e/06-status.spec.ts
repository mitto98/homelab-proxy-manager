import { createServer, type Server } from 'node:net'
import { expect, test, type Locator, type Page } from '@playwright/test'

// Host status in the UI. Runs after 01 (admin) and 02 to 05 in the shared database.
// The Panel runs against the stand-in Traefik API of fake-traefik.mjs; the upstream
// probe is the Panel's real one, so "upstream down" is a real refused connection.
const traefik = process.env.HPM_E2E_TRAEFIK!
const username = 'admin'
const password = 'correct horse battery'
const POLL_MS = 10_000 // POLL_MS in src/status/queries.ts

// The page runs on Playwright's clock (installed in the test), so instead of waiting
// out the UI's 10 s poll in real time, each attempt moves the clock one poll ahead
// and checks again. The Panel's own upstream probe is real time (2 s after a save,
// 30 s at worst), hence retrying for a while rather than checking once.
async function eventually(page: Page, check: (quick: { timeout: number }) => Promise<void>) {
  await expect(async () => {
    await page.clock.fastForward(POLL_MS)
    await check({ timeout: 1_000 })
  }).toPass({ timeout: 35_000 })
}

const hasText = (page: Page, locator: Locator, text: string) =>
  eventually(page, (quick) => expect(locator).toHaveText(text, quick))

function listen(): Promise<{ server: Server; port: number }> {
  return new Promise((resolve) => {
    const server = createServer((s) => s.destroy()).listen(0, '127.0.0.1', () => {
      resolve({ server, port: (server.address() as { port: number }).port })
    })
  })
}

async function closedPort() {
  const { server, port } = await listen()
  await new Promise((r) => server.close(r))
  return port
}

async function control(method: string, path: string, body?: unknown) {
  const res = await fetch(`${traefik}/__e2e${path}`, {
    method,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  expect(res.ok).toBe(true)
}

async function addHost(page: Page, domain: string, port: number) {
  const sheet = page.getByRole('dialog', { name: /Proxy Host/ })
  await page.getByRole('button', { name: 'Add Proxy Host' }).click()
  const input = sheet.getByLabel('Domain names')
  await input.fill(domain)
  await input.press('Enter')
  await sheet.getByLabel('Upstream host').fill('127.0.0.1')
  await sheet.getByLabel('Port').fill(String(port))
  await sheet.getByRole('button', { name: 'Save' }).click()
  await expect(sheet).toBeHidden()
}

test.afterEach(() => control('DELETE', ''))

test('host status: warning, failed, and the system banner', async ({ page }) => {
  test.setTimeout(90_000) // a probe can still take its real 30 s
  await page.clock.install() // before the page loads, so its timers are Playwright's
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  const sheet = page.getByRole('dialog', { name: /Proxy Host/ })
  const row = (domain: string) => page.getByRole('row').filter({ hasText: domain })
  const badge = (domain: string) => row(domain).getByTestId('status-badge')

  const up = await listen() // accepts connections: the upstream answers
  await addHost(page, 'up.status.example.com', up.port)
  await addHost(page, 'down.status.example.com', await closedPort())

  // A reachable upstream whose router Traefik loaded is active.
  await hasText(page, badge('up.status.example.com'), 'active')

  // A refused upstream is a warning, with an icon whose tooltip says why.
  await hasText(page, badge('down.status.example.com'), 'warning')
  await expect(row('down.status.example.com').getByTestId('status-icon')).toHaveAttribute(
    'title',
    /upstream not reachable: .*refused/,
  )
  await row('down.status.example.com').getByRole('button', { name: 'Edit' }).click()
  await expect(sheet.getByTestId('status-box')).toContainText('upstream not reachable')
  await sheet.getByRole('button', { name: 'Cancel' }).click()
  await expect(sheet).toBeHidden()

  // Traefik disables a router: failed, with Traefik's own strings, no invented text.
  const id = (await row('up.status.example.com').getAttribute('data-testid'))!.replace(
    'host-row-',
    '',
  )
  const errors = ['middleware "nope@file" does not exist', 'second error from Traefik']
  await control('PUT', '/failed', { [`host-${id}-ep-1-http`]: errors })
  await hasText(page, badge('up.status.example.com'), 'failed') // found by the next poll
  await expect(row('up.status.example.com').getByTestId('status-icon')).toBeVisible()
  await row('up.status.example.com').getByRole('button', { name: 'Edit' }).click()
  const box = sheet.getByTestId('status-box')
  await expect(box).toHaveAttribute('data-tone', 'failed')
  await expect(box.getByTestId('status-message')).toHaveText(errors.join('\n'))
  await sheet.getByRole('button', { name: 'Cancel' }).click()

  // No banner while Traefik answers.
  await expect(page.getByTestId('system-banner').locator('li')).toHaveCount(0)

  // Traefik's API stops answering: banner, and no host claims to be active or failed.
  await control('PUT', '/down')
  await eventually(page, (quick) =>
    expect(page.getByTestId('system-banner')).toContainText('not reachable', quick),
  )
  await hasText(page, badge('up.status.example.com'), 'unknown')
  await control('DELETE', '')
  await eventually(page, (quick) =>
    expect(page.getByTestId('system-banner').locator('li')).toHaveCount(0, quick),
  )

  // Clean up.
  up.server.close()
  for (const domain of ['up.status.example.com', 'down.status.example.com']) {
    await row(domain).getByRole('button', { name: 'Edit' }).click()
    await sheet.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('button', { name: 'Delete host' }).click()
    await expect(row(domain)).toBeHidden()
  }
})
