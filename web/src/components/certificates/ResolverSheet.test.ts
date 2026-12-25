import { VueQueryPlugin } from '@tanstack/vue-query'
import { DOMWrapper, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'
import ResolverSheet from './ResolverSheet.vue'
import type { AcmeResolver } from '@/api/client'
import { createQueryClient } from '@/query'
import { useNoticesStore } from '@/stores/notices'
import { json, mockApi as baseMockApi, settle, signedInPinia } from '@/test/helpers'

// The form reads the DNS settings to know whether the DNS challenge is usable;
// tests that are not about that neither see the request nor have to mock it.
let dnsProvider = ''
const mockApi = (routes: Parameters<typeof baseMockApi>[0]) =>
  baseMockApi(
    {
      'GET /api/settings/dns': () =>
        json(200, { provider: dnsProvider, variables: [], credentialsUnreadable: false }),
      ...routes,
    },
    { quiet: ['GET /api/settings/dns'] },
  )
beforeEach(() => {
  dnsProvider = ''
  mockApi({})
})
// The "needs a DNS provider" hint links to Settings.
const testRouter = () =>
  createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/settings', component: { template: '<div />' } }],
  })

// The sheet and the dialogs render in portals, so look in the whole document.
const byLabel = (text: string) => {
  const label = [...document.body.querySelectorAll('label')].find(
    (l) => l.textContent?.trim() === text,
  )
  const el = label && document.getElementById(label.htmlFor)
  if (!el) throw new Error(`no field labelled ${text}`)
  return new DOMWrapper(el as HTMLElement)
}
const button = (text: string) => {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  return new DOMWrapper(el)
}
const hasButton = (text: string) =>
  [...document.body.querySelectorAll('button')].some((b) => b.textContent?.trim() === text)
const text = () => document.body.textContent ?? ''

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

const restarted = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: {
      'X-Traefik-Restarted': 'true',
      ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
  })

let wrapper: ReturnType<typeof mountSheet>
function mountSheet(r: AcmeResolver | null, defaultEmail = '') {
  const pinia = signedInPinia()
  return mount(ResolverSheet, {
    props: { open: true, resolver: r, defaultEmail },
    attachTo: document.body,
    global: {
      plugins: [pinia, [VueQueryPlugin, { queryClient: createQueryClient() }], testRouter()],
    },
  })
}
async function open(r: AcmeResolver | null = null, defaultEmail = '') {
  wrapper = mountSheet(r, defaultEmail)
  await settle()
}
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

describe('opening', () => {
  it('starts a new resolver with defaults, nothing to save and the default email filled in', async () => {
    await open(null, 'me@example.com')
    expect(text()).toContain('Add ACME Resolver')
    expect((byLabel('Name').element as HTMLInputElement).value).toBe('')
    expect((byLabel('Contact email').element as HTMLInputElement).value).toBe('me@example.com')
    expect((byLabel('Challenge method').element as HTMLSelectElement).value).toBe('http')
    expect(byLabel("Use the Let's Encrypt staging environment").attributes('aria-checked')).toBe(
      'false',
    )
    expect(hasButton('Delete')).toBe(false)
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(text()).not.toContain('Unsaved changes')
  })

  it('opens an existing resolver with its values and a Delete button', async () => {
    await open(resolver({ id: 3, name: 'staging', challenge: 'tls', useStaging: true }))
    expect(text()).toContain('Edit ACME Resolver')
    expect((byLabel('Name').element as HTMLInputElement).value).toBe('staging')
    expect((byLabel('Challenge method').element as HTMLSelectElement).value).toBe('tls')
    expect(byLabel("Use the Let's Encrypt staging environment").attributes('aria-checked')).toBe(
      'true',
    )
    expect(text()).toContain('Staging certificates are not trusted by browsers')
    expect(hasButton('Delete')).toBe(true)
  })

  it('says that changing the staging option keeps the issued certificates', async () => {
    const note = () => document.body.querySelector('[data-testid=certificate-kept]')
    await open(resolver({ id: 3, useStaging: true }))
    expect(note()).toBeNull()
    await byLabel("Use the Let's Encrypt staging environment").trigger('click')
    await settle()
    expect(note()?.textContent).toContain('until you delete it in the Issued tab')
  })

  it('has separated, titled sections', async () => {
    await open()
    const sections = [...document.body.querySelectorAll('section')]
    expect(sections.map((s) => s.querySelector('h3')?.textContent)).toEqual([
      'Details',
      'Challenge',
      'Certificate authority',
    ])
    for (const s of sections) expect(s.className).toContain('border')
  })

  it('explains what the chosen challenge needs', async () => {
    await open()
    const help = () => document.body.querySelector('[data-testid=challenge-help]')?.textContent
    expect(help()).toContain('port 80')
    await byLabel('Challenge method').setValue('tls')
    await settle()
    expect(help()).toContain('port 443')
  })
})

