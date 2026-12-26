import type { Entrypoint, Host, RedirectionHost } from '@/api/client'

/** The entrypoint a new Panel starts with: id 1, "default", HTTP 80 and HTTPS 443. */
export const defaultEntrypoint: Entrypoint = {
  id: 1,
  name: 'default',
  bindIp: '',
  httpPort: 80,
  httpsPort: 443,
  publicHttpsPort: 0,
  catchAll: 'none',
  catchAllScheme: 'http',
  catchAllHost: '',
  catchAllPort: 0,
  catchAllSkipTlsVerify: false,
  catchAllProxyProtocol: false,
  createdAt: '2026-01-01T00:00:00Z',
  updatedAt: '2026-01-01T00:00:00Z',
}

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
    entrypointIds: [1],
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
    entrypointIds: [1],
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
    ...over,
  }
}
