import { describe, expect, it } from 'vitest'
import { statusView } from './status'
import { host } from '@/test/hosts'

describe('statusView', () => {
  it('knows a disabled host without an answer, and calls other hosts unknown', () => {
    expect(statusView(host({ id: 1, enabled: false }), undefined).kind).toBe('disabled')
    expect(statusView(host({ id: 1 }), undefined).kind).toBe('unknown')
  })

  it('passes the server state and message through', () => {
    const v = statusView(host({ id: 1 }), {
      hostId: 1,
      state: 'failed',
      message: 'a\nb',
      applying: false,
    })
    expect(v).toEqual({ kind: 'failed', label: 'failed', message: 'a\nb' })
  })

  it('turns active plus applying into its own state, but only for active', () => {
    const s = { hostId: 1, message: 'Applying changes', applying: true }
    expect(statusView(host({ id: 1 }), { ...s, state: 'active' }).kind).toBe('applying')
    expect(statusView(host({ id: 1 }), { ...s, state: 'failed' }).kind).toBe('failed')
  })
})
