import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type LogSettings } from '@/api/client'
import { logSettingsKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

export function useLogSettingsQuery() {
  return useQuery({ queryKey: logSettingsKey, queryFn: api.getLogSettings })
}

export function useUpdateLogSettings() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return useMutation({
    mutationFn: (input: LogSettings) => api.updateLogSettings(input),
    onSuccess(applied) {
      // Both settings are static Traefik config, so a change restarts it.
      notices.traefikRestarted(applied.traefikRestarted)
      return qc.invalidateQueries({ queryKey: logSettingsKey })
    },
  })
}
