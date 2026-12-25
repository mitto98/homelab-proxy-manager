import { afterEach, describe, expect, it, vi } from 'vitest'
import type { AcmeResolver } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'
// The router loads this page lazily; load it up front so that a slow first import on a
// busy machine does not count against the wait for the navigation.
import '@/pages/CertificatesPage.vue'

const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
}

const noDefaults = { defaultAcmeEmail: '', defaultResolverId: null }

function resolver(over: Partial<AcmeResolver> & { id: number }): AcmeResolver {
  return {
    name: 'letsencrypt',
    email: 'admin@example.com',
    challenge: 'http',
    useStaging: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  }
}

// mountApp attaches to the body; do not let one test's app answer the next one's queries.
afterEach(() => {
  document.body.innerHTML = ''
})

// The sheet renders in a portal, so drive it through the document.
function click(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  el.click()
}
function fill(label: string, value: string) {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )!
  const el = document.getElementById(l.htmlFor) as HTMLInputElement | HTMLSelectElement
  el.value = value
  el.dispatchEvent(
    new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }),
  )
}

describe('navigation', () => {
  it('has a Certificates entry in the sidebar that opens the page with a Resolvers tab', async () => {
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, []),
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () => json(200, noDefaults),
    })
    const { wrapper, router } = await mountApp('/hosts')
    const link = wrapper.get('nav a[href="/certificates"]')
    expect(link.text()).toBe('Certificates')
    await link.trigger('click')
    await vi.waitFor(() => expect(router.currentRoute.value.path).toBe('/certificates'))
    await settle()
    expect(wrapper.get('h1').text()).toBe('Certificates')
    expect(wrapper.get('[role=tab]').text()).toBe('Resolvers')
  })
})

describe('Resolvers tab', () => {
  it('lists the resolvers and marks the default', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () =>
        json(200, [
          resolver({ id: 1, name: 'prod', challenge: 'http' }),
          resolver({ id: 2, name: 'test', challenge: 'tls', useStaging: true }),
        ]),
      'GET /api/settings': () =>
        json(200, { defaultAcmeEmail: 'me@example.com', defaultResolverId: 2 }),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    const rows = wrapper.findAll('[data-testid^=resolver-row-]').map((r) => r.text())
    expect(rows).toHaveLength(2)
    expect(rows[0]).toContain('prod')
    expect(rows[0]).toContain('HTTP-01')
    expect(rows[0]).not.toContain('default')
    expect(rows[1]).toContain('TLS-ALPN-01')
    expect(rows[1]).toContain('staging')
    expect(rows[1]).toContain('default')
  })

  it('shows the empty state', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () => json(200, noDefaults),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    expect(wrapper.text()).toContain('No ACME resolvers yet')
  })

  it('shows an error when the resolvers cannot be loaded', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(500, { error: 'internal error' }),
      'GET /api/settings': () => json(200, noDefaults),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    expect(wrapper.get('[role=alert]').text()).toContain('internal error')
  })

  it('creates a resolver, shows it, and shows a dismissable restart notice', async () => {
    const stored: AcmeResolver[] = []
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, stored),
      'GET /api/settings': () =>
        json(200, { defaultAcmeEmail: 'me@example.com', defaultResolverId: null }),
      'POST /api/acme-resolvers': (req) => {
        const r = resolver({ id: 1, ...(req.body as object) })
        stored.push(r)
        return new Response(JSON.stringify(r), {
          status: 201,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'true' },
        })
      },
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    expect(wrapper.find('[data-testid=notice]').text()).toBe('')

    click('Add ACME Resolver')
    await settle()
    // The default email from the settings is pre-filled.
    const email = document.querySelector<HTMLInputElement>(
      'input[type=email][placeholder="you@example.com"]',
    )
    expect(email?.value).toBe('me@example.com')
    fill('Name', 'prod')
    await settle()
    click('Save')
    await settle()

    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({
      name: 'prod',
      email: 'me@example.com',
      challenge: 'http',
    })
    expect(wrapper.find('[data-testid=resolver-row-1]').text()).toContain('prod')
    const notice = wrapper.get('[data-testid=notice]')
    expect(notice.text()).toContain('Traefik restarted to apply TLS settings')

    await notice.get('button[aria-label="Dismiss notice"]').trigger('click')
    expect(wrapper.get('[data-testid=notice]').text()).toBe('')
  })

  it('drops the notice when the user moves to another page', async () => {
    const stored: AcmeResolver[] = []
    mockApi({
      ...signedIn,
      'GET /api/hosts': () => json(200, []),
      'GET /api/acme-resolvers': () => json(200, stored),
      'GET /api/settings': () => json(200, noDefaults),
      'POST /api/acme-resolvers': () =>
        new Response(JSON.stringify(resolver({ id: 1 })), {
          status: 201,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'true' },
        }),
    })
    const { wrapper, router } = await mountApp('/certificates')
    await settle()
    click('Add ACME Resolver')
    await settle()
    fill('Name', 'prod')
    fill('Contact email', 'a@example.com')
    await settle()
    click('Save')
    await settle()
    expect(wrapper.get('[data-testid=notice]').text()).toContain('Traefik restarted')
    await router.push('/hosts')
    await settle()
    expect(wrapper.get('[data-testid=notice]').text()).toBe('')
  })

  it('does not show the notice when the server did not restart Traefik', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, [resolver({ id: 1 })]),
      'GET /api/settings': () => json(200, noDefaults),
      'PUT /api/acme-resolvers/1': () =>
        new Response(JSON.stringify(resolver({ id: 1, name: 'renamed' })), {
          status: 200,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'false' },
        }),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    await wrapper.get('button[aria-label="Edit letsencrypt"]').trigger('click')
    await settle()
    fill('Name', 'renamed')
    await settle()
    click('Save')
    await settle()
    expect(wrapper.get('[data-testid=notice]').text()).toBe('')
  })
})

