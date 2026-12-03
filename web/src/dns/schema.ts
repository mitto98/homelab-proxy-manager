import type { DnsSettings, DnsSettingsInput } from '@/api/client'

/**
 * Providers with their variables, so the common cases need no knowledge of lego.
 * The names are those of lego v5.6.0, the version in Traefik v3.7.19 (the
 * `*.toml` files under providers/dns/ of that release). Variables marked
 * optional may stay empty.
 */
export interface Preset {
  id: string
  label: string
  /** The lego provider name written to the settings. */
  provider: string
  variables: { name: string; required: boolean }[]
}

export const presets: Preset[] = [
  {
    id: 'cloudflare',
    label: 'Cloudflare',
    provider: 'cloudflare',
    variables: [
      { name: 'CF_DNS_API_TOKEN', required: true },
      { name: 'CF_ZONE_API_TOKEN', required: false },
    ],
  },
  {
    id: 'digitalocean',
    label: 'DigitalOcean',
    provider: 'digitalocean',
    variables: [{ name: 'DO_AUTH_TOKEN', required: true }],
  },
  {
    id: 'hetzner',
    label: 'Hetzner',
    provider: 'hetzner',
    variables: [{ name: 'HETZNER_API_TOKEN', required: true }],
  },
  {
    id: 'route53',
    label: 'Route 53',
    provider: 'route53',
    variables: [
      { name: 'AWS_ACCESS_KEY_ID', required: true },
      { name: 'AWS_SECRET_ACCESS_KEY', required: true },
      { name: 'AWS_REGION', required: true },
      { name: 'AWS_HOSTED_ZONE_ID', required: false },
    ],
  },
]

/** The select's values besides the preset ids. */
export const NONE = 'none'
export const OTHER = 'other'

/** One variable on the form. `value` is only ever what the user typed. */
export interface Row {
  /** Stable identity for v-for; rows are added and removed. */
  key: number
  name: string
  value: string
  /** The server holds a value under this name (shown as "set"); blank keeps it. */
  stored: boolean
  required: boolean
  /** The name belongs to a preset and cannot be edited. */
  fixed: boolean
}

let nextKey = 1
export function newRow(over: Partial<Row> = {}): Row {
  return {
    key: nextKey++,
    name: '',
    value: '',
    stored: false,
    required: false,
    fixed: false,
    ...over,
  }
}

/** Which select option shows the stored configuration. */
export function choiceFor(dns: Pick<DnsSettings, 'provider'>): string {
  if (dns.provider === '') return NONE
  return presets.find((p) => p.provider === dns.provider)?.id ?? OTHER
}

/**
 * The rows for a choice. Values stored on the server count only while the
 * choice is the stored provider: under another provider a same-named variable
 * would be silently kept, which nobody means.
 */
export function buildRows(choice: string, dns: DnsSettings): Row[] {
  const preset = presets.find((p) => p.id === choice)
  const storedNames = new Set(
    choice !== NONE && dns.provider !== '' && choiceFor(dns) === choice
      ? dns.variables.filter((v) => v.set).map((v) => v.name)
      : [],
  )
  if (choice === NONE) return []
  if (!preset) {
    return [...storedNames].map((name) => newRow({ name, stored: true }))
  }
  const rows = preset.variables.map((v) =>
    newRow({ name: v.name, required: v.required, fixed: true, stored: storedNames.has(v.name) }),
  )
  // Stored variables the preset does not list (for example AWS_PROFILE) stay editable.
  for (const name of storedNames) {
    if (!preset.variables.some((v) => v.name === name)) rows.push(newRow({ name, stored: true }))
  }
  return rows
}

export type Built = { input: DnsSettingsInput } | { error: string }

/**
 * The request for the form's state. A blank value on a stored variable means
 * "keep it" and is sent without `value`; a blank optional one is left out.
 * Client-side checks cover only what the user can fix in place; the server
 * validates names, values and the provider again.
 */
export function buildInput(choice: string, otherProvider: string, rows: Row[]): Built {
  if (choice === NONE) return { input: { provider: '', variables: [] } }
  const preset = presets.find((p) => p.id === choice)
  const provider = preset ? preset.provider : otherProvider.trim()
  if (provider === '') return { error: 'Enter the DNS provider name' }

  const variables: DnsSettingsInput['variables'] = []
  const seen = new Set<string>()
  for (const r of rows) {
    const name = r.name.trim()
    if (name === '') {
      if (r.value !== '') return { error: 'Enter a name for each variable that has a value' }
      continue
    }
    if (seen.has(name)) return { error: `The variable ${name} is listed twice` }
    seen.add(name)
    if (r.value !== '') variables.push({ name, value: r.value })
    else if (r.stored) variables.push({ name })
    else if (r.required) return { error: `Enter a value for ${name}` }
    // else: an optional variable left empty is not sent.
  }
  return { input: { provider, variables } }
}
