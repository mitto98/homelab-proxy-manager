import { useQuery } from '@tanstack/vue-query'
import { api } from '@/api/client'
import { hostStatusesKey, systemStatusKey } from '@/query'

/** The Panel's own probe refreshes every 30 s, so 10 s keeps the page fresh without waste. */
export const POLL_MS = 10_000
/** While a host is "applying" the answer changes within seconds; look more often. */
export const APPLYING_POLL_MS = 2_000
export const MAX_BACKOFF_MS = 60_000

/**
 * Polling interval after `failures` failed fetches in a row: doubles from the
 * base up to 60 s, so a Panel that is down or restarting is not hammered.
 */
export function backoff(failures: number, base = POLL_MS): number {
  return Math.min(base * 2 ** failures, MAX_BACKOFF_MS)
}

/**
 * Counts consecutive failures of `fn`. TanStack's own failure count restarts at
 * zero with every fetch, so it cannot drive an exponential backoff. One counter
 * per component using the query is enough: it only shapes that poll.
 */
function withFailureCount<T>(fn: () => Promise<T>) {
  const state = { failures: 0 }
  const run = async () => {
    try {
      const result = await fn()
      state.failures = 0
      return result
    } catch (e) {
      state.failures++
      throw e
    }
  }
  return { state, run }
}

// The shared client turns refetch on focus off; these queries want it, so
// returning to the tab shows the current state at once. refetchInterval does
// not run while the tab is hidden (refetchIntervalInBackground defaults to false).
const pollOptions = { refetchOnWindowFocus: true, staleTime: 0 } as const

/** Every host's status, polled. Only runs while a component uses it (the Hosts page). */
export function useHostStatusesQuery() {
  const { state, run } = withFailureCount(api.listHostStatuses)
  return useQuery({
    queryKey: hostStatusesKey,
    queryFn: run,
    ...pollOptions,
    refetchInterval: (q) => {
      if (state.failures > 0) return backoff(state.failures)
      return q.state.data?.some((s) => s.applying) ? APPLYING_POLL_MS : POLL_MS
    },
  })
}

/** Traefik reachability, version and stray-file warnings, polled; used by the app shell's banner. */
export function useSystemStatusQuery() {
  const { state, run } = withFailureCount(api.getSystemStatus)
  return useQuery({
    queryKey: systemStatusKey,
    queryFn: run,
    ...pollOptions,
    refetchInterval: () => backoff(state.failures),
  })
}
