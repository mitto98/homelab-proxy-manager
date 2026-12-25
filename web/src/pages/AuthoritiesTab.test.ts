import { afterEach, describe, expect, it } from 'vitest'
import type { CertificateAuthority } from '@/api/client'
import { admin, json, mockApi, mountApp, settle, viewer } from '@/test/helpers'

const signedIn = (user: typeof admin | typeof viewer) => ({
  'GET /api/status': () => json(200, { setupRequired: false, version: 'test' }),
  'GET /api/auth/me': () => json(200, user),
  'GET /api/acme-resolvers': () => json(200, []),
  'GET /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
})

function authority(over: Partial<CertificateAuthority> & { id: number }): CertificateAuthority {
  return {
    name: 'Home CA',
    subject: 'Home Lab Root CA',
    certificatePem: '-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n',
    notAfter: '2099-01-01T00:00:00Z',
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  }
}

afterEach(() => {
  document.body.innerHTML = ''
})

async function openTab(
  user: typeof admin | typeof viewer,
  list: CertificateAuthority[],
  extra = {},
) {
  const { calls } = mockApi({
    ...signedIn(user),
    'GET /api/certificate-authorities': () => json(200, list),
    ...extra,
  })
  const { wrapper } = await mountApp('/certificates')
  await settle()
  const tab = wrapper.findAll('[role=tab]').find((t) => t.text() === 'Authorities')!
  expect(tab).toBeDefined()
  await tab.trigger('mousedown')
  await tab.trigger('click')
  await settle()
  return { wrapper, calls }
}

// The last match: a dialog renders after the page it opened from.
function button(text: string) {
  return [...document.body.querySelectorAll('button')]
    .reverse()
    .find((b) => b.textContent?.trim() === text)
}

describe('Authorities tab', () => {
  it('lists authorities with a download link to the public certificate', async () => {
    const { wrapper } = await openTab(admin, [authority({ id: 3 })])
    const row = wrapper.get('[data-testid=authority-row-3]')
    expect(row.text()).toContain('Home CA')
    expect(row.text()).toContain('Home Lab Root CA')
    expect(row.get('a').attributes('href')).toBe('/api/certificate-authorities/3/certificate')
  })

  it('shows the empty state and the create and upload buttons to an admin', async () => {
    const { wrapper } = await openTab(admin, [])
    expect(wrapper.text()).toContain('No certificate authorities yet')
    expect(button('Create CA')).toBeDefined()
    expect(button('Upload CA')).toBeDefined()
  })

  it('is read-only for a viewer, who can still download', async () => {
    const { wrapper } = await openTab(viewer, [authority({ id: 1 })])
    expect(button('Create CA')).toBeUndefined()
    expect(button('Upload CA')).toBeUndefined()
    const row = wrapper.get('[data-testid=authority-row-1]')
    const actions = row.findAll('a, button').map((el) => el.attributes('aria-label'))
    expect(actions).toEqual(['Download the certificate of Home CA'])
  })

  it('creates an authority from the dialog', async () => {
    const stored: CertificateAuthority[] = []
    const { calls } = await openTab(admin, stored, {
      'POST /api/certificate-authorities/generate': (req: { body: unknown }) => {
        const a = authority({ id: 1, ...(req.body as object) })
        stored.push(a)
        return new Response(JSON.stringify(a), {
          status: 201,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'false' },
        })
      },
    })
    button('Create CA')!.click()
    await settle()
    const fill = (label: string, value: string) => {
      const l = [...document.body.querySelectorAll('label')].find(
        (x) => x.textContent?.trim() === label,
      )!
      const el = document.getElementById(l.htmlFor) as HTMLInputElement
      el.value = value
      el.dispatchEvent(new Event('input', { bubbles: true }))
    }
    fill('Name', 'Home CA')
    fill('Common name', 'Home Lab Root CA')
    button('Create CA')!.click()
    await settle()
    await settle()
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.path).toContain('/api/certificate-authorities/generate')
    expect(post.body).toMatchObject({
      name: 'Home CA',
      commonName: 'Home Lab Root CA',
      validityYears: 10,
    })
  })
})
