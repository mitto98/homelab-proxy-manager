import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import HostsTable from './HostsTable.vue'
import type { Host, HostStatus } from '@/api/client'
import { signedInPinia } from '@/test/helpers'
import { defaultEntrypoint, host } from '@/test/hosts'

const hosts = [
  host({ id: 1 }),
  host({
    id: 2,
    domains: ['nas.example.com', 'files.example.com', 'dav.example.com'],
    upstreamScheme: 'https',
    upstreamHost: 'nas',
    upstreamPort: 5001,
    enabled: false,
  }),
]

const mountTable = (list: Host[] = hosts) =>
  mount(HostsTable, { props: { hosts: list }, global: { plugins: [signedInPinia()] } })
const rowTexts = (w: ReturnType<typeof mountTable>) =>
  w.findAll('tbody tr').map((r) => r.text().replace(/\s+/g, ' '))

describe('HostsTable', () => {
  it('has the Domains, Upstream, Entrypoints and Status columns and an Edit action', () => {
    const w = mountTable()
    expect(w.findAll('thead th').map((h) => h.text())).toEqual([
      'Domains',
      'Upstream',
      'Entrypoints',
      'Status',
      'Actions',
    ])
    expect(w.findAll('tbody tr')).toHaveLength(2)
    expect(w.findAll('button[aria-label^="Edit "]')).toHaveLength(2)
  })

  it('shows the first domain with a +n badge listing all domains', () => {
    const w = mountTable()
    const [single, multi] = w.findAll('tbody tr')
    expect(single!.text()).toContain('app.example.com')
    expect(single!.find('[data-slot=badge][title]').exists()).toBe(false)
    expect(multi!.text()).toContain('nas.example.com')
    expect(multi!.text()).not.toContain('files.example.com')
    const badge = multi!.get('[data-slot=badge][title]')
    expect(badge.text()).toBe('+2')
    expect(badge.attributes('title')).toBe('nas.example.com\nfiles.example.com\ndav.example.com')
  })

  it('sorts by the first domain, ascending, also when the hosts change', async () => {
    const w = mountTable([
      host({ id: 1, domains: ['c.example.com', 'a.example.com'] }),
      host({ id: 2, domains: ['b.example.com'] }),
      host({ id: 3, domains: ['d.example.com'] }),
    ])
    const ids = () => w.findAll('tbody tr').map((r) => r.attributes('data-testid'))
    expect(ids()).toEqual(['host-row-2', 'host-row-1', 'host-row-3'])
    await w.setProps({
      hosts: [host({ id: 3, domains: ['d.example.com'] }), host({ id: 4, domains: ['a.test'] })],
    })
    expect(ids()).toEqual(['host-row-4', 'host-row-3'])
  })

  it('names the entrypoints a host is served on in their own column', () => {
    const external = { ...defaultEntrypoint, id: 2, name: 'external' }
    const cell = (ids: number[], entrypoints?: (typeof defaultEntrypoint)[]) =>
      mount(HostsTable, {
        props: { hosts: [host({ id: 1, entrypointIds: ids })], entrypoints },
        global: { plugins: [signedInPinia()] },
      }).findAll('tbody td')[2]!
    const names = (c: ReturnType<typeof cell>) =>
      c.findAll('[data-testid=entrypoint-name]').map((n) => n.text())

    expect(names(cell([1], [defaultEntrypoint]))).toEqual(['default'])
    expect(names(cell([1, 2], [defaultEntrypoint, external]))).toEqual(['default', 'external'])
    expect(names(cell([9], [defaultEntrypoint]))).toEqual(['Entrypoint 9'])
    expect(cell([1]).text()).toBe('—')
  })

  it('shows the upstream as scheme://host:port in monospace', () => {
    const cell = mountTable().findAll('tbody tr')[1]!.findAll('td')[1]!
    expect(cell.text()).toBe('https://nas:5001')
    expect(cell.get('span').classes()).toContain('font-mono')
  })

  it('without a status answer shows disabled for a disabled host and unknown for the rest', () => {
    const rows = mountTable().findAll('tbody tr')
    expect(rows[0]!.findAll('td')[3]!.text()).toBe('unknown')
    expect(rows[1]!.findAll('td')[3]!.text()).toBe('disabled')
  })

  describe('status from the server', () => {
    const st = (over: Partial<HostStatus> & { state: HostStatus['state'] }): HostStatus => ({
      hostId: 1,
      message: '',
      applying: false,
      ...over,
    })
    const first = (s: HostStatus) =>
      mount(HostsTable, {
        props: { hosts: [host({ id: 1 })], statuses: { 1: s } },
        global: { plugins: [signedInPinia()] },
      }).get('tbody tr')

    it.each([
      ['active', 'active', 'emerald'],
      ['warning', 'warning', 'amber'],
      ['failed', 'failed', 'red'],
      ['disabled', 'disabled', null],
      ['unknown', 'unknown', null],
    ] as const)('shows a %s badge', (state, label, colour) => {
      const badge = first(st({ state, message: state === 'failed' ? 'boom' : '' })).get(
        '[data-testid=status-badge]',
      )
      expect(badge.text()).toBe(label)
      expect(badge.attributes('data-status')).toBe(state)
      if (colour) expect(badge.classes().join(' ')).toContain(colour)
    })

    it('shows "applying" with a spinner for an active host that is applying', () => {
      const row = first(st({ state: 'active', applying: true, message: 'Applying changes' }))
      const badge = row.get('[data-testid=status-badge]')
      expect(badge.text()).toBe('applying')
      expect(badge.find('.animate-spin').exists()).toBe(true)
    })

    it('puts an error icon with the message as tooltip on a failed row', () => {
      const msg = 'middleware "x@file" does not exist\nsecond error'
      const icon = first(st({ state: 'failed', message: msg })).get('[data-testid=status-icon]')
      expect(icon.attributes('title')).toBe(msg)
      expect(icon.attributes('aria-label')).toBe(msg)
    })

    it('puts a warning icon on a warning row that has a message', () => {
      const icon = first(
        st({ state: 'warning', message: 'upstream not reachable: connection refused' }),
      ).get('[data-testid=status-icon]')
      expect(icon.attributes('title')).toBe('upstream not reachable: connection refused')
    })

    it('has no icon for active, disabled or unknown rows', () => {
      for (const state of ['active', 'disabled', 'unknown'] as const) {
        expect(first(st({ state })).find('[data-testid=status-icon]').exists()).toBe(false)
      }
    })
  })

  it('emits edit with the host and add from the buttons', async () => {
    const w = mountTable()
    await w.get('button[aria-label^="Edit "]').trigger('click')
    expect(w.emitted('edit')?.[0]).toEqual([hosts[0]])
    await w
      .findAll('button')
      .find((b) => b.text() === 'Add Proxy Host')!
      .trigger('click')
    expect(w.emitted('add')).toHaveLength(1)
  })

  it('filters by any domain, case-insensitively, and restores on clearing', async () => {
    const w = mountTable()
    const search = w.get('input[type=search]')
    await search.setValue('FILES.exa')
    expect(rowTexts(w)).toHaveLength(1)
    expect(rowTexts(w)[0]).toContain('nas.example.com')
    await search.setValue('  app  ')
    expect(rowTexts(w)).toHaveLength(1)
    expect(rowTexts(w)[0]).toContain('app.example.com')
    await search.setValue('')
    expect(rowTexts(w)).toHaveLength(2)
  })

  it('says so when the search matches nothing', async () => {
    const w = mountTable()
    await w.get('input[type=search]').setValue('nope')
    expect(w.text()).toContain('No hosts match "nope"')
  })

  it('shows a plain empty state with no hosts', () => {
    const w = mountTable([])
    expect(w.text()).toContain('No proxy hosts yet')
    expect(w.text()).toContain('Add Proxy Host')
  })

  it('marks only the hosts that have a certificate with a TLS indicator', () => {
    const w = mountTable([
      host({ id: 1 }),
      host({ id: 2, domains: ['b.example.com'], acmeResolverId: 1 }),
      host({ id: 3, domains: ['c.example.com'], acmeResolverId: 1, forceHttps: true }),
      host({ id: 4, domains: ['d.example.com'], customCertificateId: 2 }),
    ])
    const [plain, tls, forced, custom] = w.findAll('tbody tr')
    expect(custom!.get('[data-testid=tls-indicator]').text()).toBe('TLS')
    expect(plain!.find('[data-testid=tls-indicator]').exists()).toBe(false)
    expect(tls!.get('[data-testid=tls-indicator]').text()).toBe('TLS')
    expect(tls!.get('[data-testid=tls-indicator]').attributes('title')).toBe(
      'HTTPS with a certificate',
    )
    expect(forced!.get('[data-testid=tls-indicator]').attributes('title')).toContain(
      'HTTP is redirected',
    )
  })
})
