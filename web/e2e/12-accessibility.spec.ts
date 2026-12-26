import AxeBuilder from '@axe-core/playwright'
import { expect, test, type Page } from '@playwright/test'

// Slice 6.5. Runs after 01-smoke (admin exists) in the shared database. It seeds
// one host, Access List and resolver through the API, then runs axe (WCAG 2.0/2.1
// A and AA rules) on every page in both themes and with each slide-over open,
// and drives the table and slide-over with the keyboard alone. It cleans up.
const admin = { username: 'admin', password: 'correct horse battery' }
const WCAG = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']

async function signIn(page: Page) {
  await page.goto('/login')
  await page.getByLabel('Username', { exact: true }).fill(admin.username)
  await page.getByLabel('Password', { exact: true }).fill(admin.password)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/hosts$/)
}

/** Fails with a readable list of rule, impact and the first nodes of each violation. */
async function expectNoViolations(page: Page, where: string) {
  // Slide-overs and dialogs fade in; contrast measured mid-fade is a false alarm.
  // (Looping animations such as spinners never finish, so they are not waited for.)
  await page.evaluate(() =>
    Promise.allSettled(
      document
        .getAnimations()
        .filter((a) => a.effect?.getComputedTiming().iterations !== Infinity)
        .map((a) => a.finished),
    ),
  )
  const { violations } = await new AxeBuilder({ page }).withTags(WCAG).analyze()
  const summary = violations.map(
    (v) =>
      `${v.id} (${v.impact}): ${v.help}\n` +
      v.nodes
        .slice(0, 3)
        .map((n) => `    ${n.target.join(' ')}\n      ${n.failureSummary?.replace(/\n/g, ' ')}`)
        .join('\n'),
  )
  expect(summary, `axe violations on ${where}`).toEqual([])
}

async function setTheme(page: Page, theme: 'light' | 'dark') {
  // The preference is the same localStorage key the inline script in index.html reads.
  await page.evaluate((t) => localStorage.setItem('hpm.theme', t), theme)
  await page.reload()
  await expect(page.locator('html')).toHaveClass(theme === 'dark' ? /dark/ : /^(?!.*dark).*$/)
}

const nav = (page: Page) => page.getByRole('navigation', { name: 'Main' })
const dialog = (page: Page) => page.getByRole('dialog')

