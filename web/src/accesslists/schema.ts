import { z } from 'zod'
import type { AccessList, AccessListInput } from '@/api/client'

// Mirrors the simple rules of AccessListInput in api/openapi.yaml and
// internal/model/accesslist.go. The server stays the final validator (CIDR
// syntax, a name already taken) and its errors are shown on the matching field.

const MIN_PASSWORD = 12
const MAX_PASSWORD_BYTES = 72

/** One row of the users section. `existing` rows keep their password when it is left empty. */
export const userRowSchema = z
  .object({
    username: z.string().trim().min(1, 'Enter a username').max(64, 'At most 64 characters'),
    password: z.string(),
    existing: z.boolean(),
  })
  .superRefine((u, ctx) => {
    if (u.username.includes(':')) {
      ctx.addIssue({ code: 'custom', path: ['username'], message: 'A username cannot contain ":"' })
    }
    if (u.existing && u.password === '') return
    if ([...u.password].length < MIN_PASSWORD) {
      ctx.addIssue({
        code: 'custom',
        path: ['password'],
        message: `The password must be at least ${MIN_PASSWORD} characters`,
      })
    } else if (new TextEncoder().encode(u.password).length > MAX_PASSWORD_BYTES) {
      ctx.addIssue({
        code: 'custom',
        path: ['password'],
        message: `The password must be at most ${MAX_PASSWORD_BYTES} bytes`,
      })
    }
  })

export const accessListFormSchema = z.object({
  name: z.string().trim().min(1, 'Enter a name').max(64, 'The name must be at most 64 characters'),
  users: z.array(userRowSchema),
  rules: z.array(z.string().trim().min(1)),
})

export type AccessListFormValues = z.output<typeof accessListFormSchema>
export type UserRow = AccessListFormValues['users'][number]

/** The request fields a 400 or 409 can name that have a place on the form. */
export const accessListFormFields = ['name', 'users', 'rules'] as const
export type AccessListFormField = (typeof accessListFormFields)[number]

export function accessListToFormValues(list: AccessList | null): AccessListFormValues {
  if (!list) return { name: '', users: [], rules: [] }
  return {
    name: list.name,
    users: list.users.map((u) => ({ username: u.username, password: '', existing: true })),
    rules: [...list.rules],
  }
}

export function accessListValuesToInput(v: AccessListFormValues): AccessListInput {
  return {
    name: v.name.trim(),
    users: v.users.map((u) => {
      const username = u.username.trim()
      // An empty password on an existing user means "keep the stored one".
      return u.password === '' ? { username } : { username, password: u.password }
    }),
    rules: v.rules.map((r) => r.trim()),
  }
}

/** True when the list restricts nothing: no users and no rules. */
export function isUnrestricted(list: { users: unknown[]; rules: unknown[] }): boolean {
  return list.users.length === 0 && list.rules.length === 0
}

/** The wording shown wherever an empty list appears. */
export const NO_RESTRICTION = 'No restriction active: anyone can reach hosts that use this list.'

/** A plain-language description of what a list demands, for the host form and summary. */
export function describeAccess(list: AccessList): string {
  if (isUnrestricted(list)) return 'No restriction active (the list is empty)'
  const parts: string[] = []
  if (list.rules.length > 0) {
    parts.push(`come from ${list.rules.join(', ')}`)
  }
  if (list.users.length > 0) {
    parts.push("sign in with one of the list's users")
  }
  return `Requests must ${parts.join(' and ')}`
}
