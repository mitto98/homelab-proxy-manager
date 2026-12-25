import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const day = 86_400_000
const inDays = (n: number) => new Date(Date.now() + n * day).toISOString()

// mountApp attaches to the body; do not let one test's app answer the next one's queries.
afterEach(() => {
  document.body.innerHTML = ''
})

async function openIssued(
  body: object,
  routes: Parameters<typeof mockApi>[0] = {},
  user: typeof admin | typeof viewer = admin,
) {
  const { calls } = mockApi({
    'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
    'GET /api/auth/me': () => json(200, user),
    'GET /api/acme-resolvers': () => json(200, []),
    'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    'GET /api/certificates/issued': () => json(200, body),
    ...routes,
  })
  const { wrapper } = await mountApp('/certificates')
  await settle()
  const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Issued')!
  expect(tab).toBeDefined()
  await tab.trigger('mousedown')
  await tab.trigger('click')
  await settle()
  return Object.assign(wrapper, { calls })
}

describe('Issued tab', () => {
  it('lists domains, resolver and expiry with a badge for each state', async () => {
    const wrapper = await openIssued({
      status: 'ok',
      certificates: [
        {
          id: 'cert-1',
          resolver: 'resolver-1',
          resolverName: 'Main LE',
          main: 'example.org',
          sans: ['*.example.org'],
          notAfter: inDays(5),
        },
        {
          id: 'cert-2',
          resolver: 'resolver-1',
          resolverName: 'Main LE',
          main: 'app.example.com',
          sans: ['app.example.com', 'www.example.com'],
          notAfter: inDays(80),
        },
        {
          id: 'cert-3',
          resolver: 'resolver-9',
          resolverName: null,
          main: 'old.example.com',
          sans: [],
          notAfter: inDays(-1),
        },
        {
          id: 'cert-4',
          resolver: 'resolver-1',
          resolverName: 'Main LE',
          main: 'x.example.com',
          sans: [],
          notAfter: null,
        },
      ],
    })
    const rows = wrapper.findAll('[data-testid=issued-row]')
    expect(rows).toHaveLength(4)
    expect(rows[0]!.text()).toContain('example.org, *.example.org')
    expect(rows[0]!.text()).toContain('Main LE')
    expect(rows[0]!.get('[data-testid=expiry-badge]').text()).toMatch(/^expires in \d+ days$/)
    // The main name is not repeated when it is also a SAN.
    expect(rows[1]!.text()).toContain('app.example.com, www.example.com')
    expect(rows[1]!.text()).not.toContain('app.example.com, app.example.com')
    expect(rows[1]!.get('[data-testid=expiry-badge]').text()).toMatch(/^valid for \d+ days$/)
    // A resolver the Panel no longer has shows its key.
    expect(rows[2]!.text()).toContain('resolver-9')
    expect(rows[2]!.get('[data-testid=expiry-badge]').text()).toBe('expired')
    expect(rows[3]!.get('[data-testid=expiry-badge]').text()).toBe('unknown')
    expect(wrapper.find('[data-testid=issued-notice]').exists()).toBe(false)
  })

  it('says so when acme.json is missing or unreadable, instead of showing a bare empty list', async () => {
    const missing = await openIssued({ status: 'missing', certificates: [] })
    expect(missing.get('[data-testid=issued-notice]').text()).toContain('not created acme.json')
    expect(missing.text()).toContain('No issued certificates')
    document.body.innerHTML = ''
    const bad = await openIssued({ status: 'unreadable', certificates: [] })
    expect(bad.get('[data-testid=issued-notice]').text()).toContain('could not be read')
  })

  it('shows the empty state when the file is fine but nothing was issued', async () => {
    const wrapper = await openIssued({ status: 'ok', certificates: [] })
    expect(wrapper.text()).toContain('No issued certificates')
    expect(wrapper.find('[data-testid=issued-notice]').exists()).toBe(false)
  })

  const one = {
    status: 'ok',
    certificates: [
      {
        id: 'abc123',
        resolver: 'resolver-1',
        resolverName: 'Staging',
        main: 'app.example.com',
        sans: ['www.example.com'],
        notAfter: inDays(80),
      },
    ],
  }
  const bodyButton = (text: string) =>
    [...document.body.querySelectorAll('button')].find((b) => b.textContent?.trim() === text)!
  const deletes = (calls: { method: string; path: string }[]) =>
    calls.filter((c) => c.method === 'DELETE').map((c) => c.path)

  it('deletes a certificate after a confirmation that says what happens', async () => {
    const wrapper = await openIssued(one, {
      'DELETE /api/certificates/issued/abc123': () =>
        new Response(null, { status: 204, headers: { 'X-Traefik-Restarted': 'true' } }),
    })
    const button =
      'button[aria-label="Delete the certificate for app.example.com, www.example.com"]'
    await wrapper.get(button).trigger('click')
    await settle()
    const dialog = document.body.querySelector('[role=alertdialog]')!.textContent
    expect(dialog).toContain('app.example.com, www.example.com')
    expect(dialog).toContain('Traefik restarts')
    expect(dialog).toContain('at most 5 certificates a week')
    bodyButton('Keep certificate').click()
    await settle()
    expect(deletes(wrapper.calls)).toEqual([])

    await wrapper.get(button).trigger('click')
    await settle()
    const reads = () =>
      wrapper.calls.filter((c) => c.method === 'GET' && c.path === '/api/certificates/issued')
        .length
    const before = reads()
    bodyButton('Delete certificate').click()
    await settle()
    expect(deletes(wrapper.calls)).toEqual(['/api/certificates/issued/abc123'])
    expect(reads()).toBe(before + 1)
    expect(document.body.textContent).toContain('Traefik restarted to apply TLS settings')
  })

  it('shows why a deletion was refused', async () => {
    const wrapper = await openIssued(one, {
      'DELETE /api/certificates/issued/abc123': () =>
        json(404, { error: 'Traefik no longer has this certificate' }),
    })
    await wrapper.get('[data-testid=issued-row] button').trigger('click')
    await settle()
    bodyButton('Delete certificate').click()
    await settle()
    expect(document.body.textContent).toContain('Traefik no longer has this certificate')
  })

  it('gives a viewer no delete button', async () => {
    const wrapper = await openIssued(one, {}, viewer)
    expect(wrapper.findAll('[data-testid=issued-row]')).toHaveLength(1)
    expect(wrapper.find('[data-testid=issued-row] button').exists()).toBe(false)
  })
})
