import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Updates } from '@/api/client'
import type { components } from '@/api/schema'
import { admin, json, mockApi, mountApp, settle, viewer, type Recorded } from '@/test/helpers'

type TraefikUpdate = components['schemas']['TraefikUpdate']

const NOTES = 'https://github.com/traefik/traefik/releases/tag/v3.8.0'
const GET_STATE = 'GET /api/system/traefik-update'
const START = 'POST /api/system/traefik-update'
const REVERT = 'POST /api/system/traefik-update/revert'

const updates: Updates = {
  enabled: true,
  checkedAt: '2026-01-02T03:04:05Z',
  error: '',
  panel: { current: '0.1.0', latest: '0.2.0', updateAvailable: true, url: 'https://github.com/p' },
  traefik: { current: '3.7.19', latest: '3.8.0', updateAvailable: true, url: NOTES },
  traefikBundled: false,
}
const updated: Updates = {
  ...updates,
  traefik: { ...updates.traefik, current: '3.8.0', updateAvailable: false },
}
const checkOff: Updates = {
  ...updates,
  enabled: false,
  checkedAt: null,
  traefik: { current: '3.7.19', latest: '', updateAvailable: false, url: '' },
}

const idle: TraefikUpdate = {
  supported: true,
  phase: 'idle',
  action: 'update',
  from: '',
  to: '',
  error: '',
  revertTo: '',
}
const job = (phase: TraefikUpdate['phase'], over: Partial<TraefikUpdate> = {}): TraefikUpdate => ({
  ...idle,
  phase,
  from: '3.7.19',
  to: '3.8.0',
  ...over,
})
const done = job('done', { revertTo: '3.7.19' })

interface World {
  updates: Updates
  state: TraefikUpdate
  user?: typeof admin | typeof viewer
  /** Replaces the default handlers. */
  routes?: Record<string, (req: Recorded) => Response | Promise<Response>>
}

const mounted: Awaited<ReturnType<typeof mountApp>>[] = []

/** Mounts Settings against a fake Panel whose state the test may change through `world`. */
async function open(init: Partial<World> = {}) {
  const world: World = { updates, state: idle, ...init }
  const { calls } = mockApi({
    'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
    'GET /api/auth/me': () => json(200, world.user ?? admin),
    'GET /api/dns-providers': () => json(200, { providers: ['cloudflare'] }),
    'GET /api/settings/dns': () =>
      json(200, { provider: '', variables: [], credentialsUnreadable: false }),
    'GET /api/settings/logs': () => json(200, { traefikLogLevel: 'ERROR', accessLog: false }),
    'GET /api/system/updates': () => json(200, world.updates),
    [GET_STATE]: () => json(200, world.state),
    [START]: () => json(202, (world.state = job('downloading'))),
    [REVERT]: () =>
      json(
        202,
        (world.state = job('restarting', { action: 'revert', from: '3.8.0', to: '3.7.19' })),
      ),
    ...init.routes,
  })
  mounted.push(await mountApp('/settings'))
  await settle()
  const count = (key: string) => calls.filter((c) => `${c.method} ${c.path}` === key).length
  return { world, calls, count }
}

afterEach(() => {
  for (const m of mounted.splice(0)) {
    m.wrapper.unmount()
    m.queryClient.clear()
  }
  document.body.innerHTML = ''
})

const section = () =>
  [...document.body.querySelectorAll('section')].find(
    (s) => s.querySelector('h3')?.textContent?.trim() === 'Updates',
  )!
const banner = () => document.body.querySelector<HTMLElement>('[data-testid=update-banner]')!
const text = (el: Element | null) => el?.textContent?.replace(/\s+/g, ' ').trim() ?? ''
const buttons = (scope: Element) => [...scope.querySelectorAll('button')]
const named = (scope: Element, name: string) =>
  buttons(scope).find((b) => (b.getAttribute('aria-label') ?? text(b)) === name)
