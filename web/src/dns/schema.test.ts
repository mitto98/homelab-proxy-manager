import { describe, expect, it } from 'vitest'
import type { DnsSettings } from '@/api/client'
import { buildInput, buildRows, choiceFor, NONE, OTHER, presets } from './schema'

const none: DnsSettings = { provider: '', variables: [], credentialsUnreadable: false }
const stored = (provider: string, ...names: string[]): DnsSettings => ({
  provider,
  variables: names.map((name) => ({ name, set: true })),
  credentialsUnreadable: false,
})

describe('presets', () => {
  it('offer Cloudflare, DigitalOcean, Hetzner and Route 53 with their variable names', () => {
    expect(
      Object.fromEntries(presets.map((p) => [p.label, p.variables.map((v) => v.name)])),
    ).toEqual({
      Cloudflare: ['CF_DNS_API_TOKEN', 'CF_ZONE_API_TOKEN'],
      DigitalOcean: ['DO_AUTH_TOKEN'],
      Hetzner: ['HETZNER_API_TOKEN'],
      'Route 53': [
        'AWS_ACCESS_KEY_ID',
        'AWS_SECRET_ACCESS_KEY',
        'AWS_REGION',
        'AWS_HOSTED_ZONE_ID',
      ],
    })
  })
})

describe('choiceFor', () => {
  it('maps the stored provider to a select option', () => {
    expect(choiceFor(none)).toBe(NONE)
    expect(choiceFor(stored('route53'))).toBe('route53')
    expect(choiceFor(stored('namecheap'))).toBe(OTHER)
  })
})

describe('buildRows', () => {
  it('lists the preset variables and marks the stored ones', () => {
    const rows = buildRows('cloudflare', stored('cloudflare', 'CF_DNS_API_TOKEN'))
    expect(rows.map((r) => [r.name, r.stored, r.required, r.fixed])).toEqual([
      ['CF_DNS_API_TOKEN', true, true, true],
      ['CF_ZONE_API_TOKEN', false, false, true],
    ])
    expect(rows.every((r) => r.value === '')).toBe(true)
  })

  it('does not treat values of another provider as stored', () => {
    const rows = buildRows('hetzner', stored('cloudflare', 'CF_DNS_API_TOKEN'))
    expect(rows.map((r) => [r.name, r.stored])).toEqual([['HETZNER_API_TOKEN', false]])
  })

  it('keeps stored variables a preset does not list', () => {
    const rows = buildRows('route53', stored('route53', 'AWS_PROFILE'))
    expect(rows.at(-1)).toMatchObject({ name: 'AWS_PROFILE', stored: true, fixed: false })
  })

  it('has one editable row per stored variable for Other', () => {
    expect(buildRows(OTHER, stored('namecheap', 'NAMECHEAP_API_USER'))).toMatchObject([
      { name: 'NAMECHEAP_API_USER', stored: true, fixed: false },
    ])
    expect(buildRows(NONE, stored('route53', 'AWS_REGION'))).toEqual([])
  })
})

describe('buildInput', () => {
  it('sends a provider and values for a preset', () => {
    const rows = buildRows('cloudflare', none)
    rows[0].value = 'tok'
    expect(buildInput('cloudflare', '', rows)).toEqual({
      input: { provider: 'cloudflare', variables: [{ name: 'CF_DNS_API_TOKEN', value: 'tok' }] },
    })
  })

  it('sends a stored variable without its value to keep it, and leaves out an empty optional one', () => {
    const rows = buildRows('cloudflare', stored('cloudflare', 'CF_DNS_API_TOKEN'))
    expect(buildInput('cloudflare', '', rows)).toEqual({
      input: { provider: 'cloudflare', variables: [{ name: 'CF_DNS_API_TOKEN' }] },
    })
  })

  it('asks for a missing required value, naming the variable', () => {
    expect(buildInput('hetzner', '', buildRows('hetzner', none))).toEqual({
      error: 'Enter a value for HETZNER_API_TOKEN',
    })
  })

  it('clears everything for None', () => {
    expect(buildInput(NONE, '', [])).toEqual({ input: { provider: '', variables: [] } })
  })

  it('needs a name for Other, trims it, and rejects duplicates and unnamed values', () => {
    expect(buildInput(OTHER, '  ', [])).toEqual({ error: 'Enter the DNS provider name' })
    const rows = buildRows(OTHER, none)
    expect(buildInput(OTHER, ' namecheap ', rows)).toEqual({
      input: { provider: 'namecheap', variables: [] },
    })
    const a = { ...buildRows(OTHER, stored('x', 'A'))[0], value: '1' }
    const b = { ...a, key: 99 }
    expect(buildInput(OTHER, 'x', [a, b])).toEqual({ error: 'The variable A is listed twice' })
    expect(buildInput(OTHER, 'x', [{ ...a, name: '' }])).toEqual({
      error: 'Enter a name for each variable that has a value',
    })
  })
})
