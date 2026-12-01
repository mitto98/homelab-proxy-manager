import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type AccessListInput } from '@/api/client'
import { accessListsKey } from '@/query'
import { useNoticesStore } from '@/stores/notices'

/** All Access Lists, oldest first (the server's order). */
export function useAccessListsQuery() {
  return useQuery({ queryKey: accessListsKey, queryFn: api.listAccessLists })
}

// A mutation refetches the list and reports whether the server restarted
// Traefik (it does not for Access Lists, but the header is always sent).
function useAfterMutation() {
  const qc = useQueryClient()
  const notices = useNoticesStore()
  return (applied: { traefikRestarted: boolean }) => {
    notices.traefikRestarted(applied.traefikRestarted)
    return qc.invalidateQueries({ queryKey: accessListsKey })
  }
}

export function useCreateAccessList() {
  const after = useAfterMutation()
  return useMutation({
    mutationFn: (input: AccessListInput) => api.createAccessList(input),
    onSuccess: after,
  })
}

export function useUpdateAccessList() {
  const after = useAfterMutation()
  return useMutation({
    mutationFn: (v: { id: number; input: AccessListInput }) => api.updateAccessList(v.id, v.input),
    onSuccess: after,
  })
}

export function useDeleteAccessList() {
  const after = useAfterMutation()
  return useMutation({
    mutationFn: (id: number) => api.deleteAccessList(id),
    onSuccess: after,
  })
}