const dialog = () => document.body.querySelector<HTMLElement>('[role=alertdialog]')
const alerts = () => [...section().querySelectorAll('[role=alert]')].map(text).join(' ')
const statuses = () => [...section().querySelectorAll('[role=status]')].map(text).join(' ')

async function click(el: HTMLElement | undefined) {
  expect(el, 'element to click').toBeTruthy()
  el!.click()
  await settle()
}
/** The one button of the open dialog that is not Cancel. */
async function confirm() {
  const others = buttons(dialog()!).filter((b) => text(b) !== 'Cancel')
  expect(others).toHaveLength(1)
  await click(others[0])
}

const traefikNotice = () =>
  [...banner().querySelectorAll('li')].find((li) => text(li).includes('Traefik 3.8.0'))!
const panelNotice = () =>
  [...banner().querySelectorAll('li')].find((li) => text(li).includes('Proxy Manager 0.2.0'))!
const linkNames = (scope: Element) => [...scope.querySelectorAll('a')].map(text)

describe('Update Traefik buttons', () => {
  it('are offered to an admin in the banner and in Settings, and nothing starts by itself', async () => {
    const { calls } = await open()
    expect(named(banner(), 'Update Traefik')).toBeTruthy()
    expect(named(section(), 'Update Traefik')).toBeTruthy()
    expect(dialog()).toBeNull()
    expect(calls.filter((c) => c.method !== 'GET')).toEqual([])
  })

  it('keep "how to upgrade" for the Panel only, next to the release notes', async () => {
    await open()
    expect(linkNames(traefikNotice())).toContain('Traefik release notes')
    expect(linkNames(traefikNotice())).not.toContain('how to upgrade')
    expect(linkNames(panelNotice())).toContain('how to upgrade')
    expect(named(panelNotice(), 'Update Traefik')).toBeUndefined()
  })

  it('are not offered where the installation cannot update', async () => {
    await open({ state: { ...idle, supported: false } })
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
    expect(named(section(), 'Update Traefik')).toBeUndefined()
    expect(linkNames(traefikNotice())).toContain('how to upgrade')
  })

  it('are not offered when Traefik is up to date', async () => {
    await open({ updates: updated })
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
    expect(named(section(), 'Update Traefik')).toBeUndefined()
  })

  it('are not offered while the check is off', async () => {
    await open({ updates: checkOff })
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
    expect(named(section(), 'Update Traefik')).toBeUndefined()
  })

  it('are not shown to a viewer, who still sees the progress', async () => {
    await open({ user: viewer, state: job('downloading') })
    expect(text(section())).toContain('Downloading Traefik 3.8.0…')
    expect(named(section(), 'Update Traefik')).toBeUndefined()
  })

  it('do not give a viewer a revert', async () => {
    await open({ user: viewer, updates: updated, state: done })
    expect(statuses()).toContain('3.8.0')
    expect(named(section(), 'Revert to 3.7.19')).toBeUndefined()
  })

  it('say that nothing is installed without an admin', async () => {
    await open()
    expect(text(section())).not.toContain('installs nothing')
    expect(text(section())).toMatch(/nothing is installed without an admin/i)
  })
})