describe('the DNS challenge', () => {
  const dnsOption = () =>
    [...document.body.querySelectorAll('option')].find(
      (o) => o.value === 'dns',
    ) as HTMLOptionElement

  it('is disabled, with a link to Settings, while no DNS provider is set', async () => {
    await open()
    expect(dnsOption().disabled).toBe(true)
    expect(text()).toContain('DNS-01 needs a DNS provider')
    expect(
      document.body.querySelector('[data-testid=dns-unavailable] a')?.getAttribute('href'),
    ).toBe('/settings')
  })

  it('is offered once a provider is set, and explains itself', async () => {
    dnsProvider = 'cloudflare'
    await open()
    expect(dnsOption().disabled).toBe(false)
    expect(text()).not.toContain('DNS-01 needs a DNS provider')
    await byLabel('Challenge method').setValue('dns')
    await settle()
    expect(document.body.querySelector('[data-testid=challenge-help]')?.textContent).toContain(
      'wildcard',
    )
  })

  it('stays selectable on an existing DNS resolver', async () => {
    await open(resolver({ id: 4, challenge: 'dns' }))
    expect(dnsOption().disabled).toBe(false)
    expect((byLabel('Challenge method').element as HTMLSelectElement).value).toBe('dns')
  })

  it('shows the 409 of a resolver that wildcard hosts use on the challenge field', async () => {
    dnsProvider = 'cloudflare'
    mockApi({
      'PUT /api/acme-resolvers/4': () =>
        json(409, {
          error:
            'the challenge cannot change: hosts with wildcard domains use this resolver (*.example.com)',
          field: 'challenge',
        }),
    })
    await open(resolver({ id: 4, challenge: 'dns' }))
    await byLabel('Challenge method').setValue('http')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(text()).toContain('hosts with wildcard domains use this resolver')
    expect(text()).toContain('Edit ACME Resolver')
  })
})

describe('dirty state', () => {
  it('enables Save and shows the marker once changed, and clears both on reverting', async () => {
    await open(resolver({ id: 1 }))
    expect(button('Save').attributes('disabled')).toBeDefined()
    await byLabel('Name').setValue('other')
    await settle()
    expect(button('Save').attributes('disabled')).toBeUndefined()
    expect(text()).toContain('Unsaved changes')
    await byLabel('Name').setValue('letsencrypt')
    await settle()
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(text()).not.toContain('Unsaved changes')
  })
})

describe('saving', () => {
  it('creates a resolver, sends the trimmed input and shows the restart notice', async () => {
    const { calls } = mockApi({
      'POST /api/acme-resolvers': () => restarted(201, resolver({ id: 9 })),
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    })
    await open()
    await byLabel('Name').setValue('  prod ')
    await byLabel('Contact email').setValue('admin@example.com')
    await byLabel('Challenge method').setValue('tls')
    await byLabel("Use the Let's Encrypt staging environment").trigger('click')
    await settle()
    await button('Save').trigger('click')
    await settle()

    const post = calls.find((c) => c.method === 'POST')
    expect(post?.body).toEqual({
      name: 'prod',
      email: 'admin@example.com',
      challenge: 'tls',
      useStaging: true,
    })
    expect(post?.contentType).toBe('application/json')
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(useNoticesStore().message).toBe('Traefik restarted to apply TLS settings')
  })

  it('updates an existing resolver', async () => {
    const { calls } = mockApi({
      'PUT /api/acme-resolvers/4': () => json(200, resolver({ id: 4 })),
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    })
    await open(resolver({ id: 4 }))
    await byLabel('Contact email').setValue('new@example.com')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls.find((c) => c.method === 'PUT')?.body).toMatchObject({ email: 'new@example.com' })
    // The server did not restart Traefik, so there is nothing to announce.
    expect(useNoticesStore().message).toBeNull()
  })

  it('validates required fields before calling the server', async () => {
    const { calls } = mockApi({})
    await open()
    await byLabel('Contact email').setValue('x')
    await byLabel('Contact email').setValue('')
    await byLabel('Name').setValue('a')
    await byLabel('Name').setValue('')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(text()).toContain('Enter a name')
    expect(text()).toContain('Enter a contact email')
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
  })
})

