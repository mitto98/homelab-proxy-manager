import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type RedirectionHostInput } from '@/api/client'
import { hostStatusesKey, redirectionHostsKey } from '@/query'

/** All Redirection Hosts, oldest first (the server's order). */
export function useRedirectionHostsQuery() {
  return useQuery({ queryKey: redirectionHostsKey, queryFn: api.listRedirectionHosts })
}

// Every mutation refetches the list (the server lower-cases domains) and the
// statuses, which cover both kinds of host.
function useInvalidate() {
  const qc = useQueryClient()
  return () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: redirectionHostsKey }),
      qc.invalidateQueries({ queryKey: hostStatusesKey }),
    ])
}

export function useCreateRedirectionHost() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: (input: RedirectionHostInput) => api.createRedirectionHost(input),
    onSuccess: invalidate,
  })
}

export function useUpdateRedirectionHost() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: (v: { id: number; input: RedirectionHostInput }) =>
      api.updateRedirectionHost(v.id, v.input),
    onSuccess: invalidate,
  })
}

export function useDeleteRedirectionHost() {
  const invalidate = useInvalidate()
  return useMutation({
    mutationFn: (id: number) => api.deleteRedirectionHost(id),
    onSuccess: invalidate,
  })
}
