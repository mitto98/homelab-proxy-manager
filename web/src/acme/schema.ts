import { z } from 'zod'
import type { AcmeResolver, AcmeResolverInput, Settings, SettingsInput } from '@/api/client'

// Mirrors only the simple rules of AcmeResolverInput in api/openapi.yaml and
// internal/model/resolver.go. The server stays the final validator (email
// syntax, a name already taken), and its errors are shown on the matching field.
export const resolverFormSchema = z.object({
  name: z.string().trim().min(1, 'Enter a name').max(64, 'The name must be at most 64 characters'),
  email: z.string().trim().min(1, 'Enter a contact email'),
  challenge: z.enum(['http', 'tls', 'dns']),
  useStaging: z.boolean(),
})

export type ResolverFormValues = z.output<typeof resolverFormSchema>

/** The request fields a 400 or 409 can name that have an input on the form. */
export const resolverFormFields = ['name', 'email', 'challenge', 'useStaging'] as const
export type ResolverFormField = (typeof resolverFormFields)[number]

/** What a new resolver starts with; the email comes from the settings default. */
export function resolverToFormValues(
  resolver: AcmeResolver | null,
  defaultEmail = '',
): ResolverFormValues {
  if (!resolver) return { name: '', email: defaultEmail, challenge: 'http', useStaging: false }
  return {
    name: resolver.name,
    email: resolver.email,
    challenge: resolver.challenge,
    useStaging: resolver.useStaging,
  }
}

export function resolverValuesToInput(v: ResolverFormValues): AcmeResolverInput {
  return {
    name: v.name.trim(),
    email: v.email.trim(),
    challenge: v.challenge,
    useStaging: v.useStaging,
  }
}

// Defaults form: the resolver is a select, so its value is a string ('' = none).
export const settingsFormSchema = z.object({
  defaultAcmeEmail: z.string().trim(),
  defaultResolverId: z.string(),
})
export type SettingsFormValues = z.output<typeof settingsFormSchema>
export const settingsFormFields = ['defaultAcmeEmail', 'defaultResolverId'] as const
export type SettingsFormField = (typeof settingsFormFields)[number]

export function settingsToFormValues(s: Settings): SettingsFormValues {
  return {
    defaultAcmeEmail: s.defaultAcmeEmail,
    defaultResolverId: s.defaultResolverId === null ? '' : String(s.defaultResolverId),
  }
}

export function settingsValuesToInput(v: SettingsFormValues): SettingsInput {
  return {
    defaultAcmeEmail: v.defaultAcmeEmail.trim(),
    defaultResolverId: v.defaultResolverId === '' ? null : Number(v.defaultResolverId),
  }
}

/** Short name of a challenge, for the table. */
export function challengeLabel(c: AcmeResolver['challenge']): string {
  return c === 'http' ? 'HTTP-01' : c === 'tls' ? 'TLS-ALPN-01' : 'DNS-01'
}

/** What the challenge needs from the network, shown under the select. */
export function challengeHelp(c: AcmeResolver['challenge']): string {
  if (c === 'dns') {
    return "Let's Encrypt checks a DNS record that Traefik creates with your DNS provider, so no port needs to be open. The only way to get a wildcard certificate (*.example.com)."
  }
  return c === 'http'
    ? "Let's Encrypt requests a file over plain HTTP, so port 80 must be reachable from the internet. The usual choice."
    : "Let's Encrypt connects over TLS, so port 443 must be reachable from the internet. Use it when port 80 is blocked."
}
