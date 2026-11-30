import { useMutation, useQuery, useQueryClient } from '@tanstack/vue-query'
import { api, type UserCreate, type UserUpdate } from '@/api/client'
import { usersKey } from '@/query'
import { useAuthStore } from '@/stores/auth'

/** All users, oldest first (the server's order). Admin only. */
export function useUsersQuery() {
  return useQuery({ queryKey: usersKey, queryFn: api.listUsers })
}

// Every mutation refetches the list. When it was about the signed-in user (an
// admin changing their own role, or deleting themselves) the shell's copy of
// "who am I" is refreshed too: null (the session is gone) sends the user to login.
function useAfterUserMutation() {
  const qc = useQueryClient()
  const auth = useAuthStore()
  return async (id: number) => {
    await qc.invalidateQueries({ queryKey: usersKey })
    if (auth.user?.id === id) auth.setUser(await api.getMe())
  }
}

export function useCreateUser() {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: (input: UserCreate) => api.createUser(input),
    onSuccess: () => qc.invalidateQueries({ queryKey: usersKey }),
  })
}

export function useUpdateUser() {
  const after = useAfterUserMutation()
  return useMutation({
    mutationFn: (v: { id: number; input: UserUpdate }) => api.updateUser(v.id, v.input),
    onSuccess: (_user, v) => after(v.id),
  })
}

export function useDeleteUser() {
  const after = useAfterUserMutation()
  return useMutation({
    mutationFn: (id: number) => api.deleteUser(id),
    onSuccess: (_d, id) => after(id),
  })
}
