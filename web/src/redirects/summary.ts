import type { AcmeResolver, CustomCertificate } from '@/api/client'
import { expiryOf } from '@/certificates/schema'

/** The fields of the form the summary reads; they may be incomplete while the user types. */
export interface RedirectDraft {
  domains?: string[]
  redirectTarget?: string
  redirectStatusCode?: number
  redirectPreservePath?: boolean
  enabled?: boolean
  acmeResolverId?: number | null
  customCertificateId?: number | null
  forceHttps?: boolean
}

function joinNames(names: string[]): string {
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`
}

/**
 * Plain-language lines describing what Traefik will do for the Redirection Host
 * as it stands in the form. Pure so it can be tested without the form.
 */
export function describeRedirect(
  draft: RedirectDraft,
  resolvers: AcmeResolver[] = [],
  certificates: CustomCertificate[] = [],
): string[] {
  const domains = draft.domains ?? []
  const target = (draft.redirectTarget ?? '').trim()
  const enabled = draft.enabled !== false
  const lines: string[] = []
  if (!enabled) lines.push('This host is disabled: Traefik does not route its domains')

  const missing: string[] = []
  if (domains.length === 0) missing.push('a domain name')
  if (target === '') missing.push('a target URL')
  if (missing.length > 0) {
    lines.push(`Add ${joinNames(missing)} to see where visitors will go`)
  } else {
    const kind = draft.redirectStatusCode === 302 ? 'temporary (302)' : 'permanent (301)'
    const lead = enabled ? 'Visitors to' : 'Once enabled, visitors to'
    lines.push(`${lead} ${joinNames(domains)} get a ${kind} redirect to ${target}`)
    lines.push(
      draft.redirectPreservePath === false
        ? 'The path and query of the request are dropped: everyone lands on the target as written'
        : 'The path and query of the request are added to the target',
    )
  }

  if (draft.acmeResolverId != null || draft.customCertificateId != null) {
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
    }
    lines.push(
      draft.forceHttps
        ? 'Requests on HTTP are sent to HTTPS first, then redirected to the target'
        : 'Requests on HTTP are redirected to the target directly',
    )
  }
  return lines
}
