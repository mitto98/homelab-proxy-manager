import { afterEach, describe, expect, it } from 'vitest'
import { admin, json, mockApi, mountApp, settle } from '@/test/helpers'
import { defaultEntrypoint, redirectionHost } from '@/test/hosts'

const signedIn = {
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, admin),
  'GET /api/entrypoints': () => json(200, [defaultEntrypoint]),
}

// mountApp attaches to the body; do not let one test's app answer the next one's queries.
afterEach(() => {
  document.body.innerHTML = ''
})

// The sheet renders in a portal, so drive it through the document.
function click(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => (b.textContent?.trim() || b.getAttribute('aria-label')) === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  el.click()
}
function field(label: string): HTMLInputElement {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )!
  return document.getElementById(l.htmlFor) as HTMLInputElement
}
function fill(label: string, value: string) {
  const input = field(label)
  input.value = value
  input.dispatchEvent(new Event('input', { bubbles: true }))
}

describe('RedirectionHostsPage', () => {
  it('is in the sidebar and lists the hosts with their target and code', async () => {
    mockApi({
      ...signedIn,
      'GET /api/redirection-hosts': () =>
        json(200, [redirectionHost({ id: 1, redirectStatusCode: 302 })]),
    })
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    expect(wrapper.find('h1').text()).toBe('Redirection Hosts')
    expect(wrapper.find('nav').text()).toContain('Redirection Hosts')
    expect(wrapper.text()).toContain('old.example.com')
    expect(wrapper.text()).toContain('https://new.example.com/base')
    expect(wrapper.get('[data-testid=status-code]').text()).toBe('302')
    wrapper.unmount()
  })

  it('shows the empty state and an error', async () => {
    mockApi({ ...signedIn, 'GET /api/redirection-hosts': () => json(200, []) })
    const first = await mountApp('/redirection-hosts')
    await settle()
    expect(first.wrapper.text()).toContain('No redirection hosts yet')
    first.wrapper.unmount()

    mockApi({
      ...signedIn,
      'GET /api/redirection-hosts': () => json(500, { error: 'internal error' }),
    })
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    expect(wrapper.get('[role=alert]').text()).toContain('internal error')
    wrapper.unmount()
  })

  it('adds a host with the API defaults and shows it without a reload', async () => {
    let stored: ReturnType<typeof redirectionHost>[] = []
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/redirection-hosts': () => json(200, stored),
      'POST /api/redirection-hosts': (req) => {
        stored = [redirectionHost({ ...(req.body as object), id: 1 } as never)]
        return json(201, stored[0])
      },
    })
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    click('Add Redirection Host')
    await settle()
    expect(document.body.textContent).toContain('Add Redirection Host')
    const domains = field('Domain names')
    domains.value = 'old.example.com'
    domains.dispatchEvent(new Event('input', { bubbles: true }))
    domains.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }),
    )
    fill('Redirect to', 'https://new.example.com/base')
    await settle()
    expect(document.body.querySelector('[data-testid=summary]')!.textContent).toContain(
      'permanent (301) redirect to https://new.example.com/base',
    )
    expect(document.body.textContent).toContain('Unsaved changes')
    click('Save')
    await settle()
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.body).toMatchObject({
      domains: ['old.example.com'],
      redirectTarget: 'https://new.example.com/base',
      redirectStatusCode: 301,
      redirectPreservePath: true,
      forceHttps: false,
    })
    expect(wrapper.text()).toContain('old.example.com')
    expect(document.body.querySelector('[data-slot=sheet-content]')).toBeNull()
    wrapper.unmount()
  })

  it('does not send an invalid target and shows the server error on the field', async () => {
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/redirection-hosts': () => json(200, []),
      'POST /api/redirection-hosts': () =>
        json(400, {
          error: 'the target must not contain a query string (?)',
          field: 'redirectTarget',
        }),
    })
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    click('Add Redirection Host')
    await settle()
    const domains = field('Domain names')
    domains.value = 'old.example.com'
    domains.dispatchEvent(new Event('input', { bubbles: true }))
    domains.dispatchEvent(
      new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }),
    )
    fill('Redirect to', 'new.example.com')
    await settle()
    click('Save')
    await settle()
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
    expect(document.body.textContent).toContain('must start with http')

    fill('Redirect to', 'https://new.example.com/?a=1')
    await settle()
    click('Save')
    await settle()
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(1)
    expect(document.body.textContent).toContain('must not contain a query string')
    expect(document.body.querySelector('[data-slot=sheet-content]')).not.toBeNull()
    wrapper.unmount()
  })

  it('edits and deletes a host', async () => {
    let stored = [redirectionHost({ id: 1 })]
    const { calls } = mockApi({
      ...signedIn,
      'GET /api/redirection-hosts': () => json(200, stored),
      'PUT /api/redirection-hosts/1': (req) => {
        stored = [redirectionHost({ ...(req.body as object), id: 1 } as never)]
        return json(200, stored[0])
      },
      'DELETE /api/redirection-hosts/1': () => {
        stored = []
        return json(204)
      },
    })
    const { wrapper } = await mountApp('/redirection-hosts')
    await settle()
    click('Edit old.example.com')
    await settle()
    expect(document.body.textContent).toContain('Edit Redirection Host')
    expect(field('Redirect to').value).toBe('https://new.example.com/base')
    fill('Redirect to', 'https://other.example.com')
    await settle()
    click('Save')
    await settle()
    expect(calls.find((c) => c.method === 'PUT')!.body).toMatchObject({
      redirectTarget: 'https://other.example.com',
    })
    expect(wrapper.text()).toContain('https://other.example.com')

    click('Edit old.example.com')
    await settle()
    click('Delete')
    await settle()
    click('Delete host')
    await settle()
    expect(calls.filter((c) => c.method === 'DELETE')).toHaveLength(1)
    expect(wrapper.text()).toContain('No redirection hosts yet')
    wrapper.unmount()
  })
})
