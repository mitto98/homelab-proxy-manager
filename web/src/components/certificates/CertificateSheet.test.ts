import { VueQueryPlugin } from '@tanstack/vue-query'
import { DOMWrapper, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, describe, expect, it } from 'vitest'
import CertificateSheet from './CertificateSheet.vue'
import type { CustomCertificate } from '@/api/client'
import { createQueryClient } from '@/query'
import { json, mockApi, settle } from '@/test/helpers'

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

const stored = (over: Partial<CustomCertificate> = {}): CustomCertificate => ({
  id: 3,
  name: 'wildcard',
  domains: ['*.example.com', 'example.com'],
  certificatePem: '-----BEGIN CERTIFICATE-----\nOLD\n-----END CERTIFICATE-----\n',
  notAfter: new Date(Date.now() + 10 * 86_400_000).toISOString(),
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
  ...over,
})

let wrapper: ReturnType<typeof mountSheet>
function mountSheet(c: CustomCertificate | null) {
  const pinia = createPinia()
  setActivePinia(pinia)
  return mount(CertificateSheet, {
    props: { open: true, certificate: c },
    attachTo: document.body,
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient: createQueryClient() }]] },
  })
}
async function open(c: CustomCertificate | null = null) {
  wrapper = mountSheet(c)
  await settle()
}
afterEach(() => {
  wrapper?.unmount()
  document.body.innerHTML = ''
})

const lists = {
  'GET /api/custom-certificates': () => json(200, []),
  'GET /api/hosts': () => json(200, []),
}
const applied = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), {
    status,
    headers: {
      'X-Traefik-Restarted': 'false',
      ...(body === undefined ? {} : { 'Content-Type': 'application/json' }),
    },
  })

describe('opening', () => {
  it('starts empty with nothing to save', async () => {
    await open()
    expect(text()).toContain('Add custom certificate')
    expect((byLabel('Name').element as HTMLInputElement).value).toBe('')
    expect(button('Save').attributes('disabled')).toBeDefined()
    expect(hasButton('Delete')).toBe(false)
  })

  it('shows an existing certificate with its domains and expiry, never a key', async () => {
    await open(stored())
    expect(text()).toContain('Edit custom certificate')
    const facts = document.body.querySelector('[data-testid=certificate-facts]')?.textContent ?? ''
    expect(facts).toContain('*.example.com, example.com')
    expect(facts).toContain('expires in 10 days')
    expect((byLabel('Certificate (PEM)').element as HTMLTextAreaElement).value).toContain('OLD')
    expect((byLabel('Private key (PEM)').element as HTMLTextAreaElement).value).toBe('')
    expect(text()).toContain('The stored key stays in use')
    expect(hasButton('Delete')).toBe(true)
  })
})

describe('saving', () => {
  it('creates with the trimmed fields', async () => {
    const { calls } = mockApi({
      ...lists,
      'POST /api/custom-certificates': () => applied(201, stored()),
    })
    await open()
    await byLabel('Name').setValue(' wild ')
    await byLabel('Certificate (PEM)').setValue('CERT')
    await byLabel('Private key (PEM)').setValue('KEY')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls[0]!.body).toEqual({ name: 'wild', certificatePem: 'CERT', privateKey: 'KEY' })
    expect(wrapper.emitted('close')).toBeDefined()
  })

  it('needs a private key for a new certificate and sends nothing without one', async () => {
    const { calls } = mockApi(lists)
    await open()
    await byLabel('Name').setValue('wild')
    await byLabel('Certificate (PEM)').setValue('CERT')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(calls.filter((c) => c.method === 'POST')).toHaveLength(0)
    expect(text()).toContain('Paste the private key')
  })

  it('replaces under the same id and omits the key when none was pasted', async () => {
    const { calls } = mockApi({
      ...lists,
      'PUT /api/custom-certificates/3': () => applied(200, stored()),
    })
    await open(stored())
    await byLabel('Certificate (PEM)').setValue('NEW')
    await settle()
    await button('Save').trigger('click')
    await settle()
    const put = calls.find((c) => c.method === 'PUT')!
    expect(put.body).toEqual({ name: 'wildcard', certificatePem: 'NEW' })
  })

  it.each([
    ['certificatePem', 'the certificate expired on 2020-01-01', 'Certificate (PEM)'],
    ['privateKey', 'the private key does not match the certificate', 'Private key (PEM)'],
    ['name', 'a certificate named "x" already exists', 'Name'],
  ])('shows a server error about %s on that field and stays open', async (field, message) => {
    mockApi({
      ...lists,
      'POST /api/custom-certificates': () =>
        json(field === 'name' ? 409 : 400, { error: message, field }),
    })
    await open()
    await byLabel('Name').setValue('x')
    await byLabel('Certificate (PEM)').setValue('CERT')
    await byLabel('Private key (PEM)').setValue('KEY')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(text()).toContain(message)
    expect(wrapper.emitted('close')).toBeUndefined()
  })

  it('lists the hosts a narrowing replacement would leave uncovered', async () => {
    mockApi({
      ...lists,
      'PUT /api/custom-certificates/3': () =>
        json(409, {
          error: 'the new certificate does not cover domains of hosts that use it: b.example.com',
          field: 'certificatePem',
          domains: ['b.example.com'],
        }),
    })
    await open(stored())
    await byLabel('Certificate (PEM)').setValue('NEW')
    await settle()
    await button('Save').trigger('click')
    await settle()
    expect(text()).toContain('does not cover domains')
    expect(document.body.querySelector('[data-testid=blocked-by]')?.textContent).toContain(
      'b.example.com',
    )
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})

describe('deleting', () => {
  it('confirms, deletes and closes', async () => {
    const { calls } = mockApi({
      ...lists,
      'DELETE /api/custom-certificates/3': () => applied(204),
    })
    await open(stored())
    await button('Delete').trigger('click')
    await settle()
    await button('Delete certificate').trigger('click')
    await settle()
    expect(calls.some((c) => c.method === 'DELETE')).toBe(true)
    expect(wrapper.emitted('close')).toBeDefined()
  })

  it('names the hosts that use it on a 409 and stays open', async () => {
    mockApi({
      ...lists,
      'DELETE /api/custom-certificates/3': () =>
        json(409, {
          error: 'the certificate is used by hosts: a.example.com',
          domains: ['a.example.com'],
        }),
    })
    await open(stored())
    await button('Delete').trigger('click')
    await settle()
    await button('Delete certificate').trigger('click')
    await settle()
    expect(text()).toContain('still used')
    expect(document.body.querySelector('[data-testid=blocked-by]')?.textContent).toContain(
      'a.example.com',
    )
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})
