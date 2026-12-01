import { describe, expect, it } from 'vitest'
import {
  certificateFormSchema,
  certificateToFormValues,
  certificateValuesToCreate,
  certificateValuesToUpdate,
  expiryOf,
} from './schema'
import type { CustomCertificate } from '@/api/client'
import { describeHost } from '@/hosts/summary'

const now = new Date('2026-06-01T12:00:00Z')
const inDays = (d: number) => new Date(now.getTime() + d * 86_400_000).toISOString()

describe('expiryOf', () => {
  it('is ok far from the end, soon within 30 days, expired at and after it', () => {
    expect(expiryOf(inDays(90), now)).toMatchObject({ state: 'ok', days: 90 })
    expect(expiryOf(inDays(31), now).state).toBe('ok')
    expect(expiryOf(inDays(30), now)).toMatchObject({ state: 'soon', label: 'expires in 30 days' })
    expect(expiryOf(inDays(1), now).label).toBe('expires in 1 day')
    expect(expiryOf(inDays(0), now)).toMatchObject({ state: 'expired', label: 'expired' })
    expect(expiryOf(inDays(-3), now).state).toBe('expired')
  })

  it('rounds a partial day up, so the last day still reads as one day left', () => {
    expect(expiryOf(new Date(now.getTime() + 3_600_000).toISOString(), now)).toMatchObject({
      state: 'soon',
      days: 1,
    })
  })
})

describe('form values', () => {
  const stored: CustomCertificate = {
    id: 1,
    name: 'wild',
    domains: ['*.example.com'],
    certificatePem: 'PEM\n',
    notAfter: inDays(90),
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  }

  it('starts empty for a new certificate and never holds the stored key', () => {
    expect(certificateToFormValues(null)).toEqual({ name: '', certificatePem: '', privateKey: '' })
    expect(certificateToFormValues(stored)).toEqual({
      name: 'wild',
      certificatePem: 'PEM',
      privateKey: '',
    })
  })

  it('requires a name and a certificate, and limits the name to 64 characters', () => {
    const bad = (v: object) =>
      certificateFormSchema.safeParse({ name: 'n', certificatePem: 'c', privateKey: '', ...v })
    expect(bad({}).success).toBe(true)
    expect(bad({ name: '  ' }).success).toBe(false)
    expect(bad({ certificatePem: ' ' }).success).toBe(false)
    expect(bad({ name: 'x'.repeat(65) }).success).toBe(false)
  })

  it('sends the key on create, and on update only when one was pasted', () => {
    const v = { name: ' wild ', certificatePem: ' PEM ', privateKey: ' KEY ' }
    expect(certificateValuesToCreate(v)).toEqual({
      name: 'wild',
      certificatePem: 'PEM',
      privateKey: 'KEY',
    })
    expect(certificateValuesToUpdate(v)).toEqual({
      name: 'wild',
      certificatePem: 'PEM',
      privateKey: 'KEY',
    })
    const kept = certificateValuesToUpdate({ ...v, privateKey: '  ' })
    expect(kept).toEqual({ name: 'wild', certificatePem: 'PEM' })
    expect('privateKey' in kept).toBe(false)
  })
})

describe('host summary with a custom certificate', () => {
  const draft = {
    domains: ['a.example.com'],
    upstreamHost: 'h',
    upstreamPort: 80,
    customCertificateId: 1,
  }
  const cert: CustomCertificate = {
    id: 1,
    name: 'wild',
    domains: ['*.example.com'],
    certificatePem: '',
    notAfter: new Date(Date.now() + 10 * 86_400_000).toISOString(),
    createdAt: '',
    updatedAt: '',
  }

  it('names the certificate, its expiry and that it is not renewed', () => {
    const lines = describeHost(draft, [], [cert])
    expect(lines).toContain(
      'The uploaded certificate wild is served (expires in 10 days; it is not renewed automatically)',
    )
    expect(lines).toContain('Requests on HTTP are still forwarded to the upstream')
  })

  it('still describes the options while the list loads', () => {
    expect(describeHost({ ...draft, forceHttps: true }, [], [])).toEqual(
      expect.arrayContaining([
        'The selected uploaded certificate is served',
        'Requests on HTTP are redirected to HTTPS',
      ]),
    )
  })
})
