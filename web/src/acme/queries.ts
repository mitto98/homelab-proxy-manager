import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type AcmeResolverInput, type SettingsInput } from '@/api/client'
import { resolversKey, settingsKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

/** All ACME Resolvers, oldest first (the server's order). */
export function useResolversQuery() {
  return useQuery({ queryKey: resolversKey, queryFn: api.listResolvers })
}

export function useSettingsQuery() {
  return useQuery({ queryKey: settingsKey, queryFn: api.getSettings })
}

// A resolver mutation refetches the list, and the settings too: deleting the
// default resolver clears it on the server. It also reports whether the server
// restarted Traefik (static config changed), which the shell shows as a notice.
function useAfterResolverMutation() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return (applied: { traefikRestarted: boolean }) => {
    notices.traefikRestarted(applied.traefikRestarted)
    return Promise.all([
      qc.invalidateQueries({ queryKey: resolversKey }),
      qc.invalidateQueries({ queryKey: settingsKey }),
    ])
  }
}

export function useCreateResolver() {
  const after = useAfterResolverMutation()
  return useMutation({
    mutationFn: (input: AcmeResolverInput) => api.createResolver(input),
    onSuccess: after,
  })
}

export function useUpdateResolver() {
  const after = useAfterResolverMutation()
  return useMutation({
    mutationFn: (v: { id: number; input: AcmeResolverInput }) => api.updateResolver(v.id, v.input),
    onSuccess: after,
  })
}

export function useDeleteResolver() {
  const after = useAfterResolverMutation()
  return useMutation({
    mutationFn: (id: number) => api.deleteResolver(id),
    onSuccess: after,
  })
}

export function useUpdateSettings() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return useMutation({
    mutationFn: (input: SettingsInput) => api.updateSettings(input),
    onSuccess(applied) {
      notices.traefikRestarted(applied.traefikRestarted)
      return qc.invalidateQueries({ queryKey: settingsKey })
    },
  })
}
