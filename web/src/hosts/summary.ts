import { describeAccess } from '@/accesslists/schema'
import type { AccessList, AcmeResolver, CustomCertificate } from '@/api/client'
import { expiryOf } from '@/certificates/schema'

/** The fields of the form the summary reads. They may be incomplete or invalid while the user types. */
export interface HostDraft {
  domains?: string[]
  upstreamScheme?: string
  upstreamHost?: string
  upstreamPort?: number | string
  upstreamSkipTlsVerify?: boolean
  enabled?: boolean
  acmeResolverId?: number | null
  customCertificateId?: number | null
  forceHttps?: boolean
  hstsEnabled?: boolean
  hstsIncludeSubdomains?: boolean
  accessListId?: number | null
}

function joinNames(names: string[]): string {
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

function validPort(port: number | string | undefined): port is number | string {
  const n = Number(port)
  return port !== '' && port !== undefined && Number.isInteger(n) && n >= 1 && n <= 65535
}

/**
 * Plain-language lines describing what Traefik will do for the host as it
 * stands in the form. Pure so it can be tested without the form. The resolvers
 * name the certificate authority; while they are still loading (or the host
 * refers to one that is gone) the line says "the selected resolver".
 */
export function describeHost(
  draft: HostDraft,
  resolvers: AcmeResolver[] = [],
  certificates: CustomCertificate[] = [],
  accessLists: AccessList[] = [],
): string[] {
  const domains = draft.domains ?? []
  const host = (draft.upstreamHost ?? '').trim()
  const missing: string[] = []
  if (domains.length === 0) missing.push('a domain name')
  if (host === '') missing.push('an upstream host')
  if (!validPort(draft.upstreamPort)) missing.push('an upstream port')

  const lines: string[] = []
  const enabled = draft.enabled !== false
  if (!enabled) lines.push('This host is disabled: Traefik does not route its domains')

  if (missing.length > 0) {
    lines.push(`Add ${joinNames(missing)} to see where requests will go`)
  } else {
    const upstream = `${draft.upstreamScheme ?? 'http'}://${host}:${Number(draft.upstreamPort)}`
    lines.push(
      enabled
        ? `Requests for ${joinNames(domains)} are forwarded to ${upstream}`
        : `Once enabled, requests for ${joinNames(domains)} will be forwarded to ${upstream}`,
    )
  }
  if (draft.upstreamScheme === 'https' && draft.upstreamSkipTlsVerify) {
    lines.push('Certificate errors from this upstream are ignored')
  }
  lines.push(...describeTls(draft, resolvers, certificates))
  lines.push(...describeAccessList(draft, accessLists))
  return lines
}

/** The Access List part of the summary; nothing for a host without one. */
function describeAccessList(draft: HostDraft, lists: AccessList[]): string[] {
  if (draft.accessListId == null) return []
  const list = lists.find((l) => l.id === draft.accessListId)
  return [list ? describeAccess(list) : 'Requests are restricted by the selected Access List']
}

/** The HTTPS part of the summary; nothing for a host with no certificate. */
function describeTls(
  draft: HostDraft,
  resolvers: AcmeResolver[],
  certificates: CustomCertificate[],
): string[] {
  if (draft.acmeResolverId == null && draft.customCertificateId == null) return []
  const lines: string[] = []
  if (draft.customCertificateId != null) {
    const cert = certificates.find((c) => c.id === draft.customCertificateId)
    lines.push(
      cert
        ? `The uploaded certificate ${cert.name} is served (${expiryOf(cert.notAfter).label}; it is not renewed automatically)`
        : 'The selected uploaded certificate is served',
    )
  } else {
    const resolver = resolvers.find((r) => r.id === draft.acmeResolverId)
    lines.push(
      resolver
        ? `A certificate is issued by ${resolver.name} (${resolver.useStaging ? "Let's Encrypt staging" : "Let's Encrypt"})`
        : 'A certificate is issued by the selected resolver',
    )
    if (resolver?.useStaging) {
      lines.push('Staging certificates are not trusted by browsers: use them to test')
    }
  }
  lines.push(
    draft.forceHttps
      ? 'Requests on HTTP are redirected to HTTPS'
      : 'Requests on HTTP are still forwarded to the upstream',
  )
  if (draft.hstsEnabled) {
    lines.push(
      draft.hstsIncludeSubdomains
        ? 'Browsers are told to use HTTPS only for one year, including subdomains'
        : 'Browsers are told to use HTTPS only for one year',
    )
  }
  return lines
}
