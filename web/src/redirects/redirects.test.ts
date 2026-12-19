import { describe, expect, it } from 'vitest'
import {
  newRedirectValues,
  redirectFormSchema,
  redirectToFormValues,
  redirectValuesToInput,
} from '@/redirects/schema'
import { describeRedirect } from '@/redirects/summary'
import { redirectionHost } from '@/test/hosts'

const valid = {
  ...newRedirectValues,
  domains: ['old.example'],
  redirectTarget: 'https://new.example',
}

describe('redirectFormSchema', () => {
  it('accepts a minimal host', () => {
    expect(redirectFormSchema.safeParse(valid).success).toBe(true)
  })

  it.each([
    ['no domain', { domains: [] }],
    ['no target', { redirectTarget: '' }],
    ['blank target', { redirectTarget: '   ' }],
    ['relative target', { redirectTarget: '/x' }],
    ['ftp target', { redirectTarget: 'ftp://x.example' }],
    ['too long', { redirectTarget: 'https://x.example/' + 'a'.repeat(2048) }],
    ['status 307', { redirectStatusCode: 307 }],
  ])('rejects %s', (_name, over) => {
    expect(redirectFormSchema.safeParse({ ...valid, ...over }).success).toBe(false)
  })
})

describe('redirectValuesToInput', () => {
  it('trims the target and keeps the chosen fields', () => {
    const input = redirectValuesToInput({
      ...valid,
      redirectTarget: '  https://new.example/x  ',
      redirectStatusCode: 302,
      redirectPreservePath: false,
    })
    expect(input).toMatchObject({
      redirectTarget: 'https://new.example/x',
      redirectStatusCode: 302,
      redirectPreservePath: false,
      forceHttps: false,
    })
  })

  it('never sends force HTTPS without a certificate', () => {
    expect(redirectValuesToInput({ ...valid, forceHttps: true }).forceHttps).toBe(false)
    expect(
      redirectValuesToInput({ ...valid, forceHttps: true, acmeResolverId: 1 }).forceHttps,
    ).toBe(true)
  })

  it('round-trips a stored host', () => {
    const h = redirectionHost({
      id: 1,
      acmeResolverId: 2,
      forceHttps: true,
      redirectStatusCode: 302,
    })
    expect(redirectToFormValues(h)).toMatchObject({
      redirectTarget: h.redirectTarget,
      redirectStatusCode: 302,
      acmeResolverId: 2,
      forceHttps: true,
    })
  })
})

describe('describeRedirect', () => {
  it('asks for what is missing', () => {
    expect(describeRedirect({})).toEqual([
      'Add a domain name and a target URL to see where visitors will go',
    ])
  })

  it('describes a permanent redirect that keeps the path', () => {
    expect(
      describeRedirect({
        domains: ['a.example', 'b.example'],
        redirectTarget: 'https://new.example',
        redirectStatusCode: 301,
      }),
    ).toEqual([
      'Visitors to a.example and b.example get a permanent (301) redirect to https://new.example',
      'The path and query of the request are added to the target',
    ])
  })

  it('describes a temporary redirect that drops the path, and a disabled host', () => {
    const lines = describeRedirect({
      domains: ['a.example'],
      redirectTarget: 'https://new.example',
      redirectStatusCode: 302,
      redirectPreservePath: false,
      enabled: false,
    })
    expect(lines[0]).toContain('disabled')
    expect(lines[1]).toContain('Once enabled')
    expect(lines[1]).toContain('temporary (302)')
    expect(lines[2]).toContain('dropped')
  })

  it('says what force HTTPS does to the redirect', () => {
    const base = { domains: ['a.example'], redirectTarget: 'https://n.example', acmeResolverId: 1 }
    expect(describeRedirect({ ...base, forceHttps: true }).at(-1)).toContain('sent to HTTPS first')
    expect(describeRedirect({ ...base }).at(-1)).toContain('redirected to the target directly')
  })
})

describe('Served on (entrypoints)', () => {
  it('starts on the default entrypoint with no extras', () => {
    expect(newRedirectValues).toMatchObject({ defaultEntrypoint: true, entrypointIds: [] })
    expect(redirectFormSchema.safeParse(valid).success).toBe(true)
  })

  it('needs at least one entrypoint when the default one is off', () => {
    const none = redirectFormSchema.safeParse({ ...valid, defaultEntrypoint: false })
    expect(none.success).toBe(false)
    expect(none.success ? [] : none.error.issues.map((i) => i.message)).toEqual([
      'Choose at least one entrypoint',
    ])
    expect(
      redirectFormSchema.safeParse({ ...valid, defaultEntrypoint: false, entrypointIds: [4] })
        .success,
    ).toBe(true)
  })

  it('sends and reads back the choice', () => {
    expect(
      redirectValuesToInput({ ...valid, defaultEntrypoint: false, entrypointIds: [4] }),
    ).toMatchObject({ defaultEntrypoint: false, entrypointIds: [4] })
    const h = redirectionHost({ id: 1, defaultEntrypoint: false, entrypointIds: [4] })
    expect(redirectToFormValues(h)).toMatchObject({ defaultEntrypoint: false, entrypointIds: [4] })
  })
})
