import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'

const day = 86_400_000
const inDays = (n: number) => new Date(Date.now() + n * day).toISOString()

// mountApp attaches to the body; do not let one test's app answer the next one's queries.
afterEach(() => {
  document.body.innerHTML = ''
})

async function openIssued(body: object) {
  mockApi({
    'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
    'GET /api/auth/me': () => json(200, admin),
    'GET /api/acme-resolvers': () => json(200, []),
    'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    'GET /api/certificates/issued': () => json(200, body),
  })
  const { wrapper } = await mountApp('/certificates')
  await settle()
  const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Issued')!
  expect(tab).toBeDefined()
  await tab.trigger('mousedown')
  await tab.trigger('click')
  await settle()
  return wrapper
}

describe('Issued tab', () => {
  it('lists domains, resolver and expiry with a badge for each state', async () => {
    const wrapper = await openIssued({
      status: 'ok',
      certificates: [
        {
          resolver: 'resolver-1',
          resolverName: 'Main LE',
          main: 'example.org',
          sans: ['*.example.org'],
          notAfter: inDays(5),
        },
        {
          resolver: 'resolver-1',
          resolverName: 'Main LE',
          main: 'app.example.com',
          sans: ['app.example.com', 'www.example.com'],
          notAfter: inDays(80),
        },
        {
          resolver: 'resolver-9',
          resolverName: null,
          main: 'old.example.com',
          sans: [],
          notAfter: inDays(-1),
        },
        {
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
})
