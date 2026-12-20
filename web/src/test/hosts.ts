import type { Host, RedirectionHost } from '@/api/client'

/** A RedirectionHost as the API returns it; override what a test cares about. */
export function redirectionHost(over: Partial<RedirectionHost> & { id: number }): RedirectionHost {
  return {
    kind: 'redirect',
    enabled: true,
    domains: ['old.example.com'],
    redirectTarget: 'https://new.example.com/base',
    redirectStatusCode: 301,
    redirectPreservePath: true,
    acmeResolverId: null,
    customCertificateId: null,
    forceHttps: false,
    defaultEntrypoint: true,
    entrypointIds: [],
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  }
}

/** A Host as the API returns it; override what a test cares about. */
export function host(over: Partial<Host> & { id: number }): Host {
  return {
    kind: 'proxy',
    enabled: true,
    domains: ['app.example.com'],
    upstreamScheme: 'http',
    upstreamHost: '192.168.1.20',
    upstreamPort: 8080,
    upstreamSkipTlsVerify: false,
    acmeResolverId: null,
    customCertificateId: null,
    accessListId: null,
    forceHttps: false,
    hstsEnabled: false,
    hstsIncludeSubdomains: false,
    defaultEntrypoint: true,
    entrypointIds: [],
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  }
}
