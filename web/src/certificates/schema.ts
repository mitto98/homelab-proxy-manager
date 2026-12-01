import { z } from 'zod'
import type {
  CustomCertificate,
  CustomCertificateCreate,
  CustomCertificateUpdate,
} from '@/api/client'

// Mirrors only the simple rules of CustomCertificateCreate in api/openapi.yaml.
// The server stays the final validator (chain order, key match, expiry) and its
// errors are shown on the matching field.
export const certificateFormSchema = z.object({
  name: z.string().trim().min(1, 'Enter a name').max(64, 'The name must be at most 64 characters'),
  certificatePem: z.string().trim().min(1, 'Paste the certificate'),
  // Required for a new certificate; empty on an existing one keeps the stored key.
  privateKey: z.string(),
})
export type CertificateFormValues = z.output<typeof certificateFormSchema>

export const certificateFormFields = ['name', 'certificatePem', 'privateKey'] as const
export type CertificateFormField = (typeof certificateFormFields)[number]

export function certificateToFormValues(c: CustomCertificate | null): CertificateFormValues {
  return { name: c?.name ?? '', certificatePem: c?.certificatePem.trim() ?? '', privateKey: '' }
}

export function certificateValuesToCreate(v: CertificateFormValues): CustomCertificateCreate {
  return {
    name: v.name.trim(),
    certificatePem: v.certificatePem.trim(),
    privateKey: v.privateKey.trim(),
  }
}

/** The key is only sent when one was pasted: omitting it keeps the stored key. */
export function certificateValuesToUpdate(v: CertificateFormValues): CustomCertificateUpdate {
  const key = v.privateKey.trim()
  return {
    name: v.name.trim(),
    certificatePem: v.certificatePem.trim(),
    ...(key === '' ? {} : { privateKey: key }),
  }
}

export type ExpiryState = 'expired' | 'soon' | 'ok'

/** Certificates are never renewed automatically, so the UI warns 30 days ahead. */
export const EXPIRY_WARNING_DAYS = 30

export interface Expiry {
  state: ExpiryState
  /** Whole days left (rounded up); negative or zero once expired. */
  days: number
  label: string
}

export function expiryOf(notAfter: string, now: Date = new Date()): Expiry {
  const ms = new Date(notAfter).getTime() - now.getTime()
  const days = Math.ceil(ms / 86_400_000)
  if (ms <= 0) return { state: 'expired', days, label: 'expired' }
  const label = days === 1 ? 'expires in 1 day' : `expires in ${days} days`
  if (days <= EXPIRY_WARNING_DAYS) return { state: 'soon', days, label }
  return { state: 'ok', days, label: `valid for ${days} days` }
}

/** "2027-03-01", the date part of the expiry in UTC, for the table. */
export function expiryDate(notAfter: string): string {
  return notAfter.slice(0, 10)
}
