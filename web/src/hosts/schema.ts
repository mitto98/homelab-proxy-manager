import { z } from 'zod'
import type { Host, HostInput } from '@/api/client'

// Mirrors only the simple rules of HostInput in api/openapi.yaml and
// internal/model/host.go. The server stays the final validator (domain syntax,
// duplicates across hosts, host name syntax), and its errors are shown on the
// matching field.
export const hostFormSchema = z
  .object({
    domains: z
      .array(z.string().trim().min(1, 'A domain must not be empty'))
      .min(1, 'Add at least one domain'),
    upstreamScheme: z.enum(['http', 'https']),
    upstreamHost: z.string().trim().min(1, 'Enter the upstream host'),
    // A number input yields '' when empty, which coerces to 0 and fails the range check.
    upstreamPort: z.coerce
      .number({ invalid_type_error: 'Enter a port number' })
      .int('The port must be a whole number')
      .min(1, 'The port must be between 1 and 65535')
      .max(65535, 'The port must be between 1 and 65535'),
    upstreamSkipTlsVerify: z.boolean(),
    enabled: z.boolean(),
    // The certificate: an ACME resolver id or a custom certificate id (at most one),
    // or neither for plain HTTP. The options
    // below only mean something with a certificate; the form keeps them off
    // without one and the server refuses them (see internal/model/host.go).
    acmeResolverId: z.number().int().nullable(),
    customCertificateId: z.number().int().nullable(),
    forceHttps: z.boolean(),
    hstsEnabled: z.boolean(),
    hstsIncludeSubdomains: z.boolean(),
    // The Access List restricting who may reach the host, or null for none.
    accessListId: z.number().int().nullable(),
    // Served on the default web and websecure entrypoints, and on the extra ones
    // listed in entrypointIds (ids of Entrypoints). A host is never on none.
    defaultEntrypoint: z.boolean().default(true),
    entrypointIds: z.array(z.number().int()).default([]),
  })
  .superRefine((v, ctx) => {
    if (!v.defaultEntrypoint && v.entrypointIds.length === 0) {
      ctx.addIssue({
        code: z.ZodIssueCode.custom,
        path: ['entrypointIds'],
        message: 'Choose at least one entrypoint',
      })
    }
  })

export type HostFormValues = z.output<typeof hostFormSchema>

/** The request fields a 400 can name that have an input on the form. */
export const hostFormFields = [
  'domains',
  'upstreamScheme',
  'upstreamHost',
  'upstreamPort',
  'upstreamSkipTlsVerify',
  'enabled',
  'acmeResolverId',
  'customCertificateId',
  'forceHttps',
  'hstsEnabled',
  'hstsIncludeSubdomains',
  'accessListId',
  'defaultEntrypoint',
  'entrypointIds',
] as const
export type HostFormField = (typeof hostFormFields)[number]

/** What a new host starts with. */
export const newHostValues: HostFormValues = {
  domains: [],
  upstreamScheme: 'http',
  upstreamHost: '',
  upstreamPort: 80,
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

export function hostToFormValues(host: Host | null): HostFormValues {
  if (!host) return { ...newHostValues, domains: [] }
  return {
    domains: [...host.domains],
    upstreamScheme: host.upstreamScheme,
    upstreamHost: host.upstreamHost,
    upstreamPort: host.upstreamPort,
    upstreamSkipTlsVerify: host.upstreamSkipTlsVerify,
    enabled: host.enabled,
    acmeResolverId: host.acmeResolverId,
    customCertificateId: host.customCertificateId,
    forceHttps: host.forceHttps,
    hstsEnabled: host.hstsEnabled,
    hstsIncludeSubdomains: host.hstsIncludeSubdomains,
    accessListId: host.accessListId,
    defaultEntrypoint: host.defaultEntrypoint,
    entrypointIds: [...host.entrypointIds],
  }
}

export function formValuesToInput(v: HostFormValues): HostInput {
  const hasCertificate = v.acmeResolverId !== null || v.customCertificateId !== null
  return {
    domains: v.domains,
    upstreamScheme: v.upstreamScheme,
    upstreamHost: v.upstreamHost.trim(),
    upstreamPort: v.upstreamPort,
    // Only meaningful for https; the server clears it for http as well.
    upstreamSkipTlsVerify: v.upstreamScheme === 'https' && v.upstreamSkipTlsVerify,
    enabled: v.enabled,
    acmeResolverId: v.acmeResolverId,
    customCertificateId: v.customCertificateId,
    // Never send an option the certificate does not allow, even if the form
    // somehow held one: the server would answer 400 for something the user
    // cannot see.
    forceHttps: hasCertificate && v.forceHttps,
    hstsEnabled: hasCertificate && v.hstsEnabled,
    hstsIncludeSubdomains: hasCertificate && v.hstsEnabled && v.hstsIncludeSubdomains,
    accessListId: v.accessListId,
    defaultEntrypoint: v.defaultEntrypoint,
    entrypointIds: [...v.entrypointIds].sort((a, b) => a - b),
  }
}
