import { QueryClient, VueQueryPlugin, focusManager } from '@tanstack/vue-query'
import { mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { backoff, useHostStatusesQuery, useSystemStatusQuery } from './queries'
import { json, mockApi } from '@/test/helpers'

const status = (applying = false) => ({
  hostId: 1,
  state: 'active',
  message: applying ? 'Applying changes' : '',
  applying,
})

// Mirrors the real client's defaults (no retry, no refetch on focus); the two
// status queries must override the latter themselves.
// Every test's component is unmounted afterwards: a leftover observer would keep
// polling the next test's fetch mock and distort its call count.
const mounted: { unmount(): void }[] = []
function mountQuery(use: () => unknown) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false, refetchOnWindowFocus: false } },
  })
  const wrapper = mount(
    defineComponent({
      setup() {
        use()
        return () => null
      },
    }),
    { global: { plugins: [[VueQueryPlugin, { queryClient }]] } },
  )
  mounted.push(wrapper)
  return { wrapper, queryClient }
}

function setVisibility(state: 'visible' | 'hidden') {
  Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state })
  document.dispatchEvent(new Event('visibilitychange', { bubbles: true })) // bubbles, as in a browser
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => {
  mounted.splice(0).forEach((w) => w.unmount())
  vi.useRealTimers()
  setVisibility('visible')
  focusManager.setFocused(undefined)
})

describe('backoff', () => {
  it('doubles from 10 s and stops at 60 s', () => {
    expect([0, 1, 2, 3, 4, 10].map((n) => backoff(n))).toEqual([
      10_000, 20_000, 40_000, 60_000, 60_000, 60_000,
    ])
  })
})

describe('host status polling', () => {
  it('fetches at once, then every 10 s', async () => {
    const { calls } = mockApi({ 'GET /api/hosts/status': () => json(200, [status()]) })
    const { wrapper } = mountQuery(useHostStatusesQuery)
    await vi.advanceTimersByTimeAsync(0)
    expect(calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(9_900)
    expect(calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(200)
    expect(calls).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(10_000)
    expect(calls).toHaveLength(3)
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(60_000)
    expect(calls).toHaveLength(3) // no observer left, no polling
  })

  it('backs off exponentially after errors up to 60 s, and recovers on success', async () => {
    let fail = true
    const { calls } = mockApi({
      'GET /api/hosts/status': () => (fail ? json(500, { error: 'down' }) : json(200, [status()])),
    })
    mountQuery(useHostStatusesQuery)
    await vi.advanceTimersByTimeAsync(0)
    expect(calls).toHaveLength(1) // t=0 fails; next try after 20 s
    await vi.advanceTimersByTimeAsync(19_000)
    expect(calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1_100)
    expect(calls).toHaveLength(2) // t=20 fails; next after 40 s
    await vi.advanceTimersByTimeAsync(39_000)
    expect(calls).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(1_100)
    expect(calls).toHaveLength(3) // t=60 fails; the cap is 60 s
    await vi.advanceTimersByTimeAsync(59_000)
    expect(calls).toHaveLength(3)
    fail = false
    await vi.advanceTimersByTimeAsync(1_100)
    expect(calls).toHaveLength(4) // t=120 succeeds; back to 10 s
    await vi.advanceTimersByTimeAsync(10_100)
    expect(calls).toHaveLength(5)
  })

  it('polls every 2 s while a host is applying, then returns to 10 s', async () => {
    let applying = true
    const { calls } = mockApi({
      'GET /api/hosts/status': () => json(200, [status(applying)]),
    })
    mountQuery(useHostStatusesQuery)
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(2_100)
    expect(calls).toHaveLength(2)
    applying = false
    await vi.advanceTimersByTimeAsync(2_100)
    expect(calls).toHaveLength(3) // this answer says "not applying"
    await vi.advanceTimersByTimeAsync(5_000)
    expect(calls).toHaveLength(3) // now every 10 s
    await vi.advanceTimersByTimeAsync(5_100)
    expect(calls).toHaveLength(4)
  })

  it('pauses while the tab is hidden and refetches when it is visible again', async () => {
    const { calls } = mockApi({ 'GET /api/hosts/status': () => json(200, [status()]) })
    mountQuery(useHostStatusesQuery)
    await vi.advanceTimersByTimeAsync(0)
    expect(calls).toHaveLength(1)

    setVisibility('hidden')
    await vi.advanceTimersByTimeAsync(60_000)
    expect(calls).toHaveLength(1)

    setVisibility('visible') // refetch on focus: the data is stale (staleTime 0)
    await vi.advanceTimersByTimeAsync(0)
    expect(calls).toHaveLength(2)
    await vi.advanceTimersByTimeAsync(10_100)
    expect(calls).toHaveLength(3)
  })
})

describe('system status polling', () => {
  it('polls every 10 s and backs off on errors', async () => {
    let fail = false
    const { calls } = mockApi({
      'GET /api/system/status': () =>
        fail
          ? json(500, { error: 'down' })
          : json(200, { traefik: { reachable: true, version: '3.7.19' }, warnings: [] }),
    })
    mountQuery(useSystemStatusQuery)
    await vi.advanceTimersByTimeAsync(0)
    await vi.advanceTimersByTimeAsync(10_100)
    expect(calls).toHaveLength(2)
    fail = true
    await vi.advanceTimersByTimeAsync(10_100)
    expect(calls).toHaveLength(3) // fails; next try after 20 s
    await vi.advanceTimersByTimeAsync(19_000)
    expect(calls).toHaveLength(3)
    await vi.advanceTimersByTimeAsync(1_100)
    expect(calls).toHaveLength(4)
  })
})
