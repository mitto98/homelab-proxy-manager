import { VueQueryPlugin } from '@tanstack/vue-query'
import { DOMWrapper, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import HostSheet from './HostSheet.vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import type { AccessList, AcmeResolver, CustomCertificate, Host } from '@/api/client'
import { createQueryClient } from '@/query'
import { json, mockApi as baseMockApi, settle, signedInPinia } from '@/test/helpers'
import { defaultEntrypoint, host } from '@/test/hosts'
import { clearToasts, NETWORK_ERROR_MESSAGE, toasts } from '@/toasts'

const resolvers: AcmeResolver[] = [
  {
    id: 1,
    name: 'production',
    email: 'admin@example.com',
    challenge: 'http',
    useStaging: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
  {
    id: 2,
    name: 'testing',
    email: 'admin@example.com',
    challenge: 'tls',
    useStaging: true,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  },
]

// The form always loads the resolver list; tests that are about something else
// neither see that request in `calls` nor have to mock it.
let resolverList = resolvers
let certificateList: CustomCertificate[] = []
let accessLists: AccessList[] = []
const mockApi = (routes: Parameters<typeof baseMockApi>[0]) =>
  baseMockApi(
    {
      'GET /api/acme-resolvers': () => json(200, resolverList),
      'GET /api/custom-certificates': () => json(200, certificateList),
      'GET /api/access-lists': () => json(200, accessLists),
      'GET /api/entrypoints': () => json(200, [defaultEntrypoint]),
      ...routes,
    },
    {
      quiet: [
        'GET /api/acme-resolvers',
        'GET /api/custom-certificates',
        'GET /api/access-lists',
        'GET /api/entrypoints',
      ],
    },
  )
beforeEach(() => {
  resolverList = resolvers
  certificateList = []
  accessLists = []
  mockApi({})
})

// The sheet and the dialogs render in portals, so look in the whole document.
const dom = (sel: string) => {
  const el = document.body.querySelector(sel)
  if (!el) throw new Error(`nothing matches ${sel}`)
  return new DOMWrapper(el)
}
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
const chips = () =>
  [...document.body.querySelectorAll('[data-slot=sheet-content] [data-reka-collection-item]')].map(
    (e) => e.textContent?.trim(),
  )
const text = () => document.body.textContent ?? ''

let wrapper: ReturnType<typeof mountSheet>
function mountSheet(h: Host | null = null) {
  return mount(HostSheet, {
    props: { open: true, host: h },
    attachTo: document.body,
    global: {
      plugins: [
        signedInPinia(),
        [VueQueryPlugin, { queryClient: createQueryClient() }],
        testRouter(),
      ],
    },
  })
}
// The "no resolver yet" hint links to the Certificates page.
function testRouter() {
  return createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/certificates', component: { template: '<div />' } },
      { path: '/access-lists', component: { template: '<div />' } },
    ],
  })
}
async function open(h: Host | null = null) {
  wrapper = mountSheet(h)
  await settle()
}
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

/** Types a domain the way a user does: text, then a key. */
async function addDomain(value: string, key = 'Enter') {
  const input = byLabel('Domain names')
  await input.setValue(value)
  await input.trigger('keydown', { key })
  await settle()
}
async function press(key: string) {
  document.body.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true }))
  await settle()
}

const created = host({ id: 7, domains: ['app.example.com'] })

describe('opening', () => {
  it('starts a new host with the defaults, nothing to save and no unsaved marker', async () => {
    await open()
    expect(text()).toContain('Add Proxy Host')
    expect(chips()).toEqual([])
    expect((byLabel('Scheme').element as HTMLSelectElement).value).toBe('http')
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('80')
    expect(byLabel('Enabled').attributes('aria-checked')).toBe('true')
    expect(hasButton('Delete')).toBe(false)
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(text()).not.toContain('Unsaved changes')
  })

  it('opens an existing host with its values and a Delete button', async () => {
    await open(
      host({
        id: 3,
        domains: ['nas.example.com', 'files.example.com'],
        upstreamScheme: 'https',
        upstreamHost: 'nas',
        upstreamPort: 5001,
        upstreamSkipTlsVerify: true,
        enabled: false,
      }),
    )
    expect(text()).toContain('Edit Proxy Host')
    expect(chips()).toEqual(['nas.example.com', 'files.example.com'])
    expect((byLabel('Scheme').element as HTMLSelectElement).value).toBe('https')
    expect((byLabel('Upstream host').element as HTMLInputElement).value).toBe('nas')
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('5001')
    expect(byLabel('Skip upstream TLS verification').attributes('aria-checked')).toBe('true')
    expect(byLabel('Enabled').attributes('aria-checked')).toBe('false')
    expect(hasButton('Delete')).toBe(true)
  })

  it('has separated, titled sections', async () => {
    await open()
    const sections = [...document.body.querySelectorAll('section')]
    expect(sections.map((s) => s.querySelector('h3')?.textContent)).toEqual([
      'Details',
      'SSL',
      'Access',
      'What will happen',
    ])
    for (const s of sections) expect(s.className).toContain('border')
  })
})

