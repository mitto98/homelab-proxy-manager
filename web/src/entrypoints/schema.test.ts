import { describe, expect, it } from 'vitest'
import {
  entrypointFormSchema,
  entrypointToFormValues,
  entrypointValuesToInput,
  entrypointNames,
  newHostEntrypointIds,
  toggleEntrypointId,
} from './schema'
import type { Entrypoint } from '@/api/client'

const valid = {
  name: 'external',
  bindIp: '192.168.1.5',
  httpPort: null,
  httpsPort: 8443,
  publicHttpsPort: 443,
}

const messages = (v: unknown) => {
  const r = entrypointFormSchema.safeParse(v)
  return r.success ? [] : r.error.issues.map((i) => `${i.path.join('.')}: ${i.message}`)
}

describe('entrypointFormSchema', () => {
  it('accepts a valid entrypoint', () => {
    expect(messages(valid)).toEqual([])
  })

  it('needs a name of at most 64 characters, trimmed', () => {
    expect(messages({ ...valid, name: '   ' })).toEqual(['name: Enter a name'])
    expect(messages({ ...valid, name: 'a'.repeat(65) })).toEqual([
      'name: The name must be at most 64 characters',
    ])
    expect(messages({ ...valid, name: 'a'.repeat(64) })).toEqual([])
    const r = entrypointFormSchema.parse({ ...valid, name: '  edge  ' })
    expect(r.name).toBe('edge')
  })

  it('accepts a blank bind address (every interface) and IPv4 or IPv6 literals', () => {
    for (const bindIp of ['', '  ', '10.0.0.1', '255.255.255.255', '::1', '2001:db8::1']) {
      expect(messages({ ...valid, bindIp })).toEqual([])
    }
  })

  it('refuses anything that is not an IP literal', () => {
    const msg = 'bindIp: Enter an IP address, or leave it empty for every interface'
    for (const bindIp of [
      'nas.local',
      '192.168.1.300',
      '1.2.3',
      '192.168.01.1',
      'fe80::1%eth0',
      '[::1]',
    ]) {
      expect(messages({ ...valid, bindIp })).toEqual([msg])
    }
  })

  it('needs an HTTPS port from 1 to 65535, also from a number input string', () => {
    for (const httpsPort of [0, 65536, -1, '']) {
      expect(messages({ ...valid, httpsPort })).toEqual([
        'httpsPort: The port must be between 1 and 65535',
      ])
    }
    expect(messages({ ...valid, httpsPort: 1.5 })).toEqual([
      'httpsPort: The port must be a whole number',
    ])
    expect(messages({ ...valid, httpsPort: '8443' })).toEqual([])
  })

  it('makes the HTTP port optional: empty means no plain-HTTP listener', () => {
    expect(messages({ ...valid, httpPort: '' })).toEqual([])
    expect(entrypointFormSchema.parse({ ...valid, httpPort: '' }).httpPort).toBeNull()
    expect(entrypointFormSchema.parse({ ...valid, httpPort: null }).httpPort).toBeNull()
    expect(messages({ ...valid, httpPort: 80 })).toEqual([])
    expect(messages({ ...valid, httpPort: 0 })).toEqual([
      'httpPort: The port must be between 1 and 65535',
    ])
    expect(messages({ ...valid, httpPort: 65536 })).toEqual([
      'httpPort: The port must be between 1 and 65535',
    ])
  })

  it('refuses an HTTP port equal to the HTTPS port', () => {
    expect(messages({ ...valid, httpPort: 8443, httpsPort: 8443 })).toEqual([
      'httpPort: The HTTP and HTTPS ports must differ',
    ])
  })

  it('makes the public HTTPS port optional: empty means the same as the HTTPS port (0)', () => {
    expect(entrypointFormSchema.parse({ ...valid, publicHttpsPort: '' }).publicHttpsPort).toBe(0)
    expect(messages({ ...valid, publicHttpsPort: 0 })).toEqual([])
    expect(messages({ ...valid, publicHttpsPort: 65535 })).toEqual([])
    expect(messages({ ...valid, publicHttpsPort: -1 })).toHaveLength(1)
    expect(messages({ ...valid, publicHttpsPort: 65536 })).toHaveLength(1)
  })
})

describe('entrypoint form values', () => {
  const stored: Entrypoint = {
    id: 4,
    name: 'external',
    bindIp: '192.168.1.5',
    httpPort: 8080,
    httpsPort: 8443,
    publicHttpsPort: 443,
    createdAt: '',
    updatedAt: '',
  }

  it('starts a new entrypoint with HTTPS only on 8443, every interface', () => {
    expect(entrypointToFormValues(null)).toEqual({
      name: '',
      bindIp: '',
      httpPort: null,
      httpsPort: 8443,
      publicHttpsPort: 0,
    })
  })

  it('copies a stored entrypoint into the form and back into the request', () => {
    const values = entrypointToFormValues(stored)
    expect(values).toEqual({
      name: 'external',
      bindIp: '192.168.1.5',
      httpPort: 8080,
      httpsPort: 8443,
      publicHttpsPort: 443,
    })
    expect(entrypointValuesToInput(values)).toEqual({
      name: 'external',
      bindIp: '192.168.1.5',
      httpPort: 8080,
      httpsPort: 8443,
      publicHttpsPort: 443,
    })
  })

  it('trims the name and bind address of the request', () => {
    expect(
      entrypointValuesToInput({
        name: ' external ',
        bindIp: ' 10.0.0.2 ',
        httpPort: null,
        httpsPort: 8443,
        publicHttpsPort: 0,
      }),
    ).toEqual({
      name: 'external',
      bindIp: '10.0.0.2',
      httpPort: null,
      httpsPort: 8443,
      publicHttpsPort: 0,
    })
  })
})

describe('host entrypoint helpers', () => {
  const list: Entrypoint[] = [
    {
      id: 1,
      name: 'lan',
      bindIp: '',
      httpPort: null,
      httpsPort: 9443,
      publicHttpsPort: 0,
      createdAt: '',
      updatedAt: '',
    },
    {
      id: 2,
      name: 'wan',
      bindIp: '',
      httpPort: null,
      httpsPort: 8443,
      publicHttpsPort: 443,
      createdAt: '',
      updatedAt: '',
    },
  ]

  it('names the entrypoints of a host, in the order the host lists them', () => {
    expect(entrypointNames([2, 1], list)).toEqual(['wan', 'lan'])
    expect(entrypointNames([], list)).toEqual([])
    expect(entrypointNames([7], list)).toEqual(['Entrypoint 7'])
  })

  it('starts a new host on the first entrypoint, and on none when there is none', () => {
    expect(newHostEntrypointIds(list)).toEqual([list[0].id])
    expect(newHostEntrypointIds([])).toEqual([])
  })

  it('adds or removes one entrypoint id, keeping the list sorted without duplicates', () => {
    expect(toggleEntrypointId([], 2, true)).toEqual([2])
    expect(toggleEntrypointId([2], 1, true)).toEqual([1, 2])
    expect(toggleEntrypointId([1, 2], 1, true)).toEqual([1, 2])
    expect(toggleEntrypointId([1, 2], 1, false)).toEqual([2])
  })
})
