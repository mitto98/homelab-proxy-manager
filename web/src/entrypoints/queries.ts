import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type EntrypointInput } from '@/api/client'
import { entrypointsKey, hostsKey, redirectionHostsKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

/** All extra Entrypoints, oldest first (the server's order). */
export function useEntrypointsQuery() {
  return useQuery({ queryKey: entrypointsKey, queryFn: api.listEntrypoints })
}

// An entrypoint mutation refetches the list, and the hosts too: their badges
// name the entrypoints. It also reports whether Traefik restarted (a listener
// changed), which the shell shows as a notice.
function useAfterEntrypointMutation() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return (applied: { traefikRestarted: boolean }) => {
    notices.traefikRestarted(applied.traefikRestarted)
    return Promise.all([
      qc.invalidateQueries({ queryKey: entrypointsKey }),
      qc.invalidateQueries({ queryKey: hostsKey }),
      qc.invalidateQueries({ queryKey: redirectionHostsKey }),
    ])
  }
}

export function useCreateEntrypoint() {
  const after = useAfterEntrypointMutation()
  return useMutation({
    mutationFn: (input: EntrypointInput) => api.createEntrypoint(input),
    onSuccess: after,
  })
}

export function useUpdateEntrypoint() {
  const after = useAfterEntrypointMutation()
  return useMutation({
    mutationFn: (v: { id: number; input: EntrypointInput }) => api.updateEntrypoint(v.id, v.input),
    onSuccess: after,
  })
}

export function useDeleteEntrypoint() {
  const after = useAfterEntrypointMutation()
  return useMutation({
    mutationFn: (id: number) => api.deleteEntrypoint(id),
    onSuccess: after,
  })
}
