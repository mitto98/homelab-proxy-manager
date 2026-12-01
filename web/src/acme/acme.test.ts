import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it } from 'vitest'
import {
  challengeHelp,
  challengeLabel,
  resolverFormSchema,
  resolverToFormValues,
  resolverValuesToInput,
  settingsToFormValues,
  settingsValuesToInput,
} from './schema'
import { ApiError, createApi } from '@/api/client'
import { TRAEFIK_RESTARTED_MESSAGE, useNoticesStore } from '@/stores/notices'
import { json, mockApi } from '@/test/helpers'

const messages = (v: unknown) => {
  const r = resolverFormSchema.safeParse(v)
  return r.success ? [] : r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`)
}

describe('resolverFormSchema', () => {
  const valid = { name: 'prod', email: 'a@example.com', challenge: 'http', useStaging: false }

  it('accepts a valid resolver', () => {
    expect(messages(valid)).toEqual([])
    expect(messages({ ...valid, challenge: 'tls' })).toEqual([])
  })

  it('rejects the missing basics and any unknown challenge', () => {
    expect(messages({ ...valid, name: '  ' })).toEqual(['name: Enter a name'])
    expect(messages({ ...valid, name: 'a'.repeat(65) })).toEqual([
      'name: The name must be at most 64 characters',
    ])
    expect(messages({ ...valid, email: '' })).toEqual(['email: Enter a contact email'])
    // Whether dns is allowed depends on the settings; the server checks that.
    expect(messages({ ...valid, challenge: 'dns' })).toEqual([])
    expect(messages({ ...valid, challenge: 'smtp' as 'dns' })).toHaveLength(1)
  })

  it('maps between a resolver, the form and the request', () => {
    expect(resolverToFormValues(null, 'me@example.com')).toEqual({
      name: '',
      email: 'me@example.com',
      challenge: 'http',
      useStaging: false,
    })
    const r = {
      id: 1,
      name: 'prod',
      email: 'a@example.com',
      challenge: 'tls' as const,
      useStaging: true,
      createdAt: '',
      updatedAt: '',
    }
    expect(resolverToFormValues(r)).toEqual({
      name: 'prod',
      email: 'a@example.com',
      challenge: 'tls',
      useStaging: true,
    })
    expect(
      resolverValuesToInput({
        ...valid,
        name: ' prod ',
        email: ' a@example.com ',
        challenge: 'tls',
        useStaging: true,
      }),
    ).toEqual({ name: 'prod', email: 'a@example.com', challenge: 'tls', useStaging: true })
  })

  it('names the challenges and what each needs', () => {
    expect(challengeLabel('http')).toBe('HTTP-01')
    expect(challengeLabel('tls')).toBe('TLS-ALPN-01')
    expect(challengeHelp('http')).toContain('port 80')
    expect(challengeHelp('tls')).toContain('port 443')
  })
})

describe('settings form mapping', () => {
  it('turns the resolver select into an id or null', () => {
    expect(settingsToFormValues({ defaultAcmeEmail: 'a@b.c', defaultResolverId: 3 })).toEqual({
      defaultAcmeEmail: 'a@b.c',
      defaultResolverId: '3',
    })
    expect(settingsToFormValues({ defaultAcmeEmail: '', defaultResolverId: null })).toEqual({
      defaultAcmeEmail: '',
      defaultResolverId: '',
    })
    expect(settingsValuesToInput({ defaultAcmeEmail: ' a@b.c ', defaultResolverId: '3' })).toEqual({
      defaultAcmeEmail: 'a@b.c',
      defaultResolverId: 3,
    })
    expect(settingsValuesToInput({ defaultAcmeEmail: '', defaultResolverId: '' })).toEqual({
      defaultAcmeEmail: '',
      defaultResolverId: null,
    })
  })
})

describe('notices store', () => {
  beforeEach(() => setActivePinia(createPinia()))

  it('shows the restart message and clears it again', () => {
    const n = useNoticesStore()
    expect(n.message).toBeNull()
    n.traefikRestarted(true)
    expect(n.message).toBe(TRAEFIK_RESTARTED_MESSAGE)
    expect(TRAEFIK_RESTARTED_MESSAGE).toBe('Traefik restarted to apply TLS settings')
    n.dismiss()
    expect(n.message).toBeNull()
  })

  it('a change that did not restart Traefik clears an older notice', () => {
    const n = useNoticesStore()
    n.traefikRestarted(true)
    n.traefikRestarted(false)
    expect(n.message).toBeNull()
  })
})

describe('api client resolvers', () => {
  const r = {
    id: 1,
    name: 'prod',
    email: 'a@example.com',
    challenge: 'http',
    useStaging: false,
    createdAt: '2026-01-01T00:00:00Z',
    updatedAt: '2026-01-01T00:00:00Z',
  }

  it('reports the X-Traefik-Restarted header of a mutation', async () => {
    for (const [header, want] of [
      ['true', true],
      ['false', false],
      [null, false],
    ] as const) {
      mockApi({
        'POST /api/acme-resolvers': () =>
          new Response(JSON.stringify(r), {
            status: 201,
            headers: {
              'Content-Type': 'application/json',
              ...(header === null ? {} : { 'X-Traefik-Restarted': header }),
            },
          }),
      })
      const got = await createApi().createResolver({
        name: 'prod',
        email: 'a@example.com',
        challenge: 'http',
        useStaging: false,
      })
      expect(got.traefikRestarted).toBe(want)
      expect(got.data.id).toBe(1)
    }
  })

  it('keeps the domains of a refused deletion on the ApiError', async () => {
    mockApi({
      'DELETE /api/acme-resolvers/1': () =>
        json(409, { error: 'in use', domains: ['a.example.com', 'b.example.com'] }),
    })
    const err = await createApi()
      .deleteResolver(1)
      .catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 409, domains: ['a.example.com', 'b.example.com'] })
  })

  it('sends the settings with an explicit null default resolver', async () => {
    const { calls } = mockApi({
      'PUT /api/settings': () => json(200, { defaultAcmeEmail: '', defaultResolverId: null }),
    })
    await createApi().updateSettings({ defaultAcmeEmail: '', defaultResolverId: null })
    expect(calls[0]?.body).toEqual({ defaultAcmeEmail: '', defaultResolverId: null })
  })
})