describe('dirty state', () => {
  it('enables Save and shows the marker once changed, and clears both on reverting', async () => {
    await open(created)
    expect(button('Save').attributes('disabled')).toBeDefined()
    await byLabel('Upstream host').setValue('10.0.0.9')
    await settle()
    expect(button('Save').attributes('disabled')).toBeUndefined()
    expect(text()).toContain('Unsaved changes')
    await byLabel('Upstream host').setValue(created.upstreamHost)
    await settle()
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(text()).not.toContain('Unsaved changes')
  })

  it('counts a changed chip list as dirty and reverting it as clean', async () => {
    await open(created)
    await addDomain('www.example.com')
    expect(button('Save').attributes('disabled')).toBeUndefined()
    await dom('button[aria-label="Remove www.example.com"]').trigger('click')
    await settle()
    expect(button('Save').attributes('disabled')).toBeDefined()
  })
})

describe('domain chips', () => {
  it('adds on Enter, trimmed and lower-cased, and clears the input', async () => {
    await open()
    await addDomain('  App.Example.COM ')
    expect(chips()).toEqual(['app.example.com'])
    expect((byLabel('Domain names').element as HTMLInputElement).value).toBe('')
  })

  it('adds on a comma and on a space', async () => {
    await open()
    const input = byLabel('Domain names')
    for (const [typed, delimiter] of [
      ['a.example.com,', ','],
      ['b.example.com ', ' '],
    ] as const) {
      ;(input.element as HTMLInputElement).value = typed
      await input.trigger('input', { data: delimiter })
      await settle()
    }
    expect(chips()).toEqual(['a.example.com', 'b.example.com'])
  })

  it('adds on blur', async () => {
    await open()
    await byLabel('Domain names').setValue('blur.example.com')
    await byLabel('Domain names').trigger('blur')
    await settle()
    expect(chips()).toEqual(['blur.example.com'])
  })

  it('ignores blank input and refuses duplicates, saying so', async () => {
    await open()
    await addDomain('   ')
    expect(chips()).toEqual([])
    await addDomain('a.example.com')
    await addDomain('A.example.com')
    expect(chips()).toEqual(['a.example.com'])
    expect(text()).toContain('a.example.com is already in the list')
  })

  it('removes a chip with its button', async () => {
    await open(host({ id: 1, domains: ['a.example.com', 'b.example.com'] }))
    await dom('button[aria-label="Remove a.example.com"]').trigger('click')
    await settle()
    expect(chips()).toEqual(['b.example.com'])
  })

  it('keeps the chips accessible: no nested buttons, each remove control named', async () => {
    await open(host({ id: 1, domains: ['a.example.com'] }))
    expect(document.body.querySelectorAll('button button')).toHaveLength(0)
    const remove = dom('button[aria-label="Remove a.example.com"]')
    expect(remove.attributes('aria-labelledby')).toBe(remove.attributes('id'))
  })

  it('has a labelled input reachable from the label', async () => {
    await open()
    expect(byLabel('Domain names').element.tagName).toBe('INPUT')
  })
})

describe('skip upstream TLS verification', () => {
  it('shows only for https and is cleared when switching back to http', async () => {
    await open(created)
    const hasSkip = () => text().includes('Skip upstream TLS verification')
    expect(hasSkip()).toBe(false)
    await byLabel('Scheme').setValue('https')
    await settle()
    expect(hasSkip()).toBe(true)
    await byLabel('Skip upstream TLS verification').trigger('click')
    await settle()
    expect(byLabel('Skip upstream TLS verification').attributes('aria-checked')).toBe('true')
    await byLabel('Scheme').setValue('http')
    await settle()
    expect(hasSkip()).toBe(false)
    await byLabel('Scheme').setValue('https')
    await settle()
    expect(byLabel('Skip upstream TLS verification').attributes('aria-checked')).toBe('false')
  })
})