describe('server errors', () => {
  async function submitWith(response: () => Response) {
    mockApi({ 'POST /api/acme-resolvers': response })
    await open()
    await byLabel('Name').setValue('prod')
    await byLabel('Contact email').setValue('nobody')
    await settle()
    await button('Save').trigger('click')
    await settle()
  }

  it('shows a 400 on the field it names and keeps the form open', async () => {
    await submitWith(() =>
      json(400, { error: '"nobody" is not a valid email address', field: 'email' }),
    )
    expect(text()).toContain('"nobody" is not a valid email address')
    expect(byLabel('Contact email').attributes('aria-invalid')).toBe('true')
    expect(wrapper.emitted('close')).toBeUndefined()
    expect((byLabel('Name').element as HTMLInputElement).value).toBe('prod')
  })

  it('shows a taken name (409) on the name field', async () => {
    await submitWith(() =>
      json(409, { error: 'a resolver named "prod" already exists', field: 'name' }),
    )
    expect(byLabel('Name').attributes('aria-invalid')).toBe('true')
    expect(text()).toContain('a resolver named "prod" already exists')
  })

  it('shows an unexpected failure as a message in the form', async () => {
    await submitWith(() => json(500, { error: 'internal error' }))
    expect(document.body.querySelector('[role=alert]')?.textContent).toContain(
      'Something went wrong',
    )
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})

describe('deleting', () => {
  async function confirmDelete() {
    await button('Delete').trigger('click')
    await settle()
    await button('Delete resolver').trigger('click')
    await settle()
  }

  it('asks first and does nothing when the user keeps the resolver', async () => {
    const { calls } = mockApi({})
    await open(resolver({ id: 2 }))
    await button('Delete').trigger('click')
    await settle()
    expect(text()).toContain('Delete this resolver?')
    await button('Keep resolver').trigger('click')
    await settle()
    expect(calls).toHaveLength(0)
  })

  it('deletes after confirmation, closes and shows the restart notice', async () => {
    const { calls } = mockApi({
      'DELETE /api/acme-resolvers/2': () => restarted(204),
      'GET /api/acme-resolvers': () => json(200, []),
      'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    })
    await open(resolver({ id: 2 }))
    await confirmDelete()
    expect(calls.some((c) => c.method === 'DELETE' && c.path === '/api/acme-resolvers/2')).toBe(
      true,
    )
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(useNoticesStore().message).toBe('Traefik restarted to apply TLS settings')
  })

  it("lists the hosts' domains when the server refuses (409) and stays open", async () => {
    mockApi({
      'DELETE /api/acme-resolvers/2': () =>
        json(409, {
          error: 'the resolver is used by hosts: a.example.com, b.example.com',
          domains: ['a.example.com', 'b.example.com'],
        }),
    })
    await open(resolver({ id: 2 }))
    await confirmDelete()
    const items = [...document.body.querySelectorAll('[data-testid=blocked-by] li')].map((l) =>
      l.textContent?.trim(),
    )
    expect(items).toEqual(['a.example.com', 'b.example.com'])
    expect(text()).toContain('still used and cannot be deleted')
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})

describe('closing with unsaved input', () => {
  it('asks before discarding', async () => {
    await open(resolver({ id: 1 }))
    await byLabel('Name').setValue('changed')
    await settle()
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    await settle()
    expect(text()).toContain('Discard your changes?')
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})
