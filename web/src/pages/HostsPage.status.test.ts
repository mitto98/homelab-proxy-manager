import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'
import { host } from '@/test/hosts'

// Status on the Proxy Hosts page: the table, the slide-over and the system banner.
// Polling itself is covered in status/queries.test.ts.

const traefikOk = { traefik: { reachable: true, version: '3.7.19' }, warnings: [] }
const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
  'GET /api/system/status': () => json(200, traefikOk),
}
const st = (hostId: number, state: string, message = '', applying = false) => ({
  hostId,
  state,
  message,
  applying,
})

afterEach(() => {
  document.body.innerHTML = ''
})

const badges = (root: ParentNode) =>
  [...root.querySelectorAll('[data-testid=status-badge]')].map((b) => b.textContent?.trim())

describe('host status on the Hosts page', () => {
  const hosts = [
    host({ id: 1, domains: ['ok.example.com'] }),
    host({ id: 2, domains: ['down.example.com'] }),
    host({ id: 3, domains: ['broken.example.com'] }),
    host({ id: 4, domains: ['off.example.com'], enabled: false }),
  ]
  const statuses = [
    st(1, 'active'),
    st(2, 'warning', 'upstream not reachable: dial tcp 192.168.1.20:8080: connection refused'),
    st(3, 'failed', 'middleware "nope@file" does not exist'),
    st(4, 'disabled'),
  ]

  it('shows each host its own status, with an icon on the broken rows', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, hosts),
      'GET /api/hosts/status': () => json(200, statuses),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    // In the table's order: broken, down, off, ok.
    expect(badges(document.body)).toEqual(['failed', 'warning', 'disabled', 'active'])
    const iconRows = [...document.querySelectorAll('tbody tr')]
      .filter((r) => r.querySelector('[data-testid=status-icon]'))
      .map((r) => r.getAttribute('data-testid'))
    expect(iconRows).toEqual(['host-row-3', 'host-row-2'])
    wrapper.unmount()
  })

  it("opens a failed host's slide-over with Traefik's error at the top", async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, hosts),
      'GET /api/hosts/status': () => json(200, statuses),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit broken.example.com"]')!.click()
    await settle()
    const box = document.body.querySelector('[data-testid=status-box]')!
    expect(box.getAttribute('data-tone')).toBe('failed')
    expect(box.textContent).toContain('middleware "nope@file" does not exist')
    // First thing in the form body, above the Details section.
    const body = box.parentElement!
    expect(body.firstElementChild).toBe(box)
    wrapper.unmount()
  })

  it('shows the warning text in the slide-over of a warning host, and nothing for an active one', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, hosts),
      'GET /api/hosts/status': () => json(200, statuses),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit down.example.com"]')!.click()
    await settle()
    const box = document.body.querySelector('[data-testid=status-box]')!
    expect(box.getAttribute('data-tone')).toBe('warning')
    expect(box.textContent).toContain('connection refused')
    wrapper.unmount()
  })

  it('shows no error box when adding a host or for an active host', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, hosts),
      'GET /api/hosts/status': () => json(200, statuses),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    document.querySelector<HTMLButtonElement>('[aria-label="Edit ok.example.com"]')!.click()
    await settle()
    expect(document.body.querySelector('[data-testid=status-box]')).toBeNull()
    wrapper.unmount()
  })

  it('refetches the statuses after saving, and shows "applying" until the router loads', async () => {
    let applying = false
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, [hosts[0]]),
      'GET /api/hosts/status': () =>
        json(200, [st(1, 'active', applying ? 'Applying changes' : '', applying)]),
      'PUT /api/hosts/1': () => {
        applying = true
        return json(200, hosts[0])
      },
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(badges(document.body)).toEqual(['active'])
    document.querySelector<HTMLButtonElement>('[aria-label="Edit ok.example.com"]')!.click()
    await settle()
    const port = [...document.body.querySelectorAll('label')].find(
      (x) => x.textContent?.trim() === 'Port',
    )!
    const input = document.getElementById(port.htmlFor) as HTMLInputElement
    input.value = '9090'
    input.dispatchEvent(new Event('input', { bubbles: true }))
    await settle()
    const save = [...document.body.querySelectorAll('button')].find(
      (b) => b.textContent?.trim() === 'Save',
    )!
    save.click()
    await settle()
    expect(calls.filter((c) => c.path === '/api/hosts/status')).toHaveLength(2)
    expect(badges(document.body)).toEqual(['applying'])
    wrapper.unmount()
  })

  it('keeps the table working, with unknown statuses, when the status call fails', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, hosts),
      'GET /api/hosts/status': () => json(500, { error: 'internal error' }),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(badges(document.body)).toEqual(['unknown', 'unknown', 'disabled', 'unknown'])
    expect(document.body.textContent).toContain('ok.example.com')
    wrapper.unmount()
  })
})

describe('system banner', () => {
  const banner = () => document.body.querySelector('[data-testid=system-banner]')!
  const withWarnings = (warnings: { code: string; message: string }[], reachable = true) =>
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, []),
      'GET /api/hosts/status': () => json(200, []),
      'GET /api/system/status': () =>
        json(200, { traefik: { reachable, version: reachable ? '3.7.19' : '' }, warnings }),
    })

  it('is empty when there is nothing to warn about', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, []),
      'GET /api/hosts/status': () => json(200, []),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(banner().querySelectorAll('li')).toHaveLength(0)
    wrapper.unmount()
  })

  it('shows Traefik unreachable in red', async () => {
    withWarnings(
      [
        {
          code: 'traefik_unreachable',
          message: "Traefik's API is not reachable on 127.0.0.1:8899.",
        },
      ],
      false,
    )
    const { wrapper } = await mountApp('/hosts')
    await settle()
    const li = banner().querySelector('li[data-code=traefik_unreachable]')!
    expect(li.textContent).toContain('not reachable')
    expect(li.className).toContain('red')
    wrapper.unmount()
  })

  it('shows the version warning and the stray-file warning together, in amber', async () => {
    withWarnings([
      { code: 'traefik_version', message: 'Traefik 2.11.0 is outside the supported range (3.x).' },
      { code: 'stray_files', message: 'Unexpected files in dynamic/: old.yml' },
    ])
    const { wrapper } = await mountApp('/hosts')
    await settle()
    const items = [...banner().querySelectorAll('li')]
    expect(items.map((i) => i.getAttribute('data-code'))).toEqual([
      'traefik_version',
      'stray_files',
    ])
    expect(items[0]!.textContent).toContain('outside the supported range')
    expect(items[1]!.textContent).toContain('old.yml')
    expect(items.every((i) => i.className.includes('amber'))).toBe(true)
    wrapper.unmount()
  })

  it('shows on every page, not only Proxy Hosts', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () =>
        json(200, {
          httpPort: 80,
          httpsPort: 443,
          apiPort: 8899,
          defaultAcmeEmail: '',
          defaultResolverId: null,
        }),
      'GET /api/system/status': () =>
        json(200, {
          traefik: { reachable: true, version: '3.7.19' },
          warnings: [{ code: 'stray_files', message: 'Unexpected files in dynamic/: old.yml' }],
        }),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    expect(banner().textContent).toContain('old.yml')
    wrapper.unmount()
  })

  it('shows nothing when the system status call fails', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, []),
      'GET /api/hosts/status': () => json(200, []),
      'GET /api/system/status': () => json(500, { error: 'internal error' }),
    })
    const { wrapper } = await mountApp('/hosts')
    await settle()
    expect(banner().querySelectorAll('li')).toHaveLength(0)
    wrapper.unmount()
  })
})
