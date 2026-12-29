import { VueQueryPlugin } from '@tanstack/vue-query'
import { DOMWrapper, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { h, type Component } from 'vue'
import IssueCertificateForm from './IssueCertificateForm.vue'
import ReissueForm from './ReissueForm.vue'
import type { CertificateAuthority, CustomCertificate } from '@/api/client'
import { Dialog, DialogContent } from '@/components/ui/dialog'
import { createQueryClient } from '@/query'
import { json, mockApi, settle, signedInPinia } from '@/test/helpers'

const authority: CertificateAuthority = {
  id: 7,
  name: 'Home CA',
  subject: 'Home Lab Root CA',
  certificatePem: '-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n',
  notAfter: '2099-01-01T00:00:00Z',
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
}

const issued: CustomCertificate = {
  id: 3,
  name: 'nas',
  domains: ['nas.home.lan', '10.0.0.12'],
  certificatePem: '-----BEGIN CERTIFICATE-----\nBBBB\n-----END CERTIFICATE-----\n',
  notAfter: '2099-01-01T00:00:00Z',
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
}

let wrapper: ReturnType<typeof mount> | undefined
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  document.body.innerHTML = ''
})

// Both forms are dialog content and render in a portal: look in the document.
async function openInDialog(form: Component, props: Record<string, unknown>) {
  wrapper = mount(
    {
      render: () =>
        h(Dialog, { open: true }, { default: () => h(DialogContent, () => h(form, props)) }),
    },
    {
      attachTo: document.body,
      global: {
        plugins: [signedInPinia(), [VueQueryPlugin, { queryClient: createQueryClient() }]],
      },
    },
  )
  await settle()
}
const openIssue = () => openInDialog(IssueCertificateForm, { authority })

const find = <T extends Element>(selector: string) => {
  const el = document.body.querySelector<T>(selector)
  if (!el) throw new Error(`nothing matches ${selector}`)
  return el
}
const domainsField = () => find<HTMLTextAreaElement>('textarea')
const nameField = () => find<HTMLInputElement>('input[type=text]')
const squash = (s: string | null | undefined) => (s ?? '').replace(/\s+/g, ' ').trim()
const description = () => {
  const id = find('[role=dialog]').getAttribute('aria-describedby')
  return squash(id ? document.getElementById(id)?.textContent : undefined)
}
// The text the field points at: when it is invalid, this includes its error.
const fieldNotes = () =>
  squash(
    (domainsField().getAttribute('aria-describedby') ?? '')
      .split(' ')
      .map((id) => document.getElementById(id)?.textContent ?? '')
      .join(' '),
  )

async function submit(domains: string) {
  await new DOMWrapper(nameField()).setValue('nas')
  await new DOMWrapper(domainsField()).setValue(domains)
  await settle()
  find<HTMLButtonElement>('button[type=submit]').click()
  await settle()
  await settle()
}

const lists = {
  'GET /api/custom-certificates': () => json(200, []),
  'GET /api/hosts': () => json(200, []),
}
const issueRoute = 'POST /api/certificate-authorities/7/issue'

describe('issue certificate form', () => {
  it('labels the field "Domains or IP addresses"', async () => {
    await openIssue()
    const label = find<HTMLLabelElement>(`label[for="${domainsField().id}"]`)
    expect(squash(label.textContent)).toBe('Domains or IP addresses')
  })

  it('shows a name, a wildcard and an IP address as the placeholder, one per line', async () => {
    await openIssue()
    const lines = domainsField().placeholder.split('\n')
    expect(lines).toHaveLength(3)
    expect(lines).toContain('192.168.1.10')
    expect(lines.filter((l) => /^\*\.[a-z0-9.-]+$/.test(l))).toHaveLength(1)
    expect(lines.filter((l) => /^[a-z][a-z0-9-]*(\.[a-z0-9-]+)+$/.test(l))).toHaveLength(1)
  })

  it('hints how to separate entries', async () => {
    await openIssue()
    expect(squash(find('[role=dialog]').textContent)).toContain(
      'One per line or separated by commas. Wildcards such as *.home.lan are allowed.',
    )
  })

  it('says in the dialog that the certificate can be picked or downloaded', async () => {
    await openIssue()
    expect(description()).toBe(
      "Signed by Home CA. It is saved as a custom certificate: pick it in a host's HTTPS " +
        'settings, or download it to install it on another device. It is not renewed ' +
        'automatically; reissue it before it expires.',
    )
  })

  it.each(['', ' \n '])('asks for a domain or IP address when given %j', async (value) => {
    const { calls } = mockApi(lists)
    await openIssue()
    await submit(value)
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
    expect(domainsField().getAttribute('aria-invalid')).toBe('true')
    expect(fieldNotes()).toContain('Enter at least one domain or IP address')
  })

  it('sends names, IPv4 and IPv6 addresses split and otherwise unchanged', async () => {
    const { calls } = mockApi({
      ...lists,
      [issueRoute]: () =>
        new Response(JSON.stringify(issued), {
          status: 201,
          headers: { 'Content-Type': 'application/json', 'X-Traefik-Restarted': 'false' },
        }),
    })
    await openIssue()
    await submit('nas.home.lan, 2001:DB8:0::1\n10.0.0.12  *.home.lan,::ffff:10.0.0.13\nfe80::1')
    const post = calls.find((c) => c.method === 'POST')!
    expect(post.body).toEqual({
      name: 'nas',
      domains: [
        'nas.home.lan',
        '2001:DB8:0::1',
        '10.0.0.12',
        '*.home.lan',
        '::ffff:10.0.0.13',
        'fe80::1',
      ],
      validityDays: 90,
    })
  })

  it("shows the server's refusal of an address on the field", async () => {
    const message =
      '"10.0.0.0/24" is not valid: use a host name, a wildcard such as *.example.com, ' +
      'or an IP address such as 192.168.1.10'
    mockApi({ ...lists, [issueRoute]: () => json(400, { error: message, field: 'domains' }) })
    await openIssue()
    await submit('10.0.0.0/24')
    expect(domainsField().getAttribute('aria-invalid')).toBe('true')
    expect(fieldNotes()).toContain(message)
    expect(document.body.querySelector('[role=alert]:not([id])')).toBeNull()
  })
})

describe('reissue form', () => {
  it('says that the new certificate keeps the domains and IP addresses', async () => {
    await openInDialog(ReissueForm, { certificate: issued })
    expect(description()).toBe(
      'The authority signs a new certificate with a new key for the same domains and IP ' +
        'addresses. Hosts keep using it without changes; on other devices, install it again.',
    )
  })
})