describe('validation', () => {
  it('shows the messages, sends nothing and keeps the form open', async () => {
    const { calls } = mockApi({})
    await open()
    await byLabel('Port').setValue('')
    await settle()
    await dom('form').trigger('submit')
    await settle()
    expect(text()).toContain('Add at least one domain')
    expect(text()).toContain('Enter the upstream host')
    expect(text()).toContain('The port must be between 1 and 65535')
    expect(calls).toHaveLength(0)
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('rejects an out-of-range or fractional port', async () => {
    mockApi({})
    await open(created)
    for (const [value, message] of [
      ['70000', 'The port must be between 1 and 65535'],
      ['80.5', 'The port must be a whole number'],
    ] as const) {
      await byLabel('Port').setValue(value)
      await dom('form').trigger('submit')
      await settle()
      expect(text()).toContain(message)
    }
  })
})

describe('requests', () => {
  it('creates with the exact payload, defaults included, then closes', async () => {
    const { calls } = mockApi({ 'POST /api/hosts': () => json(201, created) })
    await open()
    await addDomain('App.Example.com')
    await byLabel('Upstream host').setValue('  192.168.1.20 ')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls).toHaveLength(1)
    expect(calls[0]).toMatchObject({
      method: 'POST',
      path: '/api/hosts',
      contentType: 'application/json',
    })
    expect(calls[0]!.body).toEqual({
      domains: ['app.example.com'],
      upstreamScheme: 'http',
      upstreamHost: '192.168.1.20',
      upstreamPort: 80,
      upstreamSkipTlsVerify: false,
      enabled: true,
      acmeResolverId: null,
      customCertificateId: null,
      forceHttps: false,
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
      accessListId: null,
      entrypointIds: [1],
    })
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('updates with the exact payload to the host id', async () => {
    const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
    await open(created)
    await byLabel('Port').setValue('9000')
    await byLabel('Enabled').trigger('click')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls).toHaveLength(1)
    expect(calls[0]!.body).toEqual({
      domains: ['app.example.com'],
      upstreamScheme: 'http',
      upstreamHost: '192.168.1.20',
      upstreamPort: 9000,
      upstreamSkipTlsVerify: false,
      enabled: false,
      acmeResolverId: null,
      customCertificateId: null,
      forceHttps: false,
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
      accessListId: null,
      entrypointIds: [1],
    })
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('does not send skip-verify for an http host that had it on https', async () => {
    const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
    await open({
      ...created,
      upstreamScheme: 'https',
      upstreamPort: 443,
      upstreamSkipTlsVerify: true,
    })
    await byLabel('Scheme').setValue('http')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls[0]!.body).toMatchObject({ upstreamScheme: 'http', upstreamSkipTlsVerify: false })
  })

  it('sends skip-verify for an https host', async () => {
    const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
    await open({ ...created, upstreamScheme: 'https', upstreamPort: 443 })
    await byLabel('Skip upstream TLS verification').trigger('click')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls[0]!.body).toMatchObject({ upstreamScheme: 'https', upstreamSkipTlsVerify: true })
  })

  it('disables Save and Cancel while a save is running', async () => {
    let release!: () => void
    const gate = new Promise<void>((r) => (release = r))
    mockApi({
      'PUT /api/hosts/7': async () => {
        await gate
        return json(200, created)
      },
    })
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(button('Cancel').attributes('disabled')).toBeDefined()
    release()
    await settle()
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})

describe('server errors', () => {
  async function saveChange(route: string, response: () => Response) {
    mockApi({ [route]: response })
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    await button('Save').trigger('click')
    await settle()
  }
  const messageOf = (label: string) => {
    const id = byLabel(label).attributes('aria-describedby') ?? ''
    return id
      .split(' ')
      .map((i) => document.getElementById(i)?.textContent?.trim() ?? '')
      .join(' ')
      .trim()
  }

  it('shows a 400 on the field it names and keeps the input', async () => {
    await saveChange('PUT /api/hosts/7', () =>
      json(400, { error: 'upstream port must be between 1 and 65535', field: 'upstreamPort' }),
    )
    expect(messageOf('Port')).toBe('upstream port must be between 1 and 65535')
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('9000')
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('shows a 400 about the domains under the chip input', async () => {
    await saveChange('PUT /api/hosts/7', () =>
      json(400, { error: '"-x-" is not a valid domain name', field: 'domains' }),
    )
    expect(messageOf('Domain names')).toBe('"-x-" is not a valid domain name')
    expect(messageOf('Upstream host')).toBe('')
  })

  it('shows a 409 on the domains field', async () => {
    await saveChange('PUT /api/hosts/7', () =>
      json(409, {
        error: 'domain "app.example.com" is already used by another host',
        field: 'domains',
      }),
    )
    expect(messageOf('Domain names')).toBe(
      'domain "app.example.com" is already used by another host',
    )
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(chips()).toEqual(['app.example.com'])
  })

  it('shows a 409 on the domains field even without a field name', async () => {
    await saveChange('PUT /api/hosts/7', () => json(409, { error: 'domain taken' }))
    expect(messageOf('Domain names')).toBe('domain taken')
  })

  it('shows a network failure as a toast, keeping input and the open form', async () => {
    clearToasts()
    await saveChange('PUT /api/hosts/7', () => {
      throw new TypeError('Failed to fetch')
    })
    expect(toasts.value.map((t) => [t.kind, t.text])).toEqual([['error', NETWORK_ERROR_MESSAGE]])
    expect(document.body.querySelector('[role=alert]')).toBeNull()
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('9000')
    expect(wrapper.emitted('close')).toBeUndefined()
    // Save is available again, so the user can retry without retyping.
    expect(button('Save').attributes('disabled')).toBeUndefined()
    clearToasts()
  })

  it('shows a generic message in the form for an unexpected error, keeping input', async () => {
    await saveChange('PUT /api/hosts/7', () => json(500, { error: 'internal error' }))
    expect(dom('[role=alert]').text()).toBe('Something went wrong. Try again.')
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('9000')
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(button('Save').attributes('disabled')).toBeUndefined()
  })
})

describe('closing', () => {
  it('Cancel discards without asking', async () => {
    const { calls } = mockApi({})
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    await button('Cancel').trigger('click')
    await settle()
    expect(wrapper.emitted('close')).toHaveLength(1)
    expect(calls).toHaveLength(0)
    expect(text()).not.toContain('Discard your changes?')
  })

  it('Esc closes a clean form straight away', async () => {
    await open(created)
    await press('Escape')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('Esc on a dirty form asks first; keeping the form open loses nothing', async () => {
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    await press('Escape')
    expect(text()).toContain('Discard your changes?')
    expect(wrapper.emitted('close')).toBeUndefined()
    await button('Keep editing').trigger('click')
    await settle()
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(text()).not.toContain('Discard your changes?')
    expect((byLabel('Port').element as HTMLInputElement).value).toBe('9000')
  })

  it('confirming the discard closes the sheet', async () => {
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    await press('Escape')
    await button('Discard').trigger('click')
    await settle()
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('a click on the overlay on a dirty form asks first', async () => {
    await open(created)
    await byLabel('Port').setValue('9000')
    await settle()
    dom('[data-slot=sheet-overlay]').element.dispatchEvent(
      new MouseEvent('pointerdown', { bubbles: true }),
    )
    await settle()
    expect(text()).toContain('Discard your changes?')
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})

describe('delete', () => {
  it('asks for confirmation, then deletes and closes', async () => {
    const { calls } = mockApi({ 'DELETE /api/hosts/7': () => json(204) })
    await open(created)
    await button('Delete').trigger('click')
    await settle()
    expect(text()).toContain('Delete this proxy host?')
    expect(calls).toHaveLength(0)
    await button('Delete host').trigger('click')
    await settle()
    expect(calls).toHaveLength(1)
    expect(calls[0]).toMatchObject({
      method: 'DELETE',
      path: '/api/hosts/7',
      contentType: 'application/json',
    })
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('does nothing when the confirmation is declined', async () => {
    const { calls } = mockApi({})
    await open(created)
    await button('Delete').trigger('click')
    await settle()
    await button('Keep host').trigger('click')
    await settle()
    expect(calls).toHaveLength(0)
    expect(wrapper.emitted('close')).toBeUndefined()
    expect(text()).not.toContain('Delete this proxy host?')
  })

  it('shows a failure inside the form and stays open', async () => {
    mockApi({ 'DELETE /api/hosts/7': () => json(404, { error: 'host not found' }) })
    await open(created)
    await button('Delete').trigger('click')
    await settle()
    await button('Delete host').trigger('click')
    await settle()
    expect(dom('[role=alert]').text()).toBe('host not found')
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})

describe('what will happen', () => {
  const summary = () =>
    [...document.body.querySelectorAll('[data-testid=summary] li')].map((l) => l.textContent)

  it('follows the form as it changes', async () => {
    await open()
    expect(summary()).toEqual([
      'Add a domain name and an upstream host to see where requests will go',
    ])
    await addDomain('app.example.com')
    await byLabel('Upstream host').setValue('192.168.1.20')
    await settle()
    expect(summary()).toEqual([
      'Requests for app.example.com are forwarded to http://192.168.1.20:80',
    ])
    await addDomain('www.example.com')
    await byLabel('Port').setValue('8080')
    await byLabel('Scheme').setValue('https')
    await settle()
    await byLabel('Skip upstream TLS verification').trigger('click')
    await byLabel('Enabled').trigger('click')
    await settle()
    expect(summary()).toEqual([
      'This host is disabled: Traefik does not route its domains',
      'Once enabled, requests for app.example.com and www.example.com will be forwarded to https://192.168.1.20:8080',
      'Certificate errors from this upstream are ignored',
    ])
  })
})

describe('SSL section', () => {
  const certificate = () => byLabel('Certificate').element as HTMLSelectElement
  const on = (label: string) => byLabel(label).attributes('aria-checked') === 'true'
  const disabled = (label: string) => byLabel(label).attributes('disabled') !== undefined
  const summary = () => dom('[data-testid=summary]').text()
  async function pick(value: string) {
    await byLabel('Certificate').setValue(value)
    await settle()
  }

  it('offers None and the resolvers with name and challenge', async () => {
    await open()
    expect([...certificate().options].map((o) => [o.value, o.textContent?.trim()])).toEqual([
      ['', 'None'],
      ['acme:1', 'production (HTTP-01)'],
      ['acme:2', 'testing (TLS-ALPN-01, staging)'],
    ])
    expect(certificate().value).toBe('')
    expect(text()).not.toContain('There is no ACME resolver or custom certificate yet')
  })

  it('keeps the three options off and disabled until a certificate is chosen', async () => {
    await open()
    for (const label of ['Force HTTPS', 'HSTS', 'Include subdomains']) {
      expect(disabled(label), label).toBe(true)
      expect(on(label), label).toBe(false)
    }
    expect(text()).toContain('Force HTTPS and HSTS need a certificate')
    await pick('acme:1')
    expect(disabled('Force HTTPS')).toBe(false)
    expect(disabled('HSTS')).toBe(false)
    // Subdomains also wait for HSTS.
    expect(disabled('Include subdomains')).toBe(true)
    await byLabel('HSTS').trigger('click')
    await settle()
    expect(disabled('Include subdomains')).toBe(false)
  })

  it('describes each option, tied to its switch', async () => {
    await open()
    const description = (label: string) =>
      document.getElementById(byLabel(label).attributes('aria-describedby')!)?.textContent
    expect(description('Force HTTPS')).toContain('Redirects every HTTP request')
    expect(description('HSTS')).toContain('for one year')
    expect(description('Include subdomains')).toContain('every subdomain')
  })

  it('clears every option when the certificate is set back to None', async () => {
    await open(
      host({
        id: 7,
        acmeResolverId: 1,
        forceHttps: true,
        hstsEnabled: true,
        hstsIncludeSubdomains: true,
      }),
    )
    expect(certificate().value).toBe('acme:1')
    expect(['Force HTTPS', 'HSTS', 'Include subdomains'].map(on)).toEqual([true, true, true])
    await pick('')
    expect(['Force HTTPS', 'HSTS', 'Include subdomains'].map(on)).toEqual([false, false, false])
    expect(['Force HTTPS', 'HSTS', 'Include subdomains'].map(disabled)).toEqual([true, true, true])
  })

  it('says that changing the resolver keeps the issued certificate', async () => {
    const note = () => document.body.querySelector('[data-testid=certificate-kept]')
    await open(host({ id: 7, acmeResolverId: 1 }))
    expect(note()).toBeNull()
    await pick('acme:2')
    expect(note()?.textContent).toContain('until you delete it in the Issued tab')
    await pick('acme:1')
    expect(note()).toBeNull()
    await pick('')
    expect(note()).toBeNull()
  })

  it('turning HSTS off turns subdomains off', async () => {
    await open(host({ id: 7, acmeResolverId: 1, hstsEnabled: true, hstsIncludeSubdomains: true }))
    await byLabel('HSTS').trigger('click')
    await settle()
    expect(on('HSTS')).toBe(false)
    expect(on('Include subdomains')).toBe(false)
  })

  it('shows a hint with a link to the Certificates page when there are no resolvers', async () => {
    resolverList = []
    await open()
    const hint = dom('[data-testid=no-resolvers]')
    expect(hint.text()).toContain('There is no ACME resolver or custom certificate yet')
    expect(hint.get('a').attributes('href')).toBe('/certificates')
    expect([...certificate().options].map((o) => o.value)).toEqual([''])
  })

  it('updates the summary live', async () => {
    await open(created)
    expect(summary()).not.toContain('certificate')
    await pick('acme:2')
    expect(summary()).toContain("A certificate is issued by testing (Let's Encrypt staging)")
    expect(summary()).toContain('Requests on HTTP are still forwarded')
    await byLabel('Force HTTPS').trigger('click')
    await byLabel('HSTS').trigger('click')
    await settle()
    await byLabel('Include subdomains').trigger('click')
    await settle()
    expect(summary()).toContain('Requests on HTTP are redirected to HTTPS')
    expect(summary()).toContain(
      'Browsers are told to use HTTPS only for one year, including subdomains',
    )
  })

  it('saves the certificate and options with the exact payload', async () => {
    const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
    await open(created)
    await pick('acme:1')
    await byLabel('Force HTTPS').trigger('click')
    await byLabel('HSTS').trigger('click')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls).toHaveLength(1)
    expect(calls[0]!.body).toEqual({
      domains: ['app.example.com'],
      upstreamScheme: 'http',
      upstreamHost: '192.168.1.20',
      upstreamPort: 8080,
      upstreamSkipTlsVerify: false,
      enabled: true,
      acmeResolverId: 1,
      customCertificateId: null,
      forceHttps: true,
      hstsEnabled: true,
      hstsIncludeSubdomains: false,
      accessListId: null,
      entrypointIds: [1],
    })
  })

  it('shows a 400 about the resolver on the certificate select', async () => {
    mockApi({
      'PUT /api/hosts/7': () =>
        json(400, { error: 'certificate resolver 1 does not exist', field: 'acmeResolverId' }),
    })
    await open(created)
    await pick('acme:1')
    await button('Save').trigger('click')
    await settle()
    const id = byLabel('Certificate').attributes('aria-describedby') ?? ''
    const message = id
      .split(' ')
      .map((i) => document.getElementById(i)?.textContent?.trim() ?? '')
      .join(' ')
    expect(message).toContain('certificate resolver 1 does not exist')
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('keeps a host whose resolver is not in the list selected', async () => {
    resolverList = []
    await open(host({ id: 7, acmeResolverId: 9 }))
    expect(certificate().value).toBe('acme:9')
  })

  describe('custom certificates', () => {
    const farFuture = new Date(Date.now() + 200 * 86_400_000).toISOString()
    const wild: CustomCertificate = {
      id: 5,
      name: 'wildcard',
      domains: ['*.example.com'],
      certificatePem: 'PEM',
      notAfter: farFuture,
      createdAt: '2026-01-01T00:00:00Z',
      updatedAt: '2026-01-01T00:00:00Z',
    }
    beforeEach(() => {
      certificateList = [wild]
    })

    it('lists them in their own group next to the resolvers', async () => {
      await open()
      const groups = [...document.body.querySelectorAll('optgroup')].map((g) => [
        g.label,
        [...g.querySelectorAll('option')].map((o) => o.value),
      ])
      expect(groups).toEqual([
        ['ACME resolvers', ['acme:1', 'acme:2']],
        ['Custom certificates', ['custom:5']],
      ])
      expect(certificate().selectedOptions[0]?.value).toBe('')
    })

    it('choosing one enables the options, clears the resolver and sends the exact payload', async () => {
      const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
      await open(host({ ...created, acmeResolverId: 1 }))
      await pick('custom:5')
      expect(certificate().value).toBe('custom:5')
      expect(disabled('Force HTTPS')).toBe(false)
      expect(summary()).toContain('The uploaded certificate wildcard is served')
      expect(summary()).toContain('not renewed automatically')
      await byLabel('Force HTTPS').trigger('click')
      await settle()
      await button('Save').trigger('click')
      await settle()
      expect(calls[0]!.body).toMatchObject({
        acmeResolverId: null,
        customCertificateId: 5,
        forceHttps: true,
      })
    })

    it('switching to a resolver clears the custom certificate', async () => {
      await open(host({ id: 7, customCertificateId: 5 }))
      expect(certificate().value).toBe('custom:5')
      await pick('acme:2')
      expect(certificate().value).toBe('acme:2')
    })

    it('None clears the options of a custom certificate too', async () => {
      await open(host({ id: 7, customCertificateId: 5, forceHttps: true }))
      expect(on('Force HTTPS')).toBe(true)
      await pick('')
      expect(on('Force HTTPS')).toBe(false)
      expect(disabled('Force HTTPS')).toBe(true)
    })

    it('shows an uncovered-domain 400 on the form and keeps it open', async () => {
      mockApi({
        'PUT /api/hosts/7': () =>
          json(400, {
            error:
              'domain "other.org" is not covered by certificate "wildcard", which covers *.example.com',
            field: 'customCertificateId',
          }),
      })
      await open(created)
      await pick('custom:5')
      await button('Save').trigger('click')
      await settle()
      expect(text()).toContain('other.org" is not covered by certificate')
      expect(wrapper.emitted('close')).toBeUndefined()
    })

    it('keeps a host whose certificate is not in the list selected', async () => {
      certificateList = []
      await open(host({ id: 7, customCertificateId: 9 }))
      expect(certificate().value).toBe('custom:9')
    })
  })
})

describe('Access section', () => {
  const list = (over: Partial<AccessList> & { id: number; name: string }): AccessList => ({
    users: [],
    rules: [],
    hostCount: 0,
    ...over,
  })
  const family = list({
    id: 4,
    name: 'Family',
    users: [{ username: 'alice' }],
    rules: ['192.168.0.0/16'],
  })
  const empty = list({ id: 5, name: 'Open' })
  const select = () => byLabel('Access List').element as HTMLSelectElement
  const summary = () => dom('[data-testid=summary]').text()

  it('offers None and the lists, and sends the chosen one', async () => {
    accessLists = [family, empty]
    const { calls } = mockApi({ 'POST /api/hosts': () => json(201, created) })
    await open()
    expect([...select().options].map((o) => o.textContent?.trim())).toEqual([
      'None (open to everyone)',
      'Family',
      'Open',
    ])
    await addDomain('app.example.com')
    await byLabel('Upstream host').setValue('10.0.0.1')
    await byLabel('Access List').setValue('4')
    await settle()
    expect(summary()).toContain('Requests must come from 192.168.0.0/16 and sign in')
    await button('Save').trigger('click')
    await settle()
    expect(calls).toHaveLength(1)
    expect(calls[0]!.body).toMatchObject({ accessListId: 4 })
  })

  it('selects the list of an existing host and can release it', async () => {
    accessLists = [family]
    const { calls } = mockApi({ 'PUT /api/hosts/7': () => json(200, created) })
    await open(host({ id: 7, accessListId: 4 }))
    expect(select().value).toBe('4')
    await byLabel('Access List').setValue('')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls[0]!.body).toMatchObject({ accessListId: null })
  })

  it('warns that an empty list restricts nothing', async () => {
    accessLists = [empty]
    await open()
    expect(document.body.querySelector('[data-testid=empty-list-warning]')).toBeNull()
    await byLabel('Access List').setValue('5')
    await settle()
    expect(dom('[data-testid=empty-list-warning]').text()).toContain('No restriction active')
    expect(summary()).toContain('No restriction active')
  })

  it('points to the Access Lists page when there is none', async () => {
    await open()
    expect(dom('[data-testid=no-lists]').text()).toContain('Create one on the Access Lists page')
  })

  it('shows a 400 about the list on the select', async () => {
    mockApi({
      'PUT /api/hosts/7': () =>
        json(400, { error: 'access list 9 does not exist', field: 'accessListId' }),
    })
    await open(host({ id: 7, accessListId: 9 }))
    expect(select().value).toBe('9') // an unlisted id stays selected
    await byLabel('Enabled').trigger('click')
    await button('Save').trigger('click')
    await settle()
    const id = byLabel('Access List').attributes('aria-describedby') ?? ''
    const message = id
      .split(' ')
      .map((i) => document.getElementById(i)?.textContent?.trim() ?? '')
      .join(' ')
    expect(message).toContain('access list 9 does not exist')
  })
})

describe('wildcard domains', () => {
  const certificate = () => byLabel('Certificate').element as HTMLSelectElement
  const options = () => [...certificate().options].map((o) => o.value)
  const dnsResolver: AcmeResolver = { ...resolvers[0]!, id: 3, name: 'wild', challenge: 'dns' }
  beforeEach(() => {
    resolverList = [...resolvers, dnsResolver]
  })

  it('offers every resolver until a wildcard is added, then only DNS resolvers', async () => {
    await open()
    await addDomain('app.example.com')
    expect(options()).toEqual(['', 'acme:1', 'acme:2', 'acme:3'])
    expect(document.body.querySelector('[data-testid=wildcard-note]')).toBeNull()

    await addDomain('*.example.com')
    expect(options()).toEqual(['', 'acme:3'])
    expect(text()).toContain('needs an ACME resolver that uses the DNS-01 challenge')
  })

  it('hides custom certificates while a wildcard is present', async () => {
    certificateList = [
      {
        id: 5,
        name: 'wildcard',
        domains: ['*.example.com'],
        notAfter: '2099-01-01T00:00:00Z',
      } as CustomCertificate,
    ]
    await open()
    expect(document.body.querySelectorAll('optgroup')).toHaveLength(2)
    await addDomain('*.example.com')
    expect([...document.body.querySelectorAll('optgroup')].map((g) => g.label)).toEqual([
      'ACME resolvers',
    ])
  })

  it('suggests the apex, adds it only on request, and stops suggesting once listed', async () => {
    await open()
    await addDomain('*.example.com')
    const hint = () => document.body.querySelector('[data-testid=apex-suggestion]')?.textContent
    expect(hint()).toContain('*.example.com does not cover example.com')
    expect(chips()).toEqual(['*.example.com'])
    await button('Also add example.com').trigger('click')
    await settle()
    expect(chips()).toEqual(['*.example.com', 'example.com'])
    expect(hint()).toBeUndefined()
  })

  it('warns, in red, when the chosen resolver does not use the DNS challenge', async () => {
    await open(host({ ...created, acmeResolverId: 1 }))
    await addDomain('*.example.com')
    // The chosen resolver stays listed so the select does not blank silently.
    expect(options()).toContain('acme:1')
    expect(document.body.querySelector('[data-testid=wildcard-note]')?.className).toContain(
      'text-destructive',
    )
  })

  it('points to the Certificates page when there is no DNS resolver', async () => {
    resolverList = resolvers
    await open()
    await addDomain('*.example.com')
    expect(document.body.querySelector('[data-testid=wildcard-note] a')?.getAttribute('href')).toBe(
      '/certificates',
    )
  })

  it('sends the wildcard, the apex and the DNS resolver, and shows a 400 on the domains', async () => {
    const { calls } = mockApi({
      'POST /api/hosts': () => json(400, { error: 'wildcard refused', field: 'domains' }),
    })
    await open()
    await addDomain('*.example.com')
    await addDomain('example.com')
    await byLabel('Upstream host').setValue('nas')
    await byLabel('Certificate').setValue('acme:3')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls[0]!.body).toMatchObject({
      domains: ['*.example.com', 'example.com'],
      acmeResolverId: 3,
      customCertificateId: null,
    })
    expect(text()).toContain('wildcard refused')
  })
})