describe('Defaults', () => {
  const resolvers = [resolver({ id: 1, name: 'prod' }), resolver({ id: 2, name: 'test' })]

  it('saves the default email and resolver without a restart notice', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, resolvers),
      'GET /api/settings': () => json(200, noDefaults),
      'PUT /api/settings': (req) =>
        new Response(JSON.stringify(req.body), {
          status: 200,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'false' },
        }),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    const save = () => wrapper.get('button[type=submit]')
    expect(save().text()).toBe('Save defaults')
    expect(save().attributes('disabled')).toBeDefined()

    fill('Default ACME email', ' me@example.com ')
    fill('Default resolver', '2')
    await settle()
    expect(wrapper.text()).toContain('Unsaved changes')
    expect(save().attributes('disabled')).toBeUndefined()
    await save().trigger('submit')
    await settle()

    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({
      defaultAcmeEmail: 'me@example.com',
      defaultResolverId: 2,
    })
    expect(wrapper.get('[data-testid=notice]').text()).toBe('')
  })

  it('sends null when the default resolver is cleared', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, resolvers),
      'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: 1 }),
      'PUT /api/settings': (req) => json(200, req.body),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    fill('Default resolver', '')
    await settle()
    await wrapper.get('button[type=submit]').trigger('submit')
    await settle()
    expect(calls.find((c) => c.method === 'PUT')?.body).toEqual({
      defaultAcmeEmail: '',
      defaultResolverId: null,
    })
  })

  it('shows a server error on the field it names', async () => {
    mockApi({
      ...signedIn,
      'GET /api/acme-resolvers': () => json(200, resolvers),
      'GET /api/settings': () => json(200, noDefaults),
      'PUT /api/settings': () =>
        json(400, { error: '"nope" is not a valid email address', field: 'defaultAcmeEmail' }),
    })
    const { wrapper } = await mountApp('/certificates')
    await settle()
    fill('Default ACME email', 'nope')
    await settle()
    await wrapper.get('button[type=submit]').trigger('submit')
    await settle()
    expect(wrapper.text()).toContain('"nope" is not a valid email address')
  })
})

