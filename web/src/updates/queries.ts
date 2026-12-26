import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type TraefikUpdate } from '@/api/client'
import { traefikUpdateKey, updatesKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'
import { isRunning } from '@/updates/traefikProgress'

/** The Panel asks GitHub once a day, so the page has little reason to ask the Panel often. */
export const UPDATES_POLL_MS = 60 * 60_000
/** Right after a start, or after turning it on, the first check is still running. */
export const FIRST_CHECK_POLL_MS = 3_000

export function useUpdatesQuery() {
  return useQuery({
    queryKey: updatesKey,
    queryFn: api.getUpdates,
    staleTime: 60_000,
    refetchInterval: (q) => {
      const u = q.state.data
      return u?.enabled && !u.checkedAt && !u.error ? FIRST_CHECK_POLL_MS : UPDATES_POLL_MS
    },
  })
}

export function useSetUpdateCheck() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return useMutation({
    mutationFn: (enabled: boolean) => api.setUpdateCheck(enabled),
    onSuccess(applied) {
      notices.traefikRestarted(applied.traefikRestarted)
      return qc.invalidateQueries({ queryKey: updatesKey })
    },
  })
}

/** Polled every second while Traefik is being updated or reverted; it is a few bytes each time. */
export const TRAEFIK_POLL_MS = 1_000

/**
 * The state of the Traefik update. Polled while a run is in progress, and the
 * Panel may be reached through the Traefik that is restarting, so a failed poll
 * keeps the last answer and the next poll tries again.
 */
export function useTraefikUpdateQuery() {
  const qc = useQueryClient()
  return useQuery({
    queryKey: traefikUpdateKey,
    queryFn: async () => {
      const before = qc.getQueryData<TraefikUpdate>(traefikUpdateKey)
      const next = await api.getTraefikUpdate()
      // The installed version changed when a run ends: read the versions again, once per end.
      if (isRunning(before?.phase) && !isRunning(next.phase)) {
        void qc.invalidateQueries({ queryKey: updatesKey })
      }
      return next
    },
    refetchInterval: (q) => (isRunning(q.state.data?.phase) ? TRAEFIK_POLL_MS : false),
  })
}

export function useStartTraefikUpdate() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (version: string) => api.startTraefikUpdate(version),
    onSuccess: (state) => qc.setQueryData(traefikUpdateKey, state),
  })
}

export function useRevertTraefikUpdate() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: () => api.revertTraefikUpdate(),
    onSuccess: (state) => qc.setQueryData(traefikUpdateKey, state),
  })
}
