import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api } from '@/api/client'
import { updatesKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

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
