import { z } from 'zod'

// Mirrors only the simple rules of the authority requests in api/openapi.yaml;
// the server stays the final validator and its errors show on the matching field.
const name = z
  .string()
  .trim()
  .min(1, 'Enter a name')
  .max(64, 'The name must be at most 64 characters')

export const generateAuthoritySchema = z.object({
  name,
  commonName: z
    .string()
    .trim()
    .min(1, 'Enter a common name')
    .max(64, 'The common name must be at most 64 characters'),
  validityYears: z.coerce
    .number()
    .int('Whole years only')
    .min(1, 'At least 1 year')
    .max(30, 'At most 30 years'),
})
export type GenerateAuthorityValues = z.output<typeof generateAuthoritySchema>

export const uploadAuthoritySchema = z.object({
  name,
  certificatePem: z.string().trim().min(1, 'Paste the CA certificate'),
  privateKey: z.string().trim().min(1, 'Paste the CA private key'),
})
export type UploadAuthorityValues = z.output<typeof uploadAuthoritySchema>

const validityDays = z.coerce
  .number()
  .int('Whole days only')
  .min(1, 'At least 1 day')
  .max(825, 'At most 825 days')

export const issueCertificateSchema = z.object({
  name,
  domains: z.string().trim().min(1, 'Enter at least one domain or IP address'),
  validityDays,
})
export type IssueCertificateValues = z.output<typeof issueCertificateSchema>

export const reissueSchema = z.object({ validityDays })

/** Domains typed one per line or separated by commas or spaces. */
export function splitDomains(text: string): string[] {
  return text
    .split(/[\s,]+/)
    .map((d) => d.trim())
    .filter((d) => d !== '')
}
