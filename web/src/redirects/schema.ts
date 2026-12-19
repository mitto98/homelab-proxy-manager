import { z } from 'zod'
import type { RedirectionHost, RedirectionHostInput } from '@/api/client'

// Mirrors only the simple rules of RedirectionHostInput in api/openapi.yaml.
// The server stays the final validator (URL parts, loops, duplicate domains)
// and its errors are shown on the matching field.
export const redirectFormSchema = z
  .object({
    domains: z
      .array(z.string().trim().min(1, 'A domain must not be empty'))
      .min(1, 'Add at least one domain'),
    redirectTarget: z
      .string()
      .trim()
      .min(1, 'Enter the URL to redirect to')
      .max(2048, 'The target must be at most 2048 characters')
      .regex(/^https?:\/\//i, 'The target must start with http:// or https://'),
    redirectStatusCode: z.union([z.literal(301), z.literal(302)]),
    redirectPreservePath: z.boolean(),
    enabled: z.boolean(),
    acmeResolverId: z.number().int().nullable(),
    customCertificateId: z.number().int().nullable(),
    forceHttps: z.boolean(),
    // Served on the default web and websecure entrypoints, and on the extra ones
    // listed in entrypointIds. A host is never on none.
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

export type RedirectFormValues = z.output<typeof redirectFormSchema>

/** The request fields a 400 can name that have an input on the form. */
export const redirectFormFields = [
  'domains',
  'redirectTarget',
  'redirectStatusCode',
  'redirectPreservePath',
  'enabled',
  'acmeResolverId',
  'customCertificateId',
  'forceHttps',
  'defaultEntrypoint',
  'entrypointIds',
] as const
export type RedirectFormField = (typeof redirectFormFields)[number]

/** What a new Redirection Host starts with (the API's defaults). */
export const newRedirectValues: RedirectFormValues = {
  domains: [],
  redirectTarget: '',
  redirectStatusCode: 301,
  redirectPreservePath: true,
  enabled: true,
  acmeResolverId: null,
  customCertificateId: null,
  forceHttps: false,
  defaultEntrypoint: true,
  entrypointIds: [],
}

export function redirectToFormValues(host: RedirectionHost | null): RedirectFormValues {
  if (!host) return { ...newRedirectValues, domains: [] }
  return {
    domains: [...host.domains],
    redirectTarget: host.redirectTarget,
    redirectStatusCode: host.redirectStatusCode,
    redirectPreservePath: host.redirectPreservePath,
    enabled: host.enabled,
    acmeResolverId: host.acmeResolverId,
    customCertificateId: host.customCertificateId,
    forceHttps: host.forceHttps,
    defaultEntrypoint: host.defaultEntrypoint,
    entrypointIds: [...host.entrypointIds],
  }
}

export function redirectValuesToInput(v: RedirectFormValues): RedirectionHostInput {
  const hasCertificate = v.acmeResolverId !== null || v.customCertificateId !== null
  return {
    domains: v.domains,
    redirectTarget: v.redirectTarget.trim(),
    redirectStatusCode: v.redirectStatusCode,
    redirectPreservePath: v.redirectPreservePath,
    enabled: v.enabled,
    acmeResolverId: v.acmeResolverId,
    customCertificateId: v.customCertificateId,
    // Never send an option the certificate does not allow: the server would
    // answer 400 for something the user cannot see.
    forceHttps: hasCertificate && v.forceHttps,
    defaultEntrypoint: v.defaultEntrypoint,
    entrypointIds: [...v.entrypointIds].sort((a, b) => a - b),
  }
}