/** Each opens a screen in the signed-in Panel; axe then runs on what is showing. */
const scenarios: { name: string; open: (page: Page) => Promise<void> }[] = [
  {
    name: 'Update Traefik confirmation',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Settings' }).click()
      await page
        .getByRole('region', { name: 'Updates' })
        .getByRole('button', { name: 'Update Traefik' })
        .click()
      await expect(page.getByRole('alertdialog')).toBeVisible()
    },
  },
  {
    name: 'Proxy Hosts',
    open: async (page) => {
      await expect(page.getByRole('row').filter({ hasText: 'a11y.example.com' })).toBeVisible()
    },
  },
  {
    name: 'Proxy Host slide-over (edit)',
    open: async (page) => {
      await page.getByRole('button', { name: 'Edit a11y.example.com' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Proxy Host form with validation errors',
    open: async (page) => {
      await page.getByRole('button', { name: 'Add Proxy Host' }).click()
      // Save stays disabled until the form is valid, so provoke the errors by input.
      const domains = dialog(page).getByLabel('Domain names')
      await domains.fill('not a domain')
      await domains.press('Enter')
      await dialog(page).getByLabel('Port').fill('99999')
      await dialog(page).getByLabel('Upstream host').fill('x')
      await dialog(page).getByLabel('Upstream host').clear()
      await expect(dialog(page).locator('[aria-invalid="true"]').first()).toBeVisible()
    },
  },
  {
    name: 'Redirection Hosts',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Redirection Hosts' }).click()
      await expect(page.getByRole('row').filter({ hasText: 'a11y-old.example.com' })).toBeVisible()
    },
  },
  {
    name: 'Redirection Host slide-over',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Redirection Hosts' }).click()
      await page.getByRole('button', { name: 'Edit a11y-old.example.com' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Access Lists',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Access Lists' }).click()
      await expect(page.getByRole('row').filter({ hasText: 'a11y-list' })).toBeVisible()
    },
  },
  {
    name: 'Access List slide-over',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Access Lists' }).click()
      await page.getByRole('button', { name: 'Add Access List' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Certificates, Resolvers tab',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Certificates' }).click()
      await expect(page.getByRole('row').filter({ hasText: 'a11y-ca' })).toBeVisible()
    },
  },
  {
    name: 'Resolver slide-over',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Certificates' }).click()
      await page.getByRole('button', { name: 'Add ACME Resolver' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Certificates, Custom tab',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Certificates' }).click()
      await page.getByRole('tab', { name: 'Custom' }).click()
      await expect(page.getByRole('button', { name: 'Add custom certificate' })).toBeVisible()
    },
  },
  {
    name: 'Custom certificate slide-over',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Certificates' }).click()
      await page.getByRole('tab', { name: 'Custom' }).click()
      await page.getByRole('button', { name: 'Add custom certificate' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Certificates, Issued tab',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Certificates' }).click()
      await page.getByRole('tab', { name: 'Issued' }).click()
      await expect(page.getByRole('tab', { name: 'Issued', selected: true })).toBeVisible()
    },
  },
  {
    name: 'Users',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Users' }).click()
      await expect(page.getByRole('row').filter({ hasText: admin.username })).toBeVisible()
    },
  },
  {
    name: 'User slide-over',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Users' }).click()
      await page.getByRole('button', { name: 'Add User' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: 'Logs',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Logs' }).click()
      await expect(page.getByRole('log', { name: 'Traefik log' })).toBeVisible()
    },
  },
  {
    name: 'Settings',
    open: async (page) => {
      await nav(page).getByRole('link', { name: 'Settings' }).click()
      await expect(page.getByRole('heading', { name: 'Settings', level: 1 })).toBeVisible()
    },
  },
  {
    name: 'Change password dialog',
    open: async (page) => {
      await page.getByRole('button', { name: 'Change password' }).click()
      await expect(dialog(page)).toBeVisible()
    },
  },
  {
    name: '404 page',
    open: async (page) => {
      await page.goto('/no/such/page')
      await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()
    },
  },
]