describe.each([
  ['banner', banner],
  ['Settings', section],
])('updating from the %s', (_, scope) => {
  it('asks first, and Cancel starts nothing', async () => {
    const { count } = await open()
    await click(named(scope(), 'Update Traefik'))
    const d = dialog()!
    expect(d).not.toBeNull()
    expect(text(d)).toContain('3.7.19')
    expect(text(d)).toContain('3.8.0')
    expect(text(d)).toMatch(/interrupted/i)
    expect(text(d)).toMatch(/few seconds/i)
    expect([...d.querySelectorAll('a')].map((a) => a.getAttribute('href'))).toContain(NOTES)

    await click(named(d, 'Cancel'))
    expect(dialog()).toBeNull()
    expect(count(START)).toBe(0)
    expect(count('PUT /api/system/updates')).toBe(0)
  })

  it('sends the offered version once confirmed and shows the progress', async () => {
    const { calls, count } = await open()
    await click(named(scope(), 'Update Traefik'))
    await confirm()
    expect(count(START)).toBe(1)
    expect(calls.find((c) => c.method === 'POST')?.body).toEqual({ version: '3.8.0' })
    expect(dialog()).toBeNull()
    expect(text(section())).toContain('Downloading Traefik 3.8.0…')
    expect(text(banner())).toContain('Downloading Traefik 3.8.0…')
    expect(named(section(), 'Update Traefik')).toBeUndefined()
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
  })

  it('shows why the start was refused, in the dialog', async () => {
    await open({
      routes: { [START]: () => json(409, { error: 'An update is already running' }) },
    })
    await click(named(scope(), 'Update Traefik'))
    await confirm()
    expect(dialog()).not.toBeNull()
    expect(text(dialog())).toContain('An update is already running')
  })
})

describe('progress', () => {
  it.each<[string, TraefikUpdate, string]>([
    ['downloading', job('downloading'), 'Downloading Traefik 3.8.0…'],
    ['verifying', job('verifying'), 'Checking the download…'],
    ['restarting', job('restarting'), 'Restarting Traefik…'],
    ['rolling back', job('rolling_back'), 'Traefik did not start, returning to 3.7.19…'],
  ])('while %s is shown in Settings and in the banner', async (_, state, message) => {
    await open({ state })
    expect(text(section())).toContain(message)
    expect(text(banner())).toContain(message)
    expect(named(section(), 'Update Traefik')).toBeUndefined()
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
    expect(buttons(section()).map(text).join()).not.toContain('Revert to')
  })

  it('is followed by a success message once done', async () => {
    await open({ updates: updated, state: done })
    expect(statuses()).toContain('3.8.0')
    expect(alerts()).toBe('')
    expect(text(section())).not.toContain('Restarting Traefik…')
  })

  it('ends in an alert with the error when it failed, and can be tried again', async () => {
    await open({ state: job('failed', { error: 'Traefik 3.8.0 did not come up' }) })
    expect(alerts()).toContain('Traefik 3.8.0 did not come up')
    expect(named(section(), 'Update Traefik')).toBeTruthy()
  })

  it('is polled every second, past failed polls, until it ends; then the versions are read again', async () => {
    let state = job('restarting')
    let broken = false
    const panel = await open({
      routes: {
        [GET_STATE]: () => {
          // The Panel is reached through the Traefik that is restarting.
          if (broken) throw new TypeError('network error')
          return json(200, state)
        },
      },
    })
    const { count } = panel
    expect(text(section())).toContain('Restarting Traefik…')

    const before = count(GET_STATE)
    await new Promise((r) => setTimeout(r, 2500))
    expect(count(GET_STATE) - before).toBeGreaterThanOrEqual(2)
    expect(count(GET_STATE) - before).toBeLessThanOrEqual(3)

    broken = true
    const failing = count(GET_STATE)
    await vi.waitFor(() => expect(count(GET_STATE) - failing).toBeGreaterThanOrEqual(2), {
      timeout: 3500,
    })
    expect(text(section())).toContain('Restarting Traefik…')

    const reads = count('GET /api/system/updates')
    panel.world.updates = updated
    state = done
    broken = false
    await vi.waitFor(() => expect(statuses()).toContain('3.8.0'), { timeout: 2500 })
    await settle()
    expect(count('GET /api/system/updates')).toBeGreaterThan(reads)
    expect(text(section())).toContain('Up to date')
    expect(banner().textContent).not.toContain('Traefik 3.8.0 is available')

    const after = count(GET_STATE)
    await new Promise((r) => setTimeout(r, 2200))
    expect(count(GET_STATE)).toBe(after)
  }, 20_000)
})

