import { expect, test } from '@playwright/test'

// Runs in the shared database after the specs that created the admin. The Panel
// runs with the "none" Traefik controller, which still reports restarts.
const username = 'admin'
const password = 'correct horse battery'
const secret = 'cf-token-e2e-0123456789'

test('configure the DNS challenge provider; values are write-only', async ({ page }) => {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(username)
  await page.getByLabel('Password', { exact: true }).fill(password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)

  await page
    .getByRole('navigation', { name: 'Main' })
    .getByRole('link', { name: 'Settings' })
    .click()
  await expect(page).toHaveURL(/\/settings$/)
  await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()
  await expect(
    page.getByRole('heading', { name: 'DNS challenge provider', level: 3 }),
  ).toBeVisible()
  await expect(page.getByText('No DNS provider is configured')).toBeVisible()
  // The Traefik log and Access log sections have their own Save.
  const save = page
    .getByRole('region', { name: 'DNS challenge provider' })
    .getByRole('button', { name: 'Save' })
  await expect(save).toBeDisabled()

  // The Cloudflare preset lists its variables; the required one is checked before sending.
  await page.getByLabel('Provider', { exact: true }).selectOption('cloudflare')
  await expect(page.getByText('CF_ZONE_API_TOKEN')).toBeVisible()
  await save.click()
  await expect(page.getByText('Enter a value for CF_DNS_API_TOKEN')).toBeVisible()

  await page.getByLabel('CF_DNS_API_TOKEN', { exact: true }).fill(secret)
  await save.click()
  await expect(page.getByText('DNS provider saved')).toBeVisible()
  await expect(page.getByTestId('notice')).toContainText('Traefik restarted')

  // The page shows "set" and no value, before and after a reload.
  for (const reload of [false, true]) {
    if (reload) await page.reload()
    await expect(page.getByLabel('Provider', { exact: true })).toHaveValue('cloudflare')
    await expect(page.getByLabel('CF_DNS_API_TOKEN', { exact: true })).toHaveValue('')
    await expect(page.getByLabel('CF_DNS_API_TOKEN', { exact: true })).toHaveAttribute(
      'placeholder',
      /Leave empty to keep/,
    )
    await expect(page.getByText('set', { exact: true })).toBeVisible()
    expect(await page.content()).not.toContain(secret)
  }
  // And the API never returns it.
  const body = await (await page.request.get('/api/settings/dns')).text()
  expect(body).not.toContain(secret)
  expect(JSON.parse(body)).toEqual({
    provider: 'cloudflare',
    variables: [{ name: 'CF_DNS_API_TOKEN', set: true }],
    credentialsUnreadable: false,
  })

  // "Other" takes any lego provider and manual variables; the server's refusal shows in the form.
  await page.getByLabel('Provider', { exact: true }).selectOption('other')
  await page.getByLabel('Provider name').fill('nonesuch')
  await page.getByRole('button', { name: 'Add variable' }).click()
  await page.getByLabel('Variable name').fill('SOME_KEY')
  await page.getByLabel('Value of SOME_KEY').fill('x')
  await save.click()
  await expect(page.getByRole('alert')).toContainText('not a DNS provider')

  await page.getByLabel('Provider name').fill('namecheap')
  await page.getByLabel('Variable name').fill('NAMECHEAP_API_USER')
  await page.getByLabel('Value of NAMECHEAP_API_USER').fill('someone')
  await save.click()
  await expect(page.getByText('DNS provider saved')).toBeVisible()
  await expect(page.getByLabel('Provider name')).toHaveValue('namecheap')

  // None clears it.
  await page.getByLabel('Provider', { exact: true }).selectOption('none')
  await save.click()
  await expect(page.getByText('No DNS provider is configured')).toBeVisible()
  const cleared = await (await page.request.get('/api/settings/dns')).json()
  expect(cleared).toEqual({ provider: '', variables: [], credentialsUnreadable: false })
})
