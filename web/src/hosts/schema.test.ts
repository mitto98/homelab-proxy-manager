import { describe, expect, it } from 'vitest'
import {
  formValuesToInput,
  hostFormSchema,
  hostToFormValues,
  newHostValues,
  type HostFormValues,
} from './schema'
import { host } from '@/test/hosts'

const valid: HostFormValues = {
  domains: ['app.example.com'],
  upstreamScheme: 'http',
  upstreamHost: '192.168.1.20',
  upstreamPort: 8080,
  upstreamSkipTlsVerify: false,
  enabled: true,
  acmeResolverId: null,
  customCertificateId: null,
  forceHttps: false,
  hstsEnabled: false,
  hstsIncludeSubdomains: false,
  accessListId: null,
  defaultEntrypoint: true,
  entrypointIds: [],
}
const messages = (v: unknown) => {
  const r = hostFormSchema.safeParse(v)
  return r.success ? [] : r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`)
}

describe('hostFormSchema', () => {
  it('accepts a valid host', () => {
    expect(messages(valid)).toEqual([])
  })

  it('needs a domain, and no empty ones', () => {
    expect(messages({ ...valid, domains: [] })).toEqual(['domains: Add at least one domain'])
    expect(messages({ ...valid, domains: ['  '] })).toEqual([
      'domains.0: A domain must not be empty',
    ])
  })

  it('needs a known scheme and a non-empty upstream host', () => {
    expect(messages({ ...valid, upstreamScheme: 'ftp' })).toHaveLength(1)
    expect(messages({ ...valid, upstreamHost: '   ' })).toEqual([
      'upstreamHost: Enter the upstream host',
    ])
  })

  it('needs an integer port from 1 to 65535, also from a number input string', () => {
    for (const port of [0, 65536, -1, '']) {
      expect(messages({ ...valid, upstreamPort: port })).toEqual([
        'upstreamPort: The port must be between 1 and 65535',
      ])
    }
    expect(messages({ ...valid, upstreamPort: 1.5 })).toEqual([
      'upstreamPort: The port must be a whole number',
    ])
    expect(messages({ ...valid, upstreamPort: '8080' })).toEqual([])
    expect(messages({ ...valid, upstreamPort: 65535 })).toEqual([])
  })
})

describe('form values', () => {
  it('starts a new host as http, port 80, enabled, no domains', () => {
    expect(hostToFormValues(null)).toEqual(newHostValues)
    expect(newHostValues).toMatchObject({
      upstreamScheme: 'http',
      upstreamPort: 80,
      enabled: true,
      domains: [],
    })
  })

  it('does not share the domains array between new forms', () => {
    expect(hostToFormValues(null).domains).not.toBe(hostToFormValues(null).domains)
  })

  it('copies an existing host without its server-only fields', () => {
    expect(hostToFormValues(host({ id: 9, enabled: false }))).toEqual({ ...valid, enabled: false })
  })

  it('builds the request with every field, trimming the host', () => {
    expect(formValuesToInput({ ...valid, upstreamHost: ' nas ' })).toEqual({
      ...valid,
      upstreamHost: 'nas',
    })
  })

  it('never asks to skip verification for http', () => {
    expect(formValuesToInput({ ...valid, upstreamSkipTlsVerify: true }).upstreamSkipTlsVerify).toBe(
      false,
    )
    expect(
      formValuesToInput({ ...valid, upstreamScheme: 'https', upstreamSkipTlsVerify: true })
        .upstreamSkipTlsVerify,
    ).toBe(true)
  })
})

describe('HTTPS options in the request', () => {
  const secure = {
    ...valid,
    acmeResolverId: 3,
    forceHttps: true,
    hstsEnabled: true,
    hstsIncludeSubdomains: true,
  }

  it('sends the certificate and every option when there is one', () => {
    expect(formValuesToInput(secure)).toMatchObject({
      acmeResolverId: 3,
      forceHttps: true,
      hstsEnabled: true,
      hstsIncludeSubdomains: true,
    })
  })

  it('never sends an option without a certificate or subdomains without HSTS', () => {
    expect(formValuesToInput({ ...secure, acmeResolverId: null })).toMatchObject({
      acmeResolverId: null,
      forceHttps: false,
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
    })
    expect(formValuesToInput({ ...secure, hstsEnabled: false })).toMatchObject({
      hstsEnabled: false,
      hstsIncludeSubdomains: false,
    })
  })

  it('copies the HTTPS options of an existing host', () => {
    expect(
      hostToFormValues(host({ id: 1, acmeResolverId: 4, forceHttps: true, hstsEnabled: true })),
    ).toMatchObject({ acmeResolverId: 4, forceHttps: true, hstsEnabled: true })
  })

  it('accepts a resolver id or null and refuses anything else', () => {
    expect(messages(secure)).toEqual([])
    expect(messages({ ...valid, acmeResolverId: 'x' })).toHaveLength(1)
    expect(messages({ ...valid, acmeResolverId: undefined })).toHaveLength(1)
  })
})

describe('Access List selection', () => {
  it('sends the chosen list, or null for none', () => {
    expect(formValuesToInput({ ...valid, accessListId: 7 })).toMatchObject({ accessListId: 7 })
    expect(formValuesToInput(valid)).toMatchObject({ accessListId: null })
  })

  it('reads the list of an existing host back into the form', () => {
    expect(hostToFormValues(host({ id: 1, accessListId: 5 }))).toMatchObject({ accessListId: 5 })
    expect(hostToFormValues(null)).toMatchObject({ accessListId: null })
  })

  it('refuses a list id that is not a number', () => {
    expect(messages({ ...valid, accessListId: 'x' })).toHaveLength(1)
    expect(messages({ ...valid, accessListId: undefined })).toHaveLength(1)
  })
})

describe('Served on (entrypoints)', () => {
  it('starts a new host on the default entrypoint with no extras', () => {
    expect(newHostValues).toMatchObject({ defaultEntrypoint: true, entrypointIds: [] })
    expect(messages(valid)).toEqual([])
  })

  it('needs at least one entrypoint when the default one is off', () => {
    expect(messages({ ...valid, defaultEntrypoint: false, entrypointIds: [] })).toEqual([
      'entrypointIds: Choose at least one entrypoint',
    ])
    expect(messages({ ...valid, defaultEntrypoint: false, entrypointIds: [3] })).toEqual([])
    expect(messages({ ...valid, defaultEntrypoint: true, entrypointIds: [3] })).toEqual([])
  })

  it('sends the choice in the request', () => {
    expect(
      formValuesToInput({ ...valid, defaultEntrypoint: false, entrypointIds: [3, 5] }),
    ).toMatchObject({ defaultEntrypoint: false, entrypointIds: [3, 5] })
    expect(formValuesToInput(valid)).toMatchObject({ defaultEntrypoint: true, entrypointIds: [] })
  })

  it('reads the choice of a stored host back into the form', () => {
    expect(
      hostToFormValues(host({ id: 1, defaultEntrypoint: false, entrypointIds: [2] })),
    ).toMatchObject({ defaultEntrypoint: false, entrypointIds: [2] })
  })
})