describe('reverting', () => {
  const afterUpdate = { updates: updated, state: done }

  it('is offered only when there is a version to return to', async () => {
    await open()
    expect(buttons(section()).map(text).join()).not.toContain('Revert to')
  })

  it('asks first, and Cancel reverts nothing', async () => {
    const { count } = await open(afterUpdate)
    await click(named(section(), 'Revert to 3.7.19'))
    expect(text(dialog())).toContain('3.7.19')
    expect(text(dialog())).toContain('3.8.0')
    await click(named(dialog()!, 'Cancel'))
    expect(dialog()).toBeNull()
    expect(count(REVERT)).toBe(0)
  })

  it('starts once confirmed and shows the progress', async () => {
    const { count } = await open(afterUpdate)
    await click(named(section(), 'Revert to 3.7.19'))
    await confirm()
    expect(count(REVERT)).toBe(1)
    expect(count(START)).toBe(0)
    expect(dialog()).toBeNull()
    expect(text(section())).toContain('Restarting Traefik…')
    expect(named(section(), 'Revert to 3.7.19')).toBeUndefined()
  })

  it('shows why it was refused, in the dialog', async () => {
    await open({
      ...afterUpdate,
      routes: { [REVERT]: () => json(409, { error: 'There is nothing to revert to' }) },
    })
    await click(named(section(), 'Revert to 3.7.19'))
    await confirm()
    expect(text(dialog())).toContain('There is nothing to revert to')
  })

  it('names the version it returns to when the older Traefik does not start', async () => {
    await open({
      updates: updated,
      state: job('rolling_back', { action: 'revert', from: '3.8.0', to: '3.7.19' }),
    })
    expect(text(section())).toContain('Traefik did not start, returning to 3.8.0…')
  })
})

describe('Update banner while Traefik restarts', () => {
  it('keeps the progress although the version of Traefik is unknown', async () => {
    await open({
      updates: {
        ...updates,
        traefik: { ...updates.traefik, current: '', updateAvailable: false },
      },
      state: job('restarting'),
    })
    expect(text(banner())).toContain('Restarting Traefik…')
    expect(named(banner(), 'Update Traefik')).toBeUndefined()
  })
})

describe('Revert after a failed update', () => {
  it('names the version that runs, not the one that failed', async () => {
    await open({
      updates: { ...updates, traefik: { ...updates.traefik, current: '3.8.0', latest: '3.9.0' } },
      state: job('failed', { from: '3.8.0', to: '3.9.0', error: 'no', revertTo: '3.7.19' }),
    })
    await click(named(section(), 'Revert to 3.7.19'))
    expect(text(dialog())).toContain('from 3.8.0 back to 3.7.19')
    expect(text(dialog())).not.toContain('3.9.0')
  })
})

describe('An update somebody else started', () => {
  it('replaces the button by the progress after a refused start', async () => {
    const { world } = await open({
      routes: { [START]: () => json(409, { error: 'A Traefik update is still running.' }) },
    })
    await click(named(section(), 'Update Traefik'))
    world.state = job('downloading')
    await confirm()
    await vi.waitFor(() => expect(text(section())).toContain('Downloading Traefik 3.8.0…'))
    expect(text(dialog())).toContain('A Traefik update is still running.')
    expect(named(section(), 'Update Traefik')).toBeUndefined()
  })

  it('shows up without a reload', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const { world } = await open({ user: viewer })
      world.state = job('restarting')
      await vi.advanceTimersByTimeAsync(16_000)
      expect(text(section())).toContain('Restarting Traefik…')
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('An old outcome', () => {
  const upgraded = { ...updates, traefik: { ...updates.traefik, current: '3.9.0' } }
  it.each([
    ['done', done],
    ['failed', job('failed', { error: 'did not come up' })],
  ])('is not shown any more once another Traefik runs (%s)', async (_, state) => {
    await open({ updates: upgraded, state })
    expect(statuses()).not.toContain('updated to')
    expect(alerts()).toBe('')
  })
})
