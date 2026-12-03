import { describe, expect, it } from 'vitest'
import {
  accessListFormSchema,
  accessListToFormValues,
  accessListValuesToInput,
  describeAccess,
  isUnrestricted,
} from './schema'
import type { AccessList } from '@/api/client'

const list: AccessList = {
  id: 1,
  name: 'Family',
  users: [{ username: 'alice' }],
  rules: ['10.0.0.0/8', '192.168.0.0/16'],
  hostCount: 0,
}
const messages = (v: unknown) => {
  const r = accessListFormSchema.safeParse(v)
  return r.success ? [] : r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`)
}
const row = (over = {}) => ({
  username: 'bob',
  password: 'correct horse battery',
  existing: false,
  ...over,
})

describe('accessListFormSchema', () => {
  it('accepts an empty list: it just restricts nothing', () => {
    expect(messages({ name: 'Open', users: [], rules: [] })).toEqual([])
  })

  it('requires a name of at most 64 characters', () => {
    expect(messages({ name: ' ', users: [], rules: [] })).toEqual(['name: Enter a name'])
    expect(messages({ name: 'a'.repeat(65), users: [], rules: [] })).toHaveLength(1)
  })

  it('requires a long enough password for a new user, but not for an existing one', () => {
    expect(messages({ name: 'x', users: [row({ password: 'short' })], rules: [] })).toEqual([
      'users.0.password: The password must be at least 12 characters',
    ])
    expect(
      messages({ name: 'x', users: [row({ password: '', existing: true })], rules: [] }),
    ).toEqual([])
    // A changed password on an existing user is checked like a new one.
    expect(
      messages({ name: 'x', users: [row({ password: 'short', existing: true })], rules: [] }),
    ).toHaveLength(1)
  })

  it('refuses a password longer than the 72 bytes bcrypt reads', () => {
    expect(messages({ name: 'x', users: [row({ password: 'é'.repeat(37) })], rules: [] })).toEqual([
      'users.0.password: The password must be at most 72 bytes',
    ])
  })

  it('refuses an empty username and one with a colon', () => {
    expect(messages({ name: 'x', users: [row({ username: ' ' })], rules: [] })).toEqual([
      'users.0.username: Enter a username',
    ])
    expect(messages({ name: 'x', users: [row({ username: 'a:b' })], rules: [] })).toEqual([
      'users.0.username: A username cannot contain ":"',
    ])
  })
})

describe('form values and payload', () => {
  it('starts a new list empty', () => {
    expect(accessListToFormValues(null)).toEqual({ name: '', users: [], rules: [] })
  })

  it('opens an existing list with its users as existing rows without passwords', () => {
    expect(accessListToFormValues(list)).toEqual({
      name: 'Family',
      users: [{ username: 'alice', password: '', existing: true }],
      rules: ['10.0.0.0/8', '192.168.0.0/16'],
    })
  })

  it('sends a password only when one was typed', () => {
    expect(
      accessListValuesToInput({
        name: ' Family ',
        users: [
          { username: 'alice', password: '', existing: true },
          { username: ' bob ', password: 'correct horse battery', existing: false },
        ],
        rules: [' 10.0.0.0/8 '],
      }),
    ).toEqual({
      name: 'Family',
      users: [{ username: 'alice' }, { username: 'bob', password: 'correct horse battery' }],
      rules: ['10.0.0.0/8'],
    })
  })
})

describe('describeAccess', () => {
  it('says that an empty list restricts nothing', () => {
    expect(isUnrestricted({ users: [], rules: [] })).toBe(true)
    expect(describeAccess({ ...list, users: [], rules: [] })).toContain('No restriction active')
  })

  it('names the demands of rules only, users only and both', () => {
    expect(describeAccess({ ...list, users: [] })).toBe(
      'Requests must come from 10.0.0.0/8, 192.168.0.0/16',
    )
    expect(describeAccess({ ...list, rules: [] })).toBe(
      "Requests must sign in with one of the list's users",
    )
    expect(describeAccess(list)).toBe(
      "Requests must come from 10.0.0.0/8, 192.168.0.0/16 and sign in with one of the list's users",
    )
  })
})
