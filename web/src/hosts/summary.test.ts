import { describe, expect, it } from 'vitest'
import { describeHost } from './summary'
import type { AcmeResolver } from '@/api/client'

const complete = {
  domains: ['app.example.com'],
  upstreamScheme: 'http',
  upstreamHost: '192.168.1.20',
  upstreamPort: 8080,
  upstreamSkipTlsVerify: false,
  enabled: true,
}

describe('describeHost', () => {
  it('says where one domain is forwarded', () => {
    expect(describeHost(complete)).toEqual([
      'Requests for app.example.com are forwarded to http://192.168.1.20:8080',
    ])
  })

  it('lists several domains in plain language', () => {
    const two = describeHost({ ...complete, domains: ['app.example.com', 'www.example.com'] })
    expect(two[0]).toBe(
      'Requests for app.example.com and www.example.com are forwarded to http://192.168.1.20:8080',
    )
    const three = describeHost({
      ...complete,
      domains: ['a.example.com', 'b.example.com', 'c.example.com'],
    })
    expect(three[0]).toContain('a.example.com, b.example.com and c.example.com are forwarded')
  })

  it('mentions ignored certificate errors only for https with skip on', () => {
    const https = { ...complete, upstreamScheme: 'https', upstreamPort: 443 }
    expect(describeHost(https)).toEqual([
      'Requests for app.example.com are forwarded to https://192.168.1.20:443',
    ])
    expect(describeHost({ ...https, upstreamSkipTlsVerify: true })).toEqual([
      'Requests for app.example.com are forwarded to https://192.168.1.20:443',
      'Certificate errors from this upstream are ignored',
    ])
    // A stale flag on an http upstream means nothing.
    expect(describeHost({ ...complete, upstreamSkipTlsVerify: true })).toHaveLength(1)
  })

  it('says a disabled host is not routed and what it would do once enabled', () => {
    expect(describeHost({ ...complete, enabled: false })).toEqual([
      'This host is disabled: Traefik does not route its domains',
      'Once enabled, requests for app.example.com will be forwarded to http://192.168.1.20:8080',
    ])
  })

  it('hints at what is missing while the form is incomplete', () => {
    expect(describeHost({ ...complete, domains: [], upstreamHost: '', upstreamPort: '' })).toEqual([
      'Add a domain name, an upstream host and an upstream port to see where requests will go',
    ])
    expect(describeHost({ ...complete, upstreamHost: '  ' })).toEqual([
      'Add an upstream host to see where requests will go',
    ])
    expect(describeHost({ ...complete, domains: [], upstreamPort: 70000 })).toEqual([
      'Add a domain name and an upstream port to see where requests will go',
    ])
    expect(describeHost({})[0]).toContain('Add a domain name')
  })

  it('says nothing about HTTPS for a host without a certificate', () => {
    const text = describeHost({ ...complete, enabled: false }).join(' ')
    expect(text).not.toMatch(/ssl|redirect|hsts/i)
  })
})

describe('describeHost with a certificate', () => {
  const resolver = (over: Partial<AcmeResolver>): AcmeResolver => ({
    id: 1,
    name: 'production',
    email: 'a@example.com',
    challenge: 'http',
    useStaging: false,
    createdAt: '',
    updatedAt: '',
    ...over,
  })
  const resolvers = [resolver({}), resolver({ id: 2, name: 'testing', useStaging: true })]
  const tls = { ...complete, acmeResolverId: 1 }

  it('names the resolver and says HTTP is still forwarded without force HTTPS', () => {
    expect(describeHost(tls, resolvers)).toEqual([
      'Requests for app.example.com are forwarded to http://192.168.1.20:8080',
      "A certificate is issued by production (Let's Encrypt)",
      'Requests on HTTP are still forwarded to the upstream',
    ])
  })

  it('says HTTP is redirected with force HTTPS', () => {
    const lines = describeHost({ ...tls, forceHttps: true }, resolvers)
    expect(lines).toContain('Requests on HTTP are redirected to HTTPS')
    expect(lines).not.toContain('Requests on HTTP are still forwarded to the upstream')
  })

  it('warns that staging certificates are not trusted', () => {
    const lines = describeHost({ ...tls, acmeResolverId: 2 }, resolvers)
    expect(lines).toContain("A certificate is issued by testing (Let's Encrypt staging)")
    expect(lines.join(' ')).toContain('not trusted by browsers')
  })

  it('describes HSTS for a year, with and without subdomains', () => {
    expect(describeHost({ ...tls, hstsEnabled: true }, resolvers)).toContain(
      'Browsers are told to use HTTPS only for one year',
    )
    const sub = describeHost({ ...tls, hstsEnabled: true, hstsIncludeSubdomains: true }, resolvers)
    expect(sub).toContain('Browsers are told to use HTTPS only for one year, including subdomains')
    // Subdomains without HSTS means nothing and is not described.
    expect(describeHost({ ...tls, hstsIncludeSubdomains: true }, resolvers).join(' ')).not.toMatch(
      /subdomains/,
    )
  })

  it('still describes a certificate while the resolvers load or when the resolver is gone', () => {
    expect(describeHost(tls, [])).toContain('A certificate is issued by the selected resolver')
    expect(describeHost({ ...tls, acmeResolverId: 99 }, resolvers)).toContain(
      'A certificate is issued by the selected resolver',
    )
  })

  it('says nothing about HTTPS when the certificate is None', () => {
    const text = describeHost(
      { ...complete, acmeResolverId: null, forceHttps: true, hstsEnabled: true },
      resolvers,
    ).join(' ')
    expect(text).not.toMatch(/certificate|redirect|HSTS|HTTPS only/i)
  })
})
