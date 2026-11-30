import { z } from 'zod'
import type { User, UserCreate, UserUpdate } from '@/api/client'

// Mirrors the user rules in api/openapi.yaml and internal/model/user.go. The
// server stays the final validator (a taken username, the last admin).

export const MIN_PASSWORD = 12
export const MAX_PASSWORD_BYTES = 72

/** The new-password rule: 12 characters at least, 72 bytes at most (bcrypt), nothing else. */
export function passwordProblem(p: string): string | null {
  if ([...p].length < MIN_PASSWORD) return `At least ${MIN_PASSWORD} characters`
  if (new TextEncoder().encode(p).length > MAX_PASSWORD_BYTES) {
    return `At most ${MAX_PASSWORD_BYTES} bytes`
  }
  return null
}

/** A password that must follow the rule. */
export const newPassword = z.string().superRefine((p, ctx) => {
  const problem = passwordProblem(p)
  if (problem) ctx.addIssue({ code: 'custom', message: problem })
})

const username = z
  .string()
  .trim()
  .min(1, 'Enter a username')
  .max(64, 'The username must be at most 64 characters')
const role = z.enum(['admin', 'viewer'])

/** Adding a user: every field is required. */
export const createUserSchema = z.object({ username, role, password: newPassword })

/** Editing: the username is shown but fixed; an empty password keeps the current one. */
export const editUserSchema = z.object({
  username: z.string(),
  role,
  password: z.string().superRefine((p, ctx) => {
    const problem = p === '' ? null : passwordProblem(p)
    if (problem) ctx.addIssue({ code: 'custom', message: problem })
  }),
})

export type UserFormValues = z.output<typeof createUserSchema>

/** The request fields a 400 or 409 can name that have an input on the form. */
export const userFormFields = ['username', 'role', 'password'] as const
export type UserFormField = (typeof userFormFields)[number]

export function userToFormValues(user: User | null): UserFormValues {
  if (!user) return { username: '', role: 'viewer', password: '' }
  return { username: user.username, role: user.role, password: '' }
}

export function valuesToCreate(v: UserFormValues): UserCreate {
  return { username: v.username.trim(), role: v.role, password: v.password }
}

export function valuesToUpdate(v: UserFormValues): UserUpdate {
  return v.password === '' ? { role: v.role } : { role: v.role, password: v.password }
}

/** Changing one's own password: the current one, the new one, and its confirmation. */
export const changePasswordSchema = z
  .object({
    currentPassword: z.string().min(1, 'Enter your current password'),
    newPassword,
    confirm: z.string(),
  })
  .refine((v) => v.newPassword === v.confirm, {
    path: ['confirm'],
    message: 'Passwords do not match',
  })
