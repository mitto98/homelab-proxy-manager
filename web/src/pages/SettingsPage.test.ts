import { afterEach, describe, expect, it, vi } from 'vitest'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const signedIn = (user: typeof admin | typeof viewer = admin) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
})
// Every Settings page load also reads the log settings (SettingsPage.logs.test.ts).
const providers = {
  'GET /api/dns-providers': () => json(200, { providers: ['cloudflare', 'namecheap', 'route53'] }),
  'GET /api/settings/logs': () => json(200, { traefikLogLevel: 'ERROR', accessLog: false }),
}
const noDns = { provider: '', variables: [], credentialsUnreadable: false }

afterEach(() => {
  document.body.innerHTML = ''
})

function field(label: string): HTMLInputElement | HTMLSelectElement {
  const l = [...document.body.querySelectorAll('label')].find(
    (x) => x.textContent?.trim() === label,
  )
  if (!l) throw new Error(`no label ${label}`)
  return document.getElementById(l.htmlFor) as HTMLInputElement | HTMLSelectElement
}
function fill(el: HTMLInputElement | HTMLSelectElement, value: string) {
  el.value = value
  el.dispatchEvent(
    new Event(el instanceof HTMLSelectElement ? 'change' : 'input', { bubbles: true }),
  )
}
function button(text: string) {
  const el = [...document.body.querySelectorAll('button')].find(
    (b) => b.textContent?.trim() === text,
  )
  if (!el) throw new Error(`no button ${text}`)
  return el
}

