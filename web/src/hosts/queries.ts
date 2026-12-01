import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type HostInput } from '@/api/client'
import { accessListsKey, hostsKey, hostStatusesKey } from '@/query'

/** All hosts, oldest first (the server's order). */
export function useHostsQuery() {
  return useQuery({ queryKey: hostsKey, queryFn: api.listHosts })
}

// Every mutation refetches the list so the table reflects what the server
// stored (it lower-cases domains and clears skip-verify for http).
function useInvalidateHosts() {
  const qc = useQueryClient()
  // The status follows the host: a save changes Traefik's files, so ask for the
  // new status right away (it reports "applying" until the router loads). An
  // Access List shows how many hosts use it, so it refetches with the hosts.
  return () =>
    Promise.all([
      qc.invalidateQueries({ queryKey: hostsKey }),
      qc.invalidateQueries({ queryKey: hostStatusesKey }),
      qc.invalidateQueries({ queryKey: accessListsKey }),
    ])
}

export function useCreateHost() {
  const invalidate = useInvalidateHosts()
  return useMutation({
    mutationFn: (input: HostInput) => api.createHost(input),
    onSuccess: invalidate,
  })
}

export function useUpdateHost() {
  const invalidate = useInvalidateHosts()
  return useMutation({
    mutationFn: (v: { id: number; input: HostInput }) => api.updateHost(v.id, v.input),
    onSuccess: invalidate,
  })
}

export function useDeleteHost() {
  const invalidate = useInvalidateHosts()
  return useMutation({
    mutationFn: (id: number) => api.deleteHost(id),
    onSuccess: invalidate,
  })
}