describe('Custom tab', () => {
  const cert = (over: object = {}) => ({
    id: 1,
    name: 'wildcard',
    domains: ['*.example.com'],
    certificatePem: 'PEM',
    notAfter: new Date(Date.now() + 200 * 86_400_000).toISOString(),
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  })
  const routes = (certs: object[]) => ({
    ...signedIn,
    'GET /api/acme-resolvers': () => json(200, []),
    'GET /api/settings': () => json(200, noDefaults),
    'GET /api/custom-certificates': () => json(200, certs),
  })
  async function openTab(certs: object[]) {
    mockApi(routes(certs))
    const { wrapper } = await mountApp('/certificates')
    await settle()
    const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Custom')!
    expect(tab).toBeDefined()
    await tab.trigger('mousedown')
    await tab.trigger('click')
    await settle()
    return wrapper
  }

  it('lists certificates with their domains and an expiry badge for each state', async () => {
    const wrapper = await openTab([
      cert({ id: 1 }),
      cert({ id: 2, name: 'soon', notAfter: new Date(Date.now() + 5 * 86_400_000).toISOString() }),
      cert({ id: 3, name: 'old', notAfter: new Date(Date.now() - 86_400_000).toISOString() }),
    ])
    const rows = wrapper.findAll('[data-testid^=certificate-row-]')
    expect(rows).toHaveLength(3)
    expect(rows[0]!.text()).toContain('*.example.com')
    expect(rows[0]!.get('[data-testid=expiry-badge]').text()).toMatch(/^valid for \d+ days$/)
    expect(rows[1]!.get('[data-testid=expiry-badge]').text()).toMatch(/^expires in \d+ days$/)
    expect(rows[2]!.get('[data-testid=expiry-badge]').text()).toBe('expired')
    expect(wrapper.text()).toContain('never renewed automatically')
  })

  describe('downloads', () => {
    const uploaded = cert({ id: 1, name: 'uploaded' })
    const issued = cert({ id: 2, name: 'pve', authorityId: 7 })

    // jsdom has no object URLs; give them to URL for these tests only.
    const realCreate = URL.createObjectURL
    const realRevoke = URL.revokeObjectURL
    afterEach(() => {
      URL.createObjectURL = realCreate
      URL.revokeObjectURL = realRevoke
      vi.restoreAllMocks()
    })

    function stubSave() {
      const createObjectURL = vi.fn(() => 'blob:key')
      URL.createObjectURL = createObjectURL
      URL.revokeObjectURL = vi.fn()
      const saved: { href: string; download: string }[] = []
      vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (
        this: HTMLAnchorElement,
      ) {
        saved.push({ href: this.href, download: this.download })
      })
      return { saved, createObjectURL }
    }

    it('links every certificate chain, and offers the key only for one a local CA signed', async () => {
      const wrapper = await openTab([uploaded, issued])
      const chain = wrapper.get('a[aria-label="Download the certificate chain of uploaded"]')
      expect(chain.attributes('href')).toBe('/api/custom-certificates/1/certificate')
      expect(chain.attributes('download')).toBe('uploaded-fullchain.pem')
      expect(
        wrapper.get('a[aria-label="Download the certificate chain of pve"]').attributes('href'),
      ).toBe('/api/custom-certificates/2/certificate')
      expect(wrapper.find('[aria-label="Download the private key of uploaded"]').exists()).toBe(
        false,
      )
      expect(wrapper.find('[aria-label="Download the private key of pve"]').exists()).toBe(true)
    })

    it('fetches and saves the key only after the confirmation', async () => {
      const { saved, createObjectURL } = stubSave()
      const { calls } = mockApi({
        ...routes([uploaded, issued]),
        'GET /api/custom-certificates/2/private-key': () =>
          new Response('-----BEGIN PRIVATE KEY-----\n', {
            status: 200,
            headers: { 'Content-Type': 'application/x-pem-file' },
          }),
      })
      const { wrapper } = await mountApp('/certificates')
      await settle()
      const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Custom')!
      await tab.trigger('mousedown')
      await tab.trigger('click')
      await settle()

      await wrapper.get('[aria-label="Download the private key of pve"]').trigger('click')
      await settle()
      expect(document.body.textContent).toContain('unencrypted private key of pve')
      expect(calls.some((c) => c.path.endsWith('/private-key'))).toBe(false)

      click('Download key')
      await settle()
      expect(calls.filter((c) => c.path === '/api/custom-certificates/2/private-key')).toHaveLength(
        1,
      )
      expect(createObjectURL).toHaveBeenCalledOnce()
      expect(saved).toEqual([{ href: 'blob:key', download: 'pve-key.pem' }])
    })

    it('shows the refusal as a toast and saves nothing', async () => {
      const { saved } = stubSave()
      mockApi({
        ...routes([issued]),
        'GET /api/custom-certificates/2/private-key': () =>
          json(400, { error: 'the stored key cannot be read', field: 'authorityId' }),
      })
      const { wrapper } = await mountApp('/certificates')
      await settle()
      const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Custom')!
      await tab.trigger('mousedown')
      await tab.trigger('click')
      await settle()
      await wrapper.get('[aria-label="Download the private key of pve"]').trigger('click')
      await settle()
      click('Download key')
      await settle()
      expect(document.body.querySelector('[data-testid=toast]')?.textContent).toContain(
        'the stored key cannot be read',
      )
      expect(saved).toEqual([])
    })

    it('labels every icon action with a tooltip on focus', async () => {
      const wrapper = await openTab([issued])
      const cases: [string, string][] = [
        ['Download the certificate chain of pve', 'Download the certificate chain'],
        ['Download the private key of pve', 'Download the private key'],
        ['Reissue pve', 'Reissue'],
        ['Edit pve', 'Edit'],
      ]
      for (const [name, tip] of cases) {
        const el = wrapper.get(`[aria-label="${name}"]`)
        expect(el.text()).toBe('')
        ;(el.element as HTMLElement).focus()
        await vi.waitFor(() =>
          expect(document.body.querySelector('[role=tooltip]')?.textContent).toBe(tip),
        )
        ;(el.element as HTMLElement).blur()
        await vi.waitFor(() => expect(document.body.querySelector('[role=tooltip]')).toBeNull())
      }
    })

    it('gives a viewer the chain but not the key', async () => {
      mockApi({ ...routes([issued]), 'GET /api/auth/me': () => json(200, viewer) })
      const { wrapper } = await mountApp('/certificates')
      await settle()
      const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Custom')!
      await tab.trigger('mousedown')
      await tab.trigger('click')
      await settle()
      expect(wrapper.find('a[aria-label="Download the certificate chain of pve"]').exists()).toBe(
        true,
      )
      expect(wrapper.find('[aria-label="Download the private key of pve"]').exists()).toBe(false)
    })
  })

  it('shows the empty state and the add button', async () => {
    const wrapper = await openTab([])
    expect(wrapper.text()).toContain('No custom certificates yet')
    expect(wrapper.text()).toContain('Add custom certificate')
  })
})