describe('Settings page', () => {
  it('is in the sidebar for admins and viewers', async () => {
    for (const user of [admin, viewer]) {
      mockApi({
        ...signedIn(user),
        ...providers,
        'GET /api/hosts': () => json(200, []),
        'GET /api/settings/dns': () => json(200, noDns),
      })
      const { wrapper } = await mountApp('/hosts')
      expect(wrapper.get('nav a[href="/settings"]').text()).toBe('Settings')
      document.body.innerHTML = ''
    }
  })

  it('is read-only for a viewer: fields disabled, no Save', async () => {
    mockApi({
      ...signedIn(viewer),
      ...providers,
      'GET /api/settings/dns': () =>
        json(200, {
          provider: 'cloudflare',
          variables: [{ name: 'CF_DNS_API_TOKEN', set: true }],
          credentialsUnreadable: false,
        }),
    })
    await mountApp('/settings')
    expect(field('Provider').matches(':disabled')).toBe(true)
    expect(document.body.querySelector('input[type=password]')?.matches(':disabled')).toBe(true)
    expect(document.body.textContent).not.toContain('Save')
  })

  it('saves a Cloudflare preset, sends the typed value once, and shows no value afterwards', async () => {
    let current: unknown = noDns
    const { calls } = mockApi({
      ...signedIn(),
      ...providers,
      'GET /api/settings/dns': () => json(200, current),
      'PUT /api/settings/dns': () => {
        current = {
          provider: 'cloudflare',
          variables: [{ name: 'CF_DNS_API_TOKEN', set: true }],
          credentialsUnreadable: false,
        }
        return new Response(JSON.stringify(current), {
          status: 200,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'true' },
        })
      },
    })
    const { wrapper } = await mountApp('/settings')
    await settle()
    expect(wrapper.get('h1').text()).toBe('Settings')
    expect(wrapper.get('h3').text()).toBe('DNS challenge provider')
    expect(button('Save').disabled).toBe(true)

    fill(field('Provider'), 'cloudflare')
    await settle()
    // The preset shows its variables by name; the optional one says so.
    const labels = [...document.body.querySelectorAll('label')].map((l) =>
      l.textContent?.replace(/\s+/g, ' ').trim(),
    )
    expect(labels).toContain('CF_DNS_API_TOKEN')
    expect(labels).toContain('CF_ZONE_API_TOKEN (optional)')
    const token = field('CF_DNS_API_TOKEN')
    expect(token.type).toBe('password')

    // A required value is asked for before anything is sent.
    button('Save').click()
    await settle()
    expect(document.body.textContent).toContain('Enter a value for CF_DNS_API_TOKEN')
    expect(calls.filter((c) => c.method === 'PUT')).toHaveLength(0)

    fill(token, 'super-secret')
    await settle()
    button('Save').click()
    await settle()
    const put = calls.find((c) => c.method === 'PUT')!
    expect(put.body).toEqual({
      provider: 'cloudflare',
      variables: [{ name: 'CF_DNS_API_TOKEN', value: 'super-secret' }],
    })
    expect(document.querySelector('[data-testid=notice]')?.textContent).toContain(
      'Traefik restarted',
    )

    // After the save the field is empty and only "set" shows: the value is gone from the page.
    expect(field('CF_DNS_API_TOKEN').value).toBe('')
    expect(document.body.textContent).toContain('set')
    expect(document.body.innerHTML).not.toContain('super-secret')
    expect(document.body.textContent).toContain('DNS provider saved')
  })

  it('keeps a stored value when its field is left empty', async () => {
    const { calls } = mockApi({
      ...signedIn(),
      ...providers,
      'GET /api/settings/dns': () =>
        json(200, {
          provider: 'cloudflare',
          variables: [{ name: 'CF_DNS_API_TOKEN', set: true }],
          credentialsUnreadable: false,
        }),
      'PUT /api/settings/dns': () => json(200, noDns),
    })
    await mountApp('/settings')
    await settle()
    expect(field('Provider').value).toBe('cloudflare')
    expect((field('CF_DNS_API_TOKEN') as HTMLInputElement).placeholder).toContain(
      'Leave empty to keep',
    )
    // Add the optional zone token only.
    fill(field('CF_ZONE_API_TOKEN (optional)'), 'zone')
    await settle()
    button('Save').click()
    await settle()
    expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({
      provider: 'cloudflare',
      variables: [{ name: 'CF_DNS_API_TOKEN' }, { name: 'CF_ZONE_API_TOKEN', value: 'zone' }],
    })
  })

  it('takes a provider name and manual variables for Other, and shows a server refusal', async () => {
    const { calls } = mockApi({
      ...signedIn(),
      ...providers,
      'GET /api/settings/dns': () => json(200, noDns),
      'PUT /api/settings/dns': () =>
        json(400, { error: 'the variable PATH may not be set here', field: 'variables' }),
    })
    await mountApp('/settings')
    await settle()
    fill(field('Provider'), 'other')
    await settle()
    expect(document.body.querySelector('datalist option[value=namecheap]')).not.toBeNull()
    fill(field('Provider name'), 'namecheap')
    button('Add variable').click()
    await settle()
    const [name, value] = [
      document.body.querySelector<HTMLInputElement>('input[aria-label="Variable name"]')!,
      document.body.querySelector<HTMLInputElement>(
        '[data-testid=dns-variable] input[type=password]',
      )!,
    ]
    fill(name, 'PATH')
    fill(value, '/tmp')
    await settle()
    button('Save').click()
    await settle()
    expect(calls.find((c) => c.method === 'PUT')!.body).toEqual({
      provider: 'namecheap',
      variables: [{ name: 'PATH', value: '/tmp' }],
    })
    expect(document.body.querySelector('[role=alert]')?.textContent).toContain(
      'PATH may not be set here',
    )
  })

  it('warns when the stored credentials cannot be read', async () => {
    mockApi({
      ...signedIn(),
      ...providers,
      'GET /api/settings/dns': () =>
        json(200, { provider: 'hetzner', variables: [], credentialsUnreadable: true }),
    })
    await mountApp('/settings')
    await settle()
    expect(document.body.querySelector('[role=alert]')?.textContent).toContain('Enter them again')
    expect(field('Provider').value).toBe('hetzner')
    await vi.waitFor(() => expect(document.body.textContent).toContain('HETZNER_API_TOKEN'))
  })
})
