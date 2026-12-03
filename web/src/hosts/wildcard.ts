// Wildcard domains (slice 4.5). A host domain "*.example.com" matches exactly one
// label in front of example.com and never example.com itself, and only a DNS
// challenge resolver can certify it. The server is the final validator
// (internal/model/host.go); these helpers only steer the form.

export function isWildcard(domain: string): boolean {
  return domain.startsWith('*.')
}

export function hasWildcard(domains: readonly string[]): boolean {
  return domains.some(isWildcard)
}

/**
 * The apex domains the wildcards of a host leave uncovered and the host does not
 * list yet: for ["*.example.com"] it is ["example.com"]. Suggested to the user,
 * never added by itself.
 */
export function missingApexes(domains: readonly string[]): string[] {
  const out: string[] = []
  for (const d of domains) {
    if (!isWildcard(d)) continue
    const apex = d.slice(2)
    if (apex !== '' && !domains.includes(apex) && !out.includes(apex)) out.push(apex)
  }
  return out
}