test.describe('accessibility', () => {
  const ids: { host?: number; redirect?: number; list?: number; resolver?: number } = {}

  test('seed', async ({ page }) => {
    await signIn(page)
    const seed = async (path: string, data: unknown) => {
      const r = await page.request.post(path, { data })
      expect(r.status(), path).toBe(201)
      return ((await r.json()) as { id: number }).id
    }
    ids.redirect = await seed('/api/redirection-hosts', {
      domains: ['a11y-old.example.com'],
      entrypointIds: [1],
      redirectTarget: 'https://a11y-new.example.com',
    })
    ids.resolver = await seed('/api/acme-resolvers', {
      name: 'a11y-ca',
      email: 'admin@example.com',
      challenge: 'http',
      useStaging: true,
    })
    ids.list = await seed('/api/access-lists', {
      name: 'a11y-list',
      users: [{ username: 'alice', password: 'correct horse battery' }],
      rules: ['192.168.0.0/16'],
    })
    ids.host = await seed('/api/hosts', {
      domains: ['a11y.example.com'],
      entrypointIds: [1],
      upstreamScheme: 'http',
      upstreamHost: 'a11y-app',
      upstreamPort: 8080,
      upstreamSkipTlsVerify: false,
      enabled: true,
      forceHttps: false,
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
    })
  })

  for (const theme of ['light', 'dark'] as const) {
    test(`axe: signed-out pages, ${theme} theme`, async ({ page }) => {
      await page.goto('/login')
      await setTheme(page, theme)
      await expect(page.getByRole('button', { name: 'Sign in' })).toBeVisible()
      await expectNoViolations(page, `/login (${theme})`)
      await page.goto('/no/such/page')
      // Signed out the router sends unknown pages to the login form; the 404 page
      // itself is covered below.
      await expectNoViolations(page, `signed-out redirect (${theme})`)
    })

    // One test per page or slide-over, so a failure names the screen.
    for (const scenario of scenarios) {
      test(`axe: ${scenario.name}, ${theme} theme`, async ({ page }) => {
        await signIn(page)
        await setTheme(page, theme)
        await scenario.open(page)
        await expectNoViolations(page, `${scenario.name} (${theme})`)
      })
    }

    test(`axe: delete confirmation, ${theme} theme`, async ({ page }) => {
      await signIn(page)
      await setTheme(page, theme)
      await page.getByRole('button', { name: 'Edit a11y.example.com' }).click()
      await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
      await expect(page.getByRole('alertdialog')).toBeVisible()
      await expectNoViolations(page, `delete confirmation (${theme})`)
      await page.keyboard.press('Escape')
    })
  }

  test('keyboard: the theme toggle works from the keyboard', async ({ page }) => {
    await signIn(page)
    await page.evaluate(() => localStorage.removeItem('hpm.theme'))
    await page.reload()
    const dark = page.getByRole('button', { name: 'Dark theme' })
    await dark.focus()
    await page.keyboard.press('Enter')
    await expect(page.locator('html')).toHaveClass(/dark/)
    await expect(dark).toHaveAttribute('aria-pressed', 'true')
    const light = page.getByRole('button', { name: 'Light theme' })
    await light.focus()
    await page.keyboard.press('Space')
    await expect(page.locator('html')).not.toHaveClass(/dark/)
    await expect(light).toHaveAttribute('aria-pressed', 'true')
    await page.evaluate(() => localStorage.removeItem('hpm.theme'))
  })

  test('keyboard: the hosts table and slide-over', async ({ page }) => {
    await signIn(page)
    await expect(page.getByRole('row').filter({ hasText: 'a11y.example.com' })).toBeVisible()

    // Tab from the search box reaches the row's Edit button, which has a visible focus ring.
    const edit = page.getByRole('button', { name: 'Edit a11y.example.com' })
    await page.getByLabel('Search domains').focus()
    for (let i = 0; i < 20; i++) {
      if (await edit.evaluate((el) => el === document.activeElement)) break
      await page.keyboard.press('Tab')
    }
    await expect(edit).toBeFocused()
    // A focus indicator: an outline or a box-shadow ring that is not "none".
    const indicator = await edit.evaluate((el) => {
      const s = getComputedStyle(el)
      return {
        outline: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) > 0,
        ring: s.boxShadow !== 'none',
      }
    })
    expect(indicator.outline || indicator.ring).toBe(true)
    // The icon's name shows as a tooltip.
    await expect(page.getByRole('tooltip')).toHaveCount(1)
    await expect(page.getByRole('tooltip')).toHaveText('Edit')

    // Enter opens the slide-over and focus moves into it.
    await page.keyboard.press('Enter')
    const sheet = page.getByRole('dialog', { name: /Proxy Host/ })
    await expect(sheet).toBeVisible()
    await expect.poll(() => sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true)

    // Tab stays inside the slide-over (focus trap).
    for (let i = 0; i < 40; i++) {
      await page.keyboard.press('Tab')
      expect(await sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true)
    }
    // Shift+Tab as well.
    for (let i = 0; i < 5; i++) {
      await page.keyboard.press('Shift+Tab')
      expect(await sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true)
    }

    // Escape closes it and focus returns to the control that opened it.
    await page.keyboard.press('Escape')
    await expect(sheet).toBeHidden()
    await expect(edit).toBeFocused()
  })

  test('mouse: closing a slide-over leaves no tooltip over the table', async ({ page }) => {
    await signIn(page)
    const edit = page.getByRole('button', { name: 'Edit a11y.example.com' })
    await edit.click()
    await dialog(page).getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog(page)).toBeHidden()
    await expect(edit).toBeFocused()
    await expect(page.getByRole('tooltip')).toHaveCount(0)
  })

  test('keyboard: add form opens from the button and returns focus', async ({ page }) => {
    await signIn(page)
    const add = page.getByRole('button', { name: 'Add Proxy Host' })
    await add.focus()
    await page.keyboard.press('Enter')
    const sheet = page.getByRole('dialog', { name: /Proxy Host/ })
    await expect(sheet).toBeVisible()
    await expect.poll(() => sheet.evaluate((el) => el.contains(document.activeElement))).toBe(true)
    await page.keyboard.press('Escape')
    await expect(sheet).toBeHidden()
    await expect(add).toBeFocused()
  })

  test('layout: no horizontal page scroll from phone width up', async ({ page }) => {
    await signIn(page)
    const nav = page.getByRole('navigation', { name: 'Main' })
    const pageOverflow = () =>
      page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
    const pages = [
      '/hosts',
      '/redirection-hosts',
      '/access-lists',
      '/certificates',
      '/users',
      '/logs',
      '/settings',
    ]
    for (const width of [360, 768, 1024, 1280]) {
      await page.setViewportSize({ width, height: 800 })
      for (const path of pages) {
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
        expect(await pageOverflow(), `${path} at ${width}px`).toBeLessThanOrEqual(0)
        if (path === '/certificates') {
          for (const tab of await page.getByRole('tab').all()) {
            await tab.click()
            await expect(page.getByRole('tabpanel').getByRole('table').first()).toBeVisible()
            const what = `${path}, ${await tab.textContent()} tab at ${width}px`
            expect(await pageOverflow(), what).toBeLessThanOrEqual(0)
          }
        }
        // On a phone the table itself may scroll, inside its container.
        if (path === '/hosts' && width >= 768) {
          await expect(page.getByRole('row').filter({ hasText: 'a11y.example.com' })).toBeVisible()
          const inner = await page
            .locator('[data-slot=table-container]')
            .evaluate((el) => el.scrollWidth - el.clientWidth)
          expect(inner, `hosts table at ${width}px`).toBeLessThanOrEqual(0)
        }
      }
    }
    // At tablet width the whole navigation is still reachable.
    await page.setViewportSize({ width: 768, height: 800 })
    await page.goto('/hosts')
    for (const name of [
      'Proxy Hosts',
      'Redirection Hosts',
      'Certificates',
      'Access Lists',
      'Logs',
      'Users',
      'Settings',
    ]) {
      await expect(nav.getByRole('link', { name })).toBeVisible()
    }
    // The sidebar is an icon rail there: narrow, with the text kept as accessible names.
    const rail = await page.locator('aside').boundingBox()
    expect(rail?.width).toBeLessThan(100)
    await expect(page.getByRole('button', { name: 'Sign out' })).toBeVisible()
    await page.setViewportSize({ width: 1280, height: 800 })
    expect((await page.locator('aside').boundingBox())?.width).toBeGreaterThan(200)
    await page.setViewportSize({ width: 768, height: 800 })
    // Axe at tablet width, too (reflow and target rules).
    await expect(page.getByRole('row').filter({ hasText: 'a11y.example.com' })).toBeVisible()
    await expectNoViolations(page, 'Proxy Hosts at 768px')
  })

  test('layout: the sidebar stays within the viewport on a tall page', async ({ page }) => {
    await signIn(page)
    await page.setViewportSize({ width: 1280, height: 500 })
    await page.goto('/settings')
    await expect(
      page.getByRole('heading', { name: 'DNS challenge provider', level: 3 }),
    ).toBeVisible()
    const aside = page.locator('aside')
    const signOut = page.getByRole('button', { name: 'Sign out' })
    for (const top of [0, 100_000]) {
      await page.evaluate((y) => window.scrollTo(0, y), top)
      const box = await aside.boundingBox()
      expect(box?.y).toBeCloseTo(0, 0)
      expect(box?.height).toBeLessThanOrEqual(500)
      await expect(signOut).toBeInViewport({ ratio: 1 })
    }
    // The page itself did scroll, so the checks above are not vacuous.
    expect(await page.evaluate(() => window.scrollY)).toBeGreaterThan(0)
    // The links that do not fit scroll inside the nav.
    const last = page.getByRole('navigation', { name: 'Main' }).getByRole('link').last()
    await last.scrollIntoViewIfNeeded()
    await expect(last).toBeInViewport({ ratio: 1 })
    await expect(signOut).toBeInViewport({ ratio: 1 })
  })

  test('layout: the log fills the page and scrolls inside', async ({ page }) => {
    const line = `level=info msg="${'x'.repeat(300)}"`
    await page.route('**/api/logs/traefik*', (route) =>
      route.fulfill({ json: { lines: Array(200).fill(line), next: 1 } }),
    )
    await signIn(page)
    const log = page.getByRole('log', { name: 'Traefik log' })
    for (const [width, height, padding] of [
      [1600, 900, 32],
      [360, 700, 16],
    ] as const) {
      await page.setViewportSize({ width, height })
      await page.goto('/logs')
      await expect(log).toContainText('level=info')
      const box = (await log.boundingBox())!
      expect(box.x + box.width).toBeCloseTo(width - padding, 0)
      expect(box.y + box.height).toBeCloseTo(height - padding, 0)
      const overflow = await page.evaluate(() => {
        const el = document.documentElement
        return [el.scrollWidth - el.clientWidth, el.scrollHeight - el.clientHeight]
      })
      expect(overflow).toEqual([0, 0])
      // It follows the last line.
      await expect
        .poll(() => log.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight))
        .toBeLessThan(2)
    }
    // On a very short window the log keeps a usable height and the page scrolls.
    await page.setViewportSize({ width: 1280, height: 250 })
    expect((await log.boundingBox())!.height).toBeGreaterThanOrEqual(160)
  })

  test('layout: slide-overs and the icon rail never scroll sideways', async ({ page }) => {
    await signIn(page)
    const long = 'x'.repeat(60)
    const created = await page.request.post('/api/entrypoints', {
      data: { name: long, bindIp: '', httpPort: null, httpsPort: 18443, publicHttpsPort: 443 },
    })
    expect(created.status()).toBe(201)
    const { id } = (await created.json()) as { id: number }

    // The elements of the dialog or the nav that scroll sideways.
    const sideways = (selector: string) =>
      page
        .locator(selector)
        .evaluate((root) =>
          [root, ...root.querySelectorAll('*')]
            .filter(
              (el) =>
                /auto|scroll/.test(getComputedStyle(el).overflowX) &&
                el.scrollWidth > el.clientWidth,
            )
            .map(
              (el) =>
                `${el.tagName}.${el.getAttribute('class')} ${el.scrollWidth}>${el.clientWidth}`,
            ),
        )

    await page.setViewportSize({ width: 360, height: 800 })
    for (const [path, button, field] of [
      ['/hosts', 'Add Proxy Host', 'Domain names'],
      ['/redirection-hosts', 'Add Redirection Host', 'Domain names'],
      ['/access-lists', 'Add Access List', 'Networks'],
    ] as const) {
      await page.goto(path)
      await page.getByRole('button', { name: button }).click()
      const sheet = dialog(page)
      if (field === 'Domain names') {
        await sheet.getByLabel(field).fill(`${long}.example.com`)
        await sheet.getByLabel(field).press('Enter')
        await expect(sheet.getByTestId('served-on')).toContainText(long)
      }
      await expect.poll(() => sideways('[role=dialog]'), { message: path }).toEqual([])
    }
    await page.goto('/settings')
    await page.getByRole('button', { name: 'Add Entrypoint' }).click()
    await expect(dialog(page)).toBeVisible()
    await expect.poll(() => sideways('[role=dialog]'), { message: '/settings' }).toEqual([])

    // A short window makes the rail and its links scroll. Headless Chromium hides
    // scrollbars, so narrow the nav by hand to what two 15px desktop scrollbars leave.
    await page.setViewportSize({ width: 800, height: 400 })
    await page.goto('/hosts')
    await page.addStyleTag({ content: 'aside nav { width: 33px }' })
    await expect.poll(() => sideways('aside'), { message: 'icon rail' }).toEqual([])

    expect((await page.request.delete(`/api/entrypoints/${id}`, { data: {} })).status()).toBe(204)
  })

  test('cleanup', async ({ page }) => {
    await signIn(page)
    for (const [path, id] of [
      ['/api/hosts', ids.host],
      ['/api/redirection-hosts', ids.redirect],
      ['/api/access-lists', ids.list],
      ['/api/acme-resolvers', ids.resolver],
    ] as const) {
      if (id)
        expect((await page.request.delete(`${path}/${id}`, { data: {} })).status(), path).toBe(204)
    }
  })
})
