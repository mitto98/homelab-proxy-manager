import { describe, expect, it } from 'vitest'
import {
  changePasswordSchema,
  createUserSchema,
  editUserSchema,
  passwordProblem,
  valuesToCreate,
  valuesToUpdate,
} from './schema'

describe('passwordProblem', () => {
  it('counts characters for the minimum and bytes for the maximum', () => {
    expect(passwordProblem('p'.repeat(11))).toBe('At least 12 characters')
    expect(passwordProblem('p'.repeat(12))).toBeNull()
    expect(passwordProblem('é'.repeat(12))).toBeNull() // 12 characters, 24 bytes
    expect(passwordProblem('é'.repeat(36))).toBeNull() // 72 bytes
    expect(passwordProblem('é'.repeat(37))).toBe('At most 72 bytes')
    expect(passwordProblem('p'.repeat(72))).toBeNull()
    expect(passwordProblem('p'.repeat(73))).toBe('At most 72 bytes')
  })
  it('has no composition rule', () => {
    expect(passwordProblem(' '.repeat(12))).toBeNull()
  })
})

describe('user form schemas', () => {
  const ok = { username: ' ann ', role: 'viewer' as const, password: 'p'.repeat(12) }

  it('requires a username, a valid role and a password to create', () => {
    expect(createUserSchema.safeParse(ok).success).toBe(true)
    expect(createUserSchema.safeParse({ ...ok, username: '  ' }).success).toBe(false)
    expect(createUserSchema.safeParse({ ...ok, username: 'u'.repeat(65) }).success).toBe(false)
    expect(createUserSchema.safeParse({ ...ok, role: 'root' }).success).toBe(false)
    expect(createUserSchema.safeParse({ ...ok, password: 'p'.repeat(11) }).success).toBe(false)
    expect(createUserSchema.safeParse({ ...ok, password: '' }).success).toBe(false)
  })

  it('lets an edit leave the password empty but not short', () => {
    expect(editUserSchema.safeParse({ ...ok, password: '' }).success).toBe(true)
    expect(editUserSchema.safeParse({ ...ok, password: 'short' }).success).toBe(false)
    expect(editUserSchema.safeParse({ ...ok, password: 'p'.repeat(12) }).success).toBe(true)
  })

  it('builds the requests: trimmed username, password only when typed', () => {
    expect(valuesToCreate({ ...ok })).toEqual({
      username: 'ann',
      role: 'viewer',
      password: 'p'.repeat(12),
    })
    expect(valuesToUpdate({ ...ok, password: '' })).toEqual({ role: 'viewer' })
    expect(valuesToUpdate(ok)).toEqual({ role: 'viewer', password: 'p'.repeat(12) })
  })

  it('checks the confirmation when changing one’s own password', () => {
    const base = { currentPassword: 'old', newPassword: 'p'.repeat(12), confirm: 'p'.repeat(12) }
    expect(changePasswordSchema.safeParse(base).success).toBe(true)
    expect(changePasswordSchema.safeParse({ ...base, confirm: 'other' }).success).toBe(false)
    expect(changePasswordSchema.safeParse({ ...base, currentPassword: '' }).success).toBe(false)
    expect(
      changePasswordSchema.safeParse({ ...base, newPassword: 'short', confirm: 'short' }).success,
    ).toBe(false)
  })
})
